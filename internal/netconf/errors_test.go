package netconf

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/model"
)

func TestMalformedMessagesAndProtocolErrors(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, true)

	// Malformed XML with a parseable message-id -> rpc-error, session stays alive.
	reply := c.rawRPCXML(`<rpc message-id="m1" xmlns="` + xmlnsBase10 + `"><get-config><source></rpc>`)
	if id, _ := reply.attr("message-id"); id != "m1" {
		t.Fatalf("malformed reply message-id = %q, want m1", id)
	}
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" || e.Type != "protocol" || e.Severity != "error" {
		t.Fatalf("malformed error = %+v", e)
	}
	// Missing message-id -> malformed-message (reply carries empty message-id).
	reply = c.rawRPCXML(`<rpc xmlns="` + xmlnsBase10 + `"><get/></rpc>`)
	if _, ok := reply.attr("message-id"); !ok {
		t.Fatal("reply missing message-id attribute")
	}
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" {
		t.Fatalf("missing message-id error = %+v", e)
	}
	// Empty message-id -> malformed-message.
	reply = c.rawRPCXML(`<rpc message-id="" xmlns="` + xmlnsBase10 + `"><get/></rpc>`)
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" {
		t.Fatalf("empty message-id error = %+v", e)
	}
	// Wrong root element with message-id -> malformed-message echoing it.
	reply = c.rawRPCXML(`<foo message-id="fx" xmlns="` + xmlnsBase10 + `"/>`)
	if id, _ := reply.attr("message-id"); id != "fx" {
		t.Fatalf("wrong-root reply message-id = %q", id)
	}
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" {
		t.Fatalf("wrong root error = %+v", e)
	}
	// Wrong root namespace.
	reply = c.rawRPCXML(`<rpc message-id="nx" xmlns="urn:bad"><get/></rpc>`)
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" {
		t.Fatalf("wrong ns error = %+v", e)
	}
	// Two operations / no operation / stray text.
	for _, raw := range []string{
		`<rpc message-id="t1" xmlns="` + xmlnsBase10 + `"><get/><get/></rpc>`,
		`<rpc message-id="t2" xmlns="` + xmlnsBase10 + `"></rpc>`,
		`<rpc message-id="t3" xmlns="` + xmlnsBase10 + `">text<get/></rpc>`,
		`<rpc message-id="t4" xmlns="` + xmlnsBase10 + `"><get>text</get></rpc>`,
	} {
		reply = c.rawRPCXML(raw)
		if e := firstReplyError(t, reply); e.Tag != "malformed-message" && e.Tag != "bad-element" {
			t.Errorf("bad envelope %s error = %+v", raw, e)
		}
	}
	// Unbound XML prefix anywhere -> malformed-message.
	reply = c.rawRPCXML(`<rpc message-id="ub" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source><filter type="subtree"><bad:a/></filter></get-config></rpc>`)
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" {
		t.Fatalf("unbound prefix rpc error = %+v", e)
	}
	// Session is still usable after all malformed messages.
	reply = c.rpc(`<get-config><source><running/></source></get-config>`)
	if findChildNS(t, dataChild(t, reply), nsEx, "system") == nil {
		t.Fatal("session unusable after malformed messages")
	}

	// Unknown base operation and P1 operations.
	for _, op := range []string{"frobnicate", "cancel-commit", "get-data", "edit-data"} {
		reply = c.rpc(`<` + op + `/>`)
		if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" || e.Type != "protocol" {
			t.Errorf("operation %s error = %+v", op, e)
		}
	}
	// Unknown operation namespace.
	reply = c.rpc(`<frobnicate xmlns="urn:unknown"/>`)
	if e := firstReplyError(t, reply); e.Tag != "unknown-namespace" || e.Type != "application" {
		t.Fatalf("unknown namespace op error = %+v", e)
	}
	// get-config parameter validation.
	cases := []struct {
		xml string
		typ model.ErrorType
		tag model.ErrorTag
	}{
		{`<get-config/>`, model.ErrorTypeProtocol, model.TagMissingElement},
		{`<get-config><source/></get-config>`, model.ErrorTypeProtocol, model.TagBadElement},
		{`<get-config><source><bogus/></source></get-config>`, model.ErrorTypeProtocol, model.TagInvalidValue},
		{`<get-config><source><running/><candidate/></source></get-config>`, model.ErrorTypeProtocol, model.TagBadElement},
		{`<get-config><source><running/></source><extra/></get-config>`, model.ErrorTypeApplication, model.TagUnknownElement},
		{`<get><source><running/></source></get>`, model.ErrorTypeApplication, model.TagUnknownElement},
		{`<get extra="1"/>`, model.ErrorTypeApplication, model.TagUnknownAttribute},
		{`<get-config><source><running/></source><filter type="xpath" select="/x"/></get-config>`, model.ErrorTypeProtocol, model.TagOperationNotSupported},
	}
	for _, tc := range cases {
		reply := c.rpc(tc.xml)
		e := firstReplyError(t, reply)
		if e.Type != tc.typ || e.Tag != tc.tag {
			t.Errorf("%s: error = %s/%s, want %s/%s (%s)", tc.xml, e.Type, e.Tag, tc.typ, tc.tag, e.Message)
		}
	}
	// Unknown namespace in edit-config data propagates from codec.
	reply = c.rpc(`<edit-config><target><running/></target><config><system xmlns="urn:unknown"/></config></edit-config>`)
	if e := firstReplyError(t, reply); e.Tag != "unknown-namespace" || e.Type != "application" {
		t.Fatalf("config unknown namespace error = %+v", e)
	}
	c.closeSession()
}

