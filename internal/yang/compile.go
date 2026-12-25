package yang

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"lighty-go/internal/model"
)

// Extension is a declared YANG extension kept for inspection (extensions are
// stored but never executed by this compiler).
type Extension struct {
	QName       model.QName
	Argument    string
	HasArgument bool
	YinElement  bool
}

type modCtx struct {
	name        string
	origin      string
	yangVersion string // "1.0" or "1.1"
	prefixes    map[string]string
	model       *model.Module
	topScope    *scope
	stmts       []*Stmt // expanded top-level statements with ctx assigned
	mainUnit    *fileUnit
	isSubmodule bool
}

type scope struct {
	parent    *scope
	typedefs  map[string]*typedefDecl
	groupings map[string]*groupingDecl
}

type typedefDecl struct {
	stmt      *Stmt
	scope     *scope
	resolving bool
	tmpl      *typeSpec
}

type groupingDecl struct {
	stmt  *Stmt
	scope *scope
}

type typeMeta struct {
	rawPath  string
	normPath string
	line     int
	col      int
	ctx      *modCtx
}

type leafRefTask struct {
	typ  *model.Type
	node *model.SchemaNode
	meta *typeMeta
}

type defaultTask struct {
	lexical    string
	moduleName string
	prefixes   map[string]string
	line       int
	col        int
	origin     string
	explicit   bool
}

type augmentTask struct {
	anchor *model.SchemaNode // nil for absolute top-level augment
	path   string
	stmt   *Stmt
	scope  *scope
	ctx    *modCtx
}

type compiler struct {
	schema  *model.Schema
	mods    map[string]*modCtx
	modList []*modCtx // sorted by module name

	pendingAugments map[*augmentTask]bool
	augmentOrder    []*augmentTask

	leafRefs      []*leafRefTask
	typeMeta      map[*model.Type]*typeMeta
	singleDefault map[*model.SchemaNode]*defaultTask
	listDefaults  map[*model.SchemaNode][]*defaultTask

	explicitConfig map[*model.SchemaNode]bool
	nodeStmt       map[*model.SchemaNode]*Stmt
	identityStmt   map[model.QName]*Stmt
	activeGroups   map[*Stmt]bool
	extensions     map[model.QName]*Extension
	patterns       [24]patternCacheEntry
	patternN       int
}

type patternCacheEntry struct {
	arg string
	re  *regexp.Regexp
	err error
}

func newCompiler() *compiler {
	return &compiler{
		schema: &model.Schema{
			ModuleIndex:       map[string]*model.Module{},
			DataIndex:         map[model.QName]*model.SchemaNode{},
			RPCIndex:          map[model.QName]*model.SchemaNode{},
			NotificationIndex: map[model.QName]*model.SchemaNode{},
			IdentityIndex:     map[model.QName]*model.Identity{},
		},
		mods:            map[string]*modCtx{},
		typeMeta:        map[*model.Type]*typeMeta{},
		singleDefault:   map[*model.SchemaNode]*defaultTask{},
		listDefaults:    map[*model.SchemaNode][]*defaultTask{},
		explicitConfig:  map[*model.SchemaNode]bool{},
		nodeStmt:        map[*model.SchemaNode]*Stmt{},
		identityStmt:    map[model.QName]*Stmt{},
		activeGroups:    map[*Stmt]bool{},
		extensions:      map[model.QName]*Extension{},
		pendingAugments: map[*augmentTask]bool{},
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func (c *compiler) errAt(ctx *modCtx, line, col int32, path, format string, args ...any) *Error {
	e := &Error{Line: int(line), Col: int(col), Path: path, Msg: fmt.Sprintf(format, args...)}
	if ctx != nil {
		e.Module = ctx.name
		e.Origin = ctx.origin
	}
	return e
}

func (c *compiler) stmtAt(s *Stmt, path, format string, args ...any) *Error {
	e := stmtErr(s, path, format, args...)
	if e.Module == "" && s.ctx != nil {
		e.Module = s.ctx.name
		e.Origin = s.ctx.origin
	}
	return e
}

func schemaPath(n *model.SchemaNode) string {
	if n == nil {
		return ""
	}
	var local [16]*model.SchemaNode
	depth := 0
	for cur := n; cur != nil; cur = cur.Parent {
		depth++
	}
	var chain []*model.SchemaNode
	if depth <= len(local) {
		chain = local[:depth]
	} else {
		chain = make([]*model.SchemaNode, depth)
	}
	i := depth
	for cur := n; cur != nil; cur = cur.Parent {
		i--
		chain[i] = cur
	}
	size := 0
	for _, cur := range chain {
		size += 1 + len(cur.QName.Name)
		if cur.QName.Module != "" {
			size += len(cur.QName.Module) + 1
		}
	}
	var b strings.Builder
	b.Grow(size)
	for _, cur := range chain {
		b.WriteByte('/')
		if cur.QName.Module != "" {
			b.WriteString(cur.QName.Module)
			b.WriteByte(':')
		}
		b.WriteString(cur.QName.Name)
	}
	return b.String()
}

func childPath(parent *model.SchemaNode, q model.QName) string {
	if parent == nil {
		return "/" + q.String()
	}
	return schemaPath(parent) + "/" + q.String()
}

func combineWhen(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return "(" + a + ") and (" + b + ")"
	}
}

func parseBoolStmt(s *Stmt, path string) (bool, *Error) {
	switch s.Arg {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, stmtErr(s, path, "%s expects \"true\" or \"false\", got %q", s.Keyword, s.Arg)
	}
}

func parseOrderedBy(s *Stmt, path string) (model.OrderedBy, *Error) {
	switch s.Arg {
	case "system":
		return model.OrderedBySystem, nil
	case "user":
		return model.OrderedByUser, nil
	default:
		return model.OrderedBySystem, stmtErr(s, path, "ordered-by expects \"system\" or \"user\", got %q", s.Arg)
	}
}

func parseMinMax(s *Stmt, path string, isMax bool) (uint32, *Error) {
	if isMax && s.Arg == "unbounded" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s.Arg, 10, 32)
	if err != nil || n == 0 {
		return 0, stmtErr(s, path, "%s expects a positive integer%s, got %q", s.Keyword, map[bool]string{true: " or \"unbounded\"", false: ""}[isMax], s.Arg)
	}
	return uint32(n), nil
}

func (c *compiler) versionCheck1_1(s *Stmt, path, feature string) *Error {
	if s.ctx != nil && s.ctx.yangVersion == "1.0" {
		return stmtErr(s, path, "%s requires YANG 1.1 (module %s is version 1.0)", feature, s.ctx.name)
	}
	return nil
}

// newScope indexes typedef and grouping declarations directly in stmts.
func newScope(parent *scope, stmts []*Stmt) (*scope, *Error) {
	sc := &scope{parent: parent}
	for _, st := range stmts {
		switch st.Keyword {
		case "typedef":
			if !st.HasArg || !validIdentifier(st.Arg) {
				return nil, stmtErr(st, "typedef", "invalid typedef name %q", st.Arg)
			}
			if sc.typedefs == nil {
				sc.typedefs = map[string]*typedefDecl{}
			}
			if _, dup := sc.typedefs[st.Arg]; dup {
				return nil, stmtErr(st, "typedef "+st.Arg, "duplicate typedef %q in scope", st.Arg)
			}
			sc.typedefs[st.Arg] = &typedefDecl{stmt: st, scope: sc}
		case "grouping":
			if !st.HasArg || !validIdentifier(st.Arg) {
				return nil, stmtErr(st, "grouping", "invalid grouping name %q", st.Arg)
			}
			if sc.groupings == nil {
				sc.groupings = map[string]*groupingDecl{}
			}
			if _, dup := sc.groupings[st.Arg]; dup {
				return nil, stmtErr(st, "grouping "+st.Arg, "duplicate grouping %q in scope", st.Arg)
			}
			sc.groupings[st.Arg] = &groupingDecl{stmt: st, scope: sc}
		}
	}
	return sc, nil
}

