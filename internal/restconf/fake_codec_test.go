package restconf

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// fakeCodec is a test implementation of api.Codec sufficient for RESTCONF
// tests: JSON (RFC 7951 subset) and XML (RFC 7950 subset) driven by the test
// schema, delegating all scalar parsing to internal/value. It deliberately
// leaves EncodeErrors failing so tests exercise RESTCONF's fallback encoder
// and can verify codec delegation separately.
type fakeCodec struct {
	schema *model.Schema
}

var _ api.Codec = (*fakeCodec)(nil)

var errFakeEncodeErrors = errors.New("fake codec: EncodeErrors not implemented")

func newFakeCodec(schema *model.Schema) *fakeCodec { return &fakeCodec{schema: schema} }

func (c *fakeCodec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	return nil, errFakeEncodeErrors
}

func codecMalformed(msg string) *model.Error {
	return model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, msg)
}

func codecApp(tag model.ErrorTag, msg string) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, msg)
}

func (c *fakeCodec) DecodeTree(data []byte, enc model.Encoding, opts api.DecodeOptions) (*model.Tree, error) {
	if enc == model.EncodingXML {
		return c.decodeXMLTree(data, opts.Wrapper)
	}
	return c.decodeJSONTree(data)
}

func (c *fakeCodec) DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, error) {
	if def == nil {
		return nil, codecApp(model.TagBadElement, "nil schema node")
	}
	if enc == model.EncodingXML {
		return c.decodeXMLNode(data, def)
	}
	return c.decodeJSONNode(data, def)
}

func (c *fakeCodec) EncodeTree(tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if tree == nil || tree.Root == nil {
		if enc == model.EncodingXML {
			return nil, nil
		}
		return []byte("{}"), nil
	}
	if enc == model.EncodingXML {
		var b []byte
		for _, n := range c.orderedTop(tree.Root) {
			c.encodeNodeXML(&b, n, "")
		}
		return b, nil
	}
	return c.encodeTreeJSON(tree)
}

func (c *fakeCodec) EncodeNode(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if node == nil {
		return nil, codecApp(model.TagBadElement, "nil node")
	}
	if enc == model.EncodingXML {
		var b []byte
		c.encodeNodeXML(&b, node, "")
		return b, nil
	}
	return c.encodeNodeJSON(node)
}

func (c *fakeCodec) AppendTree(dst []byte, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	b, err := c.EncodeTree(tree, enc, opts)
	if err != nil {
		return dst, err
	}
	return append(dst, b...), nil
}

func (c *fakeCodec) AppendNode(dst []byte, node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	b, err := c.EncodeNode(node, enc, opts)
	if err != nil {
		return dst, err
	}
	return append(dst, b...), nil
}

