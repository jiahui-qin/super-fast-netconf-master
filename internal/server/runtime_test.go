package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/codec"
	"lighty-go/internal/datastore"
	"lighty-go/internal/model"
	"lighty-go/internal/netconf"
	"lighty-go/internal/restconf"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func emptySchema() *model.Schema {
	return &model.Schema{
		ModuleIndex:       map[string]*model.Module{},
		DataIndex:         map[model.QName]*model.SchemaNode{},
		RPCIndex:          map[model.QName]*model.SchemaNode{},
		NotificationIndex: map[model.QName]*model.SchemaNode{},
		IdentityIndex:     map[model.QName]*model.Identity{},
	}
}

func schemaWithResetRPC() *model.Schema {
	s := testStateSchema()
	inName := tLeaf(tq("example-system", "name"), tString)
	inDef := &model.SchemaNode{
		QName: tq("example-system", "input"), Kind: model.SchemaInput,
		Children: []*model.SchemaNode{inName}, ChildIndex: map[model.QName]*model.SchemaNode{inName.QName: inName},
	}
	inName.Parent = inDef
	outResult := tLeaf(tq("example-system", "result"), tString)
	outDef := &model.SchemaNode{
		QName: tq("example-system", "output"), Kind: model.SchemaOutput,
		Children: []*model.SchemaNode{outResult}, ChildIndex: map[model.QName]*model.SchemaNode{outResult.QName: outResult},
	}
	outResult.Parent = outDef
	rpc := &model.SchemaNode{
		QName: ExampleResetInterface, Kind: model.SchemaRPC,
		Children:   []*model.SchemaNode{inDef, outDef},
		ChildIndex: map[model.QName]*model.SchemaNode{inName.QName: inName},
	}
	inDef.Parent = rpc
	outDef.Parent = rpc
	s.RPCs = []*model.SchemaNode{rpc}
	s.RPCIndex = map[model.QName]*model.SchemaNode{rpc.QName: rpc}
	return s
}

type orderRec struct {
	mu     sync.Mutex
	events []string
}

func (o *orderRec) add(ev string) {
	o.mu.Lock()
	o.events = append(o.events, ev)
	o.mu.Unlock()
}

func (o *orderRec) list() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]string(nil), o.events...)
}

type fakeProto struct {
	name     string
	addr     string // when non-empty, bind a real TCP listener on Start
	startErr error
	closeErr error
	onStart  func()
	onClose  func(context.Context)

	mu            sync.Mutex
	startCalls    int
	closeCalls    int
	started       bool
	closed        bool
	ln            net.Listener
	sawDeadline   bool
	closeDeadline time.Time
}

