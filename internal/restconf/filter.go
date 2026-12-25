package restconf

import (
	"fmt"
	"strings"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// This file implements the MVP RESTCONF XPath filter subset (docs/ARCH.md
// §9.2): absolute/relative paths with list predicates, =/!= comparisons,
// contains(), and/or/not and parentheses. Full XPath 1.0 is out of scope.

type xpValue struct {
	isNodes bool
	nodes   []*model.Node
	b       bool
}

func (v xpValue) boolean() bool {
	if v.isNodes {
		return len(v.nodes) > 0
	}
	return v.b
}

type xpEvalCtx struct {
	schema *model.Schema
	root   *model.Node
}

func (c *xpEvalCtx) resolveModule(nameOrPrefix string) string {
	if nameOrPrefix == "" || c.schema == nil {
		return nameOrPrefix
	}
	if c.schema.Module(nameOrPrefix) != nil {
		return nameOrPrefix
	}
	for _, m := range c.schema.Modules {
		if m.Prefix == nameOrPrefix {
			return m.Name
		}
	}
	return nameOrPrefix
}

type xpExpr interface {
	eval(ctx *xpEvalCtx, base []*model.Node) xpValue
	returnsNodes() bool
}

type xpStep struct {
	q     model.QName
	preds []xpExpr
}

type xpPath struct {
	absolute bool
	steps    []xpStep
}

func (p *xpPath) returnsNodes() bool { return true }

func (p *xpPath) eval(ctx *xpEvalCtx, base []*model.Node) xpValue {
	var cur []*model.Node
	if p.absolute {
		if ctx.root == nil {
			return xpValue{isNodes: true}
		}
		cur = []*model.Node{ctx.root}
	} else {
		cur = base
	}
	for _, st := range p.steps {
		var next []*model.Node
		for _, n := range cur {
			if n == nil {
				continue
			}
			q := st.q
			if q.Module == "" {
				if n.Def != nil {
					q.Module = n.Def.QName.Module
				} else if !n.QName.IsZero() {
					q.Module = n.QName.Module
				}
			}
			child := n.Child(q)
			if child == nil && q.Module != "" {
				if m := ctx.resolveModule(q.Module); m != q.Module {
					q.Module = m
					child = n.Child(q)
				}
			}
			if child == nil && q.Module == "" && n.Def == nil && n.QName.IsZero() {
				// Unqualified top-level path step: match a unique local name.
				for k, c := range n.Children {
					if k.Name == q.Name {
						child = c
						break
					}
				}
			}
			if child == nil {
				continue
			}
			switch child.Kind {
			case model.NodeList:
				matched := false
				for _, ent := range child.Entries {
					if stepPredicatesMatch(ctx, ent, st.preds) {
						next = append(next, ent)
						matched = true
					}
				}
				if !matched && len(st.preds) == 0 {
					next = append(next, child)
				}
			default:
				if stepPredicatesMatch(ctx, child, st.preds) {
					next = append(next, child)
				}
			}
		}
		cur = next
		if len(cur) == 0 {
			break
		}
	}
	return xpValue{isNodes: true, nodes: cur}
}

func stepPredicatesMatch(ctx *xpEvalCtx, node *model.Node, preds []xpExpr) bool {
	for _, pred := range preds {
		if !pred.eval(ctx, []*model.Node{node}).boolean() {
			return false
		}
	}
	return true
}

type xpBinary struct {
	op   string // "and" or "or"
	l, r xpExpr
}

func (e *xpBinary) returnsNodes() bool { return false }

func (e *xpBinary) eval(ctx *xpEvalCtx, base []*model.Node) xpValue {
	l := e.l.eval(ctx, base).boolean()
	if e.op == "and" {
		return xpValue{b: l && e.r.eval(ctx, base).boolean()}
	}
	return xpValue{b: l || e.r.eval(ctx, base).boolean()}
}

type xpNot struct {
	x xpExpr
}

func (e *xpNot) returnsNodes() bool { return false }

func (e *xpNot) eval(ctx *xpEvalCtx, base []*model.Node) xpValue {
	return xpValue{b: !e.x.eval(ctx, base).boolean()}
}

type xpCompare struct {
	left    *xpPath
	op      string // "=" or "!="
	literal string
}

func (e *xpCompare) returnsNodes() bool { return false }

func (e *xpCompare) eval(ctx *xpEvalCtx, base []*model.Node) xpValue {
	nodes := e.left.eval(ctx, base).nodes
	return xpValue{b: compareNodes(ctx, nodes, e.op, e.literal)}
}

type xpContains struct {
	path    *xpPath
	literal string
}

func (e *xpContains) returnsNodes() bool { return false }

func (e *xpContains) eval(ctx *xpEvalCtx, base []*model.Node) xpValue {
	nodes := e.path.eval(ctx, base).nodes
	for _, n := range nodes {
		switch n.Kind {
		case model.NodeLeaf:
			if strings.Contains(n.Value.Str, e.literal) {
				return xpValue{b: true}
			}
		case model.NodeLeafList:
			for _, v := range n.Values {
				if strings.Contains(v.Str, e.literal) {
					return xpValue{b: true}
				}
			}
		}
	}
	return xpValue{b: false}
}

func compareNodes(ctx *xpEvalCtx, nodes []*model.Node, op, literal string) bool {
	for _, n := range nodes {
		switch n.Kind {
		case model.NodeLeaf:
			eq := leafEqualsLiteral(ctx, n.Def, n.Value, literal)
			if op == "=" && eq {
				return true
			}
			if op == "!=" && !eq {
				return true
			}
		case model.NodeLeafList:
			for _, v := range n.Values {
				eq := leafEqualsLiteral(ctx, n.Def, v, literal)
				if op == "=" && eq {
					return true
				}
				if op == "!=" && !eq {
					return true
				}
			}
		}
	}
	return false
}

func leafEqualsLiteral(ctx *xpEvalCtx, def *model.SchemaNode, v model.Value, literal string) bool {
	if ctx != nil && ctx.schema != nil && def != nil && def.Type != nil {
		if lv, err := value.Parse(ctx.schema, def.Type, literal); err == nil {
			return v == lv
		}
	}
	return v.Str == literal
}

// filterSelection evaluates a parsed filter against target in root and
// returns the selected full-tree node pointers. Boolean expressions are
// evaluated per list entry (or per target) and select matching entries or the
// target itself.
func filterSelection(expr xpExpr, schema *model.Schema, root, target *model.Node) map[*model.Node]struct{} {
	sel := make(map[*model.Node]struct{})
	if expr == nil || target == nil {
		return sel
	}
	ctx := &xpEvalCtx{schema: schema, root: root}
	if expr.returnsNodes() {
		base := []*model.Node{target}
		if target.Kind == model.NodeList && len(target.Entries) > 0 {
			base = target.Entries
		}
		res := expr.eval(ctx, base)
		for _, n := range res.nodes {
			sel[n] = struct{}{}
		}
		if len(sel) == 0 && target != root {
			res2 := expr.eval(ctx, []*model.Node{root})
			for _, n := range res2.nodes {
				sel[n] = struct{}{}
			}
		}
		return sel
	}
	contexts := []*model.Node{target}
	if target.Kind == model.NodeList && len(target.Entries) > 0 {
		contexts = target.Entries
	}
	for _, c := range contexts {
		if expr.eval(ctx, []*model.Node{c}).boolean() {
			if target.Kind == model.NodeList && len(target.Entries) > 0 {
				sel[c] = struct{}{}
			} else {
				sel[target] = struct{}{}
			}
		}
	}
	return sel
}

// --- lexer / parser ---

type xpTokKind uint8

const (
	xpEOF xpTokKind = iota
	xpIdent
	xpString
	xpNumber
	xpSlash
	xpLBracket
	xpRBracket
	xpLParen
	xpRParen
	xpComma
	xpEq
	xpNe
	xpDot
)

type xpToken struct {
	kind xpTokKind
	text string
	pos  int
}

func lexXPath(s string) ([]xpToken, *model.Error) {
	var toks []xpToken
	pos := 0
	for pos < len(s) {
		c := s[pos]
		switch c {
		case ' ', '\t', '\n', '\r':
			pos++
		case '/':
			toks = append(toks, xpToken{kind: xpSlash, text: "/", pos: pos})
			pos++
		case '[':
			toks = append(toks, xpToken{kind: xpLBracket, text: "[", pos: pos})
			pos++
		case ']':
			toks = append(toks, xpToken{kind: xpRBracket, text: "]", pos: pos})
			pos++
		case '(':
			toks = append(toks, xpToken{kind: xpLParen, text: "(", pos: pos})
			pos++
		case ')':
			toks = append(toks, xpToken{kind: xpRParen, text: ")", pos: pos})
			pos++
		case ',':
			toks = append(toks, xpToken{kind: xpComma, text: ",", pos: pos})
			pos++
		case '=':
			toks = append(toks, xpToken{kind: xpEq, text: "=", pos: pos})
			pos++
		case '!':
			if pos+1 < len(s) && s[pos+1] == '=' {
				toks = append(toks, xpToken{kind: xpNe, text: "!=", pos: pos})
				pos += 2
			} else {
				return nil, xpParseErr(s, pos)
			}
		case '.':
			if pos+1 < len(s) && s[pos+1] == '.' {
				return nil, xpParseErr(s, pos)
			}
			toks = append(toks, xpToken{kind: xpDot, text: ".", pos: pos})
			pos++
		case '\'', '"':
			quote := c
			start := pos
			pos++
			var b strings.Builder
			closed := false
			for pos < len(s) {
				ch := s[pos]
				if ch == '\\' && pos+1 < len(s) {
					pos++
					b.WriteByte(s[pos])
					pos++
					continue
				}
				if ch == quote {
					if pos+1 < len(s) && s[pos+1] == quote {
						b.WriteByte(quote)
						pos += 2
						continue
					}
					pos++
					closed = true
					break
				}
				b.WriteByte(ch)
				pos++
			}
			if !closed {
				return nil, xpParseErr(s, start)
			}
			toks = append(toks, xpToken{kind: xpString, text: b.String(), pos: start})
		default:
			if isIdentStart(c) {
				start := pos
				pos++
				for pos < len(s) && isIdentPart(s[pos]) {
					pos++
				}
				toks = append(toks, xpToken{kind: xpIdent, text: s[start:pos], pos: start})
			} else if c >= '0' && c <= '9' {
				start := pos
				pos++
				for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' {
					pos++
				}
				if pos < len(s) && s[pos] == '.' {
					pos++
					for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' {
						pos++
					}
				}
				toks = append(toks, xpToken{kind: xpNumber, text: s[start:pos], pos: start})
			} else {
				return nil, xpParseErr(s, pos)
			}
		}
	}
	toks = append(toks, xpToken{kind: xpEOF, pos: len(s)})
	return toks, nil
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9' || c == '-' || c == '.' || c == ':'
}

