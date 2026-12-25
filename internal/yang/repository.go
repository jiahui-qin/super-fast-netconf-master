package yang

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unsafe"

	"lighty-go/models"
)

// fileUnit is one parsed .yang file (module or submodule).
type fileUnit struct {
	origin   string // "embedded:std/..." or absolute file path
	src      string
	stmt     *Stmt
	kind     string // "module" or "submodule"
	name     string
	revision string // latest revision statement, "" if none
	fromDir  bool
	sha256   string // hex digest of src, computed from raw file bytes
}

func unitErr(u *fileUnit, s *Stmt, format string, args ...any) *Error {
	e := &Error{Origin: u.origin, Module: u.name, Msg: fmt.Sprintf(format, args...)}
	if s != nil {
		e.Line, e.Col = int(s.Line), int(s.Col)
	}
	return e
}

func parseUnit(origin, src string, fromDir bool) (*fileUnit, *Error) {
	return parseUnitBytes(origin, []byte(src), fromDir)
}

func parseUnitBytes(origin string, b []byte, fromDir bool) (*fileUnit, *Error) {
	return parseUnitBytesSHA(origin, b, fromDir, "")
}

func parseUnitBytesSHA(origin string, b []byte, fromDir bool, sha string) (*fileUnit, *Error) {
	// The file bytes are freshly read and never mutated; transfer ownership to
	// the immutable source string without copying 200+ KB of model text.
	src := ""
	if len(b) > 0 {
		src = unsafe.String(unsafe.SliceData(b), len(b))
	}
	stmt, err := parseSource(origin, src)
	if err != nil {
		return nil, err
	}
	if stmt.Keyword != "module" && stmt.Keyword != "submodule" {
		return nil, parseErr(origin, int(stmt.Line), int(stmt.Col), "expected module or submodule, got %q", stmt.Keyword)
	}
	if !stmt.HasArg || !validIdentifier(stmt.Arg) {
		return nil, parseErr(origin, int(stmt.Line), int(stmt.Col), "invalid %s name %q", stmt.Keyword, stmt.Arg)
	}
	if sha == "" {
		sum := sha256.Sum256(b)
		sha = hex.EncodeToString(sum[:])
	}
	u := &fileUnit{
		origin:  origin,
		src:     src,
		stmt:    stmt,
		kind:    stmt.Keyword,
		name:    stmt.Arg,
		fromDir: fromDir,
		sha256:  sha,
	}
	for _, r := range stmt.children("revision") {
		if r.HasArg && r.Arg > u.revision {
			u.revision = r.Arg
		}
	}
	return u, nil
}

func unitKey(kind, name, revision string) string {
	return kind + "\x00" + name + "\x00" + revision
}

// embeddedFileKey derives the (kind, name, revision) key of an embedded module
// file. Embedded files are named <name>@<revision>.yang and are modules.
func embeddedFileKey(p string) (string, bool) {
	base := filepath.Base(p)
	if !strings.HasSuffix(base, ".yang") {
		return "", false
	}
	stem := strings.TrimSuffix(base, ".yang")
	i := strings.LastIndexByte(stem, '@')
	if i <= 0 || i == len(stem)-1 {
		return "", false
	}
	return unitKey("module", stem[:i], stem[i+1:]), true
}

func loadEmbeddedUnits(skip map[string]struct{}) ([]*fileUnit, *Error) {
	var units []*fileUnit
	for _, dir := range []string{"std", "examples"} {
		info, err := fs.Stat(models.Builtin, dir)
		if err != nil || !info.IsDir() {
			continue
		}
		werr := fs.WalkDir(models.Builtin, dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".yang") {
				return nil
			}
			if len(skip) > 0 {
				// A directory unit with the same (kind, name, revision)
				// overrides this embedded unit in candidate selection, so the
				// embedded file need not be read or parsed at all.
				if k, ok := embeddedFileKey(p); ok {
					if _, dup := skip[k]; dup {
						return nil
					}
				}
			}
			b, rerr := fs.ReadFile(models.Builtin, p)
			if rerr != nil {
				return rerr
			}
			u, perr := parseUnitBytes("embedded:"+p, b, false)
			if perr != nil {
				return perr
			}
			units = append(units, u)
			return nil
		})
		if werr != nil {
			if ye, ok := werr.(*Error); ok {
				return nil, ye
			}
			return nil, parseErr("embedded:"+dir, 0, 0, "%v", werr)
		}
	}
	return units, nil
}

