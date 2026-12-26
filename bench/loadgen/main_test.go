package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const fakeHello = `<?xml version="1.0" encoding="UTF-8"?><hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><capabilities><capability>urn:ietf:params:netconf:base:1.0</capability><capability>urn:ietf:params:netconf:base:1.1</capability></capabilities><session-id>42</session-id></hello>`

func seededRestBody() string {
	var b strings.Builder
	b.WriteString(`{"example-system:system":{"hostname":"bench-router","interface":[`)
	for i := 0; i < 32; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":"eth%d","mtu":1500}`, i)
	}
	b.WriteString(`]}}`)
	return b.String()
}

func seededNetconfReply(id string) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<rpc-reply message-id="%s" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><data>`, id)
	b.WriteString(`<system xmlns="` + exsysNS + `"><hostname>bench-router</hostname>`)
	for i := 0; i < 32; i++ {
		fmt.Fprintf(&b, `<interface><name>eth%d</name></interface>`, i)
	}
	b.WriteString(`</system></data></rpc-reply>`)
	return b.String()
}

var messageIDRe = regexp.MustCompile(`message-id="([^"]+)"`)

func extractMessageID(msg []byte) string {
	m := messageIDRe.FindSubmatch(msg)
	if len(m) != 2 {
		return ""
	}
	return string(m[1])
}

type fakeNetconf struct {
	ln           net.Listener
	cfg          *ssh.ServerConfig
	errorReplies atomic.Bool
	emptyReplies atomic.Bool
	wg           sync.WaitGroup
	mu           sync.Mutex
	conns        []*ssh.ServerConn
	closed       atomic.Bool
}

func newFakeNetconf(t *testing.T, username, password string) *fakeNetconf {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == username && string(pass) == password {
				return nil, nil
			}
			return nil, errors.New("invalid credentials")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakeNetconf{ln: ln, cfg: cfg}
	f.wg.Add(1)
	go f.acceptLoop()
	return f
}

func (f *fakeNetconf) addr() string { return f.ln.Addr().String() }

func (f *fakeNetconf) close() {
	f.closed.Store(true)
	_ = f.ln.Close()
	f.mu.Lock()
	for _, c := range f.conns {
		_ = c.Close()
	}
	f.mu.Unlock()
	done := make(chan struct{})
	go func() {
		f.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

func (f *fakeNetconf) acceptLoop() {
	defer f.wg.Done()
	for {
		nc, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			conn, chans, reqs, err := ssh.NewServerConn(nc, f.cfg)
			if err != nil {
				_ = nc.Close()
				return
			}
			f.mu.Lock()
			f.conns = append(f.conns, conn)
			f.mu.Unlock()
			go ssh.DiscardRequests(reqs)
			for newCh := range chans {
				if newCh.ChannelType() != "session" {
					_ = newCh.Reject(ssh.UnknownChannelType, "only session")
					continue
				}
				ch, chReqs, err := newCh.Accept()
				if err != nil {
					continue
				}
				go f.handleSession(ch, chReqs)
			}
			_ = conn.Close()
		}()
	}
}

func (f *fakeNetconf) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	ready := make(chan struct{})
	var once sync.Once
	go func() {
		for req := range reqs {
			if req.Type == "subsystem" {
				var payload struct{ Name string }
				if err := ssh.Unmarshal(req.Payload, &payload); err == nil && payload.Name == "netconf" {
					_ = req.Reply(true, nil)
					once.Do(func() { close(ready) })
					continue
				}
			}
			_ = req.Reply(false, nil)
		}
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		return
	}
	w := bufio.NewWriter(ch)
	if err := writeEOMMessage(w, []byte(fakeHello)); err != nil {
		return
	}
	r := bufio.NewReader(ch)
	for {
		msg, err := readMessage(r)
		if err != nil {
			return
		}
		if bytes.Contains(msg, []byte("<hello")) {
			continue
		}
		id := extractMessageID(msg)
		if id == "" {
			return
		}
		var reply string
		if f.errorReplies.Load() {
			reply = fmt.Sprintf(`<rpc-reply message-id="%s" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><rpc-error><error-type>application</error-type><error-tag>operation-failed</error-tag><error-severity>error</error-severity><error-message>fake</error-message></rpc-error></rpc-reply>`, id)
		} else if f.emptyReplies.Load() {
			reply = fmt.Sprintf(`<rpc-reply message-id="%s" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><data/></rpc-reply>`, id)
		} else {
			reply = seededNetconfReply(id)
		}
		if err := writeChunkedMessage(w, []byte(reply)); err != nil {
			return
		}
	}
}