func (c *compiler) lookupGrouping(sc *scope, s *Stmt, name, path string) (*groupingDecl, *Error) {
	ctx := s.ctx
	if i := strings.IndexByte(name, ':'); i >= 0 {
		prefix, local := name[:i], name[i+1:]
		modName, ok := ctx.prefixes[prefix]
		if !ok {
			return nil, stmtErr(s, path, "unknown prefix %q in grouping reference %q", prefix, name)
		}
		target := c.mods[modName]
		if target == nil {
			return nil, stmtErr(s, path, "module %q for grouping %q is not loaded", modName, name)
		}
		decl := target.topScope.groupings[local]
		if decl == nil {
			return nil, stmtErr(s, path, "unknown grouping %q", name)
		}
		return decl, nil
	}
	for cur := sc; cur != nil; cur = cur.parent {
		if decl := cur.groupings[name]; decl != nil {
			return decl, nil
		}
	}
	return nil, stmtErr(s, path, "unknown grouping %q", name)
}

func (c *compiler) lookupTypedef(sc *scope, s *Stmt, name, path string) (*typedefDecl, *Error) {
	ctx := s.ctx
	if i := strings.IndexByte(name, ':'); i >= 0 {
		prefix, local := name[:i], name[i+1:]
		modName, ok := ctx.prefixes[prefix]
		if !ok {
			return nil, stmtErr(s, path, "unknown prefix %q in type reference %q", prefix, name)
		}
		target := c.mods[modName]
		if target == nil {
			return nil, stmtErr(s, path, "module %q for typedef %q is not loaded", modName, name)
		}
		decl := target.topScope.typedefs[local]
		if decl == nil {
			return nil, stmtErr(s, path, "unknown typedef %q", name)
		}
		return decl, nil
	}
	for cur := sc; cur != nil; cur = cur.parent {
		if decl := cur.typedefs[name]; decl != nil {
			return decl, nil
		}
	}
	return nil, stmtErr(s, path, "unknown typedef %q", name)
}

// resolveQName resolves an identifier or prefix:identifier argument in the
// module context of s. Unprefixed names belong to s's module when allowed.
func resolveQName(s *Stmt, raw string, allowUnprefixed bool, path string) (model.QName, *Error) {
	if raw == "" {
		return model.QName{}, stmtErr(s, path, "empty qualified name")
	}
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		if strings.IndexByte(raw[i+1:], ':') >= 0 {
			return model.QName{}, stmtErr(s, path, "invalid qualified name %q", raw)
		}
		prefix, local := raw[:i], raw[i+1:]
		if !validIdentifier(local) {
			return model.QName{}, stmtErr(s, path, "invalid identifier %q in %q", local, raw)
		}
		mod, ok := s.ctx.prefixes[prefix]
		if !ok {
			return model.QName{}, stmtErr(s, path, "unknown prefix %q in %q", prefix, raw)
		}
		return model.QName{Module: mod, Name: local}, nil
	}
	if !allowUnprefixed {
		return model.QName{}, stmtErr(s, path, "name %q must be module-prefixed", raw)
	}
	if !validIdentifier(raw) {
		return model.QName{}, stmtErr(s, path, "invalid identifier %q", raw)
	}
	return model.QName{Module: s.ctx.name, Name: raw}, nil
}

func parseHeaderVersion(u *fileUnit, kind string) (string, *Error) {
	var ver *Stmt
	for _, s := range u.stmt.children("yang-version") {
		if ver != nil {
			return "", unitErr(u, s, "duplicate yang-version statement")
		}
		ver = s
	}
	if ver == nil {
		return "1.0", nil
	}
	switch ver.Arg {
	case "1", "1.0":
		return "1.0", nil
	case "1.1":
		return "1.1", nil
	default:
		return "", unitErr(u, ver, "invalid yang-version %q", ver.Arg)
	}
}

func parseImports(u *fileUnit, active map[string]*fileUnit) ([]model.Import, map[string]string, *Error) {
	var imports []model.Import
	prefixes := map[string]string{}
	for _, imp := range u.stmt.children("import") {
		if !imp.HasArg || !validIdentifier(imp.Arg) {
			return nil, nil, unitErr(u, imp, "invalid import module name %q", imp.Arg)
		}
		pfx := imp.child("prefix")
		if pfx == nil || !pfx.HasArg || !validIdentifier(pfx.Arg) {
			return nil, nil, unitErr(u, imp, "import %q requires a valid prefix statement", imp.Arg)
		}
		if _, dup := prefixes[pfx.Arg]; dup {
			return nil, nil, unitErr(u, pfx, "duplicate prefix %q", pfx.Arg)
		}
		target := active[imp.Arg]
		if target == nil {
			return nil, nil, unitErr(u, imp, "imported module %q not found", imp.Arg)
		}
		rev := ""
		if rd := imp.child("revision-date"); rd != nil {
			rev = rd.Arg
			if rev != target.revision {
				return nil, nil, unitErr(u, rd, "import %q revision-date %q does not match selected revision %q",
					imp.Arg, rev, target.revision)
			}
		}
		prefixes[pfx.Arg] = imp.Arg
		imports = append(imports, model.Import{Module: imp.Arg, Revision: rev, Prefix: pfx.Arg})
	}
	return imports, prefixes, nil
}

