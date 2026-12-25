package restconf

import (
	"net/http"
	"strings"
	"testing"

	"lighty-go/internal/model"
)

func TestParsePathMultiKeyAndCache(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	p := env.srv.parsePathCached("example-system:route=10/100")
	if p.err != nil {
		t.Fatalf("parse route: %v", p.err)
	}
	if len(p.path) != 1 || p.path[0].QName != qn("example-system", "route") || len(p.path[0].Keys) != 2 {
		t.Fatalf("parsed path = %+v", p.path)
	}
	if p.path[0].Keys[0].QName != qn("example-system", "id") || p.path[0].Keys[0].Value != model.UintValue(10) {
		t.Fatalf("key[0] = %+v", p.path[0].Keys[0])
	}
	if p.path[0].Keys[1].QName != qn("example-system", "metric") || p.path[0].Keys[1].Value != model.UintValue(100) {
		t.Fatalf("key[1] = %+v", p.path[0].Keys[1])
	}
	// Cache identity for the same raw path.
	if p2 := env.srv.parsePathCached("example-system:route=10/100"); p2 != p {
		t.Fatalf("path cache miss for identical raw path")
	}
	// Canonical key value through optional leading zeros.
	p3 := env.srv.parsePathCached("example-system:route=010/100")
	if p3.err != nil || p3.path[0].Keys[0].Value != model.UintValue(10) {
		t.Fatalf("canonical multi-key parse = %+v err=%v", p3.path, p3.err)
	}

	rec := env.get(t, "/restconf/data/example-system:route=10/100")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	arr := m["example-system:route"].([]interface{})
	if len(arr) != 1 {
		t.Fatalf("route entry JSON = %s", rec.Body.String())
	}
	ent := arr[0].(map[string]interface{})
	if jsonNumber(ent["id"]) != 10 || jsonNumber(ent["metric"]) != 100 || ent["nexthop"] != "192.0.2.1" {
		t.Fatalf("route entry = %v", ent)
	}

	// Missing second key -> 400 invalid-value.
	rec = env.get(t, "/restconf/data/example-system:route=10")
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("missing key error = %+v", ed)
	}
	// Invalid key type -> 400 invalid-value.
	rec = env.get(t, "/restconf/data/example-system:route=10/abc")
	expectStatus(t, rec, http.StatusBadRequest)
	// Non-terminal list without keys -> 400 invalid-value.
	rec = env.get(t, "/restconf/data/example-system:route/example-system:nexthop")
	expectStatus(t, rec, http.StatusBadRequest)
	if ed := parseErrorDoc(t, rec); ed.Tag != string(model.TagInvalidValue) {
		t.Fatalf("list without keys error = %+v", ed)
	}
	// Leaf with '=' predicate -> 400 invalid-value.
	rec = env.get(t, "/restconf/data/example-system:system/hostname=x")
	expectStatus(t, rec, http.StatusBadRequest)

	// PUT a new multi-key entry and check Location encoding.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:route=20/200",
		`{"example-system:route":[{"id":20,"metric":200,"nexthop":"192.0.2.2"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); !strings.HasSuffix(loc, "/restconf/data/example-system:route=20/200") {
		t.Fatalf("route Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:route=20/200")
	expectStatus(t, rec, http.StatusOK)
}

func TestPathParseErrorsAndEscaping(t *testing.T) {
	env := newTestEnv(t, envOpts{})

	// Direct parser error cases.
	for _, tc := range []struct {
		raw string
		tag model.ErrorTag
	}{
		{"example-system:user=%ZZ", model.TagMalformedMessage},
		{"example-system:system//hostname", model.TagMalformedMessage},
		{"system", model.TagInvalidValue}, // top-level must be module-qualified
		{"example-system:system/hostname=x", model.TagInvalidValue},
		{"example-system:system/interface=eth0/../../x", model.TagInvalidValue},
	} {
		p := env.srv.parsePath(tc.raw)
		if p.err == nil || p.err.Tag != tc.tag {
			t.Fatalf("parsePath(%q) err = %+v, want tag %s", tc.raw, p.err, tc.tag)
		}
	}

	// Percent-encoded key values are decoded before value.Parse and encoded on
	// output in Location.
	rec := env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:user=bob%20smith",
		`{"example-system:user":[{"name":"bob smith","role":"ops"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	loc := rec.Header().Get("Location")
	if !strings.HasSuffix(loc, "/restconf/data/example-system:user=bob%20smith") {
		t.Fatalf("space Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:user=bob%20smith")
	expectStatus(t, rec, http.StatusOK)
	m := decodeJSONMap(t, rec.Body.Bytes())
	if m["example-system:user"].([]interface{})[0].(map[string]interface{})["name"] != "bob smith" {
		t.Fatalf("space key GET = %s", rec.Body.String())
	}

	// Encoded slash in a key value must not split the key list.
	rec = env.sendJSON(t, http.MethodPut, "/restconf/data/example-system:user=a%2Fb",
		`{"example-system:user":[{"name":"a/b","role":"ops"}]}`)
	expectStatus(t, rec, http.StatusCreated)
	loc = rec.Header().Get("Location")
	if !strings.HasSuffix(loc, "/restconf/data/example-system:user=a%2Fb") {
		t.Fatalf("slash Location = %q", loc)
	}
	rec = env.get(t, "/restconf/data/example-system:user=a%2Fb")
	expectStatus(t, rec, http.StatusOK)
}

func TestPathCacheBound(t *testing.T) {
	var c pathCache
	c.init(2)
	a := &parsedPath{raw: "a"}
	b := &parsedPath{raw: "b"}
	c.put("a", a)
	c.put("b", b)
	if c.get("a") != a || c.get("b") != b {
		t.Fatalf("cache get failed")
	}
	// Third entry clears the bounded cache.
	c.put("c", &parsedPath{raw: "c"})
	if c.get("a") != nil || c.get("c") == nil {
		t.Fatalf("cache eviction did not clear: a=%v c=%v", c.get("a"), c.get("c"))
	}
}

func TestQueryAndFilterParsers(t *testing.T) {
	p, err := parseGetParams("content=config&depth=2&fields=a,b(c)&filter=" +
		"%2Fexample-system%3Asystem&with-defaults=explicit&unknown=x")
	if err != nil {
		t.Fatalf("parseGetParams: %v", err)
	}
	if p.content != model.ContentConfig || p.depth != 2 || len(p.fields) != 2 ||
		p.filter == nil || p.withDefaults != "explicit" {
		t.Fatalf("params = %+v", p)
	}
	if _, err := parseGetParams("%ZZ"); err == nil {
		t.Fatalf("bad query encoding should fail")
	}
	if _, err := parseDepth(""); err == nil {
		t.Fatalf("empty depth should fail")
	}
	if _, err := parseDepth("99999999999999999999999999"); err == nil {
		t.Fatalf("overflow depth should fail")
	}

	valid := []string{
		"/a:b/c:d[x='1']",
		"c:d[x!='1' and contains(y,'z')]",
		"not(a='1') or (b='2' and c='3')",
		"/mod:list[k=1][j=2]",
		".",
		"/mod:a/mod:b/c",
		"contains(.,'text')",
	}
	for _, f := range valid {
		if _, err := parseXPathFilter(f); err != nil {
			t.Fatalf("parseXPathFilter(%q): %v", f, err)
		}
	}
	invalid := []string{
		"",
		"a[",
		"a[x=]",
		"a[x='unterminated]",
		"a[x<1]",
		"../a",
		"/",
		"/a//b",
		"a:b:c",
		"contains(a)",
		"not a='1'",
		"a[x='1'",
	}
	for _, f := range invalid {
		if _, err := parseXPathFilter(f); err == nil {
			t.Fatalf("parseXPathFilter(%q) should fail", f)
		}
	}
}
