package codec

import (
	"fmt"
	"strconv"
	"strings"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

type prefixDecl struct {
	prefix string
	module string
	uri    string
}

type prefixSet struct {
	c     *Codec
	decls []prefixDecl
}

func isNCName(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func (ps *prefixSet) prefixFor(module string) (string, *model.Error) {
	for _, d := range ps.decls {
		if d.module == module {
			return d.prefix, nil
		}
	}
	m := ps.c.moduleInfo(module)
	if m == nil {
		return "", model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("codec: module %q is not loaded in schema", module))
	}
	if m.Namespace == "" {
		return "", model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("codec: module %q has no XML namespace", module))
	}
	base := m.Prefix
	if base == "" {
		base = m.Name
	}
	if !isNCName(base) || base == "xml" || base == "xmlns" || base == "nc" {
		base = "m"
	}
	cand := base
	suffix := 1
	for {
		used := cand == "nc" || cand == "xml" || cand == "xmlns"
		if !used {
			for _, d := range ps.decls {
				if d.prefix == cand {
					used = true
					break
				}
			}
		}
		if !used {
			break
		}
		suffix++
		cand = base + "_" + strconv.Itoa(suffix)
	}
	ps.decls = append(ps.decls, prefixDecl{prefix: cand, module: module, uri: m.Namespace})
	return cand, nil
}