func (c *fakeCodec) EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) error {
	b, err := c.EncodeTree(tree, enc, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func (c *fakeCodec) EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts api.EncodeOptions) error {
	b, err := c.EncodeNode(node, enc, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// --- JSON encoding ---

func (c *fakeCodec) orderedTop(root *model.Node) []*model.Node {
	return c.orderedNodes(root, c.schema.Data)
}

func (c *fakeCodec) orderedNodes(parent *model.Node, decl []*model.SchemaNode) []*model.Node {
	out := make([]*model.Node, 0, len(parent.Children))
	seen := make(map[model.QName]bool, len(parent.Children))
	for _, d := range decl {
		if ch := parent.Children[d.QName]; ch != nil {
			out = append(out, ch)
			seen[d.QName] = true
		}
	}
	var extra []*model.Node
	for k, ch := range parent.Children {
		if !seen[k] && ch != nil {
			extra = append(extra, ch)
		}
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].QName.String() < extra[j].QName.String() })
	return append(out, extra...)
}

func memberName(q model.QName, parentModule string) string {
	if parentModule == "" || q.Module != parentModule {
		return q.String()
	}
	return q.Name
}

func (c *fakeCodec) encodeTreeJSON(tree *model.Tree) ([]byte, error) {
	obj := make(map[string]interface{}, len(tree.Root.Children))
	for _, n := range c.orderedTop(tree.Root) {
		obj[n.QName.String()] = c.encodeNodeValue(n)
	}
	return json.Marshal(obj)
}

func (c *fakeCodec) encodeNodeJSON(n *model.Node) ([]byte, error) {
	obj := make(map[string]interface{}, 1)
	if n.Def != nil && (n.Def.Kind == model.SchemaInput || n.Def.Kind == model.SchemaOutput) {
		obj[n.Def.QName.String()] = c.encodeContainerChildren(n, n.Def.QName.Module)
	} else if n.Kind == model.NodeListEntry {
		obj[n.QName.String()] = []interface{}{c.encodeContainerChildren(n, n.QName.Module)}
	} else {
		obj[n.QName.String()] = c.encodeNodeValue(n)
	}
	return json.Marshal(obj)
}

func (c *fakeCodec) encodeNodeValue(n *model.Node) interface{} {
	switch n.Kind {
	case model.NodeContainer, model.NodeListEntry:
		return c.encodeContainerChildren(n, n.QName.Module)
	case model.NodeList:
		arr := make([]interface{}, 0, len(n.Entries))
		for _, e := range n.Entries {
			arr = append(arr, c.encodeContainerChildren(e, n.QName.Module))
		}
		return arr
	case model.NodeLeaf:
		return encodeJSONScalar(n.Value)
	case model.NodeLeafList:
		arr := make([]interface{}, 0, len(n.Values))
		for _, v := range n.Values {
			arr = append(arr, encodeJSONScalar(v))
		}
		return arr
	case model.NodeAnyData, model.NodeAnyXML:
		if len(n.Raw) > 0 {
			if v, err := decodeJSONValue(n.Raw); err == nil {
				return v
			}
			return string(n.Raw)
		}
		return nil
	}
	return nil
}

func encodeJSONScalar(v model.Value) interface{} {
	if v.Kind.IsNumber() {
		return json.Number(v.Str)
	}
	switch v.Kind {
	case model.KindBool:
		return v.Str == "true"
	case model.KindEmpty:
		return []interface{}{nil}
	default:
		return v.Str
	}
}

func (c *fakeCodec) encodeContainerChildren(n *model.Node, parentModule string) map[string]interface{} {
	var decl []*model.SchemaNode
	if n.Def != nil {
		decl = n.Def.Children
	}
	children := c.orderedNodes(n, decl)
	obj := make(map[string]interface{}, len(children))
	for _, ch := range children {
		obj[memberName(ch.QName, parentModule)] = c.encodeNodeValue(ch)
	}
	return obj
}

// --- XML encoding ---

func (c *fakeCodec) namespaceOf(module string) string {
	if m := c.schema.Module(module); m != nil {
		return m.Namespace
	}
	return ""
}

func (c *fakeCodec) encodeNodeXML(b *[]byte, n *model.Node, parentModule string) {
	switch n.Kind {
	case model.NodeList:
		for _, e := range n.Entries {
			c.encodeNodeXML(b, e, parentModule)
		}
		return
	case model.NodeLeafList:
		for _, v := range n.Values {
			c.encodeXMLElement(b, n.QName, n.Def, parentModule, v, nil)
		}
		return
	case model.NodeListEntry:
		c.encodeXMLElement(b, n.QName, n.Def, parentModule, model.Value{}, n)
		return
	case model.NodeContainer:
		q := n.QName
		if n.Def != nil && (n.Def.Kind == model.SchemaInput || n.Def.Kind == model.SchemaOutput) {
			q = n.Def.QName
		}
		c.encodeXMLElement(b, q, n.Def, parentModule, model.Value{}, n)
		return
	case model.NodeLeaf:
		c.encodeXMLElement(b, n.QName, n.Def, parentModule, n.Value, nil)
		return
	case model.NodeAnyData, model.NodeAnyXML:
		c.encodeXMLElement(b, n.QName, n.Def, parentModule, model.Value{}, n)
		return
	}
}

func (c *fakeCodec) encodeXMLElement(b *[]byte, q model.QName, def *model.SchemaNode, parentModule string, v model.Value, n *model.Node) {
	name := q.Name
	module := q.Module
	*b = append(*b, '<')
	*b = append(*b, name...)
	if parentModule == "" || module != parentModule {
		if ns := c.namespaceOf(module); ns != "" {
			*b = append(*b, ` xmlns="`...)
			*b = appendXMLEscaped(*b, ns)
			*b = append(*b, '"')
		}
	}
	if n == nil {
		if v.Kind == model.KindEmpty {
			*b = append(*b, "/>"...)
			return
		}
		*b = append(*b, '>')
		*b = appendXMLEscaped(*b, v.Str)
		*b = append(*b, '<', '/')
		*b = append(*b, name...)
		*b = append(*b, '>')
		return
	}
	if n.Kind == model.NodeAnyData || n.Kind == model.NodeAnyXML {
		*b = append(*b, '>')
		if n.RawFormat == model.EncodingJSON {
			*b = appendXMLEscaped(*b, string(n.Raw))
		} else {
			*b = append(*b, n.Raw...)
		}
		*b = append(*b, '<', '/')
		*b = append(*b, name...)
		*b = append(*b, '>')
		return
	}
	*b = append(*b, '>')
	var decl []*model.SchemaNode
	if def != nil {
		decl = def.Children
	}
	childModule := module
	if n.Def != nil && (n.Def.Kind == model.SchemaInput || n.Def.Kind == model.SchemaOutput) {
		childModule = n.Def.QName.Module
	}
	for _, ch := range c.orderedNodes(n, decl) {
		c.encodeNodeXML(b, ch, childModule)
	}
	*b = append(*b, '<', '/')
	*b = append(*b, name...)
	*b = append(*b, '>')
}

// --- JSON decoding ---

func decodeJSONValue(data []byte) (interface{}, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing data after JSON value")
	}
	return v, nil
}