func TestFramingHelpersEOMAndChunked(t *testing.T) {
	// EOM round trip.
	var eom bytes.Buffer
	w := bufio.NewWriter(&eom)
	if err := writeEOMMessage(w, []byte("<hello/>")); err != nil {
		t.Fatalf("writeEOMMessage: %v", err)
	}
	if got := eom.String(); got != "<hello/>]]>]]>" {
		t.Fatalf("EOM wire = %q", got)
	}
	msg, err := readMessage(bufio.NewReader(bytes.NewReader(eom.Bytes())))
	if err != nil || string(msg) != "<hello/>" {
		t.Fatalf("readMessage(EOM) = %q, %v", msg, err)
	}

	// Chunked round trip (single chunk, multi chunk, zero-length chunk).
	raw := "\n#5\nhello\n#0\n\n#6\n world\n##\n"
	msg, err = readMessage(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("readMessage(chunked multi): %v", err)
	}
	if string(msg) != "hello world" {
		t.Fatalf("chunked reassembled = %q, want %q", msg, "hello world")
	}

	var chunked bytes.Buffer
	w2 := bufio.NewWriter(&chunked)
	if err := writeChunkedMessage(w2, []byte("payload")); err != nil {
		t.Fatalf("writeChunkedMessage: %v", err)
	}
	if got := chunked.String(); got != "\n#7\npayload\n##\n" {
		t.Fatalf("chunked wire = %q", got)
	}
	msg, err = readMessage(bufio.NewReader(bytes.NewReader(chunked.Bytes())))
	if err != nil || string(msg) != "payload" {
		t.Fatalf("readMessage(chunked) = %q, %v", msg, err)
	}

	// Two messages back to back keep boundaries.
	stream := "\n#3\none\n##\n\n#3\ntwo\n##\n"
	r := bufio.NewReader(strings.NewReader(stream))
	for _, want := range []string{"one", "two"} {
		msg, err = readMessage(r)
		if err != nil || string(msg) != want {
			t.Fatalf("back-to-back read = %q, %v; want %q", msg, err, want)
		}
	}
}

func TestFramingHelpersRejectMalformed(t *testing.T) {
	cases := map[string]string{
		"missing hash":    "\n5\nhello\n##\n",
		"nonnumeric len":  "\n#abc\nhello\n##\n",
		"negative len":    "\n#-1\nhello\n##\n",
		"truncated chunk": "\n#10\nshort",
		"no leading nl":   "#5\nhello\n##\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := readMessage(bufio.NewReader(strings.NewReader(raw))); err == nil {
				t.Fatalf("readMessage(%q) succeeded, want error", raw)
			}
		})
	}
}

func TestCLIUsageErrors(t *testing.T) {
	cases := [][]string{
		{"--protocol", "bogus"},
		{"--protocol", "restconf", "--workers", "0"},
		{"--protocol", "restconf", "--duration", "0s"},
		{"--protocol", "restconf", "--warmup", "-1s"},
		{"--protocol", "restconf", "--path", "no-slash"},
		{"--protocol", "restconf", "--username", ""},
		{"--protocol", "restconf", "extra"},
		{"--unknown-flag"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 {
			t.Errorf("run(%v) exit = %d, want 2 (stderr=%q)", args, code, errOut.String())
		}
		if out.Len() != 0 {
			t.Errorf("run(%v) wrote stdout %q, want empty", args, out.String())
		}
	}
}

func TestRestconfLoadgenSuccess(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "admin" || p != "admin" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/restconf/data/example-system:system" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "application/yang-data+json") {
			http.Error(w, "bad accept", http.StatusNotAcceptable)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/yang-data+json")
		_, _ = io.WriteString(w, seededRestBody())
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "restconf",
		"--target", strings.TrimPrefix(srv.URL, "http://"),
		"--path", "/restconf/data/example-system:system",
		"--workers", "4",
		"--warmup", "20ms",
		"--duration", "150ms",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("loadgen exit = %d, stderr=%q", code, errOut.String())
	}
	ok, errs, rps, secs := parseResultLine(t, out.String())
	if errs != 0 || ok <= 0 || rps <= 0 || secs <= 0 {
		t.Fatalf("bad result line %q", out.String())
	}
	if requests.Load() <= 0 {
		t.Fatal("server saw no requests")
	}
	if errOut.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", errOut.String())
	}
}

func TestRestconfLoadgenNon200CountsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "restconf",
		"--target", strings.TrimPrefix(srv.URL, "http://"),
		"--path", "/restconf/data/example-system:system",
		"--workers", "2",
		"--warmup", "10ms",
		"--duration", "60ms",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("loadgen exit = %d, want 1", code)
	}
	_, errs, _, _ := parseResultLine(t, out.String())
	if errs <= 0 {
		t.Fatalf("errors = %d, want > 0 (stdout=%q)", errs, out.String())
	}
}

func TestRestconfLoadgenUnreachableServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "restconf",
		"--target", addr,
		"--path", "/restconf/data/example-system:system",
		"--workers", "1",
		"--warmup", "5ms",
		"--duration", "50ms",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("loadgen exit = %d, want 1", code)
	}
	if !strings.Contains(out.String(), "errors=") {
		t.Fatalf("expected result line with errors, stdout=%q stderr=%q", out.String(), errOut.String())
	}
}

func TestRestconfLoadgenRejectsBadPayloadAndContentType(t *testing.T) {
	cases := map[string]func(http.ResponseWriter){
		"empty system": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/yang-data+json")
			_, _ = io.WriteString(w, `{"example-system:system":{}}`)
		},
		"wrong interface count": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/yang-data+json")
			_, _ = io.WriteString(w, `{"example-system:system":{"hostname":"bench-router","interface":[]}}`)
		},
		"invalid JSON": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/yang-data+json")
			_, _ = io.WriteString(w, `{"example-system:system":`)
		},
		"wrong content type": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, seededRestBody())
		},
	}
	for name, handle := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handle(w)
			}))
			defer srv.Close()
			var out, errOut bytes.Buffer
			code := run([]string{
				"--protocol", "restconf",
				"--target", strings.TrimPrefix(srv.URL, "http://"),
				"--workers", "1",
				"--warmup", "5ms",
				"--duration", "40ms",
			}, &out, &errOut)
			if code != 1 {
				t.Fatalf("loadgen exit = %d, want 1 (stdout=%q stderr=%q)", code, out.String(), errOut.String())
			}
			_, errs, _, _ := parseResultLine(t, out.String())
			if errs <= 0 {
				t.Fatalf("errors = %d, want > 0", errs)
			}
		})
	}
}

func TestNetconfLoadgenSuccess(t *testing.T) {
	fake := newFakeNetconf(t, "admin", "admin")
	defer fake.close()
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "netconf",
		"--target", fake.addr(),
		"--workers", "2",
		"--warmup", "30ms",
		"--duration", "150ms",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("loadgen exit = %d, stderr=%q", code, errOut.String())
	}
	ok, errs, rps, secs := parseResultLine(t, out.String())
	if errs != 0 || ok <= 0 || rps <= 0 || secs <= 0 {
		t.Fatalf("bad result line %q (stderr=%q)", out.String(), errOut.String())
	}
}

func TestNetconfLoadgenRPCErrorCountsErrors(t *testing.T) {
	fake := newFakeNetconf(t, "admin", "admin")
	defer fake.close()
	fake.errorReplies.Store(true)
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "netconf",
		"--target", fake.addr(),
		"--workers", "2",
		"--warmup", "10ms",
		"--duration", "80ms",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("loadgen exit = %d, want 1", code)
	}
	_, errs, _, _ := parseResultLine(t, out.String())
	if errs <= 0 {
		t.Fatalf("errors = %d, want > 0 (stdout=%q)", errs, out.String())
	}
}

func TestNetconfLoadgenRejectsEmptyData(t *testing.T) {
	fake := newFakeNetconf(t, "admin", "admin")
	defer fake.close()
	fake.emptyReplies.Store(true)
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "netconf",
		"--target", fake.addr(),
		"--workers", "2",
		"--warmup", "10ms",
		"--duration", "80ms",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("loadgen exit = %d, want 1", code)
	}
	_, errs, _, _ := parseResultLine(t, out.String())
	if errs <= 0 {
		t.Fatalf("errors = %d, want > 0 (stdout=%q)", errs, out.String())
	}
}

func TestNetconfLoadgenBadCredentials(t *testing.T) {
	fake := newFakeNetconf(t, "admin", "admin")
	defer fake.close()
	var out, errOut bytes.Buffer
	code := run([]string{
		"--protocol", "netconf",
		"--target", fake.addr(),
		"--workers", "1",
		"--username", "admin",
		"--password", "wrong",
		"--warmup", "5ms",
		"--duration", "40ms",
	}, &out, &errOut)
	if code != 1 {
		t.Fatalf("loadgen exit = %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Fatalf("setup failure wrote stdout %q, want empty", out.String())
	}
	if !strings.Contains(errOut.String(), "ssh dial") {
		t.Fatalf("stderr = %q, want ssh dial diagnostic", errOut.String())
	}
}

func parseResultLine(t *testing.T, s string) (ok, errs int64, rps, secs float64) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout must be exactly one line, got %q", s)
	}
	_, err := fmt.Sscanf(lines[0], "rps=%f ok=%d errors=%d seconds=%f", &rps, &ok, &errs, &secs)
	if err != nil {
		t.Fatalf("parse result line %q: %v", lines[0], err)
	}
	return ok, errs, rps, secs
}
