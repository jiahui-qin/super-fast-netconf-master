package restconf

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"lighty-go/internal/model"
)

// getParams holds validated GET query parameters.
type getParams struct {
	content      model.ContentFilter
	depth        int // 0 means not specified
	fields       []*fieldNode
	filter       xpExpr
	withDefaults string
}

// parseGetParams parses and validates the GET query string. Unknown query
// parameters are ignored (RFC 8040 extensibility).
// defaultGetParams is the immutable parameter set for a GET without a query
// string. Callers only read it, so it can be shared across requests.
var defaultGetParams = &getParams{content: model.ContentAll}

func parseGetParams(rawQuery string) (*getParams, *model.Error) {
	if rawQuery == "" {
		return defaultGetParams, nil
	}
	p := &getParams{content: model.ContentAll}
	vals, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, errProtocol(model.TagMalformedMessage, "invalid query string")
	}
	if vs, ok := vals["content"]; ok && len(vs) > 0 {
		switch vs[0] {
		case "all":
			p.content = model.ContentAll
		case "config":
			p.content = model.ContentConfig
		case "nonconfig":
			p.content = model.ContentNonConfig
		default:
			return nil, errInvalid(fmt.Sprintf("invalid content parameter %q", vs[0]))
		}
	}
	if vs, ok := vals["depth"]; ok && len(vs) > 0 {
		d, derr := parseDepth(vs[0])
		if derr != nil {
			return nil, derr
		}
		p.depth = d
	}
	if vs, ok := vals["fields"]; ok && len(vs) > 0 {
		f, ferr := parseFields(vs[0])
		if ferr != nil {
			return nil, ferr
		}
		p.fields = f
	}
	if vs, ok := vals["filter"]; ok && len(vs) > 0 {
		e, ferr := parseXPathFilter(vs[0])
		if ferr != nil {
			return nil, ferr
		}
		p.filter = e
	}
	if vs, ok := vals["with-defaults"]; ok && len(vs) > 0 {
		switch vs[0] {
		case "explicit", "trim", "report-all", "report-all-tagged":
			p.withDefaults = vs[0]
		default:
			return nil, errInvalid(fmt.Sprintf("invalid with-defaults parameter %q", vs[0]))
		}
	}
	return p, nil
}

func parseDepth(s string) (int, *model.Error) {
	if s == "" {
		return 0, errInvalid("invalid depth parameter")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errInvalid(fmt.Sprintf("invalid depth parameter %q", s))
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, errInvalid(fmt.Sprintf("invalid depth parameter %q", s))
	}
	return n, nil
}

// fieldNode is one parsed RFC 8040 fields expression node.
type fieldNode struct {
	module      string
	name        string
	children    []*fieldNode
	hasChildren bool
}

type fieldsParser struct {
	s   string
	pos int
}

// parseFields parses the RFC 8040 fields subset grammar:
//
//	fields = field *( "," field )
//	field  = identifier [ "(" fields ")" ]
//
// Reserved characters in identifiers may be backslash-escaped.
func parseFields(s string) ([]*fieldNode, *model.Error) {
	p := &fieldsParser{s: s}
	p.skipSpaces()
	fields, err := p.parseList(0)
	if err != nil {
		return nil, err
	}
	p.skipSpaces()
	if p.pos != len(p.s) {
		return nil, errInvalid(fmt.Sprintf("invalid fields expression at offset %d", p.pos))
	}
	if len(fields) == 0 {
		return nil, errInvalid("empty fields expression")
	}
	return fields, nil
}

func (p *fieldsParser) skipSpaces() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

func (p *fieldsParser) parseList(stop byte) ([]*fieldNode, *model.Error) {
	var out []*fieldNode
	for {
		p.skipSpaces()
		if stop != 0 && p.pos < len(p.s) && p.s[p.pos] == stop {
			return out, nil
		}
		if p.pos >= len(p.s) {
			if stop != 0 {
				return nil, errInvalid("unterminated fields parenthesis")
			}
			return out, nil
		}
		f, err := p.parseField()
		if err != nil {
			return nil, err
		}
		out = append(out, f)
		p.skipSpaces()
		if p.pos >= len(p.s) {
			if stop != 0 {
				return nil, errInvalid("unterminated fields parenthesis")
			}
			return out, nil
		}
		switch p.s[p.pos] {
		case ',':
			p.pos++
			p.skipSpaces()
			if p.pos >= len(p.s) || (stop != 0 && p.s[p.pos] == stop) {
				return nil, errInvalid("trailing comma in fields expression")
			}
		case stop:
			if stop != 0 {
				return out, nil
			}
			return nil, errInvalid(fmt.Sprintf("invalid fields expression at offset %d", p.pos))
		default:
			return nil, errInvalid(fmt.Sprintf("invalid fields expression at offset %d", p.pos))
		}
	}
}

func (p *fieldsParser) parseField() (*fieldNode, *model.Error) {
	var b strings.Builder
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '\\' {
			if p.pos+1 >= len(p.s) {
				return nil, errInvalid("dangling escape in fields expression")
			}
			p.pos++
			b.WriteByte(p.s[p.pos])
			p.pos++
			continue
		}
		if c == '(' || c == ')' || c == ',' || c == ' ' || c == '\t' {
			break
		}
		b.WriteByte(c)
		p.pos++
	}
	ident := b.String()
	if ident == "" {
		return nil, errInvalid(fmt.Sprintf("missing field name at offset %d", p.pos))
	}
	mod, name, hasMod := strings.Cut(ident, ":")
	if hasMod {
		if mod == "" || name == "" || strings.Contains(name, ":") {
			return nil, errInvalid(fmt.Sprintf("invalid field name %q", ident))
		}
	} else {
		mod = ""
		name = ident
	}
	f := &fieldNode{module: mod, name: name}
	p.skipSpaces()
	if p.pos < len(p.s) && p.s[p.pos] == '(' {
		p.pos++
		p.skipSpaces()
		if p.pos < len(p.s) && p.s[p.pos] == ')' {
			return nil, errInvalid("empty fields subexpression")
		}
		children, err := p.parseList(')')
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			return nil, errInvalid("unterminated fields parenthesis")
		}
		p.pos++
		f.children = children
		f.hasChildren = true
	}
	return f, nil
}
