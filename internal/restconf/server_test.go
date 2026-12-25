package restconf

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func TestHostMetaAndAuth(t *testing.T) {
	env := newTestEnv(t, envOpts{auth: staticAuth{user: "admin", pass: "secret"}})

	// host-meta is exempt from authentication.
	rec := env.request(t, http.MethodGet, "/.well-known/host-meta", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "application/xrd+xml" {
		t.Fatalf("host-meta Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `rel="restconf"`) || !strings.Contains(rec.Body.String(), `href="/restconf"`) {
		t.Fatalf("host-meta body = %s", rec.Body.String())
	}

	// Data requires Basic credentials.
	rec = env.request(t, http.MethodGet, "/restconf/data", reqOpts{})
	expectStatus(t, rec, http.StatusUnauthorized)
	if got := rec.Header().Get("WWW-Authenticate"); got != `Basic realm="lighty"` {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
	ed := parseErrorDoc(t, rec)
	if ed.Type != string(model.ErrorTypeProtocol) || ed.Tag != string(model.TagAccessDenied) || ed.Message == "" {
		t.Fatalf("401 error doc = %+v", ed)
	}

	// Wrong credentials.
	rec = env.request(t, http.MethodGet, "/restconf/data", reqOpts{authUser: "admin", authPass: "bad"})
	expectStatus(t, rec, http.StatusUnauthorized)

	// Correct credentials.
	rec = env.request(t, http.MethodGet, "/restconf/data", reqOpts{authUser: "admin", authPass: "secret"})
	expectStatus(t, rec, http.StatusOK)

	// OPTIONS under /restconf is protected as well.
	rec = env.request(t, http.MethodOptions, "/restconf/data", reqOpts{})
	expectStatus(t, rec, http.StatusUnauthorized)

	// Version endpoint is protected.
	rec = env.request(t, http.MethodGet, "/restconf/yang-library-version", reqOpts{})
	expectStatus(t, rec, http.StatusUnauthorized)
}

func TestUnauthenticatedMode(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/data")
	expectStatus(t, rec, http.StatusOK)
}

func TestCustomBasePath(t *testing.T) {
	env := newTestEnv(t, envOpts{basePath: "/api/restconf/"})
	if env.srv.BasePath() != "/api/restconf" {
		t.Fatalf("BasePath = %q", env.srv.BasePath())
	}
	rec := env.request(t, http.MethodGet, "/.well-known/host-meta", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `href="/api/restconf"`) {
		t.Fatalf("host-meta body = %s", rec.Body.String())
	}
	rec = env.get(t, "/api/restconf/data/example-system:system/hostname")
	expectStatus(t, rec, http.StatusOK)
	rec = env.get(t, "/restconf/data/example-system:system/hostname")
	expectStatus(t, rec, http.StatusNotFound)
}

func TestYangLibraryVersion(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/yang-library-version")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if rec.Body.String() != "2016-06-21" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	rec = env.request(t, http.MethodOptions, "/restconf/yang-library-version", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if allow := rec.Header().Get("Allow"); allow != "GET, OPTIONS" {
		t.Fatalf("Allow = %q", allow)
	}
	rec = env.request(t, http.MethodPost, "/restconf/yang-library-version", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
}

func TestModulesEndpoint(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/modules")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("Content-Type = %q", ct)
	}
	m := decodeJSONMap(t, rec.Body.Bytes())
	ms, ok := m["ietf-yang-library:modules-state"].(map[string]interface{})
	if !ok {
		t.Fatalf("missing modules-state: %s", rec.Body.String())
	}
	if ms["module-set-id"] != "test-module-set-id" {
		t.Fatalf("module-set-id = %v", ms["module-set-id"])
	}
	mods, ok := ms["module"].([]interface{})
	if !ok || len(mods) != 2 {
		t.Fatalf("module list = %v", ms["module"])
	}
	first := mods[0].(map[string]interface{})
	if first["name"] != "example-system" || first["namespace"] != "urn:example:yang:example-system" ||
		first["revision"] != "2026-12-25" || first["conformance-type"] != "implement" {
		t.Fatalf("module[0] = %v", first)
	}
	feats, ok := first["feature"].([]interface{})
	if !ok || len(feats) != 1 || feats[0] != "advanced" {
		t.Fatalf("features = %v", first["feature"])
	}

	rec = env.getAccept(t, "/restconf/modules", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("XML Content-Type = %q", ct)
	}
	for _, want := range []string{
		`<modules-state xmlns="urn:ietf:params:xml:ns:yang:ietf-yang-library">`,
		"<module-set-id>test-module-set-id</module-set-id>",
		"<name>example-system</name>",
		"<feature>advanced</feature>",
		"<conformance-type>implement</conformance-type>",
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("XML modules response missing %q: %s", want, rec.Body.String())
		}
	}

	rec = env.request(t, http.MethodOptions, "/restconf/modules", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if rec.Header().Get("Allow") != "GET, OPTIONS" {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
	rec = env.request(t, http.MethodDelete, "/restconf/modules", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("error = %+v", ed)
	}
	rec = env.get(t, "/restconf/modules/extra")
	expectStatus(t, rec, http.StatusNotFound)
}

func TestOperationsDirectory(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.get(t, "/restconf/operations")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("Content-Type = %q", ct)
	}
	m := decodeJSONMap(t, rec.Body.Bytes())
	ops, ok := m["ietf-restconf:operations"].(map[string]interface{})
	if !ok {
		t.Fatalf("missing operations: %s", rec.Body.String())
	}
	if _, ok := ops["example-system:reset-interface"]; !ok {
		t.Fatalf("missing reset-interface: %v", ops)
	}
	if _, ok := ops["example-system:noop"]; !ok {
		t.Fatalf("missing noop: %v", ops)
	}

	rec = env.getAccept(t, "/restconf/operations", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	for _, want := range []string{
		`<operations xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">`,
		`<reset-interface xmlns="urn:example:yang:example-system"/>`,
		`<noop xmlns="urn:example:yang:example-system"/>`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("operations XML missing %q: %s", want, rec.Body.String())
		}
	}

	rec = env.request(t, http.MethodOptions, "/restconf/operations", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if rec.Header().Get("Allow") != "GET, OPTIONS" {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
	rec = env.request(t, http.MethodPost, "/restconf/operations", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != "GET, OPTIONS" {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
}

func TestOptionsAndUnknownRoutes(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	rec := env.request(t, http.MethodOptions, "/restconf/data/example-system:system", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if rec.Header().Get("Allow") != dataAllow {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
	rec = env.request(t, http.MethodTrace, "/restconf/data/example-system:system", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != dataAllow {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("error = %+v", ed)
	}

	for _, p := range []string{"/restconf", "/restconf/nope", "/restconf/datax", "/other", "/restconf/streams"} {
		rec = env.get(t, p)
		expectStatus(t, rec, http.StatusNotFound)
		if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
			t.Fatalf("%s error = %+v", p, ed)
		}
	}

	rec = env.request(t, http.MethodPost, "/.well-known/host-meta", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != "GET, OPTIONS" {
		t.Fatalf("host-meta Allow = %q", rec.Header().Get("Allow"))
	}
}

func TestMediaNegotiationAndContentType(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// Default (no Accept) is JSON.
	rec := env.get(t, "/restconf/data/example-system:system/hostname")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("default Content-Type = %q", ct)
	}
	m := decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:hostname"] != "router1" {
		t.Fatalf("hostname body = %s", rec.Body.String())
	}

	// XML Accept.
	rec = env.getAccept(t, "/restconf/data/example-system:system/hostname", MediaTypeXML)
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("XML Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `<hostname xmlns="urn:example:yang:example-system">router1</hostname>`) {
		t.Fatalf("XML hostname body = %s", rec.Body.String())
	}

	// Accept with q values picks the higher q.
	rec = env.getAccept(t, "/restconf/data/example-system:system/hostname",
		"application/yang-data+json;q=0.4, "+MediaTypeXML+";q=0.9")
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("q-value Content-Type = %q", ct)
	}

	// Wildcards default to JSON.
	for _, accept := range []string{"*/*", "application/*", "application/yang-data+*"} {
		rec = env.getAccept(t, "/restconf/data/example-system:system/hostname", accept)
		expectStatus(t, rec, http.StatusOK)
		if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
			t.Fatalf("Accept %q -> %q", accept, ct)
		}
	}

	// Accept explicitly listing XML first wins on equal q.
	rec = env.getAccept(t, "/restconf/data/example-system:system/hostname",
		MediaTypeXML+", "+MediaTypeJSON)
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("ordered Accept -> %q", ct)
	}

	// Unacceptable Accept -> 406 with RFC 8040 error doc.
	rec = env.getAccept(t, "/restconf/data/example-system:system/hostname", "text/html")
	expectStatus(t, rec, http.StatusNotAcceptable)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("406 Content-Type = %q", ct)
	}
	ed := parseErrorDoc(t, rec)
	if ed.Message == "" {
		t.Fatalf("406 error doc = %+v", ed)
	}

	// Error responses honor Accept.
	rec = env.getAccept(t, "/restconf/data/example-system:system/interface=missing", MediaTypeXML)
	expectStatus(t, rec, http.StatusNotFound)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("XML error Content-Type = %q", ct)
	}
	ed = parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagDataMissing) ||
		ed.Path != "/example-system:system/example-system:interface[example-system:name='missing']" ||
		ed.Type != string(model.ErrorTypeApplication) {
		t.Fatalf("XML error doc = %+v body=%s", ed, rec.Body.String())
	}

	// Unsupported or missing Content-Type on writes -> 415.
	for _, tc := range []struct {
		method string
		path   string
		ct     string
	}{
		{http.MethodPost, "/restconf/data", ""},
		{http.MethodPost, "/restconf/data", "application/json"},
		{http.MethodPut, "/restconf/data/example-system:system/hostname", "text/plain"},
		{http.MethodPatch, "/restconf/data/example-system:system/hostname", "application/yang-patch+json"},
	} {
		rec = env.request(t, tc.method, tc.path, reqOpts{body: `{}`, contentType: tc.ct})
		expectStatus(t, rec, http.StatusUnsupportedMediaType)
		if ed := parseErrorDoc(t, rec); ed.Message == "" {
			t.Fatalf("%s %s 415 error doc = %+v", tc.method, tc.path, ed)
		}
	}

	// Content-Type with charset parameter is accepted.
	rec = env.request(t, http.MethodPatch, "/restconf/data/example-system:system/hostname",
		reqOpts{body: `{"example-system:hostname":"router2"}`, contentType: MediaTypeJSON + "; charset=utf-8"})
	expectStatus(t, rec, http.StatusNoContent)
}

func TestErrorMappingAndPaths(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// Unknown schema path -> 404 data-missing with canonical error path.
	rec := env.get(t, "/restconf/data/example-system:nope")
	expectStatus(t, rec, http.StatusNotFound)
	ed := parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagDataMissing) || ed.Path != "/example-system:nope" || ed.Message == "" {
		t.Fatalf("unknown element error = %+v", ed)
	}

	// Missing list entry -> 404 data-missing, canonical path.
	rec = env.get(t, "/restconf/data/example-system:system/interface=eth9")
	expectStatus(t, rec, http.StatusNotFound)
	ed = parseErrorDoc(t, rec)
	if ed.Path != "/example-system:system/example-system:interface[example-system:name='eth9']" {
		t.Fatalf("error path = %q", ed.Path)
	}

	// Top-level path without module -> 400 invalid-value.
	rec = env.get(t, "/restconf/data/system")
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("error = %+v", ed)
	}

	// Invalid list key type -> 400 invalid-value (value.Parse applied to uint32 key).
	rec = env.get(t, "/restconf/data/example-system:vlan=abc")
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("key parse error = %+v", ed)
	}

	// Canonical key parsing: URL key values are normalized through
	// internal/value.Parse (vlan=010 canonicalizes to uint32 10 and matches).
	rec = env.get(t, "/restconf/data/example-system:vlan=10")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	vlanArr, ok := m["example-system:vlan"].([]interface{})
	if !ok || len(vlanArr) != 1 {
		t.Fatalf("vlan entry body = %s", rec.Body.String())
	}
	entry := vlanArr[0].(map[string]interface{})
	if jsonNumber(entry["id"]) != 10 || entry["name"] != "mgmt" {
		t.Fatalf("vlan entry = %v", entry)
	}
	rec = env.get(t, "/restconf/data/example-system:vlan=010")
	expectStatus(t, rec, http.StatusOK)

	// Invalid query parameters -> 400 invalid-value.
	for _, q := range []string{
		"?content=bogus",
		"?depth=0",
		"?depth=x",
		"?with-defaults=bogus",
		"?fields=",
		"?filter=",
		"?filter=" + "%2Fexample-system:system%5B",
	} {
		rec = env.get(t, "/restconf/data/example-system:system"+q)
		expectStatus(t, rec, http.StatusBadRequest)
		if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) && ed.Tag != string(model.TagMalformedMessage) {
			t.Fatalf("query %q error = %+v", q, ed)
		}
	}

	// Valid with-defaults=explicit is accepted.
	rec = env.get(t, "/restconf/data/example-system:system?with-defaults=explicit")
	expectStatus(t, rec, http.StatusOK)

	// Config false write -> 403 access-denied.
	rec = env.sendJSON(t, http.MethodDelete, "/restconf/data/ietf-yang-library:yang-library", "")
	expectStatus(t, rec, http.StatusForbidden)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagAccessDenied) {
		t.Fatalf("access-denied error = %+v", ed)
	}

	// Lock held by another session -> 409 lock-denied with session-id info.
	if err := env.store.Lock("7", model.Running); err != nil {
		t.Fatalf("lock: %v", err)
	}
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/hostname",
		`{"example-system:hostname":"h"}`)
	expectStatus(t, rec, http.StatusConflict)
	ed = parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagLockDenied) || ed.Info["session-id"] != "7" {
		t.Fatalf("lock-denied error = %+v", ed)
	}
	// XML error body carries error-info too.
	rec = env.request(t, http.MethodPut, "/restconf/data/example-system:system/hostname",
		reqOpts{body: `{"example-system:hostname":"h"}`, contentType: MediaTypeJSON, accept: MediaTypeXML})
	expectStatus(t, rec, http.StatusConflict)
	if !strings.Contains(rec.Body.String(), "<session-id>7</session-id>") {
		t.Fatalf("XML lock error body = %s", rec.Body.String())
	}
	env.store.ReleaseSession("7")

	// DELETE root -> 405 operation-not-supported.
	rec = env.request(t, http.MethodDelete, "/restconf/data", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("delete root error = %+v", ed)
	}

	// Body too large -> 413 too-big.
	big := `{"example-system:hostname":"` + strings.Repeat("a", DefaultMaxBodyBytes) + `"}`
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:system/hostname", big)
	expectStatus(t, rec, http.StatusRequestEntityTooLarge)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagTooBig) {
		t.Fatalf("too-big error = %+v", ed)
	}
}

