package codec

import (
	"strings"
	"unicode/utf8"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type jsonDec struct {
	decodeCtx
	data []byte
	pos  int
}

func isJSONWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func (d *jsonDec) skipWS() {
	for d.pos < len(d.data) && isJSONWS(d.data[d.pos]) {
		d.pos++
	}
}

func (d *jsonDec) peek() byte {
	if d.pos >= len(d.data) {
		return 0
	}
	return d.data[d.pos]
}

func splitJSONKey(key string) (mod, name string, hasColon, ok bool) {
	if key == "" {
		return "", "", false, false
	}
	if i := strings.IndexByte(key, ':'); i >= 0 {
		if i == 0 || i == len(key)-1 || strings.IndexByte(key[i+1:], ':') >= 0 {
			return "", "", false, false
		}
		return key[:i], key[i+1:], true, true
	}
	return "", key, false, true
}

func parseHex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := b[i]
		var v rune
		switch {
		case c >= '0' && c <= '9':
			v = rune(c - '0')
		case c >= 'a' && c <= 'f':
			v = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = rune(c-'A') + 10
		default:
			return 0, false
		}
		r = r<<4 | v
	}
	return r, true
}

func (d *jsonDec) parseString() (string, *model.Error) {
	if d.peek() != '"' {
		return "", d.syntaxErr(nil, "expected JSON string")
	}
	d.pos++
	start := d.pos
	var buf []byte
	for d.pos < len(d.data) {
		c := d.data[d.pos]
		if c == '"' {
			end := d.pos
			d.pos++
			if buf == nil {
				return string(d.data[start:end]), nil
			}
			return string(buf), nil
		}
		if c == '\\' {
			if buf == nil {
				buf = make([]byte, 0, d.pos-start+8)
				buf = append(buf, d.data[start:d.pos]...)
			}
			d.pos++
			if d.pos >= len(d.data) {
				return "", d.syntaxErr(nil, "unterminated JSON escape")
			}
			esc := d.data[d.pos]
			d.pos++
			switch esc {
			case '"', '\\', '/':
				buf = append(buf, esc)
			case 'b':
				buf = append(buf, '\b')
			case 'f':
				buf = append(buf, '\f')
			case 'n':
				buf = append(buf, '\n')
			case 'r':
				buf = append(buf, '\r')
			case 't':
				buf = append(buf, '\t')
			case 'u':
				if d.pos+4 > len(d.data) {
					return "", d.syntaxErr(nil, "invalid unicode escape in JSON string")
				}
				r, ok := parseHex4(d.data[d.pos : d.pos+4])
				if !ok {
					return "", d.syntaxErr(nil, "invalid unicode escape in JSON string")
				}
				d.pos += 4
				if r >= 0xD800 && r <= 0xDBFF {
					if d.pos+6 > len(d.data) || d.data[d.pos] != '\\' || d.data[d.pos+1] != 'u' {
						return "", d.syntaxErr(nil, "unpaired high surrogate in JSON string")
					}
					r2, ok2 := parseHex4(d.data[d.pos+2 : d.pos+6])
					if !ok2 || r2 < 0xDC00 || r2 > 0xDFFF {
						return "", d.syntaxErr(nil, "invalid low surrogate in JSON string")
					}
					d.pos += 6
					r = 0x10000 + (r-0xD800)<<10 + (r2 - 0xDC00)
				} else if r >= 0xDC00 && r <= 0xDFFF {
					return "", d.syntaxErr(nil, "unpaired low surrogate in JSON string")
				}
				buf = utf8.AppendRune(buf, r)
			default:
				return "", d.syntaxErr(nil, "invalid JSON escape \\%c", esc)
			}
			continue
		}
		if c < 0x20 {
			return "", d.syntaxErr(nil, "unescaped control character in JSON string")
		}
		if buf != nil {
			buf = append(buf, c)
		}
		d.pos++
	}
	return "", d.syntaxErr(nil, "unterminated JSON string")
}

func (d *jsonDec) matchLiteral(lit string) bool {
	if d.pos+len(lit) > len(d.data) {
		return false
	}
	for i := 0; i < len(lit); i++ {
		if d.data[d.pos+i] != lit[i] {
			return false
		}
	}
	end := d.pos + len(lit)
	if end < len(d.data) {
		c := d.data[end]
		if !isJSONWS(c) && c != ',' && c != '}' && c != ']' {
			return false
		}
	}
	d.pos = end
	return true
}

