// Package server owns runtime assembly and lifecycle. It compiles the YANG
// schema, builds the concrete datastore, codec, event bus, RPC registry, state
// provider and authenticator, constructs the NETCONF and RESTCONF servers,
// starts them in order (schema -> datastore -> codec -> protocol servers) and
// shuts them down in reverse order. It also owns the in-process event bus
// implementation of api.Notifier, the RPC registry and the static password
// authenticator.
//
// Status: foundation stub. EventBus and RPCRegistry are implemented; the
// Runtime wiring is implemented after the component modules land;
// docs/ARCH.md fixes the startup/shutdown contract.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("server: not implemented (foundation stub)")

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
	// means an ephemeral Ed25519 host key is generated at start.
	HostKeyPath string
	// Logger receives structured logs; nil means slog.Default().
	Logger *slog.Logger
	// RPC optionally supplies a custom RPC/action registry. When nil the server
	// creates an RPCRegistry and registers the built-in example-system handlers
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

// Runtime is a wired lighty-go node (schema + datastore + protocols).
type Runtime struct {
	cfg          Config
	svc          api.Services
	netconfAddr  string
	restconfAddr string
	started      bool
	closed       bool
}

// New builds a Runtime from cfg. It validates cfg, loads models and constructs
// components but does not bind listeners until Start.
//
// TODO(M1 wiring): implement once internal/yang, datastore, codec and the
// protocol servers are available. The stub validates cfg and returns
// ErrNotImplemented.
func New(cfg Config) (*Runtime, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return nil, ErrNotImplemented
}

// Start starts the NETCONF and RESTCONF servers and returns once both
// listeners are ready to accept connections. It records the actual bound
// addresses (including ephemeral ":0" ports) for NetconfAddr/RestconfAddr.
// Cancellation of ctx only aborts startup; use Close to stop a running Runtime.
func (r *Runtime) Start(ctx context.Context) error { return ErrNotImplemented }

// Close stops the protocol servers and releases datastore locks/sessions.
func (r *Runtime) Close(ctx context.Context) error { return ErrNotImplemented }

// Services returns the shared services assembled by New.
func (r *Runtime) Services() api.Services {
	if r == nil {
		return api.Services{}
	}
	return r.svc
}

// Schema returns the compiled schema, or nil.
func (r *Runtime) Schema() *model.Schema {
	if r == nil || r.svc.Schema == nil {
		return nil
	}
	return r.svc.Schema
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
	if r.restconfAddr != "" {
		return r.restconfAddr
	}
	return r.cfg.RestconfAddr
}
