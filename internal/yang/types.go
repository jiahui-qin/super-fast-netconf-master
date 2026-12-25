package yang

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type typeSpec struct {
	typ         *model.Type
	hasDefault  bool
	defaultLex  string
	defaultCtx  *modCtx
	defaultLine int
	units       string
	hasUnits    bool
}

var builtinTypes = map[string]bool{
	"string": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"decimal64": true, "boolean": true, "empty": true, "binary": true,
	"bits": true, "enumeration": true, "union": true, "identityref": true,
	"leafref": true, "instance-identifier": true,
}

func (c *compiler) cloneType(t *model.Type) *model.Type {
	if t == nil {
		return nil
	}
	nt := &model.Type{
		Kind:               t.Kind,
		FractionDigits:     t.FractionDigits,
		LeafRefPath:        t.LeafRefPath,
		RequireInstance:    t.RequireInstance,
		HasRequireInstance: t.HasRequireInstance,
		LeafRefTarget:      nil,
	}
	if len(t.Ranges) > 0 {
		nt.Ranges = append([]model.Range(nil), t.Ranges...)
	}
	if len(t.Lengths) > 0 {
		nt.Lengths = append([]model.Range(nil), t.Lengths...)
	}
	if len(t.Patterns) > 0 {
		nt.Patterns = append([]model.Pattern(nil), t.Patterns...)
	}
	if len(t.Enums) > 0 {
		nt.Enums = append([]model.Enum(nil), t.Enums...)
	}
	if len(t.Bits) > 0 {
		nt.Bits = append([]model.Bit(nil), t.Bits...)
	}
	if len(t.IdentityBases) > 0 {
		nt.IdentityBases = append([]model.QName(nil), t.IdentityBases...)
	}
	if len(t.Union) > 0 {
		nt.Union = make([]*model.Type, len(t.Union))
		for i, m := range t.Union {
			nt.Union[i] = c.cloneType(m)
		}
	}
	if t.Kind == model.TypeLeafRef {
		if meta := c.typeMeta[t]; meta != nil {
			cp := *meta
			c.typeMeta[nt] = &cp
		}
	}
	return nt
}

func (c *compiler) cloneTypeSpec(in *typeSpec) *typeSpec {
	out := &typeSpec{
		typ:         c.cloneType(in.typ),
		hasDefault:  in.hasDefault,
		defaultLex:  in.defaultLex,
		defaultCtx:  in.defaultCtx,
		units:       in.units,
		hasUnits:    in.hasUnits,
		defaultLine: in.defaultLine,
	}
	return out
}

func (c *compiler) compileTypeStmt(sc *scope, st *Stmt, path string) (*typeSpec, *Error) {
	if st == nil || !st.HasArg || st.Arg == "" {
		return nil, stmtErr(st, path, "type statement requires a type name")
	}
	arg := st.Arg
	if builtinTypes[arg] {
		return c.buildBuiltinType(sc, st, arg, path)
	}
	decl, err := c.lookupTypedef(sc, st, arg, path)
	if err != nil {
		return nil, err
	}
	tmpl, err := c.resolveTypedef(decl, path)
	if err != nil {
		return nil, err
	}
	spec := c.cloneTypeSpec(tmpl)
	if err := c.applyTypeRestrictions(spec, st, path, true); err != nil {
		return nil, err
	}
	return spec, nil
}

func (c *compiler) resolveTypedef(decl *typedefDecl, path string) (*typeSpec, *Error) {
	if decl.tmpl != nil {
		return decl.tmpl, nil
	}
	if decl.resolving {
		return nil, stmtErr(decl.stmt, "typedef "+decl.stmt.Arg, "cyclic typedef definition %q", decl.stmt.Arg)
	}
	decl.resolving = true
	defer func() { decl.resolving = false }()
	st := decl.stmt
	tpath := "typedef " + st.Arg
	var typeStmt, unitsStmt, defStmt *Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "type":
			if typeStmt != nil {
				return nil, stmtErr(ch, tpath, "duplicate type statement in typedef %q", st.Arg)
			}
			typeStmt = ch
		case "units":
			if unitsStmt != nil {
				return nil, stmtErr(ch, tpath, "duplicate units statement in typedef %q", st.Arg)
			}
			unitsStmt = ch
		case "default":
			if defStmt != nil {
				return nil, stmtErr(ch, tpath, "duplicate default statement in typedef %q", st.Arg)
			}
			defStmt = ch
		case "description", "reference", "status", "if-feature":
		default:
			return nil, stmtErr(ch, tpath, "unexpected statement %q in typedef", ch.Keyword)
		}
	}
	if typeStmt == nil {
		return nil, stmtErr(st, tpath, "typedef %q requires a type statement", st.Arg)
	}
	spec, err := c.compileTypeStmt(decl.scope, typeStmt, tpath)
	if err != nil {
		return nil, err
	}
	if unitsStmt != nil {
		if !unitsStmt.HasArg {
			return nil, stmtErr(unitsStmt, tpath, "units requires an argument")
		}
		spec.units = unitsStmt.Arg
		spec.hasUnits = true
	}
	if defStmt != nil {
		if !defStmt.HasArg {
			return nil, stmtErr(defStmt, tpath, "default requires a value")
		}
		spec.hasDefault = true
		spec.defaultLex = defStmt.Arg
		spec.defaultCtx = defStmt.ctx
		spec.defaultLine = int(defStmt.Line)
	}
	decl.tmpl = spec
	return spec, nil
}

