//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
)

func exsysSystem(inner string) string {
	return `<system xmlns="` + exsysNS + `" xmlns:exsys="` + exsysNS + `">` + inner + `</system>`
}

func identityLocalName(v string) string {
	if i := strings.LastIndex(v, ":"); i >= 0 {
		return v[i+1:]
	}
	return v
}

func TestNetconfHelloCapabilitiesAndInitialRunning(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, false) // EOM client (declares base:1.0 only)

	if _, err := strconv.Atoi(c.sessionID); err != nil {
		t.Fatalf("session-id = %q, want numeric", c.sessionID)
	}
	for _, want := range []string{
		"urn:ietf:params:netconf:base:1.0",
		"urn:ietf:params:netconf:base:1.1",
		"urn:ietf:params:netconf:capability:writable-running:1.0",
		"urn:ietf:params:netconf:capability:validate:1.1",
	} {
		if !c.hasCapability(want) {
			t.Errorf("server capabilities missing %q: %v", want, c.hello.Capabilities)
		}
	}
	foundExample := false
	for _, cap := range c.hello.Capabilities {
		if strings.Contains(cap, "module=example-system") {
			foundExample = true
			break
		}
	}
	if !foundExample {
		t.Errorf("no example-system module capability in %v", c.hello.Capabilities)
	}

	// Initial running datastore is empty config.
	r := c.getConfig(t, "running", "")
	data := dataElem(t, r)
	if sys := data.childNS("system", exsysNS); sys != nil {
		t.Fatalf("initial running datastore already has example-system:system:\n%s", r.Raw)
	}

	// Unknown RPC returns an rpc-error and keeps the session usable.
	c.mustError(t, `<bogus-rpc xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"/>`, "operation-not-supported")
	r = c.getConfig(t, "running", "")
	if !r.HasData {
		t.Fatalf("session unusable after unknown RPC:\n%s", r.Raw)
	}

	// close-session is exercised here for the EOM client.
	c.closeSession(t)
}

func TestNetconfEditConfigMergeGetConfig(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)

	cfg := exsysSystem(
		`<hostname>router-1</hostname>` +
			`<dns-server>192.0.2.1</dns-server>` +
			`<dns-server>192.0.2.2</dns-server>` +
			`<interface>` +
			`<name>eth0</name>` +
			`<mtu>1500</mtu>` +
			`<enabled>false</enabled>` +
			`<type>exsys:ethernet</type>` +
			`<admin-state>up</admin-state>` +
			`</interface>`,
	)
	c.editConfigOK(t, "running", "merge", "", cfg)

	r := c.getConfig(t, "running", "")
	sys := systemFromData(t, r)
	if got := childText(sys, "hostname"); got != "router-1" {
		t.Fatalf("hostname = %q, want router-1\n%s", got, r.Raw)
	}
	var dns []string
	for _, d := range sys.children("dns-server") {
		dns = append(dns, d.trimmedText())
	}
	if len(dns) != 2 || dns[0] != "192.0.2.1" || dns[1] != "192.0.2.2" {
		t.Fatalf("dns-server = %v, want [192.0.2.1 192.0.2.2]\n%s", dns, r.Raw)
	}
	iface := interfaceByName(t, sys, "eth0")
	if iface == nil {
		t.Fatalf("interface eth0 not found in get-config:\n%s", r.Raw)
	}
	if got := childText(iface, "mtu"); got != "1500" {
		t.Errorf("eth0 mtu = %q, want 1500", got)
	}
	if got := childText(iface, "enabled"); got != "false" {
		t.Errorf("eth0 enabled = %q, want false", got)
	}
	if got := childText(iface, "admin-state"); got != "up" {
		t.Errorf("eth0 admin-state = %q, want up", got)
	}
	if got := identityLocalName(childText(iface, "type")); got != "ethernet" {
		t.Errorf("eth0 type = %q, want ethernet identity", childText(iface, "type"))
	}
}

