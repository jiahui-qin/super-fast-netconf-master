package restconf

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func TestGetDataJSONAndStateMerge(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/data/example-system:system")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("Content-Type = %q", ct)
	}
	m := decodeJSONMap(t, rec.Body.Bytes())
	sys, ok := m["example-system:system"].(map[string]interface{})
	if !ok {
		t.Fatalf("system not object: %s", rec.Body.String())
	}
	if sys["hostname"] != "router1" || sys["enabled"] != true {
		t.Fatalf("system leaves = %v", sys)
	}
	// RFC 7951 uint64 must be a JSON string.
	if s, ok := sys["serial"].(string); !ok || s != "9007199254740993" {
		t.Fatalf("serial = %#v, want JSON string", sys["serial"])
	}
	settings := sys["settings"].(map[string]interface{})
	if settings["domain"] != "example.com" {
		t.Fatalf("settings = %v", settings)
	}
	// Synthesized state leaf merged into the config container.
	if jsonNumber(settings["uptime"]) != 42 {
		t.Fatalf("uptime = %v", settings["uptime"])
	}
	dns := sys["dns-server"].([]interface{})
	if len(dns) != 2 || dns[0] != "8.8.8.8" || dns[1] != "1.1.1.1" {
		t.Fatalf("dns-server = %v", dns)
	}
	ifaces := sys["interface"].([]interface{})
	if len(ifaces) != 2 {
		t.Fatalf("interface count = %d", len(ifaces))
	}
	eth0 := ifaces[0].(map[string]interface{})
	if eth0["name"] != "eth0" || eth0["admin-state"] != "up" || jsonNumber(eth0["mtu"]) != 1500 {
		t.Fatalf("eth0 = %v", eth0)
	}
	if eth0["oper-status"] != "up" {
		t.Fatalf("eth0 state oper-status = %v", eth0["oper-status"])
	}
	eth1 := ifaces[1].(map[string]interface{})
	if eth1["name"] != "eth1" || eth1["admin-state"] != "down" {
		t.Fatalf("eth1 = %v", eth1)
	}
	if _, exists := eth1["oper-status"]; exists {
		t.Fatalf("eth1 unexpectedly has oper-status")
	}

	// Root JSON contains config and state top-level nodes.
	rec = env.get(t, "/restconf/data")
	expectStatus(t, rec, http.StatusOK)
	root := decodeJSONMap(t, rec.Body.Bytes())
	if _, ok := root["example-system:system"]; !ok {
		t.Fatalf("root missing system: %v", root)
	}
	if _, ok := root["ietf-yang-library:yang-library"]; !ok {
		t.Fatalf("root missing yang-library state: %v", root)
	}
}

