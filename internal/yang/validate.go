package yang

import (
	"fmt"
	"sort"
	"strconv"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// ValidateOptions tunes data-tree validation.
type ValidateOptions struct {
	// AllowState permits config false schema nodes (by default ValidateTree
	// rejects them like a configuration datastore snapshot).
	AllowState bool
	// SkipLeafRefInstance disables require-instance existence checks for
	// leafref leaves (type/constraint checks still run).
	SkipLeafRefInstance bool
}

// ValidateTree validates tree against schema: unknown nodes, node kinds,
// scalar types and restrictions (via internal/value), list keys and key
// uniqueness, unique tuples, mandatory/min-elements, max-elements, choice
// exclusivity/mandatory, leafref require-instance existence and config false
// rejection. It returns the first error in deterministic declaration order
// with a canonical error path, or nil.
func ValidateTree(schema *model.Schema, tree *model.Tree) *model.Error {
	return ValidateTreeWithOptions(schema, tree, ValidateOptions{})
}

// ValidateTreeWithOptions is ValidateTree with options.
func ValidateTreeWithOptions(schema *model.Schema, tree *model.Tree, opts ValidateOptions) *model.Error {
	if schema == nil || tree == nil || tree.Root == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "yang: validate: nil schema or tree")
	}
	if tree.Root.Kind != model.NodeContainer || !tree.Root.QName.IsZero() {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "yang: validate: data tree root must be a zero-QName container")
	}
	v := &validator{schema: schema, opts: opts, lrCache: map[*model.Type]*value.LeafRefPath{}}
	v.initLeafRefValueIndex(tree.Root)
	rootFrame := frame{node: tree.Root, def: nil}
	return v.validateParent(tree.Root, nil, model.Path{}, []frame{rootFrame}, true)
}

// ValidateNode validates a standalone payload subtree against def (for example
// an RPC input container). Leafref instance existence is not evaluated because
// there is no enclosing datastore tree.
func ValidateNode(schema *model.Schema, def *model.SchemaNode, node *model.Node) *model.Error {
	if schema == nil || def == nil || node == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "yang: validate node: nil schema, def or node")
	}
	v := &validator{schema: schema, opts: ValidateOptions{AllowState: true, SkipLeafRefInstance: true}, lrCache: map[*model.Type]*value.LeafRefPath{}}
	if node.QName != def.QName {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("yang: validate node: QName %s does not match schema node %s", node.QName, def.QName))
	}
	root := model.NewContainer(model.QName{})
	path := pathAdd(nil, def.QName)
	rootFrame := frame{node: root, def: nil}
	var frames []frame
	if def.Kind == model.SchemaList {
		frames = []frame{rootFrame}
	} else {
		frames = []frame{rootFrame, {node: node, def: def}}
	}
	return v.validateNode(def, node, path, frames)
}

type frame struct {
	node *model.Node
	def  *model.SchemaNode
}

type validator struct {
	schema   *model.Schema
	opts     ValidateOptions
	lrCache  map[*model.Type]*value.LeafRefPath
	lrValues map[*model.SchemaNode]map[model.Value]bool // fast path for absolute predicate-free leafrefs
}

func verr(tag model.ErrorTag, path model.Path, format string, args ...any) *model.Error {
	e := model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...))
	e.Path = path.String()
	return e
}

func wrapValErr(e *model.Error, path model.Path, what string) *model.Error {
	if e == nil {
		return nil
	}
	tag := e.Tag
	if tag == "" {
		tag = model.TagInvalidValue
	}
	ne := model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf("%s: %s", what, e.Message))
	ne.Path = path.String()
	return ne
}

func pathAdd(p model.Path, q model.QName) model.Path {
	np := make(model.Path, len(p)+1)
	copy(np, p)
	np[len(p)] = model.PathStep{QName: q}
	return np
}

func pathWithKeys(p model.Path, keys []model.KeyValue) model.Path {
	np := make(model.Path, len(p))
	copy(np, p)
	if len(np) > 0 {
		np[len(np)-1] = model.PathStep{QName: np[len(np)-1].QName, Keys: keys}
	}
	return np
}