// buildModules creates module contexts, validates headers/imports, expands
// included submodules and builds top-level scopes, identities and modules.
func (c *compiler) buildModules(active map[string]*fileUnit, subsFor map[*fileUnit][]*fileUnit) *Error {
	names := make([]string, 0, len(active))
	for n := range active {
		names = append(names, n)
	}
	sort.Strings(names)
	subCtxs := map[*fileUnit]*modCtx{}
	c.schema.Modules = make([]*model.Module, 0, len(names))
	c.schema.ModuleIndex = make(map[string]*model.Module, len(names))

	for _, name := range names {
		u := active[name]
		ver, err := parseHeaderVersion(u, "module")
		if err != nil {
			return err
		}
		nsList := u.stmt.children("namespace")
		if len(nsList) == 0 || !nsList[0].HasArg || nsList[0].Arg == "" {
			return unitErr(u, u.stmt, "module %q requires a namespace statement", name)
		}
		if len(nsList) > 1 {
			return unitErr(u, nsList[1], "duplicate namespace statement in module %q", name)
		}
		ns := nsList[0]
		pfxList := u.stmt.children("prefix")
		if len(pfxList) == 0 || !pfxList[0].HasArg || !validIdentifier(pfxList[0].Arg) {
			return unitErr(u, u.stmt, "module %q requires a valid prefix statement", name)
		}
		if len(pfxList) > 1 {
			return unitErr(u, pfxList[1], "duplicate prefix statement in module %q", name)
		}
		pfx := pfxList[0]
		imports, prefixes, ierr := parseImports(u, active)
		if ierr != nil {
			return ierr
		}
		if _, dup := prefixes[pfx.Arg]; dup {
			return unitErr(u, pfx, "prefix %q collides with an import prefix", pfx.Arg)
		}
		prefixes[pfx.Arg] = name

		ctx := &modCtx{
			name:        name,
			origin:      u.origin,
			yangVersion: ver,
			prefixes:    prefixes,
			mainUnit:    u,
		}
		setCtx(u.stmt, ctx)
		c.mods[name] = ctx
		c.modList = append(c.modList, ctx)

		subs := subsFor[u]
		lookup := map[string]map[string]*fileUnit{}
		for _, su := range subs {
			if lookup[su.name] == nil {
				lookup[su.name] = map[string]*fileUnit{}
			}
			lookup[su.name][su.revision] = su
			if subCtxs[su] == nil {
				sver, serr := parseHeaderVersion(su, "submodule")
				if serr != nil {
					return serr
				}
				bt := su.stmt.child("belongs-to")
				if bt == nil || !bt.HasArg || bt.Arg != name {
					return unitErr(su, su.stmt, "submodule %q does not belong to module %q", su.name, name)
				}
				bp := bt.child("prefix")
				if bp == nil || !bp.HasArg || !validIdentifier(bp.Arg) {
					return unitErr(su, bt, "belongs-to requires a valid prefix statement")
				}
				_, sprefixes, serr := parseImports(su, active)
				if serr != nil {
					return serr
				}
				if _, dup := sprefixes[bp.Arg]; dup {
					return unitErr(su, bp, "belongs-to prefix %q collides with an import prefix", bp.Arg)
				}
				sprefixes[bp.Arg] = name
				sctx := &modCtx{
					name:        name,
					origin:      su.origin,
					yangVersion: sver,
					prefixes:    sprefixes,
					mainUnit:    su,
					isSubmodule: true,
				}
				setCtx(su.stmt, sctx)
				subCtxs[su] = sctx
			}
		}

		// Expand includes and build the module's effective top-level statement
		// list (main module statements plus included submodule contents).
		var stmts []*Stmt
		expandedSub := map[*fileUnit]bool{}
		var expand func(unit *fileUnit, main bool, activeSubs map[*fileUnit]bool) *Error
		expand = func(unit *fileUnit, main bool, activeSubs map[*fileUnit]bool) *Error {
			for _, ch := range unit.stmt.Children {
				if ch.Keyword == "include" {
					if !ch.HasArg {
						return unitErr(unit, ch, "invalid include statement")
					}
					byRev := lookup[ch.Arg]
					if len(byRev) == 0 {
						return unitErr(unit, ch, "included submodule %q not found", ch.Arg)
					}
					var sub *fileUnit
					if rd := ch.child("revision-date"); rd != nil {
						sub = byRev[rd.Arg]
						if sub == nil {
							return unitErr(unit, ch, "included submodule %q revision %q not found", ch.Arg, rd.Arg)
						}
					} else {
						sub = byRev[latestRevision(byRev)]
					}
					if activeSubs[sub] {
						return unitErr(unit, ch, "circular include of submodule %q", ch.Arg)
					}
					if expandedSub[sub] {
						continue
					}
					activeSubs[sub] = true
					if err := expand(sub, false, activeSubs); err != nil {
						return err
					}
					delete(activeSubs, sub)
					expandedSub[sub] = true
					continue
				}
				if !main {
					switch ch.Keyword {
					case "yang-version", "belongs-to", "revision", "import",
						"organization", "contact", "description", "reference":
						continue
					}
				}
				stmts = append(stmts, ch)
			}
			return nil
		}
		if err := expand(u, true, map[*fileUnit]bool{}); err != nil {
			return err
		}
		ctx.stmts = stmts

		// Module metadata.
		mod := &model.Module{
			Name:        name,
			Revision:    u.revision,
			Namespace:   ns.Arg,
			Prefix:      pfx.Arg,
			YangVersion: ver,
			Imports:     imports,
			Source:      u.src,
			Origin:      u.origin,
		}
		for _, inc := range u.stmt.children("include") {
			mod.Includes = append(mod.Includes, inc.Arg)
		}
		sha := u.sha256
		if sha == "" {
			sum := sha256.Sum256([]byte(u.src))
			sha = hex.EncodeToString(sum[:])
		}
		mod.SHA256 = sha
		ctx.model = mod
		c.schema.Modules = append(c.schema.Modules, mod)
		c.schema.ModuleIndex[name] = mod

		sc, serr := newScope(nil, stmts)
		if serr != nil {
			return serr
		}
		ctx.topScope = sc
	}

	// Size identity maps/slices up front so they do not rehash while
	// assembling the module set.
	idCount := 0
	for _, ctx := range c.modList {
		for _, st := range ctx.stmts {
			if st.Keyword == "identity" {
				idCount++
			}
		}
	}
	if idCount > 0 {
		c.schema.IdentityIndex = make(map[model.QName]*model.Identity, idCount)
		c.schema.Identities = make([]*model.Identity, 0, idCount)
		c.identityStmt = make(map[model.QName]*Stmt, idCount)
	}

	// Features, extension declarations and identities.
	for _, ctx := range c.modList {
		featSet := map[string]bool{}
		for _, st := range ctx.stmts {
			switch st.Keyword {
			case "feature":
				if !st.HasArg || !validIdentifier(st.Arg) {
					return stmtErr(st, "feature", "invalid feature name %q", st.Arg)
				}
				if featSet[st.Arg] {
					return stmtErr(st, "feature "+st.Arg, "duplicate feature %q", st.Arg)
				}
				featSet[st.Arg] = true
			case "extension":
				if !st.HasArg || !validIdentifier(st.Arg) {
					return stmtErr(st, "extension", "invalid extension name %q", st.Arg)
				}
				ext := &Extension{QName: model.QName{Module: ctx.name, Name: st.Arg}}
				if arg := st.child("argument"); arg != nil {
					if !arg.HasArg || !validIdentifier(arg.Arg) {
						return stmtErr(st, "extension "+st.Arg, "invalid extension argument name %q", arg.Arg)
					}
					ext.Argument = arg.Arg
					ext.HasArgument = true
					if ye := arg.child("yin-element"); ye != nil {
						switch ye.Arg {
						case "true":
							ext.YinElement = true
						case "false":
							ext.YinElement = false
						default:
							return stmtErr(st, "extension "+st.Arg, "yin-element expects true or false")
						}
					}
				}
				if prev := c.extensions[ext.QName]; prev != nil {
					return stmtErr(st, "extension "+st.Arg, "duplicate extension %q", st.Arg)
				}
				c.extensions[ext.QName] = ext
			case "identity":
				if !st.HasArg || !validIdentifier(st.Arg) {
					return stmtErr(st, "identity", "invalid identity name %q", st.Arg)
				}
				q := model.QName{Module: ctx.name, Name: st.Arg}
				if c.schema.IdentityIndex[q] != nil {
					return stmtErr(st, "identity "+st.Arg, "duplicate identity %q", q)
				}
				id := &model.Identity{QName: q}
				for _, bs := range st.children("base") {
					if !bs.HasArg {
						return stmtErr(st, "identity "+st.Arg, "base requires an identity argument")
					}
					bq, berr := resolveQName(bs, bs.Arg, true, "identity "+st.Arg)
					if berr != nil {
						return berr
					}
					id.Bases = append(id.Bases, bq)
				}
				if ctx.yangVersion == "1.0" && len(id.Bases) > 1 {
					return stmtErr(st, "identity "+st.Arg, "multiple base statements require YANG 1.1")
				}
				if desc := st.child("description"); desc != nil {
					id.Description = desc.Arg
				}
				c.schema.IdentityIndex[q] = id
				c.schema.Identities = append(c.schema.Identities, id)
				c.identityStmt[q] = st
			}
		}
		feats := make([]string, 0, len(featSet))
		for f := range featSet {
			feats = append(feats, f)
		}
		sort.Strings(feats)
		ctx.model.Features = feats
	}

	// Validate identity bases and cycles.
	sort.Slice(c.schema.Identities, func(i, j int) bool {
		a, b := c.schema.Identities[i].QName, c.schema.Identities[j].QName
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Name < b.Name
	})
	for _, id := range c.schema.Identities {
		for _, b := range id.Bases {
			if c.schema.IdentityIndex[b] == nil {
				st := c.identityStmt[id.QName]
				if st == nil {
					st = &Stmt{}
				}
				return stmtErr(st, "identity "+id.QName.String(),
					"identity %s has unknown base identity %s", id.QName, b)
			}
		}
	}
	state := map[model.QName]int{}
	var idStack []model.QName
	var visitID func(q model.QName) *Error
	visitID = func(q model.QName) *Error {
		state[q] = 1
		idStack = append(idStack, q)
		id := c.schema.IdentityIndex[q]
		for _, b := range id.Bases {
			if state[b] == 1 {
				st := c.identityStmt[q]
				if st == nil {
					st = &Stmt{}
				}
				return stmtErr(st, "identity "+q.String(), "identity base cycle: %s -> %s", q, b)
			}
			if state[b] == 0 {
				if err := visitID(b); err != nil {
					return err
				}
			}
		}
		idStack = idStack[:len(idStack)-1]
		state[q] = 2
		return nil
	}
	for _, id := range c.schema.Identities {
		if state[id.QName] == 0 {
			if err := visitID(id.QName); err != nil {
				return err
			}
		}
	}
	return nil
}