func xpParseErr(s string, pos int) *model.Error {
	return errInvalid(fmt.Sprintf("invalid filter XPath at offset %d", pos))
}

type xpParser struct {
	s    string
	toks []xpToken
	pos  int
}

// parseXPathFilter parses the RESTCONF filter XPath subset.
func parseXPathFilter(s string) (xpExpr, *model.Error) {
	if strings.TrimSpace(s) == "" {
		return nil, errInvalid("empty filter expression")
	}
	toks, err := lexXPath(s)
	if err != nil {
		return nil, err
	}
	p := &xpParser{s: s, toks: toks}
	e, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.peek().kind != xpEOF {
		return nil, xpParseErr(s, p.peek().pos)
	}
	return e, nil
}

func (p *xpParser) peek() xpToken { return p.toks[p.pos] }
func (p *xpParser) next() xpToken {
	t := p.toks[p.pos]
	if t.kind != xpEOF {
		p.pos++
	}
	return t
}
func (p *xpParser) isKeyword(kw string) bool {
	t := p.peek()
	return t.kind == xpIdent && t.text == kw
}

func (p *xpParser) parseExpr() (xpExpr, *model.Error) {
	return p.parseOr()
}

func (p *xpParser) parseOr() (xpExpr, *model.Error) {
	l, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.isKeyword("or") {
		p.next()
		r, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		l = &xpBinary{op: "or", l: l, r: r}
	}
	return l, nil
}

