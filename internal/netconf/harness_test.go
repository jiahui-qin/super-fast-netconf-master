package netconf

import (
	"context"
	"errors"
	"io"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

var errTestTimeout = errors.New("test timeout")

type testNetconfServer struct {
	t      *testing.T
	srv    *Server
	addr   string
	schema *model.Schema
	store  *fakeStore
	codec  *fakeCodec
	svc    api.Services
}

func startTestServer(t *testing.T, mutate func(*api.Services)) *testNetconfServer {
	t.Helper()
	schema := testSchema()
	store := newFakeStore()
	codec := newFakeCodec(schema)
	svc := api.Services{
		Schema: schema,
		Store:  store,
		Codec:  codec,
		Events: newFakeNotifier(),
		RPC:    newFakeRPC(),
		State:  &fakeState{tree: stateTree(t, schema)},
		Auth:   fakeAuth{user: "admin", pass: "admin"},
	}
	if mutate != nil {
		mutate(&svc)
	}
	srv, err := New(Config{Addr: "127.0.0.1:0"}, svc)
	if err != nil {
		t.Fatalf("netconf.New: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("netconf.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Close(ctx); err != nil {
			t.Errorf("netconf.Close: %v", err)
		}
	})
	ln := srv.ListenAddr()
	if ln == nil {
		t.Fatal("ListenAddr nil after Start")
	}
	return &testNetconfServer{
		t:      t,
		srv:    srv,
		addr:   ln.String(),
		schema: schema,
		store:  store,
		codec:  codec,
		svc:    svc,
	}
}

func (s *fakeStore) setSnapshot(ds model.Datastore, tree *model.Tree) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshots[ds] = tree
}

func testConfigTree(t *testing.T, schema *model.Schema) *model.Tree {
	t.Helper()
	full := filterTestTree(t, schema)
	delete(full.Root.Children, q(modMon, "netconf-state"))
	return full
}

func dialSSH(addr, user, pass string) (*ssh.Client, error) {
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.Password(pass)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         3 * time.Second,
	}
	return ssh.Dial("tcp", addr, cfg)
}

type testClient struct {
	t         *testing.T
	conn      *ssh.Client
	ch        ssh.Channel
	chunked   bool
	fr        *frameReader
	sessionID string
	hello     *xmlNode
	nextID    int
}

func (ts *testNetconfServer) newClient(t *testing.T, base11 bool) *testClient {
	t.Helper()
	return ts.newClientAuth(t, "admin", "admin", base11)
}

