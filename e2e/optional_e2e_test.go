//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// The checks in this file cover best-effort/P1 operations (candidate
// commit/discard, get-schema, RPC, notification). When the running server does
// not implement them they print SKIP with the reason; when LIGHTY_E2E_P1=1 is
// set they fail instead so P1 work cannot silently disappear.

func skipIfUnsupported(t *testing.T, operation string, r *rpcReply) {
	t.Helper()
	if len(r.Errors) == 0 {
		return
	}
	switch r.tag() {
	case "operation-not-supported", "data-missing", "unknown-element", "unknown-namespace":
		optionalSkip(t, "%s not supported: rpc-error tag=%s", operation, r.tag())
	default:
		t.Fatalf("%s failed: tag=%q message=%q\n%s", operation, r.tag(), r.firstError().Message, r.Raw)
	}
}

func TestOptionalCandidateCommitDiscard(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)
	if !c.hasCapability("urn:ietf:params:netconf:capability:candidate:1.0") {
		optionalSkip(t, "candidate capability not advertised")
	}

	// Seed running so discard-changes restores a concrete baseline.
	seed := c.editConfig(t, "running", "merge", "", "", exsysSystem(`<hostname>base-1</hostname>`))
	if len(seed.Errors) != 0 || !seed.HasOK {
		t.Fatalf("seed edit-config running failed:\n%s", seed.Raw)
	}

	// Edit candidate -> running must stay unchanged.
	r := c.editConfig(t, "candidate", "merge", "", "", exsysSystem(`<hostname>cand-1</hostname>`))
	skipIfUnsupported(t, "edit-config candidate", r)
	if len(r.Errors) != 0 || !r.HasOK {
		t.Fatalf("edit-config candidate failed:\n%s", r.Raw)
	}
	candSys := systemFromData(t, c.getConfig(t, "candidate", ""))
	if got := childText(candSys, "hostname"); got != "cand-1" {
		t.Fatalf("candidate hostname = %q, want cand-1", got)
	}
	runningBefore := systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(runningBefore, "hostname"); got != "base-1" {
		t.Fatalf("candidate edit leaked into running before commit (hostname=%q)", got)
	}

	// discard-changes restores candidate to running.
	r = c.rpc(t, "<discard-changes/>")
	skipIfUnsupported(t, "discard-changes", r)
	if len(r.Errors) != 0 || !r.HasOK {
		t.Fatalf("discard-changes failed:\n%s", r.Raw)
	}
	candSys = systemFromData(t, c.getConfig(t, "candidate", ""))
	if got := childText(candSys, "hostname"); got != "base-1" {
		t.Fatalf("discard-changes did not restore running hostname, got %q want base-1", got)
	}

	// Edit candidate again and commit -> running sees it.
	r = c.editConfig(t, "candidate", "merge", "", "", exsysSystem(`<hostname>cand-2</hostname>`))
	skipIfUnsupported(t, "edit-config candidate", r)
	if len(r.Errors) != 0 || !r.HasOK {
		t.Fatalf("second edit-config candidate failed:\n%s", r.Raw)
	}
	r = c.rpc(t, "<commit/>")
	skipIfUnsupported(t, "commit", r)
	if len(r.Errors) != 0 || !r.HasOK {
		t.Fatalf("commit failed:\n%s", r.Raw)
	}
	runningSys := systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(runningSys, "hostname"); got != "cand-2" {
		t.Fatalf("running hostname after commit = %q, want cand-2", got)
	}
	c.closeSession(t)
}

func TestOptionalGetSchema(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)
	r := c.rpc(t, `<get-schema xmlns="`+monNS+`"><identifier>example-system</identifier><format>yang</format></get-schema>`)
	skipIfUnsupported(t, "get-schema", r)
	if len(r.Errors) != 0 {
		t.Fatalf("get-schema failed: tag=%q message=%q\n%s", r.tag(), r.firstError().Message, r.Raw)
	}
	if !strings.Contains(r.Raw, "module example-system") {
		t.Fatalf("get-schema reply does not contain example-system YANG:\n%s", r.Raw)
	}
	c.closeSession(t)
}

func TestOptionalRPCResetInterface(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)
	cfg := exsysSystem(`<hostname>rpc-host</hostname><interface><name>eth0</name><mtu>1500</mtu></interface>`)
	c.editConfigOK(t, "running", "merge", "", cfg)

	r := c.rpc(t, `<reset-interface xmlns="`+exsysNS+`"><name>eth0</name></reset-interface>`)
	skipIfUnsupported(t, "example-system:reset-interface RPC", r)
	if len(r.Errors) != 0 {
		t.Fatalf("reset-interface failed: tag=%q message=%q\n%s", r.tag(), r.firstError().Message, r.Raw)
	}
	if got := findText(r.Root, "result"); got != "ok" {
		t.Fatalf("reset-interface output result = %q, want ok\n%s", got, r.Raw)
	}
	c.closeSession(t)
}

func TestOptionalNotificationCreateSubscription(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)
	r := c.rpc(t, `<create-subscription xmlns="`+notifNS+`"><stream>NETCONF</stream></create-subscription>`)
	skipIfUnsupported(t, "create-subscription", r)
	if len(r.Errors) != 0 {
		t.Fatalf("create-subscription failed: tag=%q message=%q\n%s", r.tag(), r.firstError().Message, r.Raw)
	}
	if !r.HasOK {
		t.Fatalf("create-subscription reply missing <ok>:\n%s", r.Raw)
	}
	c.closeSession(t)
}
