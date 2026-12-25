package value

import (
	"strings"

	"lighty-go/internal/model"
)

// LeafRefPath is the parsed form of a prefix-normalized YANG leafref path.
//
// Canonical grammar (docs/ARCH.md §7.2; the YANG compiler resolves every
// prefix to its module name before storing Type.LeafRefPath):
//
//	path        = absolutePath | relativePath
//	absolutePath   = "/" nodeStep { "/" nodeStep }
//	relativePath   = 1*("../") nodeStep { "/" nodeStep }   ; RFC 7950 path-arg
//	nodeStep       = qname { "[" pred "]" }
//	step           = ".." | nodeStep
//	pred        = qname "=" ( quoted | currentExpr )
//	quoted      = "'" { char | "\" char } "'" | DQUOTE { char | "\" char } DQUOTE
//	currentExpr = "current()" { "/" relStep }
//	relStep     = ".." | qname
//	qname       = module-name ":" local-name
//
// Whitespace around "/", "=", "[", "]" is accepted on input and removed by
// String(). A predicate on a ".." step is invalid. Predicates on steps are
// list-key equality filters; the literal is unescaped ("\\" and "\'").
//
// The schema compiler uses this parser to normalize Type.LeafRefPath and to
// resolve Type.LeafRefTarget statically (TargetQName + schema walk, ignoring
// predicates/current()). The datastore uses the AST for require-instance
// evaluation (docs/ARCH.md §6.5).
type LeafRefPath struct {
	Absolute bool
	Steps    []LeafRefStep
}

// LeafRefStep is one location step.
type LeafRefStep struct {
	// Parent is true for a ".." step (QName/Preds are then empty).
	Parent bool
	QName  model.QName
	Preds  []LeafRefPred
}

// LeafRefPred is one list-entry key predicate.
type LeafRefPred struct {
	Key        model.QName
	Literal    string
	HasLiteral bool
	// Current holds the relative steps after "current()" when HasLiteral is
	// false. It is non-empty for expression predicates.
	Current []LeafRefExprStep
}

// LeafRefExprStep is one step inside a current() relative expression.
type LeafRefExprStep struct {
	Parent bool
	QName  model.QName
}

// ParseLeafRefPath parses a prefix-normalized leafref path string.
func ParseLeafRefPath(s string) (*LeafRefPath, *model.Error) {
	if s == "" {
		return nil, invalid("leafref path is empty")
	}
	i := skipLeafWS(s, 0)
	p := &LeafRefPath{}
	if i < len(s) && s[i] == '/' {
		p.Absolute = true
		i++
	}
	if i >= len(s) {
		return nil, invalid("leafref path %q has no steps", s)
	}
	seenNode := false
	for {
		i = skipLeafWS(s, i)
		if i >= len(s) {
			return nil, invalid("leafref path %q has a trailing '/'", s)
		}
		if s[i] == '.' && i+1 < len(s) && s[i+1] == '.' {
			if p.Absolute && len(p.Steps) == 0 {
				return nil, invalid("absolute leafref path %q cannot start with '..'", s)
			}
			if seenNode {
				return nil, invalid("leafref path %q: '..' is only allowed at the start of a relative path", s)
			}
			i += 2
			j := skipLeafWS(s, i)
			if j < len(s) && s[j] == '[' {
				return nil, invalid("leafref path %q: predicates are not allowed on '..'", s)
			}
			p.Steps = append(p.Steps, LeafRefStep{Parent: true})
		} else {
			q, ni, err := parseLeafQName(s, i, "/[]= \t")
			if err != nil {
				return nil, err
			}
			seenNode = true
			step := LeafRefStep{QName: q}
			i = ni
			for {
				j := skipLeafWS(s, i)
				if j >= len(s) || s[j] != '[' {
					break
				}
				pred, pi, perr := parseLeafPred(s, j)
				if perr != nil {
					return nil, perr
				}
				step.Preds = append(step.Preds, pred)
				i = pi
			}
			p.Steps = append(p.Steps, step)
		}
		i = skipLeafWS(s, i)
		if i >= len(s) {
			break
		}
		if s[i] != '/' {
			return nil, invalid("leafref path %q: unexpected character %q", s, s[i])
		}
		i++
		if i >= len(s) {
			return nil, invalid("leafref path %q has a trailing '/'", s)
		}
	}
	if len(p.Steps) == 0 {
		return nil, invalid("leafref path %q has no steps", s)
	}
	// RFC 7950 path-arg: a relative leafref path MUST start with one or more
	// "../" steps (relative-path = 1*("../") descendant-path). A bare
	// "module:name" relative path is not valid YANG.
	if !p.Absolute && !p.Steps[0].Parent {
		return nil, invalid("relative leafref path %q must start with '../'", s)
	}
	return p, nil
}