func (d *jsonDec) parseScalarToken() (value.JSONKind, string, *model.Error) {
	d.skipWS()
	if d.pos >= len(d.data) {
		return value.JSONString, "", d.syntaxErr(nil, "unexpected end of JSON document")
	}
	c := d.data[d.pos]
	switch c {
	case '"':
		s, err := d.parseString()
		if err != nil {
			return value.JSONString, "", err
		}
		return value.JSONString, s, nil
	case 't':
		if !d.matchLiteral("true") {
			return value.JSONString, "", d.syntaxErr(nil, "invalid JSON literal")
		}
		return value.JSONBool, "true", nil
	case 'f':
		if !d.matchLiteral("false") {
			return value.JSONString, "", d.syntaxErr(nil, "invalid JSON literal")
		}
		return value.JSONBool, "false", nil
	case 'n':
		if !d.matchLiteral("null") {
			return value.JSONString, "", d.syntaxErr(nil, "invalid JSON literal")
		}
		return value.JSONNull, "", nil
	default:
		if c == '-' || c == '+' || c == '.' || (c >= '0' && c <= '9') {
			start := d.pos
			for d.pos < len(d.data) {
				ch := d.data[d.pos]
				if isJSONWS(ch) || ch == ',' || ch == '}' || ch == ']' || ch == '{' || ch == '[' || ch == '"' || ch == ':' {
					break
				}
				d.pos++
			}
			if d.pos == start {
				return value.JSONString, "", d.syntaxErr(nil, "invalid JSON token")
			}
			return value.JSONNumber, string(d.data[start:d.pos]), nil
		}
		return value.JSONString, "", d.syntaxErr(nil, "invalid JSON token %q", c)
	}
}

