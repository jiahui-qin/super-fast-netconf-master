package datastore

import (
	"fmt"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type resolvedStep struct {
	def              *model.SchemaNode
	qname            model.QName
	keys             []model.KeyValue
	value            *model.Value
	position         uint64
	isListEntry      bool
	isListCollection bool
}

func pathPrefix(p model.Path, n int) model.Path {
	out := make(model.Path, n)
	copy(out, p[:n])
	return out
}

func resolvedTargetPath(steps []resolvedStep) model.Path {
	p := make(model.Path, len(steps))
	for i, rs := range steps {
		st := model.PathStep{QName: rs.qname, Position: rs.position}
		if len(rs.keys) > 0 {
			st.Keys = rs.keys
		}
		if rs.value != nil {
			st.Value = rs.value
		}
		p[i] = st
	}
	return p
}

// resolveEditPath resolves and validates every path step against the schema.
func (s *Store) resolveEditPath(p model.Path) ([]resolvedStep, *model.Error) {
	if len(p) == 0 {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagBadElement, "edit path is empty")
	}
	steps := make([]resolvedStep, len(p))
	var parent *model.SchemaNode
	for i, st := range p {
		def := s.schemaChild(parent, st.QName)
		if def == nil {
			if st.QName.Module != "" && s.hasChildWithOtherModule(parent, st.QName) {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownNamespace,
					fmt.Sprintf("unknown namespace/module %q for node %q", st.QName.Module, st.QName.Name)).WithPath(pathPrefix(p, i+1).String())
			}
			return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownElement,
				fmt.Sprintf("unknown element %s", st.QName)).WithPath(pathPrefix(p, i+1).String())
		}
		if !def.Kind.IsData() {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownElement,
				fmt.Sprintf("schema node %s is not a data node", st.QName)).WithPath(pathPrefix(p, i+1).String())
		}
		if !def.Config {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagAccessDenied,
				fmt.Sprintf("node %s is config false and cannot be modified", st.QName)).WithPath(pathPrefix(p, i+1).String())
		}
		rs := resolvedStep{def: def, qname: st.QName}
		switch def.Kind {
		case model.SchemaList:
			if st.Value != nil || st.Position > 0 || (len(st.Keys) > 0 && st.Value != nil) {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("list step %s has unsupported value/position predicate", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
			if len(st.Keys) == 0 {
				if i != len(p)-1 {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
						fmt.Sprintf("list %s requires key predicates to address an entry", st.QName)).WithPath(pathPrefix(p, i+1).String())
				}
				rs.isListCollection = true
			} else {
				if len(st.Keys) < len(def.Keys) {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
						fmt.Sprintf("list %s key predicates are incomplete: got %d, want %d", st.QName, len(st.Keys), len(def.Keys))).WithPath(pathPrefix(p, i+1).String())
				}
				if len(st.Keys) > len(def.Keys) {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
						fmt.Sprintf("list %s has too many key predicates: got %d, want %d", st.QName, len(st.Keys), len(def.Keys))).WithPath(pathPrefix(p, i+1).String())
				}
				for j, keyQ := range def.Keys {
					kv := st.Keys[j]
					if kv.QName != keyQ {
						return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
							fmt.Sprintf("list %s key predicate %d is %s, want %s", st.QName, j, kv.QName, keyQ)).WithPath(pathPrefix(p, i+1).String())
					}
					keyDef := s.schemaChild(def, keyQ)
					if keyDef == nil || keyDef.Type == nil {
						return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
							fmt.Sprintf("schema: list %s key %s has no type", def.QName, keyQ)).WithPath(pathPrefix(p, i+1).String())
					}
					if verr := value.Validate(s.schema, keyDef.Type, kv.Value); verr != nil {
						kp := appendPath(pathPrefix(p, i+1), model.PathStep{QName: keyQ})
						return nil, verr.WithPath(kp.String())
					}
				}
				rs.isListEntry = true
				rs.keys = st.Keys
			}
		case model.SchemaLeafList:
			if len(st.Keys) > 0 {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("leaf-list step %s cannot have keys", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
			if st.Value != nil && st.Position > 0 {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("leaf-list step %s has both value and position predicates", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
			if st.Position > 0 && def.OrderedBy != model.OrderedByUser {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("leaf-list %s is not ordered-by user; positional predicate is invalid", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
			if st.Value != nil {
				if def.Type == nil {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
						fmt.Sprintf("schema: leaf-list %s has no type", st.QName)).WithPath(pathPrefix(p, i+1).String())
				}
				if verr := value.Validate(s.schema, def.Type, *st.Value); verr != nil {
					return nil, verr.WithPath(pathPrefix(p, i+1).String())
				}
				rs.value = st.Value
			}
			rs.position = st.Position
			if (rs.value != nil || rs.position > 0) && i != len(p)-1 {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("leaf-list value predicate on %s must be the final path step", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
		default:
			if len(st.Keys) > 0 || st.Value != nil || st.Position > 0 {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("node %s does not accept keys/value/position predicates", st.QName)).WithPath(pathPrefix(p, i+1).String())
			}
		}
		steps[i] = rs
		parent = def
	}
	return steps, nil
}

func validOp(op model.EditOp) bool {
	return op >= model.OpMerge && op <= model.OpRemove
}

func hasExplicitValueOps(n *model.Node) bool {
	if n == nil || n.ValueOps == nil {
		return false
	}
	for _, vop := range n.ValueOps {
		if vop != model.OpNone {
			return true
		}
	}
	return false
}

func newStoredNode(def *model.SchemaNode, kind model.NodeKind) *model.Node {
	n := &model.Node{Kind: kind, QName: def.QName, Def: def}
	if kind == model.NodeContainer || kind == model.NodeListEntry {
		n.Children = make(map[model.QName]*model.Node)
	}
	return n
}

func shallowCloneNode(n *model.Node) *model.Node {
	c := &model.Node{
		Kind:      n.Kind,
		QName:     n.QName,
		Def:       n.Def,
		Value:     n.Value,
		RawFormat: n.RawFormat,
		Raw:       n.Raw, // stored bytes are immutable; replacement swaps the field
	}
	if n.Values != nil {
		c.Values = append([]model.Value(nil), n.Values...)
	}
	if n.Children != nil {
		c.Children = make(map[model.QName]*model.Node, len(n.Children))
		for k, v := range n.Children {
			c.Children[k] = v
		}
	}
	if n.Entries != nil {
		c.Entries = append([]*model.Node(nil), n.Entries...)
	}
	return c
}

type editTxn struct {
	s     *Store
	owned map[*model.Node]struct{}
	root  *model.Node
	path  model.Path
}

func newEditTxn(s *Store, oldRoot *model.Node) *editTxn {
	root := shallowCloneNode(oldRoot)
	return &editTxn{
		s:     s,
		owned: map[*model.Node]struct{}{root: {}},
		root:  root,
	}
}

func (tx *editTxn) pushPath(st model.PathStep) { tx.path = append(tx.path, st) }
func (tx *editTxn) popPath()                   { tx.path = tx.path[:len(tx.path)-1] }

// swapPathKeys replaces the keys on the final path step (the list step) and
// returns the previous keys. List entries are addressed by the same path step
// as the list collection, with key predicates filled in.
func (tx *editTxn) swapPathKeys(keys []model.KeyValue) []model.KeyValue {
	if len(tx.path) == 0 {
		return nil
	}
	i := len(tx.path) - 1
	old := tx.path[i].Keys
	tx.path[i].Keys = keys
	return old
}

func (tx *editTxn) restorePathKeys(old []model.KeyValue) {
	if len(tx.path) > 0 {
		tx.path[len(tx.path)-1].Keys = old
	}
}

func (tx *editTxn) setBasePath(p model.Path) {
	tx.path = p[:len(p):len(p)]
}

func (tx *editTxn) err(tag model.ErrorTag, format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...)).WithPath(tx.path.String())
}

func (tx *editTxn) errAt(p model.Path, tag model.ErrorTag, format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...)).WithPath(p.String())
}