func splitMember(k string) (mod, name string, hasMod bool) {
	if i := strings.IndexByte(k, ':'); i >= 0 {
		return k[:i], k[i+1:], true
	}
	return "", k, false
}

func (c *fakeCodec) decodeJSONTree(data []byte) (*model.Tree, error) {
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, codecMalformed("invalid JSON: " + err.Error())
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, codecMalformed("JSON document must be an object")
	}
	t := model.NewTree()
	for k, val := range m {
		mod, name, hasMod := splitMember(k)
		if !hasMod || mod == "" {
			return nil, codecMalformed("top-level JSON member must be module-qualified")
		}
		q := model.QName{Module: mod, Name: name}
		def := c.schema.DataIndex[q]
		if def == nil {
			if c.schema.Module(mod) == nil {
				return nil, codecApp(model.TagUnknownNamespace, "unknown module "+mod)
			}
			return nil, codecApp(model.TagUnknownElement, "unknown element "+q.String())
		}
		n, nerr := c.decodeJSONNodeForDef(def, val)
		if nerr != nil {
			return nil, nerr
		}
		t.Root.Children[q] = n
	}
	return t, nil
}

func (c *fakeCodec) decodeJSONNodeForDef(def *model.SchemaNode, v interface{}) (*model.Node, error) {
	switch def.Kind {
	case model.SchemaContainer:
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil, codecApp(model.TagBadElement, fmt.Sprintf("%s must be an object", def.QName))
		}
		children, err := c.decodeJSONChildren(def, m)
		if err != nil {
			return nil, err
		}
		n := model.NewContainer(def.QName)
		n.Def = def
		n.Children = children
		return n, nil
	case model.SchemaList:
		arr, ok := v.([]interface{})
		if !ok {
			return nil, codecApp(model.TagBadElement, fmt.Sprintf("%s must be an array", def.QName))
		}
		list := model.NewList(def.QName)
		list.Def = def
		for _, item := range arr {
			m, ok := item.(map[string]interface{})
			if !ok {
				return nil, codecApp(model.TagBadElement, fmt.Sprintf("%s entry must be an object", def.QName))
			}
			children, err := c.decodeJSONChildren(def, m)
			if err != nil {
				return nil, err
			}
			ent := model.NewListEntry(def.QName)
			ent.Def = def
			ent.Children = children
			list.Entries = append(list.Entries, ent)
		}
		return list, nil
	case model.SchemaLeaf:
		val, err := c.decodeJSONScalar(def, v)
		if err != nil {
			return nil, err
		}
		n := model.NewLeaf(def.QName, val)
		n.Def = def
		return n, nil
	case model.SchemaLeafList:
		arr, ok := v.([]interface{})
		if !ok {
			return nil, codecApp(model.TagBadElement, fmt.Sprintf("%s must be an array", def.QName))
		}
		ll := model.NewLeafList(def.QName)
		ll.Def = def
		ll.Values = make([]model.Value, 0, len(arr))
		for _, item := range arr {
			val, err := c.decodeJSONScalar(def, item)
			if err != nil {
				return nil, err
			}
			ll.Values = append(ll.Values, val)
		}
		return ll, nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, codecMalformed("invalid anydata")
		}
		var n *model.Node
		if def.Kind == model.SchemaAnyData {
			n = model.NewAnyData(def.QName, raw, model.EncodingJSON)
		} else {
			n = model.NewAnyXML(def.QName, raw, model.EncodingJSON)
		}
		n.Def = def
		return n, nil
	default:
		return nil, codecApp(model.TagBadElement, fmt.Sprintf("unsupported schema kind %s", def.Kind))
	}
}

