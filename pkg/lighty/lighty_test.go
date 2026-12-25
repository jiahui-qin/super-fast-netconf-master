package lighty

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/server"
)

func TestNormalizeConfigDefaults(t *testing.T) {
	cfg, err := normalizeConfig(Config{})
	if err != nil {
		t.Fatalf("normalizeConfig(zero) = %v", err)
	}
	if cfg.NetconfAddr != DefaultNetconfAddr || cfg.RestconfAddr != DefaultRestconfAddr {
		t.Fatalf("default addrs = %q / %q", cfg.NetconfAddr, cfg.RestconfAddr)
	}
	if cfg.Username != DefaultUsername || cfg.Password != DefaultPassword {
		t.Fatalf("default creds = %q / %q", cfg.Username, cfg.Password)
	}
}

func TestNormalizeConfigAuthRules(t *testing.T) {
	if _, err := normalizeConfig(Config{Username: "admin"}); err == nil {
		t.Fatal("username without password accepted")
	}
	if _, err := normalizeConfig(Config{Password: "admin"}); err == nil {
		t.Fatal("password without username accepted")
	}
	// DisableAuth ignores (and clears) credentials.
	cfg, err := normalizeConfig(Config{DisableAuth: true, Username: "admin", Password: "secret"})
	if err != nil {
		t.Fatalf("DisableAuth normalize = %v", err)
	}
	if cfg.Username != "" || cfg.Password != "" || !cfg.DisableAuth {
		t.Fatalf("DisableAuth cfg = %+v", cfg)
	}
	// Ephemeral listen addresses are preserved.
	cfg, err = normalizeConfig(Config{NetconfAddr: "127.0.0.1:0", RestconfAddr: "127.0.0.1:0"})
	if err != nil || cfg.NetconfAddr != "127.0.0.1:0" || cfg.RestconfAddr != "127.0.0.1:0" {
		t.Fatalf("ephemeral addrs = %+v, %v", cfg, err)
	}
}

func TestDefaultConfigAndBuilders(t *testing.T) {
	d := DefaultConfig()
	if d.NetconfAddr != DefaultNetconfAddr || d.RestconfAddr != DefaultRestconfAddr ||
		d.Username != DefaultUsername || d.Password != DefaultPassword || d.DisableAuth {
		t.Fatalf("DefaultConfig = %+v", d)
	}
	base := d
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := d.WithModels("a", "b").
		WithNetconfAddr("127.0.0.1:0").
		WithRestconfAddr("127.0.0.1:1").
		WithCredentials("u", "p").
		WithHostKeyPath("/tmp/key.pem").
		WithLogger(logger)
	if len(cfg.Models) != 2 || cfg.Models[0] != "a" || cfg.Models[1] != "b" {
		t.Fatalf("Models = %v", cfg.Models)
	}
	if cfg.NetconfAddr != "127.0.0.1:0" || cfg.RestconfAddr != "127.0.0.1:1" {
		t.Fatalf("addrs = %q / %q", cfg.NetconfAddr, cfg.RestconfAddr)
	}
	if cfg.Username != "u" || cfg.Password != "p" || cfg.HostKeyPath != "/tmp/key.pem" || cfg.Logger != logger {
		t.Fatalf("cfg = %+v", cfg)
	}
	if d.NetconfAddr != base.NetconfAddr || d.RestconfAddr != base.RestconfAddr ||
		d.Username != base.Username || d.Password != base.Password || d.DisableAuth != base.DisableAuth ||
		len(d.Models) != 0 || d.HostKeyPath != "" || d.Logger != nil {
		t.Fatalf("builder mutated receiver: %+v", d)
	}
	// WithModels replaces the list.
	if got := cfg.WithModels("c"); len(got.Models) != 1 || got.Models[0] != "c" {
		t.Fatalf("WithModels replace = %v", got.Models)
	}
	if got := cfg.WithModels(); len(got.Models) != 0 {
		t.Fatalf("WithModels empty = %v", got.Models)
	}
	if got := cfg.WithDisableAuth(); !got.DisableAuth {
		t.Fatal("WithDisableAuth did not set flag")
	}
	// Builder copies do not share the Models backing array.
	mutated := cfg.WithModels("x")
	mutated.Models[0] = "y"
	if cfg.Models[0] != "a" {
		t.Fatalf("Models backing array shared: %v", cfg.Models)
	}
}

type fakeRuntime struct {
	mu         sync.Mutex
	startErr   error
	closeErr   error
	startCalls int
	closeCalls int
	started    bool
	closed     bool
	svc        api.Services
	ncAddr     string
	rcAddr     string
	closeCtx   context.Context
}

func (f *fakeRuntime) Start(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalls++
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.startErr != nil {
		return f.startErr
	}
	f.started = true
	return nil
}

