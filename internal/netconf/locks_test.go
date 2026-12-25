package netconf

import (
	"testing"
	"time"

	"lighty-go/internal/model"
)

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestLocksAndKillSession(t *testing.T) {
	ts := startTestServer(t, nil)
	a := ts.newClient(t, true)
	b := ts.newClient(t, true)
	if a.sessionID == b.sessionID {
		t.Fatalf("sessions share id %q", a.sessionID)
	}

	// A locks running.
	a.rpcExpectOK(`<lock><target><running/></target></lock>`)
	if owner, ok := ts.store.lockOwner(model.Running); !ok || string(owner) != a.sessionID {
		t.Fatalf("lock owner = %q ok=%v, want %q", owner, ok, a.sessionID)
	}
	// B lock and edit are denied with A's session-id in error-info.
	reply := b.rpc(`<lock><target><running/></target></lock>`)
	e := firstReplyError(t, reply)
	if e.Tag != "lock-denied" || e.Type != "application" || e.Severity != "error" ||
		e.Info["session-id"] != a.sessionID || e.Message == "" {
		t.Fatalf("lock-denied error = %+v", e)
	}
	reply = b.rpc(`<edit-config><target><running/></target><config><system xmlns="` + nsEx + `"><hostname>x</hostname></system></config></edit-config>`)
	if e := firstReplyError(t, reply); e.Tag != "lock-denied" || e.Info["session-id"] != a.sessionID {
		t.Fatalf("edit lock-denied = %+v", e)
	}
	// Lock is idempotent for the owner.
	a.rpcExpectOK(`<lock><target><running/></target></lock>`)
	// A unlocks; B can lock.
	a.rpcExpectOK(`<unlock><target><running/></target></unlock>`)
	if _, ok := ts.store.lockOwner(model.Running); ok {
		t.Fatal("unlock did not release lock")
	}
	b.rpcExpectOK(`<lock><target><running/></target></lock>`)

	// A kills B: A gets <ok/>, B is disconnected and B's lock is released.
	a.rpcExpectOK(`<kill-session><session-id>` + b.sessionID + `</session-id></kill-session>`)
	if _, err := b.readMessage(3 * time.Second); err == nil {
		t.Fatal("killed session still reads messages")
	}
	waitFor(t, 2*time.Second, func() bool {
		_, ok := ts.store.lockOwner(model.Running)
		return !ok
	}, "killed session lock release")

	// kill-session error paths.
	for _, id := range []string{a.sessionID, "9999", "0", "abc", "01", ""} {
		reply := a.rpc(`<kill-session><session-id>` + id + `</session-id></kill-session>`)
		if e := firstReplyError(t, reply); e.Tag != "invalid-value" || e.Type != "application" {
			t.Errorf("kill-session %q error = %+v, want application invalid-value", id, e)
		}
	}
	reply = a.rpc(`<kill-session></kill-session>`)
	if e := firstReplyError(t, reply); e.Tag != "missing-element" {
		t.Fatalf("kill-session missing id error = %+v", e)
	}

	// Abrupt client disconnect releases locks.
	a.rpcExpectOK(`<lock><target><candidate/></target></lock>`)
	_ = a.conn.Close()
	waitFor(t, 2*time.Second, func() bool {
		_, ok := ts.store.lockOwner(model.Candidate)
		return !ok
	}, "disconnect lock release")

	// close-session releases locks before replying <ok/> and closes the channel.
	c := ts.newClient(t, false)
	c.rpcExpectOK(`<lock><target><startup/></target></lock>`)
	c.rpcExpectOK(`<close-session/>`)
	if _, ok := ts.store.lockOwner(model.Startup); ok {
		t.Fatal("close-session did not release lock before reply")
	}
	if _, err := c.readMessage(3 * time.Second); err == nil {
		t.Fatal("connection not closed after close-session")
	}
	// Another session can now lock startup.
	d := ts.newClient(t, false)
	d.rpcExpectOK(`<lock><target><startup/></target></lock>`)
	d.rpcExpectOK(`<unlock><target><startup/></target></unlock>`)
	d.closeSession()
}

func TestConcurrentSessionsMessageIDIsolation(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	const rounds = 10
	// Two sessions send interleaved requests; each reply echoes its own message-id.
	c1 := ts.newClient(t, true)
	c2 := ts.newClient(t, false)
	for i := 0; i < rounds; i++ {
		id1 := "a-" + c1.allocID()
		id2 := "b-" + c2.allocID()
		c1.sendPayload([]byte(`<rpc message-id="` + id1 + `" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source></get-config></rpc>`))
		c2.sendPayload([]byte(`<rpc message-id="` + id2 + `" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source></get-config></rpc>`))
		r1 := c1.readMessageT()
		r2 := c2.readMessageT()
		n1, err := parseXML(r1)
		if err != nil {
			t.Fatalf("parse reply1: %v", err)
		}
		n2, err := parseXML(r2)
		if err != nil {
			t.Fatalf("parse reply2: %v", err)
		}
		if id, _ := n1.attr("message-id"); id != id1 {
			t.Fatalf("session1 message-id = %q, want %q", id, id1)
		}
		if id, _ := n2.attr("message-id"); id != id2 {
			t.Fatalf("session2 message-id = %q, want %q", id, id2)
		}
	}
	c1.closeSession()
	c2.closeSession()
}
