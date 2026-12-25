package restconf

import (
	"lighty-go/internal/model"
)

// Read-only view helpers (docs/ARCH.md §3.2/§4.3): projections build new
// wrapper nodes and share immutable snapshot subtrees; they never mutate
// nodes owned by the datastore or StateProvider.

func isVirtualRoot(n *model.Node) bool {
	return n != nil && n.Kind == model.NodeContainer && n.QName.IsZero() && n.Def == nil
}

func newContainerView(n *model.Node, children map[model.QName]*model.Node) *model.Node {
	return &model.Node{
		Kind:     n.Kind,
		QName:    n.QName,
		Def:      n.Def,
		Children: children,
	}
}

func newListView(n *model.Node, entries []*model.Node) *model.Node {
	return &model.Node{
		Kind:    model.NodeList,
		QName:   n.QName,
		Def:     n.Def,
		Entries: entries,
	}
}

func entryKeyNodes(entry *model.Node) []*model.Node {
	if entry == nil || entry.Def == nil || len(entry.Def.Keys) == 0 {
		return nil
	}
	out := make([]*model.Node, 0, len(entry.Def.Keys))
	for _, kq := range entry.Def.Keys {
		if c := entry.Child(kq); c != nil {
			out = append(out, c)
		}
	}
	return out
}

// addEntryKeys copies the list entry's key leaves into children if missing.
func addEntryKeys(entry *model.Node, children map[model.QName]*model.Node) {
	for _, k := range entryKeyNodes(entry) {
		if _, ok := children[k.QName]; !ok {
			children[k.QName] = k
		}
	}
}

func addEntryKeysIfMissing(entry *model.Node, children map[model.QName]*model.Node) bool {
	added := false
	for _, k := range entryKeyNodes(entry) {
		if _, ok := children[k.QName]; !ok {
			children[k.QName] = k
			added = true
		}
	}
	return added
}

func shellNode(n *model.Node) *model.Node {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case model.NodeContainer:
		return newContainerView(n, make(map[model.QName]*model.Node))
	case model.NodeListEntry:
		children := make(map[model.QName]*model.Node)
		addEntryKeys(n, children)
		return newContainerView(n, children)
	case model.NodeList:
		entries := make([]*model.Node, 0, len(n.Entries))
		for _, e := range n.Entries {
			entries = append(entries, shellNode(e))
		}
		return newListView(n, entries)
	default:
		return n
	}
}

// --- full tree merge (running config + synthesized state) ---

func mergeRoots(a, b *model.Node) *model.Node {
	if a == nil {
		if b == nil {
			return model.NewTree().Root
		}
		return b
	}
	if b == nil {
		return a
	}
	return mergeNodes(a, b)
}

func mergeNodes(a, b *model.Node) *model.Node {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if a.Kind != b.Kind {
		return a
	}
	switch a.Kind {
	case model.NodeContainer, model.NodeListEntry:
		if len(b.Children) == 0 {
			return a
		}
		if len(a.Children) == 0 {
			return b
		}
		children := make(map[model.QName]*model.Node, len(a.Children)+len(b.Children))
		for k, v := range a.Children {
			children[k] = v
		}
		changed := false
		for k, bv := range b.Children {
			if av, ok := children[k]; ok {
				m := mergeNodes(av, bv)
				children[k] = m
				if m != av {
					changed = true
				}
			} else {
				children[k] = bv
				changed = true
			}
		}
		if !changed {
			return a
		}
		def := a.Def
		if def == nil {
			def = b.Def
		}
		return &model.Node{Kind: a.Kind, QName: a.QName, Def: def, Children: children}
	case model.NodeList:
		if len(b.Entries) == 0 {
			return a
		}
		if len(a.Entries) == 0 {
			return b
		}
		entries := make([]*model.Node, 0, len(a.Entries)+len(b.Entries))
		entries = append(entries, a.Entries...)
		changed := false
		for _, be := range b.Entries {
			match := -1
			for i, ae := range entries {
				if entriesSameKeys(ae, be) {
					match = i
					break
				}
			}
			if match >= 0 {
				m := mergeNodes(entries[match], be)
				if m != entries[match] {
					entries[match] = m
					changed = true
				}
			} else {
				entries = append(entries, be)
				changed = true
			}
		}
		if !changed {
			return a
		}
		def := a.Def
		if def == nil {
			def = b.Def
		}
		return &model.Node{Kind: model.NodeList, QName: a.QName, Def: def, Entries: entries}
	default:
		return a
	}
}

