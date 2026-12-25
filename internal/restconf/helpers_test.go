package restconf

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type fakeState struct {
	root *model.Tree
}

func (f *fakeState) State() *model.Tree {
	if f == nil || f.root == nil {
		return model.NewTree()
	}
	return f.root
}

type staticAuth struct {
	user, pass string
}

func (a staticAuth) Authenticate(user, pass string) bool {
	return user == a.user && pass == a.pass
}

type fakeRPC struct {
	mu          sync.RWMutex
	schema      *model.Schema
	rpcs        map[model.QName]api.RPCHandler
	actions     map[model.QName]api.RPCHandler
	rpcCalls    int
	actionCalls int
	lastInput   *model.Node
	lastTarget  model.Path
	lastQ       model.QName
}

var _ api.RPCService = (*fakeRPC)(nil)

func newFakeRPC(schema *model.Schema) *fakeRPC {
	r := &fakeRPC{
		schema:  schema,
		rpcs:    make(map[model.QName]api.RPCHandler),
		actions: make(map[model.QName]api.RPCHandler),
	}
	if rpc := schema.RPC(qn("example-system", "reset-interface")); rpc != nil {
		r.rpcs[rpc.QName] = func(ctx context.Context, _ model.Path, input *model.Node) (*model.Node, error) {
			return r.outputFor(rpc, "ok"), nil
		}
	}
	if noop := schema.RPC(qn("example-system", "noop")); noop != nil {
		r.rpcs[noop.QName] = func(ctx context.Context, _ model.Path, input *model.Node) (*model.Node, error) {
			return nil, nil
		}
	}
	action := testActionByQ(schema)
	if action != nil {
		r.actions[action.QName] = func(ctx context.Context, _ model.Path, _ *model.Node) (*model.Node, error) {
			return r.outputFor(action, "reachable"), nil
		}
	}
	return r
}

func testActionByQ(schema *model.Schema) *model.SchemaNode {
	var walk func(nodes []*model.SchemaNode) *model.SchemaNode
	walk = func(nodes []*model.SchemaNode) *model.SchemaNode {
		for _, n := range nodes {
			if a := n.Action(qn("example-system", "ping")); a != nil {
				return a
			}
			if res := walk(n.Children); res != nil {
				return res
			}
		}
		return nil
	}
	return walk(schema.Data)
}

func (r *fakeRPC) outputFor(op *model.SchemaNode, result string) *model.Node {
	outDef := op.Output()
	if outDef == nil {
		return nil
	}
	out := model.NewContainer(outDef.QName)
	out.Def = outDef
	resDef := outDef.Child(qn(op.QName.Module, "result"))
	if resDef != nil {
		v, err := value.Parse(r.schema, resDef.Type, result)
		if err != nil {
			v = model.StringValue(result)
		}
		leaf := model.NewLeaf(resDef.QName, v)
		leaf.Def = resDef
		out.Children[leaf.QName] = leaf
	}
	return out
}

func (r *fakeRPC) RegisterRPC(q model.QName, h api.RPCHandler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rpcs[q]; ok {
		return errors.New("duplicate rpc")
	}
	r.rpcs[q] = h
	return nil
}

func (r *fakeRPC) RegisterAction(q model.QName, h api.RPCHandler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.actions[q]; ok {
		return errors.New("duplicate action")
	}
	r.actions[q] = h
	return nil
}

func (r *fakeRPC) InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.Lock()
	h := r.rpcs[q]
	r.rpcCalls++
	r.lastInput = input
	r.lastQ = q
	r.mu.Unlock()
	if h == nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported,
			"operation "+q.String()+" is not registered")
	}
	out, err := h(ctx, nil, input)
	if err != nil {
		return nil, model.AsError(err)
	}
	return out, nil
}

func (r *fakeRPC) InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.Lock()
	h := r.actions[q]
	r.actionCalls++
	r.lastInput = input
	r.lastTarget = target
	r.lastQ = q
	r.mu.Unlock()
	if h == nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported,
			"action "+q.String()+" is not registered")
	}
	out, err := h(ctx, target, input)
	if err != nil {
		return nil, model.AsError(err)
	}
	return out, nil
}

type envOpts struct {
	emptyRunning bool
	noState      bool
	noRPC        bool
	auth         api.Authenticator
	basePath     string
	rpc          api.RPCService
	state        api.StateProvider
}

type testEnv struct {
	schema *model.Schema
	codec  *fakeCodec
	store  *fakeStore
	rpc    *fakeRPC
	state  *fakeState
	srv    *Server
}

func newTestEnv(t testing.TB, opts envOpts) *testEnv {
	t.Helper()
	schema := buildTestSchema()
	codec := newFakeCodec(schema)
	store := newFakeStore(schema)
	if !opts.emptyRunning {
		store.trees[model.Running] = runningFixture(schema)
	}
	state := &fakeState{root: testStateTree(schema)}
	var stateProv api.StateProvider = state
	if opts.noState {
		state = nil
		stateProv = nil
	}
	if opts.state != nil {
		stateProv = opts.state
		state = nil
	}
	rpc := newFakeRPC(schema)
	var rpcProv api.RPCService = rpc
	if opts.noRPC {
		rpc = nil
		rpcProv = nil
	}
	if opts.rpc != nil {
		rpcProv = opts.rpc
		rpc = nil
	}
	svc := api.Services{
		Schema: schema,
		Store:  store,
		Codec:  codec,
		RPC:    rpcProv,
		State:  stateProv,
		Auth:   opts.auth,
	}
	srv, err := New(Config{BasePath: opts.basePath}, svc)
	if err != nil {
		t.Fatalf("restconf.New: %v", err)
	}
	return &testEnv{schema: schema, codec: codec, store: store, rpc: rpc, state: state, srv: srv}
}

