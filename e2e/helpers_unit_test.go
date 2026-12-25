//go:build e2e

package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHelperFramingEOMAndChunked(t *testing.T) {
	var eom bytes.Buffer
	w := bufio.NewWriter(&eom)
	if err := writeEOMMessage(w, []byte("<hello/>")); err != nil {
		t.Fatalf("writeEOMMessage: %v", err)
	}
	if got := eom.String(); got != "<hello/>]]>]]>" {
		t.Fatalf("EOM wire = %q", got)
	}
	msg, err := readMessage(bufio.NewReader(bytes.NewReader(eom.Bytes())))
	if err != nil || string(msg) != "<hello/>" {
		t.Fatalf("readMessage(EOM) = %q, %v", msg, err)
	}

	// Multi-chunk output from writeChunkedSplit is reassembled.
	var multi bytes.Buffer
	w = bufio.NewWriter(&multi)
	payload := "<rpc message-id=\"7\"><get-config/></rpc>"
	if err := writeChunkedSplit(w, []byte(payload), 3); err != nil {
		t.Fatalf("writeChunkedSplit: %v", err)
	}
	if !strings.HasPrefix(multi.String(), "\n#") {
		t.Fatalf("chunked wire does not start with chunk header: %q", multi.String())
	}
	msg, err = readMessage(bufio.NewReader(bytes.NewReader(multi.Bytes())))
	if err != nil || string(msg) != payload {
		t.Fatalf("readMessage(multi-chunk) = %q, %v; want %q", msg, err, payload)
	}

	// Zero-length chunks are accepted.
	raw := "\n#3\nfoo\n#0\n\n#3\nbar\n##\n"
	msg, err = readMessage(bufio.NewReader(strings.NewReader(raw)))
	if err != nil || string(msg) != "foobar" {
		t.Fatalf("zero-chunk read = %q, %v; want foobar", msg, err)
	}

	// Two messages back to back keep boundaries.
	stream := "\n#3\none\n##\n\n#3\ntwo\n##\n"
	r := bufio.NewReader(strings.NewReader(stream))
	for _, want := range []string{"one", "two"} {
		msg, err = readMessage(r)
		if err != nil || string(msg) != want {
			t.Fatalf("back-to-back read = %q, %v; want %q", msg, err, want)
		}
	}
}

func TestHelperFramingMalformed(t *testing.T) {
	cases := map[string]string{
		"missing hash":    "\n5\nhello\n##\n",
		"nonnumeric len":  "\n#abc\nhello\n##\n",
		"negative len":    "\n#-1\nhello\n##\n",
		"truncated chunk": "\n#10\nshort",
		"no leading nl":   "#5\nhello\n##\n",
		"eom truncated":   "<hello",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			r := bufio.NewReader(strings.NewReader(raw))
			if _, err := readMessage(r); err == nil {
				t.Fatalf("readMessage(%q) succeeded, want error", raw)
			}
		})
	}
}

func TestHelperParseXMLTree(t *testing.T) {
	src := `<system xmlns="urn:example:yang:example-system"><hostname>r1</hostname><interface><name>eth0</name><mtu>1500</mtu></interface></system>`
	root, err := parseXMLTree([]byte(src))
	if err != nil {
		t.Fatalf("parseXMLTree: %v", err)
	}
	if root.Name.Local != "system" || root.Name.Space != exsysNS {
		t.Fatalf("root = %v", root.Name)
	}
	if got := childText(root, "hostname"); got != "r1" {
		t.Fatalf("hostname = %q", got)
	}
	iface := root.child("interface")
	if iface == nil || childText(iface, "mtu") != "1500" {
		t.Fatalf("interface = %+v", iface)
	}
	if got := findText(root, "name"); got != "eth0" {
		t.Fatalf("descendant name = %q", got)
	}

	// Attributes and namespace resolution.
	attrRoot, err := parseXMLTree([]byte(`<rpc-reply message-id="9" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><data/></rpc-reply>`))
	if err != nil {
		t.Fatal(err)
	}
	if attrRoot.attr("message-id") != "9" || attrRoot.Name.Space != netconfNS {
		t.Fatalf("attr root = %v attr=%q", attrRoot.Name, attrRoot.attr("message-id"))
	}

	for name, bad := range map[string]string{
		"empty":          "",
		"multiple roots": `<a/><b/>`,
		"truncated":      `<a><b></a>`,
		"garbage":        `not xml`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseXMLTree([]byte(bad)); err == nil {
				t.Fatalf("parseXMLTree(%q) succeeded, want error", bad)
			}
		})
	}
}

