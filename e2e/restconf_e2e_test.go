//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

const (
	jsonCT = "application/yang-data+json"
	xmlCT  = "application/yang-data+xml"
)

func restGetJSON(t *testing.T, c *restClient, path string) restResp {
	t.Helper()
	return c.do(t, http.MethodGet, path, "", jsonCT, nil)
}

func restGetXML(t *testing.T, c *restClient, path string) restResp {
	t.Helper()
	return c.do(t, http.MethodGet, path, "", xmlCT, nil)
}

func TestRestconfAuthDiscoveryAndRoot(t *testing.T) {
	h := startServer(t)
	c := h.restClient(t)

	// host-meta is unauthenticated and advertises /restconf.
	r := c.doNoAuth(t, http.MethodGet, "/.well-known/host-meta", "", "", nil)
	assertStatus(t, r, http.StatusOK)
	if !strings.Contains(string(r.Body), "/restconf") {
		t.Fatalf("host-meta body does not reference /restconf: %s", r)
	}

	// Authentication is required on /restconf/data.
	r = c.doNoAuth(t, http.MethodGet, "/restconf/data", "", jsonCT, nil)
	if r.Status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status = %d, want 401 (%s)", r.Status, r)
	}
	if got := r.Header.Get("WWW-Authenticate"); !strings.Contains(got, "Basic") {
		t.Errorf("401 WWW-Authenticate = %q, want Basic challenge", got)
	}
	r = c.doAuth(t, http.MethodGet, "/restconf/data", "", jsonCT, nil, "admin", "wrong-password", true)
	if r.Status != http.StatusUnauthorized {
		t.Fatalf("wrong password GET status = %d, want 401 (%s)", r.Status, r)
	}

	// Root resource: JSON object and XML single <data> envelope.
	r = c.do(t, http.MethodGet, "/restconf/data", "", "", nil)
	assertStatus(t, r, http.StatusOK)
	if !strings.HasPrefix(r.ContentType, jsonCT) {
		t.Fatalf("default Accept Content-Type = %q, want JSON (%s)", r.ContentType, r)
	}
	_ = parseJSONBody(t, r)
	if _, _, ok := mapKey(parseJSONBody(t, r), "system"); ok {
		t.Fatalf("initial /restconf/data unexpectedly contains system: %s", r.Body)
	}

	r = restGetXML(t, c, "/restconf/data")
	assertStatus(t, r, http.StatusOK)
	root := parseXMLBody(t, r)
	if root.Name.Local != "data" || root.Name.Space != restconfNS {
		t.Fatalf("GET /restconf/data XML root = <%s xmlns=%q>, want <data xmlns=%q>", root.Name.Local, root.Name.Space, restconfNS)
	}
}