// errorsCodec wraps fakeCodec to verify RESTCONF prefers Codec.EncodeErrors.
type errorsCodec struct {
	*fakeCodec
	payload []byte
	calls   int
}

func (c *errorsCodec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	c.calls++
	return c.payload, nil
}

func TestErrorEncodingUsesCodecWhenAvailable(t *testing.T) {
	schema := buildTestSchema()
	base := newFakeCodec(schema)
	wrapped := &errorsCodec{fakeCodec: base, payload: []byte(`{"custom":"codec-error"}`)}
	store := newFakeStore(schema)
	store.trees[model.Running] = runningFixture(schema)
	srv, err := New(Config{}, api.Services{Schema: schema, Store: store, Codec: wrapped})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rec := doReq(srv, http.MethodGet, "/restconf/data/example-system:nope", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != `{"custom":"codec-error"}` || wrapped.calls != 1 {
		t.Fatalf("body=%q calls=%d", rec.Body.String(), wrapped.calls)
	}
}

// errorCodec returns an error from EncodeErrors to exercise the fallback.
type errorCodec struct {
	*fakeCodec
}

func (c *errorCodec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	return nil, errors.New("boom")
}

func TestErrorEncodingFallsBackWhenCodecFails(t *testing.T) {
	schema := buildTestSchema()
	base := newFakeCodec(schema)
	wrapped := &errorCodec{fakeCodec: base}
	store := newFakeStore(schema)
	srv, err := New(Config{}, api.Services{Schema: schema, Store: store, Codec: wrapped})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rec := doReq(srv, http.MethodGet, "/restconf/data/example-system:nope", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
	ed := parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("fallback error = %+v", ed)
	}
	// Empty error list fallback documents.
	if b := encodeErrorsFallback(nil, model.EncodingJSON); string(b) != `{"ietf-restconf:errors":{}}` {
		t.Fatalf("empty JSON errors = %s", b)
	}
	if b := encodeErrorsFallback(nil, model.EncodingXML); !strings.Contains(string(b), "<errors xmlns=") {
		t.Fatalf("empty XML errors = %s", b)
	}
	// JSON string escaping in fallback error messages.
	e := model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, "bad \"quote\" \\ \n <x>")
	b := encodeErrorsFallback([]*model.Error{e}, model.EncodingJSON)
	m := decodeJSONMap(t, b)
	errs := m["ietf-restconf:errors"].(map[string]interface{})["error"].([]interface{})
	if errs[0].(map[string]interface{})["error-message"] != "bad \"quote\" \\ \n <x>" {
		t.Fatalf("escaped message = %s", b)
	}
}

