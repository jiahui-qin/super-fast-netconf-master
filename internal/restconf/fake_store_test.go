package restconf

import (
	"context"
	"fmt"
	"sync"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// fakeStore is an in-memory api.DataStore test double with copy-on-write
// snapshots, atomic edits and session locks. It implements the subset of the
// datastore contract needed by RESTCONF tests (merge/replace/create/delete/
// remove for containers, lists, leaves and leaf-lists) and delegates scalar
// validation to internal/value.
type fakeStore struct {
	mu     sync.Mutex
	schema *model.Schema
	trees  map[model.Datastore]*model.Tree
	locks  map[model.Datastore]model.SessionID
}

var _ api.DataStore = (*fakeStore)(nil)

func newFakeStore(schema *model.Schema) *fakeStore {
	s := &fakeStore{
		schema: schema,
		trees:  make(map[model.Datastore]*model.Tree),
		locks:  make(map[model.Datastore]model.SessionID),
	}
	for _, ds := range []model.Datastore{model.Running, model.Candidate, model.Startup} {
		s.trees[ds] = model.NewTree()
	}
	return s
}

func (s *fakeStore) Snapshot(ds model.Datastore) (*model.Tree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.trees[ds]
	if t == nil {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "unknown datastore")
	}
	return t, nil
}

func (s *fakeStore) checkLocked(session model.SessionID, ds model.Datastore) *model.Error {
	if session == model.SystemSession {
		return nil
	}
	if owner, ok := s.locks[ds]; ok && owner != session {
		return model.NewError(model.ErrorTypeApplication, model.TagLockDenied,
			fmt.Sprintf("datastore %s is locked by session %s", ds, owner)).
			WithInfo(model.InfoSessionID, string(owner))
	}
	return nil
}

func (s *fakeStore) Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts api.EditOptions) error {
	if ctx != nil && ctx.Err() != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, ctx.Err().Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ds.Valid() {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "invalid datastore")
	}
	if err := s.checkLocked(session, ds); err != nil {
		return err
	}
	cur := s.trees[ds]
	if cur == nil || cur.Root == nil {
		cur = model.NewTree()
	}
	work := &model.Tree{Root: cur.Root.Clone()}
	for _, e := range edits {
		if err := s.applyEdit(work.Root, e); err != nil {
			return err
		}
	}
	if opts.TestOnly {
		return nil
	}
	s.trees[ds] = work
	return nil
}

func (s *fakeStore) Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error {
	if ctx != nil && ctx.Err() != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, ctx.Err().Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ds.Valid() {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "invalid datastore")
	}
	if err := s.checkLocked(session, ds); err != nil {
		return err
	}
	if tree == nil || tree.Root == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "nil configuration tree")
	}
	for q, ch := range tree.Root.Children {
		def := s.schema.DataIndex[q]
		if def == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+q.String())
		}
		if err := s.validatePayload(ch, def); err != nil {
			return err
		}
	}
	clone := tree.Clone()
	cleanTree(clone.Root)
	s.trees[ds] = clone
	return nil
}

func (s *fakeStore) Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ds.Valid() {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "invalid datastore")
	}
	if err := s.checkLocked(session, ds); err != nil {
		return err
	}
	switch ds {
	case model.Running:
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "cannot clear running")
	case model.Candidate:
		run := s.trees[model.Running]
		if run == nil {
			s.trees[ds] = model.NewTree()
		} else {
			s.trees[ds] = run.Clone()
		}
	case model.Startup:
		s.trees[ds] = model.NewTree()
	}
	return nil
}

func (s *fakeStore) CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !src.Valid() || !dst.Valid() {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "invalid datastore")
	}
	if src == dst {
		return nil
	}
	if err := s.checkLocked(session, dst); err != nil {
		return err
	}
	st := s.trees[src]
	if st == nil {
		s.trees[dst] = model.NewTree()
	} else {
		s.trees[dst] = st.Clone()
	}
	return nil
}

