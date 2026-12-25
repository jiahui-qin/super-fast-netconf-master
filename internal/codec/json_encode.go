package codec

import (
	"fmt"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

const jsonHex = "0123456789abcdef"

// appendJSONEscaped appends s escaped for a JSON string body (without the
// surrounding quotes). Runs of characters that need no escaping are copied in
// one append; only the rare escaped characters are emitted individually.
func appendJSONEscaped(dst []byte, s string) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		if i > start {
			dst = append(dst, s[start:i]...)
		}
		switch c {
		case '"':
			dst = append(dst, `\"`...)
		case '\\':
			dst = append(dst, `\\`...)
		case '\n':
			dst = append(dst, `\n`...)
		case '\r':
			dst = append(dst, `\r`...)
		case '\t':
			dst = append(dst, `\t`...)
		case '\b':
			dst = append(dst, `\b`...)
		case '\f':
			dst = append(dst, `\f`...)
		default:
			dst = append(dst, `\u00`...)
			dst = append(dst, jsonHex[c>>4], jsonHex[c&0x0f])
		}
		start = i + 1
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return dst
}

// appendJSONString appends s as a quoted RFC 8259 JSON string.
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	dst = appendJSONEscaped(dst, s)
	return append(dst, '"')
}

// appendJSONMemberName appends the RFC 7951 member name for q (module-qualified
// at the document top level or when the module differs from the parent) as a
// quoted JSON string without building an intermediate Go string. QName parts
// are YANG identifiers (NCName) and therefore need no JSON-escaping.
func appendJSONMemberName(dst []byte, q model.QName, parentModule string, topLevel bool) []byte {
	dst = append(dst, '"')
	if topLevel || q.Module == "" || q.Module != parentModule {
		if q.Module != "" {
			dst = append(dst, q.Module...)
			dst = append(dst, ':')
		}
		dst = append(dst, q.Name...)
	} else {
		dst = append(dst, q.Name...)
	}
	return append(dst, '"')
}

type jsonEncoder struct {
	c         *Codec
	buf       []byte
	opts      api.EncodeOptions
	content   model.ContentFilter
	lastDef   *model.SchemaNode
	lastOrder *childOrder
}

func (e *jsonEncoder) orderFor(def *model.SchemaNode) *childOrder {
	if def == e.lastDef {
		return e.lastOrder
	}
	var co *childOrder
	if def != nil && e.c != nil {
		co = e.c.childOrderFor(def)
	}
	e.lastDef, e.lastOrder = def, co
	return co
}

func (e *jsonEncoder) indent(depth int) {
	for i := 0; i < depth; i++ {
		e.buf = append(e.buf, ' ', ' ')
	}
}

func (e *jsonEncoder) encodeTree(t *model.Tree) *model.Error {
	return e.writeObjectMembers(t.Root, nil, "", true, 0)
}

func (e *jsonEncoder) encodeNode(node *model.Node) *model.Error {
	def := node.Def
	if def != nil && (def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput ||
		def.Kind == model.SchemaNotification || def.Kind == model.SchemaRPC ||
		def.Kind == model.SchemaAction) {
		e.content = model.ContentAll
	}
	if def != nil && (def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput) {
		if e.opts.NoWrapper {
			return e.writeObjectMembers(node, def, def.QName.Module, false, 0)
		}
		return e.writeRootWrapper(def.QName, func() *model.Error {
			return e.writeObjectMembers(node, def, def.QName.Module, false, 1)
		})
	}
	if def != nil && (def.Kind == model.SchemaNotification || def.Kind == model.SchemaRPC || def.Kind == model.SchemaAction) {
		q := rootQName(node, def)
		parentDef := def
		if def.Kind == model.SchemaRPC || def.Kind == model.SchemaAction {
			if in := def.Input(); in != nil {
				parentDef = in
			}
		}
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeObjectMembers(node, parentDef, q.Module, false, 1)
		})
	}
	if !nodeVisible(node, e.content) {
		e.buf = append(e.buf, '{', '}')
		return nil
	}
	q := rootQName(node, def)
	switch node.Kind {
	case model.NodeContainer:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeObjectMembers(node, def, q.Module, false, 1)
		})
	case model.NodeList:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeListArray(def, q.Module, node.Entries, 1)
		})
	case model.NodeListEntry:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeListArray(def, q.Module, []*model.Node{node}, 1)
		})
	case model.NodeLeaf:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeLeafValue(node)
		})
	case model.NodeLeafList:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeScalarArray(node.Values, 1)
		})
	case model.NodeAnyData, model.NodeAnyXML:
		return e.writeRootWrapper(q, func() *model.Error {
			return e.writeRawJSON(node)
		})
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("codec: unsupported node kind %s for JSON encoding", node.Kind))
	}
}

