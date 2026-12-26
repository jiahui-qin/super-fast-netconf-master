package netconf

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// NETCONF / YANG XML namespaces used by the wire protocol.
const (
	xmlnsBase10              = "urn:ietf:params:xml:ns:netconf:base:1.0"
	xmlnsBase11              = "urn:ietf:params:xml:ns:netconf:base:1.1"
	xmlnsNotification        = "urn:ietf:params:xml:ns:netconf:notification:1.0"
	xmlnsMonitoring          = "urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring"
	xmlnsYangAction          = "urn:ietf:params:xml:ns:yang:1"
	xmlnsNetconfNotification = "urn:ietf:params:xml:ns:yang:ietf-netconf-notifications"
	xmlnsXML                 = "http://www.w3.org/XML/1998/namespace"
	xmlnsNS                  = "http://www.w3.org/2000/xmlns/"
)

// xmlAttr is a namespace-resolved attribute (xmlns declarations are stripped).
type xmlAttr struct {
	Space string // namespace URI, or "" for an unqualified attribute
	Local string
	Value string
}

type xmlDecl struct {
	prefix string // "" is the default namespace
	uri    string
}

// xmlNode is a lightweight, offset-preserving XML DOM node produced by
// parseXML. It exists so NETCONF can resolve namespaces strictly (unbound
// prefixes are malformed XML), keep raw byte slices for nested elements and
// re-serialize self-contained payloads for api.Codec / ParseSubtreeFilter.
type xmlNode struct {
	Space        string // namespace URI ("" when unqualified)
	Local        string
	Attrs        []xmlAttr
	Children     []*xmlNode
	Text         string // concatenated character data, not trimmed
	HasNonWSText bool
	Raw          []byte // raw input bytes of this element (may be nil for synthesized nodes)
	decls        []xmlDecl
	parent       *xmlNode
}

// attr returns the value of an unqualified attribute with local name local.
func (n *xmlNode) attr(local string) (string, bool) {
	if n == nil {
		return "", false
	}
	for _, a := range n.Attrs {
		if a.Space == "" && a.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

// child returns the first direct child element with local name local in a
// protocol namespace (base 1.0/1.1, notification, monitoring or none).
func (n *xmlNode) child(local string) *xmlNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Local == local && isProtoSpace(c.Space) {
			return c
		}
	}
	return nil
}

func isProtoSpace(space string) bool {
	return space == "" || space == xmlnsBase10 || space == xmlnsBase11 ||
		space == xmlnsNotification || space == xmlnsMonitoring
}

func (n *xmlNode) lookupPrefix(prefix string, extra []xmlDecl) (string, bool) {
	if prefix == "xml" {
		return xmlnsXML, true
	}
	for i := len(extra) - 1; i >= 0; i-- {
		if extra[i].prefix == prefix {
			return extra[i].uri, true
		}
	}
	for cur := n; cur != nil; cur = cur.parent {
		for i := len(cur.decls) - 1; i >= 0; i-- {
			if cur.decls[i].prefix == prefix {
				return cur.decls[i].uri, true
			}
		}
	}
	return "", false
}

func isXMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func hasNonWS(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isXMLSpace(s[i]) {
			return true
		}
	}
	return false
}

// splitRawQName splits "prefix:local" or "local".
func splitRawQName(name string) (prefix, local string) {
	if i := strings.IndexByte(name, ':'); i >= 0 {
		return name[:i], name[i+1:]
	}
	return "", name
}

// rawTagName extracts the element name from a raw start tag slice starting
// with '<'.
func rawTagName(raw []byte) string {
	i := 1
	for i < len(raw) && isXMLSpace(raw[i]) {
		i++
	}
	start := i
	for i < len(raw) && !isXMLSpace(raw[i]) && raw[i] != '/' && raw[i] != '>' {
		i++
	}
	return string(raw[start:i])
}

// rawTagParts extracts the raw prefix and local name bytes from a start tag
// slice starting with '<'. It avoids allocating strings for unqualified names
// and lets callers compare the local name against the decoder's token name.
func rawTagParts(raw []byte) (prefix string, local []byte, ok bool) {
	i := 1
	for i < len(raw) && isXMLSpace(raw[i]) {
		i++
	}
	start := i
	for i < len(raw) && !isXMLSpace(raw[i]) && raw[i] != '/' && raw[i] != '>' {
		i++
	}
	if i == start {
		return "", nil, false
	}
	name := raw[start:i]
	for j := 0; j < len(name); j++ {
		if name[j] == ':' {
			return string(name[:j]), name[j+1:], true
		}
	}
	return "", name, true
}

func equalStringBytes(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		if b[i] != s[i] {
			return false
		}
	}
	return true
}