func (tx *editTxn) pathWithLastValue(v model.Value) model.Path {
	p := tx.path.Clone()
	if len(p) > 0 {
		p[len(p)-1].Value = &v
		p[len(p)-1].Position = 0
	}
	return p
}

func (tx *editTxn) wrapValueErr(err *model.Error) *model.Error {
	if err == nil {
		return nil
	}
	return err.WithPath(tx.path.String())
}

func (tx *editTxn) ownNode(n *model.Node) *model.Node {
	if n == nil {
		return nil
	}
	if _, ok := tx.owned[n]; ok {
		return n
	}
	c := shallowCloneNode(n)
	tx.owned[c] = struct{}{}
	return c
}

func (tx *editTxn) attachChild(parent *model.Node, q model.QName, n *model.Node) {
	if parent.Children == nil {
		parent.Children = make(map[model.QName]*model.Node)
	}
	parent.Children[q] = n
	if n != nil {
		tx.owned[n] = struct{}{}
	}
}

func setChild(parent *model.Node, q model.QName, n *model.Node) {
	if parent.Children == nil {
		parent.Children = make(map[model.QName]*model.Node)
	}
	parent.Children[q] = n
}

func (tx *editTxn) ownChild(parent *model.Node, q model.QName) *model.Node {
	ch := parent.Children[q]
	if ch == nil {
		return nil
	}
	oc := tx.ownNode(ch)
	setChild(parent, q, oc)
	return oc
}

func (tx *editTxn) findEntry(list *model.Node, keys []model.KeyValue) *model.Node {
	if list == nil {
		return nil
	}
	for _, e := range list.Entries {
		if entryMatchesKeys(e, keys) {
			return e
		}
	}
	return nil
}

func (tx *editTxn) findEntryIndex(list *model.Node, keys []model.KeyValue) int {
	if list == nil {
		return -1
	}
	for i, e := range list.Entries {
		if entryMatchesKeys(e, keys) {
			return i
		}
	}
	return -1
}

func entryMatchesKeys(e *model.Node, keys []model.KeyValue) bool {
	if e == nil {
		return false
	}
	for _, kv := range keys {
		c := e.Child(kv.QName)
		if c == nil || c.Kind != model.NodeLeaf || c.Value != kv.Value {
			return false
		}
	}
	return true
}

func (tx *editTxn) newPathEntry(def *model.SchemaNode, keys []model.KeyValue) (*model.Node, *model.Error) {
	e := newStoredNode(def, model.NodeListEntry)
	tx.owned[e] = struct{}{}
	for i, keyQ := range def.Keys {
		keyDef := tx.s.schemaChild(def, keyQ)
		if keyDef == nil || i >= len(keys) {
			return nil, tx.err(model.TagOperationFailed, "schema: list %s key %s not found", def.QName, keyQ)
		}
		k := &model.Node{Kind: model.NodeLeaf, QName: keyQ, Def: keyDef, Value: keys[i].Value}
		tx.owned[k] = struct{}{}
		setChild(e, keyQ, k)
	}
	return e, nil
}

func (tx *editTxn) applyEdit(e *model.Edit) *model.Error {
	steps, rerr := tx.s.resolveEditPath(e.Path)
	if rerr != nil {
		return rerr
	}
	targetPath := resolvedTargetPath(steps)
	rootOp := e.Op
	if rootOp == model.OpNone {
		rootOp = model.OpMerge
	}
	if !validOp(rootOp) {
		return tx.errAt(targetPath, model.TagBadElement, "invalid edit operation %s", e.Op)
	}
	if rootOp == model.OpDelete || rootOp == model.OpRemove {
		return tx.applyDeleteToTarget(steps, targetPath, rootOp)
	}
	if e.Node == nil {
		return tx.errAt(targetPath, model.TagBadElement, "edit payload is nil")
	}
	effectiveRoot := rootOp
	if e.Node.Op != model.OpNone {
		if !validOp(e.Node.Op) {
			return tx.errAt(targetPath, model.TagBadElement, "invalid payload operation %s", e.Node.Op)
		}
		effectiveRoot = e.Node.Op
	}

	last := steps[len(steps)-1]
	tx.setBasePath(targetPath)
	var verr *model.Error
	if last.def.Kind == model.SchemaList && last.isListEntry {
		verr = tx.validatePayloadNode(e.Node, last.def, rootOp, true, last.keys)
	} else {
		verr = tx.validatePayloadNode(e.Node, last.def, rootOp, false, nil)
	}
	if verr != nil {
		return verr
	}
	payload := e.Node
	if last.def.Kind == model.SchemaList && last.isListEntry && payload.Kind == model.NodeList {
		entry := payload.Entries[0]
		if entry.Op != model.OpNone {
			effectiveRoot = entry.Op
		}
		payload = entry
	}
	deleteShortcut := effectiveRoot == model.OpDelete || effectiveRoot == model.OpRemove
	if deleteShortcut && last.def.Kind == model.SchemaLeafList && last.value == nil && last.position == 0 && hasExplicitValueOps(payload) {
		// A leaf-list node carrying explicit per-value operations may be
		// combined with a delete/remove node operation; the per-value ops win.
		deleteShortcut = false
	}
	if deleteShortcut {
		return tx.applyDeleteToTarget(steps, targetPath, effectiveRoot)
	}
	parent, found, nerr := tx.navigate(steps, true, targetPath)
	if nerr != nil {
		return nerr
	}
	if !found {
		return tx.errAt(targetPath, model.TagDataMissing, "target %s does not exist", targetPath.String())
	}
	tx.setBasePath(targetPath)
	return tx.applyTarget(parent, steps, payload, rootOp, effectiveRoot)
}