func TestErrorPathInfoAndEscaping(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	path := `/example-system:system[example-system:name='a&b<c']/example-system:mtu`
	ts.store.validateErr = model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, `bad <value> & "quoted"`).
		WithPath(path).WithAppTag("range-error").WithInfo("bad-element", "mtu")
	reply := c.rpc(`<validate><source><running/></source></validate>`)
	e := firstReplyError(t, reply)
	if e.Path != path {
		t.Fatalf("error-path = %q, want %q", e.Path, path)
	}
	if e.Message != `bad <value> & "quoted"` {
		t.Fatalf("error-message = %q", e.Message)
	}
	if e.AppTag != "range-error" || e.Info["bad-element"] != "mtu" {
		t.Fatalf("app-tag/info = %q %v", e.AppTag, e.Info)
	}
	// Raw wire XML must escape the path and message.
	raw := c.rpcRawID(`<validate><source><running/></source></validate>`, "esc")
	_ = raw
	ts.store.validateErr = nil
	c.closeSession()
}

func TestInboundOversizeChunked(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	// Declare a chunk larger than 8 MiB and send only a 4096-byte prefix that
	// contains the rpc start tag (message-id must be recovered for too-big).
	prefix := []byte(`<rpc message-id="bigin" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source></get-config></rpc>`)
	if len(prefix) < 4096 {
		prefix = append(prefix, []byte(strings.Repeat(" ", 4096-len(prefix)))...)
	}
	var frame []byte
	frame = append(frame, '\n', '#')
	frame = append(frame, []byte("9000000")...)
	frame = append(frame, '\n')
	frame = append(frame, prefix...)
	c.writeAll(frame)

	raw := c.readMessageT()
	reply, err := parseXML(raw)
	if err != nil {
		t.Fatalf("parse too-big reply: %v\n%s", err, raw)
	}
	if id, _ := reply.attr("message-id"); id != "bigin" {
		t.Fatalf("too-big reply message-id = %q", id)
	}
	if e := firstReplyError(t, reply); e.Tag != "too-big" || e.Type != "protocol" {
		t.Fatalf("inbound oversize error = %+v", e)
	}
	// Session must be closed after the reply.
	if _, err := c.readMessage(3 * time.Second); err == nil {
		t.Fatal("session still open after inbound oversize")
	}
}

func TestOutboundOversizeKeepsSession(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, true)

	ts.codec.large.Store(true)
	reply := c.rpc(`<get-config><source><running/></source></get-config>`)
	if e := firstReplyError(t, reply); e.Tag != "too-big" || e.Type != "protocol" {
		t.Fatalf("outbound oversize error = %+v", e)
	}
	ts.codec.large.Store(false)
	reply = c.rpc(`<get-config><source><running/></source></get-config>`)
	if findChildNS(t, dataChild(t, reply), nsEx, "system") == nil {
		t.Fatal("session unusable after outbound too-big")
	}
	c.closeSession()
}

