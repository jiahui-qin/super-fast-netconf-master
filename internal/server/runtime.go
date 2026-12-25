// Package server owns runtime assembly and lifecycle. It loads the YANG
// schema, builds the concrete codec, event bus, RPC registry, state provider,
// authenticator and datastore, constructs the NETCONF and RESTCONF servers,
// starts them in order and shuts them down in reverse order (docs/ARCH.md
// §2.3). It also owns the in-process EventBus (api.Notifier), the RPCRegistry
// (api.RPCService), the synthesized StateProvider and the static password
// authenticator.
package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/codec"
	"lighty-go/internal/datastore"
	"lighty-go/internal/model"
	"lighty-go/internal/netconf"
	"lighty-go/internal/restconf"
	"lighty-go/internal/yang"
)

// DefaultShutdownTimeout bounds graceful shutdown when the context passed to
// Runtime.Close has no deadline (docs/ARCH.md §2.3).
const DefaultShutdownTimeout = 5 * time.Second

// Config is the runtime configuration assembled by the CLI or SDK.
type Config struct {
	// Models is a list of directories containing additional/override YANG
	// modules (*.yang, recursive). Embedded standard models are always loaded.
	Models []string
	// NetconfAddr and RestconfAddr are the listen addresses. Ephemeral ":0"
	// ports are supported; Runtime.NetconfAddr/RestconfAddr report the actual
	// bound addresses after Start.
	NetconfAddr  string
	RestconfAddr string
	// Username/Password are the single source of credentials. When
	// DisableAuth is false both must be non-empty; internal/server builds the
	// static authenticator and passes it only through Services.Auth.
	Username string
	Password string
	// DisableAuth disables NETCONF password auth and RESTCONF Basic auth
	// (Services.Auth == nil). It is the only way to disable auth; Username and
	// Password are ignored when it is true.
	DisableAuth bool
	// HostKeyPath optionally points to a PEM-encoded SSH private key. Empty
	// means an ephemeral Ed25519 host key is generated for this runtime.
	HostKeyPath string
	// Logger receives structured logs; nil means slog.Default().
	Logger *slog.Logger
	// RPC optionally supplies a custom RPC/action registry. When nil the server
	// creates an RPCRegistry and registers the built-in example handlers
	// (RegisterBuiltinExampleHandlers).
	RPC api.RPCService
	// State optionally overrides the synthesized StateProvider. When nil the
	// server builds the default one (NewStateProvider).
	State api.StateProvider
}

func (c Config) validate() error {
	if c.NetconfAddr == "" {
		return fmt.Errorf("server: empty netconf listen address")
	}
	if c.RestconfAddr == "" {
		return fmt.Errorf("server: empty restconf listen address")
	}
	if !c.DisableAuth && (c.Username == "" || c.Password == "") {
		return fmt.Errorf("server: username and password are required unless DisableAuth is set")
	}
	return nil
}

// protocolServer is the subset of netconf.Server / restconf.Server the runtime
// drives.
type protocolServer interface {
	Start(ctx context.Context) error
	ListenAddr() net.Addr
	Close(ctx context.Context) error
}

// Component construction seams. Production always uses the concrete packages;
// tests replace these to exercise wiring without a YANG parser or protocol
// stack. All packages referenced here are safe to swap before any Runtime is
// built; tests restore them with t.Cleanup and never run in parallel.
var (
	loadSchema = func(dirs []string) (*model.Schema, error) {
		reg := yang.NewRegistry()
		if err := reg.Load(dirs...); err != nil {
			return nil, err
		}
		if reg.Schema() == nil {
			return nil, fmt.Errorf("schema loader returned nil schema")
		}
		return reg.Schema(), nil
	}
	newCodec = func(schema *model.Schema) api.Codec { return codec.New(schema) }
	newStore = func(schema *model.Schema, events api.Notifier) api.DataStore {
		return datastore.New(schema, events)
	}
	newNetconf = func(cfg netconf.Config, svc api.Services) (protocolServer, error) {
		return netconf.New(cfg, svc)
	}
	newRestconf = func(cfg restconf.Config, svc api.Services) (protocolServer, error) {
		return restconf.New(cfg, svc)
	}
)