func (c *compiler) buildBuiltinType(sc *scope, st *Stmt, name, path string) (*typeSpec, *Error) {
	t := &model.Type{}
	spec := &typeSpec{typ: t}
	ctx := st.ctx

	rejectUnknown := func(allowed map[string]bool) *Error {
		for _, ch := range st.Children {
			if hasExtension(ch.Keyword) || allowed[ch.Keyword] {
				continue
			}
			return stmtErr(ch, path, "unexpected statement %q for type %s", ch.Keyword, name)
		}
		return nil
	}
	only := func(kws ...string) map[string]bool {
		m := map[string]bool{}
		for _, k := range kws {
			m[k] = true
		}
		return m
	}

	switch name {
	case "string":
		t.Kind = model.TypeString
		if err := rejectUnknown(only("length", "pattern")); err != nil {
			return nil, err
		}
		if err := c.applyLengthFromChildren(t, st, model.TypeString, path); err != nil {
			return nil, err
		}
		for _, pat := range st.children("pattern") {
			p, perr := c.compilePattern(pat, path)
			if perr != nil {
				return nil, perr
			}
			t.Patterns = append(t.Patterns, p)
		}
		if len(st.children("length")) > 1 {
			return nil, stmtErr(st.children("length")[1], path, "multiple length restrictions on string")
		}
	case "int8", "int16", "int32", "int64", "uint8", "uint16", "uint32", "uint64":
		t.Kind = intKindFromName(name)
		if err := rejectUnknown(only("range")); err != nil {
			return nil, err
		}
		if err := c.applyRangeFromChildren(t, st, path, false, nil); err != nil {
			return nil, err
		}
	case "decimal64":
		t.Kind = model.TypeDecimal64
		if err := rejectUnknown(only("fraction-digits", "range")); err != nil {
			return nil, err
		}
		fds := st.children("fraction-digits")
		if len(fds) == 0 {
			return nil, stmtErr(st, path, "decimal64 requires fraction-digits")
		}
		if len(fds) > 1 {
			return nil, stmtErr(fds[1], path, "duplicate fraction-digits")
		}
		n, nerr := strconv.ParseUint(fds[0].Arg, 10, 8)
		if nerr != nil || n < 1 || n > 18 {
			return nil, stmtErr(fds[0], path, "fraction-digits must be between 1 and 18, got %q", fds[0].Arg)
		}
		t.FractionDigits = uint8(n)
		if err := c.applyRangeFromChildren(t, st, path, false, nil); err != nil {
			return nil, err
		}
	case "boolean":
		t.Kind = model.TypeBoolean
		if err := rejectUnknown(only()); err != nil {
			return nil, err
		}
	case "empty":
		t.Kind = model.TypeEmpty
		if err := rejectUnknown(only()); err != nil {
			return nil, err
		}
	case "binary":
		t.Kind = model.TypeBinary
		if err := rejectUnknown(only("length")); err != nil {
			return nil, err
		}
		if err := c.applyLengthFromChildren(t, st, model.TypeBinary, path); err != nil {
			return nil, err
		}
	case "bits":
		t.Kind = model.TypeBits
		if err := rejectUnknown(only("bit")); err != nil {
			return nil, err
		}
		if err := c.parseBits(t, st, path); err != nil {
			return nil, err
		}
	case "enumeration":
		t.Kind = model.TypeEnumeration
		if err := rejectUnknown(only("enum")); err != nil {
			return nil, err
		}
		if err := c.parseEnums(t, st, path); err != nil {
			return nil, err
		}
	case "union":
		t.Kind = model.TypeUnion
		if err := rejectUnknown(only("type")); err != nil {
			return nil, err
		}
		types := st.children("type")
		if len(types) == 0 {
			return nil, stmtErr(st, path, "union requires at least one member type")
		}
		for _, mt := range types {
			member, merr := c.compileTypeStmt(sc, mt, path)
			if merr != nil {
				return nil, merr
			}
			t.Union = append(t.Union, member.typ)
		}
	case "identityref":
		t.Kind = model.TypeIdentityRef
		if err := rejectUnknown(only("base")); err != nil {
			return nil, err
		}
		bases := st.children("base")
		if len(bases) == 0 {
			return nil, stmtErr(st, path, "identityref requires at least one base statement")
		}
		if ctx.yangVersion == "1.0" && len(bases) > 1 {
			return nil, stmtErr(bases[1], path, "multiple base statements require YANG 1.1")
		}
		seen := map[model.QName]bool{}
		for _, bs := range bases {
			if !bs.HasArg {
				return nil, stmtErr(bs, path, "base requires an identity name")
			}
			bq, berr := resolveQName(bs, bs.Arg, true, path)
			if berr != nil {
				return nil, berr
			}
			if c.schema.IdentityIndex[bq] == nil {
				return nil, stmtErr(bs, path, "identityref base identity %s is not defined", bq)
			}
			if seen[bq] {
				return nil, stmtErr(bs, path, "duplicate base identity %s", bq)
			}
			seen[bq] = true
			t.IdentityBases = append(t.IdentityBases, bq)
		}
	case "leafref":
		t.Kind = model.TypeLeafRef
		t.RequireInstance = true
		if err := rejectUnknown(only("path", "require-instance")); err != nil {
			return nil, err
		}
		paths := st.children("path")
		if len(paths) == 0 {
			return nil, stmtErr(st, path, "leafref requires a path statement")
		}
		if len(paths) > 1 {
			return nil, stmtErr(paths[1], path, "duplicate path statement on leafref")
		}
		if !paths[0].HasArg || paths[0].Arg == "" {
			return nil, stmtErr(paths[0], path, "leafref path requires an argument")
		}
		norm, nerr := normalizeLeafRefPath(paths[0], paths[0].Arg, path)
		if nerr != nil {
			return nil, nerr
		}
		lp, perr := value.ParseLeafRefPath(norm)
		if perr != nil {
			return nil, stmtErr(paths[0], path, "invalid leafref path %q: %s", paths[0].Arg, perr.Message)
		}
		t.LeafRefPath = lp.String()
		c.typeMeta[t] = &typeMeta{
			rawPath: paths[0].Arg, normPath: t.LeafRefPath,
			line: int(paths[0].Line), col: int(paths[0].Col), ctx: paths[0].ctx,
		}
		if reqs := st.children("require-instance"); len(reqs) > 0 {
			if verr := c.versionCheck1_1(reqs[0], path, "leafref require-instance"); verr != nil {
				return nil, verr
			}
			if len(reqs) > 1 {
				return nil, stmtErr(reqs[1], path, "duplicate require-instance")
			}
			v, verr := parseBoolStmt(reqs[0], path)
			if verr != nil {
				return nil, verr
			}
			t.RequireInstance = v
			t.HasRequireInstance = true
		}
	case "instance-identifier":
		t.Kind = model.TypeInstanceIdentifier
		t.RequireInstance = true
		if err := rejectUnknown(only("require-instance")); err != nil {
			return nil, err
		}
		if reqs := st.children("require-instance"); len(reqs) > 0 {
			if verr := c.versionCheck1_1(reqs[0], path, "instance-identifier require-instance"); verr != nil {
				return nil, verr
			}
			if len(reqs) > 1 {
				return nil, stmtErr(reqs[1], path, "duplicate require-instance")
			}
			v, verr := parseBoolStmt(reqs[0], path)
			if verr != nil {
				return nil, verr
			}
			t.RequireInstance = v
			t.HasRequireInstance = true
		}
	}
	return spec, nil
}