func loadDirUnits(dirs []string) ([]*fileUnit, *Error) {
	if paths, pathDirs, ok := prefetchPathsFor(dirs); ok {
		return loadPrefetchedDirUnits(paths, pathDirs)
	}
	var units []*fileUnit
	seen := map[string]bool{}
	for _, dir := range dirs {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, parseErr(dir, 0, 0, "models directory: %v", err)
		}
		if !info.IsDir() {
			return nil, parseErr(dir, 0, 0, "models path %q is not a directory", dir)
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
			b, rerr := os.ReadFile(abs)
			if rerr != nil {
				return rerr
			}
			u, perr := parseUnitBytes(abs, b, true)
			if perr != nil {
				return perr
			}
			units = append(units, u)
			return nil
		})
		if walkErr != nil {
			if ye, ok := walkErr.(*Error); ok {
				return nil, ye
			}
			return nil, parseErr(dir, 0, 0, "%v", walkErr)
		}
	}
	return units, nil
}

// loadPrefetchedDirUnits consumes entries prepared by BeginModelPrefetch in
// parallel with parsing the files the prelude left on the main loader.
func loadPrefetchedDirUnits(paths, pathDirs []string) ([]*fileUnit, *Error) {
	units := make([]*fileUnit, 0, len(paths))
	for i, abs := range paths {
		if e := prefetchLookup(abs); e != nil {
			<-e.ready
			if e.err != nil {
				if ye, ok := e.err.(*Error); ok {
					return nil, ye
				}
				return nil, parseErr(pathDirs[i], 0, 0, "%v", e.err)
			}
			units = append(units, e.unit)
			continue
		}
		b, rerr := os.ReadFile(abs)
		if rerr != nil {
			return nil, parseErr(pathDirs[i], 0, 0, "%v", rerr)
		}
		u, perr := parseUnitBytes(abs, b, true)
		if perr != nil {
			return nil, perr
		}
		units = append(units, u)
	}
	return units, nil
}

// candidates indexes units by kind ("module"/"submodule"), name and revision.
// Directory units override embedded units with the same key; duplicate
// directory keys are an error naming both paths.
func buildCandidates(units []*fileUnit) (map[string]map[string]*fileUnit, map[string]map[string]*fileUnit, *Error) {
	mods := map[string]map[string]*fileUnit{}
	subs := map[string]map[string]*fileUnit{}
	add := func(dst map[string]map[string]*fileUnit, u *fileUnit) *Error {
		byRev := dst[u.name]
		if byRev == nil {
			byRev = map[string]*fileUnit{}
			dst[u.name] = byRev
		}
		if prev := byRev[u.revision]; prev != nil {
			if prev.fromDir && u.fromDir {
				return parseErr(u.origin, 0, 0, "duplicate %s %q revision %q in %q and %q",
					u.kind, u.name, u.revision, prev.origin, u.origin)
			}
			if prev.fromDir && !u.fromDir {
				return nil // directory file overrides embedded
			}
			if !prev.fromDir && u.fromDir {
				byRev[u.revision] = u
				return nil
			}
			return parseErr(u.origin, 0, 0, "duplicate embedded %s %q revision %q in %q and %q",
				u.kind, u.name, u.revision, prev.origin, u.origin)
		}
		byRev[u.revision] = u
		return nil
	}
	for _, u := range units {
		if u.kind == "module" {
			if err := add(mods, u); err != nil {
				return nil, nil, err
			}
		} else {
			if err := add(subs, u); err != nil {
				return nil, nil, err
			}
		}
	}
	return mods, subs, nil
}

