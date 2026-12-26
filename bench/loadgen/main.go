// Command loadgen is lighty-go's built-in load generator used by
// scripts/bench.sh.
//
// Contract (docs/ARCH.md §10.3, bench/README.md):
//   - netconf: opens --workers persistent SSH sessions with password auth and
//     channel `subsystem netconf` (RFC 6242 §4.1), reads the server hello
//     (EOM framed), sends a client hello advertising base:1.0 AND base:1.1
//     (chunked framing is then used), then sends get-config (source=running,
//     no filter) synchronously, one outstanding request per session, for
//     --duration after --warmup. The default ephemeral server host key is
//     accepted with ssh.InsecureIgnoreHostKey() (benchmark-only).
//   - restconf: --workers HTTP/1.1 keep-alive workers with HTTP Basic auth
//     GET --path with Accept: application/yang-data+json for --duration after
//     --warmup.
//   - stdout carries exactly one result line:
//     rps=<float> ok=<n> errors=<n> seconds=<s>
//     Diagnostics go to stderr.
//   - exit 0 only when errors == 0 and at least one request succeeded;
//     exit 1 otherwise; exit 2 on usage errors.
package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	maxMessageBytes  = 8 << 20
	maxResponseBytes = 8 << 20
	netconfBase10    = "urn:ietf:params:netconf:base:1.0"
	netconfBase11    = "urn:ietf:params:netconf:base:1.1"
	exsysNS          = "urn:example:yang:example-system"
	helloXML         = `<?xml version="1.0" encoding="UTF-8"?><hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><capabilities><capability>urn:ietf:params:netconf:base:1.0</capability><capability>urn:ietf:params:netconf:base:1.1</capability></capabilities></hello>`
	getConfigRPC     = `<rpc message-id="%d" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><get-config><source><running/></source></get-config></rpc>`
)

type options struct {
	protocol         string
	target           string
	path             string
	workers          int
	warmup           time.Duration
	duration         time.Duration
	username         string
	password         string
	expectHostname   string
	expectInterfaces int
}

func parseArgs(args []string, stderr io.Writer) (options, int) {
	var o options
	fs := flag.NewFlagSet("loadgen", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: loadgen --protocol restconf|netconf --target host:port [--path /restconf/data/...] [--workers 16] [--warmup 2s] [--duration 10s] [--username admin] [--password admin] [--expect-hostname bench-router] [--expect-interfaces 32]")
	}
	fs.StringVar(&o.protocol, "protocol", "restconf", "protocol to load: restconf or netconf")
	fs.StringVar(&o.target, "target", "127.0.0.1:18181", "server host:port")
	fs.StringVar(&o.path, "path", "/restconf/data/example-system:system", "RESTCONF GET path")
	fs.IntVar(&o.workers, "workers", 16, "concurrent workers (sessions / keep-alive connections)")
	fs.DurationVar(&o.warmup, "warmup", 2*time.Second, "warmup duration before measuring")
	fs.DurationVar(&o.duration, "duration", 10*time.Second, "measurement duration")
	fs.StringVar(&o.username, "username", "admin", "username")
	fs.StringVar(&o.password, "password", "admin", "password")
	fs.StringVar(&o.expectHostname, "expect-hostname", "bench-router", "expected seeded hostname (empty disables check)")
	fs.IntVar(&o.expectInterfaces, "expect-interfaces", 32, "expected seeded interface count (0 disables check)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, 0
		}
		return o, 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "loadgen: unexpected arguments: %v\n", fs.Args())
		return o, 2
	}
	switch o.protocol {
	case "netconf", "restconf":
	default:
		fmt.Fprintf(stderr, "loadgen: unknown --protocol %q (want netconf or restconf)\n", o.protocol)
		return o, 2
	}
	if o.target == "" {
		fmt.Fprintln(stderr, "loadgen: --target must be non-empty")
		return o, 2
	}
	if o.workers <= 0 {
		fmt.Fprintf(stderr, "loadgen: --workers must be > 0, got %d\n", o.workers)
		return o, 2
	}
	if o.warmup < 0 {
		fmt.Fprintf(stderr, "loadgen: --warmup must be >= 0, got %s\n", o.warmup)
		return o, 2
	}
	if o.duration <= 0 {
		fmt.Fprintf(stderr, "loadgen: --duration must be > 0, got %s\n", o.duration)
		return o, 2
	}
	if o.username == "" || o.password == "" {
		fmt.Fprintln(stderr, "loadgen: --username and --password must be non-empty")
		return o, 2
	}
	if o.protocol == "restconf" && !strings.HasPrefix(o.path, "/") {
		fmt.Fprintf(stderr, "loadgen: --path must start with '/', got %q\n", o.path)
		return o, 2
	}
	if o.expectInterfaces < 0 {
		fmt.Fprintf(stderr, "loadgen: --expect-interfaces must be >= 0, got %d\n", o.expectInterfaces)
		return o, 2
	}
	return o, -1
}

