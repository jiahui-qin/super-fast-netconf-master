// Package restconf implements the RESTCONF HTTP server (RFC 8040): discovery
// (.well-known/host-meta), /restconf/data CRUD (GET/POST/PUT/PATCH/DELETE),
// media types application/yang-data+json and application/yang-data+xml,
// query parameters (content, depth, fields, filter), RFC 8040 error mapping,
// HTTP Basic authentication, /restconf/operations and /restconf/modules.
//
// It uses only the standard library net/http plus internal/model and
// internal/api; scalar parsing/normalization delegates to internal/value.
package restconf

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// DefaultBasePath is the default RESTCONF API root path.
const DefaultBasePath = "/restconf"

// ErrNotImplemented is retained for source compatibility with the foundation
// skeleton; the server is fully implemented.
var ErrNotImplemented = errors.New("restconf: not implemented")

// Protocol limits and timeouts (docs/ARCH.md §3.4).
const (
	// DefaultMaxBodyBytes caps inbound request bodies (8 MiB).
	DefaultMaxBodyBytes = 8 << 20
	// DefaultMaxResponseBytes caps outbound response bodies (8 MiB).
	DefaultMaxResponseBytes = 8 << 20
	// DefaultRequestTimeout bounds a single request's datastore/RPC work.
	DefaultRequestTimeout = 30 * time.Second

	DefaultReadHeaderTimeout = 5 * time.Second
	DefaultReadTimeout       = 30 * time.Second
	DefaultWriteTimeout      = 30 * time.Second
	DefaultIdleTimeout       = 60 * time.Second
)

// RESTCONF media types.
const (
	MediaTypeJSON = "application/yang-data+json"
	MediaTypeXML  = "application/yang-data+xml"
)

const (
	// Session used by RESTCONF writes; never holds locks (docs/ARCH.md §3.4).
	restconfSession = model.SessionID("restconf")
	restconfNS      = "urn:ietf:params:xml:ns:yang:ietf-restconf"
	yangLibraryNS   = "urn:ietf:params:xml:ns:yang:ietf-yang-library"
	yangLibraryVer  = "2016-06-21"
	hostMetaRel     = "restconf"
)

// Config configures the RESTCONF server.
type Config struct {
	// Addr is the HTTP listen address, e.g. "127.0.0.1:8181".
	Addr string
	// BasePath is the RESTCONF API root path; empty means DefaultBasePath.
	BasePath string
}

// Server is a RESTCONF HTTP server.
type Server struct {
	cfg      Config
	svc      api.Services
	basePath string
	cache    pathCache

	// merged caches the last content=all merge of a config snapshot root with
	// the (immutable) state tree root. Both inputs are immutable pointers, so
	// the merged view stays valid for exactly those two snapshots.
	merged atomic.Pointer[mergedRoot]

	mu       sync.Mutex
	listener net.Listener
	httpSrv  *http.Server
	started  bool
	closed   bool
}

// New returns a Server for cfg. It does not bind the listener until Start.
func New(cfg Config, svc api.Services) (*Server, error) {
	if svc.Schema == nil {
		return nil, errors.New("restconf: nil schema")
	}
	if svc.Store == nil {
		return nil, errors.New("restconf: nil datastore")
	}
	if svc.Codec == nil {
		return nil, errors.New("restconf: nil codec")
	}
	bp := cfg.BasePath
	if bp == "" {
		bp = DefaultBasePath
	}
	if !strings.HasPrefix(bp, "/") {
		return nil, fmt.Errorf("restconf: base path %q must start with '/'", bp)
	}
	bp = strings.TrimRight(bp, "/")
	if bp == "" {
		return nil, fmt.Errorf("restconf: invalid base path %q", cfg.BasePath)
	}
	cfg.BasePath = bp
	s := &Server{cfg: cfg, svc: svc, basePath: bp}
	s.cache.init(defaultPathCacheSize)
	return s, nil
}

// BasePath returns the normalized RESTCONF API root path.
func (s *Server) BasePath() string { return s.basePath }

// Handler returns the HTTP handler for the RESTCONF server. It is safe to use
// directly with httptest.NewServer without calling Start.
func (s *Server) Handler() http.Handler { return s }

// Start binds cfg.Addr and starts serving. It returns once the listener is
// ready to serve. Start may be called only once.
func (s *Server) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("restconf: server closed")
	}
	if s.started {
		return errors.New("restconf: already started")
	}
	if s.cfg.Addr == "" {
		return errors.New("restconf: empty listen address")
	}
	lc := net.ListenConfig{}
	lc.SetMultipathTCP(false)
	ln, err := lc.Listen(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       DefaultReadTimeout,
		WriteTimeout:      DefaultWriteTimeout,
		IdleTimeout:       DefaultIdleTimeout,
	}
	s.listener = ln
	s.httpSrv = srv
	s.started = true
	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// ListenAddr returns the bound listener address after Start, or nil.
func (s *Server) ListenAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Close gracefully shuts down the HTTP server. It is idempotent.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	srv := s.httpSrv
	ln := s.listener
	s.mu.Unlock()
	if srv == nil {
		if ln != nil {
			return ln.Close()
		}
		return nil
	}
	err := srv.Shutdown(ctx)
	if err != nil {
		_ = srv.Close()
	}
	return err
}