// schemaDataChildren returns direct data nodes in declaration order, looking
// through choice/case.
func schemaDataChildren(def *model.SchemaNode) []*model.SchemaNode {
	if def == nil {
		return nil
	}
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
	walk(def.Children)
	return out
}

func (v *validator) lookupChildDef(parentDef *model.SchemaNode, q model.QName, isRoot bool) *model.SchemaNode {
	if isRoot {
		return v.schema.DataIndex[q]
	}
	if parentDef == nil {
		return nil
	}
	return parentDef.Child(q)
}

func (v *validator) unknownNodeError(q model.QName, path model.Path, owner string) *model.Error {
	tag := model.TagUnknownElement
	if q.Module != "" && v.schema.ModuleIndex[q.Module] == nil {
		tag = model.TagUnknownNamespace
	}
	return verr(tag, pathAdd(path, q), "unknown node %s under %s", q, owner)
}

func (v *validator) validateParent(node *model.Node, def *model.SchemaNode, path model.Path, frames []frame, isRoot bool) *model.Error {
	var ordered []*model.SchemaNode
	if isRoot {
		ordered = v.schema.Data
	} else {
		ordered = schemaDataChildren(def)
	}
	for _, cd := range ordered {
		child := node.Child(cd.QName)
		if child == nil {
			continue
		}
		cpath := pathAdd(path, cd.QName)
		var cframes []frame
		if cd.Kind == model.SchemaList {
			cframes = frames // NodeList is not a logical YANG layer
		} else {
			cframes = append(frames, frame{node: child, def: cd})
		}
		if err := v.validateNode(cd, child, cpath, cframes); err != nil {
			return err
		}
	}
	// Unknown children (deterministic sorted order).
	var unknown []model.QName
	for q := range node.Children {
		if v.lookupChildDef(def, q, isRoot) == nil {
			unknown = append(unknown, q)
		}
	}
	if len(unknown) > 0 {
		sort.Slice(unknown, func(i, j int) bool {
			if unknown[i].Module != unknown[j].Module {
				return unknown[i].Module < unknown[j].Module
			}
			return unknown[i].Name < unknown[j].Name
		})
		owner := "root"
		if def != nil {
			owner = def.QName.String()
		}
		return v.unknownNodeError(unknown[0], path, owner)
	}
	// Existence: mandatory nodes, min-elements on absent lists, choice rules.
	return v.checkExistence(node, def, path, isRoot)
}

func caseHasData(cs *model.SchemaNode, node *model.Node) bool {
	for _, ch := range cs.Children {
		switch ch.Kind {
		case model.SchemaChoice:
			for _, sub := range ch.Children {
				if caseHasData(sub, node) {
					return true
				}
			}
		case model.SchemaCase:
			if caseHasData(ch, node) {
				return true
			}
		default:
			if node.Child(ch.QName) != nil {
				return true
			}
		}
	}
	return false
}

func (v *validator) checkExistence(node *model.Node, def *model.SchemaNode, path model.Path, isRoot bool) *model.Error {
	var list []*model.SchemaNode
	if isRoot {
		list = v.schema.Data
	} else if def != nil {
		list = def.Children
	}
	return v.checkExistenceList(node, list, path)
}

// configSubtree reports whether def or any descendant is config true. It is
// used for structural choice/case nodes whose Config flag may not be set on
// hand-built schemas.
func configSubtree(def *model.SchemaNode) bool {
	if def == nil {
		return false
	}
	if def.Config {
		return true
	}
	for _, c := range def.Children {
		if configSubtree(c) {
			return true
		}
	}
	return false
}