func (f *fakeProto) Start(ctx context.Context) error {
	f.mu.Lock()
	f.startCalls++
	f.mu.Unlock()
	if f.onStart != nil {
		f.onStart()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.startErr != nil {
		return f.startErr
	}
	if f.addr != "" {
		ln, err := net.Listen("tcp", f.addr)
		if err != nil {
			return err
		}
		f.mu.Lock()
		f.ln = ln
		f.started = true
		f.mu.Unlock()
		return nil
	}
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
	return nil
}

func (f *fakeProto) ListenAddr() net.Addr {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ln == nil {
		return nil
	}
	return f.ln.Addr()
}

func (f *fakeProto) Close(ctx context.Context) error {
	if f.onClose != nil {
		f.onClose(ctx)
	}
	f.mu.Lock()
	f.closeCalls++
	f.closeDeadline, f.sawDeadline = ctx.Deadline()
	f.closed = true
	ln := f.ln
	f.ln = nil
	f.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	return f.closeErr
}

func (f *fakeProto) snapshot() (startCalls, closeCalls int, closed, sawDeadline bool, deadline time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.startCalls, f.closeCalls, f.closed, f.sawDeadline, f.closeDeadline
}

type wiringOpts struct {
	schema    *model.Schema
	schemaErr error
	gotDirs   []string
	nilStore  bool
	nilCodec  bool

	netconf  *fakeProto
	restconf *fakeProto
	ncCfg    netconf.Config
	rcCfg    restconf.Config
	ncSvc    api.Services
	rcSvc    api.Services
	ncKeys   []ssh.Signer

	store api.DataStore
	cdc   api.Codec

	newNCCalls int
	newRCCalls int
	order      *orderRec
}

func installHooks(t *testing.T, o *wiringOpts) {
	t.Helper()
	if o.order == nil {
		o.order = &orderRec{}
	}
	oldLoad, oldCodec, oldStore, oldNC, oldRC := loadSchema, newCodec, newStore, newNetconf, newRestconf
	t.Cleanup(func() {
		loadSchema, newCodec, newStore, newNetconf, newRestconf = oldLoad, oldCodec, oldStore, oldNC, oldRC
	})

	loadSchema = func(dirs []string) (*model.Schema, error) {
		o.gotDirs = append([]string(nil), dirs...)
		if o.schemaErr != nil {
			return nil, o.schemaErr
		}
		if o.schema != nil {
			return o.schema, nil
		}
		return emptySchema(), nil
	}
	newCodec = func(schema *model.Schema) api.Codec {
		if o.nilCodec {
			return nil
		}
		if o.cdc != nil {
			return o.cdc
		}
		return codec.New(schema)
	}
	newStore = func(schema *model.Schema, events api.Notifier) api.DataStore {
		if o.nilStore {
			return nil
		}
		if o.store != nil {
			return o.store
		}
		return datastore.New(schema, events)
	}
	newNetconf = func(cfg netconf.Config, svc api.Services) (protocolServer, error) {
		o.newNCCalls++
		o.order.add("new-netconf")
		o.ncCfg = cfg
		o.ncSvc = svc
		o.ncKeys = append(o.ncKeys, cfg.HostKey)
		if o.netconf == nil {
			o.netconf = &fakeProto{name: "netconf"}
		}
		o.netconf.onStart = func() { o.order.add("start-netconf") }
		o.netconf.onClose = func(context.Context) { o.order.add("close-netconf") }
		return o.netconf, nil
	}
	newRestconf = func(cfg restconf.Config, svc api.Services) (protocolServer, error) {
		o.newRCCalls++
		o.order.add("new-restconf")
		o.rcCfg = cfg
		o.rcSvc = svc
		if o.restconf == nil {
			o.restconf = &fakeProto{name: "restconf"}
		}
		o.restconf.onStart = func() { o.order.add("start-restconf") }
		o.restconf.onClose = func(context.Context) { o.order.add("close-restconf") }
		return o.restconf, nil
	}
}

func baseCfg() Config {
	return Config{
		NetconfAddr:  "127.0.0.1:0",
		RestconfAddr: "127.0.0.1:0",
		Username:     "admin",
		Password:     "secret",
		Logger:       testLogger(),
	}
}

func TestNewWiring(t *testing.T) {
	schema := schemaWithResetRPC()
	o := &wiringOpts{schema: schema}
	installHooks(t, o)
	o.netconf = &fakeProto{name: "netconf", addr: "127.0.0.1:0"}
	o.restconf = &fakeProto{name: "restconf", addr: "127.0.0.1:0"}

	cfg := baseCfg()
	cfg.Models = []string{"dirA", "dirB"}
	rt, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(o.gotDirs) != 2 || o.gotDirs[0] != "dirA" || o.gotDirs[1] != "dirB" {
		t.Fatalf("loadSchema dirs = %v", o.gotDirs)
	}
	if o.ncCfg.Addr != cfg.NetconfAddr {
		t.Fatalf("netconf cfg addr = %q", o.ncCfg.Addr)
	}
	if o.ncCfg.HostKey == nil {
		t.Fatal("ephemeral host key not passed to netconf")
	}
	if o.rcCfg.Addr != cfg.RestconfAddr || o.rcCfg.BasePath != restconf.DefaultBasePath {
		t.Fatalf("restconf cfg = %+v", o.rcCfg)
	}

	svc := rt.Services()
	if svc.Schema != schema {
		t.Fatal("Services.Schema is not the loaded schema")
	}
	if svc.Store == nil || svc.Codec == nil || svc.Events == nil || svc.RPC == nil || svc.State == nil || svc.Auth == nil {
		t.Fatalf("nil service: %+v", svc)
	}
	if svc.Logger != cfg.Logger {
		t.Fatal("logger not passed through")
	}
	if !svc.Auth.Authenticate("admin", "secret") {
		t.Fatal("authenticator rejected valid credentials")
	}
	for _, bad := range [][2]string{{"admin", "wrong"}, {"other", "secret"}, {"", ""}} {
		if svc.Auth.Authenticate(bad[0], bad[1]) {
			t.Fatalf("authenticator accepted %v", bad)
		}
	}
	if o.ncSvc.Auth != svc.Auth || o.rcSvc.Auth != svc.Auth {
		t.Fatal("protocol services did not receive the same authenticator")
	}
	if o.ncSvc.Store != svc.Store || o.rcSvc.Codec != svc.Codec || o.ncSvc.State != svc.State {
		t.Fatal("protocol services did not receive the shared services")
	}
	if rt.Schema() != schema || rt.DataStore() != svc.Store || rt.Notifier() != svc.Events ||
		rt.RPC() != svc.RPC || rt.State() != svc.State {
		t.Fatal("Runtime accessors do not match Services")
	}

	// Built-in example handlers were registered by default.
	out, err := rt.RPC().InvokeRPC(context.Background(), ExampleResetInterface, nil)
	if err != nil {
		t.Fatalf("built-in reset-interface not registered: %v", err)
	}
	if out == nil || out.Child(tq("example-system", "result")) == nil ||
		out.Child(tq("example-system", "result")).Value.Str != "ok" {
		t.Fatalf("reset-interface output = %+v", out)
	}

	// Before Start, addresses are the configured strings.
	if rt.NetconfAddr() != cfg.NetconfAddr || rt.RestconfAddr() != cfg.RestconfAddr {
		t.Fatalf("pre-start addrs = %q / %q", rt.NetconfAddr(), rt.RestconfAddr())
	}

	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ncAddr, rcAddr := rt.NetconfAddr(), rt.RestconfAddr()
	if ncAddr == cfg.NetconfAddr || rcAddr == cfg.RestconfAddr {
		t.Fatalf("Start did not record actual addresses: %q / %q", ncAddr, rcAddr)
	}
	if _, _, err := net.SplitHostPort(ncAddr); err != nil {
		t.Fatalf("netconf addr %q: %v", ncAddr, err)
	}
	if _, _, err := net.SplitHostPort(rcAddr); err != nil {
		t.Fatalf("restconf addr %q: %v", rcAddr, err)
	}

	if err := rt.Start(context.Background()); err == nil {
		t.Fatal("second Start succeeded, want error")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rt.Close(shutdownCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, closeCalls, _, _, _ := o.netconf.snapshot(); closeCalls != 1 {
		t.Fatalf("netconf Close calls = %d, want 1", closeCalls)
	}
	if _, closeCalls, _, _, _ := o.restconf.snapshot(); closeCalls != 1 {
		t.Fatalf("restconf Close calls = %d, want 1", closeCalls)
	}
	// Event bus is closed after shutdown.
	sub := rt.Notifier().Subscribe(1)
	if _, ok := <-sub.Events(); ok {
		t.Fatal("event bus still open after Close")
	}
	if err := rt.Start(context.Background()); err == nil {
		t.Fatal("Start after Close succeeded")
	}

	want := []string{
		"new-netconf", "new-restconf",
		"start-netconf", "start-restconf",
		"close-restconf", "close-netconf",
	}
	got := o.order.list()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("lifecycle order = %v, want %v", got, want)
	}
}

func TestNewWithDisableAuthAndCustomServices(t *testing.T) {
	o := &wiringOpts{schema: testStateSchema()}
	installHooks(t, o)
	reg := NewRPCRegistry()
	state := NewStateProvider(testStateSchema())
	cfg := baseCfg()
	cfg.Username, cfg.Password = "", ""
	cfg.DisableAuth = true
	cfg.RPC = reg
	cfg.State = state
	rt, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if rt.Services().Auth != nil {
		t.Fatal("DisableAuth did not produce nil Auth")
	}
	if r, ok := rt.RPC().(*RPCRegistry); !ok || r != reg {
		t.Fatalf("custom RPC not used: %T", rt.RPC())
	}
	wantState, ok := state.(*stateProvider)
	if !ok {
		t.Fatalf("NewStateProvider returned %T", state)
	}
	if s, ok := rt.State().(*stateProvider); !ok || s != wantState {
		t.Fatalf("custom State not used: %T", rt.State())
	}
	// Custom RPC service is used as-is: built-in handlers are not registered.
	if _, err := rt.RPC().InvokeRPC(context.Background(), ExampleResetInterface, nil); err == nil || !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("unregistered rpc error = %v, want operation-not-supported", err)
	}
}

func TestNewValidation(t *testing.T) {
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)

	if _, err := New(Config{}); err == nil || !strings.Contains(err.Error(), "netconf") {
		t.Fatalf("empty addr error = %v", err)
	}
	cfg := baseCfg()
	cfg.RestconfAddr = ""
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "restconf") {
		t.Fatalf("empty restconf error = %v", err)
	}
	cfg = baseCfg()
	cfg.Username = ""
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "username") {
		t.Fatalf("missing username error = %v", err)
	}
	cfg = baseCfg()
	cfg.Password = ""
	if _, err := New(cfg); err == nil {
		t.Fatal("missing password accepted")
	}
	if o.newNCCalls != 0 || o.newRCCalls != 0 {
		t.Fatalf("protocol constructors called on invalid config: %d/%d", o.newNCCalls, o.newRCCalls)
	}
}

