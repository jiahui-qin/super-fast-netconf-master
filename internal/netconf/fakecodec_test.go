package netconf

import (
	"fmt"
	"io"
	"sort"
	"sync/atomic"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// fakeCodec is a compact test-only api.Codec implementation: it decodes and
// encodes XML using the package's DOM parser/serializer and value.Parse so
// NETCONF operation tests can run end-to-end without the real codec (W3).
type fakeCodec struct {
	schema     *model.Schema
	nsToModule map[string]string
	moduleToNS map[string]string
	large      atomic.Bool
}

var _ api.Codec = (*fakeCodec)(nil)

func newFakeCodec(schema *model.Schema) *fakeCodec {
	c := &fakeCodec{
		schema:     schema,
		nsToModule: buildNamespaceIndex(schema),
		moduleToNS: make(map[string]string),
	}
	for _, m := range schema.Modules {
		if m != nil && m.Name != "" && m.Namespace != "" {
			c.moduleToNS[m.Name] = m.Namespace
		}
	}
	return c
}

func (c *fakeCodec) domQName(n *xmlNode) (model.QName, *model.Error) {
	mod, ok := c.nsToModule[n.Space]
	if !ok {
		return model.QName{}, model.NewError(model.ErrorTypeApplication, model.TagUnknownNamespace,
			fmt.Sprintf("unknown namespace %q", n.Space))
	}
	return model.QName{Module: mod, Name: n.Local}, nil
}

func (c *fakeCodec) nodeOp(dom *xmlNode, editAttrs bool) (model.EditOp, *model.Error) {
	for _, a := range dom.Attrs {
		if a.Space == xmlnsXML {
			continue
		}
		if a.Local == "operation" && (a.Space == xmlnsBase10 || a.Space == xmlnsBase11) {
			if !editAttrs {
				return model.OpNone, model.NewError(model.ErrorTypeApplication, model.TagUnknownAttribute,
					"nc:operation is not allowed here")
			}
			switch a.Value {
			case "merge":
				return model.OpMerge, nil
			case "replace":
				return model.OpReplace, nil
			case "create":
				return model.OpCreate, nil
			case "delete":
				return model.OpDelete, nil
			case "remove":
				return model.OpRemove, nil
			default:
				return model.OpNone, model.NewError(model.ErrorTypeApplication, model.TagBadAttribute,
					"invalid nc:operation "+a.Value)
			}
		}
		return model.OpNone, model.NewError(model.ErrorTypeApplication, model.TagUnknownAttribute,
			"unknown attribute "+a.Local)
	}
	return model.OpNone, nil
}

func (c *fakeCodec) DecodeTree(data []byte, enc model.Encoding, opts api.DecodeOptions) (*model.Tree, error) {
	if enc != model.EncodingXML {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported, "fake codec supports XML only")
	}
	root, err := parseXML(data)
	if err != nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, "malformed XML: "+err.Error())
	}
	tree := model.NewTree()
	if opts.Wrapper {
		if err := c.decodeTopChildren(tree.Root, root.Children, opts.EditAttrs); err != nil {
			return nil, err
		}
		return tree, nil
	}
	qn, qerr := c.domQName(root)
	if qerr != nil {
		return nil, qerr
	}
	def := c.schema.RootData(qn)
	if def == nil {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown top-level element "+qn.String())
	}
	if err := c.decodeChildElement(tree.Root, def, root, opts.EditAttrs); err != nil {
		return nil, err
	}
	return tree, nil
}

func (c *fakeCodec) decodeTopChildren(parent *model.Node, children []*xmlNode, editAttrs bool) error {
	for _, ch := range children {
		qn, err := c.domQName(ch)
		if err != nil {
			return err
		}
		def := c.schema.RootData(qn)
		if def == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown top-level element "+qn.String())
		}
		if err := c.decodeChildElement(parent, def, ch, editAttrs); err != nil {
			return err
		}
	}
	return nil
}

