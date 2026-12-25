package yang

import (
	"strings"
)

type tokKind uint8

const (
	tokEOF tokKind = iota
	tokWord
	tokString
	tokLBrace
	tokRBrace
	tokSemi
)

type token struct {
	kind tokKind
	text string
	line int
	col  int
}

type lexer struct {
	origin string
	src    string
	pos    int
	line   int
	col    int
	buf    []byte // reusable decode buffer for escaped/multi-line quoted strings
}

func newLexer(origin, src string) *lexer {
	return &lexer{origin: origin, src: src, line: 1, col: 1}
}

func (l *lexer) advanceByte() {
	if l.pos >= len(l.src) {
		return
	}
	if l.src[l.pos] == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	l.pos++
}

func (l *lexer) skipSpaceAndComments() *Error {
	src := l.src
	for l.pos < len(src) {
		c := src[l.pos]
		switch c {
		case ' ', '\t', '\r', '\v', '\f':
			l.pos++
			l.col++
			continue
		case '\n':
			l.pos++
			l.line++
			l.col = 1
			continue
		}
		if c == '/' && l.pos+1 < len(src) {
			switch src[l.pos+1] {
			case '/':
				l.pos += 2
				l.col += 2
				for l.pos < len(src) && src[l.pos] != '\n' {
					l.pos++
					l.col++
				}
				continue
			case '*':
				startLine, startCol := l.line, l.col
				l.pos += 2
				l.col += 2
				closed := false
				for l.pos < len(src) {
					if src[l.pos] == '*' && l.pos+1 < len(src) && src[l.pos+1] == '/' {
						l.pos += 2
						l.col += 2
						closed = true
						break
					}
					if src[l.pos] == '\n' {
						l.pos++
						l.line++
						l.col = 1
					} else {
						l.pos++
						l.col++
					}
				}
				if !closed {
					return parseErr(l.origin, startLine, startCol, "unterminated block comment")
				}
				continue
			}
		}
		break
	}
	return nil
}

func isWordDelim(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\v', '\f', '{', '}', ';', '"', '\'':
		return true
	}
	return false
}

func (l *lexer) next() (token, *Error) {
	if err := l.skipSpaceAndComments(); err != nil {
		return token{}, err
	}
	if l.pos >= len(l.src) {
		return token{kind: tokEOF, line: l.line, col: l.col}, nil
	}
	startLine, startCol := l.line, l.col
	c := l.src[l.pos]
	switch c {
	case '{':
		l.advanceByte()
		return token{kind: tokLBrace, text: "{", line: startLine, col: startCol}, nil
	case '}':
		l.advanceByte()
		return token{kind: tokRBrace, text: "}", line: startLine, col: startCol}, nil
	case ';':
		l.advanceByte()
		return token{kind: tokSemi, text: ";", line: startLine, col: startCol}, nil
	case '"', '\'':
		s, err := l.readQuoted(c, startLine, startCol)
		if err != nil {
			return token{}, err
		}
		return token{kind: tokString, text: s, line: startLine, col: startCol}, nil
	}
	start := l.pos
	for l.pos < len(l.src) && !isWordDelim(l.src[l.pos]) {
		// A comment starts only at a word boundary; inside an unquoted token
		// a slash is just a character (URIs must be quoted in YANG anyway).
		if l.src[l.pos] == '/' && l.pos+1 < len(l.src) &&
			(l.src[l.pos+1] == '/' || l.src[l.pos+1] == '*') {
			break
		}
		l.pos++
	}
	l.col += l.pos - start
	if l.pos == start {
		// Should not happen; guard against infinite loops.
		l.advanceByte()
	}
	return token{kind: tokWord, text: l.src[start:l.pos], line: startLine, col: startCol}, nil
}