func TestGetRootEmptyXMLAndJSON(t *testing.T) {
	env := newTestEnv(t, envOpts{emptyRunning: true, noState: true})
	rec := env.get(t, "/restconf/data")
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != "{}" {
		t.Fatalf("empty JSON root = %q", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	const want = `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"/>`
	if rec.Body.String() != want {
		t.Fatalf("empty XML root = %q, want %q", rec.Body.String(), want)
	}
}

func TestGetRootXMLEnvelope(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.getAccept(t, "/restconf/data", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.HasPrefix(body, `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">`) ||
		!strings.HasSuffix(body, `</data>`) {
		t.Fatalf("root XML envelope = %s", body)
	}
	for _, want := range []string{
		`<system xmlns="urn:example:yang:example-system">`,
		`<hostname>router1</hostname>`,
		`<yang-library xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-library">`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("root XML missing %q: %s", want, body)
		}
	}
	// State leaf uptime merged into settings.
	if !strings.Contains(body, `<uptime>42</uptime>`) {
		t.Fatalf("root XML missing state uptime: %s", body)
	}
}

func TestGetSingleResourceXMLAndJSON(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	rec := env.get(t, "/restconf/data/example-system:system/settings/domain")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:domain"] != "example.com" {
		t.Fatalf("domain body = %s", rec.Body.String())
	}

	rec = env.getAccept(t, "/restconf/data/example-system:system/settings/domain", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != `<domain xmlns="urn:example:yang:example-system">example.com</domain>` {
		t.Fatalf("domain XML = %s", rec.Body.String())
	}

	// List entry: JSON single-element array; XML single root element.
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth0")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr, ok := m["example-system:interface"].([]interface{})
	if !ok || len(arr) != 1 {
		t.Fatalf("list entry JSON = %s", rec.Body.String())
	}
	entry := arr[0].(map[string]interface{})
	if entry["name"] != "eth0" || entry["oper-status"] != "up" {
		t.Fatalf("eth0 entry = %v", entry)
	}

	rec = env.getAccept(t, "/restconf/data/example-system:system/interface=eth0", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if strings.Count(body, "<interface") != 1 || !strings.HasPrefix(body, `<interface xmlns="urn:example:yang:example-system">`) {
		t.Fatalf("list entry XML = %s", body)
	}
	if !strings.Contains(body, `<name>eth0</name>`) || !strings.Contains(body, `<oper-status>up</oper-status>`) {
		t.Fatalf("list entry XML content = %s", body)
	}

	// List collection: JSON returns all entries; XML rejects >1 entry with 400.
	rec = env.get(t, "/restconf/data/example-system:system/interface")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr = m["example-system:interface"].([]interface{})
	if len(arr) != 2 {
		t.Fatalf("list collection JSON len = %d", len(arr))
	}
	rec = env.getAccept(t, "/restconf/data/example-system:system/interface", MediaTypeXML)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("XML multi-entry error = %+v", ed)
	}

	// Single-entry list collection is a valid XML single-root response.
	rec = env.getAccept(t, "/restconf/data/example-system:vlan", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	if !strings.HasPrefix(rec.Body.String(), `<vlan xmlns="urn:example:yang:example-system">`) {
		t.Fatalf("vlan XML = %s", rec.Body.String())
	}

	// Leaf-list collection.
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	dns := m["example-system:dns-server"].([]interface{})
	if len(dns) != 2 || dns[0] != "8.8.8.8" {
		t.Fatalf("dns leaf-list JSON = %s", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data/example-system:system/dns-server", MediaTypeXML)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("XML multi-leaf-list error = %+v", ed)
	}

	// Single leaf-list value resource.
	rec = env.get(t, "/restconf/data/example-system:system/dns-server=8.8.8.8")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	dns = m["example-system:dns-server"].([]interface{})
	if len(dns) != 1 || dns[0] != "8.8.8.8" {
		t.Fatalf("single leaf-list value JSON = %s", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data/example-system:system/dns-server=8.8.8.8", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != `<dns-server xmlns="urn:example:yang:example-system">8.8.8.8</dns-server>` {
		t.Fatalf("single leaf-list XML = %s", rec.Body.String())
	}
	rec = env.get(t, "/restconf/data/example-system:system/dns-server=9.9.9.9")
	expectStatus(t, rec, http.StatusNotFound)

	// Top-level state resource.
	rec = env.get(t, "/restconf/data/ietf-yang-library:yang-library")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	yl := m["ietf-yang-library:yang-library"].(map[string]interface{})
	if yl["module-set-id"] != "test-module-set-id" {
		t.Fatalf("yang-library = %v", yl)
	}
}

func TestGetContentMatrix(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// State-only path: config -> 404, nonconfig -> 200, all -> 200.
	statePath := "/restconf/data/ietf-yang-library:yang-library"
	rec := env.get(t, statePath+"?content=config")
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("error = %+v", ed)
	}
	rec = env.get(t, statePath+"?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "test-module-set-id") {
		t.Fatalf("nonconfig state body = %s", rec.Body.String())
	}
	rec = env.get(t, statePath+"?content=all")
	expectStatus(t, rec, http.StatusOK)

	// Config-only state leaf path.
	rec = env.get(t, statePath+"/module-set-id?content=config")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.get(t, statePath+"/module-set-id?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	if m["ietf-yang-library:module-set-id"] != "test-module-set-id" {
		t.Fatalf("state leaf body = %s", rec.Body.String())
	}

	// Mixed config/state container.
	rec = env.get(t, "/restconf/data/example-system:system?content=config")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys := m["example-system:system"].(map[string]interface{})
	if sys["hostname"] != "router1" {
		t.Fatalf("config system hostname = %v", sys)
	}
	settings := sys["settings"].(map[string]interface{})
	if _, ok := settings["uptime"]; ok {
		t.Fatalf("content=config leaked uptime: %v", settings)
	}
	for _, iface := range sys["interface"].([]interface{}) {
		if _, ok := iface.(map[string]interface{})["oper-status"]; ok {
			t.Fatalf("content=config leaked oper-status: %v", iface)
		}
	}

	// content=nonconfig on a config-true container with state descendants
	// returns only a wrapper with the state descendants.
	rec = env.get(t, "/restconf/data/example-system:system?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	if _, ok := sys["hostname"]; ok {
		t.Fatalf("content=nonconfig leaked hostname: %v", sys)
	}
	settings, ok := sys["settings"].(map[string]interface{})
	if !ok || jsonNumber(settings["uptime"]) != 42 {
		t.Fatalf("content=nonconfig settings = %v", sys)
	}
	if _, ok := settings["domain"]; ok {
		t.Fatalf("content=nonconfig leaked domain: %v", settings)
	}
	ifaces, ok := sys["interface"].([]interface{})
	if !ok || len(ifaces) != 1 {
		t.Fatalf("content=nonconfig interface = %v", sys["interface"])
	}
	ie := ifaces[0].(map[string]interface{})
	if ie["oper-status"] != "up" {
		t.Fatalf("content=nonconfig interface entry = %v", ie)
	}
	if _, ok := ie["name"]; ok {
		t.Fatalf("content=nonconfig leaked config key name: %v", ie)
	}

	// Config-true container with no state descendants -> 404.
	rec = env.get(t, "/restconf/data/example-system:system/settings?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	rec = env.get(t, "/restconf/data/example-system:system/settings/domain?content=nonconfig")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.get(t, "/restconf/data/example-system:system/hostname?content=nonconfig")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.get(t, "/restconf/data/example-system:user?content=nonconfig")
	expectStatus(t, rec, http.StatusNotFound)

	// Root is always 200.
	rec = env.get(t, "/restconf/data?content=config")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if _, ok := m["ietf-yang-library:yang-library"]; ok {
		t.Fatalf("content=config root leaked state: %v", m)
	}
	if _, ok := m["example-system:system"]; !ok {
		t.Fatalf("content=config root missing config: %v", m)
	}
	rec = env.get(t, "/restconf/data?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if _, ok := m["example-system:system"]; !ok {
		t.Fatalf("content=nonconfig root missing system state wrapper: %v", m)
	}
	if _, ok := m["example-system:user"]; ok {
		t.Fatalf("content=nonconfig root leaked user config: %v", m)
	}
	if _, ok := m["ietf-yang-library:yang-library"]; !ok {
		t.Fatalf("content=nonconfig root missing yang-library: %v", m)
	}

	// Without a StateProvider, content=nonconfig has no data beyond root.
	noState := newTestEnv(t, envOpts{noState: true})
	rec = noState.get(t, "/restconf/data?content=nonconfig")
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != "{}" {
		t.Fatalf("no-state nonconfig root = %s", rec.Body.String())
	}
	rec = noState.get(t, "/restconf/data/example-system:system?content=nonconfig")
	expectStatus(t, rec, http.StatusNotFound)
}

func TestGetDepth(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	rec := env.get(t, "/restconf/data/example-system:system?depth=1")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	sys := m["example-system:system"].(map[string]interface{})
	if sys["hostname"] != "router1" {
		t.Fatalf("depth=1 lost direct child hostname: %v", sys)
	}
	settings, ok := sys["settings"].(map[string]interface{})
	if !ok || len(settings) != 0 {
		t.Fatalf("depth=1 settings shell = %v", sys["settings"])
	}
	ifaces := sys["interface"].([]interface{})
	if len(ifaces) != 2 {
		t.Fatalf("depth=1 interface entries = %v", ifaces)
	}
	for _, ie := range ifaces {
		em := ie.(map[string]interface{})
		if _, ok := em["name"]; !ok {
			t.Fatalf("depth=1 entry missing key: %v", em)
		}
		for k := range em {
			if k != "name" {
				t.Fatalf("depth=1 entry has non-key field %q: %v", k, em)
			}
		}
	}

	// depth=2 on root: top-level nodes include their direct children as
	// shells/values; nested containers remain empty shells.
	rec = env.get(t, "/restconf/data?depth=2")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	rootSys := m["example-system:system"].(map[string]interface{})
	if rootSys["hostname"] != "router1" {
		t.Fatalf("root depth=2 system = %v", rootSys)
	}
	if settings, ok := rootSys["settings"].(map[string]interface{}); !ok || len(settings) != 0 {
		t.Fatalf("root depth=2 settings shell = %v", rootSys["settings"])
	}
	// Top-level list entries include their leaf fields at depth=2.
	roleSeen := false
	for _, u := range m["example-system:user"].([]interface{}) {
		if u.(map[string]interface{})["role"] == "admin" {
			roleSeen = true
		}
	}
	if !roleSeen {
		t.Fatalf("root depth=2 missing user role: %v", m["example-system:user"])
	}
	// The nested interface list is at depth=2, so entries keep keys only.
	for _, ie := range rootSys["interface"].([]interface{}) {
		em := ie.(map[string]interface{})
		if _, ok := em["name"]; !ok {
			t.Fatalf("root depth=2 interface entry missing key: %v", em)
		}
		if _, ok := em["admin-state"]; ok {
			t.Fatalf("root depth=2 interface entry leaked admin-state: %v", em)
		}
	}

	// depth=3 on root opens nested containers and list entry children.
	rec = env.get(t, "/restconf/data?depth=3")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	rootSys = m["example-system:system"].(map[string]interface{})
	if rootSys["settings"].(map[string]interface{})["domain"] != "example.com" {
		t.Fatalf("root depth=3 settings = %v", rootSys["settings"])
	}
	firstIface := rootSys["interface"].([]interface{})[0].(map[string]interface{})
	if firstIface["admin-state"] != "up" {
		t.Fatalf("root depth=3 interface entry = %v", firstIface)
	}

	// depth on a single list entry target.
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth0?depth=1")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr := m["example-system:interface"].([]interface{})
	if len(arr) != 1 {
		t.Fatalf("depth list entry = %s", rec.Body.String())
	}
	if arr[0].(map[string]interface{})["name"] != "eth0" {
		t.Fatalf("depth list entry content = %v", arr[0])
	}
}

func TestGetFields(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	rec := env.get(t, "/restconf/data/example-system:system?fields=hostname")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	sys := m["example-system:system"].(map[string]interface{})
	if len(sys) != 1 || sys["hostname"] != "router1" {
		t.Fatalf("fields=hostname = %v", sys)
	}

	rec = env.get(t, "/restconf/data/example-system:system?fields=hostname,settings(domain)")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	if len(sys) != 2 || sys["hostname"] != "router1" {
		t.Fatalf("fields hostname,settings(domain) = %v", sys)
	}
	set := sys["settings"].(map[string]interface{})
	if len(set) != 1 || set["domain"] != "example.com" {
		t.Fatalf("fields nested settings = %v", set)
	}

	// Selecting a list with subfields preserves keys.
	rec = env.get(t, "/restconf/data/example-system:system?fields=interface(admin-state)")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	ifaces := sys["interface"].([]interface{})
	if len(ifaces) != 2 {
		t.Fatalf("fields interface entries = %v", ifaces)
	}
	for _, x := range ifaces {
		em := x.(map[string]interface{})
		if _, ok := em["name"]; !ok {
			t.Fatalf("fields subfield dropped list key: %v", em)
		}
		if _, ok := em["admin-state"]; !ok {
			t.Fatalf("fields subfield dropped admin-state: %v", em)
		}
		if _, ok := em["mtu"]; ok {
			t.Fatalf("fields subfield leaked mtu: %v", em)
		}
		if _, ok := em["oper-status"]; ok {
			t.Fatalf("fields subfield leaked oper-status: %v", em)
		}
	}

	// Selecting a list with no subfields returns the full entries.
	rec = env.get(t, "/restconf/data/example-system:system?fields=interface")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	first := sys["interface"].([]interface{})[0].(map[string]interface{})
	if first["mtu"] == nil || first["oper-status"] != "up" {
		t.Fatalf("fields=interface full entry = %v", first)
	}

	// Qualified field names and prefix resolution.
	rec = env.get(t, "/restconf/data/example-system:system?fields=example-system:hostname")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if len(m["example-system:system"].(map[string]interface{})) != 1 {
		t.Fatalf("qualified fields = %s", rec.Body.String())
	}
	rec = env.get(t, "/restconf/data/example-system:system?fields=exsys:hostname")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:system"].(map[string]interface{})["hostname"] != "router1" {
		t.Fatalf("prefix fields = %s", rec.Body.String())
	}

	// Fields apply to entries of a list collection target.
	rec = env.get(t, "/restconf/data/example-system:user?fields=role")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	users := m["example-system:user"].([]interface{})
	if len(users) != 1 {
		t.Fatalf("user fields = %s", rec.Body.String())
	}
	um := users[0].(map[string]interface{})
	if len(um) != 2 || um["name"] != "alice" || um["role"] != "admin" {
		t.Fatalf("user entry fields = %v", um)
	}

	// Unknown field yields an empty container wrapper.
	rec = env.get(t, "/restconf/data/example-system:system?fields=nope")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if len(m["example-system:system"].(map[string]interface{})) != 0 {
		t.Fatalf("unknown field = %s", rec.Body.String())
	}
}

func TestFieldsParser(t *testing.T) {
	f, err := parseFields("a,b(c,d(e,f)),g")
	if err != nil {
		t.Fatalf("parseFields: %v", err)
	}
	if len(f) != 3 || f[0].name != "a" || f[1].name != "b" || !f[1].hasChildren || f[2].name != "g" {
		t.Fatalf("parsed = %+v", f)
	}
	if len(f[1].children) != 2 || f[1].children[1].name != "d" || f[1].children[1].children[0].name != "e" {
		t.Fatalf("nested = %+v", f[1].children)
	}
	if _, err := parseFields(`mod:node(a\,b)`); err != nil {
		t.Fatalf("escaped fields: %v", err)
	}
	for _, bad := range []string{"", "a(", "a()", "a,", "(a)", "a)b", "a,,b", "mod:", ":x"} {
		if _, err := parseFields(bad); err == nil {
			t.Fatalf("parseFields(%q) should fail", bad)
		}
	}
}

func TestGetFilterXPath(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// Absolute path with list predicate selects one entry and its wrapper.
	rec := env.get(t, "/restconf/data/example-system:system?filter="+
		"/example-system:system/example-system:interface[example-system:name='eth0']")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	sys := m["example-system:system"].(map[string]interface{})
	if _, ok := sys["hostname"]; ok {
		t.Fatalf("filter leaked hostname: %v", sys)
	}
	ifaces := sys["interface"].([]interface{})
	if len(ifaces) != 1 {
		t.Fatalf("filter interfaces = %v", ifaces)
	}
	em := ifaces[0].(map[string]interface{})
	if em["name"] != "eth0" || em["admin-state"] != "up" || em["oper-status"] != "up" {
		t.Fatalf("filtered eth0 entry = %v", em)
	}

	// Relative path with predicate.
	rec = env.get(t, "/restconf/data/example-system:system?filter=interface[name='eth1']")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	ifaces = sys["interface"].([]interface{})
	if len(ifaces) != 1 || ifaces[0].(map[string]interface{})["name"] != "eth1" {
		t.Fatalf("relative filter = %s", rec.Body.String())
	}

	// YANG prefix instead of module name.
	rec = env.get(t, "/restconf/data/example-system:system?filter="+
		"/exsys:system/exsys:interface[exsys:name='eth0']")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	ifaces = sys["interface"].([]interface{})
	if len(ifaces) != 1 || ifaces[0].(map[string]interface{})["name"] != "eth0" {
		t.Fatalf("prefix filter = %s", rec.Body.String())
	}

	// Multiple predicates.
	rec = env.get(t, "/restconf/data/example-system:system?filter=interface[name='eth0'][admin-state='up']")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	ifaces = m["example-system:system"].(map[string]interface{})["interface"].([]interface{})
	if len(ifaces) != 1 {
		t.Fatalf("multi-predicate filter = %s", rec.Body.String())
	}

	// and / contains / not / != / or.
	cases := []struct {
		filter string
		want   []string
	}{
		{"interface[admin-state='up' and contains(name,'eth')]", []string{"eth0"}},
		{"interface[name='eth0' or name='eth1']", []string{"eth0", "eth1"}},
		{"interface[not(admin-state='up')]", []string{"eth1"}},
		{"interface[admin-state!='up']", []string{"eth1"}},
		{"interface[contains(name,'1')]", []string{"eth1"}},
		{"interface[mtu=1500]", []string{"eth0"}},
	}
	for _, tc := range cases {
		rec = env.get(t, "/restconf/data/example-system:system?filter="+strings.ReplaceAll(tc.filter, " ", "%20"))
		expectStatus(t, rec, http.StatusOK)
		m = decodeJSONMap(t, rec.Body.Bytes())
		arr, _ := m["example-system:system"].(map[string]interface{})["interface"].([]interface{})
		var got []string
		for _, x := range arr {
			got = append(got, x.(map[string]interface{})["name"].(string))
		}
		if len(got) != len(tc.want) {
			t.Fatalf("filter %q got %v want %v", tc.filter, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("filter %q got %v want %v", tc.filter, got, tc.want)
			}
		}
	}

	// Selecting a single leaf path.
	rec = env.get(t, "/restconf/data/example-system:system?filter=/example-system:system/example-system:hostname")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	if len(sys) != 1 || sys["hostname"] != "router1" {
		t.Fatalf("leaf filter = %s", rec.Body.String())
	}

	// Boolean expression true returns target content; false returns empty.
	rec = env.get(t, "/restconf/data/example-system:system?filter=hostname='router1'")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:system"].(map[string]interface{})["hostname"] != "router1" {
		t.Fatalf("boolean true filter = %s", rec.Body.String())
	}
	rec = env.get(t, "/restconf/data/example-system:system?filter=hostname='nope'")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if len(m["example-system:system"].(map[string]interface{})) != 0 {
		t.Fatalf("boolean false filter = %s", rec.Body.String())
	}

	// Filter on a list collection target.
	rec = env.get(t, "/restconf/data/example-system:system/interface?filter=name='eth1'")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr := m["example-system:interface"].([]interface{})
	if len(arr) != 1 || arr[0].(map[string]interface{})["name"] != "eth1" {
		t.Fatalf("list target filter = %s", rec.Body.String())
	}
	rec = env.get(t, "/restconf/data/example-system:user?filter=name='nobody'")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if arr, ok := m["example-system:user"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("empty list filter = %s", rec.Body.String())
	}

	// Combined filter + fields + depth + content=config.
	rec = env.get(t, "/restconf/data/example-system:system?content=config&filter=interface[name='eth0']&fields=interface(admin-state)")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	em = m["example-system:system"].(map[string]interface{})["interface"].([]interface{})[0].(map[string]interface{})
	if em["name"] != "eth0" || em["admin-state"] != "up" || em["mtu"] != nil || em["oper-status"] != nil {
		t.Fatalf("combined filter/fields = %v", em)
	}
}

func TestGetListCollectionEmptyRepresentations(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	// Create a user list node with zero entries directly in the store snapshot.
	env.store.mu.Lock()
	userDef := env.schema.DataIndex[qn("example-system", "user")]
	fixture := env.store.trees[model.Running]
	tree := fixture.Clone()
	empty := model.NewList(userDef.QName)
	empty.Def = userDef
	tree.Root.Children[userDef.QName] = empty
	env.store.trees[model.Running] = tree
	env.store.mu.Unlock()

	rec := env.get(t, "/restconf/data/example-system:user")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	if arr, ok := m["example-system:user"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("empty list JSON = %s", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data/example-system:user", MediaTypeXML)
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("empty list XML error = %+v", ed)
	}

	// Empty leaf-list node: JSON [] 200, XML 404.
	sysDef := env.schema.DataIndex[qn("example-system", "system")]
	dnsDef := sysDef.Child(qn("example-system", "dns-server"))
	env.store.mu.Lock()
	tree = env.store.trees[model.Running].Clone()
	sysNode := tree.Root.Children[sysDef.QName]
	emptyLL := model.NewLeafList(dnsDef.QName)
	emptyLL.Def = dnsDef
	sysNode.Children[dnsDef.QName] = emptyLL
	env.store.trees[model.Running] = tree
	env.store.mu.Unlock()

	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	expectStatus(t, rec, http.StatusOK)
	m = decodeJSONMap(t, rec.Body.Bytes())
	if arr, ok := m["example-system:dns-server"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("empty leaf-list JSON = %s", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data/example-system:system/dns-server", MediaTypeXML)
	expectStatus(t, rec, http.StatusNotFound)
}

func TestGetJSONNumbersAndBooleans(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/data/example-system:system")
	expectStatus(t, rec, http.StatusOK)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Ensure mtu is emitted as a JSON number and serial as a JSON string.
	body := rec.Body.String()
	if !strings.Contains(body, `"mtu":1500`) {
		t.Fatalf("mtu not a JSON number: %s", body)
	}
	if !strings.Contains(body, `"serial":"9007199254740993"`) {
		t.Fatalf("serial not a JSON string: %s", body)
	}
	if !strings.Contains(body, `"enabled":true`) {
		t.Fatalf("enabled not JSON bool: %s", body)
	}
}