// Runtime is a wired lighty-go node (schema + datastore + protocols).
type Runtime struct {
	cfg      Config
	svc      api.Services
	events   *EventBus
	netconf  protocolServer
	restconf protocolServer

	mu           sync.RWMutex
	started      bool
	closed       bool
	netconfAddr  string
	restconfAddr string
}

type startupPrelude struct {
	hostKey ssh.Signer
	err     error
}

// runStartupPrelude runs the background prelude while models are loaded: it
// parses the suffix assigned to ModelPrefetch, warms net initialization
// without the Go MPTCP probe, and prepares the SSH host key (including
// ephemeral Ed25519 key generation), keeping all of it off the critical path.
func runStartupPrelude(cfg Config, pf *yang.ModelPrefetch) <-chan startupPrelude {
	ch := make(chan startupPrelude, 1)
	go func() {
		pf.Run()
		// Warm net package/poller initialization once, without MPTCP probing.
		lc := net.ListenConfig{}
		lc.SetMultipathTCP(false)
		if ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0"); err == nil {
			_ = ln.Close()
		}
		hk, err := loadHostKey(cfg.HostKeyPath)
		ch <- startupPrelude{hostKey: hk, err: err}
	}()
	return ch
}

// New builds a Runtime from cfg. It validates cfg, loads the embedded models
// plus cfg.Models, and constructs every component and protocol server, but
// does not bind listeners until Start. Load/compile or configuration errors are
// returned here; bind errors are returned by Start.
func New(cfg Config) (*Runtime, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	pf := yang.BeginModelPrefetch(cfg.Models)
	prelude := runStartupPrelude(cfg, pf)
	schema, err := loadSchema(cfg.Models)
	if err != nil {
		<-prelude
		return nil, fmt.Errorf("server: load models: %w", err)
	}

	cdc := newCodec(schema)
	events := NewEventBus()

	rpc := cfg.RPC
	if rpc == nil {
		reg := NewRPCRegistry()
		if err := RegisterBuiltinExampleHandlers(reg, schema, events); err != nil {
			events.Close()
			return nil, fmt.Errorf("server: register builtin rpc handlers: %w", err)
		}
		rpc = reg
	}

	state := cfg.State
	if state == nil {
		state = NewStateProvider(schema)
	}

	// Single source of credentials: build the authenticator here and expose it
	// only through Services.Auth. DisableAuth => Auth == nil.
	var auth api.Authenticator
	if !cfg.DisableAuth {
		auth = newStaticAuthenticator(cfg.Username, cfg.Password)
	}

	store := newStore(schema, events)
	if store == nil || cdc == nil {
		events.Close()
		return nil, fmt.Errorf("server: component constructor returned nil")
	}

	pre := <-prelude
	if pre.err != nil {
		events.Close()
		return nil, pre.err
	}
	hostKey := pre.hostKey

	svc := api.Services{
		Schema: schema,
		Store:  store,
		Codec:  cdc,
		Events: events,
		RPC:    rpc,
		State:  state,
		Auth:   auth,
		Logger: cfg.Logger,
	}

	ncs, err := newNetconf(netconf.Config{Addr: cfg.NetconfAddr, HostKey: hostKey}, svc)
	if err != nil {
		events.Close()
		return nil, fmt.Errorf("server: netconf: %w", err)
	}
	rcs, err := newRestconf(restconf.Config{Addr: cfg.RestconfAddr, BasePath: restconf.DefaultBasePath}, svc)
	if err != nil {
		events.Close()
		return nil, fmt.Errorf("server: restconf: %w", err)
	}
	if ncs == nil || rcs == nil {
		events.Close()
		return nil, fmt.Errorf("server: protocol constructor returned nil")
	}

	return &Runtime{
		cfg:      cfg,
		svc:      svc,
		events:   events,
		netconf:  ncs,
		restconf: rcs,
	}, nil
}

// loadHostKey parses the PEM private key at path, or generates an ephemeral
// Ed25519 host key when path is empty.
func loadHostKey(path string) (ssh.Signer, error) {
	if path == "" {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("server: generate ephemeral host key: %w", err)
		}
		signer, err := ssh.NewSignerFromKey(priv)
		if err != nil {
			return nil, fmt.Errorf("server: ephemeral host key: %w", err)
		}
		return signer, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("server: read host key %q: %w", path, err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("server: parse host key %q: %w", path, err)
	}
	return signer, nil
}