func (s *fakeStore) Commit(ctx context.Context, session model.SessionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLocked(session, model.Running); err != nil {
		return err
	}
	if err := s.checkLocked(session, model.Candidate); err != nil {
		return err
	}
	cand := s.trees[model.Candidate]
	if cand == nil {
		cand = model.NewTree()
	}
	s.trees[model.Running] = cand.Clone()
	return nil
}

func (s *fakeStore) DiscardChanges(ctx context.Context, session model.SessionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLocked(session, model.Candidate); err != nil {
		return err
	}
	run := s.trees[model.Running]
	if run == nil {
		s.trees[model.Candidate] = model.NewTree()
	} else {
		s.trees[model.Candidate] = run.Clone()
	}
	return nil
}

func (s *fakeStore) Validate(ctx context.Context, ds model.Datastore) error {
	s.mu.Lock()
	t := s.trees[ds]
	s.mu.Unlock()
	if t == nil || t.Root == nil {
		return nil
	}
	for q, ch := range t.Root.Children {
		def := s.schema.DataIndex[q]
		if def == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+q.String())
		}
		if err := s.validatePayload(ch, def); err != nil {
			return err
		}
	}
	return nil
}

func (s *fakeStore) Lock(session model.SessionID, ds model.Datastore) error {
	if session == model.SystemSession {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "cannot lock with system session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ds.Valid() {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "invalid datastore")
	}
	if owner, ok := s.locks[ds]; ok && owner != session {
		return model.NewError(model.ErrorTypeApplication, model.TagLockDenied,
			fmt.Sprintf("datastore %s is locked by session %s", ds, owner)).
			WithInfo(model.InfoSessionID, string(owner))
	}
	s.locks[ds] = session
	return nil
}

func (s *fakeStore) Unlock(session model.SessionID, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner, ok := s.locks[ds]; ok && owner == session && session != model.SystemSession {
		delete(s.locks, ds)
		return nil
	}
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "lock not owned")
}

func (s *fakeStore) ReleaseSession(session model.SessionID) {
	if session == model.SystemSession {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for ds, owner := range s.locks {
		if owner == session {
			delete(s.locks, ds)
		}
	}
}

// --- edit application ---

func schemaChildOf(schema *model.Schema, parent *model.SchemaNode, q model.QName) *model.SchemaNode {
	if parent == nil {
		return schema.DataIndex[q]
	}
	return parent.Child(q)
}

func (s *fakeStore) applyEdit(root *model.Node, e model.Edit) *model.Error {
	if e.Path.IsZero() {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "empty edit path")
	}
	op := e.Op
	if op == model.OpNone {
		op = model.OpMerge
	}
	defs := make([]*model.SchemaNode, len(e.Path))
	var pd *model.SchemaNode
	for i, st := range e.Path {
		d := schemaChildOf(s.schema, pd, st.QName)
		if d == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+st.QName.String())
		}
		if !d.Config {
			return model.NewError(model.ErrorTypeApplication, model.TagAccessDenied,
				fmt.Sprintf("%s is config false", d.QName))
		}
		defs[i] = d
		pd = d
	}
	createAnc := op != model.OpDelete && op != model.OpRemove
	parent := root
	for i := 0; i < len(e.Path)-1; i++ {
		st := e.Path[i]
		d := defs[i]
		if d.Kind == model.SchemaList {
			if len(st.Keys) == 0 {
				return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "list step requires keys")
			}
			ln := parent.Child(d.QName)
			if ln == nil {
				if !createAnc {
					if op == model.OpRemove {
						return nil
					}
					return errStoreMissing(d.QName)
				}
				ln = &model.Node{Kind: model.NodeList, QName: d.QName, Def: d}
				if parent.Children == nil {
					parent.Children = make(map[model.QName]*model.Node)
				}
				parent.Children[d.QName] = ln
			}
			if ln.Kind != model.NodeList {
				return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected list node")
			}
			ent := ln.Entry(st.Keys)
			if ent == nil {
				if !createAnc {
					if op == model.OpRemove {
						return nil
					}
					return errStoreMissing(d.QName)
				}
				ent = newEntryWithKeys(d, st.Keys)
				ln.Entries = append(ln.Entries, ent)
			}
			parent = ent
		} else {
			ch := parent.Child(d.QName)
			if ch == nil {
				if !createAnc {
					if op == model.OpRemove {
						return nil
					}
					return errStoreMissing(d.QName)
				}
				ch = &model.Node{Kind: model.NodeContainer, QName: d.QName, Def: d,
					Children: make(map[model.QName]*model.Node)}
				if parent.Children == nil {
					parent.Children = make(map[model.QName]*model.Node)
				}
				parent.Children[d.QName] = ch
			}
			parent = ch
		}
	}
	lastSt := e.Path[len(e.Path)-1]
	lastDef := defs[len(defs)-1]
	switch lastDef.Kind {
	case model.SchemaLeafList:
		return s.applyLeafList(parent, lastDef, lastSt, e.Node, op)
	case model.SchemaList:
		if len(lastSt.Keys) > 0 {
			return s.applyListEntry(parent, lastDef, lastSt, e.Node, op)
		}
		return s.applyListCollection(parent, lastDef, e.Node, op)
	case model.SchemaContainer, model.SchemaLeaf, model.SchemaAnyData, model.SchemaAnyXML:
		return s.applySingle(parent, lastDef, e.Node, op)
	default:
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "unsupported edit target")
	}
}

