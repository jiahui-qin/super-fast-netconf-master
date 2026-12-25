package main

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperProcess is the fake lighty/loadgen process used by the
// orchestrator tests. It is a no-op in a normal test run and is re-executed
// through small wrapper scripts with FAKE_ROLE set.
func TestHelperProcess(t *testing.T) {
	role := os.Getenv("FAKE_ROLE")
	if role == "" {
		return
	}
	sep := -1
	for i, a := range os.Args {
		if a == "--" {
			sep = i
			break
		}
	}
	var args []string
	if sep >= 0 && sep+1 < len(os.Args) {
		args = os.Args[sep+1:]
	}
	switch role {
	case "lighty":
		fakeLighty(args)
	case "loadgen":
		fakeLoadgen(args)
	default:
		fmt.Fprintf(os.Stderr, "fake: unknown role %q\n", role)
		os.Exit(2)
	}
	os.Exit(0)
}

func fakeLighty(args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "fake lighty: missing command")
		os.Exit(2)
	}
	switch args[0] {
	case "yang":
		mode := os.Getenv("FAKE_YANG_MODE")
		switch mode {
		case "fail":
			fmt.Fprintln(os.Stderr, "fake yang: model error")
			os.Exit(1)
		case "badline":
			fmt.Println("OK modules=1 module-set-id=dummy")
			return
		case "extra":
			fmt.Println("OK modules=1 module-set-id=" + strings.Repeat("a", 64))
			fmt.Println("extra line")
			return
		case "zero":
			fmt.Println("OK modules=0 module-set-id=" + strings.Repeat("a", 64))
			return
		}
		fmt.Println("OK modules=3 module-set-id=" + strings.Repeat("a", 64))
		return
	case "serve":
		fakeServe(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "fake lighty: unknown command %q\n", args[0])
		os.Exit(2)
	}
}

func argValue(args []string, flagName string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flagName {
			return args[i+1]
		}
	}
	return ""
}