func (c *fakeCodec) decodeJSONChildren(def *model.SchemaNode, m map[string]interface{}) (map[model.QName]*model.Node, error) {
	children := make(map[model.QName]*model.Node, len(m))
	for k, v := range m {
		mod, name, hasMod := splitMember(k)
		var q model.QName
		if hasMod {
			q = model.QName{Module: mod, Name: name}
		} else {
			q = model.QName{Module: def.QName.Module, Name: name}
		}
		cdef := def.Child(q)
		if cdef == nil {
			if hasMod && c.schema.Module(mod) == nil {
				return nil, codecApp(model.TagUnknownNamespace, "unknown module "+mod)
			}
			return nil, codecApp(model.TagUnknownElement, fmt.Sprintf("unknown element %s in %s", q, def.QName))
		}
		if _, dup := children[q]; dup {
			return nil, codecMalformed("duplicate member " + k)
		}
		ch, err := c.decodeJSONNodeForDef(cdef, v)
		if err != nil {
			return nil, err
		}
		children[q] = ch
	}
	return children, nil
}

func (c *fakeCodec) decodeJSONScalar(def *model.SchemaNode, v interface{}) (model.Value, error) {
	var kind value.JSONKind
	var token string
	switch tv := v.(type) {
	case json.Number:
		kind = value.JSONNumber
		token = tv.String()
	case string:
		kind = value.JSONString
		token = tv
	case bool:
		kind = value.JSONBool
		if tv {
			token = "true"
		} else {
			token = "false"
		}
	case nil:
		kind = value.JSONNull
	case []interface{}:
		if len(tv) == 1 && tv[0] == nil {
			kind = value.JSONNull
			break
		}
		return model.Value{}, codecApp(model.TagInvalidValue, fmt.Sprintf("invalid value for %s", def.QName))
	default:
		return model.Value{}, codecApp(model.TagInvalidValue, fmt.Sprintf("invalid value for %s", def.QName))
	}
	mv, verr := value.ParseJSON(c.schema, def.Type, kind, token)
	if verr != nil {
		return model.Value{}, verr
	}
	return mv, nil
}