func (v *validator) checkExistenceList(node *model.Node, list []*model.SchemaNode, path model.Path) *model.Error {
	for _, ch := range list {
		switch ch.Kind {
		case model.SchemaChoice:
			var selected []*model.SchemaNode
			for _, cs := range ch.Children {
				if caseHasData(cs, node) {
					selected = append(selected, cs)
				}
			}
			if len(selected) > 1 {
				return verr(model.TagInvalidValue, path,
					"choice %s: more than one case (%s and %s) has data", ch.QName, selected[0].QName.Name, selected[1].QName.Name)
			}
			if len(selected) == 1 {
				if err := v.checkExistenceList(node, selected[0].Children, path); err != nil {
					return err
				}
				continue
			}
			if ch.Mandatory && (v.opts.AllowState || configSubtree(ch)) {
				return verr(model.TagDataMissing, path, "mandatory choice %s has no case data", ch.QName)
			}
		case model.SchemaCase:
			if err := v.checkExistenceList(node, ch.Children, path); err != nil {
				return err
			}
		default:
			if node.Child(ch.QName) != nil {
				continue
			}
			// A configuration datastore never stores config-false state
			// nodes, so absent state schema must not demand mandatory /
			// min-elements (docs/ARCH.md §6.5 item 7). Present config-false
			// nodes are still rejected by validateNode with access-denied.
			if !ch.Config && !v.opts.AllowState {
				continue
			}
			if ch.Mandatory || ((ch.Kind == model.SchemaList || ch.Kind == model.SchemaLeafList) && ch.MinElements > 0) {
				return verr(model.TagDataMissing, pathAdd(path, ch.QName),
					"missing mandatory node %s", ch.QName)
			}
		}
	}
	return nil
}

func (v *validator) validateNode(def *model.SchemaNode, node *model.Node, path model.Path, frames []frame) *model.Error {
	if !def.Config && !v.opts.AllowState {
		return verr(model.TagAccessDenied, path, "config false node %s is not allowed in a configuration datastore", def.QName)
	}
	if node.Def != nil && node.Def != def {
		return verr(model.TagBadElement, path, "node %s Def pointer does not match schema node %s", node.QName, def.QName)
	}
	if node.QName != def.QName {
		return verr(model.TagBadElement, path, "node QName %s does not match schema node %s", node.QName, def.QName)
	}
	switch def.Kind {
	case model.SchemaContainer:
		if node.Kind != model.NodeContainer {
			return verr(model.TagBadElement, path, "node %s is a %s, expected container", def.QName, node.Kind)
		}
		return v.validateParent(node, def, path, frames, false)
	case model.SchemaList:
		if node.Kind != model.NodeList {
			return verr(model.TagBadElement, path, "node %s is a %s, expected list", def.QName, node.Kind)
		}
		return v.validateList(def, node, path, frames, nil)
	case model.SchemaLeaf:
		if node.Kind != model.NodeLeaf {
			return verr(model.TagBadElement, path, "node %s is a %s, expected leaf", def.QName, node.Kind)
		}
		if err := value.Validate(v.schema, def.Type, node.Value); err != nil {
			return wrapValErr(err, path, "leaf "+def.QName.String())
		}
		return v.checkLeafRef(def, node.Value, path, frames)
	case model.SchemaLeafList:
		if node.Kind != model.NodeLeafList {
			return verr(model.TagBadElement, path, "node %s is a %s, expected leaf-list", def.QName, node.Kind)
		}
		if def.MinElements > 0 && uint32(len(node.Values)) < def.MinElements {
			return verr(model.TagDataMissing, path, "leaf-list %s has %d values, minimum is %d", def.QName, len(node.Values), def.MinElements)
		}
		if def.MaxElements > 0 && uint32(len(node.Values)) > def.MaxElements {
			return verr(model.TagInvalidValue, path, "leaf-list %s has %d values, maximum is %d", def.QName, len(node.Values), def.MaxElements)
		}
		seen := map[model.Value]bool{}
		for i, val := range node.Values {
			if err := value.Validate(v.schema, def.Type, val); err != nil {
				return wrapValErr(err, path, fmt.Sprintf("leaf-list %s value[%d]", def.QName, i))
			}
			if seen[val] {
				return verr(model.TagDataExists, path, "duplicate leaf-list %s value %q", def.QName, val.Str)
			}
			seen[val] = true
			if err := v.checkLeafRef(def, val, path, frames); err != nil {
				return err
			}
		}
		return nil
	case model.SchemaAnyData:
		if node.Kind != model.NodeAnyData {
			return verr(model.TagBadElement, path, "node %s is a %s, expected anydata", def.QName, node.Kind)
		}
		return nil
	case model.SchemaAnyXML:
		if node.Kind != model.NodeAnyXML {
			return verr(model.TagBadElement, path, "node %s is a %s, expected anyxml", def.QName, node.Kind)
		}
		return nil
	case model.SchemaInput, model.SchemaOutput, model.SchemaNotification:
		if node.Kind != model.NodeContainer {
			return verr(model.TagBadElement, path, "node %s is a %s, expected container", def.QName, node.Kind)
		}
		return v.validateParent(node, def, path, frames, false)
	case model.SchemaRPC, model.SchemaAction:
		if node.Kind != model.NodeContainer {
			return verr(model.TagBadElement, path, "node %s is a %s, expected container", def.QName, node.Kind)
		}
		target := def
		if in := def.Input(); in != nil {
			target = in
		}
		return v.validateParent(node, target, path, frames, false)
	default:
		return verr(model.TagBadElement, path, "schema node %s (%s) is not a data node", def.QName, def.Kind)
	}
}