func fakeServe(args []string) {
	if os.Getenv("FAKE_SERVE_EXIT") == "1" {
		fmt.Fprintln(os.Stderr, "fake serve: bind failure")
		os.Exit(1)
	}
	netAddr := argValue(args, "--netconf-addr")
	restAddr := argValue(args, "--restconf-addr")
	netLn, err := net.Listen("tcp", netAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake serve: netconf listen: %v\n", err)
		os.Exit(1)
	}
	restLn, err := net.Listen("tcp", restAddr)
	if err != nil {
		netLn.Close()
		fmt.Fprintf(os.Stderr, "fake serve: restconf listen: %v\n", err)
		os.Exit(1)
	}
	// Drain probe connections on the NETCONF listener.
	go func() {
		for {
			c, err := netLn.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	seedFail := os.Getenv("FAKE_SEED_FAIL") == "1"
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && seedFail {
			http.Error(w, "fake seed rejection", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(restLn)

	if noise := os.Getenv("FAKE_SERVE_NOISE"); noise != "" {
		fmt.Println(noise)
	}
	ready := os.Getenv("FAKE_READY_TEXT")
	if ready == "" {
		ready = "LIGHTY READY"
	}
	fmt.Println(ready)
	os.Stdout.Sync()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	<-sig
	netLn.Close()
	_ = srv.Close()
}

func fakeLoadgen(args []string) {
	if os.Getenv("FAKE_LOADGEN_EXIT") == "1" {
		fmt.Fprintln(os.Stderr, "fake loadgen: failure")
		os.Exit(1)
	}
	line := os.Getenv("FAKE_LOADGEN_LINE")
	if line == "" {
		line = "rps=4321.00 ok=100 errors=0 seconds=0.231"
	}
	fmt.Println(line)
}

func makeWrapper(t *testing.T, dir, name, role string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	path := filepath.Join(dir, name)
	script := fmt.Sprintf("#!/bin/sh\nFAKE_ROLE=%s exec '%s' -test.run='^TestHelperProcess$' -- \"$@\"\n", role, exe)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}
	return path
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

type fakeEnv struct {
	lighty  string
	loadgen string
	args    []string
}

func newFakeEnv(t *testing.T) fakeEnv {
	t.Helper()
	dir := t.TempDir()
	lighty := makeWrapper(t, dir, "lighty", "lighty")
	loadgen := makeWrapper(t, dir, "loadgen", "loadgen")
	netPort := freePort(t)
	restPort := freePort(t)
	for restPort == netPort {
		restPort = freePort(t)
	}
	models, err := filepath.Abs(filepath.Join("..", "models"))
	if err != nil {
		t.Fatal(err)
	}
	seed, err := filepath.Abs(filepath.Join("data", "seed.json"))
	if err != nil {
		t.Fatal(err)
	}
	return fakeEnv{
		lighty:  lighty,
		loadgen: loadgen,
		args: []string{
			"--lighty-bin", lighty,
			"--loadgen-bin", loadgen,
			"--models", models,
			"--netconf-addr", fmt.Sprintf("127.0.0.1:%d", netPort),
			"--restconf-addr", fmt.Sprintf("127.0.0.1:%d", restPort),
			"--seed-json", seed,
			"--repeat", "2",
			"--load-repeat", "2",
			"--warmup", "10ms",
			"--duration", "40ms",
			"--netconf-workers", "1",
			"--restconf-workers", "1",
			"--ready-timeout", "2s",
			"--rss-settle", "5ms",
		},
	}
}

func TestMedian(t *testing.T) {
	if got := median([]float64{3, 1, 2}); got != 2 {
		t.Fatalf("median odd = %v", got)
	}
	if got := median([]float64{4, 1, 3, 2}); got != 2.5 {
		t.Fatalf("median even = %v", got)
	}
	if got := median([]float64{7}); got != 7 {
		t.Fatalf("median single = %v", got)
	}
	if got := median(nil); got != 0 {
		t.Fatalf("median empty = %v", got)
	}
}

func TestValidateYangOutput(t *testing.T) {
	good := "OK modules=4 module-set-id=" + strings.Repeat("a", 64) + "\n"
	if err := validateYangOutput(good, "", nil, "test"); err != nil {
		t.Fatalf("good output rejected: %v", err)
	}
	cases := []struct {
		name   string
		stdout string
		stderr string
		runErr error
	}{
		{"exit error", "", "model error", fmt.Errorf("exit status 1")},
		{"empty", "", "", nil},
		{"two lines", good + "extra\n", "", nil},
		{"short id", "OK modules=4 module-set-id=abcd\n", "", nil},
		{"uppercase id", "OK modules=4 module-set-id=" + strings.Repeat("A", 64) + "\n", "", nil},
		{"wrong words", "OK modules=4 set-id=" + strings.Repeat("a", 64) + "\n", "", nil},
		{"zero modules", "OK modules=0 module-set-id=" + strings.Repeat("a", 64) + "\n", "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateYangOutput(tc.stdout, tc.stderr, tc.runErr, "test"); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestRunHappyPath(t *testing.T) {
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	if code != 0 {
		t.Fatalf("run exit = %d\nstderr:\n%s\nstdout:\n%s", code, errOut.String(), out.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 7 {
		t.Fatalf("stdout lines = %d, want 6 METRIC + BENCH OK:\n%s", len(lines), out.String())
	}
	wantNames := []string{"startup_ms", "rss_mb", "binary_mb", "netconf_rps", "restconf_rps", "yang_parse_ms"}
	vals := map[string]float64{}
	for i, want := range wantNames {
		prefix := "METRIC " + want + "="
		if !strings.HasPrefix(lines[i], prefix) {
			t.Fatalf("line %d = %q, want prefix %q", i, lines[i], prefix)
		}
		v, err := strconv.ParseFloat(strings.TrimPrefix(lines[i], prefix), 64)
		if err != nil {
			t.Fatalf("parse %q: %v", lines[i], err)
		}
		vals[want] = v
	}
	if lines[6] != "BENCH OK" {
		t.Fatalf("last line = %q, want BENCH OK", lines[6])
	}
	for _, name := range []string{"startup_ms", "rss_mb"} {
		if vals[name] <= 0 {
			t.Errorf("%s = %v, want > 0", name, vals[name])
		}
	}
	// binary_mb is the wrapper script size in the test (may round to 0.00).
	if vals["binary_mb"] < 0 {
		t.Errorf("binary_mb = %v, want >= 0", vals["binary_mb"])
	}
	if vals["yang_parse_ms"] <= 0 {
		t.Errorf("yang_parse_ms = %v, want > 0", vals["yang_parse_ms"])
	}
	if vals["netconf_rps"] != 4321 || vals["restconf_rps"] != 4321 {
		t.Errorf("rps = %v / %v, want 4321", vals["netconf_rps"], vals["restconf_rps"])
	}
	for _, want := range []string{"seeded /restconf/data/example-system:system", "loadgen netconf (workers=1): rps=4321.00 ok=100 errors=0 seconds=0.231", "loadgen restconf (workers=1)"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, errOut.String())
		}
	}
}

func assertRunFailsNoMetrics(t *testing.T, code int, out, errOut string, wantErrSubstr string) {
	t.Helper()
	if code == 0 {
		t.Fatalf("run exit = 0, want non-zero\nstdout: %q\nstderr: %q", out, errOut)
	}
	if strings.Contains(out, "METRIC ") || strings.Contains(out, "BENCH OK") {
		t.Fatalf("failed run printed metrics/stdout: %q", out)
	}
	if wantErrSubstr != "" && !strings.Contains(errOut, wantErrSubstr) {
		t.Fatalf("stderr = %q, want substring %q", errOut, wantErrSubstr)
	}
}

func TestRunYangFailureNoMetrics(t *testing.T) {
	t.Setenv("FAKE_YANG_MODE", "fail")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "yang")
}

func TestRunYangBadLineNoMetrics(t *testing.T) {
	t.Setenv("FAKE_YANG_MODE", "badline")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "module-set-id")
}

func TestRunYangExtraLineNoMetrics(t *testing.T) {
	t.Setenv("FAKE_YANG_MODE", "extra")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "exactly one line")
}

func TestRunServeNoiseNoMetrics(t *testing.T) {
	t.Setenv("FAKE_SERVE_NOISE", "noise before ready")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "unexpected stdout line")
}

func TestRunServePaddedReadyNoMetrics(t *testing.T) {
	t.Setenv("FAKE_READY_TEXT", " LIGHTY READY")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "LIGHTY READY")
}

func TestRunServeExitNoMetrics(t *testing.T) {
	t.Setenv("FAKE_SERVE_EXIT", "1")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "LIGHTY READY")
}

