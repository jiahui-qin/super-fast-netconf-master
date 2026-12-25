package restconf

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// bigCodec writes more than DefaultMaxResponseBytes to exercise the response
// size cap.
type bigCodec struct {
	*fakeCodec
}

func writeBig(w io.Writer) error {
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	for i := 0; i < 9; i++ {
		if _, err := w.Write(chunk); err != nil {
			return err
		}
	}
	return nil
}

func (c *bigCodec) EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts api.EncodeOptions) error {
	return writeBig(w)
}

func (c *bigCodec) EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) error {
	return writeBig(w)
}

func TestResponseTooBig(t *testing.T) {
	schema := buildTestSchema()
	base := newFakeCodec(schema)
	codec := &bigCodec{fakeCodec: base}
	store := newFakeStore(schema)
	store.trees[model.Running] = runningFixture(schema)
	srv, err := New(Config{}, api.Services{Schema: schema, Store: store, Codec: codec})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, tc := range []struct {
		path   string
		accept string
	}{
		{"/restconf/data/example-system:system/hostname", ""},
		{"/restconf/data", MediaTypeXML},
		{"/restconf/data", MediaTypeJSON},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://example.com"+tc.path, nil)
		if tc.accept != "" {
			req.Header.Set("Accept", tc.accept)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("%s %s status = %d body=%s", tc.path, tc.accept, rec.Code, rec.Body.String())
		}
		ed := parseErrorDoc(t, rec)
		if ed.Tag != string(model.TagOperationFailed) || !strings.Contains(ed.Message, "8 MiB") ||
			!strings.Contains(ed.Message, "depth, fields, or filter") {
			t.Fatalf("too-big error = %+v", ed)
		}
	}
}

func doHTTP(env *testEnv, method, path, body, contentType string) (int, string) {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://example.com"+path, r)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	env.srv.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestConcurrentReadWrite(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	const readers = 6
	const writers = 4
	const iters = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []string
	record := func(format string, args ...interface{}) {
		mu.Lock()
		if len(failures) < 10 {
			failures = append(failures, fmt.Sprintf(format, args...))
		}
		mu.Unlock()
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				if code, body := doHTTP(env, http.MethodGet, "/restconf/data/example-system:system", "", ""); code != http.StatusOK {
					record("reader %d GET system status %d body=%s", id, code, body)
				}
				if code, body := doHTTP(env, http.MethodGet, "/restconf/data?content=all", "", ""); code != http.StatusOK {
					record("reader %d GET root status %d", id, code, body)
				}
				if code, body := doHTTP(env, http.MethodGet, "/restconf/data/example-system:system?filter=interface[name='eth0']&fields=interface(admin-state,mtu)", "", ""); code != http.StatusOK {
					record("reader %d filtered GET status %d body=%s", id, code, body)
				}
				if code, body := doHTTP(env, http.MethodGet, "/restconf/data/example-system:system/dns-server=8.8.8.8", "", ""); code != http.StatusOK {
					record("reader %d GET leaf-list value status %d body=%s", id, code, body)
				}
			}
		}(r)
	}
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				name := fmt.Sprintf("w%d-%d", id, i)
				postBody := fmt.Sprintf(`{"example-system:interface":[{"name":%q,"admin-state":"up"}]}`, name)
				if code, body := doHTTP(env, http.MethodPost, "/restconf/data/example-system:system", postBody, MediaTypeJSON); code != http.StatusCreated {
					record("writer %d POST %s status %d body=%s", id, name, code, body)
					continue
				}
				if code, body := doHTTP(env, http.MethodGet, "/restconf/data/example-system:system/interface="+name, "", ""); code != http.StatusOK {
					record("writer %d GET %s status %d body=%s", id, name, code, body)
				}
				patchBody := fmt.Sprintf(`{"example-system:interface":[{"name":%q,"mtu":%d}]}`, name, 1000+i)
				if code, body := doHTTP(env, http.MethodPatch, "/restconf/data/example-system:system/interface="+name, patchBody, MediaTypeJSON); code != http.StatusNoContent {
					record("writer %d PATCH %s status %d body=%s", id, name, code, body)
				}
				if code, body := doHTTP(env, http.MethodDelete, "/restconf/data/example-system:system/interface="+name, "", ""); code != http.StatusNoContent {
					record("writer %d DELETE %s status %d body=%s", id, name, code, body)
				}
			}
		}(w)
	}
	wg.Wait()
	if len(failures) > 0 {
		t.Fatalf("concurrent failures:\n%s", strings.Join(failures, "\n"))
	}
	code, body := doHTTP(env, http.MethodGet, "/restconf/data/example-system:system/interface?content=config", "", "")
	if code != http.StatusOK {
		t.Fatalf("final GET status %d body=%s", code, body)
	}
	m := decodeJSONMap(t, []byte(body))
	arr := m["example-system:interface"].([]interface{})
	if len(arr) != 2 {
		t.Fatalf("final interface count = %d, want 2 (body=%s)", len(arr), body)
	}
}

func TestConcurrentPathCache(t *testing.T) {
	env := newTestEnv(t, envOpts{})
	const n = 8
	var wg sync.WaitGroup
	var bad int32
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				p := env.srv.parsePathCached("example-system:system/interface=eth0")
				if p.err != nil || len(p.path) != 2 {
					atomic.AddInt32(&bad, 1)
				}
			}
		}()
	}
	wg.Wait()
	if bad != 0 {
		t.Fatalf("bad cached parses = %d", bad)
	}
}

