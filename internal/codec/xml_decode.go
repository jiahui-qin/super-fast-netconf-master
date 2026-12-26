package codec

import (
	"bytes"
	"encoding/xml"
	"io"
	"sort"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type xmlDec struct {
	decodeCtx
	dec  *xml.Decoder
	data []byte
}

func newXMLDec(c *Codec, data []byte, opts api.DecodeOptions) *xmlDec {
	d := &xmlDec{
		decodeCtx: decodeCtx{c: c, opts: opts},
		data:      data,
	}
	d.dec = xml.NewDecoder(bytes.NewReader(data))
	d.dec.Strict = true
	return d
}

func isXMLSpace(b []byte) bool {
	for _, c := range b {
		if c != ' ' && c != '\t' && c != '\n' && c != '\r' {
			return false
		}
	}
	return true
}

func isXMLNSAttr(a xml.Attr) bool {
	return a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns")
}

func scopeWithAttrs(parent XMLNamespaceScope, attrs []xml.Attr) XMLNamespaceScope {
	var scope XMLNamespaceScope
	ensure := func() {
		if scope == nil {
			scope = make(XMLNamespaceScope, len(parent)+2)
			for k, v := range parent {
				scope[k] = v
			}
		}
	}
	for _, a := range attrs {
		if a.Name.Space == "" && a.Name.Local == "xmlns" {
			ensure()
			scope[""] = a.Value
		} else if a.Name.Space == "xmlns" && a.Name.Local != "xmlns" {
			ensure()
			scope[a.Name.Local] = a.Value
		}
	}
	if scope == nil {
		return parent
	}
	return scope
}

func parseEditOpString(s string) (model.EditOp, bool) {
	switch s {
	case "merge":
		return model.OpMerge, true
	case "replace":
		return model.OpReplace, true
	case "create":
		return model.OpCreate, true
	case "delete":
		return model.OpDelete, true
	case "remove":
		return model.OpRemove, true
	default:
		return model.OpNone, false
	}
}

func (d *xmlDec) parseAttrs(attrs []xml.Attr) (model.EditOp, *model.Error) {
	op := model.OpNone
	seenOp := false
	for _, a := range attrs {
		if isXMLNSAttr(a) {
			continue
		}
		if a.Name.Local == "operation" && (a.Name.Space == ncBase10NS || a.Name.Space == ncBase11NS) {
			if !d.opts.EditAttrs {
				return 0, d.appErr(model.TagUnknownAttribute, nil,
					"unknown XML attribute %s:%s", a.Name.Space, a.Name.Local)
			}
			if seenOp {
				return 0, d.appErr(model.TagBadAttribute, nil, "duplicate nc:operation attribute")
			}
			v, ok := parseEditOpString(a.Value)
			if !ok {
				return 0, d.appErr(model.TagBadAttribute, nil, "invalid nc:operation value %q", a.Value)
			}
			op = v
			seenOp = true
			continue
		}
		return 0, d.appErr(model.TagUnknownAttribute, nil,
			"unknown XML attribute %s:%s", a.Name.Space, a.Name.Local)
	}
	return op, nil
}

func (d *xmlDec) nextRootStart() (xml.StartElement, XMLNamespaceScope, *model.Error) {
	for {
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return xml.StartElement{}, nil, d.syntaxErr(nil, "empty XML document")
			}
			return xml.StartElement{}, nil, d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, scopeWithAttrs(nil, t.Attr), nil
		case xml.CharData:
			if !isXMLSpace(t) {
				return xml.StartElement{}, nil, d.syntaxErr(nil, "character data before root element")
			}
		case xml.Comment, xml.ProcInst:
		case xml.Directive:
			return xml.StartElement{}, nil, d.syntaxErr(nil, "XML DTD declarations are not allowed")
		case xml.EndElement:
			return xml.StartElement{}, nil, d.syntaxErr(nil, "unexpected end element")
		}
	}
}

func (d *xmlDec) expectEOF() *model.Error {
	for {
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			if !isXMLSpace(t) {
				return d.syntaxErr(nil, "unexpected character data after root element")
			}
		case xml.Comment, xml.ProcInst:
		case xml.Directive:
			return d.syntaxErr(nil, "XML DTD declarations are not allowed")
		case xml.StartElement:
			return d.syntaxErr(nil, "multiple root elements are not allowed")
		case xml.EndElement:
			return d.syntaxErr(nil, "unexpected end element")
		}
	}
}