func errStoreMissing(q model.QName) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagDataMissing, "data node "+q.String()+" does not exist")
}

func kindMatches(def *model.SchemaNode, k model.NodeKind) bool {
	switch def.Kind {
	case model.SchemaContainer:
		return k == model.NodeContainer
	case model.SchemaList:
		return k == model.NodeList || k == model.NodeListEntry
	case model.SchemaLeaf:
		return k == model.NodeLeaf
	case model.SchemaLeafList:
		return k == model.NodeLeafList
	case model.SchemaAnyData:
		return k == model.NodeAnyData
	case model.SchemaAnyXML:
		return k == model.NodeAnyXML
	}
	return false
}

func (s *fakeStore) validatePayload(n *model.Node, def *model.SchemaNode) *model.Error {
	if def == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown payload element")
	}
	if !def.Config {
		return model.NewError(model.ErrorTypeApplication, model.TagAccessDenied,
			fmt.Sprintf("%s is config false", def.QName))
	}
	if n == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "nil payload node")
	}
	if n.Def == nil || n.Def != def || n.QName != def.QName {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("payload node %s does not match schema %s", n.QName, def.QName))
	}
	if !kindMatches(def, n.Kind) {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement,
			fmt.Sprintf("payload node %s has wrong kind %s", n.QName, n.Kind))
	}
	switch def.Kind {
	case model.SchemaContainer:
		return s.validateChildren(n.Children, def)
	case model.SchemaList:
		if n.Kind == model.NodeList {
			for _, ent := range n.Entries {
				if ent == nil || ent.Kind != model.NodeListEntry || ent.Def != def || ent.QName != def.QName {
					return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "invalid list entry payload")
				}
				if err := s.validateChildren(ent.Children, def); err != nil {
					return err
				}
			}
		} else {
			return s.validateChildren(n.Children, def)
		}
	case model.SchemaLeaf:
		if err := value.Validate(s.schema, def.Type, n.Value); err != nil {
			return err
		}
	case model.SchemaLeafList:
		for _, v := range n.Values {
			if err := value.Validate(s.schema, def.Type, v); err != nil {
				return err
			}
		}
	case model.SchemaAnyData, model.SchemaAnyXML:
	}
	return nil
}

func (s *fakeStore) validateChildren(children map[model.QName]*model.Node, def *model.SchemaNode) *model.Error {
	for k, ch := range children {
		if ch == nil || ch.QName != k {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "invalid child payload")
		}
		cd := def.Child(k)
		if cd == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+k.String())
		}
		if err := s.validatePayload(ch, cd); err != nil {
			return err
		}
	}
	return nil
}

