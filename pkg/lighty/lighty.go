// Package lighty is the public embeddable Go SDK of lighty-go.
//
// The minimal embedding is five lines:
//
//	cfg := lighty.DefaultConfig().WithModels("models")
//	ctrl, err := lighty.Start(cfg)
//	if err != nil { return err }
//	defer ctrl.Stop(context.Background())
//	fmt.Println(ctrl.RestconfAddr(), ctrl.NetconfAddr())
//
// Start returns once both protocol servers are listening. Options can be
// applied either as Config builder methods (cfg.WithNetconfAddr("127.0.0.1:0"))
// or as arguments to Start (lighty.Start(cfg, lighty.WithCredentials("admin",
// "admin"))). Use New to load models without binding listeners yet and
// Controller.Start for a caller-controlled startup context.
//
// The controller exposes its lifecycle (Start/Stop/Wait), the actual bound
// NETCONF/RESTCONF addresses (including ephemeral ":0" ports) and read/write
// access to the configuration datastores via Controller.DataStore. The public
// API never exposes internal/* types.
package lighty

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"lighty-go/internal/api"
	"lighty-go/internal/server"
)

// Version is the semantic version printed by "lighty version" and exposed to
// embedders. Overridden at build time with -ldflags "-X lighty-go/pkg/lighty.Version=...".
const Version = "0.1.0-dev"

// Default listen addresses, credentials and shutdown budget matching the CLI
// contract.
const (
	DefaultNetconfAddr     = "127.0.0.1:8300"
	DefaultRestconfAddr    = "127.0.0.1:8181"
	DefaultUsername        = "admin"
	DefaultPassword        = "admin"
	DefaultShutdownTimeout = server.DefaultShutdownTimeout
)

// Config configures an embedded lighty node.
//
// Defaults: empty NetconfAddr/RestconfAddr select DefaultNetconfAddr /
// DefaultRestconfAddr. When DisableAuth is false and BOTH Username and
// Password are empty they default to admin/admin; setting only one of them is
// an error. Set DisableAuth=true to disable authentication (the only supported
// way); Username/Password are then ignored and cleared. Logger nil means
// slog.Default() (stderr).
type Config struct {
	Models       []string
	NetconfAddr  string
	RestconfAddr string
	Username     string
	Password     string
	// DisableAuth disables NETCONF password auth and RESTCONF Basic auth.
	DisableAuth bool
	// HostKeyPath optionally points to a PEM-encoded SSH private key; empty
	// generates an ephemeral Ed25519 host key for this runtime.
	HostKeyPath string
	Logger      *slog.Logger
}

// DefaultConfig returns a Config pre-filled with the default listen addresses
// and credentials (admin/admin). Callers typically refine it with the With*
// builder methods:
//
//	cfg := lighty.DefaultConfig().WithNetconfAddr("127.0.0.1:0").WithModels("models")
func DefaultConfig() Config {
	return Config{
		NetconfAddr:  DefaultNetconfAddr,
		RestconfAddr: DefaultRestconfAddr,
		Username:     DefaultUsername,
		Password:     DefaultPassword,
	}
}

// WithModels sets the additional/override YANG model directories (replacing
// any previous list). Embedded standard and example models are always loaded.
func (c Config) WithModels(dirs ...string) Config {
	c.Models = append([]string(nil), dirs...)
	return c
}

// WithNetconfAddr sets the NETCONF over SSH listen address (":0" is allowed).
func (c Config) WithNetconfAddr(addr string) Config {
	c.NetconfAddr = addr
	return c
}

// WithRestconfAddr sets the RESTCONF HTTP listen address (":0" is allowed).
func (c Config) WithRestconfAddr(addr string) Config {
	c.RestconfAddr = addr
	return c
}

// WithCredentials sets the single username/password used for NETCONF password
// auth and RESTCONF HTTP Basic auth.
func (c Config) WithCredentials(username, password string) Config {
	c.Username = username
	c.Password = password
	return c
}

// WithDisableAuth disables NETCONF and RESTCONF authentication. It is the only
// way to disable auth; credentials are ignored when set.
func (c Config) WithDisableAuth() Config {
	c.DisableAuth = true
	return c
}

// WithHostKeyPath sets the PEM private key used as SSH host key (empty means
// an ephemeral Ed25519 key).
func (c Config) WithHostKeyPath(path string) Config {
	c.HostKeyPath = path
	return c
}

// WithLogger sets the structured logger (nil means slog.Default()).
func (c Config) WithLogger(l *slog.Logger) Config {
	c.Logger = l
	return c
}

// Option mutates a Config. Options passed to Start/New/StartContext are applied
// before defaults are filled; they are equivalent to the Config.With* builder
// methods.
type Option func(*Config)

// WithModels returns an Option that sets the additional/override model
// directories.
func WithModels(dirs ...string) Option {
	return func(c *Config) { *c = c.WithModels(dirs...) }
}

// WithNetconfAddr returns an Option that sets the NETCONF listen address.
func WithNetconfAddr(addr string) Option {
	return func(c *Config) { c.NetconfAddr = addr }
}

// WithRestconfAddr returns an Option that sets the RESTCONF listen address.
func WithRestconfAddr(addr string) Option {
	return func(c *Config) { c.RestconfAddr = addr }
}

// WithCredentials returns an Option that sets the username and password.
func WithCredentials(username, password string) Option {
	return func(c *Config) { c.Username, c.Password = username, password }
}

// WithDisableAuth returns an Option that disables authentication.
func WithDisableAuth() Option {
	return func(c *Config) { c.DisableAuth = true }
}