// appendXMLText escapes s for XML character data. CR is emitted as a numeric
// reference so XML end-of-line normalization does not alter the value.
func appendXMLText(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			dst = append(dst, "&amp;"...)
		case '<':
			dst = append(dst, "&lt;"...)
		case '>':
			dst = append(dst, "&gt;"...)
		case '\r':
			dst = append(dst, "&#xD;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

func appendXMLTextBytes(dst, s []byte) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			dst = append(dst, "&amp;"...)
		case '<':
			dst = append(dst, "&lt;"...)
		case '>':
			dst = append(dst, "&gt;"...)
		case '\r':
			dst = append(dst, "&#xD;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

func appendXMLAttr(dst []byte, s string) []byte {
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
			dst = append(dst, "&#x9;"...)
		case '\n':
			dst = append(dst, "&#xA;"...)
		case '\r':
			dst = append(dst, "&#xD;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

type xmlEncoder struct {
	c         *Codec
	buf       []byte
	opts      api.EncodeOptions
	content   model.ContentFilter
	defaultNS string
	scratch   []byte
}

func (e *xmlEncoder) indent(depth int) {
	for i := 0; i < depth; i++ {
		e.buf = append(e.buf, ' ', ' ')
	}
}

func (e *xmlEncoder) writeOpen(qname model.QName, op model.EditOp, decls []prefixDecl, selfClose bool) (string, *model.Error) {
	ns, err := e.c.namespaceFor(qname.Module)
	if err != nil {
		return "", err
	}
	parentNS := e.defaultNS
	e.buf = append(e.buf, '<')
	e.buf = append(e.buf, qname.Name...)
	if ns != e.defaultNS {
		e.buf = append(e.buf, ` xmlns="`...)
		e.buf = appendXMLAttr(e.buf, ns)
		e.buf = append(e.buf, '"')
		e.defaultNS = ns
	}
	for _, d := range decls {
		e.buf = append(e.buf, ` xmlns:`...)
		e.buf = append(e.buf, d.prefix...)
		e.buf = append(e.buf, `="`...)
		e.buf = appendXMLAttr(e.buf, d.uri)
		e.buf = append(e.buf, '"')
	}
	if op != model.OpNone {
		opNS := ncBase10NS
		if op == model.OpRemove {
			opNS = ncBase11NS
		}
		e.buf = append(e.buf, ` xmlns:nc="`...)
		e.buf = append(e.buf, opNS...)
		e.buf = append(e.buf, `" nc:operation="`...)
		e.buf = append(e.buf, op.String()...)
		e.buf = append(e.buf, '"')
	}
	if selfClose {
		e.buf = append(e.buf, "/>"...)
		e.defaultNS = parentNS
	} else {
		e.buf = append(e.buf, '>')
	}
	return parentNS, nil
}

func (e *xmlEncoder) writeClose(local, parentNS string) {
	e.buf = append(e.buf, "</"...)
	e.buf = append(e.buf, local...)
	e.buf = append(e.buf, '>')
	e.defaultNS = parentNS
}

func (e *xmlEncoder) encodeTree(t *model.Tree) *model.Error {
	return e.emitFragmentChildren(t.Root, nil, 0)
}

func (e *xmlEncoder) encodeNode(node *model.Node) *model.Error {
	def := node.Def
	if def != nil && (def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput ||
		def.Kind == model.SchemaNotification || def.Kind == model.SchemaRPC ||
		def.Kind == model.SchemaAction) {
		e.content = model.ContentAll
	}
	if def != nil && (def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput) {
		if e.opts.NoWrapper {
			return e.emitFragmentChildren(node, def, 0)
		}
		return e.emitElement(node, def, def.QName, 0, node.Op)
	}
	if !nodeVisible(node, e.content) {
		return nil
	}
	q := rootQName(node, def)
	switch node.Kind {
	case model.NodeList:
		return e.emitListRoot(node, q, def)
	case model.NodeListEntry:
		return e.emitElement(node, def, q, 0, node.Op)
	case model.NodeLeafList:
		if len(node.Values) != 1 {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: XML single leaf-list resource requires exactly 1 value, got %d", len(node.Values)))
		}
		return e.emitLeafText(q, def, node.Values[0], leafListElemOp(node, 0))
	case model.NodeContainer:
		if def != nil && def.Kind == model.SchemaNotification {
			return e.emitElement(node, def, def.QName, 0, node.Op)
		}
		return e.emitElement(node, def, q, 0, node.Op)
	case model.NodeLeaf, model.NodeAnyData, model.NodeAnyXML:
		return e.emitElement(node, def, q, 0, node.Op)
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("codec: unsupported node kind %s for XML encoding", node.Kind))
	}
}

func rootQName(node *model.Node, def *model.SchemaNode) model.QName {
	if !node.QName.IsZero() {
		return node.QName
	}
	if def != nil {
		return def.QName
	}
	return node.QName
}

func (e *xmlEncoder) emitListRoot(node *model.Node, q model.QName, def *model.SchemaNode) *model.Error {
	if len(node.Entries) != 1 {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("codec: XML list resource requires exactly 1 entry, got %d", len(node.Entries)))
	}
	entry := node.Entries[0]
	if entry == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "codec: nil list entry")
	}
	if def == nil {
		def = node.Def
	}
	eq := entry.QName
	if eq.IsZero() {
		eq = q
	}
	return e.emitElement(entry, def, eq, 0, entryOp(entry, node))
}

func entryOp(entry, list *model.Node) model.EditOp {
	if entry != nil && entry.Op != model.OpNone {
		return entry.Op
	}
	if list != nil {
		return list.Op
	}
	return model.OpNone
}

func leafListElemOp(n *model.Node, i int) model.EditOp {
	if n == nil {
		return model.OpNone
	}
	return n.ValueOp(i, n.Op)
}

// emitFragmentChildren emits node's children as a sequence of top-level XML
// elements (a fragment). Each sibling declares its own namespace as needed.
func (e *xmlEncoder) emitFragmentChildren(node *model.Node, parentDef *model.SchemaNode, depth int) *model.Error {
	emitted := 0
	var firstErr *model.Error
	sep := func() {
		if e.opts.Pretty && emitted > 0 {
			e.buf = append(e.buf, '\n')
		}
	}
	forEachChild(node, parentDef, func(cd *model.SchemaNode, ch *model.Node) bool {
		if ch == nil {
			return true
		}
		if cd == nil {
			cd = ch.Def
		}
		switch ch.Kind {
		case model.NodeList:
			ldef := ch.Def
			if ldef == nil {
				ldef = cd
			}
			for _, entry := range ch.Entries {
				if entry == nil || !nodeVisible(entry, e.content) {
					continue
				}
				sep()
				q := entry.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				if err := e.emitElement(entry, ldef, q, depth, entryOp(entry, ch)); err != nil {
					firstErr = err
					return false
				}
				emitted++
			}
		case model.NodeLeafList:
			if !nodeVisible(ch, e.content) {
				return true
			}
			ldef := ch.Def
			if ldef == nil {
				ldef = cd
			}
			for i, v := range ch.Values {
				sep()
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				if err := e.emitLeafText(q, ldef, v, leafListElemOp(ch, i)); err != nil {
					firstErr = err
					return false
				}
				emitted++
			}
		default:
			if !nodeVisible(ch, e.content) {
				return true
			}
			sep()
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			if err := e.emitElement(ch, cd, q, depth, ch.Op); err != nil {
				firstErr = err
				return false
			}
			emitted++
		}
		return true
	})
	return firstErr
}

func (e *xmlEncoder) emitElement(node *model.Node, def *model.SchemaNode, qname model.QName, depth int, op model.EditOp) *model.Error {
	switch node.Kind {
	case model.NodeContainer, model.NodeListEntry:
		childDef := def
		if childDef == nil {
			childDef = node.Def
		}
		if childDef != nil && (childDef.Kind == model.SchemaRPC || childDef.Kind == model.SchemaAction) {
			if in := childDef.Input(); in != nil {
				childDef = in
			}
		}
		hasKids := nodeHasVisibleChildren(node, childDef, e.content)
		parentNS, err := e.writeOpen(qname, op, nil, !hasKids)
		if err != nil {
			return err
		}
		if !hasKids {
			return nil
		}
		if e.opts.Pretty {
			e.buf = append(e.buf, '\n')
		}
		var childErr *model.Error
		forEachChild(node, childDef, func(cd *model.SchemaNode, ch *model.Node) bool {
			if ch == nil {
				return true
			}
			if cd == nil {
				cd = ch.Def
			}
			switch ch.Kind {
			case model.NodeList:
				ldef := ch.Def
				if ldef == nil {
					ldef = cd
				}
				for _, entry := range ch.Entries {
					if entry == nil || !nodeVisible(entry, e.content) {
						continue
					}
					if e.opts.Pretty {
						e.indent(depth + 1)
					}
					q := entry.QName
					if q.IsZero() && ldef != nil {
						q = ldef.QName
					}
					if err := e.emitElement(entry, ldef, q, depth+1, entryOp(entry, ch)); err != nil {
						childErr = err
						return false
					}
					if e.opts.Pretty {
						e.buf = append(e.buf, '\n')
					}
				}
			case model.NodeLeafList:
				if !nodeVisible(ch, e.content) {
					return true
				}
				ldef := ch.Def
				if ldef == nil {
					ldef = cd
				}
				for i, v := range ch.Values {
					if e.opts.Pretty {
						e.indent(depth + 1)
					}
					q := ch.QName
					if q.IsZero() && ldef != nil {
						q = ldef.QName
					}
					if err := e.emitLeafText(q, ldef, v, leafListElemOp(ch, i)); err != nil {
						childErr = err
						return false
					}
					if e.opts.Pretty {
						e.buf = append(e.buf, '\n')
					}
				}
			default:
				if !nodeVisible(ch, e.content) {
					return true
				}
				if e.opts.Pretty {
					e.indent(depth + 1)
				}
				q := ch.QName
				if q.IsZero() && cd != nil {
					q = cd.QName
				}
				if err := e.emitElement(ch, cd, q, depth+1, ch.Op); err != nil {
					childErr = err
					return false
				}
				if e.opts.Pretty {
					e.buf = append(e.buf, '\n')
				}
			}
			return true
		})
		if childErr != nil {
			return childErr
		}
		if e.opts.Pretty {
			e.indent(depth)
		}
		e.writeClose(qname.Name, parentNS)
		return nil
	case model.NodeLeaf:
		return e.emitLeafText(qname, def, node.Value, op)
	case model.NodeAnyData, model.NodeAnyXML:
		if node.RawFormat != "" && node.RawFormat != model.EncodingXML {
			return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
				fmt.Sprintf("codec: anydata raw content is %s, cannot encode as XML", node.RawFormat))
		}
		if len(node.Raw) == 0 {
			_, err := e.writeOpen(qname, op, nil, true)
			return err
		}
		parentNS, err := e.writeOpen(qname, op, nil, false)
		if err != nil {
			return err
		}
		e.buf = append(e.buf, node.Raw...)
		e.writeClose(qname.Name, parentNS)
		return nil
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("codec: cannot encode node kind %s as a single XML element", node.Kind))
	}
}

