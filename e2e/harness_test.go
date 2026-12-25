//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	exsysNS    = "urn:example:yang:example-system"
	exaugNS    = "urn:example:yang:example-augment"
	netconfNS  = "urn:ietf:params:xml:ns:netconf:base:1.0"
	restconfNS = "urn:ietf:params:xml:ns:yang:ietf-restconf"
	monNS      = "urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring"
	notifNS    = "urn:ietf:params:xml:ns:netconf:notification:1.0"
)

const maxNetconfMessage = 8 << 20

var eomDelimiter = []byte("]]>]]>")

func splitStdoutLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// --- repo / binary discovery ---

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Dir(filepath.Dir(file))
}

func lightyBin(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("LIGHTY_BIN"); v != "" {
		if !fileExists(v) {
			t.Fatalf("LIGHTY_BIN=%q not found", v)
		}
		return v
	}
	p := filepath.Join(repoRoot(t), "bin", "lighty")
	if !fileExists(p) {
		t.Fatalf("bin/lighty not found at %s; run scripts/acceptance.sh or `go build -o bin/lighty ./cmd/lighty`", p)
	}
	return p
}

func modelsDir(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("LIGHTY_MODELS"); v != "" {
		return v
	}
	return filepath.Join(repoRoot(t), "models")
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// --- server harness ---

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type serverHarness struct {
	t            *testing.T
	bin          string
	models       string
	netconfAddr  string
	restconfAddr string
	username     string
	password     string
	cmd          *exec.Cmd
	stderr       *lockedBuf
	stdoutLines  []string
	lineMu       sync.Mutex
	waitCh       chan error
	stopped      bool
	exitErr      error
}

func reservePort(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve loopback port: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	_ = ln.Close()
	return fmt.Sprintf("127.0.0.1:%d", addr.Port), addr.Port
}

func reserveTwoPorts(t *testing.T) (string, string) {
	t.Helper()
	a, pa := reservePort(t)
	b, pb := reservePort(t)
	for pa == pb {
		b, pb = reservePort(t)
	}
	return a, b
}

// startServer reserves fresh loopback ports, starts `lighty serve`, waits for
// the exact "LIGHTY READY" line and both listeners to be dialable, retrying on
// a bind race. Cleanup always terminates the process gracefully.
func startServer(t *testing.T) *serverHarness {
	t.Helper()
	const maxAttempts = 5
	var lastErr string
	for attempt := 0; attempt < maxAttempts; attempt++ {
		netAddr, restAddr := reserveTwoPorts(t)
		h := &serverHarness{
			t:            t,
			bin:          lightyBin(t),
			models:       modelsDir(t),
			netconfAddr:  netAddr,
			restconfAddr: restAddr,
			username:     "admin",
			password:     "admin",
			stderr:       &lockedBuf{},
			waitCh:       make(chan error, 1),
		}
		cmd := exec.Command(h.bin,
			"serve",
			"--models", h.models,
			"--netconf-addr", h.netconfAddr,
			"--restconf-addr", h.restconfAddr,
			"--username", h.username,
			"--password", h.password,
		)
		cmd.Stderr = h.stderr
		stdoutPipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("stdout pipe: %v", err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatalf("spawn lighty serve: %v", err)
		}
		h.cmd = cmd
		go func() {
			h.waitCh <- cmd.Wait()
		}()
		lines := make(chan string, 32)
		scanDone := make(chan struct{})
		go func() {
			defer close(scanDone)
			sc := bufio.NewScanner(stdoutPipe)
			sc.Buffer(make([]byte, 64*1024), 1<<20)
			for sc.Scan() {
				line := sc.Text()
				h.lineMu.Lock()
				h.stdoutLines = append(h.stdoutLines, line)
				h.lineMu.Unlock()
				lines <- line
			}
			close(lines)
		}()

		ready := false
		exited := false
		deadline := time.Now().Add(15 * time.Second)
		var earlyExit error
		for !ready {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				break
			}
			select {
			case line, ok := <-lines:
				if !ok {
					select {
					case earlyExit = <-h.waitCh:
						h.exitErr = earlyExit
						exited = true
					case <-time.After(300 * time.Millisecond):
					}
					goto attemptDone
				}
				if line != "LIGHTY READY" {
					_ = cmd.Process.Kill()
					<-h.waitCh
					t.Fatalf("stdout contract violation: unexpected line before LIGHTY READY: %q\nstderr:\n%s", line, h.stderr.String())
				}
				ready = true
			case <-time.After(minDuration(remaining, 20*time.Millisecond)):
			}
		}
	attemptDone:
		if !ready {
			if !exited {
				_ = cmd.Process.Kill()
				select {
				case earlyExit = <-h.waitCh:
				case <-time.After(2 * time.Second):
				}
			}
			lastErr = fmt.Sprintf("no LIGHTY READY within 15s (exit=%v)\nstderr:\n%s", earlyExit, h.stderr.String())
			// Retry if this looks like a bind race.
			if strings.Contains(h.stderr.String(), "address already in use") || strings.Contains(h.stderr.String(), "bind") {
				continue
			}
			t.Fatalf("server failed to start: %s", lastErr)
			continue
		}
		if err := waitDialable(h.netconfAddr, 3*time.Second); err != nil {
			h.stopRaw()
			t.Fatalf("NETCONF port %s not dialable after READY: %v\nstderr:\n%s", h.netconfAddr, err, h.stderr.String())
		}
		if err := waitDialable(h.restconfAddr, 3*time.Second); err != nil {
			h.stopRaw()
			t.Fatalf("RESTCONF port %s not dialable after READY: %v\nstderr:\n%s", h.restconfAddr, err, h.stderr.String())
		}
		t.Cleanup(func() {
			if !h.stopped {
				if err := h.stopWith(syscall.SIGTERM, 8*time.Second); err != nil {
					t.Errorf("server cleanup: %v", err)
				}
			}
		})
		return h
	}
	t.Fatalf("server failed to start after %d attempts: %s", maxAttempts, lastErr)
	return nil
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func waitDialable(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("last dial error: %w", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (h *serverHarness) stopRaw() {
	if h.stopped {
		return
	}
	h.stopped = true
	if h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
	select {
	case h.exitErr = <-h.waitCh:
	case <-time.After(3 * time.Second):
	}
}

func (h *serverHarness) stopWith(sig syscall.Signal, timeout time.Duration) error {
	if h.stopped {
		if h.exitErr != nil {
			return fmt.Errorf("server had exited with %v\nstderr:\n%s", h.exitErr, h.stderr.String())
		}
		return nil
	}
	h.stopped = true
	if err := h.cmd.Process.Signal(sig); err != nil {
		_ = h.cmd.Process.Kill()
		<-h.waitCh
		return fmt.Errorf("signal %v: %w", sig, err)
	}
	select {
	case h.exitErr = <-h.waitCh:
	case <-time.After(timeout):
		_ = h.cmd.Process.Kill()
		<-h.waitCh
		return fmt.Errorf("server did not exit within %s after %v; killed\nstderr:\n%s", timeout, sig, h.stderr.String())
	}
	if h.exitErr != nil {
		return fmt.Errorf("server exited with %v after %v\nstderr:\n%s", h.exitErr, sig, h.stderr.String())
	}
	return nil
}

func (h *serverHarness) stop(t *testing.T) {
	t.Helper()
	if err := h.stopWith(syscall.SIGTERM, 8*time.Second); err != nil {
		t.Fatalf("%v", err)
	}
}

func (h *serverHarness) stdoutSnapshot() []string {
	h.lineMu.Lock()
	defer h.lineMu.Unlock()
	return append([]string(nil), h.stdoutLines...)
}

// --- NETCONF framing (RFC 6242) ---

func readMessage(r *bufio.Reader) ([]byte, error) {
	b, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	if b[0] == '\n' || b[0] == '#' {
		return readChunkedMessage(r)
	}
	return readEOMMessage(r)
}

func readEOMMessage(r *bufio.Reader) ([]byte, error) {
	var buf bytes.Buffer
	window := make([]byte, 0, len(eomDelimiter))
	for {
		c, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		buf.WriteByte(c)
		if len(window) == cap(window) {
			copy(window, window[1:])
			window = window[:len(window)-1]
		}
		window = append(window, c)
		if len(window) == len(eomDelimiter) && bytes.Equal(window, eomDelimiter) {
			out := buf.Bytes()
			return append([]byte(nil), out[:len(out)-len(eomDelimiter)]...), nil
		}
		if buf.Len() > maxNetconfMessage {
			return nil, fmt.Errorf("NETCONF message exceeds %d bytes", maxNetconfMessage)
		}
	}
}

func readChunkedMessage(r *bufio.Reader) ([]byte, error) {
	var buf bytes.Buffer
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b != '\n' {
			return nil, fmt.Errorf("chunked framing: expected newline, got %q", b)
		}
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("chunked framing: read header: %w", err)
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "##" {
			return buf.Bytes(), nil
		}
		if !strings.HasPrefix(line, "#") {
			return nil, fmt.Errorf("chunked framing: bad header %q", line)
		}
		n, err := strconv.Atoi(line[1:])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("chunked framing: bad chunk length %q", line[1:])
		}
		if n > maxNetconfMessage || buf.Len()+n > maxNetconfMessage {
			return nil, fmt.Errorf("NETCONF message exceeds %d bytes", maxNetconfMessage)
		}
		if n == 0 {
			continue
		}
		if _, err := io.CopyN(&buf, r, int64(n)); err != nil {
			return nil, fmt.Errorf("chunked framing: read %d-byte chunk: %w", n, err)
		}
	}
}

func writeEOMMessage(w *bufio.Writer, msg []byte) error {
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if _, err := w.Write(eomDelimiter); err != nil {
		return err
	}
	return w.Flush()
}

func writeChunkedMessage(w *bufio.Writer, msg []byte) error {
	return writeChunkedSplit(w, msg, 1)
}

func writeChunkedSplit(w *bufio.Writer, msg []byte, parts int) error {
	if parts < 1 {
		parts = 1
	}
	if len(msg) == 0 {
		if _, err := io.WriteString(w, "\n##\n"); err != nil {
			return err
		}
		return w.Flush()
	}
	size := (len(msg) + parts - 1) / parts
	for off := 0; off < len(msg); off += size {
		end := off + size
		if end > len(msg) {
			end = len(msg)
		}
		chunk := msg[off:end]
		if _, err := fmt.Fprintf(w, "\n#%d\n", len(chunk)); err != nil {
			return err
		}
		if _, err := w.Write(chunk); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(w, "\n##\n"); err != nil {
		return err
	}
	return w.Flush()
}

// --- generic XML tree ---

type xmlElem struct {
	Name     xml.Name
	Attrs    []xml.Attr
	Text     string
	Children []*xmlElem
}

func parseXMLTree(data []byte) (*xmlElem, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var root *xmlElem
	var stack []*xmlElem
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := &xmlElem{Name: t.Name, Attrs: append([]xml.Attr(nil), t.Attr...)}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("multiple root elements")
				}
				root = e
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, e)
			}
			stack = append(stack, e)
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("unbalanced end element")
			}
			stack = stack[:len(stack)-1]
		}
	}
	if root == nil {
		return nil, errors.New("no root element")
	}
	if len(stack) != 0 {
		return nil, errors.New("unclosed elements")
	}
	return root, nil
}