// navigate walks intermediate steps (all but the last). When create is true,
// missing ancestor containers/list entries are created; when false missing
// ancestors report found=false (delete/remove handling). Parent nodes on the
// returned path are owned by the transaction.
func (tx *editTxn) navigate(steps []resolvedStep, create bool, targetPath model.Path) (*model.Node, bool, *model.Error) {
	cur := tx.root
	for i := 0; i < len(steps)-1; i++ {
		rs := steps[i]
		tx.path = targetPath[:i+1]
		switch rs.def.Kind {
		case model.SchemaContainer:
			ch := cur.Children[rs.qname]
			if ch == nil {
				if !create {
					return nil, false, nil
				}
				n := newStoredNode(rs.def, model.NodeContainer)
				tx.attachChild(cur, rs.qname, n)
				cur = n
				continue
			}
			if ch.Kind != model.NodeContainer {
				return nil, false, tx.err(model.TagBadElement, "node %s is not a container", rs.qname)
			}
			cur = tx.ownChild(cur, rs.qname)
		case model.SchemaList:
			if !rs.isListEntry {
				return nil, false, tx.err(model.TagMissingElement, "list %s requires keys to address an entry", rs.qname)
			}
			listNode := cur.Children[rs.qname]
			if listNode != nil && listNode.Kind != model.NodeList {
				return nil, false, tx.err(model.TagBadElement, "node %s is not a list", rs.qname)
			}
			var entry *model.Node
			if listNode != nil {
				entry = tx.findEntry(listNode, rs.keys)
			}
			if entry == nil {
				if !create {
					return nil, false, nil
				}
				var list *model.Node
				if listNode == nil {
					list = newStoredNode(rs.def, model.NodeList)
					tx.attachChild(cur, rs.qname, list)
				} else {
					list = tx.ownChild(cur, rs.qname)
				}
				ne, perr := tx.newPathEntry(rs.def, rs.keys)
				if perr != nil {
					return nil, false, perr
				}
				list.Entries = append(list.Entries, ne)
				cur = ne
				continue
			}
			list := tx.ownChild(cur, rs.qname)
			idx := tx.findEntryIndex(list, rs.keys)
			if idx < 0 {
				return nil, false, tx.err(model.TagBadElement, "list entry disappeared during edit")
			}
			oe := tx.ownNode(list.Entries[idx])
			list.Entries[idx] = oe
			cur = oe
		default:
			return nil, false, tx.err(model.TagUnknownElement, "path traverses non-container node %s", rs.qname)
		}
	}
	return cur, true, nil
}

func (tx *editTxn) applyTarget(parent *model.Node, steps []resolvedStep, payload *model.Node, rootOp, effectiveRoot model.EditOp) *model.Error {
	last := steps[len(steps)-1]
	if last.def.Kind == model.SchemaList && last.isListEntry {
		return tx.applyListEntryTarget(parent, last, payload, effectiveRoot)
	}
	if last.def.Kind == model.SchemaLeafList && (last.value != nil || last.position > 0) {
		return tx.applyLeafListElementTarget(parent, last, payload, effectiveRoot)
	}
	return tx.applyChildPayload(parent, last.def, payload, rootOp)
}

func (tx *editTxn) applyDeleteToTarget(steps []resolvedStep, targetPath model.Path, op model.EditOp) *model.Error {
	parent, found, nerr := tx.navigate(steps, false, targetPath)
	if nerr != nil {
		return nerr
	}
	tx.setBasePath(targetPath)
	if !found {
		if op == model.OpDelete {
			return tx.errAt(targetPath, model.TagDataMissing, "target %s does not exist", targetPath.String())
		}
		return nil
	}
	last := steps[len(steps)-1]
	if last.def.Kind == model.SchemaList && last.isListEntry {
		listNode := parent.Children[last.qname]
		idx := tx.findEntryIndex(listNode, last.keys)
		if listNode == nil || listNode.Kind != model.NodeList || idx < 0 {
			if op == model.OpDelete {
				return tx.errAt(targetPath, model.TagDataMissing, "list entry %s does not exist", targetPath.String())
			}
			return nil
		}
		list := tx.ownChild(parent, last.qname)
		idx = tx.findEntryIndex(list, last.keys)
		list.Entries = append(list.Entries[:idx], list.Entries[idx+1:]...)
		return nil
	}
	if last.def.Kind == model.SchemaLeafList && (last.value != nil || last.position > 0) {
		node := parent.Children[last.qname]
		if node == nil || node.Kind != model.NodeLeafList {
			if op == model.OpDelete {
				return tx.errAt(targetPath, model.TagDataMissing, "leaf-list value %s does not exist", targetPath.String())
			}
			return nil
		}
		idx := -1
		if last.value != nil {
			for i, v := range node.Values {
				if v == *last.value {
					idx = i
					break
				}
			}
		} else if last.position > 0 && int(last.position) <= len(node.Values) {
			idx = int(last.position) - 1
		}
		if idx < 0 {
			if op == model.OpDelete {
				return tx.errAt(targetPath, model.TagDataMissing, "leaf-list value %s does not exist", targetPath.String())
			}
			return nil
		}
		owned := tx.ownChild(parent, last.qname)
		owned.Values = append(owned.Values[:idx], owned.Values[idx+1:]...)
		return nil
	}
	if parent.Children[last.qname] == nil {
		if op == model.OpDelete {
			return tx.errAt(targetPath, model.TagDataMissing, "target %s does not exist", targetPath.String())
		}
		return nil
	}
	delete(parent.Children, last.qname)
	return nil
}