// recorder counts completed requests only while measuring is true.
type recorder struct {
	measuring atomic.Bool
	ok        atomic.Int64
	errs      atomic.Int64
}

func (r *recorder) work(stop *atomic.Bool, one func() error) {
	for !stop.Load() {
		err := one()
		if r.measuring.Load() {
			if err != nil {
				r.errs.Add(1)
				// Do not spin hot after a connection-level failure.
				time.Sleep(5 * time.Millisecond)
			} else {
				r.ok.Add(1)
			}
		} else if err != nil {
			// Do not spin hot after a connection-level failure during warmup.
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// runPhase runs workers for warmup then duration and returns the counters and
// measured wall-clock seconds.
func runPhase(workers int, warmup, duration time.Duration, start func(id int, rec *recorder, stop *atomic.Bool) error) (int64, int64, float64, error) {
	var rec recorder
	var stop atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if err := start(id, &rec, &stop); err != nil {
				rec.errs.Add(1)
			}
		}(i)
	}
	if warmup > 0 {
		time.Sleep(warmup)
	}
	rec.ok.Store(0)
	rec.errs.Store(0)
	rec.measuring.Store(true)
	started := time.Now()
	time.Sleep(duration)
	rec.measuring.Store(false)
	stop.Store(true)
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		return rec.ok.Load(), rec.errs.Load(), time.Since(started).Seconds(), errors.New("workers did not stop within 10s after duration")
	}
	seconds := time.Since(started).Seconds()
	if seconds <= 0 {
		return 0, 0, 0, errors.New("measurement duration elapsed as zero")
	}
	return rec.ok.Load(), rec.errs.Load(), seconds, nil
}

func run(args []string, stdout, stderr io.Writer) int {
	o, code := parseArgs(args, stderr)
	if code == 0 { // -h/--help
		return 0
	}
	if code > 0 {
		return code
	}
	var ok, errs int64
	var seconds float64
	var err error
	switch o.protocol {
	case "restconf":
		ok, errs, seconds, err = runRestconf(o)
	case "netconf":
		ok, errs, seconds, err = runNetconf(o)
	}
	if seconds <= 0 && ok == 0 && errs == 0 {
		fmt.Fprintf(stderr, "loadgen: %s: %v\n", o.protocol, err)
		return 1
	}
	rps := float64(ok) / seconds
	fmt.Fprintf(stdout, "rps=%.2f ok=%d errors=%d seconds=%.3f\n", rps, ok, errs, seconds)
	if err != nil {
		fmt.Fprintf(stderr, "loadgen: %s: %v\n", o.protocol, err)
		return 1
	}
	if errs != 0 || ok == 0 {
		fmt.Fprintf(stderr, "loadgen: %s failed: ok=%d errors=%d\n", o.protocol, ok, errs)
		return 1
	}
	return 0
}

// --- RESTCONF ---

func runRestconf(o options) (int64, int64, float64, error) {
	base := o.target
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	url := strings.TrimRight(base, "/") + o.path
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(o.username+":"+o.password))
	tr := &http.Transport{
		Proxy:                 nil,
		MaxIdleConns:          o.workers * 2,
		MaxIdleConnsPerHost:   o.workers,
		MaxConnsPerHost:       o.workers,
		IdleConnTimeout:       90 * time.Second,
		DisableCompression:    true,
		DisableKeepAlives:     false,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	one := func() error {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("Accept", "application/yang-data+json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		closeErr := resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
		}
		if readErr != nil {
			return readErr
		}
		if closeErr != nil {
			return closeErr
		}
		if len(body) > maxResponseBytes {
			return fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
		}
		if ct := strings.ToLower(resp.Header.Get("Content-Type")); !strings.HasPrefix(ct, "application/yang-data+json") {
			return fmt.Errorf("unexpected Content-Type %q", resp.Header.Get("Content-Type"))
		}
		return validateRestconfBody(body, o.expectHostname, o.expectInterfaces)
	}
	return runPhase(o.workers, o.warmup, o.duration, func(_ int, rec *recorder, stop *atomic.Bool) error {
		rec.work(stop, one)
		return nil
	})
}