func intKindFromName(n string) model.TypeKind {
	switch n {
	case "int8":
		return model.TypeInt8
	case "int16":
		return model.TypeInt16
	case "int32":
		return model.TypeInt32
	case "int64":
		return model.TypeInt64
	case "uint8":
		return model.TypeUint8
	case "uint16":
		return model.TypeUint16
	case "uint32":
		return model.TypeUint32
	default:
		return model.TypeUint64
	}
}

func (c *compiler) parseBits(t *model.Type, st *Stmt, path string) *Error {
	seenName := map[string]bool{}
	seenPos := map[uint32]bool{}
	var maxPos int64 = -1
	for _, bs := range st.children("bit") {
		if !bs.HasArg || !validIdentifier(bs.Arg) {
			return stmtErr(bs, path, "invalid bit name %q", bs.Arg)
		}
		if seenName[bs.Arg] {
			return stmtErr(bs, path, "duplicate bit %q", bs.Arg)
		}
		seenName[bs.Arg] = true
		var pos uint32
		if ps := bs.children("position"); len(ps) > 0 {
			if len(ps) > 1 {
				return stmtErr(ps[1], path, "duplicate position for bit %q", bs.Arg)
			}
			v, err := strconv.ParseUint(ps[0].Arg, 10, 32)
			if err != nil {
				return stmtErr(ps[0], path, "invalid bit position %q", ps[0].Arg)
			}
			pos = uint32(v)
		} else {
			if maxPos+1 > math.MaxUint32 {
				return stmtErr(bs, path, "bit position overflow")
			}
			pos = uint32(maxPos + 1)
		}
		for _, ch := range bs.Children {
			if hasExtension(ch.Keyword) {
				continue
			}
			switch ch.Keyword {
			case "position", "description", "reference", "status", "if-feature":
			default:
				return stmtErr(ch, path, "unexpected statement %q in bit", ch.Keyword)
			}
		}
		if seenPos[pos] {
			return stmtErr(bs, path, "duplicate bit position %d", pos)
		}
		seenPos[pos] = true
		if int64(pos) > maxPos {
			maxPos = int64(pos)
		}
		t.Bits = append(t.Bits, model.Bit{Name: bs.Arg, Position: pos})
	}
	if len(t.Bits) == 0 {
		return stmtErr(st, path, "bits type requires at least one bit statement")
	}
	sort.SliceStable(t.Bits, func(i, j int) bool { return t.Bits[i].Position < t.Bits[j].Position })
	return nil
}