// ---- payload validation ----

func payloadKindFor(def *model.SchemaNode, rootEntry bool) (model.NodeKind, bool) {
	switch def.Kind {
	case model.SchemaContainer:
		return model.NodeContainer, true
	case model.SchemaList:
		if rootEntry {
			return model.NodeListEntry, true
		}
		return model.NodeList, true
	case model.SchemaLeaf:
		return model.NodeLeaf, true
	case model.SchemaLeafList:
		return model.NodeLeafList, true
	case model.SchemaAnyData:
		return model.NodeAnyData, true
	case model.SchemaAnyXML:
		return model.NodeAnyXML, true
	default:
		return 0, false
	}
}

func nodeShapeOK(n *model.Node) bool {
	switch n.Kind {
	case model.NodeContainer, model.NodeListEntry:
		return len(n.Entries) == 0 && len(n.Values) == 0 && len(n.Raw) == 0 && n.ValueOps == nil
	case model.NodeList:
		return len(n.Children) == 0 && len(n.Values) == 0 && len(n.Raw) == 0 && n.ValueOps == nil
	case model.NodeLeaf:
		return len(n.Children) == 0 && len(n.Entries) == 0 && len(n.Values) == 0 && len(n.Raw) == 0 && n.ValueOps == nil
	case model.NodeLeafList:
		return len(n.Children) == 0 && len(n.Entries) == 0 && len(n.Raw) == 0
	case model.NodeAnyData, model.NodeAnyXML:
		return len(n.Children) == 0 && len(n.Entries) == 0 && len(n.Values) == 0 && n.ValueOps == nil
	default:
		return false
	}
}

func anyRawFormatOK(n *model.Node) bool {
	if n.RawFormat == "" {
		return len(n.Raw) == 0
	}
	return n.RawFormat.Valid()
}

func (tx *editTxn) validatePayloadNode(node *model.Node, def *model.SchemaNode, inherited model.EditOp, rootEntry bool, pathKeys []model.KeyValue) *model.Error {
	if node == nil {
		return tx.err(model.TagBadElement, "nil edit payload")
	}
	if def == nil {
		return tx.err(model.TagOperationFailed, "nil schema node in edit payload")
	}
	if !def.Config {
		return tx.err(model.TagAccessDenied, "node %s is config false and cannot be written", def.QName)
	}
	eff := inherited
	if node.Op != model.OpNone {
		if !validOp(node.Op) {
			return tx.err(model.TagBadElement, "invalid payload operation %s", node.Op)
		}
		eff = node.Op
	}
	if !validOp(eff) {
		return tx.err(model.TagBadElement, "invalid effective payload operation %s", eff)
	}
	if node.Def == nil {
		return tx.err(model.TagBadElement, "payload node %s has nil Def", node.QName)
	}
	if node.Def != def {
		return tx.err(model.TagBadElement, "payload node %s Def does not match schema %s", node.QName, def.QName)
	}
	if node.QName != def.QName {
		return tx.err(model.TagBadElement, "payload node %s QName does not match target %s", node.QName, def.QName)
	}
	wantKind, ok := payloadKindFor(def, rootEntry)
	listWrapperForEntry := rootEntry && def.Kind == model.SchemaList && node.Kind == model.NodeList
	if !listWrapperForEntry && (!ok || node.Kind != wantKind) {
		return tx.err(model.TagBadElement, "payload node %s kind %s does not match schema kind %s", node.QName, node.Kind, def.Kind)
	}
	if !nodeShapeOK(node) {
		return tx.err(model.TagBadElement, "payload node %s has invalid shape for kind %s", node.QName, node.Kind)
	}
	if node.Kind == model.NodeLeafList && node.ValueOps != nil {
		if len(node.ValueOps) != len(node.Values) {
			return tx.err(model.TagBadElement, "leaf-list %s ValueOps length %d does not match Values length %d", def.QName, len(node.ValueOps), len(node.Values))
		}
		for _, vop := range node.ValueOps {
			switch vop {
			case model.OpNone:
			case model.OpMerge, model.OpCreate, model.OpDelete, model.OpRemove:
				if eff == model.OpReplace {
					return tx.err(model.TagBadElement, "leaf-list %s replace cannot carry per-value operations", def.QName)
				}
			default:
				return tx.err(model.TagBadElement, "leaf-list %s has illegal per-value operation %s", def.QName, vop)
			}
		}
	}
	switch def.Kind {
	case model.SchemaContainer:
		for _, cd := range tx.s.childrenFor(def) {
			cp := node.Children[cd.QName]
			if cp == nil {
				continue
			}
			tx.pushPath(model.PathStep{QName: cd.QName})
			err := tx.validatePayloadNode(cp, cd, eff, false, nil)
			tx.popPath()
			if err != nil {
				return err
			}
		}
		return tx.checkPayloadUnknownChildren(node, def)
	case model.SchemaList:
		if rootEntry {
			if node.Kind == model.NodeList {
				if len(node.Entries) != 1 {
					return tx.err(model.TagBadElement, "list entry target requires exactly one payload entry, got %d", len(node.Entries))
				}
				ep := node.Entries[0]
				if ep == nil {
					return tx.err(model.TagBadElement, "nil list entry payload in list %s", def.QName)
				}
				return tx.validateEntryPayload(ep, def, eff, pathKeys, true)
			}
			return tx.validateEntryPayload(node, def, eff, pathKeys, true)
		}
		for _, ep := range node.Entries {
			if ep == nil {
				return tx.err(model.TagBadElement, "nil list entry payload in list %s", def.QName)
			}
			if err := tx.validateEntryPayload(ep, def, eff, nil, false); err != nil {
				return err
			}
		}
		return nil
	case model.SchemaLeaf, model.SchemaLeafList:
		return nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		if !anyRawFormatOK(node) {
			return tx.err(model.TagInvalidValue, "anydata/anyxml node %s has invalid raw format %q", def.QName, node.RawFormat)
		}
		return nil
	default:
		return tx.err(model.TagBadElement, "unsupported schema kind %s", def.Kind)
	}
}

