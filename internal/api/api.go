// Package api defines the frozen cross-package interfaces of lighty-go.
//
// Dependency rule: api imports only internal/model (and the standard library).
// Concrete implementations live in internal/yang (SchemaProvider),
// internal/datastore (DataStore), internal/codec (Codec), internal/value
// (shared scalar value layer), internal/server (Notifier/EventBus, RPCService
// registry, StateProvider, Authenticator) and the protocol packages. No two
// implementation packages need to import each other; they communicate only
// through these interfaces and model types.
package api

import (
	"context"
	"log/slog"

	"lighty-go/internal/model"
)

// SchemaProvider exposes the compiled YANG schema.
// Implemented by internal/yang.Registry.
type SchemaProvider interface {
	Schema() *model.Schema
}

// Authenticator validates a username/password pair.
// Implemented by internal/server for HTTP Basic and SSH password auth.
// A nil Authenticator in Services means authentication is disabled: NETCONF
// accepts any password and RESTCONF does not require credentials. The single
// source of credentials is server.Config: internal/server builds the
// Authenticator and passes it only via Services.Auth; protocol configs never
// carry credentials.
type Authenticator interface {
	Authenticate(username, password string) bool
}

// StateProvider supplies synthesized operational/state (config false) data
// derived from the schema and runtime, such as ietf-yang-library:yang-library
// and ietf-netconf-monitoring:netconf-state (and P1 restconf-state).
//
// Implemented by internal/server (MVP fields and ownership in docs/ARCH.md
// §9.4); a nil StateProvider means no state data. State() returns an
// immutable read-only tree rooted at a virtual container; nodes must carry
// Def pointers to compiled schema nodes. State data is never written to the
// configuration datastores and is unaffected by datastore locks.
type StateProvider interface {
	State() *model.Tree
}

// RPCHandler handles one registered YANG RPC or action (P1).
//
// target is empty for top-level RPCs and the data-node path (with list keys)
// for actions. input is a container node whose Def is SchemaInput (or the
// RPC/Action node when there are no parameters; it may be nil); the handler
// returns a container node whose Def is SchemaOutput (nil for no output).
// Errors must be *model.Error.
//
// For the built-in example handlers (internal/server.RegisterBuiltinExampleHandlers)
// reset-interface returns output leaf result="ok"; the P1 action ping returns
// output leaf result="reachable" and reset-interface publishes
// example-system:interface-state-change when a Notifier is available.
type RPCHandler func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error)

// RPCService is the RPC/action registry and invoker (P1).
//
// Implemented by internal/server.RPCRegistry. Registering a nil handler or a
// zero QName fails; registering the same QName twice fails (callers wanting
// to override must supply their own RPCService in server.Config.RPC).
// Invoking an unregistered RPC/action returns a *model.Error with
// error-type=protocol and error-tag=operation-not-supported. This is the
// default error for unknown/unregistered operations; protocol layers never
// invent handler behaviour.
type RPCService interface {
	RegisterRPC(q model.QName, h RPCHandler) error
	// RegisterAction registers an action by its QName. Action QNames are
	// expected to be unique across the loaded schema in MVP/P1; keying by
	// schema path is a P1 extension if a collision appears.
	RegisterAction(q model.QName, h RPCHandler) error
	InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error)
	// InvokeAction invokes action q defined under the data node at target.
	InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error)
}

// Services is the set of shared runtime dependencies passed to the protocol
// servers and assembled by internal/server.
type Services struct {
	// Schema is the compiled schema. It must not be nil.
	Schema *model.Schema
	// Store is the transactional datastore engine. It must not be nil.
	Store DataStore
	// Codec encodes and decodes XML/JSON documents for Schema. It must not be nil.
	Codec Codec
	// Events publishes data-change and notification events (P1). May be nil.
	Events Notifier
	// RPC serves YANG RPC/action invocations (P1). May be nil, in which case
	// rpc/action invocations fail with operation-not-supported.
	RPC RPCService
	// State supplies synthesized state data for NETCONF get and RESTCONF
	// content=nonconfig/all and yang-library/netconf-state. May be nil.
	State StateProvider
	// Auth authenticates NETCONF/RESTCONF users. Nil disables authentication.
	Auth Authenticator
	// Logger receives structured logs. Nil means slog.Default().
	Logger *slog.Logger
}

// Log returns the configured logger or slog.Default().
func (s Services) Log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}