func (c *compiler) parseEnums(t *model.Type, st *Stmt, path string) *Error {
	seen := map[string]bool{}
	var maxVal int64 = -1
	for _, es := range st.children("enum") {
		if !es.HasArg || !validIdentifier(es.Arg) {
			return stmtErr(es, path, "invalid enum name %q", es.Arg)
		}
		if seen[es.Arg] {
			return stmtErr(es, path, "duplicate enum %q", es.Arg)
		}
		seen[es.Arg] = true
		var val int64
		if vs := es.children("value"); len(vs) > 0 {
			if len(vs) > 1 {
				return stmtErr(vs[1], path, "duplicate value for enum %q", es.Arg)
			}
			v, err := strconv.ParseInt(vs[0].Arg, 10, 32)
			if err != nil {
				return stmtErr(vs[0], path, "invalid enum value %q", vs[0].Arg)
			}
			val = v
		} else {
			if maxVal+1 > math.MaxInt32 {
				return stmtErr(es, path, "enum value overflow")
			}
			val = maxVal + 1
		}
		for _, ch := range es.Children {
			if hasExtension(ch.Keyword) {
				continue
			}
			switch ch.Keyword {
			case "value", "description", "reference", "status", "if-feature":
			default:
				return stmtErr(ch, path, "unexpected statement %q in enum", ch.Keyword)
			}
		}
		if val > maxVal {
			maxVal = val
		}
		t.Enums = append(t.Enums, model.Enum{Name: es.Arg, Value: int32(val)})
	}
	if len(t.Enums) == 0 {
		return stmtErr(st, path, "enumeration requires at least one enum statement")
	}
	return nil
}

func (c *compiler) compilePattern(pat *Stmt, path string) (model.Pattern, *Error) {
	if !pat.HasArg {
		return model.Pattern{}, stmtErr(pat, path, "pattern requires a regular expression argument")
	}
	inverted := false
	for _, ch := range pat.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "modifier":
			if ch.ctx != nil && ch.ctx.yangVersion == "1.0" {
				return model.Pattern{}, stmtErr(ch, path, "pattern modifier requires YANG 1.1")
			}
			if ch.Arg != "invert-match" {
				return model.Pattern{}, stmtErr(ch, path, "unsupported pattern modifier %q", ch.Arg)
			}
			inverted = true
		case "description", "reference", "error-message", "error-app-tag":
		default:
			return model.Pattern{}, stmtErr(ch, path, "unexpected statement %q in pattern", ch.Keyword)
		}
	}
	expr := "^(?:" + pat.Arg + ")$"
	re, rerr := c.cachedCompile(expr, pat.Arg)
	if rerr != nil {
		return model.Pattern{}, stmtErr(pat, path, "invalid pattern %q: %v", pat.Arg, rerr)
	}
	return model.Pattern{Expr: expr, Re: re, Inverted: inverted}, nil
}

// cachedCompile avoids recompiling identical pattern expressions within one
// load (for example typedefs that repeat the same IPv6 pattern), using an
// inline fixed-size cache to avoid extra heap allocations.
func (c *compiler) cachedCompile(expr, arg string) (*regexp.Regexp, error) {
	for i := 0; i < c.patternN; i++ {
		if c.patterns[i].arg == arg {
			return c.patterns[i].re, c.patterns[i].err
		}
	}
	re, err := regexp.Compile(expr)
	if c.patternN < len(c.patterns) {
		c.patterns[c.patternN] = patternCacheEntry{arg: arg, re: re, err: err}
		c.patternN++
	}
	return re, err
}

func (c *compiler) applyTypeRestrictions(spec *typeSpec, st *Stmt, path string, derived bool) *Error {
	t := spec.typ
	seenRange := false
	seenLength := false
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "range":
			if seenRange {
				return stmtErr(ch, path, "duplicate range restriction")
			}
			seenRange = true
			if t.Kind != model.TypeInt8 && t.Kind != model.TypeInt16 && t.Kind != model.TypeInt32 &&
				t.Kind != model.TypeInt64 && t.Kind != model.TypeUint8 && t.Kind != model.TypeUint16 &&
				t.Kind != model.TypeUint32 && t.Kind != model.TypeUint64 && t.Kind != model.TypeDecimal64 {
				return stmtErr(ch, path, "range restriction is not valid for type %s", t.Kind)
			}
			if err := c.applyRangeFromChildren(t, st, path, derived, t); err != nil {
				return err
			}
		case "length":
			if seenLength {
				return stmtErr(ch, path, "duplicate length restriction")
			}
			seenLength = true
			if t.Kind != model.TypeString && t.Kind != model.TypeBinary {
				return stmtErr(ch, path, "length restriction is not valid for type %s", t.Kind)
			}
			if err := c.applyLengthFromChildren(t, st, t.Kind, path); err != nil {
				return err
			}
		case "pattern":
			if t.Kind != model.TypeString {
				return stmtErr(ch, path, "pattern restriction is not valid for type %s", t.Kind)
			}
			p, perr := c.compilePattern(ch, path)
			if perr != nil {
				return perr
			}
			t.Patterns = append(t.Patterns, p)
		case "fraction-digits", "enum", "bit", "base", "path", "require-instance", "type", "value", "position":
			if derived {
				return stmtErr(ch, path, "restriction %q is not allowed when deriving from a typedef", ch.Keyword)
			}
			return stmtErr(ch, path, "unexpected statement %q for type %s", ch.Keyword, t.Kind)
		default:
			return stmtErr(ch, path, "unexpected statement %q for type %s", ch.Keyword, t.Kind)
		}
	}
	return nil
}