func (e *xmlElem) child(local string) *xmlElem {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Name.Local == local {
			return c
		}
	}
	return nil
}

func (e *xmlElem) childNS(local, ns string) *xmlElem {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Name.Local == local && c.Name.Space == ns {
			return c
		}
	}
	return nil
}

func (e *xmlElem) children(local string) []*xmlElem {
	if e == nil {
		return nil
	}
	var out []*xmlElem
	for _, c := range e.Children {
		if c.Name.Local == local {
			out = append(out, c)
		}
	}
	return out
}

func (e *xmlElem) descendant(local string) *xmlElem {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Name.Local == local {
			return c
		}
		if d := c.descendant(local); d != nil {
			return d
		}
	}
	return nil
}

func (e *xmlElem) trimmedText() string { return strings.TrimSpace(e.Text) }

func (e *xmlElem) attr(local string) string {
	if e == nil {
		return ""
	}
	for _, a := range e.Attrs {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func childText(e *xmlElem, local string) string {
	c := e.child(local)
	if c == nil {
		return ""
	}
	return c.trimmedText()
}

func findText(e *xmlElem, local string) string {
	c := e.descendant(local)
	if c == nil {
		return ""
	}
	return c.trimmedText()
}

// --- NETCONF client ---

type helloBody struct {
	Capabilities []string `xml:"capabilities>capability"`
	SessionID    string   `xml:"session-id"`
}

type rpcErrInfo struct {
	Type          string
	Tag           string
	Severity      string
	Path          string
	Message       string
	InfoSessionID string
}

type rpcReply struct {
	Raw       string
	MessageID string
	HasOK     bool
	HasData   bool
	Errors    []rpcErrInfo
	Root      *xmlElem
}

func (r *rpcReply) tag() string {
	if len(r.Errors) == 0 {
		return ""
	}
	return r.Errors[0].Tag
}

func (r *rpcReply) firstError() *rpcErrInfo {
	if len(r.Errors) == 0 {
		return nil
	}
	return &r.Errors[0]
}

type ncClient struct {
	t         *testing.T
	client    *ssh.Client
	session   *ssh.Session
	stdin     *bufio.Writer
	stdout    *bufio.Reader
	chunked   bool
	nextID    int
	sessionID string
	hello     helloBody
	closed    bool
}

func (h *serverHarness) dialNETCONF(t *testing.T, chunked bool) *ncClient {
	t.Helper()
	cfg := &ssh.ClientConfig{
		User:            h.username,
		Auth:            []ssh.AuthMethod{ssh.Password(h.password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // test-only: ephemeral host key
		Timeout:         10 * time.Second,
	}
	client, err := ssh.Dial("tcp", h.netconfAddr, cfg)
	if err != nil {
		t.Fatalf("ssh dial NETCONF %s: %v", h.netconfAddr, err)
	}
	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		t.Fatalf("ssh new session: %v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		t.Fatalf("ssh stdin pipe: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		_ = client.Close()
		t.Fatalf("ssh stdout pipe: %v", err)
	}
	if err := sess.RequestSubsystem("netconf"); err != nil {
		_ = sess.Close()
		_ = client.Close()
		t.Fatalf("request subsystem netconf: %v", err)
	}
	c := &ncClient{
		t:       t,
		client:  client,
		session: sess,
		stdin:   bufio.NewWriterSize(stdin, 32<<10),
		stdout:  bufio.NewReaderSize(stdout, 32<<10),
		chunked: chunked,
	}
	t.Cleanup(func() {
		if !c.closed {
			_ = sess.Close()
			_ = client.Close()
		}
	})

	serverHello, err := readMessage(c.stdout)
	if err != nil {
		t.Fatalf("read server hello: %v", err)
	}
	if err := xml.Unmarshal(serverHello, &c.hello); err != nil {
		t.Fatalf("parse server hello %q: %v", serverHello, err)
	}
	if len(c.hello.Capabilities) == 0 {
		t.Fatalf("server hello has no capabilities: %q", serverHello)
	}
	c.sessionID = strings.TrimSpace(c.hello.SessionID)
	if c.sessionID == "" {
		t.Fatalf("server hello has no session-id: %q", serverHello)
	}
	hasCap := func(want string) bool {
		for _, cap := range c.hello.Capabilities {
			if cap == want {
				return true
			}
		}
		return false
	}
	if !hasCap("urn:ietf:params:netconf:base:1.0") {
		t.Fatalf("server hello missing base:1.0: %v", c.hello.Capabilities)
	}
	caps := "<capability>urn:ietf:params:netconf:base:1.0</capability>"
	if chunked {
		if !hasCap("urn:ietf:params:netconf:base:1.1") {
			t.Fatalf("chunked client requested base:1.1 but server capabilities lack it: %v", c.hello.Capabilities)
		}
		caps += "<capability>urn:ietf:params:netconf:base:1.1</capability>"
	}
	clientHello := `<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><capabilities>` + caps + `</capabilities></hello>`
	// Hello messages always use EOM framing (RFC 6242 §4.1).
	if err := writeEOMMessage(c.stdin, []byte(clientHello)); err != nil {
		t.Fatalf("send client hello: %v", err)
	}
	return c
}

func (c *ncClient) hasCapability(want string) bool {
	for _, cap := range c.hello.Capabilities {
		if cap == want {
			return true
		}
	}
	return false
}

func (c *ncClient) sendRPC(t *testing.T, inner string) string {
	t.Helper()
	c.nextID++
	msg := fmt.Sprintf(`<rpc message-id="%d" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">%s</rpc>`, c.nextID, inner)
	if c.chunked {
		if err := writeChunkedMessage(c.stdin, []byte(msg)); err != nil {
			t.Fatalf("write chunked rpc: %v", err)
		}
	} else {
		if err := writeEOMMessage(c.stdin, []byte(msg)); err != nil {
			t.Fatalf("write EOM rpc: %v", err)
		}
	}
	reply, err := readMessage(c.stdout)
	if err != nil {
		t.Fatalf("read rpc-reply: %v", err)
	}
	return string(reply)
}

func (c *ncClient) sendRPCChunkedSplit(t *testing.T, inner string, parts int) string {
	t.Helper()
	c.nextID++
	msg := fmt.Sprintf(`<rpc message-id="%d" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">%s</rpc>`, c.nextID, inner)
	if !c.chunked {
		t.Fatal("sendRPCChunkedSplit requires a chunked session")
	}
	if err := writeChunkedSplit(c.stdin, []byte(msg), parts); err != nil {
		t.Fatalf("write multi-chunk rpc: %v", err)
	}
	reply, err := readMessage(c.stdout)
	if err != nil {
		t.Fatalf("read rpc-reply: %v", err)
	}
	return string(reply)
}

func parseRPCReply(t *testing.T, raw string) *rpcReply {
	t.Helper()
	root, err := parseXMLTree([]byte(raw))
	if err != nil {
		t.Fatalf("parse rpc-reply XML %q: %v", raw, err)
	}
	r := &rpcReply{Raw: raw, Root: root}
	if root.Name.Local != "rpc-reply" {
		t.Fatalf("expected <rpc-reply>, got <%s>: %q", root.Name.Local, raw)
	}
	r.MessageID = root.attr("message-id")
	for _, ch := range root.Children {
		switch ch.Name.Local {
		case "ok":
			r.HasOK = true
		case "data":
			r.HasData = true
		case "rpc-error":
			ei := rpcErrInfo{
				Type:     childText(ch, "error-type"),
				Tag:      childText(ch, "error-tag"),
				Severity: childText(ch, "error-severity"),
				Path:     childText(ch, "error-path"),
				Message:  findText(ch, "error-message"),
			}
			if info := ch.child("error-info"); info != nil {
				ei.InfoSessionID = childText(info, "session-id")
			}
			r.Errors = append(r.Errors, ei)
		}
	}
	return r
}

func (c *ncClient) rpc(t *testing.T, inner string) *rpcReply {
	t.Helper()
	raw := c.sendRPC(t, inner)
	r := parseRPCReply(t, raw)
	wantID := strconv.Itoa(c.nextID)
	if r.MessageID != wantID {
		t.Fatalf("rpc-reply message-id = %q, want %q (raw=%q)", r.MessageID, wantID, raw)
	}
	return r
}

func (c *ncClient) rpcChunkedSplit(t *testing.T, inner string, parts int) *rpcReply {
	t.Helper()
	raw := c.sendRPCChunkedSplit(t, inner, parts)
	r := parseRPCReply(t, raw)
	wantID := strconv.Itoa(c.nextID)
	if r.MessageID != wantID {
		t.Fatalf("rpc-reply message-id = %q, want %q (raw=%q)", r.MessageID, wantID, raw)
	}
	return r
}

func (c *ncClient) mustOK(t *testing.T, inner string) {
	t.Helper()
	r := c.rpc(t, inner)
	if len(r.Errors) != 0 {
		t.Fatalf("RPC failed: tag=%q type=%q path=%q message=%q\nraw:\n%s", r.tag(), r.firstError().Type, r.firstError().Path, r.firstError().Message, r.Raw)
	}
	if !r.HasOK {
		t.Fatalf("RPC reply has neither <ok> nor structured data:\n%s", r.Raw)
	}
}

func (c *ncClient) mustError(t *testing.T, inner, wantTag string) *rpcErrInfo {
	t.Helper()
	r := c.rpc(t, inner)
	if len(r.Errors) == 0 {
		t.Fatalf("RPC succeeded, want rpc-error tag %q\nraw:\n%s", wantTag, r.Raw)
	}
	if r.tag() != wantTag {
		t.Fatalf("rpc-error tag = %q, want %q (type=%q path=%q message=%q)\nraw:\n%s", r.tag(), wantTag, r.firstError().Type, r.firstError().Path, r.firstError().Message, r.Raw)
	}
	return r.firstError()
}

func (c *ncClient) getConfig(t *testing.T, source, filter string) *rpcReply {
	t.Helper()
	inner := "<get-config><source><" + source + "/></source>"
	if filter != "" {
		inner += filter
	}
	inner += "</get-config>"
	r := c.rpc(t, inner)
	if len(r.Errors) != 0 {
		t.Fatalf("get-config(%s) failed: tag=%q message=%q\nraw:\n%s", source, r.tag(), r.firstError().Message, r.Raw)
	}
	if !r.HasData {
		t.Fatalf("get-config reply missing <data>:\n%s", r.Raw)
	}
	return r
}

func (c *ncClient) editConfig(t *testing.T, target, defaultOp, testOption, errorOption, configInner string) *rpcReply {
	t.Helper()
	var b strings.Builder
	b.WriteString("<edit-config><target><")
	b.WriteString(target)
	b.WriteString("/></target>")
	if defaultOp != "" {
		b.WriteString("<default-operation>")
		b.WriteString(defaultOp)
		b.WriteString("</default-operation>")
	}
	if testOption != "" {
		b.WriteString("<test-option>")
		b.WriteString(testOption)
		b.WriteString("</test-option>")
	}
	if errorOption != "" {
		b.WriteString("<error-option>")
		b.WriteString(errorOption)
		b.WriteString("</error-option>")
	}
	b.WriteString(`<config xmlns="urn:ietf:params:xml:ns:netconf:base:1.0" xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0">`)
	b.WriteString(configInner)
	b.WriteString("</config></edit-config>")
	return c.rpc(t, b.String())
}

func (c *ncClient) editConfigOK(t *testing.T, target, defaultOp, testOption, configInner string) {
	t.Helper()
	r := c.editConfig(t, target, defaultOp, testOption, "", configInner)
	if len(r.Errors) != 0 {
		t.Fatalf("edit-config failed: tag=%q type=%q path=%q message=%q\nraw:\n%s", r.tag(), r.firstError().Type, r.firstError().Path, r.firstError().Message, r.Raw)
	}
	if !r.HasOK {
		t.Fatalf("edit-config reply missing <ok>:\n%s", r.Raw)
	}
}

func (c *ncClient) closeSession(t *testing.T) {
	t.Helper()
	c.mustOK(t, "<close-session/>")
	done := make(chan struct{})
	go func() {
		_ = c.session.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("session did not close within 3s after close-session")
	}
	c.closed = true
	_ = c.client.Close()
}

func dataElem(t *testing.T, r *rpcReply) *xmlElem {
	t.Helper()
	if r.Root == nil {
		t.Fatalf("rpc-reply has no parsed root: %q", r.Raw)
	}
	d := r.Root.child("data")
	if d == nil {
		t.Fatalf("rpc-reply has no <data> element:\n%s", r.Raw)
	}
	return d
}

func systemFromData(t *testing.T, r *rpcReply) *xmlElem {
	t.Helper()
	d := dataElem(t, r)
	sys := d.childNS("system", exsysNS)
	if sys == nil {
		t.Fatalf("data has no example-system <system> (ns=%s):\n%s", exsysNS, r.Raw)
	}
	return sys
}

func interfaceByName(t *testing.T, sys *xmlElem, name string) *xmlElem {
	t.Helper()
	for _, iface := range sys.children("interface") {
		if childText(iface, "name") == name {
			return iface
		}
	}
	return nil
}

// --- RESTCONF client ---

type restClient struct {
	baseURL  string
	username string
	password string
	hc       *http.Client
}

type restResp struct {
	Status      int
	Header      http.Header
	Body        []byte
	ContentType string
	Location    string
}

func (h *serverHarness) restClient(t *testing.T) *restClient {
	t.Helper()
	tr := &http.Transport{Proxy: nil}
	return &restClient{
		baseURL:  "http://" + h.restconfAddr,
		username: h.username,
		password: h.password,
		hc:       &http.Client{Transport: tr, Timeout: 15 * time.Second},
	}
}

func (c *restClient) do(t *testing.T, method, path, contentType, accept string, body []byte) restResp {
	t.Helper()
	return c.doAuth(t, method, path, contentType, accept, body, c.username, c.password, true)
}

func (c *restClient) doNoAuth(t *testing.T, method, path, contentType, accept string, body []byte) restResp {
	t.Helper()
	return c.doAuth(t, method, path, contentType, accept, body, "", "", false)
}

func (c *restClient) doAuth(t *testing.T, method, path, contentType, accept string, body []byte, user, pass string, useAuth bool) restResp {
	t.Helper()
	url := c.baseURL + path
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatalf("build %s %s: %v", method, path, err)
	}
	if useAuth {
		req.SetBasicAuth(user, pass)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	data, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("%s %s read body: %v", method, path, err)
	}
	return restResp{
		Status:      resp.StatusCode,
		Header:      resp.Header,
		Body:        data,
		ContentType: resp.Header.Get("Content-Type"),
		Location:    resp.Header.Get("Location"),
	}
}

func (r restResp) String() string {
	return fmt.Sprintf("status=%d content-type=%q location=%q body=%q", r.Status, r.ContentType, r.Location, string(r.Body))
}

func decodeJSON(t *testing.T, body []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode JSON %q: %v", body, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("trailing data after JSON %q (err=%v)", body, err)
	}
	return v
}

func asObj(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s: got %T (%v), want JSON object", what, v, v)
	}
	return m
}

func asArr(t *testing.T, v any, what string) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: got %T (%v), want JSON array", what, v, v)
	}
	return a
}