func (e *xmlEncoder) emitLeafText(qname model.QName, def *model.SchemaNode, v model.Value, op model.EditOp) *model.Error {
	var decls []prefixDecl
	var strText string
	var byteText []byte
	hasText := false
	switch v.Kind {
	case model.KindEmpty:
		// Empty leaf: self-closing element.
	case model.KindIdentityRef:
		i := strings.IndexByte(v.Str, ':')
		if i <= 0 || i == len(v.Str)-1 || strings.IndexByte(v.Str[i+1:], ':') >= 0 {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: identityref value %q is not module-qualified", v.Str))
		}
		mod, local := v.Str[:i], v.Str[i+1:]
		ps := prefixSet{c: e.c}
		p, err := ps.prefixFor(mod)
		if err != nil {
			return err
		}
		e.scratch = e.scratch[:0]
		e.scratch = append(e.scratch, p...)
		e.scratch = append(e.scratch, ':')
		e.scratch = append(e.scratch, local...)
		byteText = e.scratch
		decls = ps.decls
		hasText = true
	case model.KindInstanceID:
		ps := prefixSet{c: e.c}
		b, err := rewriteInstanceIDToXML(e.c, &ps, v.Str, e.scratch[:0])
		if err != nil {
			return err
		}
		e.scratch = b
		byteText = e.scratch
		decls = ps.decls
		hasText = len(byteText) > 0
	default:
		if v.Str != "" {
			strText = v.Str
			hasText = true
		}
	}
	if !hasText {
		_, err := e.writeOpen(qname, op, decls, true)
		return err
	}
	parentNS, err := e.writeOpen(qname, op, decls, false)
	if err != nil {
		return err
	}
	if byteText != nil {
		e.buf = appendXMLTextBytes(e.buf, byteText)
	} else {
		e.buf = appendXMLText(e.buf, strText)
	}
	e.writeClose(qname.Name, parentNS)
	return nil
}