// applyRangeFromChildren parses all single range restriction child of st and
// applies it to t. base, when non-nil, is the base type whose effective range
// must contain the new range.
func (c *compiler) applyRangeFromChildren(t *model.Type, st *Stmt, path string, _ bool, base *model.Type) *Error {
	rs := st.children("range")
	if len(rs) == 0 {
		return nil
	}
	if len(rs) > 1 {
		return stmtErr(rs[1], path, "duplicate range statement")
	}
	ranges, err := parseRangesForType(rs[0], t.Kind, t.FractionDigits, path)
	if err != nil {
		return err
	}
	if base != nil && len(base.Ranges) > 0 {
		if err := checkRangeSubset(base, t, ranges, path); err != nil {
			return stmtErr(rs[0], path, "%s", err.Msg)
		}
	}
	t.Ranges = ranges
	return nil
}

func (c *compiler) applyLengthFromChildren(t *model.Type, st *Stmt, kind model.TypeKind, path string) *Error {
	ls := st.children("length")
	if len(ls) == 0 {
		return nil
	}
	if len(ls) > 1 {
		return stmtErr(ls[1], path, "duplicate length statement")
	}
	formatted, intervals, err := parseLengthRanges(ls[0], path)
	if err != nil {
		return err
	}
	if len(t.Lengths) > 0 {
		baseInts, berr := lengthsToIntervals(t.Lengths, path)
		if berr != nil {
			return berr
		}
		if !intervalsSubsetUint(intervals, baseInts) {
			return stmtErr(ls[0], path, "length restriction %q is not a subset of the base type's length", ls[0].Arg)
		}
	}
	t.Lengths = formatted
	return nil
}

// --- range/length parsing and subset checking ---

type intInterval struct{ lo, hi int64 }
type uintInterval struct{ lo, hi uint64 }

func splitRangeParts(arg string, path string, s *Stmt) ([]string, *Error) {
	raw := strings.Split(arg, "|")
	parts := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			return nil, stmtErr(s, path, "empty range interval in %q", arg)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return nil, stmtErr(s, path, "empty range expression")
	}
	return parts, nil
}

func rangePartBounds(part string, s *Stmt, path string) (string, string, *Error) {
	if i := strings.Index(part, ".."); i >= 0 {
		lo := strings.TrimSpace(part[:i])
		hi := strings.TrimSpace(part[i+2:])
		if lo == "" || hi == "" || strings.Contains(hi, "..") {
			return "", "", stmtErr(s, path, "invalid range interval %q", part)
		}
		return lo, hi, nil
	}
	return part, part, nil
}

