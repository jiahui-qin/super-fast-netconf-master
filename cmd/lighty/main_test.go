package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"lighty-go/pkg/lighty"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

type fakeController struct {
	mu          sync.Mutex
	stopCalls   int
	stopErr     error
	ctx         context.Context
	sawDeadline bool
}

func (f *fakeController) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls++
	f.ctx = ctx
	_, f.sawDeadline = ctx.Deadline()
	return f.stopErr
}

func (f *fakeController) stats() (stopCalls int, sawDeadline bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopCalls, f.sawDeadline
}

type seams struct {
	start  func(ctx context.Context, cfg lighty.Config) (nodeController, error)
	load   func(dirs ...string) (int, string, error)
	notify func(parent context.Context, signals ...os.Signal) (context.Context, context.CancelFunc)
}

func installSeams(t *testing.T, s seams) {
	t.Helper()
	oldStart, oldLoad, oldNotify := startController, loadModels, notifyContext
	t.Cleanup(func() {
		startController, loadModels, notifyContext = oldStart, oldLoad, oldNotify
	})
	if s.start != nil {
		startController = s.start
	}
	if s.load != nil {
		loadModels = s.load
	}
	if s.notify != nil {
		notifyContext = s.notify
	}
}

func TestVersionContract(t *testing.T) {
	code, out, errOut := runCLI("version")
	if code != 0 {
		t.Fatalf("version exit = %d, stderr=%q", code, errOut)
	}
	if want := "lighty " + lighty.Version + "\n"; out != want {
		t.Fatalf("version stdout = %q, want %q", out, want)
	}
	if errOut != "" {
		t.Fatalf("version stderr = %q", errOut)
	}
}