// maxXMLNodes bounds the number of start elements in one inbound NETCONF
// message. Without it, an 8 MiB payload of tiny elements could allocate
// hundreds of MB of xmlNode arena before structural validation rejects it.
const maxXMLNodes = 1 << 16

// xmlArena stores xmlNode values in fixed-size chunks so returned pointers
// stay stable without preallocating based on untrusted input's '<' count.
type xmlArena struct {
	blocks [][]xmlNode
	cur    []xmlNode
	n      int
}

func (a *xmlArena) alloc(local string, parent *xmlNode) (*xmlNode, bool) {
	if a.n >= maxXMLNodes {
		return nil, false
	}
	if len(a.cur) == cap(a.cur) {
		size := 32
		if a.n > 0 {
			size = cap(a.cur) * 2
			if size > 1024 {
				size = 1024
			}
		}
		a.cur = make([]xmlNode, 0, size)
		a.blocks = append(a.blocks, a.cur)
	}
	a.cur = append(a.cur, xmlNode{Local: local, parent: parent})
	a.n++
	return &a.cur[len(a.cur)-1], true
}

func tooManyXMLNodesErr() error {
	return fmt.Errorf("XML document exceeds the maximum of %d elements", maxXMLNodes)
}

// parseXML parses a complete XML document into a namespace-resolved DOM. It
// rejects DTD directives (no XXE), multiple roots, non-whitespace text outside
// the root and unbound namespace prefixes (including on attributes).
func parseXML(data []byte) (*xmlNode, error) {
	root, err := parseXMLFast(data)
	if err == nil {
		return root, nil
	}
	if !errors.Is(err, errFastFallback) {
		return nil, err
	}
	return parseXMLSlow(data)
}

func parseXMLSlow(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true

	var arena xmlArena
	var root *xmlNode
	var stackArr [8]*xmlNode
	stack := stackArr[:0]
	var startsArr [8]int64
	starts := startsArr[:0]
	var prefixesArr [8]string
	prefixes := prefixesArr[:0]
	rootClosed := false

	for {
		prev := dec.InputOffset()
		// RawToken skips the decoder's own namespace translation and element
		// matching; parseXML resolves namespaces strictly itself below and
		// checks end tags against the recorded start prefix/local name.
		tok, err := dec.RawToken()
		if err != nil {
			if err == io.EOF && root != nil && rootClosed && len(stack) == 0 {
				return root, nil
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if rootClosed {
				return nil, errors.New("multiple root elements")
			}
			var parent *xmlNode
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			node, ok := arena.alloc(t.Name.Local, parent)
			if !ok {
				return nil, tooManyXMLNodesErr()
			}
			cur := dec.InputOffset()
			rawStart := data[prev:cur]
			// Collect namespace declarations from this start tag.
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					node.decls = append(node.decls, xmlDecl{prefix: "", uri: a.Value})
				case a.Name.Space == "xmlns" || a.Name.Space == xmlnsNS:
					node.decls = append(node.decls, xmlDecl{prefix: a.Name.Local, uri: a.Value})
				}
			}
			// Resolve the element's namespace from the raw prefix (Go leaves an
			// unbound prefix in t.Name.Space; raw parsing distinguishes an
			// unbound prefix from a real namespace URI).
			prefix, rawLocal, rawOK := rawTagParts(rawStart)
			if !rawOK {
				return nil, errors.New("malformed element name")
			}
			if len(rawLocal) > 0 && !equalStringBytes(rawLocal, t.Name.Local) {
				return nil, fmt.Errorf("malformed element name %q", string(rawLocal))
			}
			if t.Name.Space != prefix {
				return nil, fmt.Errorf("malformed element name %q", string(rawLocal))
			}
			if prefix != "" {
				uri, ok := node.lookupPrefix(prefix, node.decls)
				if !ok || uri == "" {
					return nil, fmt.Errorf("unbound namespace prefix %q", prefix)
				}
				node.Space = uri
			} else {
				uri, _ := node.lookupPrefix("", node.decls)
				node.Space = uri
			}
			// Resolve non-xmlns attributes. RawToken leaves the raw prefix in
			// Name.Space; resolve it against the in-scope declarations.
			for _, a := range t.Attr {
				if (a.Name.Space == "" && a.Name.Local == "xmlns") || a.Name.Space == "xmlns" || a.Name.Space == xmlnsNS {
					continue
				}
				space := ""
				if a.Name.Space != "" {
					if a.Name.Space == "xml" {
						space = xmlnsXML
					} else {
						uri, ok := node.lookupPrefix(a.Name.Space, node.decls)
						if !ok {
							return nil, fmt.Errorf("unbound namespace prefix %q", a.Name.Space)
						}
						space = uri
					}
				}
				node.Attrs = append(node.Attrs, xmlAttr{Space: space, Local: a.Name.Local, Value: a.Value})
			}
			if parent == nil {
				if root != nil {
					return nil, errors.New("multiple root elements")
				}
				root = node
			} else {
				parent.Children = append(parent.Children, node)
			}
			if len(stack) == cap(stack) {
				ncap := cap(stack) * 2
				if ncap < 8 {
					ncap = 8
				}
				newStack := make([]*xmlNode, len(stack), ncap)
				copy(newStack, stack)
				stack = newStack
				newStarts := make([]int64, len(starts), ncap)
				copy(newStarts, starts)
				starts = newStarts
				newPrefixes := make([]string, len(prefixes), ncap)
				copy(newPrefixes, prefixes)
				prefixes = newPrefixes
			}
			stack = append(stack, node)
			starts = append(starts, prev)
			prefixes = append(prefixes, prefix)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, fmt.Errorf("unexpected end element </%s>", t.Name.Local)
			}
			top := stack[len(stack)-1]
			if top.Local != t.Name.Local || prefixes[len(prefixes)-1] != t.Name.Space {
				return nil, fmt.Errorf("mismatched end element </%s> for <%s>", t.Name.Local, top.Local)
			}
			top.Raw = data[starts[len(starts)-1]:dec.InputOffset()]
			stack = stack[:len(stack)-1]
			starts = starts[:len(starts)-1]
			prefixes = prefixes[:len(prefixes)-1]
			if len(stack) == 0 {
				rootClosed = true
			}
		case xml.CharData:
			if len(stack) == 0 {
				if hasNonWS(string(t)) {
					return nil, errors.New("text outside root element")
				}
				continue
			}
			top := stack[len(stack)-1]
			top.Text += string(t)
			if !top.HasNonWSText && hasNonWS(string(t)) {
				top.HasNonWSText = true
			}
		case xml.Comment, xml.ProcInst:
			// Ignored.
		case xml.Directive:
			return nil, errors.New("DTD/directives are not allowed")
		}
		if rootClosed && len(stack) == 0 {
			// Ensure no trailing non-whitespace content; let the decoder run to EOF.
			continue
		}
	}
}

