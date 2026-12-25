// Package server owns runtime assembly and lifecycle. It compiles the YANG
// schema, builds the concrete datastore, codec, event bus and authenticator,
// constructs the NETCONF and RESTCONF servers, starts them in order (schema ->
// datastore -> codec -> protocol servers) and shuts them down in reverse order.
// It also owns the in-process event bus implementation of api.Notifier and the
// static password authenticator.
//
// Status: foundation stub. The wiring is implemented after the component
// modules land; docs/ARCH.md fixes the startup/shutdown contract.
package server

import (
	"context"
	"errors"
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
	// NetconfAddr and RestconfAddr are the listen addresses.
	NetconfAddr  string
	RestconfAddr string
	// Username/Password configure the static authenticator used by NETCONF and
	// RESTCONF.
	Username string
	Password string
	// HostKeyPath optionally points to a PEM-encoded SSH private key. Empty
	// means an ephemeral Ed25519 host key is generated at start.
	HostKeyPath string
	// Logger receives structured logs; nil means slog.Default().
	Logger *slog.Logger
}

// Runtime is a wired lighty-go node (schema + datastore + protocols).
type Runtime struct {
	cfg             Config
	svc             api.Services
	netconfAddr     string
	restconfAddr    string
	started, closed bool
}

// New builds a Runtime from cfg. It loads models and constructs components
// but does not bind listeners until Start.
//
// TODO(M1 wiring): implement once internal/yang, datastore, codec and the
// protocol servers are available. The stub returns ErrNotImplemented.
func New(cfg Config) (*Runtime, error) {
	return nil, ErrNotImplemented
}

// Start starts the NETCONF and RESTCONF servers and returns once both
// listeners are ready to accept connections. Cancellation of ctx only aborts
// startup; use Close to stop a running Runtime.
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

// NetconfAddr returns the bound NETCONF address after Start.
func (r *Runtime) NetconfAddr() string {
	if r == nil {
		return ""
	}
	return r.netconfAddr
}

// RestconfAddr returns the bound RESTCONF address after Start.
func (r *Runtime) RestconfAddr() string {
	if r == nil {
		return ""
	}
	return r.restconfAddr
}