func (ts *testNetconfServer) newClientAuth(t *testing.T, user, pass string, base11 bool) *testClient {
	t.Helper()
	conn, err := dialSSH(ts.addr, user, pass)
	if err != nil {
		t.Fatalf("ssh dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("open session channel: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	return openNetconfChannel(t, conn, ch, "subsystem", ssh.Marshal(struct{ Name string }{Name: "netconf"}), base11)
}

func openNetconfChannel(t *testing.T, conn *ssh.Client, ch ssh.Channel, reqType string, payload []byte, base11 bool) *testClient {
	t.Helper()
	ok, err := ch.SendRequest(reqType, true, payload)
	if err != nil || !ok {
		t.Fatalf("channel request %s rejected: ok=%v err=%v", reqType, ok, err)
	}
	helloRaw := readRawEOM(t, ch)
	hello, err := parseXML(helloRaw)
	if err != nil {
		t.Fatalf("parse server hello: %v\n%s", err, helloRaw)
	}
	if hello.Local != "hello" || hello.Space != xmlnsBase10 {
		t.Fatalf("unexpected server hello root %s %s", hello.Space, hello.Local)
	}
	sidElem := hello.child("session-id")
	if sidElem == nil {
		t.Fatal("server hello missing session-id")
	}
	sid := trimSpaceString(sidElem.Text)
	// Client hello (always EOM).
	writeAllT(t, ch, []byte(clientHelloXML(base11)+eomDelimiter))
	return &testClient{
		t:         t,
		conn:      conn,
		ch:        ch,
		chunked:   base11,
		fr:        newFrameReader(ch, base11, DefaultMaxMessageBytes),
		sessionID: sid,
		hello:     hello,
	}
}

func clientHelloXML(base11 bool) string {
	caps := `<capability>` + CapBase10 + `</capability>`
	if base11 {
		caps += `<capability>` + CapBase11 + `</capability>`
	}
	return `<hello xmlns="` + xmlnsBase10 + `"><capabilities>` + caps + `</capabilities></hello>`
}

func readRawEOM(t *testing.T, r io.Reader) []byte {
	t.Helper()
	var buf []byte
	var one [1]byte
	for {
		n, err := r.Read(one[:])
		if n > 0 {
			buf = append(buf, one[0])
			if len(buf) >= len(eomDelimiter) && string(buf[len(buf)-len(eomDelimiter):]) == eomDelimiter {
				return buf[:len(buf)-len(eomDelimiter)]
			}
		}
		if err != nil {
			t.Fatalf("read hello: %v (got %q)", err, buf)
		}
		if len(buf) > 1<<20 {
			t.Fatal("hello exceeds 1 MiB")
		}
	}
}

func writeAllT(t *testing.T, w io.Writer, b []byte) {
	t.Helper()
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		b = b[n:]
	}
}

func (c *testClient) writeAll(b []byte) {
	c.t.Helper()
	writeAllT(c.t, c.ch, b)
}

func (c *testClient) frameBytes(payload []byte) []byte {
	if c.chunked {
		var b []byte
		b = append(b, '\n', '#')
		b = strconv.AppendInt(b, int64(len(payload)), 10)
		b = append(b, '\n')
		b = append(b, payload...)
		b = append(b, '\n', '#', '#', '\n')
		return b
	}
	b := make([]byte, 0, len(payload)+len(eomDelimiter))
	b = append(b, payload...)
	b = append(b, eomDelimiter...)
	return b
}

func (c *testClient) sendPayload(payload []byte) {
	c.writeAll(c.frameBytes(payload))
}

func (c *testClient) sendMultiChunk(payload []byte, sizes []int) {
	c.t.Helper()
	if !c.chunked {
		c.sendPayload(payload)
		return
	}
	var b []byte
	off := 0
	for _, sz := range sizes {
		if off >= len(payload) {
			break
		}
		end := off + sz
		if end > len(payload) {
			end = len(payload)
		}
		b = append(b, '\n', '#')
		b = strconv.AppendInt(b, int64(end-off), 10)
		b = append(b, '\n')
		b = append(b, payload[off:end]...)
		off = end
	}
	if off < len(payload) {
		b = append(b, '\n', '#')
		b = strconv.AppendInt(b, int64(len(payload)-off), 10)
		b = append(b, '\n')
		b = append(b, payload[off:]...)
	}
	b = append(b, '\n', '#', '#', '\n')
	c.writeAll(b)
}

func (c *testClient) readMessage(timeout time.Duration) ([]byte, error) {
	type res struct {
		msg []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		m, err := c.fr.readMessage()
		ch <- res{m, err}
	}()
	select {
	case r := <-ch:
		return r.msg, r.err
	case <-time.After(timeout):
		return nil, errTestTimeout
	}
}

func (c *testClient) readMessageT() []byte {
	c.t.Helper()
	msg, err := c.readMessage(5 * time.Second)
	if err != nil {
		c.t.Fatalf("read reply: %v", err)
	}
	return msg
}

func (c *testClient) allocID() string {
	c.nextID++
	return strconv.Itoa(c.nextID)
}

func (c *testClient) rpcRawID(opXML, id string) *xmlNode {
	c.t.Helper()
	msg := `<rpc message-id="` + xmlEscapeAttr(id) + `" xmlns="` + xmlnsBase10 + `">` + opXML + `</rpc>`
	c.sendPayload([]byte(msg))
	raw := c.readMessageT()
	root, err := parseXML(raw)
	if err != nil {
		c.t.Fatalf("parse reply: %v\n%s", err, raw)
	}
	if root.Local != "rpc-reply" || (root.Space != xmlnsBase10 && root.Space != "") {
		c.t.Fatalf("unexpected reply root <%s xmlns=%q>: %s", root.Local, root.Space, raw)
	}
	if got, ok := root.attr("message-id"); !ok || got != id {
		c.t.Fatalf("reply message-id = %q (ok=%v), want %q", got, ok, id)
	}
	return root
}

func (c *testClient) rawRPCXML(raw string) *xmlNode {
	c.t.Helper()
	c.sendPayload([]byte(raw))
	msg := c.readMessageT()
	root, err := parseXML(msg)
	if err != nil {
		c.t.Fatalf("parse reply: %v\n%s", err, msg)
	}
	return root
}

func (c *testClient) rpc(opXML string) *xmlNode {
	c.t.Helper()
	id := c.allocID()
	return c.rpcRawID(opXML, id)
}

func (c *testClient) rpcExpectOK(opXML string) {
	c.t.Helper()
	reply := c.rpc(opXML)
	if reply.child("ok") == nil {
		c.t.Fatalf("expected <ok/>, got reply: %s", standaloneXML(reply))
	}
	if errNode := reply.child("rpc-error"); errNode != nil {
		c.t.Fatalf("unexpected rpc-error: %+v", parseRPCError(errNode))
	}
}

func (c *testClient) closeSession() {
	c.t.Helper()
	c.rpcExpectOK(`<close-session/>`)
	// Server closes the channel after replying.
	if _, err := c.readMessage(3 * time.Second); err == nil {
		c.t.Fatal("expected channel close after close-session")
	}
}

type rpcErrorInfo struct {
	Type     model.ErrorType
	Tag      model.ErrorTag
	Severity model.ErrorSeverity
	AppTag   string
	Path     string
	Message  string
	Info     map[string]string
}

func parseRPCError(n *xmlNode) rpcErrorInfo {
	e := rpcErrorInfo{Info: map[string]string{}}
	if n == nil {
		return e
	}
	for _, c := range n.Children {
		switch c.Local {
		case "error-type":
			e.Type = model.ErrorType(c.Text)
		case "error-tag":
			e.Tag = model.ErrorTag(c.Text)
		case "error-severity":
			e.Severity = model.ErrorSeverity(c.Text)
		case "error-app-tag":
			e.AppTag = c.Text
		case "error-path":
			e.Path = c.Text
		case "error-message":
			e.Message = c.Text
		case "error-info":
			for _, ic := range c.Children {
				e.Info[ic.Local] = ic.Text
			}
		}
	}
	return e
}

func replyErrors(n *xmlNode) []rpcErrorInfo {
	var out []rpcErrorInfo
	if n == nil {
		return out
	}
	for _, c := range n.Children {
		if c.Local == "rpc-error" {
			out = append(out, parseRPCError(c))
		}
	}
	return out
}

func firstReplyError(t *testing.T, reply *xmlNode) rpcErrorInfo {
	t.Helper()
	errs := replyErrors(reply)
	if len(errs) == 0 {
		t.Fatalf("expected rpc-error, got reply: %s", standaloneXML(reply))
	}
	return errs[0]
}

func dataChild(t *testing.T, reply *xmlNode) *xmlNode {
	t.Helper()
	d := reply.child("data")
	if d == nil {
		t.Fatalf("reply has no <data>: %s", standaloneXML(reply))
	}
	return d
}

func findChildNS(t *testing.T, parent *xmlNode, ns, local string) *xmlNode {
	t.Helper()
	for _, c := range parent.Children {
		if c.Local == local && c.Space == ns {
			return c
		}
	}
	return nil
}

func findChildLocal(parent *xmlNode, local string) *xmlNode {
	for _, c := range parent.Children {
		if c.Local == local {
			return c
		}
	}
	return nil
}

func descXML(n *xmlNode) string {
	if n == nil {
		return "<nil>"
	}
	return string(standaloneXML(n))
}
