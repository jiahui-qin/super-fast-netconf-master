package netconf

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// session is one NETCONF session bound to an SSH connection and channel.
//
// Concurrency: the request loop (runNetconf) processes inbound messages
// strictly in order and is the only writer of s.out. Notifications are pushed
// by a separate pump goroutine; both paths serialize complete framed messages
// through writeMu so rpc-reply and notification bytes never interleave.
type session struct {
	srv    *Server
	svc    api.Services
	id     uint32
	sid    model.SessionID
	conn   *ssh.ServerConn
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu            sync.Mutex
	ch            ssh.Channel
	closed        bool
	sub           api.Subscription
	subscribed    bool
	pendingPump   bool
	pendingSub    api.Subscription
	pendingFilter *model.SubtreeFilter

	writeMu    sync.Mutex
	chunked    bool
	writeTimer *time.Timer

	fr  *frameReader
	out *outBuf

	resourcesOnce sync.Once
	closeOnce     sync.Once
}

func newSession(srv *Server, id uint32, conn *ssh.ServerConn) *session {
	ctx, cancel := context.WithCancel(context.Background())
	s := &session{
		srv:    srv,
		svc:    srv.svc,
		id:     id,
		sid:    model.SessionID(appendUint(nil, uint64(id))),
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
	}
	// Reused for every outbound frame so the per-write timeout does not
	// allocate a new timer on each RPC.
	s.writeTimer = time.AfterFunc(DefaultWriteTimeout, s.close)
	s.writeTimer.Stop()
	return s
}

func (s *session) attachChannel(ch ssh.Channel) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ch != nil {
		return false
	}
	s.ch = ch
	return true
}

// startChannel services channel requests until subsystem netconf / shell /
// exec is opened, then starts the NETCONF protocol loop. channelTimer bounds
// admission before the protocol starts and is stopped once it does.
func (s *session) startChannel(ch ssh.Channel, reqs <-chan *ssh.Request, channelTimer *time.Timer) bool {
	for req := range reqs {
		start := false
		switch req.Type {
		case "subsystem":
			var p struct{ Name string }
			if ssh.Unmarshal(req.Payload, &p) == nil && p.Name == "netconf" {
				start = true
			}
		case "shell":
			start = true
		case "exec":
			var p struct{ Command string }
			if ssh.Unmarshal(req.Payload, &p) == nil {
				cmd := trimSpaceString(p.Command)
				if cmd == "" || cmd == "netconf" {
					start = true
				}
			}
		}
		if req.WantReply {
			_ = req.Reply(start, nil)
		}
		if !start {
			continue
		}
		// Admission is complete; the session is no longer an idle pre-protocol
		// connection and the hello timeout now governs startup.
		if channelTimer != nil {
			channelTimer.Stop()
		}
		// Reject pty/env/window-change requests after the protocol starts; keep
		// draining the channel request stream so the SSH channel never hangs.
		go func() {
			for r := range reqs {
				if r.WantReply {
					_ = r.Reply(false, nil)
				}
			}
		}()
		if !s.attachChannel(ch) {
			return false
		}
		go s.runNetconf(ch)
		return true
	}
	return false
}

func (s *session) releaseResources() {
	s.resourcesOnce.Do(func() {
		s.mu.Lock()
		sub := s.sub
		s.sub = nil
		s.pendingPump = false
		s.pendingSub = nil
		s.pendingFilter = nil
		s.mu.Unlock()
		if sub != nil {
			sub.Close()
		}
		s.srv.svc.Store.ReleaseSession(s.sid)
	})
}

// startPendingPump launches the notification pump for a subscription created
// by create-subscription after its rpc-reply has been written, so a notification
// can never precede the <ok/> reply.
func (s *session) startPendingPump() {
	s.mu.Lock()
	if !s.pendingPump || s.closed {
		s.pendingPump = false
		s.pendingSub = nil
		s.pendingFilter = nil
		s.mu.Unlock()
		return
	}
	sub, filter := s.pendingSub, s.pendingFilter
	s.pendingPump = false
	s.pendingSub = nil
	s.pendingFilter = nil
	s.mu.Unlock()
	if sub != nil {
		go s.pumpNotifications(sub, filter)
	}
}

func (s *session) close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		ch := s.ch
		s.mu.Unlock()
		s.cancel()
		if s.writeTimer != nil {
			s.writeTimer.Stop()
		}
		s.releaseResources()
		if ch != nil {
			_ = ch.Close()
		}
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.srv.removeSession(s.id)
		close(s.done)
	})
}