func latestRevision(byRev map[string]*fileUnit) string {
	best := ""
	first := true
	for rev := range byRev {
		if first || rev > best {
			best = rev
			first = false
		}
	}
	return best
}

type includeResolver struct {
	subs  map[string]map[string]*fileUnit
	cache map[*fileUnit][]*fileUnit
}

// resolve returns all submodules included (directly or transitively) by u, in
// include order. Each unit is resolved by explicit revision-date when present,
// otherwise by latest revision.
func (r *includeResolver) resolve(u *fileUnit) ([]*fileUnit, *Error) {
	if cached, ok := r.cache[u]; ok {
		return cached, nil
	}
	var out []*fileUnit
	seen := map[*fileUnit]bool{}
	var walk func(unit *fileUnit, active map[*fileUnit]bool) *Error
	walk = func(unit *fileUnit, active map[*fileUnit]bool) *Error {
		for _, inc := range unit.stmt.children("include") {
			if !inc.HasArg || !validIdentifier(inc.Arg) {
				return unitErr(unit, inc, "invalid include submodule name %q", inc.Arg)
			}
			byRev := r.subs[inc.Arg]
			if len(byRev) == 0 {
				return unitErr(unit, inc, "included submodule %q not found", inc.Arg)
			}
			var sub *fileUnit
			if rd := inc.child("revision-date"); rd != nil {
				if !rd.HasArg || rd.Arg == "" {
					return unitErr(unit, rd, "invalid revision-date for include %q", inc.Arg)
				}
				sub = byRev[rd.Arg]
				if sub == nil {
					return unitErr(unit, inc, "included submodule %q revision %q not found", inc.Arg, rd.Arg)
				}
			} else {
				sub = byRev[latestRevision(byRev)]
			}
			bt := sub.stmt.child("belongs-to")
			if bt == nil || !bt.HasArg || bt.Arg != u.name {
				got := ""
				if bt != nil {
					got = bt.Arg
				}
				return unitErr(unit, inc, "submodule %q belongs to %q, not %q", inc.Arg, got, u.name)
			}
			if active[sub] {
				return unitErr(unit, inc, "circular include of submodule %q", inc.Arg)
			}
			if seen[sub] {
				continue
			}
			active[sub] = true
			if err := walk(sub, active); err != nil {
				return err
			}
			delete(active, sub)
			seen[sub] = true
			out = append(out, sub)
		}
		return nil
	}
	if err := walk(u, map[*fileUnit]bool{}); err != nil {
		return nil, err
	}
	if r.cache == nil {
		r.cache = map[*fileUnit][]*fileUnit{}
	}
	r.cache[u] = out
	return out, nil
}