func isDataDefKeyword(kw string) bool {
	switch kw {
	case "container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml":
		return true
	}
	return false
}

func (c *compiler) buildBaseTrees() *Error {
	for _, ctx := range c.modList {
		for _, st := range ctx.stmts {
			if hasExtension(st.Keyword) {
				continue
			}
			switch st.Keyword {
			case "container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml":
				node, err := c.buildDataNode(nil, ctx.topScope, st, true)
				if err != nil {
					return err
				}
				topNodes := []*model.SchemaNode{node}
				if node.Kind == model.SchemaChoice {
					// Top-level choice/case names never appear as data nodes;
					// expose the case data nodes at the schema root.
					topNodes = flattenedDataChildren(node)
					for _, tn := range topNodes {
						tn.Parent = nil
					}
				}
				for _, tn := range topNodes {
					if prev := c.schema.DataIndex[tn.QName]; prev != nil {
						return stmtErr(st, schemaPath(tn), "duplicate top-level node %s", tn.QName)
					}
					c.schema.Data = append(c.schema.Data, tn)
					c.schema.DataIndex[tn.QName] = tn
				}
			case "rpc":
				node, err := c.buildRPC(nil, ctx.topScope, st)
				if err != nil {
					return err
				}
				if prev := c.schema.RPCIndex[node.QName]; prev != nil {
					return stmtErr(st, schemaPath(node), "duplicate rpc %s", node.QName)
				}
				c.schema.RPCs = append(c.schema.RPCs, node)
				c.schema.RPCIndex[node.QName] = node
			case "notification":
				node, err := c.buildNotification(nil, ctx.topScope, st, true)
				if err != nil {
					return err
				}
				if prev := c.schema.NotificationIndex[node.QName]; prev != nil {
					return stmtErr(st, schemaPath(node), "duplicate notification %s", node.QName)
				}
				c.schema.Notifications = append(c.schema.Notifications, node)
				c.schema.NotificationIndex[node.QName] = node
			case "augment":
				if !st.HasArg || st.Arg == "" {
					return stmtErr(st, "augment", "augment requires a path argument")
				}
				if !strings.HasPrefix(st.Arg, "/") {
					return stmtErr(st, "augment "+st.Arg, "top-level augment path %q must be absolute", st.Arg)
				}
				c.addAugment(&augmentTask{anchor: nil, path: st.Arg, stmt: st, scope: ctx.topScope, ctx: st.ctx})
			case "uses":
				return stmtErr(st, "uses "+st.Arg, "uses is not allowed at module top level")
			case "action":
				return stmtErr(st, "action "+st.Arg, "action is only allowed inside a data node")
			case "typedef", "grouping", "identity", "feature", "extension", "deviation",
				"revision", "yang-version", "namespace", "prefix", "import", "include",
				"organization", "contact", "description", "reference":
				// handled or structurally ignored
			default:
				return stmtErr(st, "module "+ctx.name, "unexpected statement %q at module top level", st.Keyword)
			}
		}
	}
	return nil
}

func (c *compiler) addAugment(t *augmentTask) {
	c.pendingAugments[t] = true
	c.augmentOrder = append(c.augmentOrder, t)
}

func kindForParent(parent *model.SchemaNode) bodyKind {
	switch parent.Kind {
	case model.SchemaCase:
		return bodyCase
	case model.SchemaInput, model.SchemaOutput:
		return bodyIO
	case model.SchemaNotification:
		return bodyNotification
	default:
		return bodyContainer
	}
}

type bodyKind int

const (
	bodyContainer bodyKind = iota
	bodyCase
	bodyIO
	bodyNotification
)

func (c *compiler) resolveConfig(st *Stmt, inherited bool, node *model.SchemaNode, path string) (bool, *Error) {
	cfgs := st.children("config")
	if len(cfgs) == 0 {
		return inherited, nil
	}
	if len(cfgs) > 1 {
		return false, stmtErr(cfgs[1], path, "duplicate config statement")
	}
	v, err := parseBoolStmt(cfgs[0], path)
	if err != nil {
		return false, err
	}
	if v && !inherited {
		return false, stmtErr(cfgs[0], path, "config true is not allowed inside a config false subtree")
	}
	c.explicitConfig[node] = true
	return v, nil
}

func parseWhenMust(st *Stmt, path string, node *model.SchemaNode) *Error {
	for _, w := range st.children("when") {
		if !w.HasArg {
			return stmtErr(w, path, "when requires an expression argument")
		}
		node.When = combineWhen(node.When, w.Arg)
	}
	for _, m := range st.children("must") {
		if !m.HasArg {
			return stmtErr(m, path, "must requires an expression argument")
		}
		me := model.MustExpr{Expr: m.Arg}
		if em := m.child("error-message"); em != nil {
			me.ErrorMessage = em.Arg
		}
		if at := m.child("error-app-tag"); at != nil {
			me.ErrorAppTag = at.Arg
		}
		node.Must = append(node.Must, me)
	}
	return nil
}

// buildDataNode compiles one data definition statement and attaches it to
// parent (which may be nil for top level).
func (c *compiler) buildDataNode(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	var node *model.SchemaNode
	var err *Error
	switch st.Keyword {
	case "container":
		node, err = c.buildContainer(parent, sc, st, inheritedConfig)
	case "list":
		node, err = c.buildList(parent, sc, st, inheritedConfig)
	case "leaf":
		node, err = c.buildLeaf(parent, sc, st, inheritedConfig)
	case "leaf-list":
		node, err = c.buildLeafList(parent, sc, st, inheritedConfig)
	case "choice":
		node, err = c.buildChoice(parent, sc, st, inheritedConfig)
	case "anydata", "anyxml":
		node, err = c.buildAny(parent, sc, st, inheritedConfig)
	default:
		return nil, stmtErr(st, "", "unsupported data statement %q", st.Keyword)
	}
	if err == nil && node != nil {
		c.nodeStmt[node] = st
	}
	return node, err
}

func validateNodeName(st *Stmt, parent *model.SchemaNode) (string, *Error) {
	if !st.HasArg || !validIdentifier(st.Arg) {
		return "", stmtErr(st, schemaPath(parent), "invalid %s name %q", st.Keyword, st.Arg)
	}
	return st.Arg, nil
}

// allowedBodyKeyword reports statements handled by compileBody itself.
func allowedBodyStmt(kw string, kind bodyKind) bool {
	if isDataDefKeyword(kw) || kw == "uses" || kw == "augment" {
		return true
	}
	if kw == "action" || kw == "notification" {
		return kind == bodyContainer
	}
	return false
}

// propertyKeywords are consumed by the enclosing node builder, not compileBody.
func isBodyProperty(kw string) bool {
	switch kw {
	case "description", "reference", "status", "config", "presence", "mandatory",
		"default", "units", "when", "must", "min-elements", "max-elements",
		"ordered-by", "key", "unique", "if-feature", "typedef", "grouping":
		return true
	}
	return false
}