func (d *xmlDec) resolveTopLevel(start xml.StartElement) (*model.SchemaNode, *model.Error) {
	mod := d.c.moduleForNS(start.Name.Space)
	if mod == nil {
		return nil, d.appErr(model.TagUnknownNamespace, &model.QName{Name: start.Name.Local},
			"XML namespace %q is not a loaded module", start.Name.Space)
	}
	q := model.QName{Module: mod.Name, Name: start.Name.Local}
	def := d.c.schema.RootData(q)
	if def == nil {
		return nil, d.appErr(model.TagUnknownElement, &q, "unknown top-level element %s", q.String())
	}
	return def, nil
}

func (d *xmlDec) resolveChild(parentDef *model.SchemaNode, start xml.StartElement) (*model.SchemaNode, *model.Error) {
	mod := d.c.moduleForNS(start.Name.Space)
	if mod == nil {
		return nil, d.appErr(model.TagUnknownNamespace, &model.QName{Name: start.Name.Local},
			"XML namespace %q is not a loaded module", start.Name.Space)
	}
	q := model.QName{Module: mod.Name, Name: start.Name.Local}
	child := parentDef.Child(q)
	if child == nil {
		for cq, cn := range parentDef.ChildIndex {
			if cn != nil && cq.Name == q.Name && cq.Module != q.Module {
				other := q
				other.Module = cq.Module
				return nil, d.appErr(model.TagUnknownNamespace, &other,
					"child element %s belongs to module %s, not %s", q.Name, cq.Module, q.Module)
			}
		}
		return nil, d.appErr(model.TagUnknownElement, &q, "unknown child element %s under %s", q.String(), parentDef.QName.String())
	}
	if !child.Kind.IsData() {
		return nil, d.appErr(model.TagBadElement, &q, "element %s is not a data node", q.String())
	}
	return child, nil
}

func decodeTreeXML(c *Codec, data []byte, opts api.DecodeOptions) (*model.Tree, *model.Error) {
	d := newXMLDec(c, data, opts)
	start, scope, rerr := d.nextRootStart()
	if rerr != nil {
		return nil, rerr
	}
	tree := model.NewTree()
	if opts.Wrapper {
		if err := d.decodeEnvelope(tree, scope, start.Name); err != nil {
			return nil, err
		}
	} else {
		def, err := d.resolveTopLevel(start)
		if err != nil {
			return nil, err
		}
		d.push(pathFrame{qname: def.QName, def: def})
		node, derr := d.decodeElement(start, scope, def)
		if derr != nil {
			return nil, derr
		}
		if aerr := d.addChild(tree.Root, def, node); aerr != nil {
			return nil, aerr
		}
		d.pop()
	}
	if err := d.expectEOF(); err != nil {
		return nil, err
	}
	return tree, nil
}

func (d *xmlDec) decodeEnvelope(tree *model.Tree, scope XMLNamespaceScope, endName xml.Name) *model.Error {
	for {
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return d.syntaxErr(nil, "unexpected end of XML document")
			}
			return d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			childScope := scopeWithAttrs(scope, t.Attr)
			def, rerr := d.resolveTopLevel(t)
			if rerr != nil {
				return rerr
			}
			d.push(pathFrame{qname: def.QName, def: def})
			node, derr := d.decodeElement(t, childScope, def)
			if derr != nil {
				return derr
			}
			if aerr := d.addChild(tree.Root, def, node); aerr != nil {
				return aerr
			}
			d.pop()
		case xml.CharData:
			if !isXMLSpace(t) {
				return d.syntaxErr(nil, "character data in envelope")
			}
		case xml.Comment, xml.ProcInst:
		case xml.Directive:
			return d.syntaxErr(nil, "XML DTD declarations are not allowed")
		case xml.EndElement:
			if t.Name != endName {
				return d.syntaxErr(nil, "mismatched end element")
			}
			return nil
		}
	}
}

