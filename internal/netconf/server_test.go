package netconf

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func TestServerHelloCapabilitiesAndSessionIDs(t *testing.T) {
	ts := startTestServer(t, nil)
	c1 := ts.newClient(t, true)
	if c1.sessionID != "1" {
		t.Fatalf("first session-id = %q, want 1", c1.sessionID)
	}
	var caps []string
	capsElem := c1.hello.child("capabilities")
	if capsElem == nil {
		t.Fatal("server hello missing capabilities")
	}
	for _, capElem := range capsElem.Children {
		if capElem.Local == "capability" {
			caps = append(caps, capElem.Text)
		}
	}
	joined := strings.Join(caps, "\n")
	for _, want := range []string{
		CapBase10, CapBase11, CapWritableRunning, CapCandidate, CapValidate, CapStartup, CapRollbackOnError,
		"module=example-system&revision=2026-12-25",
		"module=ietf-netconf-monitoring&revision=2010-10-04",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("hello capabilities missing %q:\n%s", want, joined)
		}
	}
	// No unsupported P1 capabilities advertised per ARCH §9.1.
	for _, unwanted := range []string{"notification", "xpath", "confirmed-commit", "with-defaults", "writable-startup"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("hello advertises unsupported capability %q", unwanted)
		}
	}
	if capsElem.Text != "" || capsElem.HasNonWSText {
		t.Fatal("unexpected text between capabilities")
	}

	c2 := ts.newClient(t, false)
	if c2.sessionID != "2" {
		t.Fatalf("second session-id = %q, want 2", c2.sessionID)
	}
	c1.closeSession()
	c2.closeSession()
}

func TestEOMGetConfigAndMessageID(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, false)
	if c.chunked {
		t.Fatal("base:1.0 client must use EOM")
	}
	reply := c.rpcRawID(`<get-config><source><running/></source></get-config>`, "msg-&<>\"")
	if reply.child("ok") != nil {
		t.Fatal("unexpected ok")
	}
	data := dataChild(t, reply)
	sys := findChildNS(t, data, nsEx, "system")
	if sys == nil {
		t.Fatalf("system missing in data: %s", descXML(data))
	}
	host := findChildNS(t, sys, nsEx, "hostname")
	if host == nil || host.Text != "r1" {
		t.Fatalf("hostname = %+v", host)
	}
	ifaceEntries := 0
	for _, ch := range sys.Children {
		if ch.Local == "interface" && ch.Space == nsEx {
			ifaceEntries++
			if len(ch.Children) < 3 {
				t.Fatalf("interface entry children = %d", len(ch.Children))
			}
		}
	}
	if ifaceEntries != 2 {
		t.Fatalf("interface entries = %d, want 2", ifaceEntries)
	}
	// <get-config> must not include synthesized state.
	if findChildNS(t, data, nsMon, "netconf-state") != nil {
		t.Fatal("get-config returned state data")
	}
	c.closeSession()
}

func TestChunkedGetConfigMultiChunkRequest(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, true)
	if !c.chunked {
		t.Fatal("base:1.1 client must use chunked framing")
	}
	id := c.allocID()
	msg := `<rpc message-id="` + id + `" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source></get-config></rpc>`
	// Split the request across several chunks (including a UTF-8-free boundary).
	c.sendMultiChunk([]byte(msg), []int{7, 13, 19})
	raw := c.readMessageT()
	reply, err := parseXML(raw)
	if err != nil {
		t.Fatalf("parse reply: %v\n%s", err, raw)
	}
	if got, _ := reply.attr("message-id"); got != id {
		t.Fatalf("message-id = %q, want %q", got, id)
	}
	data := dataChild(t, reply)
	if findChildNS(t, data, nsEx, "system") == nil {
		t.Fatalf("data missing system: %s", descXML(data))
	}
	// A second request on the same chunked stream still works.
	c.rpcExpectOK(`<close-session/>`)
}

