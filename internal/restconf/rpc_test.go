package restconf

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func TestRPCInvokeJSONAndXML(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// JSON input -> JSON output.
	rec := env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{"name":"eth0"}}`)
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeJSON {
		t.Fatalf("RPC response Content-Type = %q", ct)
	}
	m := decodeJSONMap(t, rec.Body.Bytes())
	out, ok := m["example-system:output"].(map[string]interface{})
	if !ok || out["result"] != "ok" {
		t.Fatalf("RPC output = %s", rec.Body.String())
	}
	if env.rpc.rpcCalls != 1 || env.rpc.lastQ != qn("example-system", "reset-interface") {
		t.Fatalf("rpc call count/q = %d %v", env.rpc.rpcCalls, env.rpc.lastQ)
	}
	if env.rpc.lastInput == nil || env.rpc.lastInput.Def == nil || env.rpc.lastInput.Def.Kind != model.SchemaInput {
		t.Fatalf("input node = %+v", env.rpc.lastInput)
	}
	if leaf := env.rpc.lastInput.Child(qn("example-system", "name")); leaf == nil || leaf.Value != model.StringValue("eth0") {
		t.Fatalf("input name leaf = %+v", leaf)
	}

	// XML input -> XML output.
	xmlIn := `<input xmlns="urn:example:yang:example-system"><name>eth1</name></input>`
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		reqOpts{body: xmlIn, contentType: MediaTypeXML, accept: MediaTypeXML})
	expectStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != MediaTypeXML {
		t.Fatalf("XML RPC Content-Type = %q", ct)
	}
	wantOut := `<output xmlns="urn:example:yang:example-system"><result>ok</result></output>`
	if rec.Body.String() != wantOut {
		t.Fatalf("XML RPC output = %q, want %q", rec.Body.String(), wantOut)
	}

	// JSON input with XML Accept.
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		reqOpts{body: `{"example-system:input":{"name":"eth2"}}`, contentType: MediaTypeJSON, accept: MediaTypeXML})
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.String() != wantOut {
		t.Fatalf("XML-accept RPC output = %q", rec.Body.String())
	}

	// RPC with no input/output and empty body.
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system:noop", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if rec.Body.Len() != 0 {
		t.Fatalf("noop response body = %q", rec.Body.String())
	}

	// Percent-encoded colon in operation name.
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system%3Areset-interface",
		reqOpts{body: `{"example-system:input":{"name":"eth3"}}`, contentType: MediaTypeJSON})
	expectStatus(t, rec, http.StatusOK)

	// OPTIONS and method checks.
	rec = env.request(t, http.MethodOptions, "/restconf/operations/example-system:reset-interface", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if rec.Header().Get("Allow") != "POST, OPTIONS" {
		t.Fatalf("Allow = %q", rec.Header().Get("Allow"))
	}
	rec = env.request(t, http.MethodGet, "/restconf/operations/example-system:reset-interface", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if rec.Header().Get("Allow") != "POST, OPTIONS" {
		t.Fatalf("GET op Allow = %q", rec.Header().Get("Allow"))
	}
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("GET op error = %+v", ed)
	}
}

func TestRPCErrorsAndInputValidation(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// Missing mandatory input parameter (empty body).
	rec := env.request(t, http.MethodPost, "/restconf/operations/example-system:reset-interface", reqOpts{})
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagMissingElement) {
		t.Fatalf("missing mandatory input = %+v", ed)
	}
	// Missing mandatory parameter in an otherwise valid input wrapper.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{}}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagMissingElement) {
		t.Fatalf("missing input child = %+v", ed)
	}

	// Unknown operation -> 404 data-missing.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:nope", `{}`)
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("unknown op = %+v", ed)
	}
	// Unqualified operation name -> 400.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/reset-interface", `{}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("unqualified op = %+v", ed)
	}
	// Extra path segment -> 404.
	rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface/extra", `{}`)
	expectStatus(t, rec, http.StatusNotFound)

	// Wrong input root / unknown input child / malformed JSON.
	for _, tc := range []struct {
		body string
		tag  model.ErrorTag
	}{
		{`{"example-system:output":{"result":"x"}}`, model.TagBadElement},
		{`{"example-system:input":{"bogus":"x"}}`, model.TagUnknownElement},
		{`{"example-system:input":`, model.TagMalformedMessage},
	} {
		rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface", tc.body)
		expectStatus(t, rec, http.StatusBadRequest)
		if ed := parseErrorDoc(t, rec); ed.Tag != string(tc.tag) {
			t.Fatalf("input %s error = %+v want %s", tc.body, ed, tc.tag)
		}
	}

	// Unsupported Content-Type / missing Content-Type with body -> 415.
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		reqOpts{body: `{"example-system:input":{"name":"x"}}`, contentType: "text/plain"})
	expectStatus(t, rec, http.StatusUnsupportedMediaType)
	rec = env.request(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		reqOpts{body: `{"example-system:input":{"name":"x"}}`})
	expectStatus(t, rec, http.StatusUnsupportedMediaType)

	// Unregistered RPC -> 405 operation-not-supported.
	env.rpc.mu.Lock()
	delete(env.rpc.rpcs, qn("example-system", "reset-interface"))
	env.rpc.mu.Unlock()
	rec = env.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{"name":"x"}}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) ||
		ed.Type != string(model.ErrorTypeProtocol) {
		t.Fatalf("unregistered op error = %+v", ed)
	}

	// RPC service nil -> 405 operation-not-supported for a schema-defined RPC.
	noRPC := newTestEnv(t, envOpts{noRPC: true})
	rec = noRPC.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{"name":"x"}}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("nil RPC service error = %+v", ed)
	}

	// Handler errors are mapped through RFC 8040 error tags.
	env2 := newTestEnv(t, envOpts{})
	env2.rpc.mu.Lock()
	env2.rpc.rpcs[qn("example-system", "reset-interface")] = func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error) {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagAccessDenied, "denied by handler")
	}
	env2.rpc.mu.Unlock()
	rec = env2.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{"name":"x"}}`)
	expectStatus(t, rec, http.StatusForbidden)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagAccessDenied) || ed.Message != "denied by handler" {
		t.Fatalf("handler error = %+v", ed)
	}

	// Non-*model.Error handler errors become operation-failed (500).
	env3 := newTestEnv(t, envOpts{})
	env3.rpc.mu.Lock()
	env3.rpc.rpcs[qn("example-system", "reset-interface")] = func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error) {
		return nil, errors.New("kaboom")
	}
	env3.rpc.mu.Unlock()
	rec = env3.sendJSON(t, http.MethodPost, "/restconf/operations/example-system:reset-interface",
		`{"example-system:input":{"name":"x"}}`)
	expectStatus(t, rec, http.StatusInternalServerError)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationFailed) || !strings.Contains(ed.Message, "kaboom") {
		t.Fatalf("generic handler error = %+v", ed)
	}
}

func TestActionInvoke(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// JSON action invocation.
	rec := env.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping",
		`{"example-system:input":{"uri":"/ping/eth0"}}`)
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	out := m["example-system:output"].(map[string]interface{})
	if out["result"] != "reachable" {
		t.Fatalf("action output = %s", rec.Body.String())
	}
	if env.rpc.actionCalls != 1 || env.rpc.lastQ != qn("example-system", "ping") {
		t.Fatalf("action calls/q = %d %v", env.rpc.actionCalls, env.rpc.lastQ)
	}
	wantTarget := env.srv.parsePathCached("example-system:system/interface=eth0").path
	if !env.rpc.lastTarget.Equal(wantTarget) {
		t.Fatalf("action target = %v, want %v", env.rpc.lastTarget, wantTarget)
	}
	if env.rpc.lastInput == nil || env.rpc.lastInput.Child(qn("example-system", "uri")) == nil {
		t.Fatalf("action input = %+v", env.rpc.lastInput)
	}

	// Action with empty body (all inputs optional).
	rec = env.request(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth1/ping", reqOpts{})
	expectStatus(t, rec, http.StatusOK)
	if decodeJSONMap(t, rec.Body.Bytes())["example-system:output"].(map[string]interface{})["result"] != "reachable" {
		t.Fatalf("empty-body action = %s", rec.Body.String())
	}

	// XML action input/output.
	xmlIn := `<input xmlns="urn:example:yang:example-system"><uri>/x</uri></input>`
	rec = env.request(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping",
		reqOpts{body: xmlIn, contentType: MediaTypeXML, accept: MediaTypeXML})
	expectStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), `<result>reachable</result>`) ||
		!strings.HasPrefix(rec.Body.String(), `<output xmlns="urn:example:yang:example-system">`) {
		t.Fatalf("XML action output = %s", rec.Body.String())
	}

	// Missing target list entry -> 404 data-missing with canonical path.
	rec = env.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=nope/ping", `{}`)
	expectStatus(t, rec, http.StatusNotFound)
	ed := parseErrorDoc(t, rec)
	if ed.Tag != string(model.TagDataMissing) ||
		ed.Path != "/example-system:system/example-system:interface[example-system:name='nope']" {
		t.Fatalf("missing action target error = %+v", ed)
	}

	// Unknown action -> 404 data-missing.
	rec = env.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/nope", `{}`)
	expectStatus(t, rec, http.StatusNotFound)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagDataMissing) {
		t.Fatalf("unknown action error = %+v", ed)
	}

	// Action on a list collection without keys -> 400 invalid-value.
	rec = env.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface/ping", `{}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("keyless action error = %+v", ed)
	}

	// Action invalid input and wrong content type.
	rec = env.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping",
		`{"example-system:input":{"bogus":"x"}}`)
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagUnknownElement) {
		t.Fatalf("action bad input = %+v", ed)
	}
	rec = env.request(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping",
		reqOpts{body: `{}`, contentType: "application/json"})
	expectStatus(t, rec, http.StatusUnsupportedMediaType)

	// Action with RPC service disabled -> 405.
	noRPC := newTestEnv(t, envOpts{noRPC: true})
	rec = noRPC.sendJSON(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping", `{}`)
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("disabled action service error = %+v", ed)
	}

	// Unregistered action -> 405.
	env.rpc.mu.Lock()
	delete(env.rpc.actions, qn("example-system", "ping"))
	env.rpc.mu.Unlock()
	rec = env.request(t, http.MethodPost,
		"/restconf/data/example-system:system/interface=eth0/ping", reqOpts{})
	expectStatus(t, rec, http.StatusMethodNotAllowed)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagOperationNotSupported) {
		t.Fatalf("unregistered action error = %+v", ed)
	}
}
