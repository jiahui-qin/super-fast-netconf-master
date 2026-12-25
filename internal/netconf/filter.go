package netconf

import (
	"sort"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// ParseSubtreeFilter parses the raw XML of a NETCONF <filter type="subtree">
// element (RFC 6241 §6.1) into a tolerant model.SubtreeFilter tree.
//
// contracts (docs/ARCH.md §4.4/§9.1):
//   - filter root attributes: type="subtree" (default when absent) is accepted;
//     type="xpath" -> operation-not-supported; select or other unknown
//     attributes -> invalid-value; xmlns declarations are ignored.
//   - Because this parser has no schema, each filter node's QName.Module holds
//     the resolved XML namespace URI (not a module name); the matching code in
//     this package maps URI -> loaded module. An element bound to a namespace
//     not matching any loaded module, or absent from the schema, matches
//     nothing (NOT an error). Unbound XML prefixes / malformed XML are
//     protocol malformed-message.
//   - empty element -> selection/presence match; text-only element ->
//     HasContent=true content match (raw text, not trimmed); child elements ->
//     containment; both non-whitespace text and child elements -> invalid-value.
//   - an empty filter root (no children) selects all data.
func ParseSubtreeFilter(data []byte) (*model.SubtreeFilter, error) {
	root, err := parseXML(data)
	if err != nil {
		return nil, errProtocol(model.TagMalformedMessage, "invalid filter XML: "+err.Error())
	}
	if root.Local != "filter" {
		return nil, errProtocol(model.TagMalformedMessage, "filter document root must be <filter>")
	}
	filterType := "subtree"
	for _, a := range root.Attrs {
		if a.Space == "" && a.Local == "type" {
			filterType = a.Value
		}
	}
	switch filterType {
	case "subtree":
	case "xpath":
		return nil, errProtocol(model.TagOperationNotSupported, "xpath filters are not supported")
	default:
		return nil, errApp(model.TagInvalidValue, "unknown filter type "+filterType)
	}
	for _, a := range root.Attrs {
		if a.Space == "" && a.Local == "type" {
			continue
		}
		if a.Space == "" && a.Local == "select" {
			return nil, errApp(model.TagInvalidValue, "filter attribute select is not supported")
		}
		return nil, errApp(model.TagInvalidValue, "unknown filter attribute "+a.Local)
	}
	if root.HasNonWSText {
		return nil, errApp(model.TagInvalidValue, "filter element has both text and child elements")
	}
	out := &model.SubtreeFilter{}
	for _, ch := range root.Children {
		f, e := buildFilterNode(ch)
		if e != nil {
			return nil, e
		}
		out.Children = append(out.Children, f)
	}
	return out, nil
}

func buildFilterNode(n *xmlNode) (*model.SubtreeFilter, *model.Error) {
	if len(n.Attrs) > 0 {
		return nil, errApp(model.TagInvalidValue, "attributes are not allowed on subtree filter elements")
	}
	f := &model.SubtreeFilter{QName: model.QName{Module: n.Space, Name: n.Local}}
	if len(n.Children) > 0 {
		if n.HasNonWSText {
			return nil, errApp(model.TagInvalidValue, "filter element has both text and child elements")
		}
		for _, c := range n.Children {
			fc, e := buildFilterNode(c)
			if e != nil {
				return nil, e
			}
			f.Children = append(f.Children, fc)
		}
		return f, nil
	}
	if n.Text != "" {
		f.HasContent = true
		f.Content = n.Text
	}
	return f, nil
}

// parseFilterNode converts an already parsed <filter> DOM element (which may
// rely on xmlns declarations from ancestors) into a SubtreeFilter.
func parseFilterNode(f *xmlNode) (*model.SubtreeFilter, *model.Error) {
	sf, err := ParseSubtreeFilter(standaloneXML(f))
	if err != nil {
		if me, ok := err.(*model.Error); ok {
			return nil, me
		}
		return nil, errProtocol(model.TagMalformedMessage, err.Error())
	}
	return sf, nil
}

// filterMatcher applies subtree filters to read-only data trees, building view
// nodes (new containers/list nodes with shared subtrees; shared nodes are
// never mutated).
type filterMatcher struct {
	schema     *model.Schema
	nsToModule map[string]string
}

func newFilterMatcher(schema *model.Schema) *filterMatcher {
	return &filterMatcher{schema: schema, nsToModule: buildNamespaceIndex(schema)}
}

func buildNamespaceIndex(schema *model.Schema) map[string]string {
	m := make(map[string]string)
	if schema == nil {
		return m
	}
	for _, mod := range schema.Modules {
		if mod != nil && mod.Namespace != "" && mod.Name != "" {
			m[mod.Namespace] = mod.Name
		}
	}
	return m
}

func (m *filterMatcher) resolveModule(fqModule string) (string, bool) {
	if fqModule == "" {
		return "", false
	}
	if mod, ok := m.nsToModule[fqModule]; ok {
		return mod, true
	}
	// Tolerate hand-built filters carrying a module name instead of a URI.
	if m.schema != nil && m.schema.Module(fqModule) != nil {
		return fqModule, true
	}
	return "", false
}

func (m *filterMatcher) matchesData(fq model.QName, dq model.QName) bool {
	if fq.Name != dq.Name {
		return false
	}
	mod, ok := m.resolveModule(fq.Module)
	return ok && mod == dq.Module
}

// applySubtreeFilter returns tree unchanged for an empty filter, or a read-only
// view containing only matching data. Never mutates tree.
func applySubtreeFilter(schema *model.Schema, nsToModule map[string]string, tree *model.Tree, f *model.SubtreeFilter) *model.Tree {
	if tree == nil || tree.Root == nil {
		return tree
	}
	if f == nil || len(f.Children) == 0 {
		return tree
	}
	m := &filterMatcher{schema: schema, nsToModule: nsToModule}
	if m.nsToModule == nil {
		m.nsToModule = buildNamespaceIndex(schema)
	}
	root := model.NewContainer(model.QName{})
	// Deterministic output order independent of map iteration.
	qnames := make([]model.QName, 0, len(tree.Root.Children))
	for q := range tree.Root.Children {
		qnames = append(qnames, q)
	}
	sort.Slice(qnames, func(i, j int) bool { return qnames[i].String() < qnames[j].String() })
	for _, q := range qnames {
		dc := tree.Root.Children[q]
		if dc == nil {
			continue
		}
		var filters []*model.SubtreeFilter
		for _, fc := range f.Children {
			if m.matchesData(fc.QName, dc.QName) {
				filters = append(filters, fc)
			}
		}
		if len(filters) == 0 {
			continue
		}
		if v := m.matchNode(dc, filters); v != nil {
			root.Children[q] = v
		}
	}
	return &model.Tree{Root: root}
}

func (m *filterMatcher) matchNode(node *model.Node, filters []*model.SubtreeFilter) *model.Node {
	if node == nil || len(filters) == 0 {
		return nil
	}
	for _, f := range filters {
		if f.IsSelection() {
			return node
		}
	}
	switch node.Kind {
	case model.NodeLeaf:
		for _, f := range filters {
			if !f.IsContentMatch() || node.Def == nil || node.Def.Type == nil {
				continue
			}
			v, err := value.Parse(m.schema, node.Def.Type, f.Content)
			if err == nil && v == node.Value {
				return node
			}
		}
		return nil
	case model.NodeLeafList:
		return m.matchLeafList(node, filters)
	case model.NodeList:
		return m.matchList(node, filters)
	case model.NodeContainer, model.NodeListEntry:
		return m.matchContainer(node, filters)
	case model.NodeAnyData, model.NodeAnyXML:
		for _, f := range filters {
			if f.IsContentMatch() && string(node.Raw) == f.Content {
				return node
			}
		}
		return nil
	default:
		return nil
	}
}

func (m *filterMatcher) matchLeafList(node *model.Node, filters []*model.SubtreeFilter) *model.Node {
	if node.Def == nil || node.Def.Type == nil {
		return nil
	}
	var wanted []model.Value
	for _, f := range filters {
		if !f.IsContentMatch() {
			continue
		}
		if v, err := value.Parse(m.schema, node.Def.Type, f.Content); err == nil {
			wanted = append(wanted, v)
		}
	}
	if len(wanted) == 0 || len(node.Values) == 0 {
		return nil
	}
	var selected []model.Value
	for _, nv := range node.Values {
		for _, w := range wanted {
			if nv == w {
				selected = append(selected, nv)
				break
			}
		}
	}
	if len(selected) == 0 {
		return nil
	}
	if len(selected) == len(node.Values) {
		return node
	}
	return &model.Node{Kind: node.Kind, QName: node.QName, Def: node.Def, Values: selected}
}

func (m *filterMatcher) matchList(node *model.Node, filters []*model.SubtreeFilter) *model.Node {
	if len(node.Entries) == 0 {
		return nil
	}
	var entries []*model.Node
	for _, e := range node.Entries {
		if v := m.matchListEntry(node.Def, e, filters); v != nil {
			entries = append(entries, v)
		}
	}
	if len(entries) == 0 {
		return nil
	}
	return &model.Node{Kind: model.NodeList, QName: node.QName, Def: node.Def, Entries: entries}
}

func (m *filterMatcher) matchListEntry(listDef *model.SchemaNode, entry *model.Node, filters []*model.SubtreeFilter) *model.Node {
	merged := make(map[model.QName]*model.Node)
	matched := false
	for _, f := range filters {
		if f.IsSelection() {
			return entry
		}
		if !f.IsContainment() {
			continue
		}
		if !m.keyConstraintsMatch(listDef, entry, f) {
			continue
		}
		sel := m.selectChildren(entry, f.Children)
		if len(sel) == 0 {
			continue
		}
		matched = true
		for q, v := range sel {
			if _, ok := merged[q]; !ok {
				merged[q] = v
			}
		}
	}
	if !matched {
		return nil
	}
	return &model.Node{Kind: entry.Kind, QName: entry.QName, Def: entry.Def, Children: merged}
}

func (m *filterMatcher) matchContainer(node *model.Node, filters []*model.SubtreeFilter) *model.Node {
	merged := make(map[model.QName]*model.Node)
	matched := false
	for _, f := range filters {
		if !f.IsContainment() {
			continue
		}
		sel := m.selectChildren(node, f.Children)
		if len(sel) == 0 {
			continue
		}
		matched = true
		for q, v := range sel {
			if _, ok := merged[q]; !ok {
				merged[q] = v
			}
		}
	}
	if !matched {
		return nil
	}
	return &model.Node{Kind: node.Kind, QName: node.QName, Def: node.Def, Children: merged}
}

// selectChildren matches data children of node against one containment
// filter's child filters. All data children that match at least one child
// filter are included; non-matching filter children contribute nothing.
func (m *filterMatcher) selectChildren(node *model.Node, fcs []*model.SubtreeFilter) map[model.QName]*model.Node {
	if len(fcs) == 0 || len(node.Children) == 0 {
		return nil
	}
	out := make(map[model.QName]*model.Node)
	for _, dc := range node.Children {
		if dc == nil {
			continue
		}
		var matched []*model.SubtreeFilter
		for _, fc := range fcs {
			if m.matchesData(fc.QName, dc.QName) {
				matched = append(matched, fc)
			}
		}
		if len(matched) == 0 {
			continue
		}
		if v := m.matchNode(dc, matched); v != nil {
			out[dc.QName] = v
		}
	}
	return out
}

// keyConstraintsMatch enforces key-leaf content-match filters on a list entry:
// when a filter names a list key with content, the entry's key value must match
// (unparsable/invalid content simply does not match).
func (m *filterMatcher) keyConstraintsMatch(listDef *model.SchemaNode, entry *model.Node, f *model.SubtreeFilter) bool {
	if listDef == nil || len(listDef.Keys) == 0 {
		return true
	}
	for _, fc := range f.Children {
		if !fc.IsContentMatch() {
			continue
		}
		isKey := false
		for _, kq := range listDef.Keys {
			if m.matchesData(fc.QName, kq) {
				isKey = true
				break
			}
		}
		if !isKey {
			continue
		}
		var keyNode *model.Node
		for q, c := range entry.Children {
			if m.matchesData(fc.QName, q) {
				keyNode = c
				break
			}
		}
		if keyNode == nil || keyNode.Def == nil || keyNode.Def.Type == nil {
			return false
		}
		v, err := value.Parse(m.schema, keyNode.Def.Type, fc.Content)
		if err != nil || keyNode.Value != v {
			return false
		}
	}
	return true
}