func entriesSameKeys(a, b *model.Node) bool {
	if a == nil || b == nil || a.Def == nil || len(a.Def.Keys) == 0 {
		return false
	}
	for _, kq := range a.Def.Keys {
		ac := a.Child(kq)
		bc := b.Child(kq)
		if ac == nil || bc == nil || ac.Value != bc.Value {
			return false
		}
	}
	return true
}

// --- content=config|nonconfig filtering ---

func projectContent(n *model.Node, f model.ContentFilter) (*model.Node, bool) {
	if n == nil {
		return nil, false
	}
	if f == model.ContentAll {
		return n, true
	}
	if isVirtualRoot(n) {
		children, changed, _ := projectContentChildren(n, f)
		if !changed {
			return n, true
		}
		return newContainerView(n, children), true
	}
	wanted := contentWanted(n, f)
	switch n.Kind {
	case model.NodeLeaf, model.NodeLeafList, model.NodeAnyData, model.NodeAnyXML:
		if wanted {
			return n, true
		}
		return nil, false
	case model.NodeContainer, model.NodeListEntry:
		children, changed, any := projectContentChildren(n, f)
		if wanted {
			if !changed {
				return n, true
			}
			return newContainerView(n, children), true
		}
		if any {
			return newContainerView(n, children), true
		}
		return nil, false
	case model.NodeList:
		entries, changed, any := projectContentEntries(n, f)
		if wanted {
			if !changed {
				return n, true
			}
			return newListView(n, entries), true
		}
		if any {
			return newListView(n, entries), true
		}
		return nil, false
	default:
		if wanted {
			return n, true
		}
		return nil, false
	}
}

func contentWanted(n *model.Node, f model.ContentFilter) bool {
	if n == nil || n.Def == nil {
		return true
	}
	switch f {
	case model.ContentConfig:
		return n.Def.Config
	case model.ContentNonConfig:
		return !n.Def.Config
	default:
		return true
	}
}

func projectContentChildren(n *model.Node, f model.ContentFilter) (map[model.QName]*model.Node, bool, bool) {
	if len(n.Children) == 0 {
		return n.Children, false, false
	}
	children := make(map[model.QName]*model.Node, len(n.Children))
	changed := false
	any := false
	for k, c := range n.Children {
		if c == nil {
			changed = true
			continue
		}
		v, ok := projectContent(c, f)
		if !ok {
			changed = true
			continue
		}
		children[k] = v
		any = true
		if v != c {
			changed = true
		}
	}
	if !changed {
		return n.Children, false, any
	}
	return children, true, any
}

func projectContentEntries(n *model.Node, f model.ContentFilter) ([]*model.Node, bool, bool) {
	if len(n.Entries) == 0 {
		return n.Entries, false, false
	}
	entries := make([]*model.Node, 0, len(n.Entries))
	changed := false
	any := false
	for _, e := range n.Entries {
		v, ok := projectContent(e, f)
		if !ok {
			changed = true
			continue
		}
		entries = append(entries, v)
		any = true
		if v != e {
			changed = true
		}
	}
	if !changed {
		return n.Entries, false, any
	}
	return entries, true, any
}

// --- fields= projection ---

func resolveModuleName(schema *model.Schema, nameOrPrefix string) string {
	if nameOrPrefix == "" || schema == nil {
		return nameOrPrefix
	}
	if schema.Module(nameOrPrefix) != nil {
		return nameOrPrefix
	}
	for _, m := range schema.Modules {
		if m.Prefix == nameOrPrefix {
			return m.Name
		}
	}
	return nameOrPrefix
}

func matchField(schema *model.Schema, fields []*fieldNode, q model.QName) *fieldNode {
	for _, f := range fields {
		if f.name != q.Name {
			continue
		}
		if f.module != "" && f.module != q.Module && resolveModuleName(schema, f.module) != q.Module {
			continue
		}
		return f
	}
	return nil
}