func isStdJSONNumber(tok string) bool {
	i := 0
	if i < len(tok) && tok[i] == '-' {
		i++
	}
	if i >= len(tok) {
		return false
	}
	if tok[i] == '0' {
		i++
	} else if tok[i] >= '1' && tok[i] <= '9' {
		for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(tok) && tok[i] == '.' {
		i++
		start := i
		for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(tok) && (tok[i] == 'e' || tok[i] == 'E') {
		i++
		if i < len(tok) && (tok[i] == '+' || tok[i] == '-') {
			i++
		}
		start := i
		for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(tok)
}

func (d *jsonDec) skipValue(depth int) *model.Error {
	if depth > 1000 {
		return d.syntaxErr(nil, "JSON nesting is too deep")
	}
	d.skipWS()
	if d.pos >= len(d.data) {
		return d.syntaxErr(nil, "unexpected end of JSON document")
	}
	switch c := d.data[d.pos]; c {
	case '{':
		d.pos++
		d.skipWS()
		if d.peek() == '}' {
			d.pos++
			return nil
		}
		for {
			if _, err := d.parseString(); err != nil {
				return err
			}
			d.skipWS()
			if d.peek() != ':' {
				return d.syntaxErr(nil, "expected ':' in JSON object")
			}
			d.pos++
			if err := d.skipValue(depth + 1); err != nil {
				return err
			}
			d.skipWS()
			switch d.peek() {
			case ',':
				d.pos++
				d.skipWS()
				if d.peek() == '}' {
					return d.syntaxErr(nil, "trailing comma in JSON object")
				}
			case '}':
				d.pos++
				return nil
			default:
				return d.syntaxErr(nil, "expected ',' or '}' in JSON object")
			}
		}
	case '[':
		d.pos++
		d.skipWS()
		if d.peek() == ']' {
			d.pos++
			return nil
		}
		for {
			if err := d.skipValue(depth + 1); err != nil {
				return err
			}
			d.skipWS()
			switch d.peek() {
			case ',':
				d.pos++
				d.skipWS()
				if d.peek() == ']' {
					return d.syntaxErr(nil, "trailing comma in JSON array")
				}
			case ']':
				d.pos++
				return nil
			default:
				return d.syntaxErr(nil, "expected ',' or ']' in JSON array")
			}
		}
	case '"':
		_, err := d.parseString()
		return err
	case 't':
		if d.matchLiteral("true") {
			return nil
		}
		return d.syntaxErr(nil, "invalid JSON literal")
	case 'f':
		if d.matchLiteral("false") {
			return nil
		}
		return d.syntaxErr(nil, "invalid JSON literal")
	case 'n':
		if d.matchLiteral("null") {
			return nil
		}
		return d.syntaxErr(nil, "invalid JSON literal")
	default:
		if c == '-' || c == '+' || c == '.' || (c >= '0' && c <= '9') {
			start := d.pos
			for d.pos < len(d.data) {
				ch := d.data[d.pos]
				if isJSONWS(ch) || ch == ',' || ch == '}' || ch == ']' || ch == '{' || ch == '[' || ch == '"' || ch == ':' {
					break
				}
				d.pos++
			}
			tok := string(d.data[start:d.pos])
			if !isStdJSONNumber(tok) {
				return d.syntaxErr(nil, "invalid JSON number %q", tok)
			}
			return nil
		}
		return d.syntaxErr(nil, "invalid JSON value")
	}
}

func (d *jsonDec) parseAnyRawValue() ([]byte, *model.Error) {
	d.skipWS()
	start := d.pos
	if err := d.skipValue(0); err != nil {
		return nil, err
	}
	raw := make([]byte, d.pos-start)
	copy(raw, d.data[start:d.pos])
	return raw, nil
}

func (d *jsonDec) parseLeafValue(def *model.SchemaNode) (model.Value, *model.Error) {
	d.skipWS()
	if d.pos >= len(d.data) {
		return model.Value{}, d.syntaxErr(nil, "unexpected end of JSON document")
	}
	if d.peek() == '{' {
		return model.Value{}, d.appErr(model.TagBadElement, nil, "expected JSON scalar for leaf %s, got object", def.QName)
	}
	if d.peek() == '[' {
		d.pos++
		d.skipWS()
		if d.peek() == ']' {
			d.pos++
			return model.Value{}, d.appErr(model.TagInvalidValue, nil, "empty JSON array is not a valid leaf value")
		}
		if d.peek() == '{' || d.peek() == '[' {
			return model.Value{}, d.appErr(model.TagInvalidValue, nil, "array leaf value must be [null]")
		}
		kind, _, err := d.parseScalarToken()
		if err != nil {
			return model.Value{}, err
		}
		if kind != value.JSONNull {
			return model.Value{}, d.appErr(model.TagInvalidValue, nil, "array leaf value must be [null]")
		}
		d.skipWS()
		if d.peek() != ']' {
			return model.Value{}, d.appErr(model.TagInvalidValue, nil, "array leaf value must be [null]")
		}
		d.pos++
		if def.Type == nil {
			return model.Value{}, d.appErr(model.TagOperationFailed, nil, "leaf %s has no type", def.QName)
		}
		v, verr := value.ParseJSON(d.c.schema, def.Type, value.JSONNull, "")
		if verr != nil {
			return model.Value{}, d.attachPath(verr, nil)
		}
		return v, nil
	}
	kind, tok, err := d.parseScalarToken()
	if err != nil {
		return model.Value{}, err
	}
	if kind == value.JSONNull {
		return model.Value{}, d.appErr(model.TagInvalidValue, nil, "JSON null is only valid as [null] for empty")
	}
	if def.Type == nil {
		return model.Value{}, d.appErr(model.TagOperationFailed, nil, "leaf %s has no type", def.QName)
	}
	v, verr := value.ParseJSON(d.c.schema, def.Type, kind, tok)
	if verr != nil {
		return model.Value{}, d.attachPath(verr, nil)
	}
	return v, nil
}

func (d *jsonDec) parseChildValue(def *model.SchemaNode, q model.QName) (*model.Node, *model.Error) {
	switch def.Kind {
	case model.SchemaContainer:
		node := &model.Node{
			Kind:     model.NodeContainer,
			QName:    def.QName,
			Def:      def,
			Children: make(map[model.QName]*model.Node),
		}
		if err := d.parseObjectMembersInto(node, def, q.Module); err != nil {
			return nil, err
		}
		return node, nil
	case model.SchemaList:
		return d.parseListValue(def, q)
	case model.SchemaLeafList:
		return d.parseLeafListValue(def, q)
	case model.SchemaLeaf:
		v, err := d.parseLeafValue(def)
		if err != nil {
			return nil, err
		}
		return &model.Node{Kind: model.NodeLeaf, QName: def.QName, Def: def, Value: v}, nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		raw, err := d.parseAnyRawValue()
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
			Raw:       raw,
			RawFormat: model.EncodingJSON,
		}, nil
	default:
		return nil, d.appErr(model.TagBadElement, &q, "schema node %s (%s) cannot appear in JSON data", def.QName, def.Kind)
	}
}

func (d *jsonDec) parseListValue(def *model.SchemaNode, q model.QName) (*model.Node, *model.Error) {
	d.skipWS()
	if d.pos >= len(d.data) {
		return nil, d.syntaxErr(nil, "unexpected end of JSON document")
	}
	if c := d.peek(); c == '}' || c == ']' || c == ',' {
		return nil, d.syntaxErr(nil, "unexpected token %q in JSON array", c)
	}
	if d.peek() != '[' {
		return nil, d.appErr(model.TagBadElement, &q, "list %s must be encoded as a JSON array", q)
	}
	d.pos++
	list := &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
	d.skipWS()
	if d.peek() == ']' {
		d.pos++
		return list, nil
	}
	for {
		d.skipWS()
		if d.peek() == ']' {
			return nil, d.syntaxErr(nil, "trailing comma in JSON array")
		}
		if d.peek() != '{' {
			return nil, d.appErr(model.TagBadElement, &q, "list entry of %s must be a JSON object", q)
		}
		entry := &model.Node{
			Kind:     model.NodeListEntry,
			QName:    def.QName,
			Def:      def,
			Children: make(map[model.QName]*model.Node),
		}
		if len(d.frames) > 0 {
			d.frames[len(d.frames)-1].node = entry
		}
		if err := d.parseObjectMembersInto(entry, def, q.Module); err != nil {
			return nil, err
		}
		list.Entries = append(list.Entries, entry)
		d.skipWS()
		switch d.peek() {
		case ',':
			d.pos++
			d.skipWS()
			continue
		case ']':
			d.pos++
			return list, nil
		default:
			return nil, d.syntaxErr(nil, "expected ',' or ']' in JSON array")
		}
	}
}

func (d *jsonDec) parseLeafListValue(def *model.SchemaNode, q model.QName) (*model.Node, *model.Error) {
	d.skipWS()
	if d.pos >= len(d.data) {
		return nil, d.syntaxErr(nil, "unexpected end of JSON document")
	}
	if c := d.peek(); c == '}' || c == ']' || c == ',' {
		return nil, d.syntaxErr(nil, "unexpected token %q in JSON array", c)
	}
	if d.peek() != '[' {
		return nil, d.appErr(model.TagBadElement, &q, "leaf-list %s must be encoded as a JSON array", q)
	}
	d.pos++
	node := &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def}
	d.skipWS()
	if d.peek() == ']' {
		d.pos++
		return node, nil
	}
	for {
		d.skipWS()
		if d.peek() == ']' {
			return nil, d.syntaxErr(nil, "trailing comma in JSON array")
		}
		v, err := d.parseLeafValue(def)
		if err != nil {
			return nil, err
		}
		node.Values = append(node.Values, v)
		d.skipWS()
		switch d.peek() {
		case ',':
			d.pos++
			continue
		case ']':
			d.pos++
			return node, nil
		default:
			return nil, d.syntaxErr(nil, "expected ',' or ']' in JSON array")
		}
	}
}

func (d *jsonDec) resolveTopLevelMember(key string) (model.QName, *model.SchemaNode, *model.Error) {
	mod, name, hasColon, ok := splitJSONKey(key)
	if !ok || !hasColon {
		return model.QName{}, nil, d.syntaxErr(nil, "top-level JSON member %q must be module-qualified", key)
	}
	if d.c.moduleInfo(mod) == nil {
		return model.QName{}, nil, d.appErr(model.TagUnknownNamespace, &model.QName{Name: name},
			"unknown module %q in JSON member %q", mod, key)
	}
	q := model.QName{Module: mod, Name: name}
	def := d.c.schema.RootData(q)
	if def == nil {
		return model.QName{}, nil, d.appErr(model.TagUnknownElement, &q, "unknown top-level JSON member %s", key)
	}
	return q, def, nil
}

func (d *jsonDec) resolveChildMember(def *model.SchemaNode, parentModule, key string) (*model.SchemaNode, model.QName, *model.Error) {
	mod, name, hasColon, ok := splitJSONKey(key)
	if !ok {
		return nil, model.QName{}, d.syntaxErr(nil, "invalid JSON member name %q", key)
	}
	var q model.QName
	if hasColon {
		if d.c.moduleInfo(mod) == nil {
			return nil, model.QName{}, d.appErr(model.TagUnknownNamespace, &model.QName{Name: name},
				"unknown module %q in JSON member %q", mod, key)
		}
		q = model.QName{Module: mod, Name: name}
	} else {
		q = model.QName{Module: parentModule, Name: name}
	}
	child := def.Child(q)
	if child == nil {
		for cq, cn := range def.ChildIndex {
			if cn != nil && cq.Name == q.Name && cq.Module != q.Module {
				other := q
				other.Module = cq.Module
				return nil, model.QName{}, d.appErr(model.TagUnknownNamespace, &other,
					"JSON member %q belongs to module %s, not %s", key, cq.Module, q.Module)
			}
		}
		return nil, model.QName{}, d.appErr(model.TagUnknownElement, &q,
			"unknown JSON member %q under %s", key, def.QName.String())
	}
	if !child.Kind.IsData() {
		return nil, model.QName{}, d.appErr(model.TagBadElement, &q, "JSON member %q is not a data node", key)
	}
	return child, q, nil
}

func (d *jsonDec) parseObjectMembersInto(node *model.Node, def *model.SchemaNode, parentModule string) *model.Error {
	d.skipWS()
	if d.pos >= len(d.data) {
		return d.syntaxErr(nil, "unexpected end of JSON document")
	}
	if c := d.peek(); c == '}' || c == ']' || c == ',' {
		return d.syntaxErr(nil, "unexpected token %q in JSON object", c)
	}
	if d.peek() != '{' {
		return d.appErr(model.TagBadElement, nil, "expected JSON object for %s", def.QName)
	}
	d.pos++
	d.skipWS()
	if d.peek() == '}' {
		d.pos++
		return nil
	}
	for {
		key, err := d.parseString()
		if err != nil {
			return err
		}
		childDef, q, rerr := d.resolveChildMember(def, parentModule, key)
		if rerr != nil {
			return rerr
		}
		if node.Children == nil {
			node.Children = make(map[model.QName]*model.Node)
		}
		if _, dup := node.Children[q]; dup {
			return d.syntaxErr(&q, "duplicate JSON member %q", key)
		}
		d.skipWS()
		if d.peek() != ':' {
			return d.syntaxErr(nil, "expected ':' after JSON member name")
		}
		d.pos++
		d.skipWS()
		d.push(pathFrame{qname: q, def: childDef})
		cn, verr := d.parseChildValue(childDef, q)
		if verr != nil {
			return verr
		}
		d.pop()
		node.Children[q] = cn
		d.skipWS()
		switch d.peek() {
		case ',':
			d.pos++
			d.skipWS()
			continue
		case '}':
			d.pos++
			return nil
		default:
			return d.syntaxErr(nil, "expected ',' or '}' in JSON object")
		}
	}
}

func (d *jsonDec) expectEOF() *model.Error {
	d.skipWS()
	if d.pos < len(d.data) {
		return d.syntaxErr(nil, "unexpected trailing data in JSON document")
	}
	return nil
}

func decodeTreeJSON(c *Codec, data []byte, opts api.DecodeOptions) (*model.Tree, *model.Error) {
	d := &jsonDec{decodeCtx: decodeCtx{c: c, opts: opts}, data: data}
	d.skipWS()
	if d.pos >= len(d.data) {
		return nil, d.syntaxErr(nil, "empty JSON document")
	}
	if d.peek() != '{' {
		return nil, d.syntaxErr(nil, "top-level JSON value must be an object")
	}
	d.pos++
	d.skipWS()
	tree := model.NewTree()
	if d.peek() == '}' {
		d.pos++
		if err := d.expectEOF(); err != nil {
			return nil, err
		}
		return tree, nil
	}
	for {
		key, err := d.parseString()
		if err != nil {
			return nil, err
		}
		q, def, rerr := d.resolveTopLevelMember(key)
		if rerr != nil {
			return nil, rerr
		}
		if _, dup := tree.Root.Children[q]; dup {
			return nil, d.syntaxErr(&q, "duplicate JSON member %q", key)
		}
		d.skipWS()
		if d.peek() != ':' {
			return nil, d.syntaxErr(nil, "expected ':' after JSON member name")
		}
		d.pos++
		d.skipWS()
		d.push(pathFrame{qname: q, def: def})
		node, verr := d.parseChildValue(def, q)
		if verr != nil {
			return nil, verr
		}
		d.pop()
		tree.Root.Children[q] = node
		d.skipWS()
		switch d.peek() {
		case ',':
			d.pos++
			d.skipWS()
			continue
		case '}':
			d.pos++
			if err := d.expectEOF(); err != nil {
				return nil, err
			}
			return tree, nil
		default:
			return nil, d.syntaxErr(nil, "expected ',' or '}' in JSON object")
		}
	}
}

func decodeNodeJSON(c *Codec, data []byte, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, *model.Error) {
	d := &jsonDec{decodeCtx: decodeCtx{c: c, opts: opts}, data: data}
	d.skipWS()
	if d.pos >= len(d.data) {
		return nil, d.syntaxErr(nil, "empty JSON document")
	}
	if d.peek() != '{' {
		return nil, d.syntaxErr(nil, "JSON document must be an object")
	}
	d.pos++
	d.skipWS()
	if d.peek() == '}' {
		return nil, d.appErr(model.TagBadElement, &def.QName, "missing root member for %s", def.QName)
	}
	key, err := d.parseString()
	if err != nil {
		return nil, err
	}
	mod, name, hasColon, ok := splitJSONKey(key)
	if !ok || !hasColon {
		return nil, d.syntaxErr(nil, "top-level JSON member %q must be module-qualified", key)
	}
	if d.c.moduleInfo(mod) == nil {
		return nil, d.appErr(model.TagUnknownNamespace, &model.QName{Name: name},
			"unknown module %q in JSON root member %q", mod, key)
	}
	q := model.QName{Module: mod, Name: name}
	rpcMode := def.Kind == model.SchemaRPC || def.Kind == model.SchemaAction
	targetDef := def
	if rpcMode {
		in := def.Input()
		if q != def.QName && (in == nil || q != in.QName) {
			return nil, d.appErr(model.TagBadElement, &q, "root member %q does not match %s", key, def.QName.String())
		}
		if in != nil {
			targetDef = in
		}
	} else if q != def.QName {
		return nil, d.appErr(model.TagBadElement, &q, "root member %q does not match %s", key, def.QName.String())
	}
	d.skipWS()
	if d.peek() != ':' {
		return nil, d.syntaxErr(nil, "expected ':' after JSON member name")
	}
	d.pos++
	d.skipWS()
	d.push(pathFrame{qname: q, def: def})
	var node *model.Node
	switch {
	case rpcMode:
		if d.pos >= len(d.data) {
			return nil, d.syntaxErr(nil, "unexpected end of JSON document")
		}
		if d.peek() != '{' {
			return nil, d.appErr(model.TagBadElement, &q, "RPC input must be a JSON object")
		}
		node = &model.Node{Kind: model.NodeContainer, QName: def.QName, Def: def, Children: make(map[model.QName]*model.Node)}
		if targetDef != def {
			node.QName = targetDef.QName
			node.Def = targetDef
		}
		if err := d.parseObjectMembersInto(node, targetDef, q.Module); err != nil {
			return nil, err
		}
		if merr := mandatoryParamsErr(&d.decodeCtx, node, targetDef); merr != nil {
			return nil, merr
		}
	case def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput || def.Kind == model.SchemaNotification:
		if d.peek() != '{' {
			return nil, d.appErr(model.TagBadElement, &q, "%s must be a JSON object", def.Kind)
		}
		node = &model.Node{Kind: model.NodeContainer, QName: def.QName, Def: def, Children: make(map[model.QName]*model.Node)}
		if err := d.parseObjectMembersInto(node, def, q.Module); err != nil {
			return nil, err
		}
		if def.Kind != model.SchemaNotification {
			if merr := mandatoryParamsErr(&d.decodeCtx, node, def); merr != nil {
				return nil, merr
			}
		}
	default:
		cn, verr := d.parseChildValue(def, q)
		if verr != nil {
			return nil, verr
		}
		node = cn
	}
	d.skipWS()
	switch d.peek() {
	case '}':
		d.pos++
	case ',':
		return nil, d.appErr(model.TagBadElement, nil, "JSON document must contain exactly one root member")
	default:
		return nil, d.syntaxErr(nil, "expected '}' after JSON root member")
	}
	if err := d.expectEOF(); err != nil {
		return nil, err
	}
	return node, nil
}
