package yang

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// prefEntry is one source file whose read, SHA-256 and parse are performed
// asynchronously by ModelPrefetch.Run.
type prefEntry struct {
	ready chan struct{}
	unit  *fileUnit
	err   error
	dir   string
}

// ModelPrefetch splits directory model loading between two goroutines: the
// main loader parses part of the files directly, while a background prelude
// concurrently reads, hashes and parses the rest. Entries are published in
// walk order by loadPrefetchedDirUnits, so candidate selection and error
// ordering are unchanged.
type ModelPrefetch struct {
	preludePaths []string
	entries      map[string]*prefEntry
}

var (
	prefMu       sync.Mutex
	prefEntries  map[string]*prefEntry
	prefPaths    []string
	prefPathDirs []string
	prefDirs     []string
)

// BeginModelPrefetch collects the *.yang files under dirs (same walk order and
// de-duplication as loadDirUnits) and assigns each file to either the main
// loader or a background prelude. It returns nil when dirs cannot be collected
// (for example a missing directory); the regular loader then reports the exact
// error.
func BeginModelPrefetch(dirs []string) *ModelPrefetch {
	if len(dirs) == 0 {
		return nil
	}
	var paths, pathDirs []string
	var sizes []int64
	seen := map[string]bool{}
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			return nil
		}
		walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".yang") {
				return nil
			}
			abs, aerr := filepath.Abs(p)
			if aerr != nil {
				return aerr
			}
			if seen[abs] {
				return nil
			}
			seen[abs] = true
			var sz int64
			if fi, ierr := d.Info(); ierr == nil && fi != nil {
				sz = fi.Size()
			}
			paths = append(paths, abs)
			pathDirs = append(pathDirs, dir)
			sizes = append(sizes, sz)
			return nil
		})
		if walkErr != nil {
			return nil
		}
	}
	if len(paths) == 0 {
		return nil
	}

	// Give the main loader a prefix of the walk order and the background
	// prelude the suffix. Keeping each side contiguous avoids mid-load stalls
	// (the main loader drains its prefix while the prelude works ahead on the
	// suffix). Pick the split that balances bytes, allowing a small bias for
	// the prelude's goroutine startup latency.
	const preludeBias = 16 << 10
	var total int64
	for _, sz := range sizes {
		total += sz
	}
	bestSplit := len(paths)
	if len(paths) > 1 {
		var prefix int64
		bestScore := int64(1<<62 - 1)
		for k := 1; k < len(paths); k++ {
			prefix += sizes[k-1]
			preludeWork := (total - prefix) + preludeBias
			score := prefix
			if preludeWork > score {
				score = preludeWork
			}
			if score < bestScore {
				bestScore = score
				bestSplit = k
			}
		}
	}

	entries := make(map[string]*prefEntry, len(paths)-bestSplit)
	preludePaths := append([]string(nil), paths[bestSplit:]...)
	for i := bestSplit; i < len(paths); i++ {
		p := paths[i]
		entries[p] = &prefEntry{ready: make(chan struct{}), dir: pathDirs[i]}
	}
	dirsCopy := append([]string(nil), dirs...)
	prefMu.Lock()
	prefEntries = entries
	prefPaths = paths
	prefPathDirs = pathDirs
	prefDirs = dirsCopy
	prefMu.Unlock()
	return &ModelPrefetch{preludePaths: preludePaths, entries: entries}
}

func prefetchPathsFor(dirs []string) ([]string, []string, bool) {
	prefMu.Lock()
	defer prefMu.Unlock()
	if prefPaths == nil || len(prefDirs) != len(dirs) {
		return nil, nil, false
	}
	for i := range dirs {
		if prefDirs[i] != dirs[i] {
			return nil, nil, false
		}
	}
	return prefPaths, prefPathDirs, true
}

func prefetchLookup(abs string) *prefEntry {
	prefMu.Lock()
	e := prefEntries[abs]
	prefMu.Unlock()
	return e
}

// clearPrefEntries drops the global prefetch table once a Load has consumed
// (or abandoned) its entries, so later loads read fresh file contents. The
// prelude keeps its own map reference and may finish independently.
func clearPrefEntries() {
	prefMu.Lock()
	prefEntries = nil
	prefPaths = nil
	prefPathDirs = nil
	prefDirs = nil
	prefMu.Unlock()
}

// Run reads, hashes and parses the files assigned to the background prelude,
// publishing each entry as soon as it is ready.
func (p *ModelPrefetch) Run() {
	if p == nil {
		return
	}
	for _, path := range p.preludePaths {
		e := p.entries[path]
		b, err := os.ReadFile(path)
		if err != nil {
			e.err = err
			close(e.ready)
			continue
		}
		sum := sha256.Sum256(b)
		sha := hex.EncodeToString(sum[:])
		u, perr := parseUnitBytesSHA(path, b, true, sha)
		if perr != nil {
			e.err = perr
		} else {
			e.unit = u
		}
		close(e.ready)
	}
}