// resolveAttrSpace resolves Go's xml attribute namespace value. Go resolves
// declared prefixes to their URI and leaves unbound prefixes as the prefix
// text; namespace names are URIs (contain ':' or '/'). Relative/prefix-like
// values are accepted only when declared in scope.
func resolveAttrSpace(n *xmlNode, space string) (string, error) {
	if space == "" || space == xmlnsXML {
		return space, nil
	}
	if strings.ContainsAny(space, ":/") {
		return space, nil
	}
	for _, d := range n.decls {
		if d.prefix == space || d.uri == space {
			return space, nil
		}
	}
	for cur := n.parent; cur != nil; cur = cur.parent {
		for _, d := range cur.decls {
			if d.prefix == space || d.uri == space {
				return space, nil
			}
		}
	}
	return "", fmt.Errorf("unbound namespace prefix %q", space)
}

// standaloneXML serializes n into self-contained XML (all namespaces declared
// on each element), preserving element/attribute namespaces, attributes and
// text content. Protocol data elements are re-serialized with their resolved
// namespaces so the api.Codec and ParseSubtreeFilter never depend on xmlns
// declarations hoisted onto an enclosing <rpc>.
func standaloneXML(n *xmlNode) []byte {
	if n == nil {
		return nil
	}
	b := make([]byte, 0, 256)
	// Preserve every in-scope prefixed namespace binding from ancestors on the
	// serialized root so lexical values (identityref, instance-identifier) in
	// element text keep resolving the prefixes written by the client.
	var inherited []xmlDecl
	if n.parent != nil {
		seen := make(map[string]bool)
		var chain []*xmlNode
		for cur := n.parent; cur != nil; cur = cur.parent {
			chain = append(chain, cur)
		}
		// Walk outermost -> innermost so inner declarations win.
		bindings := make(map[string]string)
		for i := len(chain) - 1; i >= 0; i-- {
			for _, d := range chain[i].decls {
				if d.prefix == "" {
					continue
				}
				bindings[d.prefix] = d.uri
				seen[d.prefix] = true
			}
		}
		if len(seen) > 0 {
			prefixes := make([]string, 0, len(seen))
			for p := range seen {
				prefixes = append(prefixes, p)
			}
			sort.Strings(prefixes)
			for _, p := range prefixes {
				inherited = append(inherited, xmlDecl{prefix: p, uri: bindings[p]})
			}
		}
	}
	b = appendXMLNode(b, n, inherited)
	return b
}

