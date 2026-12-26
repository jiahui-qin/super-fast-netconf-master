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
	raw    []byte // optional pre-rendered ` xmlns:p="uri"` attribute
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
// Unescaped runs are copied in one append.
func appendXMLText(dst []byte, s string) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '\r':
			esc = "&#xD;"
		default:
			continue
		}
		if i > start {
			dst = append(dst, s[start:i]...)
		}
		dst = append(dst, esc...)
		start = i + 1
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return dst
}

func appendXMLTextBytes(dst, s []byte) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '\r':
			esc = "&#xD;"
		default:
			continue
		}
		if i > start {
			dst = append(dst, s[start:i]...)
		}
		dst = append(dst, esc...)
		start = i + 1
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return dst
}

func appendXMLAttr(dst []byte, s string) []byte {
	start := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&quot;"
		case '\t':
			esc = "&#x9;"
		case '\n':
			esc = "&#xA;"
		case '\r':
			esc = "&#xD;"
		default:
			continue
		}
		if i > start {
			dst = append(dst, s[start:i]...)
		}
		dst = append(dst, esc...)
		start = i + 1
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return dst
}

type nsScope struct {
	ns  string
	mod string
}

type xmlEncoder struct {
	c          *Codec
	buf        []byte
	opts       api.EncodeOptions
	content    model.ContentFilter
	defaultNS  string
	defaultMod string
	scratch    []byte
	declBuf    [4]prefixDecl

	lastMod    string
	lastModNfo *model.Module
	lastModSet bool

	lastDef   *model.SchemaNode
	lastOrder *childOrder

	declMod string
	declRaw []byte

	pendingRaw    [][]byte
	hoistMods     []string
	hoistPrefixes []string
	hoistRaw      [][]byte
}

func (e *xmlEncoder) orderFor(def *model.SchemaNode) *childOrder {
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

func (e *xmlEncoder) modInfo(name string) *model.Module {
	if e.lastModSet && name == e.lastMod {
		return e.lastModNfo
	}
	var m *model.Module
	if e.c != nil {
		m = e.c.moduleInfo(name)
	}
	e.lastMod, e.lastModNfo, e.lastModSet = name, m, true
	return m
}

// namespaceFor is the encoder-local namespace lookup with a single-entry
// module cache (consecutive elements overwhelmingly share a module).
func (e *xmlEncoder) namespaceFor(module string) (string, *model.Error) {
	if module == "" {
		return "", nil
	}
	m := e.modInfo(module)
	if m == nil {
		return "", model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("codec: module %q is not loaded in schema", module))
	}
	return m.Namespace, nil
}

// moduleXMLPrefix selects the XML prefix for a module when it is the only
// prefix declared on the element (matches prefixSet.prefixFor with no prior
// declarations).
func moduleXMLPrefix(m *model.Module) string {
	base := m.Prefix
	if base == "" {
		base = m.Name
	}
	if !isNCName(base) || base == "xml" || base == "xmlns" || base == "nc" {
		base = "m"
	}
	return base
}

func (e *xmlEncoder) indent(depth int) {
	for i := 0; i < depth; i++ {
		e.buf = append(e.buf, ' ', ' ')
	}
}

func (e *xmlEncoder) writeOpen(qname model.QName, op model.EditOp, decls []prefixDecl, selfClose bool) (nsScope, *model.Error) {
	parent := nsScope{ns: e.defaultNS, mod: e.defaultMod}
	if op == model.OpNone && len(decls) == 0 && len(e.pendingRaw) == 0 && qname.Module == e.defaultMod {
		// Common case: same default namespace, no declarations or operation.
		e.buf = append(e.buf, '<')
		e.buf = append(e.buf, qname.Name...)
		if selfClose {
			e.buf = append(e.buf, '/', '>')
		} else {
			e.buf = append(e.buf, '>')
		}
		return parent, nil
	}
	ns := e.defaultNS
	if qname.Module != e.defaultMod {
		var err *model.Error
		ns, err = e.namespaceFor(qname.Module)
		if err != nil {
			return parent, err
		}
	}
	e.buf = append(e.buf, '<')
	e.buf = append(e.buf, qname.Name...)
	if ns != e.defaultNS {
		e.buf = append(e.buf, ` xmlns="`...)
		e.buf = appendXMLAttr(e.buf, ns)
		e.buf = append(e.buf, '"')
		e.defaultNS = ns
	}
	e.defaultMod = qname.Module
	if len(e.pendingRaw) > 0 {
		for _, raw := range e.pendingRaw {
			e.buf = append(e.buf, raw...)
		}
		e.pendingRaw = e.pendingRaw[:0]
	}
	for _, d := range decls {
		if d.raw != nil {
			e.buf = append(e.buf, d.raw...)
			continue
		}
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
		e.defaultNS, e.defaultMod = parent.ns, parent.mod
	} else {
		e.buf = append(e.buf, '>')
	}
	return parent, nil
}