func TestRestconfCRUDJSON(t *testing.T) {
	h := startServer(t)
	c := h.restClient(t)
	const sysPath = "/restconf/data/example-system:system"

	// Initial config-only resource is missing -> 404 data-missing in both
	// encodings.
	r := restGetJSON(t, c, sysPath)
	assertRestError(t, r, http.StatusNotFound, "data-missing")
	r = restGetXML(t, c, sysPath)
	assertRestError(t, r, http.StatusNotFound, "data-missing")

	// POST creates the top-level container: 201 + Location.
	r = c.do(t, http.MethodPost, "/restconf/data", jsonCT, jsonCT,
		[]byte(`{"example-system:system":{"hostname":"r1"}}`))
	assertStatus(t, r, http.StatusCreated)
	if !strings.Contains(r.Location, "/restconf/data/example-system:system") {
		t.Fatalf("POST Location = %q, want system resource URL", r.Location)
	}
	// Duplicate POST -> 409 resource-denied.
	r = c.do(t, http.MethodPost, "/restconf/data", jsonCT, jsonCT,
		[]byte(`{"example-system:system":{"hostname":"r1"}}`))
	assertRestError(t, r, http.StatusConflict, "resource-denied")

	// POST creates a list entry: 201 + Location; duplicate -> 409.
	const ifacesPath = "/restconf/data/example-system:system/interface"
	r = c.do(t, http.MethodPost, ifacesPath, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"eth0","mtu":1500,"admin-state":"up"}]}`))
	assertStatus(t, r, http.StatusCreated)
	if !strings.Contains(r.Location, "interface=eth0") {
		t.Fatalf("POST list Location = %q, want interface=eth0", r.Location)
	}
	r = c.do(t, http.MethodPost, ifacesPath, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"eth0","mtu":1500}]}`))
	assertRestError(t, r, http.StatusConflict, "resource-denied")

	// GET container (JSON).
	r = restGetJSON(t, c, sysPath)
	assertStatus(t, r, http.StatusOK)
	sys := asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	if got := asStr(t, mustMapKey(t, sys, "hostname"), "hostname"); got != "r1" {
		t.Fatalf("hostname = %q, want r1", got)
	}
	ifList := asArr(t, mustMapKey(t, sys, "interface"), "interface")
	if len(ifList) != 1 {
		t.Fatalf("interface entries = %d, want 1", len(ifList))
	}
	eth0 := asObj(t, ifList[0], "interface[0]")
	if asStr(t, mustMapKey(t, eth0, "name"), "name") != "eth0" {
		t.Fatalf("interface[0].name = %v", eth0)
	}
	if got := asInt(t, mustMapKey(t, eth0, "mtu"), "mtu"); got != 1500 {
		t.Fatalf("interface[0].mtu = %d, want 1500", got)
	}

	// GET single list entry: JSON single-element array (RFC 8040 §4.3).
	r = restGetJSON(t, c, sysPath+"/interface=eth0")
	assertStatus(t, r, http.StatusOK)
	entryArr := asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "interface entry")
	if len(entryArr) != 1 {
		t.Fatalf("single list entry array length = %d, want 1", len(entryArr))
	}
	if asStr(t, mustMapKey(t, asObj(t, entryArr[0], "entry"), "name"), "name") != "eth0" {
		t.Fatalf("single entry = %v", entryArr[0])
	}

	// PUT creates eth1 (201), then replaces it (204).
	const eth1Path = sysPath + "/interface=eth1"
	r = c.do(t, http.MethodPut, eth1Path, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"eth1","mtu":1600,"admin-state":"down"}]}`))
	assertStatus(t, r, http.StatusCreated)
	r = restGetJSON(t, c, eth1Path)
	assertStatus(t, r, http.StatusOK)
	eth1 := asObj(t, asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "eth1")[0], "eth1")
	if asInt(t, mustMapKey(t, eth1, "mtu"), "mtu") != 1600 {
		t.Fatalf("eth1 mtu after PUT create = %v", eth1)
	}

	r = c.do(t, http.MethodPut, eth1Path, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"eth1","mtu":1700}]}`))
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, eth1Path)
	assertStatus(t, r, http.StatusOK)
	eth1 = asObj(t, asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "eth1")[0], "eth1")
	if asInt(t, mustMapKey(t, eth1, "mtu"), "mtu") != 1700 {
		t.Fatalf("eth1 mtu after PUT replace = %v", eth1)
	}

	// URL/body key mismatch -> 400 invalid-value; data unchanged.
	r = c.do(t, http.MethodPut, eth1Path, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"ethX","mtu":1800}]}`))
	assertRestError(t, r, http.StatusBadRequest, "invalid-value")
	r = restGetJSON(t, c, eth1Path)
	eth1 = asObj(t, asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "eth1")[0], "eth1")
	if asInt(t, mustMapKey(t, eth1, "mtu"), "mtu") != 1700 {
		t.Fatalf("eth1 changed after rejected PUT: %v", eth1)
	}

	// PATCH container merges without deleting unspecified children.
	r = c.do(t, http.MethodPatch, sysPath, jsonCT, jsonCT,
		[]byte(`{"example-system:system":{"dns-server":["192.0.2.1","192.0.2.2"]}}`))
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, sysPath)
	assertStatus(t, r, http.StatusOK)
	sys = asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	if asStr(t, mustMapKey(t, sys, "hostname"), "hostname") != "r1" {
		t.Fatalf("PATCH lost hostname: %v", sys)
	}
	dns := asArr(t, mustMapKey(t, sys, "dns-server"), "dns-server")
	if len(dns) != 2 || asStr(t, dns[0], "dns[0]") != "192.0.2.1" || asStr(t, dns[1], "dns[1]") != "192.0.2.2" {
		t.Fatalf("dns-server after PATCH = %v", dns)
	}
	if len(asArr(t, mustMapKey(t, sys, "interface"), "interface")) != 2 {
		t.Fatalf("PATCH container dropped interfaces: %v", sys)
	}

	// PATCH list entry merges and preserves unspecified leaves.
	r = c.do(t, http.MethodPatch, eth1Path, jsonCT, jsonCT,
		[]byte(`{"example-system:interface":[{"name":"eth1","description":"patched"}]}`))
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, eth1Path)
	eth1 = asObj(t, asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "eth1")[0], "eth1")
	if asStr(t, mustMapKey(t, eth1, "description"), "description") != "patched" {
		t.Fatalf("eth1 description after PATCH = %v", eth1)
	}
	if asInt(t, mustMapKey(t, eth1, "mtu"), "mtu") != 1700 {
		t.Fatalf("PATCH list entry lost mtu: %v", eth1)
	}

	// DELETE list entry -> 204, repeated -> 404 data-missing.
	r = c.do(t, http.MethodDelete, eth1Path, "", jsonCT, nil)
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, eth1Path)
	assertRestError(t, r, http.StatusNotFound, "data-missing")
	r = c.do(t, http.MethodDelete, eth1Path, "", jsonCT, nil)
	assertRestError(t, r, http.StatusNotFound, "data-missing")

	// DELETE container -> 204, subsequent GET -> 404.
	r = c.do(t, http.MethodDelete, sysPath, "", jsonCT, nil)
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, sysPath)
	assertRestError(t, r, http.StatusNotFound, "data-missing")
}

func TestRestconfXMLAndNegotiation(t *testing.T) {
	h := startServer(t)
	c := h.restClient(t)
	const sysPath = "/restconf/data/example-system:system"

	// POST XML container body.
	body := `<system xmlns="` + exsysNS + `"><hostname>xml-host</hostname><interface><name>xe0</name><mtu>1500</mtu></interface></system>`
	r := c.do(t, http.MethodPost, "/restconf/data", xmlCT, xmlCT, []byte(body))
	assertStatus(t, r, http.StatusCreated)
	if !strings.Contains(r.Location, "/restconf/data/example-system:system") {
		t.Fatalf("XML POST Location = %q", r.Location)
	}

	// GET container as XML: single root <system> in the model namespace.
	r = restGetXML(t, c, sysPath)
	assertStatus(t, r, http.StatusOK)
	root := parseXMLBody(t, r)
	if root.Name.Local != "system" || root.Name.Space != exsysNS {
		t.Fatalf("GET system XML root = <%s xmlns=%q>", root.Name.Local, root.Name.Space)
	}
	if got := childText(root, "hostname"); got != "xml-host" {
		t.Fatalf("XML hostname = %q, want xml-host\n%s", got, r.Body)
	}
	iface := root.child("interface")
	if iface == nil || childText(iface, "name") != "xe0" || childText(iface, "mtu") != "1500" {
		t.Fatalf("XML interface = %+v\n%s", iface, r.Body)
	}

	// GET the same container as JSON.
	r = restGetJSON(t, c, sysPath)
	assertStatus(t, r, http.StatusOK)
	sys := asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	if asStr(t, mustMapKey(t, sys, "hostname"), "hostname") != "xml-host" {
		t.Fatalf("JSON view of XML-written hostname = %v", sys)
	}

	// GET single list entry XML (single root) and JSON (single-element array).
	r = restGetXML(t, c, sysPath+"/interface=xe0")
	assertStatus(t, r, http.StatusOK)
	entryRoot := parseXMLBody(t, r)
	if entryRoot.Name.Local != "interface" || entryRoot.Name.Space != exsysNS {
		t.Fatalf("list entry XML root = <%s xmlns=%q>, want <interface>", entryRoot.Name.Local, entryRoot.Name.Space)
	}
	if got := childText(entryRoot, "name"); got != "xe0" {
		t.Fatalf("list entry XML name = %q", got)
	}
	r = restGetJSON(t, c, sysPath+"/interface=xe0")
	assertStatus(t, r, http.StatusOK)
	arr := asArr(t, mustMapKey(t, parseJSONBody(t, r), "interface"), "interface entry")
	if len(arr) != 1 || asStr(t, mustMapKey(t, asObj(t, arr[0], "entry"), "name"), "name") != "xe0" {
		t.Fatalf("list entry JSON = %s", r.Body)
	}

	// PUT leaf XML then read back as XML and JSON.
	const hostPath = sysPath + "/hostname"
	r = c.do(t, http.MethodPut, hostPath, xmlCT, xmlCT,
		[]byte(`<hostname xmlns="`+exsysNS+`">xml-new</hostname>`))
	assertStatus(t, r, http.StatusNoContent)
	r = restGetXML(t, c, hostPath)
	assertStatus(t, r, http.StatusOK)
	leafRoot := parseXMLBody(t, r)
	if leafRoot.Name.Local != "hostname" || leafRoot.Name.Space != exsysNS || leafRoot.trimmedText() != "xml-new" {
		t.Fatalf("GET hostname XML = <%s xmlns=%q>%q", leafRoot.Name.Local, leafRoot.Name.Space, leafRoot.trimmedText())
	}
	r = restGetJSON(t, c, hostPath)
	assertStatus(t, r, http.StatusOK)
	if got := asStr(t, mustMapKey(t, parseJSONBody(t, r), "hostname"), "hostname"); got != "xml-new" {
		t.Fatalf("GET hostname JSON = %q, want xml-new", got)
	}

	// PATCH XML merges leaf-list values.
	r = c.do(t, http.MethodPatch, sysPath, xmlCT, xmlCT,
		[]byte(`<system xmlns="`+exsysNS+`"><dns-server>192.0.2.9</dns-server></system>`))
	assertStatus(t, r, http.StatusNoContent)
	r = restGetJSON(t, c, sysPath)
	sys = asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	dns := asArr(t, mustMapKey(t, sys, "dns-server"), "dns-server")
	if len(dns) != 1 || asStr(t, dns[0], "dns[0]") != "192.0.2.9" {
		t.Fatalf("dns-server after XML PATCH = %v", dns)
	}

	// XML error body follows Accept.
	r = restGetXML(t, c, sysPath+"/interface=missing")
	assertRestError(t, r, http.StatusNotFound, "data-missing")

	// Malformed XML -> 400 malformed-message; invalid value -> 400 invalid-value.
	r = c.do(t, http.MethodPost, sysPath+"/interface", xmlCT, xmlCT,
		[]byte(`<interface xmlns="`+exsysNS+`"><name>broken`))
	assertRestError(t, r, http.StatusBadRequest, "malformed-message")
	r = c.do(t, http.MethodPost, sysPath+"/interface", xmlCT, xmlCT,
		[]byte(`<interface xmlns="`+exsysNS+`"><name>badmtu</name><mtu>99999</mtu></interface>`))
	assertRestError(t, r, http.StatusBadRequest, "invalid-value")

	// Unsupported request Content-Type -> 415; unacceptable Accept -> 406.
	r = c.do(t, http.MethodPost, sysPath+"/interface", "application/json", jsonCT,
		[]byte(`{"example-system:interface":[{"name":"nope"}]}`))
	if r.Status != http.StatusUnsupportedMediaType {
		t.Fatalf("unsupported Content-Type status = %d, want 415 (%s)", r.Status, r)
	}
	r = c.do(t, http.MethodGet, sysPath, "", "application/yaml", nil)
	if r.Status != http.StatusNotAcceptable {
		t.Fatalf("unsupported Accept status = %d, want 406 (%s)", r.Status, r)
	}
}

func TestRestconfQueryParamsAndErrors(t *testing.T) {
	h := startServer(t)
	c := h.restClient(t)
	const sysPath = "/restconf/data/example-system:system"

	// Seed data with two interfaces and nested descriptions.
	seed := `{"example-system:system":{"hostname":"q-host","interface":[` +
		`{"name":"eth0","mtu":1500,"description":"deep-desc-0"},` +
		`{"name":"eth1","mtu":1600,"description":"deep-desc-1"}]}}`
	r := c.do(t, http.MethodPut, sysPath, jsonCT, jsonCT, []byte(seed))
	assertStatus(t, r, http.StatusCreated)

	// fields=hostname projects only the requested leaf.
	r = restGetJSON(t, c, sysPath+"?fields=hostname")
	assertStatus(t, r, http.StatusOK)
	sys := asObj(t, mustMapKey(t, parseJSONBody(t, r), "system"), "system")
	if asStr(t, mustMapKey(t, sys, "hostname"), "hostname") != "q-host" {
		t.Fatalf("fields=hostname hostname = %v", sys)
	}
	if _, _, ok := mapKey(sys, "interface"); ok {
		t.Fatalf("fields=hostname returned interface: %s", r.Body)
	}
	if _, _, ok := mapKey(sys, "dns-server"); ok {
		t.Fatalf("fields=hostname returned dns-server: %s", r.Body)
	}

	// depth=1 returns direct children only (no nested interface leaves).
	r = restGetJSON(t, c, sysPath+"?depth=1")
	assertStatus(t, r, http.StatusOK)
	body := string(r.Body)
	if !strings.Contains(body, "q-host") {
		t.Fatalf("depth=1 missing direct child hostname: %s", body)
	}
	if strings.Contains(body, "deep-desc-0") || strings.Contains(body, "deep-desc-1") {
		t.Fatalf("depth=1 leaked nested description: %s", body)
	}
	if strings.Contains(body, `"mtu"`) {
		t.Fatalf("depth=1 leaked nested interface mtu: %s", body)
	}

	// content matrix on a config-only path.
	r = restGetJSON(t, c, sysPath+"?content=config")
	assertStatus(t, r, http.StatusOK)
	r = restGetJSON(t, c, sysPath+"?content=nonconfig")
	assertRestError(t, r, http.StatusNotFound, "data-missing")

	// Invalid query parameter values -> 400.
	for _, q := range []string{"depth=abc", "depth=-1", "fields=("} {
		t.Run(q, func(t *testing.T) {
			resp := restGetJSON(t, c, sysPath+"?"+q)
			tag := assertRestErrorStatus(t, resp, http.StatusBadRequest)
			if tag != "invalid-value" && tag != "malformed-message" {
				t.Fatalf("error-tag = %q, want invalid-value or malformed-message (%s)", tag, resp)
			}
		})
	}

	// Missing list entry -> 404 data-missing.
	r = restGetJSON(t, c, sysPath+"/interface=ghost")
	assertRestError(t, r, http.StatusNotFound, "data-missing")

	// Illegal path syntax (top-level node without module qualifier) -> 400.
	r = c.do(t, http.MethodGet, "/restconf/data/system", "", jsonCT, nil)
	tag := assertRestErrorStatus(t, r, http.StatusBadRequest)
	if tag != "invalid-value" && tag != "malformed-message" && tag != "unknown-element" {
		t.Fatalf("illegal path error-tag = %q (%s)", tag, r)
	}

	// Illegal type value -> 400 invalid-value and no partial write.
	r = c.do(t, http.MethodPut, sysPath+"/hostname", jsonCT, jsonCT,
		[]byte(`{"example-system:hostname":"bad host!"}`))
	assertRestError(t, r, http.StatusBadRequest, "invalid-value")
	r = restGetJSON(t, c, sysPath+"/hostname")
	assertStatus(t, r, http.StatusOK)
	if got := asStr(t, mustMapKey(t, parseJSONBody(t, r), "hostname"), "hostname"); got != "q-host" {
		t.Fatalf("hostname changed after rejected PUT: %q", got)
	}

	// Malformed JSON body -> 400 malformed-message.
	r = c.do(t, http.MethodPatch, sysPath, jsonCT, jsonCT, []byte(`{not json`))
	assertRestError(t, r, http.StatusBadRequest, "malformed-message")

	// PATCH on a missing target -> 404 data-missing.
	r = c.do(t, http.MethodPatch, sysPath+"/dns-server", jsonCT, jsonCT, []byte(`{"example-system:dns-server":["192.0.2.1"]}`))
	assertRestError(t, r, http.StatusNotFound, "data-missing")
}