func parseLeafPred(s string, i int) (LeafRefPred, int, *model.Error) {
	// s[i] == '['
	i++
	i = skipLeafWS(s, i)
	kstart := i
	for i < len(s) && s[i] != '=' && s[i] != ']' {
		i++
	}
	if i >= len(s) || s[i] != '=' {
		return LeafRefPred{}, 0, invalid("leafref path predicate missing '='")
	}
	keyStr := strings.TrimSpace(s[kstart:i])
	key, err := model.ParseQName(keyStr)
	if err != nil || key.Module == "" || key.Name == "" {
		return LeafRefPred{}, 0, invalid("leafref predicate key %q must be module-qualified", keyStr)
	}
	i++ // '='
	i = skipLeafWS(s, i)
	var pred LeafRefPred
	pred.Key = key
	if i < len(s) && (s[i] == '\'' || s[i] == '"') {
		quote := s[i]
		i++
		var b strings.Builder
		closed := false
		for i < len(s) {
			c := s[i]
			if c == '\\' {
				if i+1 >= len(s) {
					return LeafRefPred{}, 0, invalid("leafref predicate has a dangling escape")
				}
				b.WriteByte(s[i+1])
				i += 2
				continue
			}
			if c == quote {
				i++
				closed = true
				break
			}
			b.WriteByte(c)
			i++
		}
		if !closed {
			return LeafRefPred{}, 0, invalid("leafref predicate has an unterminated quoted literal")
		}
		pred.Literal = b.String()
		pred.HasLiteral = true
	} else if strings.HasPrefix(s[i:], "current()") {
		i += len("current()")
		for {
			j := skipLeafWS(s, i)
			if j >= len(s) || s[j] != '/' {
				break
			}
			i = skipLeafWS(s, j+1)
			if i >= len(s) {
				return LeafRefPred{}, 0, invalid("leafref current() expression has a trailing '/'")
			}
			if strings.HasPrefix(s[i:], "..") {
				i += 2
				pred.Current = append(pred.Current, LeafRefExprStep{Parent: true})
				continue
			}
			q, ni, qerr := parseLeafQName(s, i, "/] \t")
			if qerr != nil {
				return LeafRefPred{}, 0, qerr
			}
			pred.Current = append(pred.Current, LeafRefExprStep{QName: q})
			i = ni
		}
		if len(pred.Current) == 0 {
			return LeafRefPred{}, 0, invalid("leafref predicate current() requires a relative path")
		}
	} else {
		return LeafRefPred{}, 0, invalid("leafref predicate value must be a quoted literal or current()/... expression")
	}
	i = skipLeafWS(s, i)
	if i >= len(s) || s[i] != ']' {
		return LeafRefPred{}, 0, invalid("leafref path predicate missing ']'")
	}
	i++
	if pred.HasLiteral && len(pred.Current) > 0 {
		return LeafRefPred{}, 0, invalid("leafref predicate has both literal and expression")
	}
	if !pred.HasLiteral && len(pred.Current) == 0 {
		return LeafRefPred{}, 0, invalid("leafref predicate has no value")
	}
	return pred, i, nil
}

func parseLeafQName(s string, i int, delims string) (model.QName, int, *model.Error) {
	start := i
	for i < len(s) && strings.IndexByte(delims, s[i]) < 0 {
		i++
	}
	tok := s[start:i]
	if tok == "" {
		return model.QName{}, 0, invalid("leafref path %q: missing node name", s)
	}
	q, err := model.ParseQName(tok)
	if err != nil || q.Module == "" || q.Name == "" {
		return model.QName{}, 0, invalid("leafref path node %q must be module-qualified (module:name)", tok)
	}
	return q, i, nil
}

func skipLeafWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func escapeLeafLiteral(s string) string {
	if !strings.ContainsAny(s, `\'`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '\'':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// String renders the canonical prefix-normalized leafref path (no whitespace).
func (p *LeafRefPath) String() string {
	if p == nil {
		return ""
	}
	var b strings.Builder
	if p.Absolute {
		b.WriteByte('/')
	}
	for i, st := range p.Steps {
		if i > 0 {
			b.WriteByte('/')
		}
		if st.Parent {
			b.WriteString("..")
			continue
		}
		b.WriteString(st.QName.String())
		for _, pr := range st.Preds {
			b.WriteByte('[')
			b.WriteString(pr.Key.String())
			b.WriteByte('=')
			if pr.HasLiteral {
				b.WriteByte('\'')
				b.WriteString(escapeLeafLiteral(pr.Literal))
				b.WriteByte('\'')
			} else {
				b.WriteString("current()")
				for _, es := range pr.Current {
					b.WriteByte('/')
					if es.Parent {
						b.WriteString("..")
					} else {
						b.WriteString(es.QName.String())
					}
				}
			}
			b.WriteByte(']')
		}
	}
	return b.String()
}

// TargetQName returns the QName of the final node step (the leafref target),
// or false when the path ends with "..".
func (p *LeafRefPath) TargetQName() (model.QName, bool) {
	if p == nil || len(p.Steps) == 0 {
		return model.QName{}, false
	}
	last := p.Steps[len(p.Steps)-1]
	if last.Parent {
		return model.QName{}, false
	}
	return last.QName, true
}
