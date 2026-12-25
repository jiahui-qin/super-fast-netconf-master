package codec

import (
	"fmt"
	"sort"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

const (
	ncBase10NS = "urn:ietf:params:xml:ns:netconf:base:1.0"
	ncBase11NS = "urn:ietf:params:xml:ns:netconf:base:1.1"
	restconfNS = "urn:ietf:params:xml:ns:yang:ietf-restconf"
)

// validateEncodeOptions checks options that are not supported in MVP.
func validateEncodeOptions(opts api.EncodeOptions) *model.Error {
	if opts.Content > model.ContentNonConfig {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("codec: unknown content filter %d", opts.Content))
	}
	switch opts.WithDefaults {
	case "", "explicit":
		return nil
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
			fmt.Sprintf("codec: with-defaults %q is not supported (MVP supports explicit only)", opts.WithDefaults))
	}
}

func unsupportedEncoding(enc model.Encoding) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
		fmt.Sprintf("codec: unsupported encoding %q", enc))
}

func (c *Codec) moduleInfo(name string) *model.Module {
	if c == nil || name == "" {
		return nil
	}
	c.modOnce.Do(c.buildModuleIndex)
	if m := c.modByName[name]; m != nil {
		return m
	}
	if c.schema != nil {
		return c.schema.Module(name)
	}
	return nil
}

func (c *Codec) moduleForNS(ns string) *model.Module {
	if c == nil {
		return nil
	}
	c.modOnce.Do(c.buildModuleIndex)
	if m := c.modByNS[ns]; m != nil {
		return m
	}
	if ns == "" && c.schema != nil {
		var found *model.Module
		n := 0
		seen := map[string]bool{}
		for _, m := range c.schema.Modules {
			if m != nil && m.Namespace == "" && !seen[m.Name] {
				seen[m.Name] = true
				found = m
				n++
			}
		}
		if n == 1 {
			return found
		}
	}
	return nil
}

// namespaceFor returns the XML namespace of module. The empty module has no
// namespace. A module not present in the schema is an error.
func (c *Codec) namespaceFor(module string) (string, *model.Error) {
	if module == "" {
		return "", nil
	}
	m := c.moduleInfo(module)
	if m == nil {
		return "", model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("codec: module %q is not loaded in schema", module))
	}
	return m.Namespace, nil
}

// configMatch reports whether def's config flag is accepted by filter.
func configMatch(def *model.SchemaNode, filter model.ContentFilter) bool {
	if filter == model.ContentAll || def == nil {
		return true
	}
	if filter == model.ContentConfig {
		return def.Config
	}
	if filter == model.ContentNonConfig {
		return !def.Config
	}
	return true
}

// nodeVisible reports whether n (and its subtree) contains anything selected
// by filter.
func nodeVisible(n *model.Node, filter model.ContentFilter) bool {
	if n == nil {
		return false
	}
	if filter == model.ContentAll || n.Def == nil {
		return true
	}
	def := n.Def
	if filter == model.ContentConfig {
		if def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput ||
			def.Kind == model.SchemaNotification || def.Kind == model.SchemaRPC ||
			def.Kind == model.SchemaAction {
			return true
		}
		return def.Config
	}
	if def.Kind == model.SchemaInput || def.Kind == model.SchemaOutput ||
		def.Kind == model.SchemaNotification || def.Kind == model.SchemaRPC ||
		def.Kind == model.SchemaAction {
		return true
	}
	// ContentNonConfig: config false nodes are visible; config true containers,
	// list entries and lists stay as structural wrappers if they contain a
	// visible descendant.
	if !def.Config {
		return true
	}
	switch n.Kind {
	case model.NodeLeaf, model.NodeLeafList, model.NodeAnyData, model.NodeAnyXML:
		return false
	case model.NodeContainer, model.NodeListEntry:
		for _, ch := range n.Children {
			if nodeVisible(ch, filter) {
				return true
			}
		}
		return false
	case model.NodeList:
		for _, e := range n.Entries {
			if nodeVisible(e, filter) {
				return true
			}
		}
		return false
	}
	return false
}

type childPair struct {
	order int
	ch    *model.Node
}