func parseRangesForType(st *Stmt, kind model.TypeKind, fd uint8, path string) ([]model.Range, *Error) {
	if !st.HasArg || strings.TrimSpace(st.Arg) == "" {
		return nil, stmtErr(st, path, "range requires an argument")
	}
	parts, err := splitRangeParts(st.Arg, path, st)
	if err != nil {
		return nil, err
	}
	var out []model.Range
	switch kind {
	case model.TypeInt8, model.TypeInt16, model.TypeInt32, model.TypeInt64:
		loBound, hiBound := signedTypeBounds(kind)
		var prevHi int64
		first := true
		for _, part := range parts {
			loS, hiS, berr := rangePartBounds(part, st, path)
			if berr != nil {
				return nil, berr
			}
			lo, lerr := parseSignedBound(loS, loBound, hiBound)
			if lerr != nil {
				return nil, stmtErr(st, path, "invalid %s range bound %q", kind, loS)
			}
			hi, herr := parseSignedBound(hiS, loBound, hiBound)
			if herr != nil {
				return nil, stmtErr(st, path, "invalid %s range bound %q", kind, hiS)
			}
			if lo > hi {
				return nil, stmtErr(st, path, "range interval %q has min > max", part)
			}
			if !first && lo <= prevHi {
				return nil, stmtErr(st, path, "range intervals must be ascending and non-overlapping: %q", st.Arg)
			}
			first = false
			prevHi = hi
			out = append(out, model.Range{Min: strconv.FormatInt(lo, 10), Max: strconv.FormatInt(hi, 10)})
		}
	case model.TypeUint8, model.TypeUint16, model.TypeUint32, model.TypeUint64:
		_, hiBound := unsignedTypeBounds(kind)
		var prevHi uint64
		first := true
		for _, part := range parts {
			loS, hiS, berr := rangePartBounds(part, st, path)
			if berr != nil {
				return nil, berr
			}
			lo, lerr := parseUnsignedBound(loS, hiBound)
			if lerr != nil {
				return nil, stmtErr(st, path, "invalid %s range bound %q", kind, loS)
			}
			hi, herr := parseUnsignedBound(hiS, hiBound)
			if herr != nil {
				return nil, stmtErr(st, path, "invalid %s range bound %q", kind, hiS)
			}
			if lo > hi {
				return nil, stmtErr(st, path, "range interval %q has min > max", part)
			}
			if !first && lo <= prevHi {
				return nil, stmtErr(st, path, "range intervals must be ascending and non-overlapping: %q", st.Arg)
			}
			first = false
			prevHi = hi
			out = append(out, model.Range{Min: strconv.FormatUint(lo, 10), Max: strconv.FormatUint(hi, 10)})
		}
	case model.TypeDecimal64:
		var prevHi int64
		first := true
		for _, part := range parts {
			loS, hiS, berr := rangePartBounds(part, st, path)
			if berr != nil {
				return nil, berr
			}
			lo, lerr := parseDecimalBound(loS, fd)
			if lerr != nil {
				return nil, stmtErr(st, path, "invalid decimal64 range bound %q", loS)
			}
			hi, herr := parseDecimalBound(hiS, fd)
			if herr != nil {
				return nil, stmtErr(st, path, "invalid decimal64 range bound %q", hiS)
			}
			if lo > hi {
				return nil, stmtErr(st, path, "range interval %q has min > max", part)
			}
			if !first && lo <= prevHi {
				return nil, stmtErr(st, path, "range intervals must be ascending and non-overlapping: %q", st.Arg)
			}
			first = false
			prevHi = hi
			out = append(out, model.Range{Min: formatDecimalScaled(lo, int(fd)), Max: formatDecimalScaled(hi, int(fd))})
		}
	default:
		return nil, stmtErr(st, path, "range restriction is not valid for type %s", kind)
	}
	return out, nil
}

func parseLengthRanges(st *Stmt, path string) ([]model.Range, []uintInterval, *Error) {
	if !st.HasArg || strings.TrimSpace(st.Arg) == "" {
		return nil, nil, stmtErr(st, path, "length requires an argument")
	}
	parts, err := splitRangeParts(st.Arg, path, st)
	if err != nil {
		return nil, nil, err
	}
	var out []model.Range
	var ints []uintInterval
	var prevHi uint64
	first := true
	for _, part := range parts {
		loS, hiS, berr := rangePartBounds(part, st, path)
		if berr != nil {
			return nil, nil, berr
		}
		lo, lerr := parseUnsignedBound(loS, math.MaxUint64)
		if lerr != nil {
			return nil, nil, stmtErr(st, path, "invalid length bound %q", loS)
		}
		hi, herr := parseUnsignedBound(hiS, math.MaxUint64)
		if herr != nil {
			return nil, nil, stmtErr(st, path, "invalid length bound %q", hiS)
		}
		if lo > hi {
			return nil, nil, stmtErr(st, path, "length interval %q has min > max", part)
		}
		if !first && lo <= prevHi {
			return nil, nil, stmtErr(st, path, "length intervals must be ascending and non-overlapping: %q", st.Arg)
		}
		first = false
		prevHi = hi
		out = append(out, model.Range{Min: strconv.FormatUint(lo, 10), Max: strconv.FormatUint(hi, 10)})
		ints = append(ints, uintInterval{lo, hi})
	}
	return out, ints, nil
}

func signedTypeBounds(k model.TypeKind) (int64, int64) {
	switch k {
	case model.TypeInt8:
		return -1 << 7, 1<<7 - 1
	case model.TypeInt16:
		return -1 << 15, 1<<15 - 1
	case model.TypeInt32:
		return -1 << 31, 1<<31 - 1
	default:
		return math.MinInt64, math.MaxInt64
	}
}

func unsignedTypeBounds(k model.TypeKind) (uint64, uint64) {
	switch k {
	case model.TypeUint8:
		return 0, 1<<8 - 1
	case model.TypeUint16:
		return 0, 1<<16 - 1
	case model.TypeUint32:
		return 0, 1<<32 - 1
	default:
		return 0, math.MaxUint64
	}
}