type reqOpts struct {
	body        string
	contentType string
	accept      string
	authUser    string
	authPass    string
	header      map[string]string
}

func (e *testEnv) request(t *testing.T, method, path string, opts reqOpts) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if opts.body != "" {
		body = strings.NewReader(opts.body)
	}
	req := httptest.NewRequest(method, "http://example.com"+path, body)
	if opts.contentType != "" {
		req.Header.Set("Content-Type", opts.contentType)
	}
	if opts.accept != "" {
		req.Header.Set("Accept", opts.accept)
	}
	for k, v := range opts.header {
		req.Header.Set(k, v)
	}
	if opts.authUser != "" || opts.authPass != "" {
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(opts.authUser+":"+opts.authPass)))
	}
	rec := httptest.NewRecorder()
	e.srv.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, http.MethodGet, path, reqOpts{})
}

func (e *testEnv) getAccept(t *testing.T, path, accept string) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, http.MethodGet, path, reqOpts{accept: accept})
}

func (e *testEnv) sendJSON(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, method, path, reqOpts{body: body, contentType: MediaTypeJSON})
}

func (e *testEnv) sendXML(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, method, path, reqOpts{body: body, contentType: MediaTypeXML})
}

func decodeJSONMap(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decode json %q: %v", string(data), err)
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("json is not an object: %s", data)
	}
	return m
}

func jsonNumber(v interface{}) int64 {
	switch tv := v.(type) {
	case json.Number:
		n, _ := tv.Int64()
		return n
	case float64:
		return int64(tv)
	}
	return 0
}

type errDoc struct {
	Type    string
	Tag     string
	AppTag  string
	Path    string
	Message string
	Info    map[string]string
}

func parseErrorDoc(t *testing.T, rec *httptest.ResponseRecorder) errDoc {
	t.Helper()
	if rec.Code < 400 {
		t.Fatalf("expected error status, got %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.Bytes()
	if strings.HasPrefix(rec.Header().Get("Content-Type"), MediaTypeXML) {
		return parseErrorXML(t, body)
	}
	m := decodeJSONMap(t, body)
	outer, ok := m["ietf-restconf:errors"].(map[string]interface{})
	if !ok {
		t.Fatalf("missing ietf-restconf:errors in %s", body)
	}
	arr, ok := outer["error"].([]interface{})
	if !ok || len(arr) == 0 {
		t.Fatalf("missing error list in %s", body)
	}
	em, ok := arr[0].(map[string]interface{})
	if !ok {
		t.Fatalf("error entry not object: %s", body)
	}
	d := errDoc{}
	d.Type, _ = em["error-type"].(string)
	d.Tag, _ = em["error-tag"].(string)
	d.AppTag, _ = em["error-app-tag"].(string)
	d.Path, _ = em["error-path"].(string)
	d.Message, _ = em["error-message"].(string)
	if info, ok := em["error-info"].(map[string]interface{}); ok {
		d.Info = make(map[string]string, len(info))
		for k, v := range info {
			d.Info[k] = fmt.Sprint(v)
		}
	}
	if d.Type == "" || d.Tag == "" {
		t.Fatalf("error-type/tag missing in %s", body)
	}
	return d
}

func parseErrorXML(t *testing.T, body []byte) errDoc {
	t.Helper()
	var doc struct {
		XMLName xml.Name
		Errors  []struct {
			Type    string `xml:"error-type"`
			Tag     string `xml:"error-tag"`
			AppTag  string `xml:"error-app-tag"`
			Path    string `xml:"error-path"`
			Message string `xml:"error-message"`
			Info    struct {
				Raw []struct {
					XMLName xml.Name
					Value   string `xml:",chardata"`
				} `xml:",any"`
			} `xml:"error-info"`
		} `xml:"error"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode XML error body %q: %v", body, err)
	}
	if doc.XMLName.Space != restconfNS {
		t.Fatalf("XML error body namespace = %q, body=%s", doc.XMLName.Space, body)
	}
	if len(doc.Errors) == 0 {
		t.Fatalf("missing <error> in XML error body: %s", body)
	}
	e := doc.Errors[0]
	d := errDoc{Type: e.Type, Tag: e.Tag, AppTag: e.AppTag, Path: e.Path, Message: e.Message}
	if len(e.Info.Raw) > 0 {
		d.Info = make(map[string]string, len(e.Info.Raw))
		for _, r := range e.Info.Raw {
			d.Info[r.XMLName.Local] = r.Value
		}
	}
	if d.Type == "" || d.Tag == "" {
		t.Fatalf("error-type/tag missing in XML error body: %s", body)
	}
	return d
}

func bodyString(rec *httptest.ResponseRecorder) string { return rec.Body.String() }

func expectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d; body=%s headers=%v", rec.Code, want, rec.Body.String(), rec.Header())
	}
}