func (d *xmlDec) decodeElement(start xml.StartElement, scope XMLNamespaceScope, def *model.SchemaNode) (*model.Node, *model.Error) {
	op, aerr := d.parseAttrs(start.Attr)
	if aerr != nil {
		return nil, aerr
	}
	switch def.Kind {
	case model.SchemaContainer, model.SchemaInput, model.SchemaOutput, model.SchemaNotification:
		node := &model.Node{
			Kind:     model.NodeContainer,
			QName:    def.QName,
			Def:      def,
			Op:       op,
			Children: make(map[model.QName]*model.Node),
		}
		if err := d.parseChildren(node, def, scope, start.Name); err != nil {
			return nil, err
		}
		return node, nil
	case model.SchemaList:
		entry := &model.Node{
			Kind:     model.NodeListEntry,
			QName:    def.QName,
			Def:      def,
			Op:       op,
			Children: make(map[model.QName]*model.Node),
		}
		if len(d.frames) > 0 {
			d.frames[len(d.frames)-1].node = entry
		}
		if err := d.parseChildren(entry, def, scope, start.Name); err != nil {
			return nil, err
		}
		// An empty list element carrying nc:operation addresses the list
		// collection itself (for example <interface nc:operation="delete"/>);
		// a non-empty element is a single entry payload.
		if len(entry.Children) == 0 && op != model.OpNone {
			return &model.Node{Kind: model.NodeList, QName: def.QName, Def: def, Op: op}, nil
		}
		list := &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
		list.Entries = append(list.Entries, entry)
		return list, nil
	case model.SchemaLeaf:
		lex, err := d.readText(start.Name)
		if err != nil {
			return nil, err
		}
		// For delete/remove the payload value is irrelevant (datastore only
		// needs the target path), so <leaf nc:operation="delete"/> works for
		// every type without lexical parsing.
		if op == model.OpDelete || op == model.OpRemove {
			return &model.Node{Kind: model.NodeLeaf, QName: def.QName, Def: def, Op: op}, nil
		}
		v, verr := d.parseLexical(def, lex, scope)
		if verr != nil {
			return nil, verr
		}
		return &model.Node{Kind: model.NodeLeaf, QName: def.QName, Def: def, Op: op, Value: v}, nil
	case model.SchemaLeafList:
		lex, err := d.readText(start.Name)
		if err != nil {
			return nil, err
		}
		// Empty <leaf-list nc:operation="delete|remove"/> addresses the whole
		// leaf-list node; delete/remove without a value has no lexical value
		// to parse.
		if (op == model.OpDelete || op == model.OpRemove) && lex == "" {
			return &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def, Op: op}, nil
		}
		v, verr := d.parseLexical(def, lex, scope)
		if verr != nil {
			return nil, verr
		}
		node := &model.Node{
			Kind:   model.NodeLeafList,
			QName:  def.QName,
			Def:    def,
			Op:     model.OpNone,
			Values: []model.Value{v},
		}
		if d.opts.EditAttrs {
			if op == model.OpReplace {
				// replace is a node-level operation on the leaf-list, not a
				// per-value operation.
				node.Op = model.OpReplace
			} else {
				node.ValueOps = []model.EditOp{op}
			}
		}
		return node, nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		wrapperNS := ""
		if m := d.c.moduleInfo(def.QName.Module); m != nil {
			wrapperNS = m.Namespace
		}
		raw, err := d.captureRaw(start.Name, scope, wrapperNS)
		if err != nil {
			return nil, err
		}
		kind := model.NodeAnyData
		if def.Kind == model.SchemaAnyXML {
			kind = model.NodeAnyXML
		}
		return &model.Node{
			Kind:      kind,
			QName:     def.QName,
			Def:       def,
			Op:        op,
			Raw:       raw,
			RawFormat: model.EncodingXML,
		}, nil
	default:
		return nil, d.appErr(model.TagBadElement, nil, "schema node %s (%s) cannot be decoded as a data element", def.QName, def.Kind)
	}
}

func (d *xmlDec) parseLexical(def *model.SchemaNode, lex string, scope XMLNamespaceScope) (model.Value, *model.Error) {
	if def.Type == nil {
		return model.Value{}, d.appErr(model.TagOperationFailed, nil, "leaf %s has no type", def.QName)
	}
	v, verr := parseValueXML(d.c.schema, def.Type, lex, scope)
	if verr != nil {
		return model.Value{}, d.attachPath(verr, nil)
	}
	return v, nil
}