func (f *fakeRuntime) Close(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closeCalls++
	f.closed = true
	f.started = false
	f.closeCtx = ctx
	return f.closeErr
}

func (f *fakeRuntime) Services() api.Services { return f.svc }
func (f *fakeRuntime) NetconfAddr() string    { return f.ncAddr }
func (f *fakeRuntime) RestconfAddr() string   { return f.rcAddr }

func (f *fakeRuntime) stats() (startCalls, closeCalls int, started, closed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.startCalls, f.closeCalls, f.started, f.closed
}

// withFakeRuntime installs a fake runtime constructor and returns a pointer to
// the server.Config passed by the code under test. A nil rt makes construction
// fail.
func withFakeRuntime(t *testing.T, rt *fakeRuntime) *server.Config {
	t.Helper()
	got := new(server.Config)
	old := newRuntime
	t.Cleanup(func() { newRuntime = old })
	newRuntime = func(cfg server.Config) (runtime, error) {
		*got = cfg
		if rt == nil {
			return nil, errors.New("ctor boom")
		}
		return rt, nil
	}
	return got
}

func TestOptionsAndDefaultsPassedToRuntime(t *testing.T) {
	rt := &fakeRuntime{ncAddr: "127.0.0.1:40001", rcAddr: "127.0.0.1:40002"}
	captured := withFakeRuntime(t, rt)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	c, err := Start(Config{},
		WithModels("m1", "m2"),
		WithNetconfAddr("127.0.0.1:0"),
		WithRestconfAddr("127.0.0.1:0"),
		WithCredentials("u", "p"),
		WithHostKeyPath("host.pem"),
		WithLogger(logger),
	)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = c.Stop(context.Background()) }()

	if len(captured.Models) != 2 || captured.Models[0] != "m1" || captured.Models[1] != "m2" {
		t.Fatalf("captured.Models = %v", captured.Models)
	}
	if captured.NetconfAddr != "127.0.0.1:0" || captured.RestconfAddr != "127.0.0.1:0" ||
		captured.Username != "u" || captured.Password != "p" || captured.HostKeyPath != "host.pem" ||
		captured.Logger != logger || captured.DisableAuth {
		t.Fatalf("captured = %+v", captured)
	}
	if c.NetconfAddr() != "127.0.0.1:40001" || c.RestconfAddr() != "127.0.0.1:40002" {
		t.Fatalf("addrs = %q / %q", c.NetconfAddr(), c.RestconfAddr())
	}
	if _, cc, started, closed := rt.stats(); cc != 0 || !started || closed {
		t.Fatalf("runtime stats = closeCalls:%d started:%v closed:%v", cc, started, closed)
	}

	// Empty Config with only one option still gets every default filled.
	rt2 := &fakeRuntime{}
	captured = withFakeRuntime(t, rt2)
	c2, err := Start(Config{}, WithModels("only"))
	if err != nil {
		t.Fatalf("Start defaults: %v", err)
	}
	if captured.NetconfAddr != DefaultNetconfAddr || captured.RestconfAddr != DefaultRestconfAddr ||
		captured.Username != DefaultUsername || captured.Password != DefaultPassword {
		t.Fatalf("defaults not filled: %+v", captured)
	}
	_ = c2.Stop(context.Background())

	// WithDisableAuth disables auth and clears credentials.
	rt3 := &fakeRuntime{}
	captured = withFakeRuntime(t, rt3)
	c3, err := Start(DefaultConfig(), WithDisableAuth())
	if err != nil {
		t.Fatalf("Start DisableAuth: %v", err)
	}
	if !captured.DisableAuth || captured.Username != "" || captured.Password != "" {
		t.Fatalf("DisableAuth captured = %+v", captured)
	}
	_ = c3.Stop(context.Background())
}

func TestNewValidationAndConstructorFailure(t *testing.T) {
	rt := &fakeRuntime{}
	captured := withFakeRuntime(t, rt)
	if _, err := New(Config{Username: "u"}); err == nil || !strings.Contains(err.Error(), "username and password") {
		t.Fatalf("New(one cred) error = %v", err)
	}
	if _, err := Start(Config{Password: "p"}); err == nil {
		t.Fatal("Start(password only) succeeded")
	}
	if _, sc, _, _ := rt.stats(); sc != 0 {
		t.Fatal("runtime started despite config error")
	}
	if captured.NetconfAddr != "" {
		t.Fatal("runtime constructor called despite config error")
	}

	withFakeRuntime(t, nil)
	if _, err := New(DefaultConfig()); err == nil || !strings.Contains(err.Error(), "ctor boom") {
		t.Fatalf("constructor error = %v", err)
	}
}