func (e *jsonEncoder) writeRootWrapper(q model.QName, writeValue func() *model.Error) *model.Error {
	e.buf = append(e.buf, '{')
	if e.opts.Pretty {
		e.buf = append(e.buf, '\n')
		e.indent(1)
	}
	e.buf = appendJSONMemberName(e.buf, q, "", true)
	e.buf = append(e.buf, ':')
	if e.opts.Pretty {
		e.buf = append(e.buf, ' ')
	}
	if err := writeValue(); err != nil {
		return err
	}
	if e.opts.Pretty {
		e.buf = append(e.buf, '\n')
		e.indent(0)
	}
	e.buf = append(e.buf, '}')
	return nil
}

func (e *jsonEncoder) writeObjectMembers(node *model.Node, parentDef *model.SchemaNode, parentModule string, topLevel bool, depth int) *model.Error {
	e.buf = append(e.buf, '{')
	emitted := 0
	if kids := node.CachedChildOrder(parentDef); kids != nil {
		for _, ch := range kids {
			if ch == nil {
				continue
			}
			cd := ch.Def
			if e.content != model.ContentAll && !nodeVisible(ch, e.content) {
				continue
			}
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			if emitted > 0 {
				e.buf = append(e.buf, ',')
			}
			if e.opts.Pretty {
				e.buf = append(e.buf, '\n')
				e.indent(depth + 1)
			}
			e.buf = appendJSONMemberName(e.buf, q, parentModule, topLevel)
			e.buf = append(e.buf, ':')
			if e.opts.Pretty {
				e.buf = append(e.buf, ' ')
			}
			if err := e.writeMemberValue(ch, cd, q, depth+1); err != nil {
				return err
			}
			emitted++
		}
	} else {
		var firstErr *model.Error
		forEachChild(node, parentDef, e.orderFor(parentDef), func(cd *model.SchemaNode, ch *model.Node) bool {
			if ch == nil {
				return true
			}
			if cd == nil {
				cd = ch.Def
			}
			if e.content != model.ContentAll && !nodeVisible(ch, e.content) {
				return true
			}
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			if emitted > 0 {
				e.buf = append(e.buf, ',')
			}
			if e.opts.Pretty {
				e.buf = append(e.buf, '\n')
				e.indent(depth + 1)
			}
			e.buf = appendJSONMemberName(e.buf, q, parentModule, topLevel)
			e.buf = append(e.buf, ':')
			if e.opts.Pretty {
				e.buf = append(e.buf, ' ')
			}
			if err := e.writeMemberValue(ch, cd, q, depth+1); err != nil {
				firstErr = err
				return false
			}
			emitted++
			return true
		})
		if firstErr != nil {
			return firstErr
		}
	}
	if emitted > 0 && e.opts.Pretty {
		e.buf = append(e.buf, '\n')
		e.indent(depth)
	}
	e.buf = append(e.buf, '}')
	return nil
}

