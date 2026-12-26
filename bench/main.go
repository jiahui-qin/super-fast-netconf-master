// Command bench is the standalone benchmark orchestrator for lighty-go.
//
// It is invoked by scripts/bench.sh (which builds bin/lighty and
// bin/lighty-bench first). It measures, against a realistically seeded
// in-memory datastore:
//
//   - startup_ms    fresh `lighty serve` spawn -> both listeners connectable
//     (median of --repeat cold starts; each run also checks the
//     exact "LIGHTY READY" stdout contract line)
//   - rss_mb        /proc/<pid>/status VmRSS of the serving process after
//     each loadgen run (median of 2 * --load-repeat samples; includes the
//     request-path/codec/datastore/connection footprint, not just idle RSS)
//   - binary_mb     on-disk size of bin/lighty in MiB (deterministic)
//   - netconf_rps   concurrent SSH sessions (--netconf-workers) issuing
//     get-config (running, no filter) with chunked framing
//     (median of --load-repeat loadgen runs)
//   - restconf_rps  concurrent HTTP/1.1 keep-alive GET workers
//     (median of --load-repeat loadgen runs)
//   - yang_parse_ms wall time of `lighty yang validate --models <dir>`
//     (median of --repeat runs after one warm-up)
//
// On success stdout ends with the six METRIC lines (contract order) followed
// by "BENCH OK". Diagnostics go to stderr. On any failure no METRIC line is
// printed and the exit code is non-zero. Temporary files (none are needed
// here) stay out of the workspace; the binary and models are only read.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultReadyTimeout = 10 * time.Second
	defaultRSSSettle    = 250 * time.Millisecond
	defaultShutdownWait = 5 * time.Second
)

type config struct {
	lightyBin        string
	loadgenBin       string
	models           string
	netconfAddr      string
	restconfAddr     string
	username         string
	password         string
	seedJSON         string
	seedPath         string
	restPath         string
	repeat           int
	loadRepeat       int
	warmup           time.Duration
	duration         time.Duration
	netconfWorkers   int
	restconfWorkers  int
	readyTimeout     time.Duration
	rssSettle        time.Duration
	expectHostname   string
	expectInterfaces int
}

var (
	yangOKRe  = regexp.MustCompile(`^OK modules=([0-9]+) module-set-id=([0-9a-f]{64})$`)
	loadgenRe = regexp.MustCompile(`^rps=([0-9]+(?:\.[0-9]+)?) ok=([0-9]+) errors=([0-9]+) seconds=([0-9]+(?:\.[0-9]+)?)$`)
)

func envOr(name, def string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return def
}

func envSeconds(name string, def time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%s must be a non-negative number of seconds, got %q", name, v)
	}
	return time.Duration(f * float64(time.Second)), nil
}

func envInt(name string, def int) (int, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer, got %q", name, v)
	}
	return n, nil
}