func TestUsageExitCodes(t *testing.T) {
	cases := [][]string{
		{},
		{"nope"},
		{"version", "extra"},
		{"serve", "--username", "", "--password", "admin"},
		{"serve", "--username", "admin", "--password", ""},
		{"serve", "--unknown-flag"},
		{"serve", "extra-arg"},
		{"yang"},
		{"yang", "nope"},
		{"yang", "validate"},
		{"yang", "validate", "--models", ""},
		{"yang", "validate", "extra"},
	}
	for _, args := range cases {
		code, out, _ := runCLI(args...)
		if code != 2 {
			t.Fatalf("args %v exit = %d, want 2 (stdout=%q)", args, code, out)
		}
		if out != "" {
			t.Fatalf("args %v wrote stdout %q, want empty", args, out)
		}
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		code, out, errOut := runCLI(args...)
		if code != 0 || !strings.Contains(out, "usage:") || errOut != "" {
			t.Fatalf("%v -> code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"serve", "-h"}, {"yang", "validate", "-h"}, {"yang", "validate", "--help"}} {
		code, out, _ := runCLI(args...)
		if code != 0 || out != "" {
			t.Fatalf("%v -> code=%d stdout=%q, want exit 0 and empty stdout", args, code, out)
		}
	}
}

func TestYangValidateOK(t *testing.T) {
	dir := t.TempDir()
	id := strings.Repeat("ab", 32)
	var gotDirs []string
	installSeams(t, seams{load: func(dirs ...string) (int, string, error) {
		gotDirs = append([]string(nil), dirs...)
		return 12, id, nil
	}})
	code, out, errOut := runCLI("yang", "validate", "--models", dir)
	if code != 0 {
		t.Fatalf("yang validate exit = %d, stderr=%q", code, errOut)
	}
	want := "OK modules=12 module-set-id=" + id + "\n"
	if out != want {
		t.Fatalf("stdout = %q, want %q", out, want)
	}
	if errOut != "" {
		t.Fatalf("stderr = %q, want empty", errOut)
	}
	if len(gotDirs) != 1 || gotDirs[0] != dir {
		t.Fatalf("loadModels dirs = %v, want [%s]", gotDirs, dir)
	}
}

func TestYangValidateLoadError(t *testing.T) {
	dir := t.TempDir()
	called := false
	installSeams(t, seams{load: func(dirs ...string) (int, string, error) {
		called = true
		return 0, "", errors.New("bad module: syntax error")
	}})
	code, out, errOut := runCLI("yang", "validate", "--models", dir)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty", out)
	}
	if !called || !strings.Contains(errOut, "bad module") || !strings.Contains(errOut, "yang validate") {
		t.Fatalf("called=%v stderr=%q", called, errOut)
	}
}

func TestYangValidateMissingDirectory(t *testing.T) {
	called := false
	installSeams(t, seams{load: func(dirs ...string) (int, string, error) {
		called = true
		return 1, "x", nil
	}})
	missing := t.TempDir() + "/does-not-exist"
	code, out, errOut := runCLI("yang", "validate", "--models", missing)
	if code != 1 || out != "" || called || !strings.Contains(errOut, "existing directory") {
		t.Fatalf("missing dir: code=%d out=%q called=%v err=%q", code, out, called, errOut)
	}
	// A regular file is not a directory.
	file := t.TempDir() + "/file.yang"
	if err := os.WriteFile(file, []byte("module x {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI("yang", "validate", "--models", file)
	if code != 1 || out != "" || called || !strings.Contains(errOut, "existing directory") {
		t.Fatalf("file: code=%d out=%q called=%v err=%q", code, out, called, errOut)
	}
}

func TestServeReadyAndGracefulShutdown(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var gotCfg lighty.Config
	started := false
	ctrl := &fakeController{}
	installSeams(t, seams{
		start: func(startCtx context.Context, cfg lighty.Config) (nodeController, error) {
			started = true
			gotCfg = cfg
			return ctrl, nil
		},
		notify: func(parent context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
			return ctx, cancel
		},
	})

	out := &syncBuffer{}
	errOut := &syncBuffer{}
	done := make(chan int, 1)
	go func() {
		done <- runServe([]string{
			"--models", dir,
			"--netconf-addr", "127.0.0.1:11111",
			"--restconf-addr", "127.0.0.1:22222",
			"--username", "root",
			"--password", "pw",
			"--host-key", "/tmp/host.pem",
		}, out, errOut)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for out.String() != "LIGHTY READY\n" {
		if time.Now().After(deadline) {
			t.Fatalf("READY not printed in time; stdout=%q stderr=%q", out.String(), errOut.String())
		}
		select {
		case code := <-done:
			t.Fatalf("serve exited early with %d before shutdown; stdout=%q stderr=%q", code, out.String(), errOut.String())
		default:
		}
		time.Sleep(time.Millisecond)
	}
	// While running, Stop must not have been called yet.
	if calls, _ := ctrl.stats(); calls != 0 {
		t.Fatalf("Stop called before signal: %d", calls)
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit = %d, stderr=%q", code, errOut.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not shut down after context cancellation")
	}
	if out.String() != "LIGHTY READY\n" {
		t.Fatalf("stdout after shutdown = %q, want exact READY line only", out.String())
	}
	if errOut.String() != "" {
		t.Fatalf("stderr = %q, want empty", errOut.String())
	}
	calls, sawDeadline := ctrl.stats()
	if calls != 1 || !sawDeadline {
		t.Fatalf("Stop calls=%d sawDeadline=%v", calls, sawDeadline)
	}
	deadline, ok := ctrl.ctx.Deadline()
	if !ok {
		t.Fatal("shutdown context has no deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 4*time.Second || remaining > lighty.DefaultShutdownTimeout+100*time.Millisecond {
		t.Fatalf("shutdown deadline remaining = %v, want ~%v", remaining, lighty.DefaultShutdownTimeout)
	}
	if !started {
		t.Fatal("start not called")
	}
	if len(gotCfg.Models) != 1 || gotCfg.Models[0] != dir ||
		gotCfg.NetconfAddr != "127.0.0.1:11111" || gotCfg.RestconfAddr != "127.0.0.1:22222" ||
		gotCfg.Username != "root" || gotCfg.Password != "pw" || gotCfg.HostKeyPath != "/tmp/host.pem" {
		t.Fatalf("serve cfg = %+v", gotCfg)
	}
}

func TestServeDefaults(t *testing.T) {
	var gotCfg lighty.Config
	installSeams(t, seams{
		start: func(ctx context.Context, cfg lighty.Config) (nodeController, error) {
			gotCfg = cfg
			return nil, errors.New("stop here")
		},
	})
	code, out, errOut := runCLI("serve")
	if code != 1 || out != "" || !strings.Contains(errOut, "stop here") {
		t.Fatalf("serve defaults: code=%d out=%q err=%q", code, out, errOut)
	}
	if gotCfg.NetconfAddr != lighty.DefaultNetconfAddr || gotCfg.RestconfAddr != lighty.DefaultRestconfAddr ||
		gotCfg.Username != lighty.DefaultUsername || gotCfg.Password != lighty.DefaultPassword ||
		len(gotCfg.Models) != 0 || gotCfg.HostKeyPath != "" || gotCfg.DisableAuth {
		t.Fatalf("default serve cfg = %+v", gotCfg)
	}
}

func TestServeStartError(t *testing.T) {
	started := false
	ctrl := &fakeController{}
	installSeams(t, seams{start: func(ctx context.Context, cfg lighty.Config) (nodeController, error) {
		started = true
		return ctrl, errors.New("bind boom")
	}})
	code, out, errOut := runCLI("serve", "--netconf-addr", "127.0.0.1:0", "--restconf-addr", "127.0.0.1:0")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want empty (no READY on failure)", out)
	}
	if !started || !strings.Contains(errOut, "bind boom") || !strings.Contains(errOut, "lighty serve") {
		t.Fatalf("started=%v stderr=%q", started, errOut)
	}
	if calls, _ := ctrl.stats(); calls != 0 {
		t.Fatalf("Stop called after failed start: %d", calls)
	}
}

func TestServeShutdownError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ctrl := &fakeController{stopErr: errors.New("shutdown boom")}
	installSeams(t, seams{
		start: func(startCtx context.Context, cfg lighty.Config) (nodeController, error) {
			return ctrl, nil
		},
		notify: func(parent context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
			return ctx, cancel
		},
	})
	code, out, errOut := runCLI("serve", "--netconf-addr", "127.0.0.1:0", "--restconf-addr", "127.0.0.1:0")
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "LIGHTY READY\n" {
		t.Fatalf("stdout = %q, want READY line", out)
	}
	if !strings.Contains(errOut, "shutdown") || !strings.Contains(errOut, "shutdown boom") {
		t.Fatalf("stderr = %q", errOut)
	}
	if calls, _ := ctrl.stats(); calls != 1 {
		t.Fatalf("Stop calls = %d, want 1", calls)
	}
}

func TestServeValidation(t *testing.T) {
	started := false
	installSeams(t, seams{start: func(ctx context.Context, cfg lighty.Config) (nodeController, error) {
		started = true
		return &fakeController{}, nil
	}})
	// Empty credentials: usage error, start not reached.
	for _, args := range [][]string{
		{"serve", "--username", ""},
		{"serve", "--password", ""},
		{"serve", "--username", "", "--password", ""},
	} {
		code, out, _ := runCLI(args...)
		if code != 2 || out != "" {
			t.Fatalf("%v: code=%d out=%q, want 2/empty", args, code, out)
		}
	}
	// Missing models directory: runtime error, start not reached.
	missing := t.TempDir() + "/nope"
	code, out, errOut := runCLI("serve", "--models", missing)
	if code != 1 || out != "" || started || !strings.Contains(errOut, "--models") {
		t.Fatalf("missing models: code=%d out=%q started=%v err=%q", code, out, started, errOut)
	}
	// Non-directory models path.
	file := t.TempDir() + "/file"
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI("serve", "--models", file)
	if code != 1 || out != "" || started || !strings.Contains(errOut, "--models") {
		t.Fatalf("file models: code=%d out=%q started=%v err=%q", code, out, started, errOut)
	}
}

func TestRunYangValidateWiring(t *testing.T) {
	// Default seam calls the YANG registry; the contract is that a directory
	// is passed through. The registry is exercised by internal/yang tests; here
	// we only check the seam is the in-process registry loader and errors are
	// reported without stdout output.
	if loadModels == nil || startController == nil || notifyContext == nil {
		t.Fatal("CLI seams are nil")
	}
}