func TestGetMergesStateAndGetConfigSources(t *testing.T) {
	ts := startTestServer(t, nil)
	running := testConfigTree(t, ts.schema)
	cand := testConfigTree(t, ts.schema)
	sys := cand.Root.Children[q(modEx, "system")]
	sys.Children[q(modEx, "hostname")].Value = model.StringValue("candidate-host")
	ts.store.setSnapshot(model.Running, running)
	ts.store.setSnapshot(model.Candidate, cand)
	startup := testConfigTree(t, ts.schema)
	ts.store.setSnapshot(model.Startup, startup)

	c := ts.newClient(t, true)

	// <get> merges running config with StateProvider state.
	reply := c.rpc(`<get/>`)
	data := dataChild(t, reply)
	if findChildNS(t, data, nsEx, "system") == nil {
		t.Fatalf("get missing config system: %s", descXML(data))
	}
	state := findChildNS(t, data, nsMon, "netconf-state")
	if state == nil {
		t.Fatalf("get missing state netconf-state: %s", descXML(data))
	}
	if leaf := findChildNS(t, state, nsMon, "module-set-id"); leaf == nil || leaf.Text != "ms-1" {
		t.Fatalf("state module-set-id = %+v", leaf)
	}

	// <get> with subtree filter selecting only hostname.
	reply = c.rpc(`<get><filter type="subtree"><system xmlns="` + nsEx + `"><hostname/></system></filter></get>`)
	data = dataChild(t, reply)
	gsys := findChildNS(t, data, nsEx, "system")
	if gsys == nil || len(gsys.Children) != 1 || gsys.Children[0].Local != "hostname" {
		t.Fatalf("filtered get system = %s", descXML(gsys))
	}
	if findChildNS(t, data, nsMon, "netconf-state") != nil {
		t.Fatal("filtered get included unfiltered state")
	}

	// <get> filter on state path.
	reply = c.rpc(`<get><filter type="subtree"><netconf-state xmlns="` + nsMon + `"><module-set-id>ms-1</module-set-id></netconf-state></filter></get>`)
	data = dataChild(t, reply)
	if findChildNS(t, data, nsMon, "netconf-state") == nil {
		t.Fatalf("state filter missed: %s", descXML(data))
	}
	if findChildNS(t, data, nsEx, "system") != nil {
		t.Fatal("state filter included config")
	}

	// <get-config> ignores state and returns empty <data/> for a state-only filter.
	reply = c.rpc(`<get-config><source><running/></source><filter type="subtree"><netconf-state xmlns="` + nsMon + `"><module-set-id>ms-1</module-set-id></netconf-state></filter></get-config>`)
	data = dataChild(t, reply)
	if len(data.Children) != 0 {
		t.Fatalf("get-config state filter returned data: %s", descXML(data))
	}

	// get-config source candidate / startup.
	reply = c.rpc(`<get-config><source><candidate/></source></get-config>`)
	data = dataChild(t, reply)
	csys := findChildNS(t, data, nsEx, "system")
	if h := findChildNS(t, csys, nsEx, "hostname"); h == nil || h.Text != "candidate-host" {
		t.Fatalf("candidate hostname = %+v", h)
	}
	reply = c.rpc(`<get-config><source><startup/></source></get-config>`)
	data = dataChild(t, reply)
	ssys := findChildNS(t, data, nsEx, "system")
	if h := findChildNS(t, ssys, nsEx, "hostname"); h == nil || h.Text != "r1" {
		t.Fatalf("startup hostname = %+v", h)
	}

	// Empty snapshot yields <data/>.
	ts.store.setSnapshot(model.Startup, model.NewTree())
	reply = c.rpc(`<get-config><source><startup/></source></get-config>`)
	data = dataChild(t, reply)
	if len(data.Children) != 0 {
		t.Fatalf("empty startup data = %s", descXML(data))
	}
	c.closeSession()
}