func loadConfig(args []string, stderr io.Writer) (config, int) {
	var cfg config
	var err error
	// Defaults: ask contract uses 3 repetitions per metric; env/flags override.
	if cfg.repeat, err = envInt("BENCH_REPEAT", 3); err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	if cfg.loadRepeat, err = envInt("BENCH_LOAD_REPEAT", 3); err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	if cfg.netconfWorkers, err = envInt("BENCH_NETCONF_WORKERS", 16); err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	if cfg.restconfWorkers, err = envInt("BENCH_RESTCONF_WORKERS", 16); err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	if cfg.expectInterfaces, err = envInt("BENCH_EXPECT_INTERFACES", 32); err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	warmup, err := envSeconds("BENCH_WARMUP", 2*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	duration, err := envSeconds("BENCH_DURATION", 10*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	readyTimeout, err := envSeconds("BENCH_READY_TIMEOUT", defaultReadyTimeout)
	if err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}
	rssSettle, err := envSeconds("BENCH_RSS_SETTLE", defaultRSSSettle)
	if err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return cfg, 2
	}

	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: bench [--lighty-bin bin/lighty] [--loadgen-bin bin/lighty-bench] [--models models]")
		fmt.Fprintln(stderr, "             [--netconf-addr 127.0.0.1:18300] [--restconf-addr 127.0.0.1:18181]")
		fmt.Fprintln(stderr, "             [--username admin] [--password admin] [--seed-json bench/data/seed.json]")
		fmt.Fprintln(stderr, "             [--repeat 3] [--load-repeat 3] [--warmup 2s] [--duration 10s]")
		fmt.Fprintln(stderr, "             [--netconf-workers 16] [--restconf-workers 16]")
		fmt.Fprintln(stderr, "             [--ready-timeout 10s] [--rss-settle 250ms]")
		fmt.Fprintln(stderr, "Environment: BENCH_REPEAT, BENCH_LOAD_REPEAT, BENCH_WARMUP (s), BENCH_DURATION (s), BENCH_NETCONF_WORKERS,")
		fmt.Fprintln(stderr, "BENCH_RESTCONF_WORKERS, BENCH_MODELS, BENCH_NETCONF_ADDR, BENCH_RESTCONF_ADDR, BENCH_USERNAME, BENCH_PASSWORD,")
		fmt.Fprintln(stderr, "BENCH_SEED_JSON, BENCH_SEED_PATH, BENCH_REST_PATH, BENCH_READY_TIMEOUT (s), BENCH_RSS_SETTLE (s),")
		fmt.Fprintln(stderr, "BENCH_EXPECT_HOSTNAME, BENCH_EXPECT_INTERFACES, LIGHTY_BIN, LOADGEN_BIN.")
	}
	fs.StringVar(&cfg.lightyBin, "lighty-bin", envOr("LIGHTY_BIN", "bin/lighty"), "lighty binary")
	fs.StringVar(&cfg.loadgenBin, "loadgen-bin", envOr("LOADGEN_BIN", "bin/lighty-bench"), "loadgen binary")
	fs.StringVar(&cfg.models, "models", envOr("BENCH_MODELS", "models"), "models directory")
	fs.StringVar(&cfg.netconfAddr, "netconf-addr", envOr("BENCH_NETCONF_ADDR", "127.0.0.1:18300"), "NETCONF listen address")
	fs.StringVar(&cfg.restconfAddr, "restconf-addr", envOr("BENCH_RESTCONF_ADDR", "127.0.0.1:18181"), "RESTCONF listen address")
	fs.StringVar(&cfg.username, "username", envOr("BENCH_USERNAME", "admin"), "username")
	fs.StringVar(&cfg.password, "password", envOr("BENCH_PASSWORD", "admin"), "password")
	fs.StringVar(&cfg.seedJSON, "seed-json", envOr("BENCH_SEED_JSON", "bench/data/seed.json"), "seed dataset JSON")
	fs.StringVar(&cfg.seedPath, "seed-path", envOr("BENCH_SEED_PATH", "/restconf/data/example-system:system"), "seed PUT path")
	fs.StringVar(&cfg.restPath, "rest-path", envOr("BENCH_REST_PATH", "/restconf/data/example-system:system"), "RESTCONF load GET path")
	fs.StringVar(&cfg.expectHostname, "expect-hostname", envOr("BENCH_EXPECT_HOSTNAME", "bench-router"), "expected seeded hostname in loadgen responses (empty disables)")
	fs.IntVar(&cfg.expectInterfaces, "expect-interfaces", cfg.expectInterfaces, "expected seeded interface count in loadgen responses (0 disables)")
	fs.IntVar(&cfg.repeat, "repeat", cfg.repeat, "repetitions for startup/rss/yang metrics")
	fs.IntVar(&cfg.loadRepeat, "load-repeat", cfg.loadRepeat, "repetitions for load metrics")
	fs.DurationVar(&cfg.warmup, "warmup", warmup, "loadgen warmup per run")
	fs.DurationVar(&cfg.duration, "duration", duration, "loadgen measurement duration per run")
	fs.IntVar(&cfg.netconfWorkers, "netconf-workers", cfg.netconfWorkers, "concurrent NETCONF SSH sessions")
	fs.IntVar(&cfg.restconfWorkers, "restconf-workers", cfg.restconfWorkers, "concurrent RESTCONF workers")
	fs.DurationVar(&cfg.readyTimeout, "ready-timeout", readyTimeout, "READY timeout")
	fs.DurationVar(&cfg.rssSettle, "rss-settle", rssSettle, "settle time before VmRSS sample")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, 0
		}
		return cfg, 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "[bench] ERROR: unexpected arguments: %v\n", fs.Args())
		return cfg, 2
	}
	if cfg.repeat <= 0 || cfg.loadRepeat <= 0 {
		fmt.Fprintln(stderr, "[bench] ERROR: --repeat and --load-repeat must be > 0")
		return cfg, 2
	}
	if cfg.netconfWorkers <= 0 || cfg.restconfWorkers <= 0 {
		fmt.Fprintln(stderr, "[bench] ERROR: worker counts must be > 0")
		return cfg, 2
	}
	if cfg.warmup < 0 || cfg.duration <= 0 || cfg.readyTimeout <= 0 || cfg.rssSettle < 0 {
		fmt.Fprintln(stderr, "[bench] ERROR: invalid warmup/duration/ready-timeout/rss-settle")
		return cfg, 2
	}
	if cfg.expectInterfaces < 0 {
		fmt.Fprintln(stderr, "[bench] ERROR: --expect-interfaces must be >= 0")
		return cfg, 2
	}
	if cfg.username == "" || cfg.password == "" {
		fmt.Fprintln(stderr, "[bench] ERROR: --username and --password must be non-empty")
		return cfg, 2
	}
	if !strings.HasPrefix(cfg.seedPath, "/") || !strings.HasPrefix(cfg.restPath, "/") {
		fmt.Fprintln(stderr, "[bench] ERROR: --seed-path and --rest-path must start with '/'")
		return cfg, 2
	}
	return cfg, -1
}