// selectActive implements the fixed-point revision selection algorithm from
// docs/ARCH.md §7.2 / models/README.md.
func selectActive(mods, subs map[string]map[string]*fileUnit) (map[string]*fileUnit, map[*fileUnit][]*fileUnit, *Error) {
	inc := &includeResolver{subs: subs, cache: map[*fileUnit][]*fileUnit{}}
	activeRev := map[string]string{}
	names := make([]string, 0, len(mods))
	for name, byRev := range mods {
		names = append(names, name)
		activeRev[name] = latestRevision(byRev)
	}
	sort.Strings(names)

	type pin struct {
		rev  string
		from string
	}
	maxIter := len(mods)*2 + len(subs)*2 + 16
	for iter := 0; ; iter++ {
		if iter > maxIter {
			return nil, nil, parseErr("", 0, 0, "revision selection did not converge")
		}
		pins := map[string]pin{}
		for _, name := range names {
			u := mods[name][activeRev[name]]
			if u == nil {
				continue
			}
			unitsList, err := inc.resolve(u)
			if err != nil {
				return nil, nil, err
			}
			all := append([]*fileUnit{u}, unitsList...)
			for _, unit := range all {
				for _, imp := range unit.stmt.children("import") {
					if !imp.HasArg || !validIdentifier(imp.Arg) {
						return nil, nil, unitErr(unit, imp, "invalid import module name %q", imp.Arg)
					}
					rd := imp.child("revision-date")
					if rd == nil {
						continue
					}
					if !rd.HasArg || rd.Arg == "" {
						return nil, nil, unitErr(unit, rd, "invalid revision-date for import %q", imp.Arg)
					}
					where := unit.origin + " line " + strconv.Itoa(int(imp.Line))
					if prev, ok := pins[imp.Arg]; ok {
						if prev.rev != rd.Arg {
							return nil, nil, unitErr(unit, imp,
								"conflicting revision-date pins for import %q: %q (%s) vs %q (%s)",
								imp.Arg, prev.rev, prev.from, rd.Arg, where)
						}
						continue
					}
					if byRev := mods[imp.Arg]; byRev == nil || byRev[rd.Arg] == nil {
						return nil, nil, unitErr(unit, imp, "import %q revision %q not found (imported by %s)",
							imp.Arg, rd.Arg, where)
					}
					pins[imp.Arg] = pin{rev: rd.Arg, from: where}
				}
			}
		}
		pinNames := make([]string, 0, len(pins))
		for n := range pins {
			pinNames = append(pinNames, n)
		}
		sort.Strings(pinNames)
		changed := false
		for _, n := range pinNames {
			if activeRev[n] != pins[n].rev {
				activeRev[n] = pins[n].rev
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	active := map[string]*fileUnit{}
	subsFor := map[*fileUnit][]*fileUnit{}
	for _, name := range names {
		u := mods[name][activeRev[name]]
		if u == nil {
			return nil, nil, parseErr("", 0, 0, "module %q revision %q not found", name, activeRev[name])
		}
		active[name] = u
		subsList, err := inc.resolve(u)
		if err != nil {
			return nil, nil, err
		}
		subsFor[u] = subsList
	}
	// Validate every import resolves to the active revision and detect cycles.
	type edge struct {
		to   string
		unit *fileUnit
		stmt *Stmt
	}
	imports := map[string][]edge{}
	for _, name := range names {
		u := active[name]
		all := append([]*fileUnit{u}, subsFor[u]...)
		for _, unit := range all {
			for _, imp := range unit.stmt.children("import") {
				target := active[imp.Arg]
				if target == nil {
					return nil, nil, unitErr(unit, imp, "imported module %q not found (imported by module %q)", imp.Arg, name)
				}
				if rd := imp.child("revision-date"); rd != nil && rd.Arg != target.revision {
					return nil, nil, unitErr(unit, imp, "import %q revision %q does not match active revision %q",
						imp.Arg, rd.Arg, target.revision)
				}
				imports[name] = append(imports[name], edge{to: imp.Arg, unit: unit, stmt: imp})
			}
		}
	}
	// Cycle detection over active module names (sorted for deterministic errors).
	state := map[string]int{} // 0 unvisited, 1 visiting, 2 done
	var stack []string
	var visit func(name string) *Error
	visit = func(name string) *Error {
		state[name] = 1
		stack = append(stack, name)
		for _, e := range imports[name] {
			if state[e.to] == 1 {
				// Build cycle description.
				start := 0
				for i, n := range stack {
					if n == e.to {
						start = i
						break
					}
				}
				cyc := append(append([]string{}, stack[start:]...), e.to)
				return unitErr(e.unit, e.stmt, "import cycle: %s", strings.Join(cyc, " -> "))
			}
			if state[e.to] == 0 {
				if err := visit(e.to); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
		return nil
	}
	for _, name := range names {
		if state[name] == 0 {
			if err := visit(name); err != nil {
				return nil, nil, err
			}
		}
	}
	return active, subsFor, nil
}