// readQuoted reads a single- or double-quoted YANG string. Double-quoted
// strings process the RFC 7950 escape sequences and line folding; both quote
// styles strip leading whitespace on continuation lines up to the column of
// the opening quote.
func (l *lexer) readQuoted(quote byte, openLine, openCol int) (string, *Error) {
	// Fast path: a single-line string with no escapes (and, for double-quoted
	// strings, no backslash) is exactly the source slice between the quotes.
	start := l.pos + 1
	for i := start; i < len(l.src); i++ {
		c := l.src[i]
		if c == quote {
			l.pos = i + 1
			l.col = openCol + (i - start) + 2
			return l.src[start:i], nil
		}
		if c == '\n' || c == '\r' || (quote == '"' && c == '\\') {
			break
		}
	}
	l.advanceByte() // opening quote
	b := l.buf[:0]
	for {
		if l.pos >= len(l.src) {
			l.buf = b
			return "", parseErr(l.origin, openLine, openCol, "unterminated %s-quoted string", quoteName(quote))
		}
		// Copy the run of ordinary characters in one slice append.
		from := l.pos
		i := from
		for i < len(l.src) {
			c := l.src[i]
			if c == quote || c == '\n' ||
				(c == '\r' && i+1 < len(l.src) && l.src[i+1] == '\n') ||
				(quote == '"' && c == '\\') {
				break
			}
			i++
		}
		if i > from {
			b = append(b, l.src[from:i]...)
			l.pos = i
			l.col += i - from
			continue
		}
		c := l.src[l.pos]
		if c == quote {
			l.advanceByte()
			s := string(b)
			l.buf = b[:0]
			return s, nil
		}
		if quote == '"' && c == '\\' {
			l.advanceByte()
			if l.pos >= len(l.src) {
				l.buf = b
				return "", parseErr(l.origin, l.line, l.col, "unterminated escape sequence in string")
			}
			e := l.src[l.pos]
			switch e {
			case 'n':
				b = append(b, '\n')
				l.advanceByte()
			case 't':
				b = append(b, '\t')
				l.advanceByte()
			case '"':
				b = append(b, '"')
				l.advanceByte()
			case '\\':
				b = append(b, '\\')
				l.advanceByte()
			case '\n':
				// Backslash line continuation removes the break and all
				// leading whitespace on the following line.
				l.advanceByte()
				for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t') {
					l.advanceByte()
				}
			case '\r':
				l.advanceByte()
				if l.pos < len(l.src) && l.src[l.pos] == '\n' {
					l.advanceByte()
				}
				for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t') {
					l.advanceByte()
				}
			default:
				// Be lenient: treat unknown escapes as the escaped character.
				b = append(b, e)
				l.advanceByte()
			}
			continue
		}
		if c == '\r' {
			l.advanceByte()
		}
		l.advanceByte()
		b = append(b, '\n')
		// Strip leading whitespace up to (and including) the column of
		// the opening quote.
		col := 1
		for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t' || l.src[l.pos] == '\r') && col <= openCol {
			if l.src[l.pos] == '\r' {
				l.advanceByte()
				continue
			}
			l.advanceByte()
			col++
		}
	}
}

func quoteName(q byte) string {
	if q == '"' {
		return "double"
	}
	return "single"
}

// validKeyword accepts a YANG keyword or a prefixed extension keyword.
func validKeyword(kw string) bool {
	if kw == "" {
		return false
	}
	if i := strings.IndexByte(kw, ':'); i >= 0 {
		if strings.IndexByte(kw[i+1:], ':') >= 0 {
			return false
		}
		return validIdentifier(kw[:i]) && validIdentifier(kw[i+1:])
	}
	return validIdentifier(kw)
}

// validIdentifier reports whether s matches identifier in RFC 7950 §6.4:
// [A-Za-z_][A-Za-z0-9_.-]*. Node/typedef/grouping declarations use this.
func validIdentifier(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c = s[i]
		if c == '_' || c == '-' || c == '.' ||
			(c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		return false
	}
	return true
}

type parser struct {
	l     *lexer
	tok   token
	arena []Stmt // statement storage for one source file; never reallocated
}

func (p *parser) advance() *Error {
	t, err := p.l.next()
	if err != nil {
		return err
	}
	p.tok = t
	return nil
}

