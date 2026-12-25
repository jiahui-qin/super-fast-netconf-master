// Package restconf implements the RESTCONF HTTP server (RFC 8040): discovery
// (.well-known/host-meta), /restconf/data CRUD (GET/POST/PUT/PATCH/DELETE),
// media types application/yang-data+json and application/yang-data+xml,
// query parameters (content, depth, fields, filter), RFC 8040 error mapping,
// HTTP Basic authentication, /restconf/operations (P1) and streams/SSE (P1).
//
// It uses only the standard library net/http plus internal/model and
// internal/api.
//
// Status: foundation stub.
package restconf

import (
	"context"
	"errors"
	"net"

	"lighty-go/internal/api"
)

// DefaultBasePath is the default RESTCONF API root path.
const DefaultBasePath = "/restconf"

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("restconf: not implemented (foundation stub)")

// Config configures the RESTCONF server.
type Config struct {
	// Addr is the HTTP listen address, e.g. "127.0.0.1:8181".
	Addr string
	// BasePath is the RESTCONF API root path; empty means DefaultBasePath.
	BasePath string
}

// Server is a RESTCONF HTTP server.
type Server struct {
	cfg Config
	svc api.Services
}

// New returns a Server for cfg. It does not bind the listener until Start.
func New(cfg Config, svc api.Services) (*Server, error) {
	return &Server{cfg: cfg, svc: svc}, nil
}

// Start binds cfg.Addr and starts serving. It returns once the listener is
// ready to serve. Start may be called only once.
func (s *Server) Start(ctx context.Context) error { return ErrNotImplemented }

// ListenAddr returns the bound listener address after Start, or nil.
func (s *Server) ListenAddr() net.Addr { return nil }

// Close gracefully shuts down the HTTP server.
func (s *Server) Close(ctx context.Context) error { return nil }