func TestNetconfEditConfigCreateReplaceDelete(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)

	base := exsysSystem(`<hostname>base</hostname><interface><name>eth0</name><mtu>1500</mtu></interface>`)
	c.editConfigOK(t, "running", "merge", "", base)

	createEth1 := exsysSystem(
		`<interface nc:operation="create"><name>eth1</name><mtu>1600</mtu><admin-state>up</admin-state></interface>`,
	)
	c.editConfigOK(t, "running", "merge", "", createEth1)

	// create on an existing list entry -> data-exists.
	r := c.editConfig(t, "running", "merge", "", "", createEth1)
	if r.tag() != "data-exists" {
		t.Fatalf("duplicate create error-tag = %q, want data-exists\n%s", r.tag(), r.Raw)
	}
	sys := systemFromData(t, c.getConfig(t, "running", ""))
	if iface := interfaceByName(t, sys, "eth1"); iface == nil || childText(iface, "mtu") != "1600" {
		t.Fatalf("eth1 after create = %+v\n", iface)
	}

	// replace the list entry: unspecified non-key nodes are cleared/defaulted.
	replaceEth1 := exsysSystem(
		`<interface nc:operation="replace"><name>eth1</name><mtu>1700</mtu><admin-state>down</admin-state></interface>`,
	)
	c.editConfigOK(t, "running", "merge", "", replaceEth1)
	sys = systemFromData(t, c.getConfig(t, "running", ""))
	iface := interfaceByName(t, sys, "eth1")
	if iface == nil {
		t.Fatal("eth1 missing after replace")
	}
	if got := childText(iface, "mtu"); got != "1700" {
		t.Errorf("eth1 mtu after replace = %q, want 1700", got)
	}
	if got := childText(iface, "admin-state"); got != "down" {
		t.Errorf("eth1 admin-state after replace = %q, want down", got)
	}

	// delete an existing entry -> ok, then delete again -> data-missing.
	deleteEth1 := exsysSystem(`<interface nc:operation="delete"><name>eth1</name></interface>`)
	c.editConfigOK(t, "running", "merge", "", deleteEth1)
	sys = systemFromData(t, c.getConfig(t, "running", ""))
	if iface := interfaceByName(t, sys, "eth1"); iface != nil {
		t.Fatalf("eth1 still present after delete:\n")
	}
	r = c.editConfig(t, "running", "merge", "", "", deleteEth1)
	if r.tag() != "data-missing" {
		t.Fatalf("delete missing error-tag = %q, want data-missing\n%s", r.tag(), r.Raw)
	}

	// default-operation=replace on the system container drops unspecified children.
	c.editConfigOK(t, "running", "replace", "", exsysSystem(`<hostname>replaced</hostname>`))
	r = c.getConfig(t, "running", "")
	sys = systemFromData(t, r)
	if got := childText(sys, "hostname"); got != "replaced" {
		t.Fatalf("hostname after default-operation=replace = %q, want replaced\n%s", got, r.Raw)
	}
	if iface := interfaceByName(t, sys, "eth0"); iface != nil {
		t.Fatalf("eth0 should be removed by default-operation=replace:\n%s", r.Raw)
	}
}