func parseSignedBound(s string, loBound, hiBound int64) (int64, *Error) {
	switch s {
	case "min":
		return loBound, nil
	case "max":
		return hiBound, nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < loBound || v > hiBound {
		return 0, stmtErr(&Stmt{}, "", "invalid bound %q", s)
	}
	return v, nil
}

func parseUnsignedBound(s string, hiBound uint64) (uint64, *Error) {
	switch s {
	case "min":
		return 0, nil
	case "max":
		return hiBound, nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v > hiBound {
		return 0, stmtErr(&Stmt{}, "", "invalid bound %q", s)
	}
	return v, nil
}

func parseDecimalBound(s string, fd uint8) (int64, *Error) {
	switch s {
	case "min":
		return math.MinInt64, nil
	case "max":
		return math.MaxInt64, nil
	}
	v, ok := parseDecimalScaled(s, int(fd))
	if !ok {
		return 0, stmtErr(&Stmt{}, "", "invalid decimal64 bound %q", s)
	}
	return v, nil
}

// parseDecimalScaled parses a strict decimal64 lexical into scaled int64.
func parseDecimalScaled(s string, fd int) (int64, bool) {
	if s == "" {
		return 0, false
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	intPart, fracPart := s, ""
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart, fracPart = s[:dot], s[dot+1:]
		if intPart == "" || fracPart == "" {
			return 0, false
		}
	}
	if !allDigitsASCII(intPart) || (fracPart != "" && !allDigitsASCII(fracPart)) {
		return 0, false
	}
	if len(fracPart) > fd {
		return 0, false
	}
	fracPart += strings.Repeat("0", fd-len(fracPart))
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		digits = "0"
	}
	if neg && digits != "0" {
		digits = "-" + digits
	}
	v, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func allDigitsASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

var pow10Table = [...]uint64{
	1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000,
	1000000000, 10000000000, 100000000000, 1000000000000,
	10000000000000, 100000000000000, 1000000000000000,
	10000000000000000, 100000000000000000, 1000000000000000000,
}

func formatDecimalScaled(v int64, fd int) string {
	neg := v < 0
	var mag uint64
	if neg {
		mag = uint64(-(v + 1))
		mag++
	} else {
		mag = uint64(v)
	}
	scale := pow10Table[fd]
	intPart := mag / scale
	frac := mag % scale
	fracStr := strconv.FormatUint(frac, 10)
	if len(fracStr) < fd {
		fracStr = strings.Repeat("0", fd-len(fracStr)) + fracStr
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString(strconv.FormatUint(intPart, 10))
	b.WriteByte('.')
	b.WriteString(fracStr)
	return b.String()
}

func rangesToIntIntervals(ranges []model.Range, kind model.TypeKind, fd uint8) ([]intInterval, *Error) {
	var out []intInterval
	for _, r := range ranges {
		lo, hi, err := parseBoundPairInt(r, kind, fd)
		if err != nil {
			return nil, err
		}
		out = append(out, intInterval{lo, hi})
	}
	return out, nil
}

func parseBoundPairInt(r model.Range, kind model.TypeKind, fd uint8) (int64, int64, *Error) {
	switch kind {
	case model.TypeInt8, model.TypeInt16, model.TypeInt32, model.TypeInt64:
		loB, hiB := signedTypeBounds(kind)
		lo, err := parseSignedBound(r.Min, loB, hiB)
		if err != nil {
			return 0, 0, err
		}
		hi, err := parseSignedBound(r.Max, loB, hiB)
		if err != nil {
			return 0, 0, err
		}
		return lo, hi, nil
	case model.TypeUint8, model.TypeUint16, model.TypeUint32, model.TypeUint64:
		_, hiB := unsignedTypeBounds(kind)
		lo, err := parseUnsignedBound(r.Min, hiB)
		if err != nil {
			return 0, 0, err
		}
		hi, err := parseUnsignedBound(r.Max, hiB)
		if err != nil {
			return 0, 0, err
		}
		return int64(lo), int64(hi), nil
	case model.TypeDecimal64:
		lo, ok := parseDecimalScaled(r.Min, int(fd))
		if !ok {
			return 0, 0, &Error{Msg: "invalid decimal64 bound in base range"}
		}
		hi, ok := parseDecimalScaled(r.Max, int(fd))
		if !ok {
			return 0, 0, &Error{Msg: "invalid decimal64 bound in base range"}
		}
		return lo, hi, nil
	}
	return 0, 0, &Error{Msg: "range restriction is not valid for type " + kind.String()}
}

func mergeIntIntervals(ints []intInterval) []intInterval {
	if len(ints) == 0 {
		return nil
	}
	cp := append([]intInterval(nil), ints...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].lo != cp[j].lo {
			return cp[i].lo < cp[j].lo
		}
		return cp[i].hi < cp[j].hi
	})
	out := []intInterval{cp[0]}
	for _, iv := range cp[1:] {
		last := &out[len(out)-1]
		if iv.lo <= last.hi || (last.hi < math.MaxInt64 && iv.lo == last.hi+1) {
			if iv.hi > last.hi {
				last.hi = iv.hi
			}
		} else {
			out = append(out, iv)
		}
	}
	return out
}

func intervalCovered(lo, hi int64, merged []intInterval) bool {
	for _, m := range merged {
		if lo >= m.lo && hi <= m.hi {
			return true
		}
	}
	return false
}

func rangesToUintIntervals(ranges []model.Range, kind model.TypeKind) ([]uintInterval, *Error) {
	_, hiB := unsignedTypeBounds(kind)
	var out []uintInterval
	for _, r := range ranges {
		lo, err := parseUnsignedBound(r.Min, hiB)
		if err != nil {
			return nil, &Error{Msg: "invalid base range bound"}
		}
		hi, err := parseUnsignedBound(r.Max, hiB)
		if err != nil {
			return nil, &Error{Msg: "invalid base range bound"}
		}
		out = append(out, uintInterval{lo, hi})
	}
	return out, nil
}

func checkRangeSubset(base, derived *model.Type, newRanges []model.Range, path string) *Error {
	switch derived.Kind {
	case model.TypeUint8, model.TypeUint16, model.TypeUint32, model.TypeUint64:
		baseInts, err := rangesToUintIntervals(base.Ranges, base.Kind)
		if err != nil {
			return &Error{Path: path, Msg: err.Msg}
		}
		newInts, err := rangesToUintIntervals(newRanges, derived.Kind)
		if err != nil {
			return &Error{Path: path, Msg: err.Msg}
		}
		if !intervalsSubsetUint(newInts, baseInts) {
			return &Error{Path: path, Msg: "range restriction is not a subset of the base type's range"}
		}
		return nil
	}
	baseInts, err := rangesToIntIntervals(base.Ranges, base.Kind, base.FractionDigits)
	if err != nil {
		return &Error{Path: path, Msg: err.Msg}
	}
	merged := mergeIntIntervals(baseInts)
	newInts, err := rangesToIntIntervals(newRanges, derived.Kind, derived.FractionDigits)
	if err != nil {
		return &Error{Path: path, Msg: err.Msg}
	}
	for _, iv := range newInts {
		if !intervalCovered(iv.lo, iv.hi, merged) {
			return &Error{Path: path, Msg: "range restriction is not a subset of the base type's range"}
		}
	}
	return nil
}

func lengthsToIntervals(ranges []model.Range, path string) ([]uintInterval, *Error) {
	var out []uintInterval
	for _, r := range ranges {
		lo, err := parseUnsignedBound(r.Min, math.MaxUint64)
		if err != nil {
			return nil, &Error{Path: path, Msg: "invalid base length bound"}
		}
		hi, err := parseUnsignedBound(r.Max, math.MaxUint64)
		if err != nil {
			return nil, &Error{Path: path, Msg: "invalid base length bound"}
		}
		out = append(out, uintInterval{lo, hi})
	}
	return out, nil
}

func mergeUintIntervals(ints []uintInterval) []uintInterval {
	if len(ints) == 0 {
		return nil
	}
	cp := append([]uintInterval(nil), ints...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].lo != cp[j].lo {
			return cp[i].lo < cp[j].lo
		}
		return cp[i].hi < cp[j].hi
	})
	out := []uintInterval{cp[0]}
	for _, iv := range cp[1:] {
		last := &out[len(out)-1]
		if iv.lo <= last.hi || (last.hi < math.MaxUint64 && iv.lo == last.hi+1) {
			if iv.hi > last.hi {
				last.hi = iv.hi
			}
		} else {
			out = append(out, iv)
		}
	}
	return out
}