func (e *jsonEncoder) writeMemberValue(node *model.Node, def *model.SchemaNode, q model.QName, depth int) *model.Error {
	switch node.Kind {
	case model.NodeContainer:
		return e.writeObjectMembers(node, def, q.Module, false, depth)
	case model.NodeList:
		return e.writeListArray(def, q.Module, node.Entries, depth)
	case model.NodeListEntry:
		return e.writeListArray(def, q.Module, []*model.Node{node}, depth)
	case model.NodeLeaf:
		return e.writeLeafValue(node)
	case model.NodeLeafList:
		return e.writeScalarArray(node.Values, depth)
	case model.NodeAnyData, model.NodeAnyXML:
		return e.writeRawJSON(node)
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("codec: unsupported node kind %s for JSON encoding", node.Kind))
	}
}

func (e *jsonEncoder) writeListArray(def *model.SchemaNode, module string, entries []*model.Node, depth int) *model.Error {
	e.buf = append(e.buf, '[')
	emitted := 0
	for _, entry := range entries {
		if entry == nil || (e.content != model.ContentAll && !nodeVisible(entry, e.content)) {
			continue
		}
		if emitted > 0 {
			e.buf = append(e.buf, ',')
		}
		if e.opts.Pretty {
			e.buf = append(e.buf, '\n')
			e.indent(depth + 1)
		}
		if err := e.writeObjectMembers(entry, def, module, false, depth+1); err != nil {
			return err
		}
		emitted++
	}
	if emitted > 0 && e.opts.Pretty {
		e.buf = append(e.buf, '\n')
		e.indent(depth)
	}
	e.buf = append(e.buf, ']')
	return nil
}

func (e *jsonEncoder) writeScalarArray(values []model.Value, depth int) *model.Error {
	e.buf = append(e.buf, '[')
	for i, v := range values {
		if i > 0 {
			e.buf = append(e.buf, ',')
		}
		if e.opts.Pretty {
			e.buf = append(e.buf, '\n')
			e.indent(depth + 1)
		}
		if err := e.writeScalar(v); err != nil {
			return err
		}
	}
	if len(values) > 0 && e.opts.Pretty {
		e.buf = append(e.buf, '\n')
		e.indent(depth)
	}
	e.buf = append(e.buf, ']')
	return nil
}

// writeLeafValue encodes a leaf scalar, reusing per-node cached bytes for
// immutable datastore snapshot leaves.
func (e *jsonEncoder) writeLeafValue(n *model.Node) *model.Error {
	if n.Immutable() {
		if b := n.CachedJSONScalar(); b != nil {
			e.buf = append(e.buf, b...)
			return nil
		}
		start := len(e.buf)
		if err := e.writeScalar(n.Value); err != nil {
			return err
		}
		cp := make([]byte, len(e.buf)-start)
		copy(cp, e.buf[start:])
		n.StoreJSONScalar(cp)
		return nil
	}
	return e.writeScalar(n.Value)
}

func (e *jsonEncoder) writeScalar(v model.Value) *model.Error {
	if v.Kind.IsNumber() {
		e.buf = append(e.buf, v.Str...)
		return nil
	}
	switch v.Kind {
	case model.KindBool:
		if v.Str != "true" && v.Str != "false" {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: invalid boolean value %q", v.Str))
		}
		e.buf = append(e.buf, v.Str...)
	case model.KindEmpty:
		e.buf = append(e.buf, "[null]"...)
	default:
		e.buf = appendJSONString(e.buf, v.Str)
	}
	return nil
}

func (e *jsonEncoder) writeRawJSON(node *model.Node) *model.Error {
	if node.RawFormat != "" && node.RawFormat != model.EncodingJSON {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
			fmt.Sprintf("codec: anydata raw content is %s, cannot encode as JSON", node.RawFormat))
	}
	if len(node.Raw) == 0 {
		e.buf = append(e.buf, '{', '}')
		return nil
	}
	e.buf = append(e.buf, node.Raw...)
	return nil
}