func (tx *editTxn) validateEntryPayload(entry *model.Node, def *model.SchemaNode, inherited model.EditOp, fillKeys []model.KeyValue, pathAtEntry bool) *model.Error {
	if entry == nil {
		return tx.err(model.TagBadElement, "nil list entry payload")
	}
	if entry.Kind != model.NodeListEntry || entry.QName != def.QName || entry.Def != def {
		return tx.err(model.TagBadElement, "list entry payload does not match schema %s", def.QName)
	}
	if !nodeShapeOK(entry) {
		return tx.err(model.TagBadElement, "list entry payload %s has invalid shape", def.QName)
	}
	eff := inherited
	if entry.Op != model.OpNone {
		if !validOp(entry.Op) {
			return tx.err(model.TagBadElement, "invalid list entry operation %s", entry.Op)
		}
		eff = entry.Op
	}
	if !validOp(eff) {
		return tx.err(model.TagBadElement, "invalid effective list entry operation %s", eff)
	}

	keys := make([]model.KeyValue, len(def.Keys))
	keyLeaves := make([]*model.Node, len(def.Keys))
	keyDefs := make([]*model.SchemaNode, len(def.Keys))
	for i, keyQ := range def.Keys {
		keyDef := tx.s.schemaChild(def, keyQ)
		if keyDef == nil || keyDef.Type == nil {
			return tx.err(model.TagOperationFailed, "schema: list %s key %s not found", def.QName, keyQ)
		}
		keyDefs[i] = keyDef
		kc := entry.Child(keyQ)
		if kc == nil {
			if fillKeys != nil && i < len(fillKeys) && fillKeys[i].QName == keyQ {
				keys[i] = fillKeys[i]
				continue
			}
			if fillKeys != nil {
				return tx.err(model.TagBadElement, "path key order does not match schema keys for list %s", def.QName)
			}
			return tx.err(model.TagMissingElement, "list entry for %s is missing key %s", def.QName, keyQ)
		}
		if kc.Kind != model.NodeLeaf || kc.QName != keyQ || kc.Def != keyDef {
			return tx.err(model.TagBadElement, "list entry key %s has wrong shape", keyQ)
		}
		keys[i] = model.KeyValue{QName: keyQ, Value: kc.Value}
		keyLeaves[i] = kc
	}

	if !pathAtEntry {
		oldKeys := tx.swapPathKeys(keys)
		defer func() {
			if len(tx.path) > 0 {
				tx.path[len(tx.path)-1].Keys = oldKeys
			}
		}()
	}
	for i, keyQ := range def.Keys {
		tx.pushPath(model.PathStep{QName: keyQ})
		if kl := keyLeaves[i]; kl != nil {
			if verr := value.Validate(tx.s.schema, keyDefs[i].Type, kl.Value); verr != nil {
				e := tx.wrapValueErr(verr)
				tx.popPath()
				return e
			}
			if fillKeys != nil && keys[i].Value != fillKeys[i].Value {
				e := tx.err(model.TagInvalidValue, "list key %s value %q does not match path key %q", keyQ, keys[i].Value.Str, fillKeys[i].Value.Str)
				tx.popPath()
				return e
			}
		} else if fillKeys != nil && keys[i].Value != fillKeys[i].Value {
			e := tx.err(model.TagInvalidValue, "list key %s does not match path key", keyQ)
			tx.popPath()
			return e
		}
		tx.popPath()
	}

	for _, cd := range tx.s.childrenFor(def) {
		cp := entry.Children[cd.QName]
		if cp == nil {
			continue
		}
		tx.pushPath(model.PathStep{QName: cd.QName})
		err := tx.validatePayloadNode(cp, cd, eff, false, nil)
		tx.popPath()
		if err != nil {
			return err
		}
	}
	return tx.checkPayloadUnknownChildren(entry, def)
}

