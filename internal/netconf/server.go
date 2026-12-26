// Package netconf implements the NETCONF over SSH server (RFC 6241, RFC 6242,
// RFC 6022, RFC 5277): SSH transport, EOM/chunked framing, hello and
// capabilities, base operations (get, get-config, edit-config, copy-config,
// delete-config, lock, unlock, validate, commit, discard-changes,
// close-session, kill-session, get-schema), candidate/startup datastores,
// session-scoped locks and the rpc-error model, plus best-effort YANG RPC/action
// dispatch and RFC 5277 create-subscription notifications.
//
// Transport contract (docs/ARCH.md §9.1): authentication comes ONLY from
// api.Services.Auth; this package never receives credentials. SSH channels:
// the server accepts subsystem "netconf" (RFC 6242 §4.1, required), and also
// accepts shell and exec requests (exec command "netconf" or empty) for
// operational convenience. Defaults: hello timeout 10s, idle read timeout 5m,
// write deadline 30s, max inbound/outbound message 8 MiB, max sessions 256.
//
// It depends on golang.org/x/crypto/ssh plus internal/model, internal/api and
// internal/value.
package netconf

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
)

// ErrNotImplemented is retained for compatibility with the foundation skeleton;
// no implemented path returns it.
var ErrNotImplemented = errors.New("netconf: not implemented (foundation stub)")

// Admission-phase timeouts are variables so package tests can shorten them;
// production uses the Default* constants above.
var (
	sshHandshakeTimeout = DefaultSSHHandshakeTimeout
	channelOpenTimeout  = DefaultChannelTimeout
)

// Deterministic protocol defaults (docs/ARCH.md §9.1).
const (
	// DefaultHelloTimeout bounds the wait for the client hello after the
	// server hello. On timeout the session is closed.
	DefaultHelloTimeout = 10 * time.Second
	// DefaultSSHHandshakeTimeout bounds the TCP/SSH banner, key exchange and
	// authentication phase before a connection occupies a session slot.
	DefaultSSHHandshakeTimeout = 10 * time.Second
	// DefaultChannelTimeout bounds the wait after authentication for the
	// client to open a session channel and request subsystem netconf / shell /
	// exec. On timeout the session is closed and its slot released.
	DefaultChannelTimeout = 10 * time.Second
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
	log *slog.Logger

	nsToModule map[string]string
	moduleToNS map[string]string

	mu       sync.Mutex
	sshCfg   *ssh.ServerConfig
	ln       net.Listener
	started  bool
	closed   bool
	sessions map[uint32]*session
	rawConns map[net.Conn]struct{}
	pending  int
	nextID   uint32
	wg       sync.WaitGroup
}

// New returns a Server for cfg. It does not bind the listener until Start.
// Authentication is taken exclusively from svc.Auth (built by internal/server
// from server.Config credentials). Schema, Store and Codec are mandatory.
func New(cfg Config, svc api.Services) (*Server, error) {
	if svc.Schema == nil {
		return nil, errors.New("netconf: services.Schema is nil")
	}
	if svc.Store == nil {
		return nil, errors.New("netconf: services.Store is nil")
	}
	if svc.Codec == nil {
		return nil, errors.New("netconf: services.Codec is nil")
	}
	s := &Server{
		cfg:      cfg,
		svc:      svc,
		log:      svc.Log(),
		sessions: make(map[uint32]*session),
		rawConns: make(map[net.Conn]struct{}),
	}
	s.buildNamespaceIndex()
	return s, nil
}

func (s *Server) buildNamespaceIndex() {
	s.nsToModule = make(map[string]string)
	s.moduleToNS = make(map[string]string)
	for _, m := range s.svc.Schema.Modules {
		if m == nil || m.Name == "" {
			continue
		}
		if m.Namespace != "" {
			s.nsToModule[m.Namespace] = m.Name
			s.moduleToNS[m.Name] = m.Namespace
		}
	}
}

func (s *Server) maxMessageBytes() int { return DefaultMaxMessageBytes }