func asStr(t *testing.T, v any, what string) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s: got %T (%v), want string", what, v, v)
	}
	return s
}

func asInt(t *testing.T, v any, what string) int64 {
	t.Helper()
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			t.Fatalf("%s: got number %q, want integer", what, n.String())
		}
		return i
	case float64:
		return int64(n)
	default:
		t.Fatalf("%s: got %T (%v), want JSON number", what, v, v)
		return 0
	}
}

func mapKey(m map[string]any, suffix string) (string, any, bool) {
	if v, ok := m[suffix]; ok {
		return suffix, v, true
	}
	for k, v := range m {
		if strings.HasSuffix(k, ":"+suffix) {
			return k, v, true
		}
	}
	return "", nil, false
}

func mustMapKey(t *testing.T, m map[string]any, suffix string) any {
	t.Helper()
	_, v, ok := mapKey(m, suffix)
	if !ok {
		t.Fatalf("JSON object missing key %q: %v", suffix, m)
	}
	return v
}

// extractRestErrorTag returns the first error-tag from an RFC 8040 JSON or XML
// error document.
func extractRestErrorTag(body []byte, contentType string) (tag string, err error) {
	isXML := strings.Contains(contentType, "xml") || (contentType == "" && bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")))
	if isXML {
		root, err := parseXMLTree(body)
		if err != nil {
			return "", fmt.Errorf("parse XML error body: %w", err)
		}
		if root.Name.Local != "errors" {
			return "", fmt.Errorf("XML error body root = <%s>, want <errors>", root.Name.Local)
		}
		tagElem := root.descendant("error-tag")
		if tagElem == nil {
			return "", errors.New("XML error body missing <error-tag>")
		}
		if errElem := root.descendant("error-type"); errElem == nil {
			return "", errors.New("XML error body missing <error-type>")
		}
		return tagElem.trimmedText(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return "", fmt.Errorf("decode JSON error body %q: %w", body, err)
	}
	obj, ok := doc.(map[string]any)
	if !ok {
		return "", fmt.Errorf("JSON error body is %T, want object", doc)
	}
	_, errorsVal, ok := mapKey(obj, "errors")
	if !ok {
		return "", fmt.Errorf("JSON error body missing errors member: %s", body)
	}
	errsObj, ok := errorsVal.(map[string]any)
	if !ok {
		return "", fmt.Errorf("JSON errors member is %T, want object", errorsVal)
	}
	_, errListVal, ok := mapKey(errsObj, "error")
	if !ok {
		return "", errors.New("JSON errors object missing error array")
	}
	errList, ok := errListVal.([]any)
	if !ok || len(errList) == 0 {
		return "", fmt.Errorf("JSON errors.error is %T, want non-empty array", errListVal)
	}
	first, ok := errList[0].(map[string]any)
	if !ok {
		return "", fmt.Errorf("JSON errors.error[0] is %T, want object", errList[0])
	}
	tagVal, ok := first["error-tag"]
	if !ok {
		if _, v, ok2 := mapKey(first, "error-tag"); ok2 {
			tagVal = v
		} else {
			return "", errors.New("JSON error object missing error-tag")
		}
	}
	if _, ok := first["error-type"]; !ok {
		if _, _, ok2 := mapKey(first, "error-type"); !ok2 {
			return "", errors.New("JSON error object missing error-type")
		}
	}
	s, ok := tagVal.(string)
	if !ok {
		return "", fmt.Errorf("error-tag is %T, want string", tagVal)
	}
	return s, nil
}

func assertRestError(t *testing.T, r restResp, wantStatus int, wantTag string) {
	t.Helper()
	if r.Status != wantStatus {
		t.Fatalf("HTTP status = %d, want %d (%s)", r.Status, wantStatus, r)
	}
	if !strings.HasPrefix(r.ContentType, "application/yang-data+") {
		t.Fatalf("error response Content-Type = %q, want application/yang-data+json/xml (%s)", r.ContentType, r)
	}
	tag, err := extractRestErrorTag(r.Body, r.ContentType)
	if err != nil {
		t.Fatalf("parse error body: %v (%s)", err, r)
	}
	if tag != wantTag {
		t.Fatalf("error-tag = %q, want %q (%s)", tag, wantTag, r)
	}
}

func assertRestErrorStatus(t *testing.T, r restResp, wantStatus int) string {
	t.Helper()
	if r.Status != wantStatus {
		t.Fatalf("HTTP status = %d, want %d (%s)", r.Status, wantStatus, r)
	}
	if !strings.HasPrefix(r.ContentType, "application/yang-data+") {
		t.Fatalf("error response Content-Type = %q, want application/yang-data+json/xml (%s)", r.ContentType, r)
	}
	tag, err := extractRestErrorTag(r.Body, r.ContentType)
	if err != nil {
		t.Fatalf("parse error body: %v (%s)", err, r)
	}
	if tag == "" {
		t.Fatalf("empty error-tag (%s)", r)
	}
	return tag
}

func assertStatus(t *testing.T, r restResp, want int) {
	t.Helper()
	if r.Status != want {
		t.Fatalf("HTTP status = %d, want %d (%s)", r.Status, want, r)
	}
}

func parseJSONBody(t *testing.T, r restResp) map[string]any {
	t.Helper()
	if !strings.HasPrefix(r.ContentType, "application/yang-data+json") {
		t.Fatalf("Content-Type = %q, want application/yang-data+json (%s)", r.ContentType, r)
	}
	return asObj(t, decodeJSON(t, r.Body), "JSON body")
}

func parseXMLBody(t *testing.T, r restResp) *xmlElem {
	t.Helper()
	if !strings.HasPrefix(r.ContentType, "application/yang-data+xml") {
		t.Fatalf("Content-Type = %q, want application/yang-data+xml (%s)", r.ContentType, r)
	}
	root, err := parseXMLTree(r.Body)
	if err != nil {
		t.Fatalf("parse XML body %q: %v", r.Body, err)
	}
	return root
}

// optionalSkip skips a best-effort/P1 check with a reason, unless P1 checks
// were explicitly requested (LIGHTY_E2E_P1=1), in which case it fails.
func optionalSkip(t *testing.T, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	if os.Getenv("LIGHTY_E2E_P1") == "1" {
		t.Fatalf("P1 explicitly requested (LIGHTY_E2E_P1=1): %s", msg)
	}
	t.Skipf("SKIP: %s", msg)
}