func projectFields(schema *model.Schema, target *model.Node, fields []*fieldNode) *model.Node {
	if target == nil || len(fields) == 0 {
		return target
	}
	switch target.Kind {
	case model.NodeList:
		entries := make([]*model.Node, 0, len(target.Entries))
		changed := false
		for _, e := range target.Entries {
			p := projectContainerFields(schema, e, fields)
			entries = append(entries, p)
			if p != e {
				changed = true
			}
		}
		if !changed {
			return target
		}
		return newListView(target, entries)
	case model.NodeContainer, model.NodeListEntry:
		return projectContainerFields(schema, target, fields)
	default:
		return target
	}
}

func projectContainerFields(schema *model.Schema, n *model.Node, fields []*fieldNode) *model.Node {
	children := make(map[model.QName]*model.Node)
	changed := false
	for k, c := range n.Children {
		if c == nil {
			changed = true
			continue
		}
		f := matchField(schema, fields, k)
		if f == nil {
			changed = true
			continue
		}
		if !f.hasChildren {
			children[k] = c
			continue
		}
		var sub *model.Node
		switch c.Kind {
		case model.NodeContainer, model.NodeListEntry:
			sub = projectContainerFields(schema, c, f.children)
		case model.NodeList:
			entries := make([]*model.Node, 0, len(c.Entries))
			for _, e := range c.Entries {
				entries = append(entries, projectContainerFields(schema, e, f.children))
			}
			sub = newListView(c, entries)
		default:
			sub = c
		}
		children[k] = sub
		if sub != c {
			changed = true
		}
	}
	if n.Kind == model.NodeListEntry {
		if addEntryKeysIfMissing(n, children) {
			changed = true
		}
	}
	if !changed {
		return n
	}
	return newContainerView(n, children)
}

// --- depth= projection ---

// projectDepth limits output to depth levels below target: depth 1 returns
// only the target's direct children (leaf values intact, containers/lists as
// shells, list entries with their key leaves).
func projectDepth(target *model.Node, depth int) *model.Node {
	if target == nil {
		return nil
	}
	if isVirtualRoot(target) {
		if depth <= 0 {
			return newContainerView(target, make(map[model.QName]*model.Node))
		}
		children := make(map[model.QName]*model.Node, len(target.Children))
		for k, c := range target.Children {
			children[k] = projectNodeDepth(c, depth-1)
		}
		return newContainerView(target, children)
	}
	return projectNodeDepth(target, depth)
}

func projectNodeDepth(n *model.Node, levels int) *model.Node {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case model.NodeLeaf, model.NodeLeafList, model.NodeAnyData, model.NodeAnyXML:
		return n
	case model.NodeContainer, model.NodeListEntry:
		if levels <= 0 {
			return shellNode(n)
		}
		children := make(map[model.QName]*model.Node, len(n.Children))
		changed := false
		for k, c := range n.Children {
			p := projectNodeDepth(c, levels-1)
			children[k] = p
			if p != c {
				changed = true
			}
		}
		if n.Kind == model.NodeListEntry {
			if addEntryKeysIfMissing(n, children) {
				changed = true
			}
		}
		if !changed {
			return n
		}
		return newContainerView(n, children)
	case model.NodeList:
		entries := make([]*model.Node, 0, len(n.Entries))
		changed := false
		for _, e := range n.Entries {
			p := projectNodeDepth(e, levels)
			entries = append(entries, p)
			if p != e {
				changed = true
			}
		}
		if !changed {
			return n
		}
		return newListView(n, entries)
	default:
		return n
	}
}

// --- filter= XPath selection view ---

func buildFilterView(n *model.Node, selected map[*model.Node]struct{}) (*model.Node, bool) {
	if n == nil {
		return nil, false
	}
	if _, ok := selected[n]; ok {
		return n, true
	}
	switch n.Kind {
	case model.NodeContainer, model.NodeListEntry:
		children := make(map[model.QName]*model.Node)
		any := false
		for k, c := range n.Children {
			if v, ok := buildFilterView(c, selected); ok {
				children[k] = v
				any = true
			}
		}
		if !any {
			return nil, false
		}
		if n.Kind == model.NodeListEntry {
			addEntryKeys(n, children)
		}
		return newContainerView(n, children), true
	case model.NodeList:
		entries := make([]*model.Node, 0, len(n.Entries))
		any := false
		for _, e := range n.Entries {
			if v, ok := buildFilterView(e, selected); ok {
				entries = append(entries, v)
				any = true
			}
		}
		if !any {
			return nil, false
		}
		return newListView(n, entries), true
	default:
		return nil, false
	}
}