func TestNetconfLockUnlockAndDisconnectRelease(t *testing.T) {
	h := startServer(t)
	a := h.dialNETCONF(t, true)
	b := h.dialNETCONF(t, true)

	a.mustOK(t, "<lock><target><running/></target></lock>")

	cfg := exsysSystem(`<hostname>blocked</hostname>`)
	r := b.editConfig(t, "running", "merge", "", "", cfg)
	if r.tag() != "lock-denied" {
		t.Fatalf("edit while locked error-tag = %q, want lock-denied\n%s", r.tag(), r.Raw)
	}
	if got := r.firstError().InfoSessionID; got != a.sessionID {
		t.Errorf("lock-denied error-info/session-id = %q, want %q\n%s", got, a.sessionID, r.Raw)
	}
	r = b.rpc(t, "<lock><target><running/></target></lock>")
	if r.tag() != "lock-denied" {
		t.Fatalf("second lock error-tag = %q, want lock-denied\n%s", r.tag(), r.Raw)
	}

	a.mustOK(t, "<unlock><target><running/></target></unlock>")
	b.editConfigOK(t, "running", "merge", "", cfg)
	sys := systemFromData(t, b.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "blocked" {
		t.Fatalf("hostname after unlock = %q, want blocked", got)
	}

	// Closing a session that holds a lock releases the lock.
	a.mustOK(t, "<lock><target><running/></target></lock>")
	a.closeSession(t)
	cfg2 := exsysSystem(`<dns-server>192.0.2.55</dns-server>`)
	b.editConfigOK(t, "running", "merge", "", cfg2)
	sys = systemFromData(t, b.getConfig(t, "running", ""))
	found := false
	for _, d := range sys.children("dns-server") {
		if d.trimmedText() == "192.0.2.55" {
			found = true
		}
	}
	if !found {
		t.Fatalf("dns-server edit after lock owner close-session failed:\n")
	}
	b.closeSession(t)
}

func TestNetconfValidateTestOptionsAndInvalidValues(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)

	c.editConfigOK(t, "running", "merge", "", exsysSystem(`<hostname>valid-host</hostname>`))

	// validate running succeeds and does not modify data.
	c.mustOK(t, "<validate><source><running/></source></validate>")
	c.mustOK(t, "<validate><source><startup/></source></validate>")
	sys := systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "valid-host" {
		t.Fatalf("hostname after validate = %q, want valid-host", got)
	}

	// test-option=set is rejected in MVP; test-only validates without writing.
	tentative := exsysSystem(`<hostname>tentative</hostname>`)
	r := c.editConfig(t, "running", "merge", "set", "", tentative)
	if r.tag() != "operation-not-supported" {
		t.Fatalf("test-option=set error-tag = %q, want operation-not-supported\n%s", r.tag(), r.Raw)
	}
	c.editConfigOK(t, "running", "merge", "test-only", tentative)
	sys = systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "valid-host" {
		t.Fatalf("test-option=test-only persisted hostname = %q, want valid-host", got)
	}

	// Invalid scalar values are rejected atomically with invalid-value.
	badHost := exsysSystem(`<hostname>bad host!</hostname>`)
	r = c.editConfig(t, "running", "merge", "", "", badHost)
	if r.tag() != "invalid-value" {
		t.Fatalf("invalid hostname error-tag = %q, want invalid-value\n%s", r.tag(), r.Raw)
	}
	badMTU := exsysSystem(`<interface><name>eth0</name><mtu>10</mtu></interface>`)
	r = c.editConfig(t, "running", "merge", "", "", badMTU)
	if r.tag() != "invalid-value" {
		t.Fatalf("invalid mtu error-tag = %q, want invalid-value\n%s", r.tag(), r.Raw)
	}
	sys = systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "valid-host" {
		t.Fatalf("hostname changed after rejected edits: %q", got)
	}
	if iface := interfaceByName(t, sys, "eth0"); iface != nil {
		t.Fatalf("rejected edit leaked eth0 into datastore")
	}

	// Mandatory hostname violation under replace is rejected and data stays intact.
	r = c.editConfig(t, "running", "replace", "", "", exsysSystem(`<dns-server>192.0.2.9</dns-server>`))
	if r.tag() != "data-missing" {
		t.Fatalf("missing mandatory hostname error-tag = %q, want data-missing\n%s", r.tag(), r.Raw)
	}
	sys = systemFromData(t, c.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "valid-host" {
		t.Fatalf("hostname after rejected replace = %q, want valid-host", got)
	}
}

func TestNetconfCloseSessionAndMultiSessionIsolation(t *testing.T) {
	h := startServer(t)
	c1 := h.dialNETCONF(t, true)
	c2 := h.dialNETCONF(t, true)
	if c1.sessionID == c2.sessionID {
		t.Fatalf("two sessions share session-id %q", c1.sessionID)
	}

	c1.editConfigOK(t, "running", "merge", "", exsysSystem(`<hostname>session-1</hostname>`))

	// c2 closes; c1 keeps working and a fresh session sees the data.
	c2.closeSession(t)
	sys := systemFromData(t, c1.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "session-1" {
		t.Fatalf("hostname after peer close-session = %q", got)
	}
	c3 := h.dialNETCONF(t, false) // EOM session too
	sys = systemFromData(t, c3.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "session-1" {
		t.Fatalf("hostname in fresh session = %q", got)
	}
	c3.closeSession(t)
	c1.closeSession(t)
}

func TestNetconfFramingEOMChunkedAndUTF8(t *testing.T) {
	h := startServer(t)
	chunked := h.dialNETCONF(t, true)

	// Multi-chunk RPC before any data: get-config returns <data/>.
	multi := chunked.rpcChunkedSplit(t, "<get-config><source><running/></source></get-config>", 3)
	if len(multi.Errors) != 0 || !multi.HasData {
		t.Fatalf("multi-chunk get-config failed:\n%s", multi.Raw)
	}

	cfg := exsysSystem(
		`<hostname>utf8-host</hostname>` +
			`<interface><name>eth0</name><mtu>1500</mtu><description>café-接口</description></interface>`,
	)
	chunked.editConfigOK(t, "running", "merge", "", cfg)

	r := chunked.getConfig(t, "running", "")
	sys := systemFromData(t, r)
	iface := interfaceByName(t, sys, "eth0")
	if iface == nil {
		t.Fatalf("eth0 missing:\n%s", r.Raw)
	}
	if got := childText(iface, "description"); got != "café-接口" {
		t.Fatalf("UTF-8 description = %q, want café-接口\n%s", got, r.Raw)
	}

	// EOM session interops with the same data and can write too.
	eom := h.dialNETCONF(t, false)
	sys = systemFromData(t, eom.getConfig(t, "running", ""))
	if got := childText(sys, "hostname"); got != "utf8-host" {
		t.Fatalf("EOM get-config hostname = %q", got)
	}
	eom.editConfigOK(t, "running", "merge", "", exsysSystem(`<dns-server>192.0.2.77</dns-server>`))
	var dns []string
	sys = systemFromData(t, chunked.getConfig(t, "running", ""))
	for _, d := range sys.children("dns-server") {
		dns = append(dns, d.trimmedText())
	}
	if len(dns) != 1 || dns[0] != "192.0.2.77" {
		t.Fatalf("dns-server written over EOM = %v", dns)
	}
	eom.closeSession(t)
	chunked.closeSession(t)
}

func TestNetconfEditConfigCollectionOpsThroughRealStack(t *testing.T) {
	h := startServer(t)
	c := h.dialNETCONF(t, true)

	c.editConfigOK(t, "running", "merge", "", exsysSystem(
		`<hostname>coll-host</hostname>`+
			`<dns-server>old1</dns-server><dns-server>old2</dns-server>`+
			`<interface><name>eth0</name><mtu>1500</mtu></interface>`,
	))

	// Empty list nc:operation=delete addresses the list collection; leaf-list
	// replace is a node-level operation (not per-value OpReplace).
	c.editConfigOK(t, "running", "none", "", exsysSystem(
		`<interface nc:operation="delete"/><dns-server nc:operation="replace">new1</dns-server>`,
	))
	r := c.getConfig(t, "running", "")
	sys := systemFromData(t, r)
	if got := childText(sys, "hostname"); got != "coll-host" {
		t.Fatalf("hostname after collection ops = %q, want coll-host", got)
	}
	if ifaces := sys.children("interface"); len(ifaces) != 0 {
		t.Fatalf("list collection delete left interfaces: %d\n%s", len(ifaces), r.Raw)
	}
	var dns []string
	for _, d := range sys.children("dns-server") {
		dns = append(dns, d.trimmedText())
	}
	if len(dns) != 1 || dns[0] != "new1" {
		t.Fatalf("leaf-list replace values = %v, want [new1]", dns)
	}

	// Empty non-string leaf delete (<mtu nc:operation="delete"/>) works
	// without supplying a lexical value.
	c.editConfigOK(t, "running", "merge", "", exsysSystem(
		`<interface><name>eth1</name><mtu>1600</mtu></interface>`,
	))
	c.editConfigOK(t, "running", "none", "", exsysSystem(
		`<interface><name>eth1</name><mtu nc:operation="delete"/></interface>`,
	))
	r = c.getConfig(t, "running", "")
	sys = systemFromData(t, r)
	iface := interfaceByName(t, sys, "eth1")
	if iface == nil {
		t.Fatalf("eth1 missing after mtu delete:\n%s", r.Raw)
	}
	if mtu := iface.child("mtu"); mtu != nil {
		t.Fatalf("empty-leaf delete left mtu = %q\n%s", mtu.trimmedText(), r.Raw)
	}
	c.closeSession(t)
}