// fastForEachChild visits node's children in schema declaration order using
// the precomputed childOrder (iterating the node's Children map directly, no
// QName hashing or schema walk). It reports done=false when the node contains
// any child that cannot be proven to be a direct schema child (nil Def,
// mismatched QName, extra child, or large fan-out), in which case the general
// fallback path handles the node.
func fastForEachChild(node *model.Node, def *model.SchemaNode, co *childOrder, fn func(childDef *model.SchemaNode, child *model.Node) bool) bool {
	n := len(node.Children)
	if n == 0 {
		return true
	}
	if kids := node.CachedChildOrder(def); kids != nil {
		for _, ch := range kids {
			if !fn(ch.Def, ch) {
				return true
			}
		}
		return true
	}
	if n > 8 {
		return false
	}
	var pairs [8]childPair
	m := 0
	for q, ch := range node.Children {
		if ch == nil {
			continue
		}
		d := ch.Def
		if d == nil || q != d.QName {
			return false
		}
		idx := co.indexOf(d)
		if idx < 0 {
			return false
		}
		pairs[m] = childPair{order: idx, ch: ch}
		m++
	}
	for i := 1; i < m; i++ {
		p := pairs[i]
		j := i - 1
		for j >= 0 && pairs[j].order > p.order {
			pairs[j+1] = pairs[j]
			j--
		}
		pairs[j+1] = p
	}
	if node.Immutable() {
		kids := make([]*model.Node, m)
		for i := 0; i < m; i++ {
			kids[i] = pairs[i].ch
		}
		kids = node.StoreChildOrder(def, kids)
		for _, ch := range kids {
			if !fn(ch.Def, ch) {
				return true
			}
		}
		return true
	}
	for i := 0; i < m; i++ {
		if !fn(co.children[pairs[i].order], pairs[i].ch) {
			return true
		}
	}
	return true
}

// forEachChild visits node's children in deterministic order. When def (or
// node.Def) is known, schema declaration order is used (walking through
// choice/case nodes); unknown/extra children are appended sorted by QName.
// Without a schema it visits children sorted by QName.
func forEachChild(node *model.Node, def *model.SchemaNode, co *childOrder, fn func(childDef *model.SchemaNode, child *model.Node) bool) {
	if node == nil || len(node.Children) == 0 {
		return
	}
	if def != nil {
		if co != nil && fastForEachChild(node, def, co, fn) {
			return
		}
		seen := 0
		var walk func([]*model.SchemaNode) bool
		walk = func(nodes []*model.SchemaNode) bool {
			for _, sd := range nodes {
				if sd == nil {
					continue
				}
				switch sd.Kind {
				case model.SchemaChoice, model.SchemaCase:
					if !walk(sd.Children) {
						return false
					}
				case model.SchemaInput, model.SchemaOutput:
					continue
				default:
					if !sd.Kind.IsData() {
						continue
					}
					if ch := node.Children[sd.QName]; ch != nil {
						seen++
						if !fn(sd, ch) {
							return false
						}
					}
				}
			}
			return true
		}
		if !walk(def.Children) {
			return
		}
		if seen == len(node.Children) {
			return
		}
		known := make(map[model.QName]struct{}, len(node.Children))
		var mark func([]*model.SchemaNode)
		mark = func(nodes []*model.SchemaNode) {
			for _, sd := range nodes {
				if sd == nil {
					continue
				}
				switch sd.Kind {
				case model.SchemaChoice, model.SchemaCase:
					mark(sd.Children)
				case model.SchemaInput, model.SchemaOutput:
				default:
					if sd.Kind.IsData() {
						known[sd.QName] = struct{}{}
					}
				}
			}
		}
		mark(def.Children)
		extra := make([]model.QName, 0, len(node.Children)-seen)
		for q, ch := range node.Children {
			if ch == nil {
				continue
			}
			if _, ok := known[q]; !ok {
				extra = append(extra, q)
			}
		}
		sort.Slice(extra, func(i, j int) bool { return extra[i].String() < extra[j].String() })
		for _, q := range extra {
			if ch := node.Children[q]; ch != nil {
				if !fn(nil, ch) {
					return
				}
			}
		}
		return
	}
	if len(node.Children) == 1 {
		for _, ch := range node.Children {
			if ch != nil {
				fn(nil, ch)
			}
		}
		return
	}
	keys := make([]model.QName, 0, len(node.Children))
	for q, ch := range node.Children {
		if ch != nil {
			keys = append(keys, q)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	for _, q := range keys {
		if ch := node.Children[q]; ch != nil {
			if !fn(nil, ch) {
				return
			}
		}
	}
}

// visibleConfigNode is nodeVisible for ContentConfig without the generic
// filter dispatch.
func visibleConfigNode(n *model.Node) bool {
	if n == nil {
		return false
	}
	d := n.Def
	if d == nil {
		return true
	}
	switch d.Kind {
	case model.SchemaInput, model.SchemaOutput, model.SchemaNotification,
		model.SchemaRPC, model.SchemaAction:
		return true
	}
	return d.Config
}

// nodeHasVisibleChildren reports whether encoding n in XML would emit any
// child element. Only existence matters here; immutable nodes reuse their
// cached schema-ordered child slice to avoid map iteration.
func nodeHasVisibleChildren(n *model.Node, def *model.SchemaNode, filter model.ContentFilter) bool {
	if n == nil {
		return false
	}
	kids := n.CachedChildOrder(def)
	if kids == nil {
		if len(n.Children) == 0 {
			return false
		}
		if filter == model.ContentAll {
			for _, ch := range n.Children {
				if childHasVisible(ch, filter) {
					return true
				}
			}
			return false
		}
		for _, ch := range n.Children {
			if ch != nil && childHasVisible(ch, filter) {
				return true
			}
		}
		return false
	}
	for _, ch := range kids {
		if ch != nil && childHasVisible(ch, filter) {
			return true
		}
	}
	return false
}

func childHasVisible(ch *model.Node, filter model.ContentFilter) bool {
	if ch == nil {
		return false
	}
	if filter == model.ContentAll {
		if ch.Kind != model.NodeList {
			return true
		}
		for _, e := range ch.Entries {
			if e != nil {
				return true
			}
		}
		return false
	}
	if filter == model.ContentConfig {
		if ch.Kind == model.NodeList {
			for _, e := range ch.Entries {
				if e != nil && visibleConfigNode(e) {
					return true
				}
			}
			return false
		}
		return visibleConfigNode(ch)
	}
	if ch.Kind == model.NodeList {
		for _, e := range ch.Entries {
			if nodeVisible(e, filter) {
				return true
			}
		}
		return false
	}
	return nodeVisible(ch, filter)
}

// pathFrame is one element on the decode path, used to render Error.Path.
type pathFrame struct {
	qname model.QName
	def   *model.SchemaNode
	node  *model.Node  // list entry, for extracting key values
	value *model.Value // optional leaf-list value predicate
}

type decodeCtx struct {
	c      *Codec
	opts   api.DecodeOptions
	frames []pathFrame
}

func (ctx *decodeCtx) push(f pathFrame) { ctx.frames = append(ctx.frames, f) }
func (ctx *decodeCtx) pop()             { ctx.frames = ctx.frames[:len(ctx.frames)-1] }

func (ctx *decodeCtx) path(extra *model.QName) string {
	if len(ctx.frames) == 0 && extra == nil {
		return ""
	}
	p := make(model.Path, 0, len(ctx.frames)+1)
	for _, f := range ctx.frames {
		st := model.PathStep{QName: f.qname}
		if f.def != nil && f.def.Kind == model.SchemaList && f.node != nil && len(f.def.Keys) > 0 {
			for _, kq := range f.def.Keys {
				if ch := f.node.Child(kq); ch != nil && ch.Kind == model.NodeLeaf {
					st.Keys = append(st.Keys, model.KeyValue{QName: kq, Value: ch.Value})
				}
			}
		}
		if f.value != nil {
			v := *f.value
			st.Value = &v
		}
		p = append(p, st)
	}
	if extra != nil {
		p = append(p, model.PathStep{QName: *extra})
	}
	return p.String()
}

func (ctx *decodeCtx) appErr(tag model.ErrorTag, extra *model.QName, format string, args ...any) *model.Error {
	e := model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...))
	if p := ctx.path(extra); p != "" {
		e.Path = p
	}
	return e
}

