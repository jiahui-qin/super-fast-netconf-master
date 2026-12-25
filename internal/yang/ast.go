package yang

// Stmt is one parsed YANG statement: keyword [argument] (";" | "{" ... "}").
// Argument concatenation with '+' is folded into Arg during parsing.
type Stmt struct {
	Keyword  string
	Arg      string
	HasArg   bool
	Line     int
	Col      int
	Children []*Stmt

	// Set during module loading/compilation: the unit the statement came from
	// and the module context used to resolve prefixes and node namespaces.
	unit *fileUnit
	ctx  *modCtx
}

// first returns the first direct child whose keyword equals kw, or nil.
func (s *Stmt) first(kw string) *Stmt { return s.child(kw) }

func (s *Stmt) child(kw string) *Stmt {
	if s == nil {
		return nil
	}
	for _, c := range s.Children {
		if c.Keyword == kw {
			return c
		}
	}
	return nil
}

func (s *Stmt) children(kw string) []*Stmt {
	if s == nil {
		return nil
	}
	var out []*Stmt
	for _, c := range s.Children {
		if c.Keyword == kw {
			out = append(out, c)
		}
	}
	return out
}

// hasExtension reports whether kw is a prefixed extension invocation.
func hasExtension(kw string) bool {
	for i := 0; i < len(kw); i++ {
		if kw[i] == ':' {
			return true
		}
	}
	return false
}

func setCtx(s *Stmt, ctx *modCtx) {
	if s == nil {
		return
	}
	s.ctx = ctx
	for _, c := range s.Children {
		setCtx(c, ctx)
	}
}

func setUnit(s *Stmt, u *fileUnit) {
	if s == nil {
		return
	}
	s.unit = u
	for _, c := range s.Children {
		setUnit(c, u)
	}
}