func logf(stderr io.Writer, format string, args ...any) {
	fmt.Fprintf(stderr, "[bench] "+format+"\n", args...)
}

func median(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func run(args []string, stdout, stderr io.Writer) int {
	cfg, code := loadConfig(args, stderr)
	if code == 0 {
		return 0
	}
	if code > 0 {
		return code
	}
	startupMS, rssMB, binaryMB, netconfRPS, restconfRPS, yangMS, err := measureAll(cfg, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "[bench] ERROR: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "METRIC startup_ms=%.2f\n", startupMS)
	fmt.Fprintf(stdout, "METRIC rss_mb=%.2f\n", rssMB)
	fmt.Fprintf(stdout, "METRIC binary_mb=%.2f\n", binaryMB)
	fmt.Fprintf(stdout, "METRIC netconf_rps=%.0f\n", netconfRPS)
	fmt.Fprintf(stdout, "METRIC restconf_rps=%.0f\n", restconfRPS)
	fmt.Fprintf(stdout, "METRIC yang_parse_ms=%.2f\n", yangMS)
	fmt.Fprintln(stdout, "BENCH OK")
	return 0
}

func measureAll(cfg config, stderr io.Writer) (startupMS, rssMB, binaryMB, netconfRPS, restconfRPS, yangMS float64, err error) {
	if fi, e := os.Stat(cfg.lightyBin); e != nil || fi.IsDir() {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("lighty binary not found at %q", cfg.lightyBin)
	}
	if fi, e := os.Stat(cfg.loadgenBin); e != nil || fi.IsDir() {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("loadgen binary not found at %q (run scripts/bench.sh or make build)", cfg.loadgenBin)
	}
	if fi, e := os.Stat(cfg.models); e != nil || !fi.IsDir() {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("models directory %q is missing", cfg.models)
	}
	if _, e := os.Stat(cfg.seedJSON); e != nil {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("seed dataset %q is missing: %v", cfg.seedJSON, e)
	}
	if fi, e := os.Stat(cfg.lightyBin); e != nil {
		return 0, 0, 0, 0, 0, 0, e
	} else {
		binaryMB = float64(fi.Size()) / (1024.0 * 1024.0)
	}
	logf(stderr, "binary_mb=%.2f", binaryMB)

	yangMS, err = measureYangParse(cfg, stderr)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("yang_parse_ms: %w", err)
	}
	logf(stderr, "yang_parse_ms=%.2f (median of %d)", yangMS, cfg.repeat)

	startupMS, err = measureStartup(cfg, stderr)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("startup: %w", err)
	}
	logf(stderr, "startup_ms=%.2f (median of %d)", startupMS, cfg.repeat)

	netconfRPS, restconfRPS, rssMB, err = measureLoad(cfg, stderr)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, fmt.Errorf("load: %w", err)
	}
	logf(stderr, "rss_mb=%.2f (median of %d load samples), netconf_rps=%.0f (median of %d), restconf_rps=%.0f (median of %d)",
		rssMB, 2*cfg.loadRepeat, netconfRPS, cfg.loadRepeat, restconfRPS, cfg.loadRepeat)
	return startupMS, rssMB, binaryMB, netconfRPS, restconfRPS, yangMS, nil
}