// validateRestconfBody verifies the response is valid JSON carrying the
// seeded example-system:system dataset (hostname and interface count) so a
// 200 with an empty or corrupted document cannot masquerade as a success.
func validateRestconfBody(body []byte, expectHostname string, expectInterfaces int) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	var doc struct {
		System *struct {
			Hostname  string            `json:"hostname"`
			Interface []json.RawMessage `json:"interface"`
		} `json:"example-system:system"`
	}
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("invalid JSON response: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON data in response")
		}
		return fmt.Errorf("invalid trailing response JSON: %w", err)
	}
	if doc.System == nil {
		return errors.New("response missing example-system:system")
	}
	if expectHostname != "" && doc.System.Hostname != expectHostname {
		return fmt.Errorf("response hostname %q, want %q", doc.System.Hostname, expectHostname)
	}
	if expectInterfaces > 0 && len(doc.System.Interface) != expectInterfaces {
		return fmt.Errorf("response interface count %d, want %d", len(doc.System.Interface), expectInterfaces)
	}
	return nil
}

// --- NETCONF ---

type netconfConn struct {
	client   *ssh.Client
	session  *ssh.Session
	stdin    *bufio.Writer
	stdout   *bufio.Reader
	chunked  bool
	nextID   int
	closeMux sync.Mutex
	closed   bool
}

func dialNetconf(target, username, password string) (*netconfConn, error) {
	cfg := &ssh.ClientConfig{
		User:            username,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // benchmark-only
		Timeout:         10 * time.Second,
	}
	client, err := ssh.Dial("tcp", target, cfg)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", target, err)
	}
	sess, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("ssh session: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		client.Close()
		return nil, fmt.Errorf("stdin pipe: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		client.Close()
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	if err := sess.RequestSubsystem("netconf"); err != nil {
		sess.Close()
		client.Close()
		return nil, fmt.Errorf("request subsystem netconf: %w", err)
	}
	c := &netconfConn{
		client:  client,
		session: sess,
		stdin:   bufio.NewWriterSize(stdin, 32<<10),
		stdout:  bufio.NewReaderSize(stdout, 32<<10),
	}
	// Server hello is always EOM framed; keep a short deadline via the SSH
	// connection is not available per-channel, so rely on ssh.Dial timeout and
	// the caller's overall timeout.
	serverHello, err := readMessage(c.stdout)
	if err != nil {
		c.close()
		return nil, fmt.Errorf("read server hello: %w", err)
	}
	if !bytes.Contains(serverHello, []byte("<hello")) || !bytes.Contains(serverHello, []byte("</hello>")) {
		c.close()
		return nil, fmt.Errorf("server hello missing <hello> element: %q", truncate(serverHello, 200))
	}
	c.chunked = bytes.Contains(serverHello, []byte(netconfBase11))
	if err := writeEOMMessage(c.stdin, []byte(helloXML)); err != nil {
		c.close()
		return nil, fmt.Errorf("send client hello: %w", err)
	}
	return c, nil
}

func (c *netconfConn) close() {
	c.closeMux.Lock()
	defer c.closeMux.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	if c.session != nil {
		_ = c.session.Close()
	}
	if c.client != nil {
		_ = c.client.Close()
	}
}

func (c *netconfConn) getConfig(expectHostname string, expectInterfaces int) error {
	c.nextID++
	id := c.nextID
	req := fmt.Sprintf(getConfigRPC, id)
	var err error
	if c.chunked {
		err = writeChunkedMessage(c.stdin, []byte(req))
	} else {
		err = writeEOMMessage(c.stdin, []byte(req))
	}
	if err != nil {
		return fmt.Errorf("write rpc: %w", err)
	}
	reply, err := readMessage(c.stdout)
	if err != nil {
		return fmt.Errorf("read rpc-reply: %w", err)
	}
	return validateNetconfReply(reply, id, expectHostname, expectInterfaces)
}

// validateNetconfReply strictly parses the rpc-reply XML (well-formedness),
// checks the echoed message-id, absence of rpc-error, and presence/correctness
// of the seeded example-system:system payload.
func validateNetconfReply(reply []byte, id int, expectHostname string, expectInterfaces int) error {
	dec := xml.NewDecoder(bytes.NewReader(reply))
	dec.Strict = true
	type frame struct{ local, space string }
	var frames []frame
	var replyID string
	rootSeen, dataSeen, systemSeen, inHostname := false, false, false, false
	systemDepth := -1
	hostname := ""
	ifaceCount := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("invalid XML reply: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth := len(frames)
			local, space := t.Name.Local, t.Name.Space
			if depth == 0 {
				if local != "rpc-reply" {
					return fmt.Errorf("reply root is <%s>, want <rpc-reply>", local)
				}
				rootSeen = true
				for _, a := range t.Attr {
					if a.Name.Space == "" && a.Name.Local == "message-id" {
						replyID = a.Value
					}
				}
			}
			if local == "rpc-error" {
				return errors.New("rpc-error in reply")
			}
			if depth == 1 && local == "data" {
				dataSeen = true
			}
			if dataSeen && systemDepth < 0 && depth == 2 && local == "system" && space == exsysNS {
				systemSeen = true
				systemDepth = depth
			}
			if systemDepth >= 0 && depth == systemDepth+1 && space == exsysNS {
				switch local {
				case "hostname":
					inHostname = true
				case "interface":
					ifaceCount++
				}
			}
			frames = append(frames, frame{local: local, space: space})
		case xml.CharData:
			if inHostname {
				hostname += string(t)
			}
		case xml.EndElement:
			if inHostname && t.Name.Local == "hostname" {
				inHostname = false
			}
			if systemDepth >= 0 && len(frames)-1 == systemDepth {
				systemDepth = -1
			}
			if len(frames) > 0 {
				frames = frames[:len(frames)-1]
			}
		}
	}
	if !rootSeen {
		return errors.New("reply has no rpc-reply root")
	}
	if replyID != strconv.Itoa(id) {
		return fmt.Errorf("reply message-id %q does not echo %d", replyID, id)
	}
	if !dataSeen {
		return errors.New("get-config reply missing <data>")
	}
	if expectHostname != "" || expectInterfaces > 0 {
		if !systemSeen {
			return errors.New("get-config reply missing example-system <system>")
		}
	}
	if expectHostname != "" && strings.TrimSpace(hostname) != expectHostname {
		return fmt.Errorf("reply hostname %q, want %q", hostname, expectHostname)
	}
	if expectInterfaces > 0 && ifaceCount != expectInterfaces {
		return fmt.Errorf("reply interface count %d, want %d", ifaceCount, expectInterfaces)
	}
	return nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
}