func (c *fakeCodec) decodeChildElement(parent *model.Node, def *model.SchemaNode, dom *xmlNode, editAttrs bool) error {
	op, operr := c.nodeOp(dom, editAttrs)
	if operr != nil {
		return operr
	}
	switch def.Kind {
	case model.SchemaLeafList:
		n := parent.Children[def.QName]
		if n == nil {
			n = model.NewLeafList(def.QName)
			n.Def = def
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = n
		}
		if len(dom.Children) > 0 {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "leaf-list "+def.QName.String()+" must not have child elements")
		}
		if editAttrs && (op == model.OpDelete || op == model.OpRemove) && dom.Text == "" {
			n.Op = op
			return nil
		}
		v, verr := value.Parse(c.schema, def.Type, dom.Text)
		if verr != nil {
			return verr
		}
		prevLen := len(n.Values)
		n.Values = append(n.Values, v)
		if editAttrs {
			if op == model.OpReplace {
				if n.Op == model.OpNone {
					n.Op = op
				}
				if n.ValueOps != nil {
					for len(n.ValueOps) < prevLen+1 {
						n.ValueOps = append(n.ValueOps, model.OpNone)
					}
				}
			} else {
				if n.ValueOps == nil && prevLen > 0 {
					for i := 0; i < prevLen; i++ {
						n.ValueOps = append(n.ValueOps, model.OpNone)
					}
				}
				n.ValueOps = append(n.ValueOps, op)
			}
		}
	case model.SchemaList:
		list := parent.Children[def.QName]
		if list == nil {
			list = model.NewList(def.QName)
			list.Def = def
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = list
		}
		if editAttrs && op != model.OpNone && len(dom.Children) == 0 {
			list.Op = op
			return nil
		}
		entry := model.NewListEntry(def.QName)
		entry.Def = def
		entry.Op = op
		if err := c.decodeContainerChildren(entry, def, dom, editAttrs); err != nil {
			return err
		}
		list.Entries = append(list.Entries, entry)
	default:
		node, err := c.decodeDataNode(def, dom, op, editAttrs)
		if err != nil {
			return err
		}
		if parent.Children == nil {
			parent.Children = make(map[model.QName]*model.Node)
		}
		parent.Children[def.QName] = node
	}
	return nil
}

func (c *fakeCodec) decodeContainerChildren(parent *model.Node, parentDef *model.SchemaNode, dom *xmlNode, editAttrs bool) error {
	for _, ch := range dom.Children {
		qn, err := c.domQName(ch)
		if err != nil {
			return err
		}
		def := parentDef.Child(qn)
		if def == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+qn.String())
		}
		if err := c.decodeChildElement(parent, def, ch, editAttrs); err != nil {
			return err
		}
	}
	return nil
}

func (c *fakeCodec) decodeDataNode(def *model.SchemaNode, dom *xmlNode, op model.EditOp, editAttrs bool) (*model.Node, error) {
	_ = editAttrs
	switch def.Kind {
	case model.SchemaContainer:
		n := model.NewContainer(def.QName)
		n.Def = def
		n.Op = op
		if err := c.decodeContainerChildren(n, def, dom, editAttrs); err != nil {
			return nil, err
		}
		return n, nil
	case model.SchemaList:
		n := model.NewList(def.QName)
		n.Def = def
		return n, nil
	case model.SchemaLeaf:
		if len(dom.Children) > 0 {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagBadElement, "leaf "+def.QName.String()+" must not have child elements")
		}
		if op == model.OpDelete || op == model.OpRemove {
			n := model.NewLeaf(def.QName, model.Value{})
			n.Def = def
			n.Op = op
			return n, nil
		}
		v, err := value.Parse(c.schema, def.Type, dom.Text)
		if err != nil {
			return nil, err
		}
		n := model.NewLeaf(def.QName, v)
		n.Def = def
		n.Op = op
		return n, nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		if def.Kind == model.SchemaAnyData {
			n := model.NewAnyData(def.QName, dom.Raw, model.EncodingXML)
			n.Def = def
			n.Op = op
			return n, nil
		}
		n := model.NewAnyXML(def.QName, dom.Raw, model.EncodingXML)
		n.Def = def
		n.Op = op
		return n, nil
	default:
		return nil, model.NewError(model.ErrorTypeApplication, model.TagBadElement, "unsupported schema kind for "+def.QName.String())
	}
}

func (c *fakeCodec) DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, error) {
	if def == nil {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "nil def")
	}
	root, err := parseXML(data)
	if err != nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, "malformed XML: "+err.Error())
	}
	qn, qerr := c.domQName(root)
	if qerr != nil {
		return nil, qerr
	}
	if qn != def.QName {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagBadElement, "unexpected root "+qn.String())
	}
	paramsDef := def
	nodeQ := def.QName
	if in := def.Input(); in != nil {
		paramsDef = in
		nodeQ = in.QName
	}
	out := model.NewContainer(nodeQ)
	out.Def = paramsDef
	if err := c.decodeContainerChildren(out, paramsDef, root, opts.EditAttrs); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *fakeCodec) allow(def *model.SchemaNode, opts api.EncodeOptions) bool {
	if def == nil {
		return true
	}
	switch opts.Content {
	case model.ContentConfig:
		return def.Config
	case model.ContentNonConfig:
		return !def.Config
	default:
		return true
	}
}