// parseValueXML parses an XML lexical value, resolving XML prefixes for
// identityref/instance-identifier both directly and inside union members
// (including leafref -> union chains). Union members are tried in declaration
// order with each member's XML-aware lexical rules.
func parseValueXML(schema *model.Schema, t *model.Type, lex string, scope XMLNamespaceScope) (model.Value, *model.Error) {
	eff, err := value.EffectiveType(t)
	if err != nil {
		return model.Value{}, err
	}
	switch eff.Kind {
	case model.TypeUnion:
		for _, m := range eff.Union {
			if m == nil {
				continue
			}
			if v, merr := parseValueXML(schema, m, lex, scope); merr == nil {
				return v, nil
			}
		}
		return model.Value{}, codecErr(model.TagInvalidValue, "value %q is not valid for any member of union type", lex)
	case model.TypeIdentityRef:
		canon, rerr := ResolveIdentityRefXML(schema, scope, lex)
		if rerr != nil {
			return model.Value{}, rerr
		}
		return value.Parse(schema, eff, canon)
	case model.TypeInstanceIdentifier:
		canon, rerr := ResolveInstanceIDXML(schema, scope, lex)
		if rerr != nil {
			return model.Value{}, rerr
		}
		canon2, qerr := resolveInstanceIDQuotedValues(schema, scope, canon)
		if qerr != nil {
			return model.Value{}, qerr
		}
		return value.Parse(schema, eff, canon2)
	default:
		return value.Parse(schema, eff, lex)
	}
}

func (d *xmlDec) readText(start xml.Name) (string, *model.Error) {
	var b []byte
	for {
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return "", d.syntaxErr(nil, "unexpected end of XML document")
			}
			return "", d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			b = append(b, t...)
		case xml.Comment, xml.ProcInst:
		case xml.Directive:
			return "", d.syntaxErr(nil, "XML DTD declarations are not allowed")
		case xml.StartElement:
			return "", d.appErr(model.TagBadElement, nil, "leaf element cannot contain child element <%s>", t.Name.Local)
		case xml.EndElement:
			if t.Name != start {
				return "", d.syntaxErr(nil, "mismatched end element")
			}
			return string(b), nil
		}
	}
}

// captureRaw captures the inner XML of an anydata/anyxml element. Any prefix
// or default-namespace binding that the inner content relied on from this
// element or ancestors is injected onto each top-level inner element start tag
// so the bytes remain self-contained and well-formed when re-encoded under the
// anydata element's own default namespace.
func (d *xmlDec) captureRaw(start xml.Name, scope XMLNamespaceScope, wrapperNS string) ([]byte, *model.Error) {
	startInner := d.dec.InputOffset()
	depth := 1
	type declInsert struct {
		pos   int
		bytes []byte
	}
	var inserts []declInsert
	for {
		offBefore := d.dec.InputOffset()
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return nil, d.syntaxErr(nil, "unexpected end of XML document")
			}
			return nil, d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 1 {
				if decls := anydataMissingDecls(scope, wrapperNS, t.Attr); len(decls) > 0 {
					tagEnd := d.dec.InputOffset()
					if tagEnd > offBefore && int(tagEnd) <= len(d.data) {
						rel := int(offBefore - startInner)
						segEnd := int(tagEnd - startInner)
						if rel >= 0 && segEnd <= len(d.data)-int(startInner) && rel < segEnd {
							seg := d.data[int(startInner)+rel : int(startInner)+segEnd]
							pos := len(seg) - 1
							for pos >= 0 && seg[pos] != '>' {
								pos--
							}
							if pos > 0 && seg[pos-1] == '/' {
								pos--
							}
							if pos >= 0 {
								inserts = append(inserts, declInsert{pos: rel + pos, bytes: decls})
							}
						}
					}
				}
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				if t.Name != start {
					return nil, d.syntaxErr(nil, "mismatched end element")
				}
				end := offBefore
				if startInner < 0 || end < startInner || int(end) > len(d.data) {
					return nil, d.syntaxErr(nil, "internal XML offset error while capturing anydata")
				}
				rawLen := int(end - startInner)
				if len(inserts) == 0 {
					raw := make([]byte, rawLen)
					copy(raw, d.data[int(startInner):int(end)])
					return raw, nil
				}
				sort.SliceStable(inserts, func(i, j int) bool { return inserts[i].pos < inserts[j].pos })
				raw := make([]byte, 0, rawLen+64)
				cur := 0
				for _, ins := range inserts {
					if ins.pos < cur || ins.pos > rawLen {
						continue
					}
					raw = append(raw, d.data[int(startInner)+cur:int(startInner)+ins.pos]...)
					raw = append(raw, ins.bytes...)
					cur = ins.pos
				}
				raw = append(raw, d.data[int(startInner)+cur:int(end)]...)
				return raw, nil
			}
		case xml.Directive:
			return nil, d.syntaxErr(nil, "XML DTD declarations are not allowed")
		}
	}
}