// appendXMLNode serializes n with its own namespace declarations plus every
// prefixed declaration originally present on n (so values in child text keep
// their prefix bindings). inherited carries ancestor bindings for the root.
func appendXMLNode(b []byte, n *xmlNode, inherited []xmlDecl) []byte {
	b = append(b, '<')
	b = append(b, n.Local...)
	b = append(b, ` xmlns="`...)
	b = appendXMLAttrValue(b, n.Space)
	b = append(b, '"')

	// Effective prefixed declarations emitted on this element: inherited (root
	// only) overridden by n's own declarations.
	declared := make(map[string]string, len(inherited)+len(n.decls))
	order := make([]string, 0, len(inherited)+len(n.decls))
	addDecl := func(prefix, uri string) {
		if prefix == "" {
			return
		}
		if _, ok := declared[prefix]; !ok {
			order = append(order, prefix)
		}
		declared[prefix] = uri
	}
	for _, d := range inherited {
		addDecl(d.prefix, d.uri)
	}
	for _, d := range n.decls {
		addDecl(d.prefix, d.uri)
	}
	// Assign prefixes for namespaced attributes, reusing preserved bindings.
	uriPrefix := make(map[string]string, 2)
	usedPrefix := make(map[string]bool, len(declared))
	for p := range declared {
		usedPrefix[p] = true
	}
	for uri, p := range declared {
		if p != "" {
			if _, ok := uriPrefix[uri]; !ok {
				uriPrefix[uri] = p
			}
		}
	}
	next := 0
	for _, a := range n.Attrs {
		if a.Space == "" || a.Space == xmlnsXML {
			continue
		}
		if _, ok := uriPrefix[a.Space]; ok {
			continue
		}
		p := ""
		if a.Space == xmlnsBase10 || a.Space == xmlnsBase11 {
			if !usedPrefix["nc"] {
				p = "nc"
			}
		}
		if p == "" {
			for {
				p = fmt.Sprintf("p%d", next)
				next++
				if !usedPrefix[p] {
					break
				}
			}
		}
		uriPrefix[a.Space] = p
		usedPrefix[p] = true
		declared[p] = a.Space
		order = append(order, p)
	}
	for _, p := range order {
		b = append(b, ` xmlns:`...)
		b = append(b, p...)
		b = append(b, '=', '"')
		b = appendXMLAttrValue(b, declared[p])
		b = append(b, '"')
	}
	for _, a := range n.Attrs {
		b = append(b, ' ')
		if a.Space == "" {
			b = append(b, a.Local...)
		} else if a.Space == xmlnsXML {
			b = append(b, "xml:"...)
			b = append(b, a.Local...)
		} else {
			b = append(b, uriPrefix[a.Space]...)
			b = append(b, ':')
			b = append(b, a.Local...)
		}
		b = append(b, '=', '"')
		b = appendXMLAttrValue(b, a.Value)
		b = append(b, '"')
	}
	if len(n.Children) == 0 && n.Text == "" {
		return append(b, '/', '>')
	}
	b = append(b, '>')
	if n.Text != "" {
		b = appendXMLText(b, n.Text)
	}
	for _, c := range n.Children {
		b = appendXMLNode(b, c, nil)
	}
	b = append(b, '<', '/')
	b = append(b, n.Local...)
	b = append(b, '>')
	return b
}

// appendXMLText escapes character data for XML element content.
func appendXMLText(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			dst = append(dst, "&amp;"...)
		case '<':
			dst = append(dst, "&lt;"...)
		case '>':
			dst = append(dst, "&gt;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

// appendXMLAttrValue escapes a value for a double-quoted XML attribute.
func appendXMLAttrValue(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			dst = append(dst, "&amp;"...)
		case '<':
			dst = append(dst, "&lt;"...)
		case '>':
			dst = append(dst, "&gt;"...)
		case '"':
			dst = append(dst, "&quot;"...)
		case '\t':
			dst = append(dst, "&#9;"...)
		case '\n':
			dst = append(dst, "&#10;"...)
		case '\r':
			dst = append(dst, "&#13;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

func xmlEscapeText(s string) string {
	return string(appendXMLText(nil, s))
}

func xmlEscapeAttr(s string) string {
	return string(appendXMLAttrValue(nil, s))
}

// extractMessageID makes a best-effort pass over (possibly truncated) message
// bytes to find the rpc message-id attribute. It returns "" when unavailable.
func extractMessageID(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok {
			if se.Name.Local != "rpc" {
				return ""
			}
			for _, a := range se.Attr {
				if a.Name.Space == "" && a.Name.Local == "message-id" {
					return a.Value
				}
			}
			return ""
		}
	}
}

func isXMLName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c == '_' || c == '-' || c == '.' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (i > 0 && c >= '0' && c <= '9')
		if !ok {
			return false
		}
	}
	return true
}