// Start binds cfg.Addr and starts accepting connections. It returns once the
// listener is ready to serve. Start may be called only once.
func (s *Server) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.cfg.Addr == "" {
		return errors.New("netconf: empty listen address")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("netconf: server is closed")
	}
	if s.started {
		s.mu.Unlock()
		return errors.New("netconf: server already started")
	}
	s.mu.Unlock()

	signer := s.cfg.HostKey
	if signer == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return fmt.Errorf("netconf: generate host key: %w", err)
		}
		signer, err = ssh.NewSignerFromKey(priv)
		if err != nil {
			return fmt.Errorf("netconf: host key: %w", err)
		}
	}
	sshCfg := &ssh.ServerConfig{ServerVersion: "SSH-2.0-lighty-go"}
	if auth := s.svc.Auth; auth != nil {
		sshCfg.PasswordCallback = func(c ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			if auth.Authenticate(c.User(), string(password)) {
				return nil, nil
			}
			return nil, errors.New("authentication failed")
		}
	} else {
		sshCfg.PasswordCallback = func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, nil
		}
	}
	sshCfg.AddHostKey(signer)

	lc := net.ListenConfig{}
	lc.SetMultipathTCP(false)
	ln, err := lc.Listen(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("netconf: listen %s: %w", s.cfg.Addr, err)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		ln.Close()
		return errors.New("netconf: server is closed")
	}
	s.sshCfg = sshCfg
	s.ln = ln
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go s.acceptLoop(ln)
	return nil
}

// ListenAddr returns the actual bound listener address after Start (needed for
// ":0" ephemeral ports), or nil.
func (s *Server) ListenAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Close stops accepting sessions, closes active sessions and releases locks
// owned by their sessions.
func (s *Server) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	first := !s.closed
	s.closed = true
	ln := s.ln
	var active []*session
	var raws []net.Conn
	if first {
		active = make([]*session, 0, len(s.sessions))
		for _, sess := range s.sessions {
			active = append(active, sess)
		}
		raws = make([]net.Conn, 0, len(s.rawConns))
		for c := range s.rawConns {
			raws = append(raws, c)
		}
	}
	s.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for _, sess := range active {
		sess.close()
	}
	for _, c := range raws {
		_ = c.Close()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Server) acceptLoop(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return
			}
			s.log.Debug("netconf accept error", "err", err)
			continue
		}
		s.mu.Lock()
		if s.closed || len(s.sessions)+s.pending >= DefaultMaxSessions {
			s.mu.Unlock()
			_ = conn.Close()
			continue
		}
		s.pending++
		s.rawConns[conn] = struct{}{}
		s.wg.Add(1)
		sshCfg := s.sshCfg
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.handleConn(conn, sshCfg)
		}()
	}
}

func (s *Server) handleConn(raw net.Conn, sshCfg *ssh.ServerConfig) {
	defer func() {
		s.mu.Lock()
		delete(s.rawConns, raw)
		s.mu.Unlock()
	}()
	// Bound the SSH banner/key-exchange/auth phase so silent TCP connections
	// cannot occupy pending admission slots forever.
	_ = raw.SetDeadline(time.Now().Add(sshHandshakeTimeout))
	conn, chans, reqs, err := ssh.NewServerConn(raw, sshCfg)
	if err != nil {
		s.mu.Lock()
		s.pending--
		s.mu.Unlock()
		_ = raw.Close()
		s.log.Debug("netconf ssh handshake failed", "remote", raw.RemoteAddr(), "err", err)
		return
	}
	_ = raw.SetDeadline(time.Time{})

	s.mu.Lock()
	s.pending--
	if s.closed {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	s.nextID++
	if s.nextID == 0 { // guard wraparound
		s.nextID++
	}
	id := s.nextID
	sess := newSession(s, id, conn)
	s.sessions[id] = sess
	s.mu.Unlock()

	go serviceGlobalRequests(reqs)

	// An authenticated connection that never opens a channel or never
	// requests subsystem/shell/exec would otherwise hold a session slot
	// forever. The timer closes the session, which unblocks both the channel
	// range loop and startChannel's request loop.
	channelTimer := time.AfterFunc(channelOpenTimeout, sess.close)

	accepted := false
	for newCh := range chans {
		if accepted || newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.Prohibited, "only one NETCONF channel is supported")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		if !sess.startChannel(ch, chReqs, channelTimer) {
			_ = ch.Close()
			continue
		}
		accepted = true
	}
	sess.close()
}

func serviceGlobalRequests(reqs <-chan *ssh.Request) {
	for req := range reqs {
		ok := false
		if req.Type == "keepalive@openssh.com" {
			ok = true
		}
		if req.WantReply {
			_ = req.Reply(ok, nil)
		}
	}
}

func (s *Server) removeSession(id uint32) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *Server) getSession(id uint32) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}