func (c *fakeCodec) decodeJSONNode(data []byte, def *model.SchemaNode) (*model.Node, error) {
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, codecMalformed("invalid JSON: " + err.Error())
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, codecMalformed("JSON document must be an object")
	}
	if len(m) != 1 {
		return nil, codecApp(model.TagBadElement, "operation body must contain exactly one wrapper member")
	}
	for k, val := range m {
		mod, name, hasMod := splitMember(k)
		var q model.QName
		if hasMod {
			q = model.QName{Module: mod, Name: name}
		} else {
			q = model.QName{Module: def.QName.Module, Name: name}
		}
		if q != def.QName {
			return nil, codecApp(model.TagBadElement, fmt.Sprintf("body root %s does not match %s", q, def.QName))
		}
		if def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput {
			inner, ok := val.(map[string]interface{})
			if !ok {
				return nil, codecApp(model.TagBadElement, "input/output must be an object")
			}
			children, err := c.decodeJSONChildren(def, inner)
			if err != nil {
				return nil, err
			}
			n := model.NewContainer(def.QName)
			n.Def = def
			n.Children = children
			return n, nil
		}
		return c.decodeJSONNodeForDef(def, val)
	}
	return nil, codecApp(model.TagBadElement, "empty operation body")
}

// --- XML decoding ---

type xmlElem struct {
	name     xml.Name
	text     string
	children []*xmlElem
}

func parseXMLDOM(data []byte) (*xmlElem, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var stack []*xmlElem
	var root *xmlElem
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			e := &xmlElem{name: t.Name}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("multiple root elements")
				}
				root = e
			} else {
				stack[len(stack)-1].children = append(stack[len(stack)-1].children, e)
			}
			stack = append(stack, e)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, errors.New("unexpected end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
	if root == nil {
		return nil, errors.New("empty XML document")
	}
	if len(stack) != 0 {
		return nil, errors.New("unclosed XML element")
	}
	if strings.TrimSpace(root.text) != "" && len(root.children) > 0 {
		// Mixed content is not modeled for containers; ignore whitespace only.
	}
	return root, nil
}

func (c *fakeCodec) moduleForNS(ns string) (string, error) {
	if ns == "" {
		return "", codecApp(model.TagUnknownNamespace, "unqualified XML element")
	}
	for _, m := range c.schema.Modules {
		if m.Namespace == ns {
			return m.Name, nil
		}
	}
	return "", codecApp(model.TagUnknownNamespace, "unknown XML namespace "+ns)
}

func (c *fakeCodec) decodeXMLTree(data []byte, wrapper bool) (*model.Tree, error) {
	root, err := parseXMLDOM(data)
	if err != nil {
		return nil, codecMalformed("invalid XML: " + err.Error())
	}
	t := model.NewTree()
	if wrapper {
		if root.name.Local != "data" {
			return nil, codecMalformed("wrapper element must be <data>")
		}
		for _, ce := range root.children {
			mod, merr := c.moduleForNS(ce.name.Space)
			if merr != nil {
				return nil, merr
			}
			q := model.QName{Module: mod, Name: ce.name.Local}
			def := c.schema.DataIndex[q]
			if def == nil {
				return nil, codecApp(model.TagUnknownElement, "unknown element "+q.String())
			}
			ch, cerr := c.decodeXMLElement(def, ce)
			if cerr != nil {
				return nil, cerr
			}
			if ex := t.Root.Children[q]; ex != nil {
				if ex.Kind == model.NodeList && ch.Kind == model.NodeList {
					ex.Entries = append(ex.Entries, ch.Entries...)
					continue
				}
				if ex.Kind == model.NodeLeafList && ch.Kind == model.NodeLeafList {
					ex.Values = append(ex.Values, ch.Values...)
					continue
				}
				return nil, codecMalformed("duplicate top-level element " + q.String())
			}
			t.Root.Children[q] = ch
		}
		return t, nil
	}
	mod, merr := c.moduleForNS(root.name.Space)
	if merr != nil {
		return nil, merr
	}
	q := model.QName{Module: mod, Name: root.name.Local}
	def := c.schema.DataIndex[q]
	if def == nil {
		return nil, codecApp(model.TagUnknownElement, "unknown element "+q.String())
	}
	n, nerr := c.decodeXMLElement(def, root)
	if nerr != nil {
		return nil, nerr
	}
	t.Root.Children[q] = n
	return t, nil
}