func (e *xmlEncoder) writeClose(local string, parent nsScope) {
	e.buf = append(e.buf, "</"...)
	e.buf = append(e.buf, local...)
	e.buf = append(e.buf, '>')
	e.defaultNS, e.defaultMod = parent.ns, parent.mod
}

// prepareScopedPrefixes scans root for identityref values and prepares unique
// prefix declarations that can be emitted once on the outermost element.
func (e *xmlEncoder) prepareScopedPrefixes(root *model.Node) {
	if root == nil {
		return
	}
	if c := root.CachedScopePrefixes(); c != nil {
		e.hoistMods = c.Mods
		e.hoistPrefixes = c.Prefixes
		e.hoistRaw = c.RawDecls
		return
	}
	var mods []string
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		if n == nil {
			return
		}
		switch n.Kind {
		case model.NodeLeaf:
			if n.Value.Kind == model.KindIdentityRef {
				if i := strings.IndexByte(n.Value.Str, ':'); i > 0 {
					mod := n.Value.Str[:i]
					found := false
					for _, m := range mods {
						if m == mod {
							found = true
							break
						}
					}
					if !found {
						mods = append(mods, mod)
					}
				}
			}
			return
		case model.NodeLeafList:
			for _, v := range n.Values {
				if v.Kind == model.KindIdentityRef {
					if i := strings.IndexByte(v.Str, ':'); i > 0 {
						mod := v.Str[:i]
						found := false
						for _, m := range mods {
							if m == mod {
								found = true
								break
							}
						}
						if !found {
							mods = append(mods, mod)
						}
					}
				}
			}
			return
		case model.NodeAnyData, model.NodeAnyXML:
			return
		}
		if kids := n.CachedChildOrder(n.Def); kids != nil {
			for _, ch := range kids {
				walk(ch)
			}
		} else {
			for _, ch := range n.Children {
				walk(ch)
			}
		}
		for _, ent := range n.Entries {
			walk(ent)
		}
	}
	walk(root)
	var used []string
	for _, mod := range mods {
		m := e.modInfo(mod)
		if m == nil || m.Namespace == "" {
			continue
		}
		cand := moduleXMLPrefix(m)
		suffix := 1
		for {
			conflict := false
			for _, u := range used {
				if u == cand {
					conflict = true
					break
				}
			}
			if !conflict {
				break
			}
			suffix++
			cand = moduleXMLPrefix(m) + "_" + strconv.Itoa(suffix)
		}
		used = append(used, cand)
		e.hoistMods = append(e.hoistMods, mod)
		e.hoistPrefixes = append(e.hoistPrefixes, cand)
		raw := make([]byte, 0, len(cand)+len(m.Namespace)+12)
		raw = append(raw, ` xmlns:`...)
		raw = append(raw, cand...)
		raw = append(raw, `="`...)
		raw = appendXMLAttr(raw, m.Namespace)
		raw = append(raw, '"')
		e.hoistRaw = append(e.hoistRaw, raw)
	}
	if root.Immutable() {
		c := root.StoreScopePrefixes(&model.ScopePrefixCache{Mods: e.hoistMods, Prefixes: e.hoistPrefixes, RawDecls: e.hoistRaw})
		e.hoistMods = c.Mods
		e.hoistPrefixes = c.Prefixes
		e.hoistRaw = c.RawDecls
	}
}

func (e *xmlEncoder) hoistedPrefix(mod string) (string, bool) {
	for i, m := range e.hoistMods {
		if m == mod {
			return e.hoistPrefixes[i], true
		}
	}
	return "", false
}