func TestNewLoadModelsError(t *testing.T) {
	o := &wiringOpts{schemaErr: errors.New("bad module")}
	installHooks(t, o)
	_, err := New(baseCfg())
	if err == nil || !strings.Contains(err.Error(), "load models") || !strings.Contains(err.Error(), "bad module") {
		t.Fatalf("error = %v", err)
	}
	if o.newNCCalls != 0 || o.newRCCalls != 0 {
		t.Fatal("protocol constructors called after model load failure")
	}
}

func TestNewComponentErrors(t *testing.T) {
	o := &wiringOpts{nilStore: true}
	installHooks(t, o)
	if _, err := New(baseCfg()); err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("nil store error = %v", err)
	}
	o = &wiringOpts{nilCodec: true}
	installHooks(t, o)
	if _, err := New(baseCfg()); err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("nil codec error = %v", err)
	}

	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	oldNC := newNetconf
	t.Cleanup(func() { newNetconf = oldNC })
	newNetconf = func(netconf.Config, api.Services) (protocolServer, error) {
		return nil, errors.New("nc boom")
	}
	if _, err := New(baseCfg()); err == nil || !strings.Contains(err.Error(), "nc boom") {
		t.Fatalf("netconf constructor error = %v", err)
	}

	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	newRestconf = func(restconf.Config, api.Services) (protocolServer, error) {
		return nil, errors.New("rc boom")
	}
	if _, err := New(baseCfg()); err == nil || !strings.Contains(err.Error(), "rc boom") {
		t.Fatalf("restconf constructor error = %v", err)
	}
}