// anydataMissingDecls builds the xmlns attributes that must be added to a
// top-level inner anydata element so prefixes/default namespace from the
// anydata element's original scope stay in effect after re-encoding.
func anydataMissingDecls(scope XMLNamespaceScope, wrapperNS string, attrs []xml.Attr) []byte {
	if len(scope) == 0 && wrapperNS == "" {
		return nil
	}
	declared := make(map[string]bool, len(attrs))
	for _, a := range attrs {
		if a.Name.Space == "" && a.Name.Local == "xmlns" {
			declared[""] = true
		} else if a.Name.Space == "xmlns" && a.Name.Local != "xmlns" {
			declared[a.Name.Local] = true
		}
	}
	var b []byte
	if orig := scope[""]; orig != wrapperNS && !declared[""] {
		b = append(b, ` xmlns="`...)
		b = appendXMLAttr(b, orig)
		b = append(b, '"')
	}
	var prefixes []string
	for p := range scope {
		if p == "" || p == "xml" {
			continue
		}
		prefixes = append(prefixes, p)
	}
	sort.Strings(prefixes)
	for _, p := range prefixes {
		if declared[p] {
			continue
		}
		b = append(b, ` xmlns:`...)
		b = append(b, p...)
		b = append(b, `="`...)
		b = appendXMLAttr(b, scope[p])
		b = append(b, '"')
	}
	return b
}

func (d *xmlDec) parseChildren(node *model.Node, def *model.SchemaNode, scope XMLNamespaceScope, endName xml.Name) *model.Error {
	for {
		tok, err := d.dec.Token()
		if err != nil {
			if err == io.EOF {
				return d.syntaxErr(nil, "unexpected end of XML document")
			}
			return d.syntaxErr(nil, "malformed XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			if !isXMLSpace(t) {
				return d.appErr(model.TagBadElement, nil, "unexpected character data in %s", def.QName)
			}
		case xml.Comment, xml.ProcInst:
		case xml.Directive:
			return d.syntaxErr(nil, "XML DTD declarations are not allowed")
		case xml.EndElement:
			if t.Name != endName {
				return d.syntaxErr(nil, "mismatched end element")
			}
			return nil
		case xml.StartElement:
			childScope := scopeWithAttrs(scope, t.Attr)
			childDef, rerr := d.resolveChild(def, t)
			if rerr != nil {
				return rerr
			}
			q := childDef.QName
			switch childDef.Kind {
			case model.SchemaContainer, model.SchemaLeaf, model.SchemaAnyData, model.SchemaAnyXML:
				if node.Children[q] != nil {
					return d.appErr(model.TagBadElement, &q, "duplicate element %s", q.String())
				}
			}
			d.push(pathFrame{qname: q, def: childDef})
			cn, derr := d.decodeElement(t, childScope, childDef)
			if derr != nil {
				d.pop()
				return derr
			}
			if aerr := d.addChild(node, childDef, cn); aerr != nil {
				d.pop()
				return aerr
			}
			d.pop()
		}
	}
}