func TestRunSeedFailureNoMetrics(t *testing.T) {
	t.Setenv("FAKE_SEED_FAIL", "1")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "seed PUT")
}

func TestRunLoadgenExitFailureNoMetrics(t *testing.T) {
	t.Setenv("FAKE_LOADGEN_EXIT", "1")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "loadgen netconf failed")
}

func TestRunLoadgenErrorsLineNoMetrics(t *testing.T) {
	t.Setenv("FAKE_LOADGEN_LINE", "rps=10.00 ok=5 errors=1 seconds=0.5")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "errors=1")
}

func TestRunLoadgenMalformedLineNoMetrics(t *testing.T) {
	t.Setenv("FAKE_LOADGEN_LINE", "rps=10.00 ok=5 errors=0")
	env := newFakeEnv(t)
	var out, errOut bytes.Buffer
	code := run(env.args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "does not match")
}

func TestRunMissingBinaryFails(t *testing.T) {
	env := newFakeEnv(t)
	args := append([]string{}, env.args...)
	for i := 0; i < len(args); i++ {
		if args[i] == "--loadgen-bin" {
			args[i+1] = filepath.Join(t.TempDir(), "does-not-exist")
		}
	}
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	assertRunFailsNoMetrics(t, code, out.String(), errOut.String(), "loadgen binary not found")
}

func TestRunUsageErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"--unknown-flag"}, &out, &errOut); code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"--repeat", "0"}, &out, &errOut); code != 2 {
		t.Fatalf("repeat 0 exit = %d, want 2", code)
	}
	out.Reset()
	errOut.Reset()
	if code := run([]string{"--help"}, &out, &errOut); code != 0 {
		t.Fatalf("help exit = %d, want 0", code)
	}
	if out.Len() != 0 {
		t.Fatalf("help wrote stdout %q", out.String())
	}
}

// Ensure the test helper's fake server terminates promptly on SIGTERM (guards
// against hangs in the happy-path test).
func TestHelperProcessTerminatesOnSignal(t *testing.T) {
	env := newFakeEnv(t)
	sp, err := spawnServer(config{
		lightyBin:    env.lighty,
		models:       "models",
		netconfAddr:  argValue(env.args, "--netconf-addr"),
		restconfAddr: argValue(env.args, "--restconf-addr"),
		username:     "admin",
		password:     "admin",
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if dialable(sp.netconfAddr) && dialable(sp.restconfAddr) {
			break
		}
		if time.Now().After(deadline) {
			sp.killAndWait()
			t.Fatal("fake server ports not dialable")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := sp.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal: %v", err)
	}
	err, ok := sp.waitExit(2 * time.Second)
	if !ok || err != nil {
		t.Fatalf("fake server did not exit 0 after SIGTERM: ok=%v err=%v", ok, err)
	}
}