func TestServerLifecycle(t *testing.T) {
	schema := buildTestSchema()
	codec := newFakeCodec(schema)
	store := newFakeStore(schema)
	svc := api.Services{Schema: schema, Store: store, Codec: codec}

	if _, err := New(Config{BasePath: "restconf"}, api.Services{}); err == nil {
		t.Fatalf("expected error for bad base path / nil services")
	}
	if _, err := New(Config{BasePath: "/"}, svc); err == nil {
		t.Fatalf("expected error for root base path")
	}
	srv, err := New(Config{Addr: "127.0.0.1:0"}, svc)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if srv.BasePath() != "/restconf" {
		t.Fatalf("default base path = %q", srv.BasePath())
	}
	if srv.ListenAddr() != nil {
		t.Fatalf("ListenAddr before Start should be nil")
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	addr := srv.ListenAddr()
	if addr == nil || addr.String() == "" {
		t.Fatalf("ListenAddr after Start = %v", addr)
	}
	if err := srv.Start(context.Background()); err == nil {
		t.Fatalf("second Start should fail")
	}
	resp, err := http.Get("http://" + addr.String() + "/.well-known/host-meta")
	if err != nil {
		t.Fatalf("GET host-meta: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `href="/restconf"`) {
		t.Fatalf("host-meta over network: %d %s", resp.StatusCode, body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := srv.Close(ctx); err != nil {
		t.Fatalf("repeated Close: %v", err)
	}
	if err := srv.Start(ctx); err == nil {
		t.Fatalf("Start after Close should fail")
	}
	if _, err := New(Config{Addr: "127.0.0.1:0", BasePath: "/restconf"}, svc); err != nil {
		t.Fatalf("New valid: %v", err)
	}
}

func doReq(srv *Server, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://example.com"+target, body)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}