func intervalsSubsetUint(derived, base []uintInterval) bool {
	if len(base) == 0 {
		return true
	}
	merged := mergeUintIntervals(base)
	for _, iv := range derived {
		covered := false
		for _, m := range merged {
			if iv.lo >= m.lo && iv.hi <= m.hi {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// normalizeLeafRefPath rewrites every node identifier in a YANG leafref path
// argument to module-name qualification using the statement's prefix map.
// Quoted literals and current() are preserved.
func normalizeLeafRefPath(st *Stmt, raw, path string) (string, *Error) {
	ctx := st.ctx
	var b strings.Builder
	b.Grow(len(raw) + 16)
	i := 0
	for i < len(raw) {
		c := raw[i]
		if c == '"' || c == '\'' {
			q := c
			b.WriteByte(c)
			i++
			closed := false
			for i < len(raw) {
				c2 := raw[i]
				b.WriteByte(c2)
				i++
				if c2 == '\\' && i < len(raw) {
					b.WriteByte(raw[i])
					i++
					continue
				}
				if c2 == q {
					closed = true
					break
				}
			}
			if !closed {
				return "", stmtErr(st, path, "unterminated quoted literal in leafref path %q", raw)
			}
			continue
		}
		if isIdentStart(c) {
			start := i
			i++
			for i < len(raw) && isIdentCont(raw[i]) {
				i++
			}
			word := raw[start:i]
			if i < len(raw) && raw[i] == ':' {
				i++
				if i >= len(raw) || !isIdentStart(raw[i]) {
					return "", stmtErr(st, path, "invalid qualified name %q in leafref path", word+":")
				}
				j := i
				i++
				for i < len(raw) && isIdentCont(raw[i]) {
					i++
				}
				local := raw[j:i]
				mod, ok := ctx.prefixes[word]
				if !ok {
					return "", stmtErr(st, path, "unknown prefix %q in leafref path %q", word, raw)
				}
				b.WriteString(mod)
				b.WriteByte(':')
				b.WriteString(local)
				continue
			}
			if word == "current" && i < len(raw) && raw[i] == '(' {
				b.WriteString(word)
				continue
			}
			b.WriteString(ctx.name)
			b.WriteByte(':')
			b.WriteString(word)
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isIdentCont(c byte) bool {
	return isIdentStart(c) || c == '-' || c == '.' || (c >= '0' && c <= '9')
}