func cleanTree(root *model.Node) {
	if root == nil {
		return
	}
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		if n == nil {
			return
		}
		n.Op = model.OpNone
		n.ValueOps = nil
		for _, ch := range n.Children {
			walk(ch)
		}
		for _, e := range n.Entries {
			walk(e)
		}
	}
	walk(root)
}

func cleanClone(n *model.Node) *model.Node {
	c := n.Clone()
	cleanTree(c)
	return c
}

func newEntryWithKeys(def *model.SchemaNode, keys []model.KeyValue) *model.Node {
	ent := &model.Node{
		Kind:     model.NodeListEntry,
		QName:    def.QName,
		Def:      def,
		Children: make(map[model.QName]*model.Node, len(keys)),
	}
	for _, kv := range keys {
		kd := def.Child(kv.QName)
		if kd == nil {
			continue
		}
		ent.Children[kd.QName] = &model.Node{Kind: model.NodeLeaf, QName: kd.QName, Def: kd, Value: kv.Value}
	}
	return ent
}

func nodeContainsValue(n *model.Node, v model.Value) bool {
	if n == nil || n.Kind != model.NodeLeafList {
		return false
	}
	for _, x := range n.Values {
		if x == v {
			return true
		}
	}
	return false
}

func extractEntryKeys(ent *model.Node, def *model.SchemaNode) ([]model.KeyValue, *model.Error) {
	keys := make([]model.KeyValue, 0, len(def.Keys))
	for _, kq := range def.Keys {
		c := ent.Child(kq)
		if c == nil || c.Kind != model.NodeLeaf {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
				fmt.Sprintf("list entry is missing key leaf %s", kq))
		}
		keys = append(keys, model.KeyValue{QName: kq, Value: c.Value})
	}
	return keys, nil
}

func (s *fakeStore) applySingle(parent *model.Node, def *model.SchemaNode, payload *model.Node, op model.EditOp) *model.Error {
	target := parent.Child(def.QName)
	switch op {
	case model.OpCreate:
		if target != nil {
			return model.NewError(model.ErrorTypeApplication, model.TagDataExists, "resource already exists")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if parent.Children == nil {
			parent.Children = make(map[model.QName]*model.Node)
		}
		parent.Children[def.QName] = cleanClone(payload)
		return nil
	case model.OpReplace:
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if parent.Children == nil {
			parent.Children = make(map[model.QName]*model.Node)
		}
		parent.Children[def.QName] = cleanClone(payload)
		return nil
	case model.OpMerge:
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if target == nil {
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = cleanClone(payload)
			return nil
		}
		return s.mergeNode(target, payload, def)
	case model.OpDelete:
		if target == nil {
			return errStoreMissing(def.QName)
		}
		delete(parent.Children, def.QName)
		return nil
	case model.OpRemove:
		if target != nil {
			delete(parent.Children, def.QName)
		}
		return nil
	}
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "unsupported edit operation")
}

func (s *fakeStore) mergeNode(dst, src *model.Node, def *model.SchemaNode) *model.Error {
	switch def.Kind {
	case model.SchemaContainer:
		if dst.Kind != model.NodeContainer {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected container")
		}
		return s.mergeChildren(dst, src, def)
	case model.SchemaLeaf:
		if dst.Kind != model.NodeLeaf {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected leaf")
		}
		dst.Value = src.Value
		return nil
	case model.SchemaAnyData, model.SchemaAnyXML:
		dst.Raw = append([]byte(nil), src.Raw...)
		dst.RawFormat = src.RawFormat
		return nil
	case model.SchemaLeafList:
		if dst.Kind != model.NodeLeafList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected leaf-list")
		}
		for _, v := range src.Values {
			if !nodeContainsValue(dst, v) {
				dst.Values = append(dst.Values, v)
			}
		}
		return nil
	case model.SchemaList:
		if dst.Kind != model.NodeList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected list")
		}
		return s.mergeListCollection(dst, src, def)
	}
	return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "unsupported merge target")
}