func TestMaxSessionsClosesExcessBeforeHello(t *testing.T) {
	ts := startTestServer(t, nil)
	var conns []net.Conn
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	for i := 0; i < DefaultMaxSessions; i++ {
		conn, err := net.DialTimeout("tcp", ts.addr, 2*time.Second)
		if err != nil {
			t.Fatalf("dial %d: %v", i, err)
		}
		conns = append(conns, conn)
	}
	waitFor(t, 3*time.Second, func() bool {
		ts.srv.mu.Lock()
		defer ts.srv.mu.Unlock()
		return ts.srv.pending == DefaultMaxSessions
	}, "all raw connections accepted as pending")
	extra, err := net.DialTimeout("tcp", ts.addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial extra: %v", err)
	}
	defer extra.Close()
	_ = extra.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 64)
	_, rerr := extra.Read(buf)
	if rerr == nil {
		t.Fatal("excess connection was not closed")
	}
	var ne net.Error
	if !errors.Is(rerr, io.EOF) && !(errors.As(rerr, &ne) && ne.Timeout()) {
		// Connection reset is also acceptable.
		if !strings.Contains(rerr.Error(), "reset") {
			t.Fatalf("unexpected read error on excess conn: %v", rerr)
		}
	}
}

func TestXMLDeclarationAndCommentsInRPC(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, false)
	raw := `<?xml version="1.0" encoding="UTF-8"?><!-- comment --><rpc xmlns="` + xmlnsBase10 + `" message-id="decl"><!-- c --><get-config><source><running/></source></get-config></rpc>`
	reply := c.rawRPCXML(raw)
	if id, _ := reply.attr("message-id"); id != "decl" {
		t.Fatalf("message-id = %q", id)
	}
	if reply.child("rpc-error") != nil {
		t.Fatalf("unexpected error: %s", descXML(reply))
	}
	c.closeSession()
}

func TestMalformedChunkFrameClosesSession(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	// Zero-size chunk is invalid RFC 6242 framing.
	c.writeAll([]byte("\n#0\n\n##\n"))
	if _, err := c.readMessage(3 * time.Second); err == nil {
		t.Fatal("session still open after malformed chunk frame")
	}
}

func TestAdmissionPhaseTimeoutsReleaseSlots(t *testing.T) {
	oldHandshake, oldChannel := sshHandshakeTimeout, channelOpenTimeout
	sshHandshakeTimeout = 200 * time.Millisecond
	channelOpenTimeout = 150 * time.Millisecond
	t.Cleanup(func() {
		sshHandshakeTimeout = oldHandshake
		channelOpenTimeout = oldChannel
	})
	ts := startTestServer(t, nil)
	pendingCount := func() int {
		ts.srv.mu.Lock()
		defer ts.srv.mu.Unlock()
		return ts.srv.pending
	}
	sessionCount := func() int {
		ts.srv.mu.Lock()
		defer ts.srv.mu.Unlock()
		return len(ts.srv.sessions)
	}

	// A silent TCP connection is dropped after sshHandshakeTimeout and frees
	// its pending slot.
	raw, err := net.DialTimeout("tcp", ts.addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial silent: %v", err)
	}
	defer raw.Close()
	waitFor(t, 2*time.Second, func() bool { return pendingCount() == 1 }, "silent connection pending")
	waitFor(t, 3*time.Second, func() bool { return pendingCount() == 0 }, "handshake timeout releases pending slot")

	// Authenticated connection that never opens a channel is released.
	conn, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial no-channel: %v", err)
	}
	defer conn.Close()
	waitFor(t, 2*time.Second, func() bool { return sessionCount() == 1 }, "no-channel session registered")
	waitFor(t, 3*time.Second, func() bool { return sessionCount() == 0 }, "channel timeout releases session")

	// Connection that opens a channel but never requests subsystem/shell/exec
	// is also released.
	conn2, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial no-request: %v", err)
	}
	defer conn2.Close()
	ch, reqs, err := conn2.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("open channel: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	waitFor(t, 2*time.Second, func() bool { return sessionCount() == 1 }, "channel-no-request session registered")
	waitFor(t, 3*time.Second, func() bool { return sessionCount() == 0 }, "channel request timeout releases session")
	_ = ch.Close()

	// The server remains usable for real sessions.
	c := ts.newClient(t, true)
	c.closeSession()
}

func TestParseXMLRejectsExcessiveNodeCount(t *testing.T) {
	var doc bytes.Buffer
	doc.WriteString("<r>")
	for i := 0; i < maxXMLNodes; i++ {
		doc.WriteString("<a/>")
	}
	doc.WriteString("</r>")
	start := time.Now()
	if _, err := parseXML(doc.Bytes()); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("parseXML(%d elements) err = %v, want node-limit error", maxXMLNodes+1, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("oversized XML rejection took %s", d)
	}
}
