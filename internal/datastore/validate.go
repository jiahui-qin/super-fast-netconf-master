package datastore

import (
	"fmt"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type validator struct {
	s     *Store
	root  *model.Node
	chain []*model.Node // logical ancestors of the current node (NodeList skipped)
	path  model.Path

	keyPool  [][]model.KeyValue // reusable per-entry key slices, one per nesting depth
	keyDepth int
}

func (s *Store) validateRoot(root *model.Node) *model.Error {
	if root == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "nil tree root")
	}
	v := &validator{
		s:     s,
		root:  root,
		chain: make([]*model.Node, 0, 8),
		path:  make(model.Path, 0, 8),
	}
	return v.validateTop()
}

func (v *validator) pushPath(st model.PathStep) { v.path = append(v.path, st) }
func (v *validator) popPath()                   { v.path = v.path[:len(v.path)-1] }

func (v *validator) swapPathKeys(keys []model.KeyValue) []model.KeyValue {
	if len(v.path) == 0 {
		return nil
	}
	i := len(v.path) - 1
	old := v.path[i].Keys
	v.path[i].Keys = keys
	return old
}

func (v *validator) restorePathKeys(old []model.KeyValue) {
	if len(v.path) > 0 {
		v.path[len(v.path)-1].Keys = old
	}
}

func (v *validator) err(tag model.ErrorTag, format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...)).WithPath(v.path.String())
}

func (v *validator) wrapValueErr(err *model.Error) *model.Error {
	if err == nil {
		return nil
	}
	e := *err
	if e.Type == "" {
		e.Type = model.ErrorTypeApplication
	}
	return e.WithPath(v.path.String())
}

func (v *validator) wrapValueErrAt(err *model.Error, p model.Path) *model.Error {
	if err == nil {
		return nil
	}
	e := *err
	if e.Type == "" {
		e.Type = model.ErrorTypeApplication
	}
	return e.WithPath(p.String())
}

func (v *validator) pathWithLastValue(val model.Value) model.Path {
	p := v.path.Clone()
	if len(p) > 0 {
		vv := val
		p[len(p)-1].Value = &vv
		p[len(p)-1].Position = 0
	}
	return p
}

func (v *validator) validateTop() *model.Error {
	root := v.root
	if root.Kind != model.NodeContainer || root.QName != (model.QName{}) || root.Def != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			"tree root must be the virtual container (zero QName, nil Def)")
	}
	if root.Op != model.OpNone || root.ValueOps != nil || len(root.Entries) > 0 || len(root.Values) > 0 || len(root.Raw) > 0 {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "tree root has invalid stored fields")
	}
	v.chain = append(v.chain, root)
	var stmts []*model.SchemaNode
	if ix := v.s.schemaIndex(); ix != nil {
		stmts = ix.top
	}
	err := v.validateStatements(root.Children, stmts, nil)
	if err == nil {
		err = v.checkUnknownRoot(root)
	}
	v.chain = v.chain[:len(v.chain)-1]
	return err
}