func TestGetFilterErrorsAndUnknownNodes(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	c := ts.newClient(t, true)

	// xpath filter -> operation-not-supported.
	reply := c.rpc(`<get-config><source><running/></source><filter type="xpath" select="/system"/></get-config>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" || e.Type != "protocol" {
		t.Fatalf("xpath error = %+v", e)
	}
	// select attr on subtree -> invalid-value.
	reply = c.rpc(`<get-config><source><running/></source><filter type="subtree" select="/system"/></get-config>`)
	if e := firstReplyError(t, reply); e.Tag != "invalid-value" || e.Type != "application" {
		t.Fatalf("select error = %+v", e)
	}
	// Unknown namespace in filter simply matches nothing (no error).
	reply = c.rpc(`<get-config><source><running/></source><filter type="subtree"><system xmlns="urn:unknown"/></filter></get-config>`)
	data := dataChild(t, reply)
	if len(data.Children) != 0 {
		t.Fatalf("unknown filter returned data: %s", descXML(data))
	}
	// Unbound prefix in filter is malformed-message.
	reply = c.rpc(`<get-config><source><running/></source><filter type="subtree"><bad:system/></filter></get-config>`)
	if e := firstReplyError(t, reply); e.Tag != "malformed-message" || e.Type != "protocol" {
		t.Fatalf("unbound prefix error = %+v", e)
	}
	// Session still usable after filter errors.
	reply = c.rpc(`<get-config><source><running/></source></get-config>`)
	if findChildNS(t, dataChild(t, reply), nsEx, "system") == nil {
		t.Fatal("session unusable after filter errors")
	}
	c.closeSession()
}

func TestChannelTypesShellExecAndAuth(t *testing.T) {
	ts := startTestServer(t, nil)

	// Wrong password fails SSH auth.
	if _, err := dialSSH(ts.addr, "admin", "wrong"); err == nil {
		t.Fatal("wrong password accepted")
	}
	// Subsystem with wrong name rejected.
	conn, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("open channel: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{Name: "other"})); err != nil || ok {
		t.Fatalf("wrong subsystem accepted: ok=%v err=%v", ok, err)
	}
	ch.Close()

	// shell starts a NETCONF session.
	ch2, reqs2, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatalf("open shell channel: %v", err)
	}
	go ssh.DiscardRequests(reqs2)
	sc := openNetconfChannel(t, conn, ch2, "shell", nil, false)
	sc.rpcExpectOK(`<close-session/>`)

	// exec "netconf" starts a NETCONF session; exec "bash" is rejected.
	conn2, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial2: %v", err)
	}
	defer conn2.Close()
	ch3, reqs3, err := conn2.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs3)
	if ok, _ := ch3.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{Command: "bash"})); ok {
		t.Fatal("exec bash accepted")
	}
	ch3.Close()
	ch4, reqs4, err := conn2.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs4)
	ec := openNetconfChannel(t, conn2, ch4, "exec", ssh.Marshal(struct{ Command string }{Command: "netconf"}), false)
	ec.rpcExpectOK(`<close-session/>`)

	// Second channel on the same SSH connection is rejected.
	conn3, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	defer conn3.Close()
	chA, reqsA, err := conn3.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqsA)
	ca := openNetconfChannel(t, conn3, chA, "subsystem", ssh.Marshal(struct{ Name string }{Name: "netconf"}), false)
	// Opening another channel: server rejects channel creation while one is active.
	if chB, _, err := conn3.OpenChannel("session", nil); err == nil {
		chB.Close()
		t.Fatal("second channel accepted on same connection")
	}
	ca.closeSession()

	// Disabled auth accepts any password.
	ts2 := startTestServer(t, func(svc *api.Services) { svc.Auth = nil })
	c := ts2.newClientAuth(t, "whoever", "whatever", true)
	c.rpcExpectOK(`<close-session/>`)
}

func TestMalformedHelloClosesChannel(t *testing.T) {
	ts := startTestServer(t, nil)
	conn, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{Name: "netconf"})); err != nil || !ok {
		t.Fatalf("subsystem: ok=%v err=%v", ok, err)
	}
	// Read server hello then send a malformed hello (missing capabilities).
	_ = readRawEOM(t, ch)
	writeAllT(t, ch, []byte(`<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"></hello>`+eomDelimiter))
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		for {
			if _, err := ch.Read(buf); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("channel not closed after malformed hello")
	}
}

func TestRPCBeforeHelloRejected(t *testing.T) {
	ts := startTestServer(t, nil)
	conn, err := dialSSH(ts.addr, "admin", "admin")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(reqs)
	if ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{Name: "netconf"})); err != nil || !ok {
		t.Fatalf("subsystem: ok=%v err=%v", ok, err)
	}
	_ = readRawEOM(t, ch)
	// Sending an rpc before a client hello must fail the session.
	writeAllT(t, ch, []byte(`<rpc message-id="1" xmlns="`+xmlnsBase10+`"><get/></rpc>`+eomDelimiter))
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 64)
		for {
			if _, err := ch.Read(buf); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("session not closed after RPC before hello")
	}
}
