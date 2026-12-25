package restconf

import (
	"net/http"
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func TestPostCreate(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// POST to a container creates a child list entry.
	body := `{"example-system:interface":[{"name":"eth2","admin-state":"up","mtu":1400}]}`
	rec := env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system", body)
	expectStatus(t, rec, http.StatusCreated)
	const wantLoc = "http://example.com/restconf/data/example-system:system/example-system:interface=eth2"
	if loc := rec.Header().Get("Location"); loc != wantLoc {
		t.Fatalf("Location = %q, want %q", loc, wantLoc)
	}
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth2")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	ent := m["example-system:interface"].([]interface{})[0].(map[string]interface{})
	if ent["name"] != "eth2" || jsonNumber(ent["mtu"]) != 1400 || ent["admin-state"] != "up" {
		t.Fatalf("created eth2 = %v", ent)
	}

	// Duplicate POST -> 409 resource-denied (RFC 8040 §4.4.1).
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system", body)
	expectStatus(t, rec, http.StatusConflict)
	ed := parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagResourceDenied) {
		t.Fatalf("duplicate POST error = %+v", ed)
	}

	// POST to list collection target.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:user",
		`{"example-system:user":[{"name":"bob","role":"user"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:user=bob") {
		t.Fatalf("user Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:user=bob")
	expectStatus(t, rec, http.StatusOK)

	// POST to datastore root creates a top-level resource.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data",
		`{"example-system:vlan":[{"id":20,"name":"vlan20"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:vlan=20") {
		t.Fatalf("vlan Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:vlan=20")
	expectStatus(t, rec, http.StatusOK)

	// POST leaf-list value.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system/dns-server",
		`{"example-system:dns-server":["9.9.9.9"]}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:system/example-system:dns-server=9.9.9.9") {
		t.Fatalf("dns Location = %q", loc)
	}
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system/dns-server",
		`{"example-system:dns-server":["9.9.9.9"]}`)
	expectStatus(t, rec, http.StatusConflict)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagResourceDenied) {
		t.Fatalf("duplicate leaf-list POST = %+v", ed)
	}

	// POST a top-level leaf at the datastore root.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data", `{"example-system:banner":"hello"}`)
	expectStatus(t, rec, http.StatusCreated)
	rec = env.get(t, "/restconf/data/example-system:banner")
	expectStatus(t, rec, http.StatusOK)
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:banner"] != "hello" {
		t.Fatalf("banner = %s", rec.Body.String())
	}
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data", `{"example-system:banner":"again"}`)
	expectStatus(t, rec, http.StatusConflict)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagResourceDenied) {
		t.Fatalf("duplicate leaf POST = %+v", ed)
	}

	// POST XML body (nested child).
	xmlBody := `<interface xmlns="urn:example:yang:example-system"><name>eth3</name><admin-state>up</admin-state></interface>`
	rec = env.sendXML(t, http.MethodPost, "/restconf/data/example-system:system", xmlBody)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/example-system:interface=eth3") {
		t.Fatalf("XML POST Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth3")
	expectStatus(t, rec, http.StatusOK)

	// POST XML body to list collection target.
	rec = env.sendXML(t, http.MethodPost, "/restconf/data/example-system:system/interface",
		`<interface xmlns="urn:example:yang:example-system"><name>eth4</name></interface>`)
	expectStatus(t, rec, http.StatusCreated)
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth4")
	expectStatus(t, rec, http.StatusOK)

	// POST body shape errors.
	for _, tc := range []struct {
		body string
		tag  model.ErrorTag
	}{
		{`{"example-system:interface":[{"name":"a"},{"name":"b"}]}`, model.TagInvalidValue},
		{`{"example-system:interface":[{}]}`, model.TagMissingElement},
		{`{"example-system:vlan":[{"id":30,"name":"x"}]}`, model.TagBadElement}, // not a child of system
		{`{}`, model.TagMalformedMessage},
	} {
		rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system", tc.body)
		expectStatus(t, rec, http.StatusBadRequest)
		if ed := parseErrorDoc(t, rec); ed.Tag != string(tc.tag) && !(tc.body == `{}` && ed.Tag == string(model.TagBadElement)) {
			t.Fatalf("POST %s error = %+v, want %s", tc.body, ed, tc.tag)
		}
	}

	// POST unknown top-level resource at root.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data", `{"example-system:nope":{}}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagUnknownElement) {
		t.Fatalf("unknown root POST = %+v", ed)
	}

	// POST to a leaf resource target is not supported.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system/hostname",
		`{"example-system:hostname":"x"}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("POST leaf error = %+v", ed)
	}
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system/dns-server=8.8.8.8",
		`{"example-system:dns-server":["8.8.8.8"]}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)

	// Empty body -> 400 malformed-message.
	rec = env.request(t, http.MethodPost, "/restconf/data/example-system:system", reqOpts{contentType: MediaTypeJSON})
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagMalformedMessage) {
		t.Fatalf("empty POST error = %+v", ed)
	}

	// POST to a container that does not exist -> 404 data-missing.
	empty := newTestEnv(t, envOpts{emptyRunning: true})
	rec = empty.sendJSON(t, http.MethodPost, "/restconf/data/example-system:system",
		`{"example-system:interface":[{"name":"eth0"}]}`)
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("missing container POST = %+v", ed)
	}
	// But POST to an absent list collection can create the first entry.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/data/example-system:user",
		`{"example-system:user":[{"name":"carol","role":"ops"}]}`)
	expectStatus(t, rec, http.StatusCreated)
}

