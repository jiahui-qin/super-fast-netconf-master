package netconf

import (
	"strings"
	"testing"
)

func TestParseXMLNamespacesAndStandalone(t *testing.T) {
	src := `<rpc message-id="7" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0" xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0" xmlns:ex="urn:example:yang:example-system"><edit-config><config><ex:system nc:operation="merge"><ex:hostname>r1</ex:hostname></ex:system></config></edit-config></rpc>`
	root, err := parseXML([]byte(src))
	if err != nil {
		t.Fatalf("parseXML: %v", err)
	}
	if root.Local != "rpc" || root.Space != xmlnsBase10 {
		t.Fatalf("root = %s %s", root.Space, root.Local)
	}
	if id, ok := root.attr("message-id"); !ok || id != "7" {
		t.Fatalf("message-id = %q %v", id, ok)
	}
	edit := root.child("edit-config")
	if edit == nil || edit.Space != xmlnsBase10 {
		t.Fatalf("edit-config = %+v", edit)
	}
	cfg := edit.child("config")
	if cfg == nil || len(cfg.Children) != 1 {
		t.Fatalf("config = %+v", cfg)
	}
	sys := cfg.Children[0]
	if sys.Local != "system" || sys.Space != nsEx {
		t.Fatalf("system qname = %s %s", sys.Space, sys.Local)
	}
	if len(sys.Attrs) != 1 || sys.Attrs[0].Local != "operation" || sys.Attrs[0].Space != xmlnsBase10 || sys.Attrs[0].Value != "merge" {
		t.Fatalf("system attrs = %+v", sys.Attrs)
	}
	// standaloneXML must be self-contained: xmlns ex/nc were only declared on rpc.
	raw := standaloneXML(sys)
	if !strings.Contains(string(raw), `xmlns="`+nsEx+`"`) || !strings.Contains(string(raw), `xmlns:nc="`+xmlnsBase10+`"`) ||
		!strings.Contains(string(raw), `xmlns:ex="`+nsEx+`"`) {
		t.Fatalf("standaloneXML not self-contained: %s", raw)
	}
	re, err := parseXML(raw)
	if err != nil {
		t.Fatalf("reparse standalone: %v (raw=%s)", err, raw)
	}
	if re.Space != nsEx || len(re.Attrs) != 1 || re.Attrs[0].Space != xmlnsBase10 || re.Attrs[0].Value != "merge" {
		t.Fatalf("reparsed = %+v attrs=%+v", re, re.Attrs)
	}
}

func TestParseXMLRejectsMalformedAndUnbound(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"unbound element prefix", `<rpc><bad:op/></rpc>`},
		{"unbound attr prefix", `<rpc bad:attr="x"/>`},
		{"multiple roots", `<a/><b/>`},
		{"dtd directive", `<!DOCTYPE x><rpc/>`},
		{"trailing text", `<rpc/>text`},
		{"unclosed", `<rpc><get/></rpc2>`},
		{"empty", ``},
	}
	for _, tc := range cases {
		if _, err := parseXML([]byte(tc.src)); err == nil {
			t.Errorf("%s: parseXML accepted %q", tc.name, tc.src)
		}
	}
	// Predefined xml: prefix is bound.
	if _, err := parseXML([]byte(`<rpc xml:lang="en"/>`)); err != nil {
		t.Fatalf("xml: prefix rejected: %v", err)
	}
}

func TestParseXMLTextAndWhitespace(t *testing.T) {
	root, err := parseXML([]byte("<a>\n  <b> x </b>\n  <!-- c --><c>y<![CDATA[<z>]]></c></a>"))
	if err != nil {
		t.Fatalf("parseXML: %v", err)
	}
	if root.HasNonWSText {
		t.Fatal("whitespace-only container text flagged non-whitespace")
	}
	b := root.Children[0]
	if b.Text != " x " || !b.HasNonWSText {
		t.Fatalf("b.Text = %q nonws=%v", b.Text, b.HasNonWSText)
	}
	c := root.Children[1]
	if c.Text != "y<z>" {
		t.Fatalf("c.Text = %q", c.Text)
	}
	if got := string(standaloneXML(c)); got != `<c xmlns="">y&lt;z&gt;</c>` {
		t.Fatalf("standaloneXML(c) = %s", got)
	}
}

func TestExtractMessageID(t *testing.T) {
	id := extractMessageID([]byte(`<rpc message-id="abc" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><get/>`))
	if id != "abc" {
		t.Fatalf("extractMessageID = %q", id)
	}
	if got := extractMessageID([]byte(`<rpc><get/>`)); got != "" {
		t.Fatalf("extractMessageID missing = %q", got)
	}
	// Truncated start tag -> unavailable.
	if got := extractMessageID([]byte(`<rpc message-id="abc`)); got != "" {
		t.Fatalf("extractMessageID truncated = %q", got)
	}
}

func TestParseClientHello(t *testing.T) {
	hello := `<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><capabilities><capability>urn:ietf:params:netconf:base:1.0</capability><capability>urn:ietf:params:netconf:base:1.1</capability></capabilities></hello>`
	caps, err := parseClientHello([]byte(hello))
	if err != nil {
		t.Fatalf("parseClientHello: %v", err)
	}
	if len(caps) != 2 || caps[0] != CapBase10 || caps[1] != CapBase11 {
		t.Fatalf("caps = %v", caps)
	}
	if _, err := parseClientHello([]byte(`<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"/>`)); err == nil {
		t.Fatal("hello without capabilities accepted")
	}
	if _, err := parseClientHello([]byte(`<rpc/>`)); err == nil {
		t.Fatal("non-hello accepted")
	}
	if _, err := parseClientHello([]byte(`<hello xmlns="urn:other"><capabilities/></hello>`)); err == nil {
		t.Fatal("wrong hello namespace accepted")
	}
}

func TestServerHelloCapabilitiesEscaped(t *testing.T) {
	schema := testSchema()
	raw := appendServerHello(nil, schema, 42)
	if !strings.Contains(string(raw), `session-id>42<`) {
		t.Fatalf("session-id missing: %s", raw)
	}
	if !strings.Contains(string(raw), "module=example-system") || !strings.Contains(string(raw), "&amp;") {
		t.Fatalf("module capability not escaped/present: %s", raw)
	}
	caps, err := parseClientHello([]byte(strings.Replace(string(raw), "<session-id>42</session-id>", "", 1)))
	if err != nil {
		t.Fatalf("server hello not parseable as hello: %v", err)
	}
	want := Capabilities(schema)
	if len(caps) != len(want) {
		t.Fatalf("hello caps count %d, want %d", len(caps), len(want))
	}
	for i := range want {
		if caps[i] != want[i] {
			t.Fatalf("cap %d = %q want %q", i, caps[i], want[i])
		}
	}
}

func TestNameValidation(t *testing.T) {
	if !isXMLName("session-id") || isXMLName("1bad") || isXMLName("") {
		t.Fatal("isXMLName wrong")
	}
}