// parseSource parses one YANG module or submodule source into its top-level
// statement.
func parseSource(origin, src string) (*Stmt, *Error) {
	if strings.HasPrefix(src, "\xef\xbb\xbf") {
		src = src[3:]
	}
	// Every statement is terminated by ';' or '{'; count those bytes quickly
	// (semicolons/braces inside strings/comments only over-estimate) so the
	// statement arena is one exact-ish allocation.
	est := strings.Count(src, ";") + strings.Count(src, "{")
	p := &parser{l: newLexer(origin, src), arena: make([]Stmt, 0, est)}
	if err := p.advance(); err != nil {
		return nil, err
	}
	if p.tok.kind == tokEOF {
		return nil, parseErr(origin, 1, 1, "empty YANG source")
	}
	st, err := p.parseStmt()
	if err != nil {
		return nil, err
	}
	if p.tok.kind != tokEOF {
		return nil, parseErr(origin, p.tok.line, p.tok.col, "unexpected %q after top-level statement", tokenDesc(p.tok))
	}
	return st, nil
}

func tokenDesc(t token) string {
	switch t.kind {
	case tokEOF:
		return "end of file"
	case tokLBrace:
		return "{"
	case tokRBrace:
		return "}"
	case tokSemi:
		return ";"
	default:
		return t.text
	}
}

func (p *parser) parseStmt() (*Stmt, *Error) {
	if p.tok.kind != tokWord {
		return nil, parseErr(p.l.origin, p.tok.line, p.tok.col, "expected statement keyword, got %q", tokenDesc(p.tok))
	}
	if !validKeyword(p.tok.text) {
		return nil, parseErr(p.l.origin, p.tok.line, p.tok.col, "invalid statement keyword %q", p.tok.text)
	}
	var st *Stmt
	if len(p.arena) < cap(p.arena) {
		p.arena = append(p.arena, Stmt{Keyword: p.tok.text, Line: int32(p.tok.line), Col: int32(p.tok.col)})
		st = &p.arena[len(p.arena)-1]
	} else {
		st = &Stmt{Keyword: p.tok.text, Line: int32(p.tok.line), Col: int32(p.tok.col)}
	}
	if err := p.advance(); err != nil {
		return nil, err
	}
	if p.tok.kind != tokSemi && p.tok.kind != tokLBrace && p.tok.kind != tokEOF {
		arg, hasArg, err := p.parseArgument()
		if err != nil {
			return nil, err
		}
		st.Arg, st.HasArg = arg, hasArg
	}
	switch p.tok.kind {
	case tokSemi:
		if err := p.advance(); err != nil {
			return nil, err
		}
		return st, nil
	case tokLBrace:
		if err := p.advance(); err != nil {
			return nil, err
		}
		for p.tok.kind != tokRBrace {
			if p.tok.kind == tokEOF {
				return nil, parseErr(p.l.origin, int(st.Line), int(st.Col), "unterminated block for statement %q", st.Keyword)
			}
			child, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			st.Children = append(st.Children, child)
		}
		if err := p.advance(); err != nil {
			return nil, err
		}
		return st, nil
	default:
		return nil, parseErr(p.l.origin, p.tok.line, p.tok.col, "expected ';' or '{' after statement %q, got %q", st.Keyword, tokenDesc(p.tok))
	}
}

// parseArgument reads a statement argument. A quoted argument may be followed
// by '+' and another string token; concatenation folds into one value.
func (p *parser) parseArgument() (string, bool, *Error) {
	if p.tok.kind != tokWord && p.tok.kind != tokString {
		return "", false, parseErr(p.l.origin, p.tok.line, p.tok.col, "expected argument, got %q", tokenDesc(p.tok))
	}
	first := p.tok
	if err := p.advance(); err != nil {
		return "", false, err
	}
	if p.tok.kind != tokWord || p.tok.text != "+" {
		return first.text, true, nil
	}
	var b strings.Builder
	b.WriteString(first.text)
	for p.tok.kind == tokWord && p.tok.text == "+" {
		plusLine, plusCol := p.tok.line, p.tok.col
		if err := p.advance(); err != nil {
			return "", false, err
		}
		if p.tok.kind != tokString && p.tok.kind != tokWord {
			return "", false, parseErr(p.l.origin, plusLine, plusCol, "expected string after '+' in argument")
		}
		b.WriteString(p.tok.text)
		if err := p.advance(); err != nil {
			return "", false, err
		}
	}
	return b.String(), true, nil
}