func (p *xpParser) parseAnd() (xpExpr, *model.Error) {
	l, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.isKeyword("and") {
		p.next()
		r, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		l = &xpBinary{op: "and", l: l, r: r}
	}
	return l, nil
}

func (p *xpParser) parseUnary() (xpExpr, *model.Error) {
	if p.isKeyword("not") && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == xpLParen {
		p.next()
		p.next()
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != xpRParen {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
		p.next()
		return &xpNot{x: inner}, nil
	}
	if p.peek().kind == xpLParen {
		p.next()
		inner, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != xpRParen {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
		p.next()
		return inner, nil
	}
	return p.parsePrimary()
}

func (p *xpParser) parsePrimary() (xpExpr, *model.Error) {
	if p.isKeyword("contains") && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == xpLParen {
		p.next()
		p.next()
		path, err := p.parsePath()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != xpComma {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
		p.next()
		lit := p.peek()
		if lit.kind != xpString {
			return nil, xpParseErr(p.s, lit.pos)
		}
		p.next()
		if p.peek().kind != xpRParen {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
		p.next()
		return &xpContains{path: path, literal: lit.text}, nil
	}
	path, err := p.parsePath()
	if err != nil {
		return nil, err
	}
	if p.peek().kind == xpEq || p.peek().kind == xpNe {
		op := p.next().text
		lit := p.peek()
		if lit.kind != xpString && lit.kind != xpNumber {
			return nil, xpParseErr(p.s, lit.pos)
		}
		p.next()
		return &xpCompare{left: path, op: op, literal: lit.text}, nil
	}
	return path, nil
}

func (p *xpParser) parsePath() (*xpPath, *model.Error) {
	path := &xpPath{}
	if p.peek().kind == xpSlash {
		p.next()
		path.absolute = true
		if p.peek().kind == xpEOF || p.peek().kind == xpRParen || p.peek().kind == xpRBracket || p.peek().kind == xpComma {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
	}
	if p.peek().kind == xpDot {
		p.next()
		return path, nil
	}
	for {
		t := p.peek()
		if t.kind != xpIdent {
			return nil, xpParseErr(p.s, t.pos)
		}
		p.next()
		mod, name, ok := splitIdent(t.text)
		if !ok {
			return nil, xpParseErr(p.s, t.pos)
		}
		st := xpStep{q: model.QName{Module: mod, Name: name}}
		for p.peek().kind == xpLBracket {
			p.next()
			pred, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if p.peek().kind != xpRBracket {
				return nil, xpParseErr(p.s, p.peek().pos)
			}
			p.next()
			st.preds = append(st.preds, pred)
		}
		path.steps = append(path.steps, st)
		if p.peek().kind != xpSlash {
			break
		}
		p.next()
		if p.peek().kind == xpEOF {
			return nil, xpParseErr(p.s, p.peek().pos)
		}
	}
	return path, nil
}