// --- YANG validate timing ---

func stdoutLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func validateYangOutput(stdout, stderrText string, runErr error, phase string) error {
	if runErr != nil {
		detail := strings.TrimSpace(stderrText)
		if detail == "" {
			detail = strings.TrimSpace(stdout)
		}
		return fmt.Errorf("`yang validate` failed during %s (%v): %s", phase, runErr, detail)
	}
	lines := stdoutLines(stdout)
	if len(lines) != 1 {
		return fmt.Errorf("`yang validate` %s stdout must be exactly one line 'OK modules=<n> module-set-id=<64 hex>', got %q", phase, stdout)
	}
	m := yangOKRe.FindStringSubmatch(lines[0])
	if m == nil {
		return fmt.Errorf("`yang validate` %s stdout does not match 'OK modules=<n> module-set-id=<64 hex>': %q", phase, lines[0])
	}
	n, _ := strconv.Atoi(m[1])
	if n <= 0 {
		return fmt.Errorf("`yang validate` %s reported 0 modules", phase)
	}
	return nil
}

func runYangOnce(cfg config) (time.Duration, error) {
	cmd := exec.Command(cfg.lightyBin, "yang", "validate", "--models", cfg.models)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	t0 := time.Now()
	err := cmd.Run()
	elapsed := time.Since(t0)
	if verr := validateYangOutput(out.String(), errBuf.String(), err, "run"); verr != nil {
		return 0, verr
	}
	return elapsed, nil
}

func measureYangParse(cfg config, stderr io.Writer) (float64, error) {
	if _, err := runYangOnce(cfg); err != nil {
		return 0, fmt.Errorf("warm-up: %w", err)
	}
	samples := make([]float64, 0, cfg.repeat)
	for i := 0; i < cfg.repeat; i++ {
		d, err := runYangOnce(cfg)
		if err != nil {
			return 0, fmt.Errorf("run %d: %w", i+1, err)
		}
		ms := float64(d) / float64(time.Millisecond)
		samples = append(samples, ms)
		logf(stderr, "yang_parse_ms[%d/%d] %.2f ms", i+1, cfg.repeat, ms)
	}
	return median(samples), nil
}