// compileBody expands data definitions directly inside parent.
func (c *compiler) compileBody(parent *model.SchemaNode, parentScope *scope, stmts []*Stmt, kind bodyKind) *Error {
	bodyScope, err := newScope(parentScope, stmts)
	if err != nil {
		return err
	}
	for _, st := range stmts {
		if hasExtension(st.Keyword) {
			continue
		}
		if isBodyProperty(st.Keyword) {
			continue
		}
		if allowedBodyStmt(st.Keyword, kind) {
			switch st.Keyword {
			case "uses":
				if err := c.instantiateGrouping(parent, bodyScope, st); err != nil {
					return err
				}
			case "augment":
				if !st.HasArg || st.Arg == "" {
					return stmtErr(st, schemaPath(parent)+"/augment", "augment requires a path argument")
				}
				c.addAugment(&augmentTask{anchor: parent, path: st.Arg, stmt: st, scope: bodyScope, ctx: st.ctx})
			case "action":
				if verr := c.versionCheck1_1(st, schemaPath(parent), "action"); verr != nil {
					return verr
				}
				if parent.Kind != model.SchemaContainer && parent.Kind != model.SchemaList {
					return stmtErr(st, schemaPath(parent), "action is only allowed in a container or list")
				}
				a, err := c.buildRPC(parent, bodyScope, st)
				if err != nil {
					return err
				}
				a.Kind = model.SchemaAction
				if prev := parent.Action(a.QName); prev != nil {
					return stmtErr(st, childPath(parent, a.QName), "duplicate action %s", a.QName)
				}
				parent.Actions = append(parent.Actions, a)
			case "notification":
				if verr := c.versionCheck1_1(st, schemaPath(parent), "nested notification"); verr != nil {
					return verr
				}
				if parent.Kind != model.SchemaContainer && parent.Kind != model.SchemaList {
					return stmtErr(st, schemaPath(parent), "nested notification is only allowed in a container or list")
				}
				n, err := c.buildNotification(parent, bodyScope, st, false)
				if err != nil {
					return err
				}
				if prev := parent.Notification(n.QName); prev != nil {
					return stmtErr(st, childPath(parent, n.QName), "duplicate notification %s", n.QName)
				}
				parent.Notifications = append(parent.Notifications, n)
			default:
				node, err := c.buildDataNode(parent, bodyScope, st, parent.Config)
				if err != nil {
					return err
				}
				parent.Children = append(parent.Children, node)
			}
			continue
		}
		return stmtErr(st, schemaPath(parent), "unexpected statement %q in %s", st.Keyword, parent.Kind)
	}
	return nil
}

func (c *compiler) buildContainer(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaContainer,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "presence":
			if !ch.HasArg {
				return nil, stmtErr(ch, path, "presence requires a description argument")
			}
			node.Presence = true
		case "mandatory":
			v, verr := parseBoolStmt(ch, path)
			if verr != nil {
				return nil, verr
			}
			node.Mandatory = v
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
			// config/when/must handled by resolveConfig/parseWhenMust
		case "typedef", "grouping", "uses", "augment", "action", "notification",
			"container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml":
			// handled by compileBody
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in container", ch.Keyword)
		}
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	if err := c.compileBody(node, sc, st.Children, bodyContainer); err != nil {
		return nil, err
	}
	return node, nil
}

func (c *compiler) buildList(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaList,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	var keyStmt *Stmt
	var uniqueStmts []*Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "key":
			if keyStmt != nil {
				return nil, stmtErr(ch, path, "duplicate key statement on list")
			}
			keyStmt = ch
		case "unique":
			uniqueStmts = append(uniqueStmts, ch)
		case "min-elements":
			v, verr := parseMinMax(ch, path, false)
			if verr != nil {
				return nil, verr
			}
			node.MinElements = v
		case "max-elements":
			v, verr := parseMinMax(ch, path, true)
			if verr != nil {
				return nil, verr
			}
			node.MaxElements = v
		case "ordered-by":
			ob, oerr := parseOrderedBy(ch, path)
			if oerr != nil {
				return nil, oerr
			}
			node.OrderedBy = ob
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
		case "typedef", "grouping", "uses", "augment", "action", "notification",
			"container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in list", ch.Keyword)
		}
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	if err := c.compileBody(node, sc, st.Children, bodyContainer); err != nil {
		return nil, err
	}
	if node.MaxElements > 0 && node.MinElements > node.MaxElements {
		return nil, stmtErr(st, path, "min-elements %d exceeds max-elements %d", node.MinElements, node.MaxElements)
	}
	if err := c.finishList(node, st, keyStmt, uniqueStmts); err != nil {
		return nil, err
	}
	return node, nil
}

// flattenedDataChildren returns direct data children in declaration order,
// looking through choice/case nodes.
func flattenedDataChildren(parent *model.SchemaNode) []*model.SchemaNode {
	var out []*model.SchemaNode
	var walk func(nodes []*model.SchemaNode)
	walk = func(nodes []*model.SchemaNode) {
		for _, n := range nodes {
			switch n.Kind {
			case model.SchemaChoice, model.SchemaCase:
				walk(n.Children)
			default:
				out = append(out, n)
			}
		}
	}
	if parent != nil {
		walk(parent.Children)
	}
	return out
}

func (c *compiler) finishList(node *model.SchemaNode, st *Stmt, keyStmt *Stmt, uniqueStmts []*Stmt) *Error {
	path := schemaPath(node)
	kids := directDataChildren(node)
	findKid := func(q model.QName) *model.SchemaNode {
		for _, k := range kids {
			if k.QName == q {
				return k
			}
		}
		return nil
	}
	findKidByName := func(name string) *model.SchemaNode {
		var found *model.SchemaNode
		for _, k := range kids {
			if k.QName.Name == name {
				if found != nil {
					return nil
				}
				found = k
			}
		}
		return found
	}
	if keyStmt == nil {
		if node.Config {
			return stmtErr(st, path, "list %s is config true and requires a key statement", node.QName)
		}
	} else {
		if !keyStmt.HasArg || strings.TrimSpace(keyStmt.Arg) == "" {
			return stmtErr(keyStmt, path, "key statement requires one or more key leaf names")
		}
		seen := map[model.QName]bool{}
		for _, field := range strings.Fields(keyStmt.Arg) {
			q, qerr := resolveQName(keyStmt, field, true, path)
			if qerr != nil {
				return qerr
			}
			leaf := findKid(q)
			if leaf == nil {
				leaf = findKidByName(q.Name)
			}
			if leaf == nil {
				return stmtErr(keyStmt, path, "key leaf %q not found in list %s", field, node.QName)
			}
			if leaf.Kind != model.SchemaLeaf {
				return stmtErr(keyStmt, path, "key %q refers to a %s, not a leaf", field, leaf.Kind)
			}
			if leaf.Config && !node.Config {
				// config false list may contain config true? child config inherits false; flag if explicit true impossible.
			}
			if !leaf.Config && node.Config {
				return stmtErr(keyStmt, path, "key leaf %q must be config true (list is config true)", field)
			}
			if leaf.Type != nil && leaf.Type.Kind == model.TypeEmpty {
				return stmtErr(keyStmt, path, "key leaf %q cannot have type empty", field)
			}
			if seen[leaf.QName] {
				return stmtErr(keyStmt, path, "duplicate key leaf %q", field)
			}
			seen[leaf.QName] = true
			node.Keys = append(node.Keys, leaf.QName)
		}
	}
	for _, us := range uniqueStmts {
		fields := strings.Fields(us.Arg)
		if len(fields) == 0 {
			return stmtErr(us, path, "unique statement requires one or more leaf names")
		}
		var tuple []model.QName
		seen := map[model.QName]bool{}
		for _, field := range fields {
			var leaf *model.SchemaNode
			if strings.Contains(field, "/") {
				// MVP unique tuples reference direct leaf children only.
				return stmtErr(us, path, "unique descendant path %q is not supported (unique references direct leaf children)", field)
			} else {
				q, qerr := resolveQName(us, field, true, path)
				if qerr != nil {
					return qerr
				}
				leaf = findKid(q)
				if leaf == nil {
					leaf = findKidByName(q.Name)
				}
				if leaf == nil || leaf.Kind != model.SchemaLeaf {
					return stmtErr(us, path, "unique leaf %q not found in list %s", field, node.QName)
				}
			}
			if seen[leaf.QName] {
				return stmtErr(us, path, "duplicate leaf %q in unique statement", field)
			}
			seen[leaf.QName] = true
			tuple = append(tuple, leaf.QName)
		}
		node.Unique = append(node.Unique, tuple)
	}
	return nil
}

// directDataChildren returns schema children that are data nodes directly
// under parent (not through choice/case). List keys must be direct children.
func directDataChildren(parent *model.SchemaNode) []*model.SchemaNode {
	var out []*model.SchemaNode
	if parent == nil {
		return out
	}
	for _, ch := range parent.Children {
		if ch.Kind == model.SchemaChoice || ch.Kind == model.SchemaCase {
			continue
		}
		out = append(out, ch)
	}
	return out
}