func (c *fakeCodec) decodeXMLNode(data []byte, def *model.SchemaNode) (*model.Node, error) {
	root, err := parseXMLDOM(data)
	if err != nil {
		return nil, codecMalformed("invalid XML: " + err.Error())
	}
	if root.name.Local != def.QName.Name {
		return nil, codecApp(model.TagBadElement, fmt.Sprintf("body root <%s> does not match %s", root.name.Local, def.QName))
	}
	if def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput {
		n := model.NewContainer(def.QName)
		n.Def = def
		if err := c.decodeXMLChildrenInto(n, def, root); err != nil {
			return nil, err
		}
		return n, nil
	}
	if root.name.Space != "" {
		mod, merr := c.moduleForNS(root.name.Space)
		if merr != nil {
			return nil, merr
		}
		if mod != def.QName.Module {
			return nil, codecApp(model.TagBadElement, fmt.Sprintf("body root namespace module %s does not match %s", mod, def.QName.Module))
		}
	}
	return c.decodeXMLElement(def, root)
}

func (c *fakeCodec) decodeXMLElement(def *model.SchemaNode, elem *xmlElem) (*model.Node, error) {
	if elem.name.Local != def.QName.Name {
		return nil, codecApp(model.TagBadElement, fmt.Sprintf("element <%s> does not match %s", elem.name.Local, def.QName))
	}
	switch def.Kind {
	case model.SchemaContainer:
		n := model.NewContainer(def.QName)
		n.Def = def
		if err := c.decodeXMLChildrenInto(n, def, elem); err != nil {
			return nil, err
		}
		return n, nil
	case model.SchemaList:
		list := model.NewList(def.QName)
		list.Def = def
		ent := model.NewListEntry(def.QName)
		ent.Def = def
		if err := c.decodeXMLChildrenInto(ent, def, elem); err != nil {
			return nil, err
		}
		list.Entries = append(list.Entries, ent)
		return list, nil
	case model.SchemaLeaf:
		v, verr := value.Parse(c.schema, def.Type, elem.text)
		if verr != nil {
			return nil, verr
		}
		n := model.NewLeaf(def.QName, v)
		n.Def = def
		return n, nil
	case model.SchemaLeafList:
		v, verr := value.Parse(c.schema, def.Type, elem.text)
		if verr != nil {
			return nil, verr
		}
		n := model.NewLeafList(def.QName, v)
		n.Def = def
		return n, nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		var n *model.Node
		if def.Kind == model.SchemaAnyData {
			n = model.NewAnyData(def.QName, []byte(elem.text), model.EncodingXML)
		} else {
			n = model.NewAnyXML(def.QName, []byte(elem.text), model.EncodingXML)
		}
		n.Def = def
		return n, nil
	default:
		return nil, codecApp(model.TagBadElement, fmt.Sprintf("unsupported schema kind %s", def.Kind))
	}
}

func (c *fakeCodec) decodeXMLChildrenInto(parentNode *model.Node, parentDef *model.SchemaNode, elem *xmlElem) error {
	for _, ce := range elem.children {
		mod, merr := c.moduleForNS(ce.name.Space)
		if merr != nil {
			return merr
		}
		q := model.QName{Module: mod, Name: ce.name.Local}
		cdef := parentDef.Child(q)
		if cdef == nil {
			return codecApp(model.TagUnknownElement, fmt.Sprintf("unknown element %s in %s", q, parentDef.QName))
		}
		ch, err := c.decodeXMLElement(cdef, ce)
		if err != nil {
			return err
		}
		if ex := parentNode.Children[q]; ex != nil {
			if ex.Kind == model.NodeList && ch.Kind == model.NodeList {
				ex.Entries = append(ex.Entries, ch.Entries...)
				continue
			}
			if ex.Kind == model.NodeLeafList && ch.Kind == model.NodeLeafList {
				ex.Values = append(ex.Values, ch.Values...)
				continue
			}
			return codecMalformed("duplicate element " + q.String())
		}
		parentNode.Children[q] = ch
	}
	return nil
}