func runNetconf(o options) (int64, int64, float64, error) {
	conns := make([]*netconfConn, o.workers)
	var mu sync.Mutex
	var setupErr error
	var wg sync.WaitGroup
	for i := 0; i < o.workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := dialNetconf(o.target, o.username, o.password)
			if err != nil {
				mu.Lock()
				if setupErr == nil {
					setupErr = fmt.Errorf("worker %d: %w", i, err)
				}
				mu.Unlock()
				return
			}
			conns[i] = c
		}(i)
	}
	wg.Wait()
	if setupErr != nil {
		for _, c := range conns {
			if c != nil {
				c.close()
			}
		}
		return 0, 0, 0, setupErr
	}
	defer func() {
		for _, c := range conns {
			if c != nil {
				c.close()
			}
		}
	}()
	ok, errs, seconds, err := runPhase(o.workers, o.warmup, o.duration, func(id int, rec *recorder, stop *atomic.Bool) error {
		c := conns[id]
		rec.work(stop, func() error { return c.getConfig(o.expectHostname, o.expectInterfaces) })
		return nil
	})
	return ok, errs, seconds, err
}

// --- NETCONF framing (RFC 6242) ---

var eomDelimiter = []byte("]]>]]>")

func readMessage(r *bufio.Reader) ([]byte, error) {
	b, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	// Server hello is EOM framed; after hello, chunked messages begin with
	// "\n#<len>\n" (the terminator "\n##\n" also starts with '\n').
	if b[0] == '\n' {
		return readChunkedMessage(r)
	}
	if b[0] == '#' {
		// Tolerate a message that starts directly with a chunk header.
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
		if buf.Len() > maxMessageBytes {
			return nil, fmt.Errorf("NETCONF message exceeds %d bytes", maxMessageBytes)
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
		if n > maxMessageBytes || buf.Len()+n > maxMessageBytes {
			return nil, fmt.Errorf("NETCONF message exceeds %d bytes", maxMessageBytes)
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
	if _, err := fmt.Fprintf(w, "\n#%d\n", len(msg)); err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "\n##\n"); err != nil {
		return err
	}
	return w.Flush()
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