func TestHelperExtractRestErrorTag(t *testing.T) {
	jsonBody := []byte(`{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"data-missing","error-severity":"error","error-message":"missing"}]}}`)
	tag, err := extractRestErrorTag(jsonBody, "application/yang-data+json")
	if err != nil || tag != "data-missing" {
		t.Fatalf("JSON extract = %q, %v", tag, err)
	}
	xmlBody := []byte(`<errors xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><error><error-type>application</error-type><error-tag>invalid-value</error-tag></error></errors>`)
	tag, err = extractRestErrorTag(xmlBody, "application/yang-data+xml")
	if err != nil || tag != "invalid-value" {
		t.Fatalf("XML extract = %q, %v", tag, err)
	}
	// Content-type absent: sniff XML.
	tag, err = extractRestErrorTag(xmlBody, "")
	if err != nil || tag != "invalid-value" {
		t.Fatalf("sniffed XML extract = %q, %v", tag, err)
	}

	badCases := map[string]struct {
		body string
		ct   string
	}{
		"bad json":        {`{not json`, "application/yang-data+json"},
		"missing errors":  {`{"other":{}}`, "application/yang-data+json"},
		"empty error arr": {`{"ietf-restconf:errors":{"error":[]}}`, "application/yang-data+json"},
		"missing tag":     {`{"ietf-restconf:errors":{"error":[{"error-type":"application"}]}}`, "application/yang-data+json"},
		"bad xml":         {`<errors><error>`, "application/yang-data+xml"},
		"wrong xml root":  {`<rpc-reply><error-tag>x</error-tag></rpc-reply>`, "application/yang-data+xml"},
		"xml no tag":      {`<errors><error><error-type>application</error-type></error></errors>`, "application/yang-data+xml"},
		"xml no type":     {`<errors><error><error-tag>invalid-value</error-tag></error></errors>`, "application/yang-data+xml"},
	}
	for name, tc := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, err := extractRestErrorTag([]byte(tc.body), tc.ct); err == nil {
				t.Fatalf("extractRestErrorTag(%q) succeeded, want error", tc.body)
			}
		})
	}
}

func TestHelperJSONDecodeAndLookup(t *testing.T) {
	v := decodeJSON(t, []byte(`{"example-system:system":{"hostname":"r1","mtu":1500,"dns-server":["a","b"]}}`))
	obj := asObj(t, v, "root")
	sys := asObj(t, mustMapKey(t, obj, "system"), "system")
	if asStr(t, mustMapKey(t, sys, "hostname"), "hostname") != "r1" {
		t.Fatal("hostname mismatch")
	}
	if asInt(t, mustMapKey(t, sys, "mtu"), "mtu") != 1500 {
		t.Fatal("mtu mismatch")
	}
	dns := asArr(t, mustMapKey(t, sys, "dns-server"), "dns")
	if len(dns) != 2 || asStr(t, dns[0], "dns[0]") != "a" {
		t.Fatalf("dns = %v", dns)
	}
	// Unqualified key also accepted by mustMapKey.
	unq := map[string]any{"hostname": "x"}
	if asStr(t, mustMapKey(t, unq, "hostname"), "hostname") != "x" {
		t.Fatal("unqualified lookup failed")
	}
	if _, err := json.Marshal(unq); err != nil {
		t.Fatal(err)
	}
}

func TestHelperReservePort(t *testing.T) {
	addr, port := reservePort(t)
	if port <= 0 || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("reservePort = %q, %d", addr, port)
	}
	// The port must have been released so a fresh listener can bind it again
	// (allowing for a tiny scheduling race).
	deadline := time.Now().Add(2 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			_ = ln.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reserved port %s could not be rebound: %v", addr, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	a, b := reserveTwoPorts(t)
	if a == b {
		t.Fatalf("reserveTwoPorts returned duplicate %q", a)
	}
}

func TestHelperRestClientRequests(t *testing.T) {
	var gotUser, gotPass string
	var gotAuth, gotAccept, gotCT, method, path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if ok {
			gotUser, gotPass = u, p
		}
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		gotCT = r.Header.Get("Content-Type")
		method, path = r.Method, r.URL.RequestURI()
		b := new(bytes.Buffer)
		_, _ = b.ReadFrom(r.Body)
		body = b.String()
		w.Header().Set("Content-Type", "application/yang-data+json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := &restClient{baseURL: srv.URL, username: "admin", password: "admin", hc: srv.Client()}
	resp := c.do(t, http.MethodPost, "/restconf/data/example-system:system?depth=1",
		"application/yang-data+json", "application/yang-data+xml", []byte(`{"x":1}`))
	assertStatus(t, resp, http.StatusOK)
	if gotUser != "admin" || gotPass != "admin" || gotAuth == "" {
		t.Fatalf("basic auth = %q/%q header=%q", gotUser, gotPass, gotAuth)
	}
	if method != http.MethodPost || path != "/restconf/data/example-system:system?depth=1" {
		t.Fatalf("request = %s %s", method, path)
	}
	if gotAccept != "application/yang-data+xml" || gotCT != "application/yang-data+json" || body != `{"x":1}` {
		t.Fatalf("headers/body = accept:%q ct:%q body:%q", gotAccept, gotCT, body)
	}
	if parseJSONBody(t, resp)["ok"] != true {
		t.Fatalf("parsed body = %q", resp.Body)
	}

	// Without auth no Authorization header is sent.
	gotAuth = ""
	_ = c.doNoAuth(t, http.MethodGet, "/restconf/data", "", "", nil)
	if gotAuth != "" {
		t.Fatalf("doNoAuth sent Authorization %q", gotAuth)
	}
}