func (e *xmlEncoder) setTopDecls() {
	if e.opts.ScopePrefixes && len(e.hoistRaw) > 0 {
		e.pendingRaw = e.hoistRaw
	}
}

func (e *xmlEncoder) encodeTree(t *model.Tree) *model.Error {
	if e.opts.ScopePrefixes {
		e.prepareScopedPrefixes(t.Root)
	}
	return e.emitFragmentChildren(t.Root, nil, 0)
}

// emitEmptyOpElement writes a self-closing element carrying an edit operation,
// used to represent a node-level list/leaf-list create/delete/remove/replace
// with no payload entries/values.
func (e *xmlEncoder) emitEmptyOpElement(q model.QName, op model.EditOp) *model.Error {
	_, err := e.writeOpen(q, op, nil, true)
	return err
}

func (e *xmlEncoder) encodeNode(node *model.Node) *model.Error {
	if e.opts.ScopePrefixes {
		e.prepareScopedPrefixes(node)
		e.pendingRaw = e.hoistRaw
	}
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
		if len(node.Values) == 0 && node.Op != model.OpNone {
			return e.emitEmptyOpElement(q, node.Op)
		}
		if len(node.Values) != 1 {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: XML single leaf-list resource requires exactly 1 value, got %d", len(node.Values)))
		}
		return e.emitLeafText(q, def, node.Values[0], leafListElemOp(node, 0), nil)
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
	if len(node.Entries) == 0 && node.Op != model.OpNone {
		return e.emitEmptyOpElement(q, node.Op)
	}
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
	forEachChild(node, parentDef, e.orderFor(parentDef), func(cd *model.SchemaNode, ch *model.Node) bool {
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
			if len(ch.Entries) == 0 {
				if ch.Op != model.OpNone {
					sep()
					q := ch.QName
					if q.IsZero() && ldef != nil {
						q = ldef.QName
					}
					e.setTopDecls()
					if err := e.emitEmptyOpElement(q, ch.Op); err != nil {
						firstErr = err
						return false
					}
					emitted++
				}
			}
			for _, entry := range ch.Entries {
				if entry == nil || (e.content != model.ContentAll && !nodeVisible(entry, e.content)) {
					continue
				}
				sep()
				q := entry.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				e.setTopDecls()
				if err := e.emitElement(entry, ldef, q, depth, entryOp(entry, ch)); err != nil {
					firstErr = err
					return false
				}
				emitted++
			}
		case model.NodeLeafList:
			if e.content != model.ContentAll && !nodeVisible(ch, e.content) {
				return true
			}
			ldef := ch.Def
			if ldef == nil {
				ldef = cd
			}
			if len(ch.Values) == 0 && ch.Op != model.OpNone {
				sep()
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				e.setTopDecls()
				if err := e.emitEmptyOpElement(q, ch.Op); err != nil {
					firstErr = err
					return false
				}
				emitted++
			}
			for i, v := range ch.Values {
				sep()
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				e.setTopDecls()
				if err := e.emitLeafText(q, ldef, v, leafListElemOp(ch, i), nil); err != nil {
					firstErr = err
					return false
				}
				emitted++
			}
		case model.NodeLeaf:
			if e.content != model.ContentAll && !nodeVisible(ch, e.content) {
				return true
			}
			sep()
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			e.setTopDecls()
			if err := e.emitLeafText(q, cd, ch.Value, ch.Op, ch); err != nil {
				firstErr = err
				return false
			}
			emitted++
		default:
			if e.content != model.ContentAll && !nodeVisible(ch, e.content) {
				return true
			}
			sep()
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			e.setTopDecls()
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

// emitContainerBody encodes the visible children of a container or list
// entry at depth.
func (e *xmlEncoder) emitContainerBody(node *model.Node, childDef *model.SchemaNode, depth int) *model.Error {
	var childErr *model.Error
	forEachChild(node, childDef, e.orderFor(childDef), func(cd *model.SchemaNode, ch *model.Node) bool {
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
			if len(ch.Entries) == 0 && ch.Op != model.OpNone {
				if e.opts.Pretty {
					e.indent(depth + 1)
				}
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				if err := e.emitEmptyOpElement(q, ch.Op); err != nil {
					childErr = err
					return false
				}
				if e.opts.Pretty {
					e.buf = append(e.buf, '\n')
				}
			}
			for _, entry := range ch.Entries {
				if entry == nil || !e.visible(entry) {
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
			if !e.visible(ch) {
				return true
			}
			ldef := ch.Def
			if ldef == nil {
				ldef = cd
			}
			if len(ch.Values) == 0 && ch.Op != model.OpNone {
				if e.opts.Pretty {
					e.indent(depth + 1)
				}
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				if err := e.emitEmptyOpElement(q, ch.Op); err != nil {
					childErr = err
					return false
				}
				if e.opts.Pretty {
					e.buf = append(e.buf, '\n')
				}
			}
			for i, v := range ch.Values {
				if e.opts.Pretty {
					e.indent(depth + 1)
				}
				q := ch.QName
				if q.IsZero() && ldef != nil {
					q = ldef.QName
				}
				if err := e.emitLeafText(q, ldef, v, leafListElemOp(ch, i), nil); err != nil {
					childErr = err
					return false
				}
				if e.opts.Pretty {
					e.buf = append(e.buf, '\n')
				}
			}
		case model.NodeLeaf:
			if !e.visible(ch) {
				return true
			}
			if e.opts.Pretty {
				e.indent(depth + 1)
			}
			q := ch.QName
			if q.IsZero() && cd != nil {
				q = cd.QName
			}
			if err := e.emitLeafText(q, cd, ch.Value, ch.Op, ch); err != nil {
				childErr = err
				return false
			}
			if e.opts.Pretty {
				e.buf = append(e.buf, '\n')
			}
		default:
			if !e.visible(ch) {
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
	return childErr
}

func (e *xmlEncoder) visible(n *model.Node) bool {
	if e.content == model.ContentAll {
		return true
	}
	if e.content == model.ContentConfig {
		return visibleConfigNode(n)
	}
	return nodeVisible(n, e.content)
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
		if op == model.OpNone && qname.Module == e.defaultMod && len(e.pendingRaw) == 0 {
			e.buf = append(e.buf, '<')
			e.buf = append(e.buf, qname.Name...)
			if !hasKids {
				e.buf = append(e.buf, '/', '>')
				return nil
			}
			e.buf = append(e.buf, '>')
			if e.opts.Pretty {
				e.buf = append(e.buf, '\n')
			}
			if childErr := e.emitContainerBody(node, childDef, depth); childErr != nil {
				return childErr
			}
			if e.opts.Pretty {
				e.indent(depth)
			}
			e.buf = append(e.buf, "</"...)
			e.buf = append(e.buf, qname.Name...)
			e.buf = append(e.buf, '>')
			return nil
		}
		parent, err := e.writeOpen(qname, op, nil, !hasKids)
		if err != nil {
			return err
		}
		if !hasKids {
			return nil
		}
		if e.opts.Pretty {
			e.buf = append(e.buf, '\n')
		}
		if childErr := e.emitContainerBody(node, childDef, depth); childErr != nil {
			return childErr
		}
		if e.opts.Pretty {
			e.indent(depth)
		}
		e.writeClose(qname.Name, parent)
		return nil
	case model.NodeLeaf:
		return e.emitLeafText(qname, def, node.Value, op, node)
	case model.NodeAnyData, model.NodeAnyXML:
		if node.RawFormat != "" && node.RawFormat != model.EncodingXML {
			return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
				fmt.Sprintf("codec: anydata raw content is %s, cannot encode as XML", node.RawFormat))
		}
		if len(node.Raw) == 0 {
			_, err := e.writeOpen(qname, op, nil, true)
			return err
		}
		parent, err := e.writeOpen(qname, op, nil, false)
		if err != nil {
			return err
		}
		e.buf = append(e.buf, node.Raw...)
		e.writeClose(qname.Name, parent)
		return nil
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("codec: cannot encode node kind %s as a single XML element", node.Kind))
	}
}

func (e *xmlEncoder) emitLeafText(qname model.QName, def *model.SchemaNode, v model.Value, op model.EditOp, leafNode *model.Node) *model.Error {
	// Fast path: a plain leaf with no edit operation or prefix declarations
	// emits <name>text</name>; it has no children, so the namespace scope does
	// not change and no open/close scope bookkeeping is needed.
	if op == model.OpNone && v.Str != "" && len(e.pendingRaw) == 0 {
		switch v.Kind {
		case model.KindEmpty, model.KindIdentityRef, model.KindInstanceID:
		default:
			if leafNode != nil && leafNode.Immutable() && qname.Module == e.defaultMod && qname.Name == leafNode.QName.Name {
				if b := leafNode.CachedXMLElement(); b != nil {
					e.buf = append(e.buf, b...)
					return nil
				}
				start := len(e.buf)
				e.buf = append(e.buf, '<')
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, '>')
				e.buf = appendXMLText(e.buf, v.Str)
				e.buf = append(e.buf, "</"...)
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, '>')
				cp := make([]byte, len(e.buf)-start)
				copy(cp, e.buf[start:])
				leafNode.StoreXMLElement(cp)
				return nil
			}
			ns := e.defaultNS
			if qname.Module != e.defaultMod {
				var err *model.Error
				ns, err = e.namespaceFor(qname.Module)
				if err != nil {
					return err
				}
			}
			e.buf = append(e.buf, '<')
			e.buf = append(e.buf, qname.Name...)
			if ns != e.defaultNS {
				e.buf = append(e.buf, ` xmlns="`...)
				e.buf = appendXMLAttr(e.buf, ns)
				e.buf = append(e.buf, '"')
			}
			e.buf = append(e.buf, '>')
			e.buf = appendXMLText(e.buf, v.Str)
			e.buf = append(e.buf, "</"...)
			e.buf = append(e.buf, qname.Name...)
			e.buf = append(e.buf, '>')
			return nil
		}
	}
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
		m := e.modInfo(mod)
		if m == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
				fmt.Sprintf("codec: module %q is not loaded in schema", mod))
		}
		if m.Namespace == "" {
			return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
				fmt.Sprintf("codec: module %q has no XML namespace", mod))
		}
		p := ""
		hoisted := false
		if e.opts.ScopePrefixes {
			if hp, ok := e.hoistedPrefix(mod); ok {
				p = hp
				hoisted = true
			}
		}
		if !hoisted {
			p = moduleXMLPrefix(m)
		}
		e.scratch = e.scratch[:0]
		e.scratch = append(e.scratch, p...)
		e.scratch = append(e.scratch, ':')
		e.scratch = append(e.scratch, local...)
		byteText = e.scratch
		if hoisted {
			if op == model.OpNone && qname.Module == e.defaultMod && len(e.pendingRaw) == 0 {
				e.buf = append(e.buf, '<')
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, '>')
				e.buf = appendXMLTextBytes(e.buf, byteText)
				e.buf = append(e.buf, "</"...)
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, '>')
				return nil
			}
			hasText = true
		} else {
			if mod != e.declMod {
				e.declMod = mod
				e.declRaw = e.declRaw[:0]
				e.declRaw = append(e.declRaw, ` xmlns:`...)
				e.declRaw = append(e.declRaw, p...)
				e.declRaw = append(e.declRaw, `="`...)
				e.declRaw = appendXMLAttr(e.declRaw, m.Namespace)
				e.declRaw = append(e.declRaw, '"')
			}
			if op == model.OpNone && qname.Module == e.defaultMod && len(e.pendingRaw) == 0 {
				e.buf = append(e.buf, '<')
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, e.declRaw...)
				e.buf = append(e.buf, '>')
				e.buf = appendXMLTextBytes(e.buf, byteText)
				e.buf = append(e.buf, "</"...)
				e.buf = append(e.buf, qname.Name...)
				e.buf = append(e.buf, '>')
				return nil
			}
			e.declBuf[0] = prefixDecl{prefix: p, module: mod, uri: m.Namespace, raw: e.declRaw}
			decls = e.declBuf[:1]
			hasText = true
		}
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
	parent, err := e.writeOpen(qname, op, decls, false)
	if err != nil {
		return err
	}
	if byteText != nil {
		e.buf = appendXMLTextBytes(e.buf, byteText)
	} else {
		e.buf = appendXMLText(e.buf, strText)
	}
	e.writeClose(qname.Name, parent)
	return nil
}