func (c *compiler) buildLeaf(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaLeaf,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	var typeStmt, defStmt, unitsStmt, mandStmt *Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "type":
			if typeStmt != nil {
				return nil, stmtErr(ch, path, "duplicate type statement on leaf")
			}
			typeStmt = ch
		case "default":
			if defStmt != nil {
				return nil, stmtErr(ch, path, "duplicate default statement on leaf")
			}
			defStmt = ch
		case "units":
			if unitsStmt != nil {
				return nil, stmtErr(ch, path, "duplicate units statement")
			}
			unitsStmt = ch
		case "mandatory":
			if mandStmt != nil {
				return nil, stmtErr(ch, path, "duplicate mandatory statement")
			}
			mandStmt = ch
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in leaf", ch.Keyword)
		}
	}
	if typeStmt == nil {
		return nil, stmtErr(st, path, "leaf %s requires a type statement", node.QName)
	}
	if mandStmt != nil {
		v, verr := parseBoolStmt(mandStmt, path)
		if verr != nil {
			return nil, verr
		}
		node.Mandatory = v
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	spec, err := c.compileTypeStmt(sc, typeStmt, path)
	if err != nil {
		return nil, err
	}
	node.Type = spec.typ
	if unitsStmt != nil {
		node.Units = unitsStmt.Arg
	} else if spec.hasUnits {
		node.Units = spec.units
	}
	if defStmt != nil {
		if !defStmt.HasArg {
			return nil, stmtErr(defStmt, path, "default requires a value")
		}
		c.singleDefault[node] = &defaultTask{
			lexical: defStmt.Arg, moduleName: defStmt.ctx.name,
			prefixes: defStmt.ctx.prefixes, line: int(defStmt.Line), col: int(defStmt.Col), origin: defStmt.ctx.origin,
			explicit: true,
		}
		if node.Mandatory {
			return nil, stmtErr(defStmt, path, "mandatory true leaf cannot have a default")
		}
	} else if spec.hasDefault {
		c.singleDefault[node] = &defaultTask{
			lexical: spec.defaultLex, moduleName: spec.defaultCtx.name,
			prefixes: spec.defaultCtx.prefixes, line: spec.defaultLine, origin: spec.defaultCtx.origin,
		}
	}
	c.registerLeafRefs(node)
	return node, nil
}

func (c *compiler) buildLeafList(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaLeafList,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	var typeStmt, unitsStmt *Stmt
	var defStmts []*Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "type":
			if typeStmt != nil {
				return nil, stmtErr(ch, path, "duplicate type statement on leaf-list")
			}
			typeStmt = ch
		case "default":
			defStmts = append(defStmts, ch)
		case "units":
			if unitsStmt != nil {
				return nil, stmtErr(ch, path, "duplicate units statement")
			}
			unitsStmt = ch
		case "min-elements":
			v, verr := parseMinMax(ch, path, false)
			if verr != nil {
				return nil, verr
			}
			node.MinElements = v
		case "max-elements":
			v, verr := parseMinMax(ch, path, true)
			if verr != nil {
				return nil, verr
			}
			node.MaxElements = v
		case "ordered-by":
			ob, oerr := parseOrderedBy(ch, path)
			if oerr != nil {
				return nil, oerr
			}
			node.OrderedBy = ob
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in leaf-list", ch.Keyword)
		}
	}
	if typeStmt == nil {
		return nil, stmtErr(st, path, "leaf-list %s requires a type statement", node.QName)
	}
	if len(defStmts) > 0 {
		if verr := c.versionCheck1_1(st, path, "leaf-list default"); verr != nil {
			return nil, verr
		}
		for _, ds := range defStmts {
			if !ds.HasArg {
				return nil, stmtErr(ds, path, "default requires a value")
			}
			c.listDefaults[node] = append(c.listDefaults[node], &defaultTask{
				lexical: ds.Arg, moduleName: ds.ctx.name, prefixes: ds.ctx.prefixes,
				line: int(ds.Line), col: int(ds.Col), origin: ds.ctx.origin, explicit: true,
			})
		}
	}
	if node.MaxElements > 0 && node.MinElements > node.MaxElements {
		return nil, stmtErr(st, path, "min-elements %d exceeds max-elements %d", node.MinElements, node.MaxElements)
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	spec, err := c.compileTypeStmt(sc, typeStmt, path)
	if err != nil {
		return nil, err
	}
	node.Type = spec.typ
	if unitsStmt != nil {
		node.Units = unitsStmt.Arg
	} else if spec.hasUnits {
		node.Units = spec.units
	}
	if len(defStmts) == 0 && spec.hasDefault {
		c.listDefaults[node] = append(c.listDefaults[node], &defaultTask{
			lexical: spec.defaultLex, moduleName: spec.defaultCtx.name, prefixes: spec.defaultCtx.prefixes,
			line: spec.defaultLine, origin: spec.defaultCtx.origin,
		})
	}
	c.registerLeafRefs(node)
	return node, nil
}

func (c *compiler) registerLeafRefs(node *model.SchemaNode) {
	var visit func(t *model.Type)
	visit = func(t *model.Type) {
		if t == nil {
			return
		}
		if t.Kind == model.TypeLeafRef {
			if meta := c.typeMeta[t]; meta != nil {
				c.leafRefs = append(c.leafRefs, &leafRefTask{typ: t, node: node, meta: meta})
			}
			return
		}
		if t.Kind == model.TypeUnion {
			for _, m := range t.Union {
				visit(m)
			}
		}
	}
	visit(node.Type)
}

func (c *compiler) buildAny(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	kind := model.SchemaAnyXML
	if st.Keyword == "anydata" {
		if verr := c.versionCheck1_1(st, schemaPath(parent), "anydata"); verr != nil {
			return nil, verr
		}
		kind = model.SchemaAnyData
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   kind,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "mandatory":
			v, verr := parseBoolStmt(ch, path)
			if verr != nil {
				return nil, verr
			}
			node.Mandatory = v
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in %s", ch.Keyword, st.Keyword)
		}
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	return node, nil
}

func implicitCase(choice *model.SchemaNode, node *model.SchemaNode) *model.SchemaNode {
	cs := &model.SchemaNode{
		QName:  node.QName,
		Kind:   model.SchemaCase,
		Config: choice.Config,
		Parent: choice,
	}
	node.Parent = cs
	cs.Children = []*model.SchemaNode{node}
	return cs
}

func (c *compiler) buildChoice(parent *model.SchemaNode, sc *scope, st *Stmt, inheritedConfig bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaChoice,
		Parent: parent,
	}
	path := schemaPath(node)
	cfg, err := c.resolveConfig(st, inheritedConfig, node, path)
	if err != nil {
		return nil, err
	}
	node.Config = cfg
	var defStmt, mandStmt *Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "default":
			if defStmt != nil {
				return nil, stmtErr(ch, path, "duplicate default statement on choice")
			}
			defStmt = ch
		case "mandatory":
			if mandStmt != nil {
				return nil, stmtErr(ch, path, "duplicate mandatory statement on choice")
			}
			mandStmt = ch
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "when", "must":
		case "case", "uses", "typedef", "grouping",
			"container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in choice", ch.Keyword)
		}
	}
	if defStmt != nil {
		if verr := c.versionCheck1_1(st, path, "choice default"); verr != nil {
			return nil, verr
		}
		node.DefaultCase = defStmt.Arg
	}
	if mandStmt != nil {
		v, verr := parseBoolStmt(mandStmt, path)
		if verr != nil {
			return nil, verr
		}
		node.Mandatory = v
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	if node.Mandatory && node.DefaultCase != "" {
		return nil, stmtErr(defStmt, path, "mandatory choice cannot have a default case")
	}
	if err := c.compileChoiceChildren(node, sc, st.Children, defStmt, path); err != nil {
		return nil, err
	}
	return node, nil
}