func (s *fakeStore) mergeChildren(dst, src *model.Node, def *model.SchemaNode) *model.Error {
	for k, sc := range src.Children {
		cd := def.Child(k)
		if cd == nil {
			return model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown element "+k.String())
		}
		if err := s.validatePayload(sc, cd); err != nil {
			return err
		}
		dc := dst.Child(k)
		if dc == nil {
			if dst.Children == nil {
				dst.Children = make(map[model.QName]*model.Node)
			}
			dst.Children[k] = cleanClone(sc)
			continue
		}
		switch cd.Kind {
		case model.SchemaContainer:
			if err := s.mergeChildren(dc, sc, cd); err != nil {
				return err
			}
		case model.SchemaLeaf:
			if dc.Kind != model.NodeLeaf {
				return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected leaf")
			}
			dc.Value = sc.Value
		case model.SchemaLeafList:
			if dc.Kind != model.NodeLeafList {
				return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected leaf-list")
			}
			for _, v := range sc.Values {
				if !nodeContainsValue(dc, v) {
					dc.Values = append(dc.Values, v)
				}
			}
		case model.SchemaList:
			if dc.Kind != model.NodeList {
				return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected list")
			}
			if err := s.mergeListCollection(dc, sc, cd); err != nil {
				return err
			}
		case model.SchemaAnyData, model.SchemaAnyXML:
			dc.Raw = append([]byte(nil), sc.Raw...)
			dc.RawFormat = sc.RawFormat
		default:
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "unsupported merge child")
		}
	}
	return nil
}

func (s *fakeStore) mergeListCollection(dst *model.Node, src *model.Node, def *model.SchemaNode) *model.Error {
	if dst.Kind != model.NodeList || src.Kind != model.NodeList {
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "expected list")
	}
	for _, se := range src.Entries {
		if se == nil || se.Kind != model.NodeListEntry || se.Def != def {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "invalid list entry payload")
		}
		if err := s.validateChildren(se.Children, def); err != nil {
			return err
		}
		keys, kerr := extractEntryKeys(se, def)
		if kerr != nil {
			return kerr
		}
		if ex := dst.Entry(keys); ex != nil {
			if err := s.mergeEntry(ex, se, def); err != nil {
				return err
			}
		} else {
			dst.Entries = append(dst.Entries, cleanClone(se))
		}
	}
	return nil
}

func (s *fakeStore) mergeEntry(dst, src *model.Node, def *model.SchemaNode) *model.Error {
	for _, kq := range def.Keys {
		sc := src.Child(kq)
		if sc == nil {
			continue
		}
		dc := dst.Child(kq)
		if dc == nil || dc.Value != sc.Value {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("key %s does not match existing entry", kq))
		}
	}
	return s.mergeChildren(dst, src, def)
}