func (d *xmlDec) addChild(parent *model.Node, def *model.SchemaNode, cn *model.Node) *model.Error {
	if parent.Children == nil {
		parent.Children = make(map[model.QName]*model.Node)
	}
	switch def.Kind {
	case model.SchemaList:
		list := parent.Children[def.QName]
		if list == nil {
			list = &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
			parent.Children[def.QName] = list
		}
		if cn.Kind == model.NodeList {
			if cn.Op != model.OpNone && list.Op == model.OpNone {
				list.Op = cn.Op
			}
			list.Entries = append(list.Entries, cn.Entries...)
		} else if cn.Kind == model.NodeListEntry {
			list.Entries = append(list.Entries, cn)
		} else {
			return d.appErr(model.TagBadElement, &def.QName, "unexpected node kind for list %s", def.QName)
		}
		return nil
	case model.SchemaLeafList:
		ll := parent.Children[def.QName]
		if ll == nil {
			ll = &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def}
			parent.Children[def.QName] = ll
		}
		prevLen := len(ll.Values)
		ll.Values = append(ll.Values, cn.Values...)
		if d.opts.EditAttrs {
			// Node-level operations (replace) and per-value ValueOps may be
			// mixed; keep ValueOps parallel to Values when it becomes non-nil.
			ensureValueOps := func() {
				if ll.ValueOps == nil && prevLen > 0 {
					for i := 0; i < prevLen; i++ {
						ll.ValueOps = append(ll.ValueOps, model.OpNone)
					}
				}
			}
			switch {
			case cn.Op != model.OpNone:
				if ll.Op == model.OpNone {
					ll.Op = cn.Op
				}
				if ll.ValueOps != nil {
					for range cn.Values {
						ll.ValueOps = append(ll.ValueOps, model.OpNone)
					}
				}
			case cn.ValueOps != nil:
				ensureValueOps()
				ll.ValueOps = append(ll.ValueOps, cn.ValueOps...)
			default:
				ensureValueOps()
				for range cn.Values {
					ll.ValueOps = append(ll.ValueOps, model.OpNone)
				}
			}
		}
		return nil
	default:
		if parent.Children[def.QName] != nil {
			return d.appErr(model.TagBadElement, &def.QName, "duplicate element %s", def.QName.String())
		}
		parent.Children[def.QName] = cn
		return nil
	}
}

func (d *xmlDec) validateRoot(start xml.StartElement, def *model.SchemaNode) *model.Error {
	wantNS, err := d.c.namespaceFor(def.QName.Module)
	if err != nil {
		return err
	}
	if start.Name.Local != def.QName.Name || start.Name.Space != wantNS {
		if start.Name.Space != "" && d.c.moduleForNS(start.Name.Space) == nil {
			return d.appErr(model.TagUnknownNamespace, nil,
				"XML namespace %q is not a loaded module", start.Name.Space)
		}
		return d.appErr(model.TagBadElement, nil,
			"root element {%s}%s does not match {%s}%s", start.Name.Space, start.Name.Local, wantNS, def.QName.Name)
	}
	return nil
}

func decodeNodeXML(c *Codec, data []byte, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, *model.Error) {
	d := newXMLDec(c, data, opts)
	start, scope, rerr := d.nextRootStart()
	if rerr != nil {
		return nil, rerr
	}
	if err := d.validateRoot(start, def); err != nil {
		return nil, err
	}
	if def.Kind == model.SchemaRPC || def.Kind == model.SchemaAction {
		d.push(pathFrame{qname: def.QName, def: def})
		defer d.pop()
		op, aerr := d.parseAttrs(start.Attr)
		if aerr != nil {
			return nil, aerr
		}
		input := def.Input()
		childSchema := input
		if childSchema == nil {
			childSchema = def
		}
		node := &model.Node{
			Kind:     model.NodeContainer,
			QName:    def.QName,
			Def:      def,
			Op:       op,
			Children: make(map[model.QName]*model.Node),
		}
		if input != nil {
			node.QName = input.QName
			node.Def = input
		}
		if err := d.parseChildren(node, childSchema, scope, start.Name); err != nil {
			return nil, err
		}
		if merr := mandatoryParamsErr(&d.decodeCtx, node, childSchema); merr != nil {
			return nil, merr
		}
		if err := d.expectEOF(); err != nil {
			return nil, err
		}
		return node, nil
	}
	d.push(pathFrame{qname: def.QName, def: def})
	defer d.pop()
	node, derr := d.decodeElement(start, scope, def)
	if derr != nil {
		return nil, derr
	}
	switch def.Kind {
	case model.SchemaInput, model.SchemaOutput:
		if merr := mandatoryParamsErr(&d.decodeCtx, node, def); merr != nil {
			return nil, merr
		}
	}
	if err := d.expectEOF(); err != nil {
		return nil, err
	}
	return node, nil
}