func (tx *editTxn) checkPayloadUnknownChildren(node *model.Node, def *model.SchemaNode) *model.Error {
	var unknown []model.QName
	for q, ch := range node.Children {
		if ch == nil {
			tx.pushPath(model.PathStep{QName: q})
			err := tx.err(model.TagBadElement, "nil child payload node %s under %s", q, def.QName)
			tx.popPath()
			return err
		}
		if tx.s.schemaChild(def, q) == nil {
			unknown = append(unknown, q)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sortQNames(unknown)
	q := unknown[0]
	tx.pushPath(model.PathStep{QName: q})
	var err *model.Error
	if q.Module != "" && tx.s.hasChildWithOtherModule(def, q) {
		err = tx.err(model.TagUnknownNamespace, "unknown namespace/module %q for child of %s", q.Module, def.QName)
	} else {
		err = tx.err(model.TagUnknownElement, "unknown child element %s", q)
	}
	tx.popPath()
	return err
}

// ---- payload application ----

func leafFromPayload(def *model.SchemaNode, payload *model.Node) *model.Node {
	return &model.Node{Kind: model.NodeLeaf, QName: def.QName, Def: def, Value: payload.Value}
}

func anyFromPayload(def *model.SchemaNode, payload *model.Node, kind model.NodeKind) *model.Node {
	var raw []byte
	if payload.Raw != nil {
		raw = append([]byte(nil), payload.Raw...)
	}
	return &model.Node{Kind: kind, QName: def.QName, Def: def, Raw: raw, RawFormat: payload.RawFormat}
}

func (tx *editTxn) applyContainerPayload(container *model.Node, def *model.SchemaNode, payload *model.Node, inherited model.EditOp) *model.Error {
	for _, cd := range tx.s.childrenFor(def) {
		cp := payload.Children[cd.QName]
		if cp == nil {
			continue
		}
		tx.pushPath(model.PathStep{QName: cd.QName})
		err := tx.applyChildPayload(container, cd, cp, inherited)
		tx.popPath()
		if err != nil {
			return err
		}
	}
	return nil
}

func (tx *editTxn) applyChildPayload(parent *model.Node, def *model.SchemaNode, payload *model.Node, inherited model.EditOp) *model.Error {
	eff := inherited
	if payload.Op != model.OpNone {
		eff = payload.Op
	}
	if !validOp(eff) {
		return tx.err(model.TagBadElement, "invalid effective payload operation %s", eff)
	}
	q := def.QName
	switch def.Kind {
	case model.SchemaContainer:
		existing := parent.Children[q]
		switch eff {
		case model.OpDelete, model.OpRemove:
			if existing == nil {
				if eff == model.OpDelete {
					return tx.err(model.TagDataMissing, "target %s does not exist", q)
				}
				return nil
			}
			delete(parent.Children, q)
			return nil
		case model.OpCreate:
			if existing != nil {
				return tx.err(model.TagDataExists, "target %s already exists", q)
			}
			n := newStoredNode(def, model.NodeContainer)
			tx.attachChild(parent, q, n)
			return tx.applyContainerPayload(n, def, payload, eff)
		case model.OpReplace:
			n := newStoredNode(def, model.NodeContainer)
			tx.attachChild(parent, q, n)
			return tx.applyContainerPayload(n, def, payload, eff)
		case model.OpMerge:
			var n *model.Node
			if existing == nil {
				n = newStoredNode(def, model.NodeContainer)
				tx.attachChild(parent, q, n)
			} else {
				if existing.Kind != model.NodeContainer {
					return tx.err(model.TagBadElement, "node %s is not a container", q)
				}
				n = tx.ownChild(parent, q)
			}
			return tx.applyContainerPayload(n, def, payload, eff)
		}
		return tx.err(model.TagBadElement, "unsupported operation %s", eff)
	case model.SchemaList:
		return tx.applyListChild(parent, def, payload, eff)
	case model.SchemaLeaf:
		existing := parent.Children[q]
		switch eff {
		case model.OpDelete, model.OpRemove:
			if existing == nil {
				if eff == model.OpDelete {
					return tx.err(model.TagDataMissing, "target %s does not exist", q)
				}
				return nil
			}
			delete(parent.Children, q)
			return nil
		case model.OpCreate:
			if existing != nil {
				return tx.err(model.TagDataExists, "target %s already exists", q)
			}
			tx.attachChild(parent, q, leafFromPayload(def, payload))
			return nil
		case model.OpMerge, model.OpReplace:
			tx.attachChild(parent, q, leafFromPayload(def, payload))
			return nil
		}
		return tx.err(model.TagBadElement, "unsupported operation %s", eff)
	case model.SchemaLeafList:
		return tx.applyLeafListChild(parent, def, payload, eff)
	case model.SchemaAnyData, model.SchemaAnyXML:
		kind := model.NodeAnyData
		if def.Kind == model.SchemaAnyXML {
			kind = model.NodeAnyXML
		}
		existing := parent.Children[q]
		switch eff {
		case model.OpDelete, model.OpRemove:
			if existing == nil {
				if eff == model.OpDelete {
					return tx.err(model.TagDataMissing, "target %s does not exist", q)
				}
				return nil
			}
			delete(parent.Children, q)
			return nil
		case model.OpCreate:
			if existing != nil {
				return tx.err(model.TagDataExists, "target %s already exists", q)
			}
			tx.attachChild(parent, q, anyFromPayload(def, payload, kind))
			return nil
		case model.OpMerge, model.OpReplace:
			tx.attachChild(parent, q, anyFromPayload(def, payload, kind))
			return nil
		}
		return tx.err(model.TagBadElement, "unsupported operation %s", eff)
	default:
		return tx.err(model.TagOperationFailed, "unsupported schema kind %s at %s", def.Kind, q)
	}
}

func (tx *editTxn) ensureOwnedList(parent *model.Node, def *model.SchemaNode, existing *model.Node) (*model.Node, *model.Error) {
	if existing == nil {
		n := newStoredNode(def, model.NodeList)
		tx.attachChild(parent, def.QName, n)
		return n, nil
	}
	if existing.Kind != model.NodeList {
		return nil, tx.err(model.TagBadElement, "node %s is not a list", def.QName)
	}
	return tx.ownChild(parent, def.QName), nil
}

func (tx *editTxn) applyListChild(parent *model.Node, def *model.SchemaNode, payload *model.Node, eff model.EditOp) *model.Error {
	q := def.QName
	existing := parent.Children[q]
	if existing != nil && existing.Kind != model.NodeList {
		return tx.err(model.TagBadElement, "node %s is not a list", q)
	}
	switch eff {
	case model.OpDelete, model.OpRemove:
		if existing == nil {
			if eff == model.OpDelete {
				return tx.err(model.TagDataMissing, "target %s does not exist", q)
			}
			return nil
		}
		delete(parent.Children, q)
		return nil
	case model.OpReplace:
		fresh := newStoredNode(def, model.NodeList)
		tx.attachChild(parent, q, fresh)
		return tx.applyListEntries(fresh, def, payload, model.OpReplace)
	case model.OpCreate:
		if len(payload.Entries) == 0 {
			if existing != nil {
				return tx.err(model.TagDataExists, "list %s already exists", q)
			}
			fresh := newStoredNode(def, model.NodeList)
			tx.attachChild(parent, q, fresh)
			return nil
		}
		list, lerr := tx.ensureOwnedList(parent, def, existing)
		if lerr != nil {
			return lerr
		}
		return tx.applyListEntries(list, def, payload, model.OpCreate)
	case model.OpMerge:
		if len(payload.Entries) == 0 {
			return nil
		}
		list, lerr := tx.ensureOwnedList(parent, def, existing)
		if lerr != nil {
			return lerr
		}
		return tx.applyListEntries(list, def, payload, model.OpMerge)
	default:
		return tx.err(model.TagBadElement, "unsupported operation %s", eff)
	}
}

func keySignature(vals []model.Value) string {
	if len(vals) == 1 {
		buf := make([]byte, 0, 1+len(vals[0].Str))
		buf = append(buf, byte(vals[0].Kind))
		buf = append(buf, vals[0].Str...)
		return string(buf)
	}
	var b []byte
	for _, v := range vals {
		b = append(b, byte(v.Kind))
		b = append(b, itoa(uint64(len(v.Str)))...)
		b = append(b, ':')
		b = append(b, v.Str...)
	}
	return string(b)
}

func (tx *editTxn) payloadEntryKeys(ep *model.Node, def *model.SchemaNode) ([]model.KeyValue, []model.Value, *model.Error) {
	keys := make([]model.KeyValue, len(def.Keys))
	vals := make([]model.Value, len(def.Keys))
	for i, keyQ := range def.Keys {
		c := ep.Child(keyQ)
		if c == nil || c.Kind != model.NodeLeaf {
			return nil, nil, tx.err(model.TagMissingElement, "list entry for %s is missing key %s", def.QName, keyQ)
		}
		keys[i] = model.KeyValue{QName: keyQ, Value: c.Value}
		vals[i] = c.Value
	}
	return keys, vals, nil
}

func (tx *editTxn) applyListEntries(list *model.Node, def *model.SchemaNode, payload *model.Node, inherited model.EditOp) *model.Error {
	seen := make(map[string]struct{}, len(payload.Entries))
	for _, ep := range payload.Entries {
		if ep == nil {
			return tx.err(model.TagBadElement, "nil list entry payload in list %s", def.QName)
		}
		keys, keyVals, kerr := tx.payloadEntryKeys(ep, def)
		if kerr != nil {
			return kerr
		}
		oldKeys := tx.swapPathKeys(keys)
		sig := keySignature(keyVals)
		if _, dup := seen[sig]; dup {
			err := tx.err(model.TagDataExists, "duplicate key in list %s payload", def.QName)
			tx.restorePathKeys(oldKeys)
			return err
		}
		seen[sig] = struct{}{}
		entryEff := inherited
		if ep.Op != model.OpNone {
			entryEff = ep.Op
		}
		if !validOp(entryEff) {
			err := tx.err(model.TagBadElement, "invalid list entry operation %s", ep.Op)
			tx.restorePathKeys(oldKeys)
			return err
		}
		idx := tx.findEntryIndex(list, keys)
		err := tx.applyEntry(list, def, idx, ep, entryEff, nil)
		tx.restorePathKeys(oldKeys)
		if err != nil {
			return err
		}
	}
	return nil
}

func (tx *editTxn) fillMissingKeys(entry *model.Node, def *model.SchemaNode, keys []model.KeyValue) *model.Error {
	for i, keyQ := range def.Keys {
		if entry.Children[keyQ] != nil {
			continue
		}
		if i >= len(keys) {
			return tx.err(model.TagBadElement, "missing path key for list %s", def.QName)
		}
		keyDef := tx.s.schemaChild(def, keyQ)
		if keyDef == nil {
			return tx.err(model.TagOperationFailed, "schema: list %s key %s not found", def.QName, keyQ)
		}
		k := &model.Node{Kind: model.NodeLeaf, QName: keyQ, Def: keyDef, Value: keys[i].Value}
		tx.owned[k] = struct{}{}
		setChild(entry, keyQ, k)
	}
	return nil
}

func (tx *editTxn) buildEntry(def *model.SchemaNode, ep *model.Node, inherited model.EditOp, fillKeys []model.KeyValue) (*model.Node, *model.Error) {
	e := newStoredNode(def, model.NodeListEntry)
	tx.owned[e] = struct{}{}
	if err := tx.applyContainerPayload(e, def, ep, inherited); err != nil {
		return nil, err
	}
	if fillKeys != nil {
		if err := tx.fillMissingKeys(e, def, fillKeys); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// applyEntry applies an entry operation at the current path (which addresses
// the entry) within an owned list node.
func (tx *editTxn) applyEntry(list *model.Node, def *model.SchemaNode, idx int, ep *model.Node, eff model.EditOp, fillKeys []model.KeyValue) *model.Error {
	existing := idx >= 0
	switch eff {
	case model.OpDelete, model.OpRemove:
		if !existing {
			if eff == model.OpDelete {
				return tx.err(model.TagDataMissing, "list entry does not exist")
			}
			return nil
		}
		list.Entries = append(list.Entries[:idx], list.Entries[idx+1:]...)
		return nil
	case model.OpCreate:
		if existing {
			return tx.err(model.TagDataExists, "list entry already exists")
		}
		e, berr := tx.buildEntry(def, ep, eff, fillKeys)
		if berr != nil {
			return berr
		}
		list.Entries = append(list.Entries, e)
		return nil
	case model.OpReplace:
		e, berr := tx.buildEntry(def, ep, eff, fillKeys)
		if berr != nil {
			return berr
		}
		if existing {
			list.Entries[idx] = e
		} else {
			list.Entries = append(list.Entries, e)
		}
		return nil
	case model.OpMerge:
		if existing {
			oe := tx.ownNode(list.Entries[idx])
			list.Entries[idx] = oe
			if err := tx.applyContainerPayload(oe, def, ep, eff); err != nil {
				return err
			}
			if fillKeys != nil {
				if err := tx.fillMissingKeys(oe, def, fillKeys); err != nil {
					return err
				}
			}
			return nil
		}
		e, berr := tx.buildEntry(def, ep, eff, fillKeys)
		if berr != nil {
			return berr
		}
		list.Entries = append(list.Entries, e)
		return nil
	default:
		return tx.err(model.TagBadElement, "unsupported operation %s", eff)
	}
}

func (tx *editTxn) applyListEntryTarget(parent *model.Node, last resolvedStep, payload *model.Node, eff model.EditOp) *model.Error {
	def := last.def
	q := last.qname
	listNode := parent.Children[q]
	if listNode != nil && listNode.Kind != model.NodeList {
		return tx.err(model.TagBadElement, "node %s is not a list", q)
	}
	if eff == model.OpCreate && listNode != nil && tx.findEntryIndex(listNode, last.keys) >= 0 {
		return tx.err(model.TagDataExists, "list entry already exists")
	}
	var list *model.Node
	if listNode == nil {
		list = newStoredNode(def, model.NodeList)
		tx.attachChild(parent, q, list)
	} else {
		list = tx.ownChild(parent, q)
	}
	idx := tx.findEntryIndex(list, last.keys)
	return tx.applyEntry(list, def, idx, payload, eff, last.keys)
}

func valuesContain(vals []model.Value, v model.Value) bool {
	for _, x := range vals {
		if x == v {
			return true
		}
	}
	return false
}

func newLeafListNode(def *model.SchemaNode, vals []model.Value) *model.Node {
	n := &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def}
	if vals != nil {
		n.Values = append([]model.Value(nil), vals...)
	}
	return n
}

func dedupValues(dst, add []model.Value) []model.Value {
	for _, v := range add {
		if !valuesContain(dst, v) {
			dst = append(dst, v)
		}
	}
	return dst
}

func (tx *editTxn) applyLeafListChild(parent *model.Node, def *model.SchemaNode, payload *model.Node, eff model.EditOp) *model.Error {
	q := def.QName
	existing := parent.Children[q]
	if existing != nil && existing.Kind != model.NodeLeafList {
		return tx.err(model.TagBadElement, "node %s is not a leaf-list", q)
	}
	hasExplicit := false
	if payload.ValueOps != nil {
		for _, vop := range payload.ValueOps {
			if vop != model.OpNone {
				hasExplicit = true
				break
			}
		}
	}
	if !hasExplicit {
		switch eff {
		case model.OpDelete, model.OpRemove:
			if existing == nil {
				if eff == model.OpDelete {
					return tx.err(model.TagDataMissing, "target %s does not exist", q)
				}
				return nil
			}
			delete(parent.Children, q)
			return nil
		case model.OpCreate:
			if len(payload.Values) == 0 {
				if existing != nil {
					return tx.err(model.TagDataExists, "leaf-list %s already exists", q)
				}
				tx.attachChild(parent, q, newLeafListNode(def, nil))
				return nil
			}
			seen := make(map[model.Value]struct{}, len(payload.Values)+4)
			if existing != nil {
				for _, v := range existing.Values {
					seen[v] = struct{}{}
				}
			}
			for _, v := range payload.Values {
				if _, ok := seen[v]; ok {
					return tx.errAt(tx.pathWithLastValue(v), model.TagDataExists, "leaf-list value %q already exists", v.Str)
				}
				seen[v] = struct{}{}
			}
			if existing == nil {
				tx.attachChild(parent, q, newLeafListNode(def, payload.Values))
			} else {
				n := tx.ownChild(parent, q)
				n.Values = append(n.Values, payload.Values...)
			}
			return nil
		case model.OpMerge:
			if len(payload.Values) == 0 {
				return nil
			}
			if existing == nil {
				tx.attachChild(parent, q, newLeafListNode(def, dedupValues(nil, payload.Values)))
			} else {
				n := tx.ownChild(parent, q)
				n.Values = dedupValues(n.Values, payload.Values)
			}
			return nil
		case model.OpReplace:
			tx.attachChild(parent, q, newLeafListNode(def, payload.Values))
			return nil
		default:
			return tx.err(model.TagBadElement, "unsupported operation %s", eff)
		}
	}

	// Per-value operations: ValueOps has at least one explicit entry.
	for i, v := range payload.Values {
		vop := payload.ValueOp(i, eff)
		switch vop {
		case model.OpMerge:
			if existing == nil {
				n := newLeafListNode(def, []model.Value{v})
				tx.attachChild(parent, q, n)
				tx.owned[n] = struct{}{}
				existing = n
				continue
			}
			if !valuesContain(existing.Values, v) {
				n := tx.ownChild(parent, q)
				n.Values = append(n.Values, v)
				existing = n
			}
		case model.OpCreate:
			if existing != nil && valuesContain(existing.Values, v) {
				return tx.errAt(tx.pathWithLastValue(v), model.TagDataExists, "leaf-list value %q already exists", v.Str)
			}
			if existing == nil {
				n := newLeafListNode(def, []model.Value{v})
				tx.attachChild(parent, q, n)
				existing = n
			} else {
				n := tx.ownChild(parent, q)
				n.Values = append(n.Values, v)
				existing = n
			}
		case model.OpDelete, model.OpRemove:
			if existing == nil || !valuesContain(existing.Values, v) {
				if vop == model.OpDelete {
					return tx.errAt(tx.pathWithLastValue(v), model.TagDataMissing, "leaf-list value %q does not exist", v.Str)
				}
				continue
			}
			n := tx.ownChild(parent, q)
			for j, x := range n.Values {
				if x == v {
					n.Values = append(n.Values[:j], n.Values[j+1:]...)
					break
				}
			}
			existing = n
		default:
			return tx.errAt(tx.pathWithLastValue(v), model.TagBadElement, "unsupported leaf-list value operation %s", vop)
		}
	}
	return nil
}

func (tx *editTxn) applyLeafListElementTarget(parent *model.Node, last resolvedStep, payload *model.Node, eff model.EditOp) *model.Error {
	def := last.def
	q := last.qname
	existing := parent.Children[q]
	if existing != nil && existing.Kind != model.NodeLeafList {
		return tx.err(model.TagBadElement, "node %s is not a leaf-list", q)
	}
	if eff == model.OpDelete || eff == model.OpRemove {
		// handled by applyDeleteToTarget; this is a safety fallback.
		return tx.err(model.TagOperationFailed, "delete operation should be handled by delete path")
	}
	if len(payload.Values) != 1 {
		return tx.err(model.TagInvalidValue, "leaf-list value/position target requires exactly one payload value, got %d", len(payload.Values))
	}
	v := payload.Values[0]
	if last.value != nil {
		if v != *last.value {
			return tx.err(model.TagInvalidValue, "payload value %q does not match path value %q", v.Str, last.value.Str)
		}
		switch eff {
		case model.OpCreate:
			if existing != nil && valuesContain(existing.Values, v) {
				return tx.err(model.TagDataExists, "leaf-list value %q already exists", v.Str)
			}
			if existing == nil {
				tx.attachChild(parent, q, newLeafListNode(def, []model.Value{v}))
			} else {
				n := tx.ownChild(parent, q)
				n.Values = append(n.Values, v)
			}
			return nil
		case model.OpMerge, model.OpReplace:
			if existing == nil {
				tx.attachChild(parent, q, newLeafListNode(def, []model.Value{v}))
			} else if !valuesContain(existing.Values, v) {
				n := tx.ownChild(parent, q)
				n.Values = append(n.Values, v)
			}
			return nil
		default:
			return tx.err(model.TagBadElement, "unsupported operation %s", eff)
		}
	}
	// Position predicate (ordered-by user leaf-list).
	if existing == nil || last.position == 0 || int(last.position) > len(existing.Values) {
		return tx.err(model.TagDataMissing, "leaf-list position %d is out of range", last.position)
	}
	if eff == model.OpCreate {
		return tx.err(model.TagDataExists, "leaf-list value at position %d already exists", last.position)
	}
	n := tx.ownChild(parent, q)
	n.Values[int(last.position)-1] = v
	return nil
}