func (s *fakeStore) applyListEntry(parent *model.Node, def *model.SchemaNode, st model.PathStep, payload *model.Node, op model.EditOp) *model.Error {
	ln := parent.Child(def.QName)
	var target *model.Node
	if ln != nil && ln.Kind == model.NodeList {
		target = ln.Entry(st.Keys)
	}
	switch op {
	case model.OpCreate, model.OpReplace, model.OpMerge:
		if payload == nil || payload.Kind != model.NodeListEntry {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "list entry payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		for _, kv := range st.Keys {
			if c := payload.Child(kv.QName); c != nil && c.Value != kv.Value {
				return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("key %s value does not match path", kv.QName))
			}
		}
		if op == model.OpCreate && target != nil {
			return model.NewError(model.ErrorTypeApplication, model.TagDataExists, "list entry already exists")
		}
		if ln == nil {
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			ln = &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
			parent.Children[def.QName] = ln
		}
		switch op {
		case model.OpCreate:
			ent := cleanClone(payload)
			fillEntryKeys(ent, def, st.Keys)
			ln.Entries = append(ln.Entries, ent)
		case model.OpReplace:
			ent := cleanClone(payload)
			fillEntryKeys(ent, def, st.Keys)
			replaced := false
			for i, ex := range ln.Entries {
				if entriesKeysEqual(ex, st.Keys) {
					ln.Entries[i] = ent
					replaced = true
					break
				}
			}
			if !replaced {
				ln.Entries = append(ln.Entries, ent)
			}
		case model.OpMerge:
			if target == nil {
				ent := newEntryWithKeys(def, st.Keys)
				if err := s.mergeEntry(ent, payload, def); err != nil {
					return err
				}
				ln.Entries = append(ln.Entries, ent)
			} else {
				if err := s.mergeEntry(target, payload, def); err != nil {
					return err
				}
			}
		}
		return nil
	case model.OpDelete:
		if target == nil {
			return errStoreMissing(def.QName)
		}
		removeEntry(ln, st.Keys)
		return nil
	case model.OpRemove:
		if target != nil {
			removeEntry(ln, st.Keys)
		}
		return nil
	}
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "unsupported edit operation")
}

func fillEntryKeys(ent *model.Node, def *model.SchemaNode, keys []model.KeyValue) {
	if ent.Children == nil {
		ent.Children = make(map[model.QName]*model.Node)
	}
	for _, kv := range keys {
		if ent.Child(kv.QName) != nil {
			continue
		}
		kd := def.Child(kv.QName)
		if kd == nil {
			continue
		}
		ent.Children[kd.QName] = &model.Node{Kind: model.NodeLeaf, QName: kd.QName, Def: kd, Value: kv.Value}
	}
}

func entriesKeysEqual(ent *model.Node, keys []model.KeyValue) bool {
	for _, kv := range keys {
		c := ent.Child(kv.QName)
		if c == nil || c.Kind != model.NodeLeaf || c.Value != kv.Value {
			return false
		}
	}
	return true
}

func removeEntry(ln *model.Node, keys []model.KeyValue) {
	for i, e := range ln.Entries {
		if entriesKeysEqual(e, keys) {
			ln.Entries = append(ln.Entries[:i], ln.Entries[i+1:]...)
			return
		}
	}
}

func (s *fakeStore) applyListCollection(parent *model.Node, def *model.SchemaNode, payload *model.Node, op model.EditOp) *model.Error {
	ln := parent.Child(def.QName)
	switch op {
	case model.OpCreate:
		if payload == nil || payload.Kind != model.NodeList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if ln != nil && ln.Kind == model.NodeList {
			for _, se := range payload.Entries {
				keys, kerr := extractEntryKeys(se, def)
				if kerr != nil {
					return kerr
				}
				if ln.Entry(keys) != nil {
					return model.NewError(model.ErrorTypeApplication, model.TagDataExists, "list entry already exists")
				}
			}
		} else {
			ln = &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = ln
		}
		for _, se := range payload.Entries {
			ln.Entries = append(ln.Entries, cleanClone(se))
		}
		return nil
	case model.OpReplace:
		if payload == nil || payload.Kind != model.NodeList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if ln == nil || ln.Kind != model.NodeList {
			ln = &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = ln
		}
		entries := make([]*model.Node, 0, len(payload.Entries))
		for _, se := range payload.Entries {
			if _, kerr := extractEntryKeys(se, def); kerr != nil {
				return kerr
			}
			entries = append(entries, cleanClone(se))
		}
		ln.Entries = entries
		return nil
	case model.OpMerge:
		if payload == nil || payload.Kind != model.NodeList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if ln == nil || ln.Kind != model.NodeList {
			ln = &model.Node{Kind: model.NodeList, QName: def.QName, Def: def}
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = ln
		}
		return s.mergeListCollection(ln, payload, def)
	case model.OpDelete:
		if ln == nil {
			return errStoreMissing(def.QName)
		}
		delete(parent.Children, def.QName)
		return nil
	case model.OpRemove:
		if ln != nil {
			delete(parent.Children, def.QName)
		}
		return nil
	}
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "unsupported edit operation")
}