func TestStartRollback(t *testing.T) {
	// RESTCONF fails: NETCONF (started) is closed and the runtime can still be
	// closed without double-closing.
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	o.netconf = &fakeProto{name: "netconf"}
	o.restconf = &fakeProto{name: "restconf", startErr: errors.New("address in use")}
	rt, err := New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = rt.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "start restconf") || !strings.Contains(err.Error(), "address in use") {
		t.Fatalf("Start error = %v", err)
	}
	if _, closeCalls, closed, _, _ := o.netconf.snapshot(); !closed || closeCalls != 1 {
		t.Fatalf("netconf not closed after rollback: closed=%v calls=%d", closed, closeCalls)
	}
	if _, closeCalls, closed, _, _ := o.restconf.snapshot(); !closed || closeCalls != 1 {
		t.Fatalf("restconf close after failed start: closed=%v calls=%d", closed, closeCalls)
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("Close after failed Start: %v", err)
	}
	if _, closeCalls, _, _, _ := o.netconf.snapshot(); closeCalls != 1 {
		t.Fatalf("netconf double closed: calls=%d", closeCalls)
	}

	// NETCONF fails: RESTCONF is never started.
	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	o.netconf = &fakeProto{name: "netconf", startErr: errors.New("bind nope")}
	o.restconf = &fakeProto{name: "restconf"}
	rt, err = New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = rt.Start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "start netconf") || !strings.Contains(err.Error(), "bind nope") {
		t.Fatalf("Start error = %v", err)
	}
	if sc, _, _, _, _ := o.restconf.snapshot(); sc != 0 {
		t.Fatalf("restconf started (%d calls) after netconf failure", sc)
	}
	if _, cc, closed, _, _ := o.netconf.snapshot(); cc != 1 || !closed {
		t.Fatalf("netconf cleanup: calls=%d closed=%v", cc, closed)
	}

	// Canceled context aborts before starting anything.
	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	rt, err = New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rt.Start(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Start error = %v", err)
	}
	if sc, _, _, _, _ := o.netconf.snapshot(); sc != 0 {
		t.Fatalf("netconf started with canceled ctx (%d calls)", sc)
	}
}

