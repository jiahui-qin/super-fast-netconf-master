package yang

import (
	"fmt"
	"strings"
)

// Error is a located YANG parsing, loading or compilation error. Line/Col
// point at the offending statement in Origin; Path is the schema path (when
// known) and Module the declaring module name.
type Error struct {
	Origin string
	Module string
	Line   int
	Col    int
	Path   string
	Msg    string
	Cause  error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("yang")
	if e.Module != "" {
		b.WriteString(": module ")
		b.WriteString(e.Module)
	}
	if e.Origin != "" {
		b.WriteString(": ")
		b.WriteString(e.Origin)
	}
	if e.Line > 0 {
		fmt.Fprintf(&b, ":%d", e.Line)
		if e.Col > 0 {
			fmt.Fprintf(&b, ":%d", e.Col)
		}
	}
	if e.Path != "" {
		b.WriteString(" at ")
		b.WriteString(e.Path)
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	if e.Cause != nil {
		b.WriteString(": ")
		b.WriteString(e.Cause.Error())
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Cause }

func parseErr(origin string, line, col int, format string, args ...any) *Error {
	return &Error{Origin: origin, Line: line, Col: col, Msg: fmt.Sprintf(format, args...)}
}

func stmtErr(s *Stmt, path, format string, args ...any) *Error {
	e := &Error{Line: s.Line, Col: s.Col, Path: path, Msg: fmt.Sprintf(format, args...)}
	if s.ctx != nil {
		e.Module = s.ctx.name
		e.Origin = s.ctx.origin
	}
	if e.Module == "" && s.unit != nil {
		e.Module = s.unit.name
		e.Origin = s.unit.origin
	}
	return e
}