func (s *fakeStore) applyLeafList(parent *model.Node, def *model.SchemaNode, st model.PathStep, payload *model.Node, op model.EditOp) *model.Error {
	ll := parent.Child(def.QName)
	if st.Value != nil {
		v := *st.Value
		switch op {
		case model.OpCreate:
			if ll != nil && nodeContainsValue(ll, v) {
				return model.NewError(model.ErrorTypeApplication, model.TagDataExists, "leaf-list value already exists")
			}
			if ll == nil {
				ll = &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def, Values: []model.Value{v}}
				if parent.Children == nil {
					parent.Children = make(map[model.QName]*model.Node)
				}
				parent.Children[def.QName] = ll
				return nil
			}
			ll.Values = append(ll.Values, v)
			return nil
		case model.OpMerge:
			if ll == nil {
				ll = &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def, Values: []model.Value{v}}
				if parent.Children == nil {
					parent.Children = make(map[model.QName]*model.Node)
				}
				parent.Children[def.QName] = ll
				return nil
			}
			if !nodeContainsValue(ll, v) {
				ll.Values = append(ll.Values, v)
			}
			return nil
		case model.OpReplace:
			if ll == nil {
				ll = &model.Node{Kind: model.NodeLeafList, QName: def.QName, Def: def, Values: []model.Value{v}}
				if parent.Children == nil {
					parent.Children = make(map[model.QName]*model.Node)
				}
				parent.Children[def.QName] = ll
			} else {
				ll.Values = []model.Value{v}
			}
			return nil
		case model.OpDelete:
			if ll == nil || !nodeContainsValue(ll, v) {
				return errStoreMissing(def.QName)
			}
			removeLeafListValue(parent, def, ll, v)
			return nil
		case model.OpRemove:
			if ll != nil && nodeContainsValue(ll, v) {
				removeLeafListValue(parent, def, ll, v)
			}
			return nil
		}
		return nil
	}
	switch op {
	case model.OpCreate:
		if ll != nil {
			return model.NewError(model.ErrorTypeApplication, model.TagDataExists, "leaf-list already exists")
		}
		if payload == nil || payload.Kind != model.NodeLeafList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "leaf-list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if parent.Children == nil {
			parent.Children = make(map[model.QName]*model.Node)
		}
		parent.Children[def.QName] = cleanClone(payload)
		return nil
	case model.OpReplace:
		if payload == nil || payload.Kind != model.NodeLeafList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "leaf-list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if parent.Children == nil {
			parent.Children = make(map[model.QName]*model.Node)
		}
		parent.Children[def.QName] = cleanClone(payload)
		return nil
	case model.OpMerge:
		if payload == nil || payload.Kind != model.NodeLeafList {
			return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "leaf-list payload required")
		}
		if err := s.validatePayload(payload, def); err != nil {
			return err
		}
		if ll == nil {
			if parent.Children == nil {
				parent.Children = make(map[model.QName]*model.Node)
			}
			parent.Children[def.QName] = cleanClone(payload)
			return nil
		}
		for _, v := range payload.Values {
			if !nodeContainsValue(ll, v) {
				ll.Values = append(ll.Values, v)
			}
		}
		return nil
	case model.OpDelete:
		if ll == nil {
			return errStoreMissing(def.QName)
		}
		delete(parent.Children, def.QName)
		return nil
	case model.OpRemove:
		if ll != nil {
			delete(parent.Children, def.QName)
		}
		return nil
	}
	return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "unsupported edit operation")
}

func removeLeafListValue(parent *model.Node, def *model.SchemaNode, ll *model.Node, v model.Value) {
	for i, x := range ll.Values {
		if x == v {
			ll.Values = append(ll.Values[:i], ll.Values[i+1:]...)
			break
		}
	}
	if len(ll.Values) == 0 {
		delete(parent.Children, def.QName)
	}
}