// --- server lifecycle ---

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuffer) tail(n int) string {
	s := b.String()
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

type serverProcess struct {
	cmd          *exec.Cmd
	stdout       <-chan string
	stderr       *lockedBuffer
	waitCh       chan error
	startedAt    time.Time
	netconfAddr  string
	restconfAddr string
	exited       bool
	exitErr      error
	startupMS    float64
}

func spawnServer(cfg config) (*serverProcess, error) {
	cmd := exec.Command(cfg.lightyBin,
		"serve",
		"--models", cfg.models,
		"--netconf-addr", cfg.netconfAddr,
		"--restconf-addr", cfg.restconfAddr,
		"--username", cfg.username,
		"--password", cfg.password,
	)
	// Disable complete-document response caching in the benchmark server so
	// repeated identical GET/get-config load runs exercise codec/datastore
	// work instead of measuring cache hits (audit finding round 10).
	cmd.Env = append(os.Environ(), "LIGHTY_DISABLE_ENCODE_CACHE=1")
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrBuf := &lockedBuffer{}
	cmd.Stderr = stderrBuf
	sp := &serverProcess{
		cmd:          cmd,
		stderr:       stderrBuf,
		netconfAddr:  cfg.netconfAddr,
		restconfAddr: cfg.restconfAddr,
		waitCh:       make(chan error, 1),
	}
	lines := make(chan string, 16)
	sp.stdout = lines
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("spawn %s serve: %w", cfg.lightyBin, err)
	}
	sp.startedAt = time.Now()
	go func() {
		sc := bufio.NewScanner(stdoutPipe)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	go func() {
		sp.waitCh <- cmd.Wait()
	}()
	return sp, nil
}

func (sp *serverProcess) recordExit(err error) {
	if sp.exited {
		return
	}
	sp.exited = true
	sp.exitErr = err
}

func (sp *serverProcess) waitExit(timeout time.Duration) (error, bool) {
	if sp.exited {
		return sp.exitErr, true
	}
	select {
	case err := <-sp.waitCh:
		sp.recordExit(err)
		return sp.exitErr, true
	case <-time.After(timeout):
		return nil, false
	}
}

func dialable(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (sp *serverProcess) killAndWait() {
	if sp.exited {
		return
	}
	_ = sp.cmd.Process.Kill()
	_, _ = sp.waitExit(5 * time.Second)
}

func (sp *serverProcess) stop() error {
	if sp.exited {
		if sp.exitErr != nil {
			return fmt.Errorf("server exited with %v\nstderr:\n%s", sp.exitErr, sp.stderr.tail(2000))
		}
		return nil
	}
	if err := sp.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		sp.killAndWait()
		return fmt.Errorf("signal SIGTERM: %w", err)
	}
	err, ok := sp.waitExit(defaultShutdownWait)
	if !ok {
		sp.killAndWait()
		return fmt.Errorf("server did not exit within %s after SIGTERM\nstderr:\n%s", defaultShutdownWait, sp.stderr.tail(2000))
	}
	if err != nil {
		return fmt.Errorf("server exited with %v after SIGTERM\nstderr:\n%s", err, sp.stderr.tail(2000))
	}
	return nil
}

func waitReady(sp *serverProcess, cfg config) error {
	deadline := sp.startedAt.Add(cfg.readyTimeout)
	portCh := make(chan time.Duration, 1)
	stopPoll := make(chan struct{})
	go func() {
		var netOK, restOK bool
		for {
			select {
			case <-stopPoll:
				return
			default:
			}
			if !netOK {
				netOK = dialable(sp.netconfAddr)
			}
			if !restOK {
				restOK = dialable(sp.restconfAddr)
			}
			if netOK && restOK {
				portCh <- time.Since(sp.startedAt)
				return
			}
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	defer close(stopPoll)

	ready := false
	var portReady time.Duration
	for !(ready && portReady > 0) {
		if time.Now().After(deadline) {
			sp.killAndWait()
			return fmt.Errorf("server not ready within %s (READY=%v, ports=%v)\nstderr:\n%s", cfg.readyTimeout, ready, portReady > 0, sp.stderr.tail(2000))
		}
		select {
		case line, ok := <-sp.stdout:
			if !ok {
				err, _ := sp.waitExit(500 * time.Millisecond)
				return fmt.Errorf("server exited before LIGHTY READY and ports were ready (exit=%v, READY=%v, ports=%v)\nstderr:\n%s", errString(err), ready, portReady > 0, sp.stderr.tail(2000))
			}
			if line != "LIGHTY READY" {
				sp.killAndWait()
				return fmt.Errorf("unexpected stdout line before LIGHTY READY: %q\nstderr:\n%s", line, sp.stderr.tail(2000))
			}
			ready = true
		case d := <-portCh:
			portReady = d
		case <-time.After(20 * time.Millisecond):
		}
	}
	sp.startupMS = float64(portReady) / float64(time.Millisecond)
	return nil
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func startAndWait(cfg config) (*serverProcess, error) {
	sp, err := spawnServer(cfg)
	if err != nil {
		return nil, err
	}
	if err := waitReady(sp, cfg); err != nil {
		return nil, err
	}
	return sp, nil
}

func readVmRSSMB(pid int) (float64, error) {
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, fmt.Errorf("open /proc/%d/status: %w", pid, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			kb, err := strconv.Atoi(fields[1])
			if err != nil {
				return 0, fmt.Errorf("parse VmRSS %q: %w", line, err)
			}
			return float64(kb) / 1024.0, nil
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	return 0, fmt.Errorf("VmRSS not found in /proc/%d/status", pid)
}

func measureStartup(cfg config, stderr io.Writer) (float64, error) {
	startups := make([]float64, 0, cfg.repeat)
	for i := 0; i < cfg.repeat; i++ {
		sp, err := startAndWait(cfg)
		if err != nil {
			return 0, fmt.Errorf("run %d: %w", i+1, err)
		}
		stopErr := sp.stop()
		if stopErr != nil {
			return 0, fmt.Errorf("run %d: %w", i+1, stopErr)
		}
		startups = append(startups, sp.startupMS)
		logf(stderr, "startup[%d/%d] %.2f ms", i+1, cfg.repeat, sp.startupMS)
	}
	return median(startups), nil
}

// --- load measurements ---

func putSeed(cfg config, stderr io.Writer) error {
	body, err := os.ReadFile(cfg.seedJSON)
	if err != nil {
		return fmt.Errorf("read seed %q: %w", cfg.seedJSON, err)
	}
	if !json.Valid(body) {
		return fmt.Errorf("seed %q is not valid JSON", cfg.seedJSON)
	}
	url := "http://" + cfg.restconfAddr + cfg.seedPath
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build seed PUT %s: %w", url, err)
	}
	req.SetBasicAuth(cfg.username, cfg.password)
	req.Header.Set("Content-Type", "application/yang-data+json")
	req.Header.Set("Accept", "application/yang-data+json")
	tr := &http.Transport{Proxy: nil}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("seed PUT %s failed: %w", url, err)
	}
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("seed PUT %s returned HTTP %d: %s", url, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	logf(stderr, "seeded %s (%d bytes) -> HTTP %d", cfg.seedPath, len(body), resp.StatusCode)
	return nil
}

func runLoadgen(cfg config, protocol string, stderr io.Writer) (float64, error) {
	workers := cfg.restconfWorkers
	target := cfg.restconfAddr
	if protocol == "netconf" {
		workers = cfg.netconfWorkers
		target = cfg.netconfAddr
	}
	args := []string{
		"--protocol", protocol,
		"--target", target,
		"--path", cfg.restPath,
		"--workers", strconv.Itoa(workers),
		"--warmup", cfg.warmup.String(),
		"--duration", cfg.duration.String(),
		"--username", cfg.username,
		"--password", cfg.password,
		"--expect-hostname", cfg.expectHostname,
		"--expect-interfaces", strconv.Itoa(cfg.expectInterfaces),
	}
	timeout := cfg.warmup + cfg.duration + 30*time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.loadgenBin, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return 0, fmt.Errorf("loadgen %s timed out after %s", protocol, timeout)
	}
	if err != nil {
		return 0, fmt.Errorf("loadgen %s failed (%v)\nstdout: %s\nstderr: %s", protocol, err, strings.TrimSpace(outBuf.String()), strings.TrimSpace(errBuf.String()))
	}
	lines := stdoutLines(outBuf.String())
	if len(lines) != 1 {
		return 0, fmt.Errorf("loadgen %s stdout must be exactly one line 'rps=<float> ok=<n> errors=<n> seconds=<s>', got %q", protocol, outBuf.String())
	}
	line := lines[0]
	m := loadgenRe.FindStringSubmatch(line)
	if m == nil {
		return 0, fmt.Errorf("loadgen %s stdout does not match 'rps=<float> ok=<n> errors=<n> seconds=<s>': %q", protocol, line)
	}
	rps, err1 := strconv.ParseFloat(m[1], 64)
	ok, err2 := strconv.ParseInt(m[2], 10, 64)
	errs, err3 := strconv.ParseInt(m[3], 10, 64)
	seconds, err4 := strconv.ParseFloat(m[4], 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return 0, fmt.Errorf("loadgen %s malformed result line: %q", protocol, line)
	}
	if errs != 0 {
		return 0, fmt.Errorf("loadgen %s reported errors=%d: %s", protocol, errs, line)
	}
	if ok <= 0 || rps <= 0 || seconds <= 0 {
		return 0, fmt.Errorf("loadgen %s reported invalid counters: %s", protocol, line)
	}
	logf(stderr, "loadgen %s (workers=%d): %s", protocol, workers, line)
	return rps, nil
}

func measureLoad(cfg config, stderr io.Writer) (float64, float64, float64, error) {
	sp, err := startAndWait(cfg)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("start server: %w", err)
	}
	netRPS := make([]float64, 0, cfg.loadRepeat)
	restRPS := make([]float64, 0, cfg.loadRepeat)
	rssSamples := make([]float64, 0, 2*cfg.loadRepeat)
	var measureErr error
	sampleRSS := func(label string) {
		if cfg.rssSettle > 0 {
			time.Sleep(cfg.rssSettle)
		}
		rss, rerr := readVmRSSMB(sp.cmd.Process.Pid)
		if rerr != nil {
			if measureErr == nil {
				measureErr = fmt.Errorf("%s rss: %w", label, rerr)
			}
			return
		}
		rssSamples = append(rssSamples, rss)
		logf(stderr, "%s serving rss %.2f MiB", label, rss)
	}
	if err := putSeed(cfg, stderr); err != nil {
		measureErr = err
	} else {
		for i := 0; i < cfg.loadRepeat; i++ {
			v, err := runLoadgen(cfg, "netconf", stderr)
			if err != nil {
				measureErr = err
				break
			}
			netRPS = append(netRPS, v)
			logf(stderr, "netconf_rps[%d/%d] %.0f", i+1, cfg.loadRepeat, v)
			sampleRSS(fmt.Sprintf("netconf[%d/%d]", i+1, cfg.loadRepeat))
			if measureErr != nil {
				break
			}
		}
		if measureErr == nil {
			for i := 0; i < cfg.loadRepeat; i++ {
				v, err := runLoadgen(cfg, "restconf", stderr)
				if err != nil {
					measureErr = err
					break
				}
				restRPS = append(restRPS, v)
				logf(stderr, "restconf_rps[%d/%d] %.0f", i+1, cfg.loadRepeat, v)
				sampleRSS(fmt.Sprintf("restconf[%d/%d]", i+1, cfg.loadRepeat))
				if measureErr != nil {
					break
				}
			}
		}
	}
	stopErr := sp.stop()
	if measureErr != nil {
		return 0, 0, 0, measureErr
	}
	if stopErr != nil {
		return 0, 0, 0, stopErr
	}
	if len(rssSamples) == 0 {
		return 0, 0, 0, fmt.Errorf("no serving RSS samples collected")
	}
	return median(netRPS), median(restRPS), median(rssSamples), nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
