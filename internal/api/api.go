// Package api defines the frozen cross-package interfaces of lighty-go.
//
// Dependency rule: api imports only internal/model (and the standard library).
// Concrete implementations live in internal/yang (SchemaProvider),
// internal/datastore (DataStore), internal/codec (Codec), internal/server
// (Notifier/Authenticator composition) and the protocol packages. No two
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
// accepts any password and RESTCONF does not require credentials.
type Authenticator interface {
	Authenticate(username, password string) bool
}

// RPCService executes YANG RPCs and actions (P1).
//
// input is a container node whose Def is the operation's SchemaInput (or the
// RPC/Action node itself when there are no input parameters; it may be nil).
// The returned output is a container node whose Def is SchemaOutput (nil when
// the operation has no output). Errors are *model.Error.
type RPCService interface {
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