func entryKeyString(keys []model.KeyValue) string {
	var b []byte
	for _, kv := range keys {
		b = strconv.AppendInt(b, int64(len(kv.Value.Str)), 10)
		b = append(b, ':')
		b = append(b, kv.Value.Str...)
		b = append(b, ';')
	}
	return string(b)
}

func (v *validator) validateList(def *model.SchemaNode, node *model.Node, path model.Path, frames []frame, _ []frame) *model.Error {
	if def.MinElements > 0 && uint32(len(node.Entries)) < def.MinElements {
		return verr(model.TagDataMissing, path, "list %s has %d entries, minimum is %d", def.QName, len(node.Entries), def.MinElements)
	}
	if def.MaxElements > 0 && uint32(len(node.Entries)) > def.MaxElements {
		return verr(model.TagInvalidValue, path, "list %s has %d entries, maximum is %d", def.QName, len(node.Entries), def.MaxElements)
	}
	seenKeys := map[string]bool{}
	seenUnique := make([]map[string]bool, len(def.Unique))
	for i := range seenUnique {
		seenUnique[i] = map[string]bool{}
	}
	// Validate each entry. Key errors come before value errors inside an entry.
	for _, entry := range node.Entries {
		if entry == nil {
			return verr(model.TagBadElement, path, "nil list entry in %s", def.QName)
		}
		if entry.Kind != model.NodeListEntry {
			return verr(model.TagBadElement, path, "list %s entry is a %s, expected list-entry", def.QName, entry.Kind)
		}
		var keys []model.KeyValue
		for _, kq := range def.Keys {
			kc := entry.Child(kq)
			if kc == nil || kc.Kind != model.NodeLeaf {
				return verr(model.TagMissingElement, pathAdd(path, def.QName),
					"list %s entry is missing key leaf %s", def.QName, kq)
			}
			keys = append(keys, model.KeyValue{QName: kq, Value: kc.Value})
		}
		epath := pathWithKeys(path, keys)
		eframes := append(frames, frame{node: entry, def: def})
		if err := v.validateParent(entry, def, epath, eframes, false); err != nil {
			return err
		}
		// Duplicate key detection.
		if len(keys) > 0 {
			ks := entryKeyString(keys)
			if seenKeys[ks] {
				return verr(model.TagDataExists, epath, "duplicate list entry keys in %s", def.QName)
			}
			seenKeys[ks] = true
		}
		// Unique tuple detection (MVP: direct leaf children; incomplete tuples ignored).
		for ui, tuple := range def.Unique {
			uvals := make([]model.Value, len(tuple))
			complete := true
			for ti, uq := range tuple {
				uc := entry.Child(uq)
				if uc == nil || uc.Kind != model.NodeLeaf {
					complete = false
					break
				}
				uvals[ti] = uc.Value
			}
			if !complete {
				continue
			}
			var b []byte
			for _, val := range uvals {
				b = strconv.AppendInt(b, int64(len(val.Str)), 10)
				b = append(b, ':')
				b = append(b, val.Str...)
				b = append(b, ';')
			}
			uk := string(b)
			if seenUnique[ui][uk] {
				return verr(model.TagDataExists, epath, "unique constraint violated on list %s", def.QName)
			}
			seenUnique[ui][uk] = true
		}
	}
	return nil
}