// WithHostKeyPath returns an Option that sets the SSH host key PEM path.
func WithHostKeyPath(path string) Option {
	return func(c *Config) { c.HostKeyPath = path }
}

// WithLogger returns an Option that sets the logger.
func WithLogger(l *slog.Logger) Option {
	return func(c *Config) { c.Logger = l }
}

func normalizeConfig(cfg Config) (Config, error) {
	if cfg.NetconfAddr == "" {
		cfg.NetconfAddr = DefaultNetconfAddr
	}
	if cfg.RestconfAddr == "" {
		cfg.RestconfAddr = DefaultRestconfAddr
	}
	if cfg.DisableAuth {
		// Credentials are ignored (and not passed to the runtime) when auth is
		// disabled.
		cfg.Username = ""
		cfg.Password = ""
	} else {
		switch {
		case cfg.Username == "" && cfg.Password == "":
			cfg.Username = DefaultUsername
			cfg.Password = DefaultPassword
		case cfg.Username == "" || cfg.Password == "":
			return cfg, fmt.Errorf("lighty: username and password must both be set, or set DisableAuth")
		}
	}
	return cfg, nil
}

// runtime is the subset of server.Runtime the controller drives; tests
// substitute a fake.
type runtime interface {
	Start(ctx context.Context) error
	Close(ctx context.Context) error
	Services() api.Services
	NetconfAddr() string
	RestconfAddr() string
}

var newRuntime = func(cfg server.Config) (runtime, error) {
	return server.New(cfg)
}

// Controller is a lighty node: its configuration, lifecycle, addresses and
// datastore access.
type Controller struct {
	cfg Config
	rt  runtime
	ds  *DataStore

	mu       sync.Mutex
	started  bool
	stopped  bool
	done     chan struct{}
	doneOnce sync.Once
}

// New validates cfg, loads models and constructs the runtime without binding
// listeners; call Controller.Start to start serving. Options are applied to cfg
// before defaults are filled.
func New(cfg Config, opts ...Option) (*Controller, error) {
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	cfg, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	rt, err := newRuntime(server.Config{
		Models:       cfg.Models,
		NetconfAddr:  cfg.NetconfAddr,
		RestconfAddr: cfg.RestconfAddr,
		Username:     cfg.Username,
		Password:     cfg.Password,
		DisableAuth:  cfg.DisableAuth,
		HostKeyPath:  cfg.HostKeyPath,
		Logger:       cfg.Logger,
	})
	if err != nil {
		return nil, fmt.Errorf("lighty: %w", err)
	}
	if rt == nil {
		return nil, fmt.Errorf("lighty: runtime constructor returned nil")
	}
	return &Controller{
		cfg:  cfg,
		rt:   rt,
		ds:   newDataStore(rt.Services()),
		done: make(chan struct{}),
	}, nil
}

// Start is the five-line entry point: it builds the controller from cfg (plus
// optional options) and starts the NETCONF and RESTCONF servers. It returns
// once both listeners are ready. Use StartContext to bound startup with a
// context, or New + Controller.Start for separate construction and startup.
func Start(cfg Config, opts ...Option) (*Controller, error) {
	return StartContext(context.Background(), cfg, opts...)
}

// StartContext is Start with a context bounding model loading and listener
// startup. Cancellation of ctx aborts startup; use Stop to stop a running
// controller.
func StartContext(ctx context.Context, cfg Config, opts ...Option) (*Controller, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, err := New(cfg, opts...)
	if err != nil {
		return nil, err
	}
	if err := c.Start(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

// Start starts the protocol servers. Calling Start on a controller that is
// already running is a no-op; calling it after Stop fails.
func (c *Controller) Start(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("lighty: nil controller")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return fmt.Errorf("lighty: controller is stopped")
	}
	if c.started {
		return nil
	}
	if err := c.rt.Start(ctx); err != nil {
		c.stopped = true
		c.markDone()
		return fmt.Errorf("lighty: start: %w", err)
	}
	c.started = true
	return nil
}

// Stop gracefully stops the node (RESTCONF drains, NETCONF closes sessions and
// releases locks, event bus closes). When ctx has no deadline a 5-second
// shutdown timeout is applied by the runtime. Stop is idempotent and unblocks
// Wait. It is also available under the earlier name Close.
func (c *Controller) Stop(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return nil
	}
	c.stopped = true
	c.started = false
	var err error
	if c.rt != nil {
		err = c.rt.Close(ctx)
	}
	c.markDone()
	if err != nil {
		return fmt.Errorf("lighty: stop: %w", err)
	}
	return nil
}

// Close is an alias for Stop.
func (c *Controller) Close(ctx context.Context) error { return c.Stop(ctx) }

// Wait blocks until the controller has been stopped (or startup failed).
func (c *Controller) Wait() {
	if c == nil {
		return
	}
	<-c.done
}

func (c *Controller) markDone() {
	c.doneOnce.Do(func() {
		if c.done != nil {
			close(c.done)
		}
	})
}

// DataStore returns the read/write accessor for the configuration datastores.
// It is available once New/Start succeeds.
func (c *Controller) DataStore() *DataStore {
	if c == nil {
		return nil
	}
	return c.ds
}

// NetconfAddr returns the actual bound NETCONF listen address after Start, or
// the configured address before Start.
func (c *Controller) NetconfAddr() string {
	if c == nil || c.rt == nil {
		return ""
	}
	return c.rt.NetconfAddr()
}

// RestconfAddr returns the actual bound RESTCONF listen address after Start,
// or the configured address before Start.
func (c *Controller) RestconfAddr() string {
	if c == nil || c.rt == nil {
		return ""
	}
	return c.rt.RestconfAddr()
}