// benchWriter discards response bodies while implementing http.ResponseWriter.
type benchWriter struct {
	h    http.Header
	code int
	n    int
}

func newBenchWriter() *benchWriter { return &benchWriter{h: make(http.Header, 8)} }

func (w *benchWriter) Header() http.Header { return w.h }

func (w *benchWriter) WriteHeader(code int) { w.code = code }

func (w *benchWriter) Write(p []byte) (int, error) {
	w.n += len(p)
	return len(p), nil
}

func (w *benchWriter) reset() {
	for k := range w.h {
		delete(w.h, k)
	}
	w.code = 0
	w.n = 0
}

func newBenchReq(method, path, body, contentType, accept string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://example.com"+path, r)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req
}

func BenchmarkPathCacheHit(b *testing.B) {
	env := newTestEnv(b, envOpts{})
	raw := "example-system:system/interface=eth0"
	if p := env.srv.parsePathCached(raw); p.err != nil {
		b.Fatalf("parse: %v", p.err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if p := env.srv.parsePathCached(raw); p.err != nil || len(p.path) != 2 {
			b.Fatalf("bad parse")
		}
	}
}

func benchmarkGET(b *testing.B, path, accept string) {
	env := newTestEnv(b, envOpts{})
	w := newBenchWriter()
	req := newBenchReq(http.MethodGet, path, "", "", accept)
	// Warm up cache and store snapshot path.
	env.srv.ServeHTTP(w, req)
	if w.code != http.StatusOK {
		b.Fatalf("warmup GET status %d", w.code)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		env.srv.ServeHTTP(w, req)
		if w.code != http.StatusOK {
			b.Fatalf("GET status %d", w.code)
		}
	}
}

func BenchmarkGETSystemJSON(b *testing.B) {
	benchmarkGET(b, "/restconf/data/example-system:system", "")
}

func BenchmarkGETSystemXML(b *testing.B) {
	benchmarkGET(b, "/restconf/data/example-system:system", MediaTypeXML)
}

func BenchmarkGETRootJSON(b *testing.B) {
	benchmarkGET(b, "/restconf/data", "")
}

func BenchmarkGETFilterFields(b *testing.B) {
	benchmarkGET(b, "/restconf/data/example-system:system?filter=interface[name='eth0']&fields=interface(admin-state,mtu)", "")
}

func BenchmarkGETContentConfig(b *testing.B) {
	benchmarkGET(b, "/restconf/data/example-system:system?content=config", "")
}

func BenchmarkGETSystemParallel(b *testing.B) {
	env := newTestEnv(b, envOpts{})
	b.ReportAllocs()
	b.ResetTimer()
	var fails int32
	b.RunParallel(func(pb *testing.PB) {
		w := newBenchWriter()
		req := newBenchReq(http.MethodGet, "/restconf/data/example-system:system", "", "", "")
		env.srv.ServeHTTP(w, req)
		for pb.Next() {
			w.reset()
			env.srv.ServeHTTP(w, req)
			if w.code != http.StatusOK {
				atomic.AddInt32(&fails, 1)
			}
		}
	})
	if fails != 0 {
		b.Fatalf("parallel GET failures = %d", fails)
	}
}

type resetReader struct {
	b []byte
	i int
}

func (r *resetReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (r *resetReader) reset(b []byte) { r.b = b; r.i = 0 }

func (r *resetReader) Close() error { return nil }

func BenchmarkPATCHHostname(b *testing.B) {
	env := newTestEnv(b, envOpts{})
	w := newBenchWriter()
	bodies := [][]byte{
		[]byte(`{"example-system:hostname":"a"}`),
		[]byte(`{"example-system:hostname":"b"}`),
	}
	rr := &resetReader{}
	req := newBenchReq(http.MethodPatch, "/restconf/data/example-system:system/hostname", "", MediaTypeJSON, "")
	req.Body = rr
	req.ContentLength = int64(len(bodies[0]))
	rr.reset(bodies[0])
	env.srv.ServeHTTP(w, req)
	if w.code != http.StatusNoContent {
		b.Fatalf("warmup PATCH status %d", w.code)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		body := bodies[i%2]
		rr.reset(body)
		req.ContentLength = int64(len(body))
		w.reset()
		env.srv.ServeHTTP(w, req)
		if w.code != http.StatusNoContent {
			b.Fatalf("PATCH status %d", w.code)
		}
	}
}

func BenchmarkNegotiateAccept(b *testing.B) {
	headers := []string{"", "*/*", "application/yang-data+xml", "application/yang-data+json;q=0.5, application/yang-data+xml;q=0.9"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for _, h := range headers {
			if _, ok := negotiateAccept(h); !ok {
				b.Fatalf("negotiate %q failed", h)
			}
		}
	}
}

func BenchmarkResponseError(b *testing.B) {
	env := newTestEnv(b, envOpts{})
	w := newBenchWriter()
	req := newBenchReq(http.MethodGet, "/restconf/data/example-system:nope", "", "", MediaTypeJSON)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.reset()
		env.srv.ServeHTTP(w, req)
		if w.code != http.StatusNotFound {
			b.Fatalf("status %d", w.code)
		}
	}
}
