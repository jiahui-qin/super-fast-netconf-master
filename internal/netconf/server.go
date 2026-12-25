// Package netconf implements the NETCONF over SSH server (RFC 6241, RFC 6242,
// RFC 6022, RFC 5277): SSH transport, EOM/chunked framing, hello and
// capabilities, base operations (get, get-config, edit-config, copy-config,
// delete-config, lock, unlock, validate, commit, discard-changes,
// close-session, kill-session, get-schema), candidate/startup datastores,
// session-scoped locks and the rpc-error model. RPC dispatch and notifications
// are P1.
//
// Transport contract (docs/ARCH.md §9.1): authentication comes ONLY from
// api.Services.Auth; this package never receives credentials. SSH channels:
// the server accepts subsystem "netconf" (RFC 6242 §4.1, required), and also
// accepts shell and exec requests (exec command "netconf" or empty) for
// operational convenience. Defaults: hello timeout 10s, idle read timeout 5m,
// write deadline 30s, max inbound/outbound message 8 MiB, max sessions 256.
//
// It depends on golang.org/x/crypto/ssh plus internal/model and internal/api.
//
// Status: foundation stub.
package netconf

import (
	"context"
	"errors"
	"net"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
)

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("netconf: not implemented (foundation stub)")

// Deterministic protocol defaults (docs/ARCH.md §9.1; W4 implements and tests
// these exact values).
const (
	// DefaultHelloTimeout bounds the wait for the client hello after the
	// server hello. On timeout the session is closed.
	DefaultHelloTimeout = 10 * time.Second
	// DefaultIdleTimeout is the maximum time without a complete inbound
	// message before the session is closed (refreshed per message).
	DefaultIdleTimeout = 5 * time.Minute
	// DefaultWriteTimeout bounds writing one outbound message.
	DefaultWriteTimeout = 30 * time.Second
	// DefaultMaxMessageBytes bounds inbound and outbound NETCONF messages.
	// Inbound oversize: reply rpc-error too-big (if message-id is known) then
	// close the session. Outbound oversize: send rpc-error too-big instead of
	// the data and keep the session open (use a filter to reduce the response).
	DefaultMaxMessageBytes = 8 << 20
	// DefaultMaxSessions bounds concurrent SSH sessions; excess connections
	// are closed before hello.
	DefaultMaxSessions = 256
)

// Config configures the NETCONF server.
type Config struct {
	// Addr is the SSH listen address, e.g. "127.0.0.1:8300".
	Addr string
	// HostKey is the SSH host key. When nil, the server generates an ephemeral
	// Ed25519 key at Start (suitable for development; pass a stable signer for
	// production). The CLI --host-key flag loads a PEM file into this field.
	HostKey ssh.Signer
}

// Server is a NETCONF over SSH server. Start binds the listener and begins
// accepting sessions; Close drains active sessions and releases the listener.
type Server struct {
	cfg Config
	svc api.Services
}

// New returns a Server for cfg. It does not bind the listener until Start.
// Authentication is taken exclusively from svc.Auth (built by
// internal/server from server.Config credentials).
func New(cfg Config, svc api.Services) (*Server, error) {
	return &Server{cfg: cfg, svc: svc}, nil
}

// Start binds cfg.Addr and starts accepting connections. It returns once the
// listener is ready to serve. Start may be called only once.
func (s *Server) Start(ctx context.Context) error { return ErrNotImplemented }

// ListenAddr returns the actual bound listener address after Start (needed for
// ":0" ephemeral ports), or nil.
func (s *Server) ListenAddr() net.Addr { return nil }

// Close stops accepting sessions, closes active sessions and releases locks
// owned by their sessions.
func (s *Server) Close(ctx context.Context) error { return nil }