func (c *compiler) compileChoiceChildren(node *model.SchemaNode, sc *scope, stmts []*Stmt, defStmt *Stmt, path string) *Error {
	bodyScope, err := newScope(sc, stmts)
	if err != nil {
		return err
	}
	caseNames := map[string]bool{}
	for _, existing := range node.Children {
		caseNames[existing.QName.Name] = true
	}
	appendCase := func(cs *model.SchemaNode, src *Stmt) *Error {
		if len(cs.Children) == 0 {
			// Empty case is allowed syntactically but useless; keep it.
		}
		if caseNames[cs.QName.Name] {
			return stmtErr(src, path, "duplicate case name %q in choice %s", cs.QName.Name, node.QName)
		}
		caseNames[cs.QName.Name] = true
		node.Children = append(node.Children, cs)
		return nil
	}
	for _, ch := range stmts {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch {
		case ch.Keyword == "case":
			if !ch.HasArg || !validIdentifier(ch.Arg) {
				return stmtErr(ch, path, "invalid case name %q", ch.Arg)
			}
			cs := &model.SchemaNode{
				QName:  model.QName{Module: ch.ctx.name, Name: ch.Arg},
				Kind:   model.SchemaCase,
				Config: node.Config,
				Parent: node,
			}
			for _, cc := range ch.Children {
				if hasExtension(cc.Keyword) {
					continue
				}
				switch cc.Keyword {
				case "description", "reference", "status", "when", "if-feature", "typedef", "grouping":
				case "config":
					return stmtErr(cc, schemaPath(cs), "config is not allowed in a case statement")
				default:
					if !isDataDefKeyword(cc.Keyword) && cc.Keyword != "uses" && cc.Keyword != "augment" && cc.Keyword != "choice" && cc.Keyword != "notification" {
						return stmtErr(cc, schemaPath(cs), "unexpected statement %q in case", cc.Keyword)
					}
				}
			}
			if w := ch.first("when"); w != nil {
				cs.When = w.Arg
			}
			if err := c.compileBody(cs, bodyScope, ch.Children, bodyCase); err != nil {
				return err
			}
			if err := appendCase(cs, ch); err != nil {
				return err
			}
		case isDataDefKeyword(ch.Keyword):
			cs := &model.SchemaNode{
				QName:  model.QName{Module: ch.ctx.name, Name: ch.Arg},
				Kind:   model.SchemaCase,
				Config: node.Config,
				Parent: node,
			}
			dataNode, derr := c.buildDataNode(cs, bodyScope, ch, node.Config)
			if derr != nil {
				return derr
			}
			cs.Children = []*model.SchemaNode{dataNode}
			if err := appendCase(cs, ch); err != nil {
				return err
			}
		case ch.Keyword == "uses":
			tmp := &model.SchemaNode{QName: model.QName{Module: ch.ctx.name, Name: "__uses_" + ch.Arg}, Kind: model.SchemaContainer, Config: node.Config}
			if uerr := c.instantiateGrouping(tmp, bodyScope, ch); uerr != nil {
				return uerr
			}
			for _, dn := range tmp.Children {
				cs := implicitCase(node, dn)
				cs.QName = dn.QName
				if err := appendCase(cs, ch); err != nil {
					return err
				}
			}
		case ch.Keyword == "choice":
			cs := &model.SchemaNode{
				QName:  model.QName{Module: ch.ctx.name, Name: ch.Arg},
				Kind:   model.SchemaCase,
				Config: node.Config,
				Parent: node,
			}
			inner, ierr := c.buildChoice(cs, bodyScope, ch, node.Config)
			if ierr != nil {
				return ierr
			}
			cs.Children = []*model.SchemaNode{inner}
			if err := appendCase(cs, ch); err != nil {
				return err
			}
		case isBodyProperty(ch.Keyword) || ch.Keyword == "typedef" || ch.Keyword == "grouping":
			// handled above
		default:
			return stmtErr(ch, path, "unexpected statement %q in choice", ch.Keyword)
		}
	}
	if node.DefaultCase != "" {
		matched := false
		for _, cs := range node.Children {
			if cs.QName.Name == node.DefaultCase {
				matched = true
				break
			}
		}
		if !matched {
			src := defStmt
			if src == nil {
				src = &Stmt{}
			}
			return stmtErr(src, path, "default case %q not found in choice %s", node.DefaultCase, node.QName)
		}
	}
	return nil
}

func (c *compiler) buildRPC(parent *model.SchemaNode, sc *scope, st *Stmt) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	kind := model.SchemaRPC
	if parent != nil {
		kind = model.SchemaAction
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   kind,
		Config: true,
		Parent: parent,
	}
	path := schemaPath(node)
	rpcScope, err := newScope(sc, st.Children)
	if err != nil {
		return nil, err
	}
	var inStmt, outStmt *Stmt
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "input":
			if inStmt != nil {
				return nil, stmtErr(ch, path, "duplicate input statement")
			}
			inStmt = ch
		case "output":
			if outStmt != nil {
				return nil, stmtErr(ch, path, "duplicate output statement")
			}
			outStmt = ch
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "typedef", "grouping":
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in %s", ch.Keyword, st.Keyword)
		}
	}
	buildIO := func(ioStmt *Stmt, ioKind model.SchemaKind, ioName string) (*model.SchemaNode, *Error) {
		if !ioStmt.HasArg {
			// input/output take no argument in YANG; tolerate empty.
		}
		io := &model.SchemaNode{
			QName:  model.QName{Module: ioStmt.ctx.name, Name: ioName},
			Kind:   ioKind,
			Config: true,
			Parent: node,
		}
		ioPath := schemaPath(io)
		for _, cc := range ioStmt.Children {
			if hasExtension(cc.Keyword) {
				continue
			}
			switch cc.Keyword {
			case "description", "reference", "status", "if-feature", "typedef", "grouping",
				"config", "presence", "mandatory", "default", "units", "min-elements",
				"max-elements", "ordered-by", "key", "unique", "when", "must":
				// descriptions/properties or statements handled by compileBody
			case "container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml", "uses", "augment":
			default:
				return nil, stmtErr(cc, ioPath, "unexpected statement %q in %s", cc.Keyword, ioName)
			}
		}
		if err := parseWhenMust(ioStmt, ioPath, io); err != nil {
			return nil, err
		}
		if err := c.compileBody(io, rpcScope, ioStmt.Children, bodyIO); err != nil {
			return nil, err
		}
		return io, nil
	}
	if inStmt != nil {
		in, ierr := buildIO(inStmt, model.SchemaInput, "input")
		if ierr != nil {
			return nil, ierr
		}
		node.Children = append(node.Children, in)
	}
	if outStmt != nil {
		out, oerr := buildIO(outStmt, model.SchemaOutput, "output")
		if oerr != nil {
			return nil, oerr
		}
		node.Children = append(node.Children, out)
	}
	return node, nil
}

func (c *compiler) buildNotification(parent *model.SchemaNode, sc *scope, st *Stmt, top bool) (*model.SchemaNode, *Error) {
	name, err := validateNodeName(st, parent)
	if err != nil {
		return nil, err
	}
	node := &model.SchemaNode{
		QName:  model.QName{Module: st.ctx.name, Name: name},
		Kind:   model.SchemaNotification,
		Config: true,
		Parent: parent,
	}
	path := schemaPath(node)
	for _, ch := range st.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "description":
			node.Description = ch.Arg
		case "status", "reference", "if-feature", "config", "typedef", "grouping", "when", "must":
		case "container", "list", "leaf", "leaf-list", "choice", "anydata", "anyxml", "uses":
		case "action", "notification", "augment":
			return nil, stmtErr(ch, path, "%s is not allowed in a notification", ch.Keyword)
		default:
			return nil, stmtErr(ch, path, "unexpected statement %q in notification", ch.Keyword)
		}
	}
	if err := parseWhenMust(st, path, node); err != nil {
		return nil, err
	}
	if err := c.compileBody(node, sc, st.Children, bodyNotification); err != nil {
		return nil, err
	}
	return node, nil
}