func (ctx *decodeCtx) syntaxErr(extra *model.QName, format string, args ...any) *model.Error {
	e := model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, fmt.Sprintf(format, args...))
	if p := ctx.path(extra); p != "" {
		e.Path = p
	}
	return e
}

// attachPath adds the current path to err when err does not already carry one.
func (ctx *decodeCtx) attachPath(err *model.Error, extra *model.QName) *model.Error {
	if err == nil || err.Path != "" {
		return err
	}
	if p := ctx.path(extra); p != "" {
		return err.WithPath(p)
	}
	return err
}

func mandatoryParamsErr(ctx *decodeCtx, node *model.Node, def *model.SchemaNode) *model.Error {
	if def == nil || node == nil {
		return nil
	}
	var missing *model.QName
	var walk func([]*model.SchemaNode)
	walk = func(nodes []*model.SchemaNode) {
		if missing != nil {
			return
		}
		for _, sd := range nodes {
			if sd == nil {
				continue
			}
			switch sd.Kind {
			case model.SchemaChoice, model.SchemaCase:
				walk(sd.Children)
			case model.SchemaInput, model.SchemaOutput, model.SchemaNotification:
				continue
			default:
				if sd.Kind.IsData() && sd.Mandatory && node.Child(sd.QName) == nil {
					q := sd.QName
					missing = &q
					return
				}
			}
		}
	}
	walk(def.Children)
	if missing == nil {
		return nil
	}
	return ctx.appErr(model.TagMissingElement, missing, "missing mandatory parameter %s", missing.String())
}