// Start starts the NETCONF and RESTCONF servers and returns once both
// listeners are ready to accept connections. It records the actual bound
// addresses (including ephemeral ":0" ports) for NetconfAddr/RestconfAddr.
// Cancellation of ctx only aborts startup; use Close to stop a running Runtime.
// If either server fails to start, anything already started is shut down and
// the error is returned.
func (r *Runtime) Start(ctx context.Context) error {
	if r == nil {
		return fmt.Errorf("server: nil runtime")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return fmt.Errorf("server: runtime is closed")
	}
	if r.started {
		return fmt.Errorf("server: runtime already started")
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("server: start: %w", err)
	}

	if err := r.netconf.Start(ctx); err != nil {
		_ = r.netconf.Close(context.Background())
		r.events.Close()
		return fmt.Errorf("server: start netconf: %w", err)
	}
	if err := r.restconf.Start(ctx); err != nil {
		_ = r.restconf.Close(context.Background())
		_ = r.netconf.Close(context.Background())
		r.events.Close()
		return fmt.Errorf("server: start restconf: %w", err)
	}

	r.netconfAddr = listenAddr(r.netconf, r.cfg.NetconfAddr)
	r.restconfAddr = listenAddr(r.restconf, r.cfg.RestconfAddr)
	r.started = true
	r.svc.Log().Debug("lighty runtime started", "netconf", r.netconfAddr, "restconf", r.restconfAddr)
	return nil
}

func listenAddr(s protocolServer, fallback string) string {
	if s != nil {
		if a := s.ListenAddr(); a != nil && a.String() != "" {
			return a.String()
		}
	}
	return fallback
}

// Close stops the protocol servers and releases datastore locks/sessions in
// reverse start order: RESTCONF drains first, then NETCONF closes sessions and
// releases their locks, then the event bus is closed. When ctx has no deadline
// DefaultShutdownTimeout is applied. Close is idempotent.
func (r *Runtime) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultShutdownTimeout)
		defer cancel()
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true

	var errs []error
	if r.started {
		r.started = false
		if r.restconf != nil {
			if err := r.restconf.Close(ctx); err != nil {
				errs = append(errs, fmt.Errorf("restconf: %w", err))
			}
		}
		if r.netconf != nil {
			if err := r.netconf.Close(ctx); err != nil {
				errs = append(errs, fmt.Errorf("netconf: %w", err))
			}
		}
	}
	if r.events != nil {
		r.events.Close()
	}
	return errors.Join(errs...)
}

// Services returns the shared services assembled by New.
func (r *Runtime) Services() api.Services {
	if r == nil {
		return api.Services{}
	}
	return r.svc
}

// Schema returns the compiled schema, or nil.
func (r *Runtime) Schema() *model.Schema {
	if r == nil {
		return nil
	}
	return r.svc.Schema
}

// DataStore returns the runtime datastore engine.
func (r *Runtime) DataStore() api.DataStore {
	if r == nil {
		return nil
	}
	return r.svc.Store
}

// Notifier returns the runtime event bus (notification trigger entry for P1).
func (r *Runtime) Notifier() api.Notifier {
	if r == nil {
		return nil
	}
	return r.svc.Events
}

// RPC returns the runtime RPC/action registry.
func (r *Runtime) RPC() api.RPCService {
	if r == nil {
		return nil
	}
	return r.svc.RPC
}

// State returns the synthesized state provider.
func (r *Runtime) State() api.StateProvider {
	if r == nil {
		return nil
	}
	return r.svc.State
}

// NetconfAddr returns the actual bound NETCONF address after Start (or the
// configured address before Start).
func (r *Runtime) NetconfAddr() string {
	if r == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.netconfAddr != "" {
		return r.netconfAddr
	}
	return r.cfg.NetconfAddr
}

// RestconfAddr returns the actual bound RESTCONF address after Start (or the
// configured address before Start).
func (r *Runtime) RestconfAddr() string {
	if r == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.restconfAddr != "" {
		return r.restconfAddr
	}
	return r.cfg.RestconfAddr
}