// instantiateGrouping expands a uses statement into parent.
func (c *compiler) instantiateGrouping(parent *model.SchemaNode, sc *scope, uses *Stmt) *Error {
	if !uses.HasArg {
		return stmtErr(uses, schemaPath(parent), "uses requires a grouping name")
	}
	decl, err := c.lookupGrouping(sc, uses, uses.Arg, schemaPath(parent))
	if err != nil {
		return err
	}
	if c.activeGroups[decl.stmt] {
		return stmtErr(uses, schemaPath(parent), "recursive use of grouping %q", uses.Arg)
	}
	c.activeGroups[decl.stmt] = true
	defer delete(c.activeGroups, decl.stmt)

	startChildren := len(parent.Children)
	startActions := len(parent.Actions)
	startNotifs := len(parent.Notifications)
	if err := c.compileBody(parent, decl.scope, decl.stmt.Children, kindForParent(parent)); err != nil {
		return err
	}
	added := parent.Children[startChildren:]
	// Refinements.
	for _, ref := range uses.children("refine") {
		if !ref.HasArg {
			return stmtErr(ref, schemaPath(parent), "refine requires a target path")
		}
		target, ferr := findRefineTarget(added, ref.Arg, ref)
		if ferr != nil {
			return ferr
		}
		if err := c.applyRefine(target, ref); err != nil {
			return err
		}
	}
	// uses when applies to all instantiated top-level nodes.
	usesWhen := ""
	for _, w := range uses.children("when") {
		if !w.HasArg {
			return stmtErr(w, schemaPath(parent), "when requires an expression argument")
		}
		usesWhen = combineWhen(usesWhen, w.Arg)
	}
	if usesWhen != "" {
		for _, n := range added {
			n.When = combineWhen(n.When, usesWhen)
		}
	}
	// uses augment adds nodes to nodes within the grouping instantiation.
	for _, aug := range uses.children("augment") {
		if !aug.HasArg || aug.Arg == "" {
			return stmtErr(aug, schemaPath(parent), "augment requires a path argument")
		}
		c.addAugment(&augmentTask{anchor: parent, path: aug.Arg, stmt: aug, scope: sc, ctx: aug.ctx})
	}
	_ = startActions
	_ = startNotifs
	return nil
}

func findRefineTarget(added []*model.SchemaNode, rawPath string, ref *Stmt) (*model.SchemaNode, *Error) {
	parts := strings.Split(rawPath, "/")
	if len(parts) == 0 || rawPath == "" {
		return nil, stmtErr(ref, "refine "+rawPath, "empty refine path")
	}
	level := added
	var matched *model.SchemaNode
	for _, part := range parts {
		if part == "" {
			return nil, stmtErr(ref, "refine "+rawPath, "invalid refine path %q", rawPath)
		}
		prefixed := strings.Contains(part, ":")
		var q model.QName
		if prefixed {
			var err *Error
			q, err = resolveQName(ref, part, true, "refine "+rawPath)
			if err != nil {
				return nil, err
			}
		}
		var next []*model.SchemaNode
		for _, cand := range level {
			if prefixed {
				if cand.QName == q {
					next = append(next, cand)
				}
			} else if cand.QName.Name == part {
				next = append(next, cand)
			}
		}
		if len(next) == 0 {
			return nil, stmtErr(ref, "refine "+rawPath, "refine target %q not found", rawPath)
		}
		if len(next) > 1 {
			return nil, stmtErr(ref, "refine "+rawPath, "refine target %q is ambiguous", rawPath)
		}
		matched = next[0]
		level = matched.Children
	}
	return matched, nil
}

func (c *compiler) applyRefine(target *model.SchemaNode, ref *Stmt) *Error {
	path := schemaPath(target)
	for _, ch := range ref.Children {
		if hasExtension(ch.Keyword) {
			continue
		}
		switch ch.Keyword {
		case "default":
			if !ch.HasArg {
				return stmtErr(ch, path, "default requires a value")
			}
			switch target.Kind {
			case model.SchemaLeaf:
				c.singleDefault[target] = &defaultTask{
					lexical: ch.Arg, moduleName: ch.ctx.name, prefixes: ch.ctx.prefixes,
					line: int(ch.Line), col: int(ch.Col), origin: ch.ctx.origin, explicit: true,
				}
			case model.SchemaLeafList:
				if verr := c.versionCheck1_1(ch, path, "leaf-list default"); verr != nil {
					return verr
				}
				c.listDefaults[target] = []*defaultTask{{
					lexical: ch.Arg, moduleName: ch.ctx.name, prefixes: ch.ctx.prefixes,
					line: int(ch.Line), col: int(ch.Col), origin: ch.ctx.origin, explicit: true,
				}}
			default:
				return stmtErr(ch, path, "default cannot refine a %s", target.Kind)
			}
		case "mandatory":
			switch target.Kind {
			case model.SchemaLeaf, model.SchemaChoice, model.SchemaAnyData, model.SchemaAnyXML, model.SchemaContainer:
			default:
				return stmtErr(ch, path, "mandatory cannot refine a %s", target.Kind)
			}
			v, verr := parseBoolStmt(ch, path)
			if verr != nil {
				return verr
			}
			target.Mandatory = v
		case "config":
			v, verr := parseBoolStmt(ch, path)
			if verr != nil {
				return verr
			}
			c.setSubtreeConfig(target, v)
		case "presence":
			if target.Kind != model.SchemaContainer {
				return stmtErr(ch, path, "presence cannot refine a %s", target.Kind)
			}
			if !ch.HasArg {
				return stmtErr(ch, path, "presence requires a description argument")
			}
			target.Presence = true
		case "min-elements":
			if target.Kind != model.SchemaList && target.Kind != model.SchemaLeafList {
				return stmtErr(ch, path, "min-elements cannot refine a %s", target.Kind)
			}
			v, verr := parseMinMax(ch, path, false)
			if verr != nil {
				return verr
			}
			target.MinElements = v
		case "max-elements":
			if target.Kind != model.SchemaList && target.Kind != model.SchemaLeafList {
				return stmtErr(ch, path, "max-elements cannot refine a %s", target.Kind)
			}
			v, verr := parseMinMax(ch, path, true)
			if verr != nil {
				return verr
			}
			target.MaxElements = v
		case "description":
			target.Description = ch.Arg
		case "reference", "status", "if-feature":
		case "when":
			if !ch.HasArg {
				return stmtErr(ch, path, "when requires an expression argument")
			}
			target.When = combineWhen(target.When, ch.Arg)
		case "must":
			if !ch.HasArg {
				return stmtErr(ch, path, "must requires an expression argument")
			}
			me := model.MustExpr{Expr: ch.Arg}
			if em := ch.child("error-message"); em != nil {
				me.ErrorMessage = em.Arg
			}
			if at := ch.child("error-app-tag"); at != nil {
				me.ErrorAppTag = at.Arg
			}
			target.Must = append(target.Must, me)
		default:
			return stmtErr(ch, path, "unexpected statement %q in refine", ch.Keyword)
		}
	}
	if target.MaxElements > 0 && target.MinElements > target.MaxElements {
		return stmtErr(ref, path, "min-elements %d exceeds max-elements %d", target.MinElements, target.MaxElements)
	}
	return nil
}

// setSubtreeConfig updates target and descendants whose config was not
// explicitly set, preserving inheritance.
func (c *compiler) setSubtreeConfig(n *model.SchemaNode, cfg bool) {
	n.Config = cfg
	var walk func(node *model.SchemaNode, inherited bool)
	walk = func(node *model.SchemaNode, inherited bool) {
		for _, ch := range node.Children {
			cur := inherited
			if c.explicitConfig[ch] {
				cur = ch.Config
			} else {
				ch.Config = cur
			}
			walk(ch, cur)
		}
		for _, a := range node.Actions {
			walk(a, a.Config)
		}
		for _, nf := range node.Notifications {
			walk(nf, nf.Config)
		}
	}
	walk(n, cfg)
}