// --- leafref require-instance evaluation ---

type lrState struct {
	node  *model.Node
	def   *model.SchemaNode
	stack []frame // logical ancestry from root to node inclusive
}

func pushFrame(stack []frame, f frame) []frame {
	ns := make([]frame, len(stack)+1)
	copy(ns, stack)
	ns[len(stack)] = f
	return ns
}

func (v *validator) stateChildDef(st lrState, q model.QName) *model.SchemaNode {
	if st.def == nil {
		return v.schema.DataIndex[q]
	}
	return st.def.Child(q)
}

// initLeafRefValueIndex builds a global target-value set for absolute,
// predicate-free leafrefs, whose target collection spans all instances in the
// tree. It requires every tree node to carry its Def pointer (true for code
// and datastore trees); otherwise leafrefs use the general evaluator.
func (v *validator) initLeafRefValueIndex(root *model.Node) {
	targets := map[*model.SchemaNode]bool{}
	var scanDef func(n *model.SchemaNode)
	scanDef = func(n *model.SchemaNode) {
		if n == nil {
			return
		}
		if (n.Kind == model.SchemaLeaf || n.Kind == model.SchemaLeafList) && n.Type != nil &&
			n.Type.Kind == model.TypeLeafRef && n.Type.LeafRefTarget != nil && n.Type.RequireInstance {
			p := v.lrCache[n.Type]
			if p == nil {
				var err *model.Error
				p, err = value.ParseLeafRefPath(n.Type.LeafRefPath)
				if err == nil {
					v.lrCache[n.Type] = p
				}
			}
			if p != nil && p.Absolute {
				hasPred := false
				for _, st := range p.Steps {
					if len(st.Preds) > 0 {
						hasPred = true
						break
					}
				}
				if !hasPred {
					targets[n.Type.LeafRefTarget] = true
				}
			}
		}
		for _, ch := range n.Children {
			scanDef(ch)
		}
		for _, a := range n.Actions {
			scanDef(a)
		}
		for _, nf := range n.Notifications {
			scanDef(nf)
		}
	}
	for _, n := range v.schema.Data {
		scanDef(n)
	}
	for _, n := range v.schema.RPCs {
		scanDef(n)
	}
	for _, n := range v.schema.Notifications {
		scanDef(n)
	}
	if len(targets) == 0 {
		return
	}
	idx := map[*model.SchemaNode]map[model.Value]bool{}
	allDefs := true
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		if n == nil {
			return
		}
		if n.Def == nil {
			if n != root {
				allDefs = false
			}
		} else if targets[n.Def] {
			switch n.Kind {
			case model.NodeLeaf:
				m := idx[n.Def]
				if m == nil {
					m = map[model.Value]bool{}
					idx[n.Def] = m
				}
				m[n.Value] = true
			case model.NodeLeafList:
				m := idx[n.Def]
				if m == nil {
					m = map[model.Value]bool{}
					idx[n.Def] = m
				}
				for _, lv := range n.Values {
					m[lv] = true
				}
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
		for _, e := range n.Entries {
			walk(e)
		}
	}
	walk(root)
	if allDefs {
		v.lrValues = idx
	}
}

func (v *validator) checkLeafRef(def *model.SchemaNode, val model.Value, path model.Path, frames []frame) *model.Error {
	if def.Type == nil || def.Type.Kind != model.TypeLeafRef || !def.Type.RequireInstance || v.opts.SkipLeafRefInstance {
		return nil
	}
	if len(frames) == 0 {
		return nil
	}
	p := v.lrCache[def.Type]
	if p == nil {
		var err *model.Error
		p, err = value.ParseLeafRefPath(def.Type.LeafRefPath)
		if err != nil {
			return verr(model.TagOperationFailed, path, "leafref path %q: %s", def.Type.LeafRefPath, err.Message)
		}
		v.lrCache[def.Type] = p
	}
	if p.Absolute && v.lrValues != nil && def.Type.LeafRefTarget != nil {
		noPred := true
		for _, st := range p.Steps {
			if len(st.Preds) > 0 {
				noPred = false
				break
			}
		}
		if noPred {
			if v.lrValues[def.Type.LeafRefTarget][val] {
				return nil
			}
			return verr(model.TagInvalidValue, path, "leafref value %q has no matching target instance (%s)", val.Str, def.Type.LeafRefPath)
		}
	}
	origFrame := frames[len(frames)-1]
	orig := lrState{node: origFrame.node, def: origFrame.def, stack: frames}
	var states []lrState
	if p.Absolute {
		root := frames[0]
		states = []lrState{{node: root.node, def: root.def, stack: []frame{root}}}
	} else {
		states = []lrState{orig}
	}
	for _, step := range p.Steps {
		if step.Parent {
			var next []lrState
			for _, st := range states {
				if len(st.stack) < 2 {
					continue
				}
				ns := st.stack[:len(st.stack)-1]
				top := ns[len(ns)-1]
				next = append(next, lrState{node: top.node, def: top.def, stack: ns})
			}
			states = next
			if len(states) == 0 {
				break
			}
			continue
		}
		var next []lrState
		for _, st := range states {
			child := st.node.Child(step.QName)
			if child == nil {
				continue
			}
			childDef := v.stateChildDef(st, step.QName)
			if child.Kind == model.NodeList {
				listDef := childDef
				if listDef == nil && child.Def != nil {
					listDef = child.Def
				}
				if listDef == nil {
					continue
				}
				type predCheck struct {
					key model.QName
					val model.Value
					ok  bool
				}
				var checks []predCheck
				for _, pr := range step.Preds {
					keyDef := listDef.Child(pr.Key)
					if keyDef == nil {
						checks = append(checks, predCheck{key: pr.Key})
						continue
					}
					if pr.HasLiteral {
						kv, kerr := value.Parse(v.schema, keyDef.Type, pr.Literal)
						checks = append(checks, predCheck{key: pr.Key, val: kv, ok: kerr == nil})
					} else {
						cv, ok := v.evalCurrentExpr(orig, pr.Current)
						if ok {
							kv, kerr := value.Parse(v.schema, keyDef.Type, cv.Str)
							checks = append(checks, predCheck{key: pr.Key, val: kv, ok: kerr == nil})
						} else {
							checks = append(checks, predCheck{key: pr.Key})
						}
					}
				}
				for _, entry := range child.Entries {
					if entry == nil {
						continue
					}
					match := true
					for _, ck := range checks {
						if !ck.ok {
							match = false
							break
						}
						kc := entry.Child(ck.key)
						if kc == nil || kc.Kind != model.NodeLeaf || kc.Value != ck.val {
							match = false
							break
						}
					}
					if !match {
						continue
					}
					next = append(next, lrState{
						node:  entry,
						def:   listDef,
						stack: pushFrame(st.stack, frame{node: entry, def: listDef}),
					})
				}
			} else {
				next = append(next, lrState{
					node:  child,
					def:   childDef,
					stack: pushFrame(st.stack, frame{node: child, def: childDef}),
				})
			}
		}
		states = next
		if len(states) == 0 {
			break
		}
	}
	found := false
	for _, st := range states {
		n := st.node
		if n.Kind == model.NodeLeaf {
			if n.Value == val {
				found = true
				break
			}
		} else if n.Kind == model.NodeLeafList {
			for _, lv := range n.Values {
				if lv == val {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
	}
	if !found {
		return verr(model.TagInvalidValue, path, "leafref value %q has no matching target instance (%s)", val.Str, def.Type.LeafRefPath)
	}
	return nil
}

// evalCurrentExpr evaluates the relative steps after current() starting from
// the original leafref leaf. It returns the leaf value when the expression
// resolves to exactly one leaf (or a leaf-list with a single value).
func (v *validator) evalCurrentExpr(orig lrState, steps []value.LeafRefExprStep) (model.Value, bool) {
	st := lrState{node: orig.node, def: orig.def, stack: append([]frame(nil), orig.stack...)}
	for _, es := range steps {
		if es.Parent {
			if len(st.stack) < 2 {
				return model.Value{}, false
			}
			ns := st.stack[:len(st.stack)-1]
			top := ns[len(ns)-1]
			st = lrState{node: top.node, def: top.def, stack: ns}
			continue
		}
		child := st.node.Child(es.QName)
		if child == nil {
			return model.Value{}, false
		}
		childDef := v.stateChildDef(st, es.QName)
		st = lrState{node: child, def: childDef, stack: pushFrame(st.stack, frame{node: child, def: childDef})}
	}
	switch st.node.Kind {
	case model.NodeLeaf:
		return st.node.Value, true
	case model.NodeLeafList:
		if len(st.node.Values) == 1 {
			return st.node.Values[0], true
		}
	}
	return model.Value{}, false
}

// --- default materialisation ---

// MaterializeDefaults returns a copy of tree with schema defaults filled in:
// absent default leaves and leaf-lists are added under existing containers and
// list entries, non-presence containers needed to carry defaults are created,
// and choice default cases are honoured when no case has data. Existing values
// are never overwritten and presence containers are never created implicitly.
// Defaults are only materialised for config true nodes.
func MaterializeDefaults(schema *model.Schema, tree *model.Tree) *model.Tree {
	if schema == nil || tree == nil || tree.Root == nil {
		return tree
	}
	out := tree.Clone()
	m := &matTree{schema: schema}
	m.fillParent(out.Root, nil, true)
	return out
}

type matTree struct {
	schema *model.Schema
}

func (m *matTree) fillParent(node *model.Node, def *model.SchemaNode, isRoot bool) {
	if isRoot {
		m.fillList(node, m.schema.Data)
		return
	}
	if def == nil {
		return
	}
	m.fillList(node, def.Children)
}

func (m *matTree) fillList(node *model.Node, children []*model.SchemaNode) {
	for _, ch := range children {
		switch ch.Kind {
		case model.SchemaChoice:
			var selected *model.SchemaNode
			count := 0
			for _, cs := range ch.Children {
				if caseHasData(cs, node) {
					selected = cs
					count++
				}
			}
			if count == 1 && selected != nil {
				m.fillList(node, selected.Children)
			} else if count == 0 && ch.DefaultCase != "" {
				for _, cs := range ch.Children {
					if cs.QName.Name == ch.DefaultCase {
						m.fillList(node, cs.Children)
						break
					}
				}
			}
		case model.SchemaCase:
			m.fillList(node, ch.Children)
		default:
			m.fillData(node, ch)
		}
	}
}

func (m *matTree) fillData(node *model.Node, ch *model.SchemaNode) {
	if !ch.Config {
		return
	}
	existing := node.Child(ch.QName)
	switch ch.Kind {
	case model.SchemaLeaf:
		if existing != nil || !ch.HasDefault {
			return
		}
		val, err := value.Parse(m.schema, ch.Type, ch.Default)
		if err != nil {
			return
		}
		leaf := model.NewLeaf(ch.QName, val)
		leaf.Def = ch
		attachChild(node, leaf)
	case model.SchemaLeafList:
		if existing != nil || len(ch.Defaults) == 0 {
			return
		}
		vals := make([]model.Value, 0, len(ch.Defaults))
		for _, d := range ch.Defaults {
			val, err := value.Parse(m.schema, ch.Type, d)
			if err != nil {
				return
			}
			vals = append(vals, val)
		}
		ll := model.NewLeafList(ch.QName, vals...)
		ll.Def = ch
		attachChild(node, ll)
	case model.SchemaContainer:
		if existing != nil {
			if existing.Kind == model.NodeContainer {
				m.fillParent(existing, ch, false)
			}
			return
		}
		if ch.Presence {
			return
		}
		tmp := model.NewContainer(ch.QName)
		tmp.Def = ch
		m.fillParent(tmp, ch, false)
		if len(tmp.Children) > 0 {
			attachChild(node, tmp)
		}
	case model.SchemaList:
		if existing == nil || existing.Kind != model.NodeList {
			return
		}
		for _, entry := range existing.Entries {
			if entry != nil {
				m.fillParent(entry, ch, false)
			}
		}
	}
}

func attachChild(parent *model.Node, child *model.Node) {
	if parent.Children == nil {
		parent.Children = map[model.QName]*model.Node{}
	}
	parent.Children[child.QName] = child
}