func (c *fakeCodec) appendOpen(dst []byte, qn model.QName) []byte {
	dst = append(dst, '<')
	dst = append(dst, qn.Name...)
	ns := c.moduleToNS[qn.Module]
	if ns != "" {
		dst = append(dst, ` xmlns="`...)
		dst = appendXMLAttrValue(dst, ns)
		dst = append(dst, '"')
	}
	dst = append(dst, '>')
	return dst
}

func (c *fakeCodec) appendClose(dst []byte, name string) []byte {
	dst = append(dst, '<', '/')
	dst = append(dst, name...)
	dst = append(dst, '>')
	return dst
}

func (c *fakeCodec) appendLeafValue(dst []byte, qn model.QName, v model.Value) []byte {
	if v.Kind == model.KindEmpty {
		dst = append(dst, '<')
		dst = append(dst, qn.Name...)
		ns := c.moduleToNS[qn.Module]
		if ns != "" {
			dst = append(dst, ` xmlns="`...)
			dst = appendXMLAttrValue(dst, ns)
			dst = append(dst, '"')
		}
		dst = append(dst, '/', '>')
		return dst
	}
	dst = c.appendOpen(dst, qn)
	dst = appendXMLText(dst, v.Str)
	return c.appendClose(dst, qn.Name)
}

func (c *fakeCodec) sortedChildren(n *model.Node) []*model.Node {
	if n == nil || len(n.Children) == 0 {
		return nil
	}
	keys := make([]model.QName, 0, len(n.Children))
	for q := range n.Children {
		keys = append(keys, q)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	out := make([]*model.Node, 0, len(keys))
	for _, q := range keys {
		out = append(out, n.Children[q])
	}
	return out
}

func (c *fakeCodec) appendNodeXML(dst []byte, n *model.Node, opts api.EncodeOptions) []byte {
	if n == nil {
		return dst
	}
	if n.Def != nil && !c.allow(n.Def, opts) {
		return dst
	}
	switch n.Kind {
	case model.NodeLeaf:
		return c.appendLeafValue(dst, n.QName, n.Value)
	case model.NodeLeafList:
		for _, v := range n.Values {
			dst = c.appendLeafValue(dst, n.QName, v)
		}
		return dst
	case model.NodeList:
		for _, e := range n.Entries {
			if e.Def != nil && !c.allow(e.Def, opts) {
				continue
			}
			dst = c.appendOpen(dst, n.QName)
			for _, ch := range c.sortedChildren(e) {
				dst = c.appendNodeXML(dst, ch, opts)
			}
			dst = c.appendClose(dst, n.QName.Name)
		}
		return dst
	case model.NodeListEntry, model.NodeContainer:
		dst = c.appendOpen(dst, n.QName)
		for _, ch := range c.sortedChildren(n) {
			dst = c.appendNodeXML(dst, ch, opts)
		}
		dst = c.appendClose(dst, n.QName.Name)
		return dst
	case model.NodeAnyData, model.NodeAnyXML:
		dst = c.appendOpen(dst, n.QName)
		dst = append(dst, n.Raw...)
		dst = c.appendClose(dst, n.QName.Name)
		return dst
	default:
		return dst
	}
}

func (c *fakeCodec) AppendTree(dst []byte, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if c.large.Load() {
		return append(dst, make([]byte, DefaultMaxMessageBytes+1)...), nil
	}
	if tree == nil || tree.Root == nil {
		return dst, nil
	}
	for _, ch := range c.sortedChildren(tree.Root) {
		dst = c.appendNodeXML(dst, ch, opts)
	}
	return dst, nil
}

func (c *fakeCodec) AppendNode(dst []byte, node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if c.large.Load() {
		return append(dst, make([]byte, DefaultMaxMessageBytes+1)...), nil
	}
	if node == nil {
		return dst, nil
	}
	if opts.NoWrapper && node.Def != nil && (node.Def.Kind == model.SchemaOutput || node.Def.Kind == model.SchemaInput) {
		for _, ch := range c.sortedChildren(node) {
			dst = c.appendNodeXML(dst, ch, opts)
		}
		return dst, nil
	}
	return c.appendNodeXML(dst, node, opts), nil
}

func (c *fakeCodec) EncodeTree(tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return c.AppendTree(nil, tree, enc, opts)
}

func (c *fakeCodec) EncodeNode(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return c.AppendNode(nil, node, enc, opts)
}

func (c *fakeCodec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	return []byte("<errors/>"), nil
}

func (c *fakeCodec) EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) error {
	b, err := c.AppendTree(nil, tree, enc, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

func (c *fakeCodec) EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts api.EncodeOptions) error {
	b, err := c.AppendNode(nil, node, enc, opts)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