func TestCloseDefaultTimeoutAndUnstarted(t *testing.T) {
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	rt, err := New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, cc, _, _, _ := o.restconf.snapshot(); cc != 0 {
		t.Fatal("restconf closed before start")
	}
	// Closing an unstarted runtime closes only the event bus.
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("Close unstarted: %v", err)
	}
	if _, cc, _, _, _ := o.netconf.snapshot(); cc != 0 {
		t.Fatalf("unstarted Close closed netconf (%d calls)", cc)
	}
	if err := rt.Start(context.Background()); err == nil {
		t.Fatal("Start after Close succeeded")
	}

	// A Close context without a deadline gets the default 5s budget.
	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	rt, err = New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	before := time.Now()
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, _, _, saw, deadline := o.netconf.snapshot()
	if !saw {
		t.Fatal("Close passed a context without deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 4*time.Second || remaining > DefaultShutdownTimeout+100*time.Millisecond {
		t.Fatalf("default shutdown deadline = %v from %v (remaining %v)", deadline, before, remaining)
	}
}

func TestCloseErrors(t *testing.T) {
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	o.netconf = &fakeProto{name: "netconf", closeErr: errors.New("nc close failed")}
	o.restconf = &fakeProto{name: "restconf", closeErr: errors.New("rc close failed")}
	rt, err := New(baseCfg())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	err = rt.Close(context.Background())
	if err == nil || !strings.Contains(err.Error(), "nc close failed") || !strings.Contains(err.Error(), "rc close failed") {
		t.Fatalf("Close error = %v", err)
	}
	// Idempotent: the second Close returns nil.
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestHostKeyHandling(t *testing.T) {
	// Empty HostKeyPath generates a fresh ephemeral Ed25519 key per runtime.
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	if _, err := New(baseCfg()); err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := New(baseCfg()); err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(o.ncKeys) != 2 || o.ncKeys[0] == nil || o.ncKeys[1] == nil {
		t.Fatalf("ephemeral host keys = %v", o.ncKeys)
	}
	if string(o.ncKeys[0].PublicKey().Marshal()) == string(o.ncKeys[1].PublicKey().Marshal()) {
		t.Fatal("two runtimes received the same ephemeral key")
	}

	// Valid PEM host key is parsed and passed through.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "host_key.pem")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	cfg := baseCfg()
	cfg.HostKeyPath = keyPath
	if _, err := New(cfg); err != nil {
		t.Fatalf("New with host key: %v", err)
	}
	if o.ncCfg.HostKey == nil {
		t.Fatal("parsed host key not passed")
	}
	wantPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if got := o.ncCfg.HostKey.PublicKey().Marshal(); string(got) != string(wantPub.Marshal()) {
		t.Fatal("parsed host key public bytes differ from source key")
	}

	// Missing and malformed host key files fail in New.
	o = &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	cfg = baseCfg()
	cfg.HostKeyPath = filepath.Join(t.TempDir(), "missing.pem")
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "read host key") {
		t.Fatalf("missing host key error = %v", err)
	}
	badPath := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(badPath, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.HostKeyPath = badPath
	if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "parse host key") {
		t.Fatalf("bad host key error = %v", err)
	}
}

func TestNilRuntimeAccessors(t *testing.T) {
	var rt *Runtime
	if rt.Services().Schema != nil || rt.Schema() != nil || rt.DataStore() != nil || rt.Notifier() != nil ||
		rt.RPC() != nil || rt.State() != nil || rt.NetconfAddr() != "" || rt.RestconfAddr() != "" {
		t.Fatal("nil Runtime accessor returned non-zero value")
	}
	if err := rt.Start(context.Background()); err == nil {
		t.Fatal("nil Runtime.Start succeeded")
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("nil Runtime.Close = %v", err)
	}
}

func TestNewNilLoggerUsesDefault(t *testing.T) {
	o := &wiringOpts{schema: emptySchema()}
	installHooks(t, o)
	cfg := baseCfg()
	cfg.Logger = nil
	rt, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if rt.Services().Logger != nil {
		t.Fatal("nil Logger was replaced eagerly")
	}
	if rt.Services().Log() == nil {
		t.Fatal("Services.Log() = nil")
	}
	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