func (v *validator) checkUnknownRoot(root *model.Node) *model.Error {
	var unknown []model.QName
	for q, ch := range root.Children {
		if ch == nil {
			v.pushPath(model.PathStep{QName: q})
			err := v.err(model.TagBadElement, "nil child node %s under tree root", q)
			v.popPath()
			return err
		}
		if v.s.schemaRootChild(q) == nil {
			unknown = append(unknown, q)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sortQNames(unknown)
	q := unknown[0]
	v.pushPath(model.PathStep{QName: q})
	defer v.popPath()
	if q.Module != "" && v.s.hasChildWithOtherModule(nil, q) {
		return v.err(model.TagUnknownNamespace, "unknown namespace/module %q for top-level node %q", q.Module, q.Name)
	}
	return v.err(model.TagUnknownElement, "unknown top-level element %s", q)
}

func (v *validator) checkUnknownChildren(node *model.Node, def *model.SchemaNode) *model.Error {
	var unknown []model.QName
	for q, ch := range node.Children {
		if ch == nil {
			v.pushPath(model.PathStep{QName: q})
			err := v.err(model.TagBadElement, "nil child node %s under %s", q, def.QName)
			v.popPath()
			return err
		}
		if v.s.schemaChild(def, q) == nil {
			unknown = append(unknown, q)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sortQNames(unknown)
	q := unknown[0]
	v.pushPath(model.PathStep{QName: q})
	defer v.popPath()
	if q.Module != "" && v.s.hasChildWithOtherModule(def, q) {
		return v.err(model.TagUnknownNamespace, "unknown namespace/module %q for child of %s", q.Module, def.QName)
	}
	return v.err(model.TagUnknownElement, "unknown child element %s under %s", q, def.QName)
}

func (v *validator) validateStatements(children map[model.QName]*model.Node, stmts []*model.SchemaNode, parentDef *model.SchemaNode) *model.Error {
	for _, stmt := range stmts {
		if stmt == nil {
			continue
		}
		switch stmt.Kind {
		case model.SchemaChoice:
			if err := v.validateChoice(children, stmt, parentDef); err != nil {
				return err
			}
		case model.SchemaCase:
			if err := v.validateStatements(children, stmt.Children, parentDef); err != nil {
				return err
			}
		default:
			if !stmt.Kind.IsData() {
				continue
			}
			v.pushPath(model.PathStep{QName: stmt.QName})
			var child *model.Node
			if children != nil {
				child = children[stmt.QName]
			}
			var err *model.Error
			if child == nil {
				// Configuration datastores never store config-false state
				// nodes, so absent state schema must not enforce mandatory /
				// min-elements / nested non-presence checks (ARCH §6.5 item
				// 7). A present config-false node still reaches validateNode
				// and is rejected with access-denied.
				if !stmt.Config {
					v.popPath()
					continue
				}
				err = v.checkAbsent(stmt)
			} else {
				err = v.validateNode(child, stmt)
			}
			v.popPath()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// subtreeHasConfig reports whether def or any data descendant is config true.
// Choice/case are structural nodes; a config-false choice never has config-true
// descendants in a compiled schema, but hand-built test schemas may omit the
// inherited Config flag on the choice node itself.
func subtreeHasConfig(def *model.SchemaNode) bool {
	if def == nil {
		return false
	}
	if def.Config {
		return true
	}
	for _, c := range def.Children {
		if subtreeHasConfig(c) {
			return true
		}
	}
	return false
}

func caseHasAnyData(children map[model.QName]*model.Node, def *model.SchemaNode) bool {
	if def == nil || len(children) == 0 {
		return false
	}
	switch def.Kind {
	case model.SchemaChoice, model.SchemaCase:
		for _, c := range def.Children {
			if caseHasAnyData(children, c) {
				return true
			}
		}
		return false
	default:
		if def.Kind.IsData() {
			_, ok := children[def.QName]
			return ok
		}
		return false
	}
}

func (v *validator) validateChoice(children map[model.QName]*model.Node, choice *model.SchemaNode, parentDef *model.SchemaNode) *model.Error {
	hasCase := false
	for _, c := range choice.Children {
		if c != nil && c.Kind == model.SchemaCase {
			hasCase = true
			break
		}
	}
	if !hasCase {
		if !caseHasAnyData(children, choice) {
			if choice.Mandatory && subtreeHasConfig(choice) {
				return v.err(model.TagDataMissing, "mandatory choice %s has no case data", choice.QName)
			}
			return nil
		}
		return v.validateStatements(children, choice.Children, parentDef)
	}
	active := -1
	for i, c := range choice.Children {
		if c == nil || c.Kind != model.SchemaCase {
			continue
		}
		if caseHasAnyData(children, c) {
			if active >= 0 {
				return v.err(model.TagInvalidValue, "choice %s has multiple active cases %s and %s", choice.QName, choice.Children[active].QName, c.QName)
			}
			active = i
		}
	}
	if active < 0 {
		if choice.Mandatory && subtreeHasConfig(choice) {
			return v.err(model.TagDataMissing, "mandatory choice %s has no case data", choice.QName)
		}
		return nil
	}
	return v.validateStatements(children, choice.Children[active].Children, parentDef)
}

func (v *validator) checkAbsent(def *model.SchemaNode) *model.Error {
	if def.Mandatory {
		return v.err(model.TagDataMissing, "mandatory node %s is missing", def.QName)
	}
	switch def.Kind {
	case model.SchemaContainer:
		if !def.Presence {
			var stmts []*model.SchemaNode
			if len(def.Children) > 0 {
				stmts = def.Children
			} else {
				stmts = v.s.childrenFor(def)
			}
			return v.validateStatements(nil, stmts, def)
		}
	case model.SchemaList, model.SchemaLeafList:
		if def.MinElements > 0 {
			return v.err(model.TagDataMissing, "%s requires at least %d elements", def.QName, def.MinElements)
		}
	}
	return nil
}

func (v *validator) validateContainerContent(node *model.Node, def *model.SchemaNode) *model.Error {
	var stmts []*model.SchemaNode
	if len(def.Children) > 0 {
		stmts = def.Children
	} else {
		stmts = v.s.childrenFor(def)
	}
	v.chain = append(v.chain, node)
	err := v.validateStatements(node.Children, stmts, def)
	if err == nil {
		err = v.checkUnknownChildren(node, def)
	}
	v.chain = v.chain[:len(v.chain)-1]
	return err
}

func (v *validator) validateNode(node *model.Node, def *model.SchemaNode) *model.Error {
	if node.Def != def || node.QName != def.QName {
		return v.err(model.TagBadElement, "node %s Def/QName does not match schema", node.QName)
	}
	if !def.Config {
		return v.err(model.TagAccessDenied, "node %s is config false and cannot be stored", def.QName)
	}
	if node.Op != model.OpNone || node.ValueOps != nil {
		return v.err(model.TagBadElement, "stored node %s carries edit operation metadata", def.QName)
	}
	if !nodeShapeOK(node) {
		return v.err(model.TagBadElement, "stored node %s has invalid shape for kind %s", def.QName, node.Kind)
	}
	switch def.Kind {
	case model.SchemaContainer:
		if node.Kind != model.NodeContainer {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema container", def.QName, node.Kind)
		}
		return v.validateContainerContent(node, def)
	case model.SchemaList:
		if node.Kind != model.NodeList {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema list", def.QName, node.Kind)
		}
		return v.validateList(node, def)
	case model.SchemaLeaf:
		if node.Kind != model.NodeLeaf {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema leaf", def.QName, node.Kind)
		}
		if verr := value.Validate(v.s.schema, def.Type, node.Value); verr != nil {
			return v.wrapValueErr(verr)
		}
		return v.checkLeafRef(node, def, node.Value, false)
	case model.SchemaLeafList:
		if node.Kind != model.NodeLeafList {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema leaf-list", def.QName, node.Kind)
		}
		return v.validateLeafList(node, def)
	case model.SchemaAnyData:
		if node.Kind != model.NodeAnyData {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema anydata", def.QName, node.Kind)
		}
		if !anyRawFormatOK(node) {
			return v.err(model.TagInvalidValue, "anydata node %s has invalid raw format %q", def.QName, node.RawFormat)
		}
		return nil
	case model.SchemaAnyXML:
		if node.Kind != model.NodeAnyXML {
			return v.err(model.TagBadElement, "node %s kind %s does not match schema anyxml", def.QName, node.Kind)
		}
		if !anyRawFormatOK(node) {
			return v.err(model.TagInvalidValue, "anyxml node %s has invalid raw format %q", def.QName, node.RawFormat)
		}
		return nil
	default:
		return v.err(model.TagBadElement, "schema node %s is not a data node", def.QName)
	}
}

func (v *validator) acquireKeys(n int) []model.KeyValue {
	idx := v.keyDepth
	if idx == len(v.keyPool) {
		v.keyPool = append(v.keyPool, make([]model.KeyValue, n))
	} else {
		b := v.keyPool[idx]
		if cap(b) < n {
			b = make([]model.KeyValue, n)
		} else {
			b = b[:n]
		}
		v.keyPool[idx] = b
	}
	v.keyDepth++
	return v.keyPool[idx]
}

func (v *validator) releaseKeys() { v.keyDepth-- }

type listValidationState struct {
	def        *model.SchemaNode
	keyDefs    []*model.SchemaNode
	seenSingle map[model.Value]struct{}
	seenMulti  map[string]struct{}
	uniqSeen   []map[string]struct{}
	entries    int
}

func (v *validator) validateList(node *model.Node, def *model.SchemaNode) *model.Error {
	if len(node.Entries) < int(def.MinElements) {
		return v.err(model.TagDataMissing, "list %s has %d entries, minimum %d", def.QName, len(node.Entries), def.MinElements)
	}
	if def.MaxElements > 0 && uint32(len(node.Entries)) > def.MaxElements {
		return v.err(model.TagInvalidValue, "list %s has %d entries, maximum %d", def.QName, len(node.Entries), def.MaxElements)
	}
	st := &listValidationState{def: def, entries: len(node.Entries)}
	if len(def.Keys) > 0 {
		st.keyDefs = make([]*model.SchemaNode, len(def.Keys))
		for i, keyQ := range def.Keys {
			keyDef := v.s.schemaChild(def, keyQ)
			if keyDef == nil || keyDef.Kind != model.SchemaLeaf || keyDef.Type == nil {
				return v.err(model.TagOperationFailed, "schema: list %s key %s is invalid", def.QName, keyQ)
			}
			st.keyDefs[i] = keyDef
		}
		if len(def.Keys) == 1 {
			st.seenSingle = make(map[model.Value]struct{}, len(node.Entries))
		} else {
			st.seenMulti = make(map[string]struct{}, len(node.Entries))
		}
	}
	if len(def.Unique) > 0 {
		st.uniqSeen = make([]map[string]struct{}, len(def.Unique))
	}
	for _, e := range node.Entries {
		if err := v.validateListEntry(e, st); err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) validateListEntry(e *model.Node, st *listValidationState) *model.Error {
	def := st.def
	if e == nil {
		return v.err(model.TagBadElement, "nil entry in list %s", def.QName)
	}
	if e.Kind != model.NodeListEntry || e.QName != def.QName || e.Def != def {
		return v.err(model.TagBadElement, "list %s entry shape mismatch", def.QName)
	}
	if e.Op != model.OpNone || e.ValueOps != nil || !nodeShapeOK(e) {
		return v.err(model.TagBadElement, "list %s entry has invalid stored fields", def.QName)
	}
	keyCount := len(def.Keys)
	var keys []model.KeyValue
	if keyCount > 0 {
		keys = v.acquireKeys(keyCount)
		defer v.releaseKeys()
		for i, keyQ := range def.Keys {
			keyDef := st.keyDefs[i]
			kc := e.Child(keyQ)
			if kc == nil {
				return v.err(model.TagMissingElement, "list %s entry is missing key %s", def.QName, keyQ)
			}
			if kc.Kind != model.NodeLeaf || kc.Def != keyDef || kc.QName != keyQ {
				return v.err(model.TagBadElement, "list %s key leaf %s has wrong shape", def.QName, keyQ)
			}
			keys[i] = model.KeyValue{QName: keyQ, Value: kc.Value}
		}
		oldKeys := v.swapPathKeys(keys)
		defer v.restorePathKeys(oldKeys)
		for i, keyQ := range def.Keys {
			kc := e.Child(keyQ)
			v.pushPath(model.PathStep{QName: keyQ})
			verr := value.Validate(v.s.schema, st.keyDefs[i].Type, kc.Value)
			if verr != nil {
				e := v.wrapValueErr(verr)
				v.popPath()
				return e
			}
			v.popPath()
		}
		if keyCount == 1 {
			val := keys[0].Value
			if _, dup := st.seenSingle[val]; dup {
				return v.err(model.TagDataExists, "duplicate key for list %s", def.QName)
			}
			st.seenSingle[val] = struct{}{}
		} else {
			sig := keySignatureKeys(keys)
			if _, dup := st.seenMulti[sig]; dup {
				return v.err(model.TagDataExists, "duplicate key for list %s", def.QName)
			}
			st.seenMulti[sig] = struct{}{}
		}
	}
	if err := v.validateContainerContent(e, def); err != nil {
		return err
	}
	for j, tuple := range def.Unique {
		if len(tuple) == 0 {
			continue
		}
		vals := make([]model.Value, len(tuple))
		complete := true
		for k, q := range tuple {
			lc := e.Child(q)
			if lc == nil || lc.Kind != model.NodeLeaf {
				complete = false
				break
			}
			vals[k] = lc.Value
		}
		if !complete {
			continue
		}
		usig := keySignature(vals)
		if st.uniqSeen[j] == nil {
			st.uniqSeen[j] = make(map[string]struct{}, st.entries)
		}
		if _, dup := st.uniqSeen[j][usig]; dup {
			return v.err(model.TagDataExists, "unique constraint violated for list %s", def.QName)
		}
		st.uniqSeen[j][usig] = struct{}{}
	}
	return nil
}

func keySignatureKeys(keys []model.KeyValue) string {
	if len(keys) == 1 {
		v := keys[0].Value
		buf := make([]byte, 0, 1+len(v.Str))
		buf = append(buf, byte(v.Kind))
		buf = append(buf, v.Str...)
		return string(buf)
	}
	var b []byte
	for _, kv := range keys {
		v := kv.Value
		b = append(b, byte(v.Kind))
		b = append(b, itoa(uint64(len(v.Str)))...)
		b = append(b, ':')
		b = append(b, v.Str...)
	}
	return string(b)
}

func (v *validator) validateLeafList(node *model.Node, def *model.SchemaNode) *model.Error {
	seen := make(map[model.Value]struct{}, len(node.Values))
	for _, val := range node.Values {
		if verr := value.Validate(v.s.schema, def.Type, val); verr != nil {
			return v.wrapValueErrAt(verr, v.pathWithLastValue(val))
		}
		if _, dup := seen[val]; dup {
			p := v.pathWithLastValue(val)
			return model.NewError(model.ErrorTypeApplication, model.TagDataExists,
				fmt.Sprintf("duplicate leaf-list value %q in %s", val.Str, def.QName)).WithPath(p.String())
		}
		seen[val] = struct{}{}
		if err := v.checkLeafRef(node, def, val, true); err != nil {
			return err
		}
	}
	if len(node.Values) < int(def.MinElements) {
		return v.err(model.TagDataMissing, "leaf-list %s has %d values, minimum %d", def.QName, len(node.Values), def.MinElements)
	}
	if def.MaxElements > 0 && uint32(len(node.Values)) > def.MaxElements {
		return v.err(model.TagInvalidValue, "leaf-list %s has %d values, maximum %d", def.QName, len(node.Values), def.MaxElements)
	}
	return nil
}

func leafrefRequireInstance(t *model.Type) bool {
	if t == nil || t.Kind != model.TypeLeafRef {
		return false
	}
	if t.HasRequireInstance {
		return t.RequireInstance
	}
	return true
}

func (v *validator) leafrefErrPath(leafList bool, val model.Value) string {
	if leafList {
		return v.pathWithLastValue(val).String()
	}
	return v.path.String()
}

func (v *validator) checkLeafRef(node *model.Node, def *model.SchemaNode, val model.Value, leafList bool) *model.Error {
	t := def.Type
	if !leafrefRequireInstance(t) {
		return nil
	}
	ast, perr := v.s.leafrefAST(t)
	if perr != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("invalid leafref path %q: %s", t.LeafRefPath, perr.Message)).WithPath(v.leafrefErrPath(leafList, val))
	}
	ok, err := v.s.leafrefInstanceExists(v.root, node, v.chain, ast, val)
	if err != nil {
		return err.WithPath(v.leafrefErrPath(leafList, val))
	}
	if !ok {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("leafref value %q has no matching target instance (%s)", val.Str, t.LeafRefPath)).WithPath(v.leafrefErrPath(leafList, val))
	}
	return nil
}

// ---- leafref require-instance evaluation (docs/ARCH.md §6.5) ----

type lfLoc struct {
	node  *model.Node
	chain []*model.Node // logical ancestors excluding node
}

func appendChain(chain []*model.Node, n *model.Node) []*model.Node {
	out := make([]*model.Node, len(chain)+1)
	copy(out, chain)
	out[len(chain)] = n
	return out
}

func (s *Store) leafrefInstanceExists(root, leaf *model.Node, chain []*model.Node, ast *value.LeafRefPath, val model.Value) (bool, *model.Error) {
	var locs []lfLoc
	if ast.Absolute {
		locs = []lfLoc{{node: root}}
	} else {
		locs = []lfLoc{{node: leaf, chain: chain}}
	}
	for _, st := range ast.Steps {
		if len(locs) == 0 {
			break
		}
		var next []lfLoc
		if st.Parent {
			for _, loc := range locs {
				if len(loc.chain) == 0 {
					continue
				}
				p := loc.chain[len(loc.chain)-1]
				next = append(next, lfLoc{node: p, chain: loc.chain[:len(loc.chain)-1]})
			}
		} else {
			for _, loc := range locs {
				if loc.node == nil || (loc.node.Kind != model.NodeContainer && loc.node.Kind != model.NodeListEntry) {
					continue
				}
				child := loc.node.Child(st.QName)
				if child == nil {
					continue
				}
				pc := appendChain(loc.chain, loc.node)
				if child.Kind == model.NodeList {
					for _, e := range child.Entries {
						if len(st.Preds) > 0 && !s.leafPredsMatch(e, st.Preds, leaf, chain) {
							continue
						}
						next = append(next, lfLoc{node: e, chain: pc})
					}
				} else {
					if len(st.Preds) > 0 {
						continue
					}
					next = append(next, lfLoc{node: child, chain: pc})
				}
			}
		}
		locs = next
	}
	for _, loc := range locs {
		n := loc.node
		if n == nil {
			continue
		}
		switch n.Kind {
		case model.NodeLeaf:
			if n.Value == val {
				return true, nil
			}
		case model.NodeLeafList:
			for _, v := range n.Values {
				if v == val {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func (s *Store) leafPredsMatch(entry *model.Node, preds []value.LeafRefPred, origLeaf *model.Node, origChain []*model.Node) bool {
	if entry == nil {
		return false
	}
	for _, pr := range preds {
		keyNode := entry.Child(pr.Key)
		if keyNode == nil || keyNode.Kind != model.NodeLeaf {
			return false
		}
		keyDef := keyNode.Def
		if keyDef == nil && entry.Def != nil {
			keyDef = s.schemaChild(entry.Def, pr.Key)
		}
		if keyDef == nil || keyDef.Type == nil {
			return false
		}
		var want model.Value
		if pr.HasLiteral {
			v, err := value.Parse(s.schema, keyDef.Type, pr.Literal)
			if err != nil {
				return false
			}
			want = v
		} else {
			cur, ok := s.leafCurrentValue(origLeaf, origChain, pr.Current)
			if !ok {
				return false
			}
			if value.Validate(s.schema, keyDef.Type, cur) == nil {
				want = cur
			} else {
				v, err := value.Parse(s.schema, keyDef.Type, cur.Str)
				if err != nil {
					return false
				}
				want = v
			}
		}
		if keyNode.Value != want {
			return false
		}
	}
	return true
}

func (s *Store) leafCurrentValue(origLeaf *model.Node, origChain []*model.Node, steps []value.LeafRefExprStep) (model.Value, bool) {
	locs := []lfLoc{{node: origLeaf, chain: origChain}}
	for _, st := range steps {
		var next []lfLoc
		for _, loc := range locs {
			if st.Parent {
				if len(loc.chain) == 0 {
					continue
				}
				p := loc.chain[len(loc.chain)-1]
				next = append(next, lfLoc{node: p, chain: loc.chain[:len(loc.chain)-1]})
				continue
			}
			if loc.node == nil || (loc.node.Kind != model.NodeContainer && loc.node.Kind != model.NodeListEntry) {
				continue
			}
			child := loc.node.Child(st.QName)
			if child == nil {
				continue
			}
			pc := appendChain(loc.chain, loc.node)
			if child.Kind == model.NodeList {
				for _, e := range child.Entries {
					next = append(next, lfLoc{node: e, chain: pc})
				}
			} else {
				next = append(next, lfLoc{node: child, chain: pc})
			}
		}
		locs = next
		if len(locs) == 0 {
			return model.Value{}, false
		}
	}
	if len(locs) != 1 {
		return model.Value{}, false
	}
	n := locs[0].node
	if n == nil || n.Kind != model.NodeLeaf {
		return model.Value{}, false
	}
	return n.Value, true
}