func TestStartWaitStopLifecycle(t *testing.T) {
	rt := &fakeRuntime{ncAddr: "127.0.0.1:41001", rcAddr: "127.0.0.1:41002"}
	withFakeRuntime(t, rt)

	c, err := Start(DefaultConfig())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if c.DataStore() == nil {
		t.Fatal("DataStore() = nil")
	}
	// Second Start is a no-op.
	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("second Start: %v", err)
	}
	if sc, _, _, _ := rt.stats(); sc != 1 {
		t.Fatalf("runtime Start calls = %d, want 1", sc)
	}

	waited := make(chan struct{})
	go func() {
		c.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("Wait returned before Stop")
	case <-time.After(20 * time.Millisecond):
	}

	stopCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("Wait did not return after Stop")
	}
	if _, cc, started, closed := rt.stats(); cc != 1 || started || !closed {
		t.Fatalf("runtime stats after Stop = closeCalls:%d started:%v closed:%v", cc, started, closed)
	}
	if rt.closeCtx != stopCtx {
		t.Fatal("Stop did not pass its context to the runtime")
	}
	// Idempotent Stop and Close alias.
	if err := c.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, cc, _, _ := rt.stats(); cc != 1 {
		t.Fatalf("runtime Close calls = %d, want 1", cc)
	}
	// Start after Stop fails.
	if err := c.Start(context.Background()); err == nil {
		t.Fatal("Start after Stop succeeded")
	}
	// Wait returns immediately once stopped.
	c.Wait()
}

func TestStartFailure(t *testing.T) {
	rt := &fakeRuntime{startErr: errors.New("bind failed")}
	withFakeRuntime(t, rt)
	c, err := Start(DefaultConfig())
	if err == nil || c != nil || !strings.Contains(err.Error(), "bind failed") || !strings.Contains(err.Error(), "start") {
		t.Fatalf("Start error = %v, ctrl=%v", err, c)
	}

	beforeStartCalls, _, _, _ := rt.stats()
	c2, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if sc, _, _, _ := rt.stats(); sc != beforeStartCalls {
		t.Fatalf("New started runtime (%d -> %d calls)", beforeStartCalls, sc)
	}
	if err := c2.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "bind failed") {
		t.Fatalf("ctrl.Start error = %v", err)
	}
	// Wait unblocks after a failed start; Stop is a safe no-op.
	done := make(chan struct{})
	go func() {
		c2.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Wait did not return after failed Start")
	}
	if err := c2.Stop(context.Background()); err != nil {
		t.Fatalf("Stop after failed Start: %v", err)
	}
	if _, cc, _, _ := rt.stats(); cc != 0 {
		t.Fatalf("runtime Close called after failed Start (%d)", cc)
	}
}

func TestNewThenStartAndStopBeforeStart(t *testing.T) {
	rt := &fakeRuntime{ncAddr: "configured-nc", rcAddr: "configured-rc"}
	withFakeRuntime(t, rt)
	c, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if c.NetconfAddr() != "configured-nc" || c.RestconfAddr() != "configured-rc" {
		t.Fatalf("addrs before Start = %q / %q", c.NetconfAddr(), c.RestconfAddr())
	}
	if sc, _, _, _ := rt.stats(); sc != 0 {
		t.Fatal("New started the runtime")
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, _, started, _ := rt.stats(); !started {
		t.Fatal("runtime not started")
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	// Stop before Start releases the runtime and unblocks Wait.
	rt2 := &fakeRuntime{}
	withFakeRuntime(t, rt2)
	c2, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := c2.Stop(context.Background()); err != nil {
		t.Fatalf("Stop before Start: %v", err)
	}
	c2.Wait()
	if _, cc, _, _ := rt2.stats(); cc != 1 {
		t.Fatalf("unstarted Stop did not close runtime (%d)", cc)
	}
	if err := c2.Start(context.Background()); err == nil {
		t.Fatal("Start after Stop before Start succeeded")
	}
}

func TestStopErrorPropagation(t *testing.T) {
	rt := &fakeRuntime{closeErr: errors.New("drain failed")}
	withFakeRuntime(t, rt)
	c, err := Start(DefaultConfig())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	err = c.Stop(context.Background())
	if err == nil || !strings.Contains(err.Error(), "drain failed") || !strings.Contains(err.Error(), "stop") {
		t.Fatalf("Stop error = %v", err)
	}
	// Even after an error, the controller is stopped and Wait unblocks; a
	// second Stop is a nil-returning no-op.
	c.Wait()
	if err := c.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop = %v", err)
	}
}

func TestNilControllerSafety(t *testing.T) {
	var c *Controller
	if c.DataStore() != nil || c.NetconfAddr() != "" || c.RestconfAddr() != "" {
		t.Fatal("nil controller accessor returned non-zero")
	}
	if err := c.Stop(context.Background()); err != nil {
		t.Fatalf("nil Stop = %v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatalf("nil Close = %v", err)
	}
	if err := c.Start(context.Background()); err == nil {
		t.Fatal("nil Start succeeded")
	}
	c.Wait()
}