func (s *session) lockClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *session) runNetconf(ch ssh.Channel) {
	defer s.close()

	// 1. Server hello (always EOM framed) immediately after the channel opens.
	o := acquireOutBuf()
	o.appendBytes(appendServerHello(nil, s.srv.svc.Schema, s.id))
	err := s.sendOut(o)
	releaseOutBuf(o)
	if err != nil {
		return
	}

	// 2. Client hello (always EOM framed) within DefaultHelloTimeout.
	helloTimeout := time.AfterFunc(DefaultHelloTimeout, func() { s.close() })
	helloReader := newFrameReader(ch, false, s.srv.maxMessageBytes())
	helloMsg, err := helloReader.readMessage()
	if !helloTimeout.Stop() {
		return
	}
	if err != nil {
		return
	}
	clientCaps, err := parseClientHello(helloMsg)
	if err != nil {
		s.srv.log.Debug("netconf client hello rejected", "session", s.id, "err", err)
		return
	}
	chunked := false
	for _, c := range clientCaps {
		if c == CapBase11 {
			chunked = true
			break
		}
	}
	s.chunked = chunked
	// Reuse the hello reader so bytes already buffered ahead (e.g. an RPC
	// coalesced with the client hello by TCP/SSH) are not lost.
	helloReader.chunked = chunked
	s.fr = helloReader

	// 3. Request loop: one message at a time, replies strictly in order.
	idle := time.AfterFunc(DefaultIdleTimeout, func() { s.close() })
	defer idle.Stop()
	for {
		if s.lockClosed() {
			return
		}
		msg, err := s.fr.readMessage()
		if err != nil {
			if errors.Is(err, errTooBig) {
				if mid := extractMessageID(msg); mid != "" {
					s.sendErrorReply(mid, errProtocol(model.TagTooBig, "inbound message exceeds maximum size"))
				}
			}
			return
		}
		if !idle.Reset(DefaultIdleTimeout) {
			return
		}
		if closeAfter := s.handleRPC(msg); closeAfter {
			return
		}
	}
}

func (s *session) handleRPC(msg []byte) (closeAfter bool) {
	root, err := parseXML(msg)
	if err != nil {
		s.sendErrorReply(extractMessageID(msg), errProtocol(model.TagMalformedMessage, "malformed XML message: "+err.Error()))
		return false
	}
	id, hasID := root.attr("message-id")
	if root.Local != "rpc" || (root.Space != "" && root.Space != xmlnsBase10 && root.Space != xmlnsBase11) {
		mid := ""
		if hasID {
			mid = id
		}
		s.sendErrorReply(mid, errProtocol(model.TagMalformedMessage, "message root must be <rpc> in the NETCONF base namespace"))
		return false
	}
	if !hasID || id == "" {
		s.sendErrorReply("", errProtocol(model.TagMalformedMessage, "missing or empty message-id attribute"))
		return false
	}
	if root.HasNonWSText || len(root.Children) != 1 {
		s.sendErrorReply(id, errProtocol(model.TagMalformedMessage, "<rpc> must contain exactly one operation element"))
		return false
	}
	op := root.Children[0]

	o := acquireOutBuf()
	o.beginReply(id, true)
	s.out = o
	errs, closeAfter := s.dispatchOp(op)
	s.out = nil
	if len(errs) > 0 {
		o.beginReply(id, true)
		for _, e := range errs {
			o.appendRPCError(normalizeError(e))
		}
		o.endReply()
	} else {
		o.endReply()
	}
	if o.payloadLen() > s.srv.maxMessageBytes() {
		o.beginReply(id, true)
		o.appendRPCError(errProtocol(model.TagTooBig, "response exceeds maximum message size; use a filter to reduce the response"))
		o.endReply()
		closeAfter = false
	}
	if closeAfter {
		s.releaseResources()
	}
	if err := s.sendOut(o); err != nil {
		releaseOutBuf(o)
		return true
	}
	releaseOutBuf(o)
	if !closeAfter {
		s.startPendingPump()
	}
	return closeAfter
}

func (s *session) sendErrorReply(messageID string, errs ...*model.Error) {
	o := acquireOutBuf()
	o.beginReply(messageID, true)
	for _, e := range errs {
		o.appendRPCError(normalizeError(e))
	}
	o.endReply()
	_ = s.sendOut(o)
	releaseOutBuf(o)
}

// sendOut frames and writes the payload in o. Caller owns o and releases it.
func (s *session) sendOut(o *outBuf) error {
	payloadLen := o.payloadLen()
	if payloadLen == 0 {
		return nil
	}
	if s.chunked {
		start := prependChunkHeader(o.b, frameHeadroom, payloadLen)
		o.b = append(o.b, '\n', '#', '#', '\n')
		return s.writeFrame(o.b[start:])
	}
	o.b = append(o.b, eomDelimiter...)
	return s.writeFrame(o.b[frameHeadroom:])
}

// writeFrame serializes one complete framed message onto the SSH channel with
// DefaultWriteTimeout. A write error or timeout closes the session.
func (s *session) writeFrame(frame []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.Lock()
	ch := s.ch
	closed := s.closed
	s.mu.Unlock()
	if closed || ch == nil {
		return net.ErrClosed
	}
	timer := s.writeTimer
	if timer == nil {
		timer = time.AfterFunc(DefaultWriteTimeout, s.close)
	}
	timer.Reset(DefaultWriteTimeout)
	_, err := ch.Write(frame)
	if !timer.Stop() {
		return net.ErrClosed
	}
	if err != nil {
		s.close()
	}
	return err
}