func TestPutCreateReplace(t *testing.T) {
	// Empty datastore: create resources with PUT -> 201.
	empty := newTestEnv(t, envOpts{emptyRunning: true, noState: true})
	rec := empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system",
		`{"example-system:system":{"hostname":"routerA","enabled":true,"settings":{"domain":"a.example"}}}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:system") {
		t.Fatalf("PUT create Location = %q", loc)
	}
	rec = empty.get(t, "/restconf/data/example-system:system?content=config")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	sys := m["example-system:system"].(map[string]interface{})
	if sys["hostname"] != "routerA" || sys["enabled"] != true {
		t.Fatalf("PUT created system = %v", sys)
	}
	if sys["settings"].(map[string]interface{})["domain"] != "a.example" {
		t.Fatalf("PUT created settings = %v", sys["settings"])
	}

	// Replace existing container -> 204 and unspecified children removed.
	rec = empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system",
		`{"example-system:system":{"hostname":"routerB"}}`)
	expectStatus(t, rec, http.StatusNoContent)
	if rec.Header().Get("Location") != "" {
		t.Fatalf("204 PUT should not set Location")
	}
	rec = empty.get(t, "/restconf/data/example-system:system?content=config")
	m = decodeJSONMap(t, rec.Body.Bytes())
	sys = m["example-system:system"].(map[string]interface{})
	if len(sys) != 1 || sys["hostname"] != "routerB" {
		t.Fatalf("PUT replaced system = %v", sys)
	}

	// New leaf -> 201; replace -> 204.
	rec = empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:banner",
		`{"example-system:banner":"hello"}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:banner") {
		t.Fatalf("banner Location = %q", loc)
	}
	rec = empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:banner",
		`{"example-system:banner":"bye"}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = empty.get(t, "/restconf/data/example-system:banner")
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:banner"] != "bye" {
		t.Fatalf("banner after PUT = %s", rec.Body.String())
	}

	// List collection creation on an absent list -> 201.
	rec = empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:user",
		`{"example-system:user":[{"name":"u1","role":"admin"},{"name":"u2","role":"user"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	rec = empty.get(t, "/restconf/data/example-system:user")
	m = decodeJSONMap(t, rec.Body.Bytes())
	if len(m["example-system:user"].([]interface{})) != 2 {
		t.Fatalf("PUT list collection = %s", rec.Body.String())
	}
	// Replace list collection -> 204.
	rec = empty.sendJSON(t, http.MethodPut, "/restconf/data/example-system:user",
		`{"example-system:user":[{"name":"u3","role":"ops"}]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = empty.get(t, "/restconf/data/example-system:user")
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr := m["example-system:user"].([]interface{})
	if len(arr) != 1 || arr[0].(map[string]interface{})["name"] != "u3" {
		t.Fatalf("PUT list replace = %s", rec.Body.String())
	}

	env := newTestEnv(t, envOpts{})

	// PUT list entry: create -> 201, replace -> 204; unspecified leaves are
	// removed on replace.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface=eth2",
		`{"example-system:interface":[{"name":"eth2","admin-state":"up","mtu":1400}]}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/example-system:interface=eth2") {
		t.Fatalf("interface Location = %q", loc)
	}
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface=eth2",
		`{"example-system:interface":[{"name":"eth2","mtu":1500}]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth2?content=config")
	m = decodeJSONMap(t, rec.Body.Bytes())
	ent := m["example-system:interface"].([]interface{})[0].(map[string]interface{})
	if ent["name"] != "eth2" || jsonNumber(ent["mtu"]) != 1500 {
		t.Fatalf("PUT replaced entry = %v", ent)
	}
	if _, ok := ent["admin-state"]; ok {
		t.Fatalf("PUT replace kept admin-state: %v", ent)
	}

	// URL/body key mismatch -> 400 invalid-value with key error path.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface=eth2",
		`{"example-system:interface":[{"name":"eth9"}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	ed := parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagInvalidValue) || !strings.HasSuffix(ed.Path, "/example-system:name") {
		t.Fatalf("key mismatch error = %+v", ed)
	}

	// Body array with two entries for a list entry target -> 400.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface=eth2",
		`{"example-system:interface":[{"name":"eth2"},{"name":"eth9"}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("multi-entry PUT error = %+v", ed)
	}

	// PUT list collection: JSON array replaces all entries.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface",
		`{"example-system:interface":[{"name":"eth9","admin-state":"up"},{"name":"eth10","admin-state":"down"}]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/interface?content=config")
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr = m["example-system:interface"].([]interface{})
	if len(arr) != 2 || arr[0].(map[string]interface{})["name"] != "eth9" || arr[1].(map[string]interface{})["name"] != "eth10" {
		t.Fatalf("PUT list collection replace = %v", arr)
	}
	// Original entries are gone in config; content=all adds state eth0 back.
	rec = env.get(t, "/restconf/data/example-system:system/interface?content=config")
	for _, x := range decodeJSONMap(t, rec.Body.Bytes())["example-system:interface"].([]interface{}) {
		if x.(map[string]interface{})["name"] == "eth0" {
			t.Fatalf("old eth0 survived PUT list replace")
		}
	}

	// PUT list collection with XML single root.
	rec = env.sendXML(t, http.MethodPut, "/restconf/data/example-system:vlan",
		`<vlan xmlns="urn:example:yang:example-system"><id>30</id><name>vlan30</name></vlan>`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:vlan")
	m = decodeJSONMap(t, rec.Body.Bytes())
	arr = m["example-system:vlan"].([]interface{})
	if len(arr) != 1 || jsonNumber(arr[0].(map[string]interface{})["id"]) != 30 {
		t.Fatalf("PUT XML list = %s", rec.Body.String())
	}

	// Leaf-list collection replace.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/dns-server",
		`{"example-system:dns-server":["2.2.2.2","3.3.3.3"]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	m = decodeJSONMap(t, rec.Body.Bytes())
	dns := m["example-system:dns-server"].([]interface{})
	if len(dns) != 2 || dns[0] != "2.2.2.2" || dns[1] != "3.3.3.3" {
		t.Fatalf("PUT leaf-list = %v", dns)
	}

	// PUT single leaf-list value: existing -> 204, new -> 201, mismatch -> 400.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/dns-server=2.2.2.2",
		`{"example-system:dns-server":["2.2.2.2"]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/dns-server=4.4.4.4",
		`{"example-system:dns-server":["4.4.4.4"]}`)
	expectStatus(t, rec, http.StatusCreated)
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	m = decodeJSONMap(t, rec.Body.Bytes())
	dns = m["example-system:dns-server"].([]interface{})
	if len(dns) != 3 {
		t.Fatalf("leaf-list after value PUT = %v", dns)
	}
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/dns-server=2.2.2.2",
		`{"example-system:dns-server":["9.9.9.9"]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("leaf-list mismatch = %+v", ed)
	}

	// PUT datastore root JSON replaces everything (204; root always exists).
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data",
		`{"example-system:banner":"rootbanner","example-system:system":{"hostname":"root"}}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data?content=config")
	m = decodeJSONMap(t, rec.Body.Bytes())
	if _, ok := m["example-system:user"]; ok {
		t.Fatalf("root PUT kept user: %v", m)
	}
	if m["example-system:banner"] != "rootbanner" {
		t.Fatalf("root PUT missing banner: %v", m)
	}
	if m["example-system:system"].(map[string]interface{})["hostname"] != "root" {
		t.Fatalf("root PUT system = %v", m["example-system:system"])
	}

	// PUT datastore root XML with <data> envelope.
	rec = env.sendXML(t, http.MethodPut, "/restconf/data",
		`<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><banner xmlns="urn:example:yang:example-system">xmlbanner</banner></data>`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data?content=config")
	m = decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:banner"] != "xmlbanner" {
		t.Fatalf("root XML PUT = %v", m)
	}
	if _, ok := m["example-system:system"]; ok {
		t.Fatalf("root XML PUT kept system: %v", m)
	}

	// Wrong body resource QName -> 400 bad-element.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:banner",
		`{"example-system:hostname":"x"}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagBadElement) {
		t.Fatalf("PUT QName mismatch = %+v", ed)
	}

	// PUT to config false target -> 403 access-denied.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/ietf-yang-library:yang-library",
		`{"ietf-yang-library:yang-library":{"module-set-id":"x"}}`)
	expectStatus(t, rec, http.StatusForbidden)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagAccessDenied) {
		t.Fatalf("PUT state error = %+v", ed)
	}

	// PUT with invalid value type -> 400 invalid-value.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/interface=ethX",
		`{"example-system:interface":[{"name":"ethX","mtu":true}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("PUT invalid value = %+v", ed)
	}

	// PUT empty body -> 400 malformed-message.
	rec = env.request(t, http.MethodPut, "/restconf/data/example-system:banner", reqOpts{contentType: MediaTypeJSON})
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagMalformedMessage) {
		t.Fatalf("PUT empty body = %+v", ed)
	}
}

func TestPatchMerge(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// PATCH container merges children.
	rec := env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system",
		`{"example-system:system":{"hostname":"patched"}}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system?content=config")
	sys := decodeJSONMap(t, rec.Body.Bytes())["example-system:system"].(map[string]interface{})
	if sys["hostname"] != "patched" {
		t.Fatalf("PATCH hostname = %v", sys)
	}
	if sys["enabled"] != true || sys["settings"].(map[string]interface{})["domain"] != "example.com" {
		t.Fatalf("PATCH container dropped fields: %v", sys)
	}
	if len(sys["interface"].([]interface{})) != 2 {
		t.Fatalf("PATCH container dropped interface list: %v", sys["interface"])
	}

	// PATCH leaf.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/hostname",
		`{"example-system:hostname":"leafpatch"}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/hostname")
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:hostname"] != "leafpatch" {
		t.Fatalf("PATCH leaf = %s", rec.Body.String())
	}

	// PATCH list entry merges unmentioned fields.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/interface=eth0",
		`{"example-system:interface":[{"name":"eth0","mtu":1600}]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth0?content=config")
	ent := decodeJSONMap(t, rec.Body.Bytes())["example-system:interface"].([]interface{})[0].(map[string]interface{})
	if jsonNumber(ent["mtu"]) != 1600 || ent["admin-state"] != "up" || ent["name"] != "eth0" {
		t.Fatalf("PATCH list entry = %v", ent)
	}

	// PATCH list entry key mismatch.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/interface=eth0",
		`{"example-system:interface":[{"name":"eth9","mtu":1}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("PATCH key mismatch = %+v", ed)
	}

	// PATCH list collection merges entries by key, adds new ones, keeps the rest.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/interface",
		`{"example-system:interface":[{"name":"eth0","mtu":1111},{"name":"eth2","admin-state":"up"}]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/interface?content=config")
	arr := decodeJSONMap(t, rec.Body.Bytes())["example-system:interface"].([]interface{})
	if len(arr) != 3 {
		t.Fatalf("PATCH list collection entries = %d", len(arr))
	}
	byName := map[string]map[string]interface{}{}
	for _, x := range arr {
		em := x.(map[string]interface{})
		byName[em["name"].(string)] = em
	}
	if jsonNumber(byName["eth0"]["mtu"]) != 1111 || byName["eth0"]["admin-state"] != "up" {
		t.Fatalf("PATCH merged eth0 = %v", byName["eth0"])
	}
	if byName["eth1"]["admin-state"] != "down" {
		t.Fatalf("PATCH dropped eth1 fields = %v", byName["eth1"])
	}
	if byName["eth2"]["admin-state"] != "up" {
		t.Fatalf("PATCH added eth2 = %v", byName["eth2"])
	}

	// PATCH list collection XML single entry.
	rec = env.sendXML(t, http.MethodPatch, "/restconf/data/example-system:user",
		`<user xmlns="urn:example:yang:example-system"><name>dave</name><role>guest</role></user>`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:user=dave")
	expectStatus(t, rec, http.StatusOK)

	// PATCH leaf-list collection adds missing values, keeps existing.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/dns-server",
		`{"example-system:dns-server":["5.5.5.5","8.8.8.8"]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	dns := decodeJSONMap(t, rec.Body.Bytes())["example-system:dns-server"].([]interface{})
	if len(dns) != 3 {
		t.Fatalf("PATCH leaf-list = %v", dns)
	}

	// PATCH single leaf-list value.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/dns-server=8.8.8.8",
		`{"example-system:dns-server":["8.8.8.8"]}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/dns-server=9.9.9.9",
		`{"example-system:dns-server":["9.9.9.9"]}`)
	expectStatus(t, rec, http.StatusNotFound)

	// PATCH root merges top-level nodes and preserves unmentioned ones.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data",
		`{"example-system:system":{"hostname":"rp"}}`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data?content=config")
	m := decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:system"].(map[string]interface{})["hostname"] != "rp" {
		t.Fatalf("PATCH root hostname = %v", m["example-system:system"])
	}
	if m["example-system:system"].(map[string]interface{})["enabled"] != true {
		t.Fatalf("PATCH root dropped system fields: %v", m["example-system:system"])
	}
	if _, ok := m["example-system:user"]; !ok {
		t.Fatalf("PATCH root dropped user: %v", m)
	}
	if _, ok := m["example-system:vlan"]; !ok {
		t.Fatalf("PATCH root dropped vlan: %v", m)
	}

	// PATCH root XML <data> envelope.
	rec = env.sendXML(t, http.MethodPatch, "/restconf/data",
		`<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><system xmlns="urn:example:yang:example-system"><hostname>rx</hostname></system></data>`)
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/hostname")
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:hostname"] != "rx" {
		t.Fatalf("PATCH root XML = %s", rec.Body.String())
	}

	// PATCH empty root object is a no-op 204.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data", `{}`)
	expectStatus(t, rec, http.StatusNoContent)

	// PATCH absent target -> 404 data-missing.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/interface=nope",
		`{"example-system:interface":[{"name":"nope"}]}`)
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("PATCH absent = %+v", ed)
	}
	empty := newTestEnv(t, envOpts{emptyRunning: true})
	rec = empty.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:user",
		`{"example-system:user":[{"name":"u1"}]}`)
	expectStatus(t, rec, http.StatusNotFound)

	// PATCH config false target -> 403.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/ietf-yang-library:yang-library/module-set-id",
		`{"ietf-yang-library:module-set-id":"x"}`)
	expectStatus(t, rec, http.StatusForbidden)

	// PATCH invalid value type -> 400.
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data/example-system:system/interface=eth0",
		`{"example-system:interface":[{"name":"eth0","mtu":true}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("PATCH invalid value = %+v", ed)
	}

	// PATCH atomicity: a later top-level edit fails and nothing is published.
	before := env.get(t, "/restconf/data/example-system:system/hostname")
	_ = before
	rec = env.sendJSON(t, http.MethodPatch, "/restconf/data",
		`{"example-system:system":{"hostname":"should-not-stick"},"example-system:user":[{"role":"broken"}]}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagMissingElement) {
		t.Fatalf("PATCH atomic error = %+v", ed)
	}
	rec = env.get(t, "/restconf/data/example-system:system/hostname")
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:hostname"] != "rx" {
		t.Fatalf("failed PATCH partially applied: %s", rec.Body.String())
	}
}

func TestDelete(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// DELETE leaf.
	rec := env.request(t, http.MethodDelete, "/restconf/data/example-system:system/hostname", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/hostname")
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE absent leaf -> 404 data-missing.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/hostname", reqOpts{})
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("DELETE absent = %+v", ed)
	}

	// DELETE leaf-list value.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/dns-server=8.8.8.8", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	dns := decodeJSONMap(t, rec.Body.Bytes())["example-system:dns-server"].([]interface{})
	if len(dns) != 1 || dns[0] != "1.1.1.1" {
		t.Fatalf("dns after DELETE value = %v", dns)
	}
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/dns-server=8.8.8.8", reqOpts{})
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE whole leaf-list collection.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/dns-server", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/dns-server")
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE list entry; list collection remains present (JSON [] 200, XML 404).
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:user=alice", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:user=alice")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.get(t, "/restconf/data/example-system:user")
	expectStatus(t, rec, http.StatusOK)
	if arr, ok := decodeJSONMap(t, rec.Body.Bytes())["example-system:user"].([]interface{}); !ok || len(arr) != 0 {
		t.Fatalf("empty list after DELETE entry = %s", rec.Body.String())
	}
	rec = env.getAccept(t, "/restconf/data/example-system:user", MediaTypeXML)
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE whole list collection.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:vlan", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:vlan")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:vlan", reqOpts{})
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE container; content=all still exposes merged state descendants.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/settings", reqOpts{})
	expectStatus(t, rec, http.StatusNoContent)
	rec = env.get(t, "/restconf/data/example-system:system/settings?content=config")
	expectStatus(t, rec, http.StatusNotFound)
	rec = env.get(t, "/restconf/data/example-system:system/settings")
	expectStatus(t, rec, http.StatusOK)
	st := decodeJSONMap(t, rec.Body.Bytes())["example-system:settings"].(map[string]interface{})
	if jsonNumber(st["uptime"]) != 42 {
		t.Fatalf("state settings after container DELETE = %v", st)
	}
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:system/settings", reqOpts{})
	expectStatus(t, rec, http.StatusNotFound)

	// DELETE config false path -> 403 access-denied.
	rec = env.request(t, http.MethodDelete, "/restconf/data/ietf-yang-library:yang-library", reqOpts{})
	expectStatus(t, rec, http.StatusForbidden)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagAccessDenied) {
		t.Fatalf("DELETE state = %+v", ed)
	}

	// DELETE unknown path -> 404.
	rec = env.request(t, http.MethodDelete, "/restconf/data/example-system:nope", reqOpts{})
	expectStatus(t, rec, http.StatusNotFound)
}
