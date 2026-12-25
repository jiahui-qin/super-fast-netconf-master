package datastore

import (
	"bytes"
	"strings"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// changeSubscription is a buffered data-change event consumer. Path filtering
// matches events on a subscribed subtree (and ancestor changes affecting it).
type changeSubscription struct {
	store *Store
	ch    chan model.Event
	path  model.Path // nil => all data-change events
}

var _ api.Subscription = (*changeSubscription)(nil)

func (c *changeSubscription) Events() <-chan model.Event { return c.ch }

func (c *changeSubscription) Close() {
	if c == nil || c.store == nil {
		return
	}
	s := c.store
	s.subMu.Lock()
	if _, ok := s.subs[c]; ok {
		delete(s.subs, c)
		close(c.ch)
	}
	s.subMu.Unlock()
}

// Subscribe returns a subscription to all data-change events published by
// this store. buf <= 0 selects DefaultSubscriberBuffer.
func (s *Store) Subscribe(buf int) api.Subscription {
	return s.addSubscription(nil, buf)
}

// SubscribePath returns a subscription to data-change events whose path
// intersects path (events at path, under path, or at an ancestor of path).
func (s *Store) SubscribePath(path model.Path, buf int) api.Subscription {
	return s.addSubscription(path.Clone(), buf)
}

func (s *Store) addSubscription(path model.Path, buf int) api.Subscription {
	if buf <= 0 {
		buf = DefaultSubscriberBuffer
	}
	sub := &changeSubscription{store: s, ch: make(chan model.Event, buf), path: path}
	s.subMu.Lock()
	s.subs[sub] = struct{}{}
	s.subMu.Unlock()
	return sub
}

// publishChanges computes the diff between two immutable snapshots, then
// delivers events to store subscriptions and the external Notifier without
// blocking. It is called without writeMu held; slow consumers only lose
// events for themselves.
func (s *Store) publishChanges(ds model.Datastore, old, new *model.Tree) {
	if old == new {
		return
	}
	events := diffTrees(old, new, ds, time.Now())
	for _, ev := range events {
		s.dispatchSubs(ev)
		if s.events != nil {
			s.events.Publish(ev)
		}
	}
}

func (s *Store) dispatchSubs(ev model.Event) {
	s.subMu.RLock()
	for sub := range s.subs {
		if !pathAffects(sub.path, ev.Path) {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			// Drop for this slow subscriber; never block the write path.
		}
	}
	s.subMu.RUnlock()
}

func pathAffects(sub, ev model.Path) bool {
	if len(sub) == 0 {
		return true
	}
	n := len(sub)
	if len(ev) < n {
		n = len(ev)
	}
	for i := 0; i < n; i++ {
		if !stepCompatible(sub[i], ev[i]) {
			return false
		}
	}
	return true
}

func stepCompatible(a, b model.PathStep) bool {
	if a.QName != b.QName {
		return false
	}
	if len(a.Keys) > 0 && len(b.Keys) > 0 && !keysEqual(a.Keys, b.Keys) {
		return false
	}
	if a.Value != nil && b.Value != nil && *a.Value != *b.Value {
		return false
	}
	if a.Position != 0 && b.Position != 0 && a.Position != b.Position {
		return false
	}
	return true
}

func keysEqual(a, b []model.KeyValue) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func appendPath(p model.Path, st model.PathStep) model.Path {
	out := make(model.Path, len(p)+1)
	copy(out, p)
	out[len(p)] = st
	return out
}

// listEntryPath replaces the final list step with a keyed entry step so list
// entries are addressed by the same path step as the list collection.
func listEntryPath(p model.Path, def *model.SchemaNode, keys []model.KeyValue) model.Path {
	if len(p) == 0 {
		return appendPath(p, model.PathStep{QName: def.QName, Keys: keys})
	}
	out := make(model.Path, len(p))
	copy(out, p)
	out[len(out)-1] = model.PathStep{QName: def.QName, Keys: keys}
	return out
}

func diffTrees(oldT, newT *model.Tree, ds model.Datastore, ts time.Time) []model.Event {
	var oldRoot, newRoot *model.Node
	if oldT != nil {
		oldRoot = oldT.Root
	}
	if newT != nil {
		newRoot = newT.Root
	}
	if oldRoot == newRoot {
		return nil
	}
	var out []model.Event
	diffContainer(oldRoot, newRoot, nil, ds, ts, &out)
	return out
}

func emit(out *[]model.Event, ds model.Datastore, ts time.Time, op model.ChangeOp, p model.Path, oldN, newN *model.Node) {
	*out = append(*out, model.Event{
		Kind:      model.EventDataChange,
		Time:      ts,
		Datastore: ds,
		Op:        op,
		Path:      p,
		Old:       oldN,
		New:       newN,
	})
}

func diffNode(oldN, newN *model.Node, p model.Path, ds model.Datastore, ts time.Time, out *[]model.Event) {
	if oldN == newN {
		return
	}
	if oldN == nil {
		if newN != nil {
			emit(out, ds, ts, model.ChangeCreated, p, nil, newN)
		}
		return
	}
	if newN == nil {
		emit(out, ds, ts, model.ChangeDeleted, p, oldN, nil)
		return
	}
	if oldN.Kind != newN.Kind {
		emit(out, ds, ts, model.ChangeDeleted, p, oldN, nil)
		emit(out, ds, ts, model.ChangeCreated, p, nil, newN)
		return
	}
	switch oldN.Kind {
	case model.NodeContainer, model.NodeListEntry:
		diffContainer(oldN, newN, p, ds, ts, out)
	case model.NodeLeaf:
		if oldN.Value != newN.Value || oldN.QName != newN.QName {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
	case model.NodeLeafList:
		if !valuesEqual(oldN.Values, newN.Values) {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
	case model.NodeAnyData, model.NodeAnyXML:
		if oldN.RawFormat != newN.RawFormat || !bytes.Equal(oldN.Raw, newN.Raw) {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
	case model.NodeList:
		diffList(oldN, newN, p, ds, ts, out)
	}
}

func diffContainer(oldN, newN *model.Node, p model.Path, ds model.Datastore, ts time.Time, out *[]model.Event) {
	if oldN == newN {
		return
	}
	if oldN == nil {
		emit(out, ds, ts, model.ChangeCreated, p, nil, newN)
		return
	}
	if newN == nil {
		emit(out, ds, ts, model.ChangeDeleted, p, oldN, nil)
		return
	}
	var keys []model.QName
	seen := make(map[model.QName]bool)
	for q := range oldN.Children {
		seen[q] = true
		keys = append(keys, q)
	}
	for q := range newN.Children {
		if !seen[q] {
			seen[q] = true
			keys = append(keys, q)
		}
	}
	sortQNames(keys)
	for _, q := range keys {
		oldC := oldN.Children[q]
		newC := newN.Children[q]
		if oldC == newC {
			continue
		}
		diffNode(oldC, newC, appendPath(p, model.PathStep{QName: q}), ds, ts, out)
	}
}

func valuesEqual(a, b []model.Value) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func diffList(oldN, newN *model.Node, p model.Path, ds model.Datastore, ts time.Time, out *[]model.Event) {
	if oldN == newN {
		return
	}
	def := oldN.Def
	if def == nil {
		def = newN.Def
	}
	if def == nil || len(def.Keys) == 0 {
		// Keyless lists cannot be addressed per entry; report a list change.
		if !entriesIdentical(oldN.Entries, newN.Entries) {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
		return
	}
	if len(def.Keys) == 1 {
		diffListSingleKey(oldN, newN, def.Keys[0], def, p, ds, ts, out)
		return
	}
	diffListMultiKey(oldN, newN, def, p, ds, ts, out)
}

func entryKeyVal(e *model.Node, q model.QName) (model.Value, bool) {
	c := e.Child(q)
	if c == nil || c.Kind != model.NodeLeaf {
		return model.Value{}, false
	}
	return c.Value, true
}

func entryKeys(e *model.Node, def *model.SchemaNode) ([]model.KeyValue, bool) {
	keys := make([]model.KeyValue, len(def.Keys))
	for i, q := range def.Keys {
		c := e.Child(q)
		if c == nil || c.Kind != model.NodeLeaf {
			return nil, false
		}
		keys[i] = model.KeyValue{QName: q, Value: c.Value}
	}
	return keys, true
}

func diffListSingleKey(oldN, newN *model.Node, keyQ model.QName, def *model.SchemaNode, p model.Path, ds model.Datastore, ts time.Time, out *[]model.Event) {
	// Fast path: same keys at the same indices (the common in-place edit case).
	if len(oldN.Entries) == len(newN.Entries) {
		ordered := true
		for i := range oldN.Entries {
			ov, ok1 := entryKeyVal(oldN.Entries[i], keyQ)
			nv, ok2 := entryKeyVal(newN.Entries[i], keyQ)
			if !ok1 || !ok2 || ov != nv {
				ordered = false
				break
			}
		}
		if ordered {
			for i := range oldN.Entries {
				oldE, newE := oldN.Entries[i], newN.Entries[i]
				if oldE == newE {
					continue
				}
				v, _ := entryKeyVal(newE, keyQ)
				ep := listEntryPath(p, def, []model.KeyValue{{QName: keyQ, Value: v}})
				diffNode(oldE, newE, ep, ds, ts, out)
			}
			return
		}
	}
	oldBy := make(map[model.Value]*model.Node, len(oldN.Entries))
	for _, e := range oldN.Entries {
		if v, ok := entryKeyVal(e, keyQ); ok {
			oldBy[v] = e
		}
	}
	for _, e := range newN.Entries {
		v, ok := entryKeyVal(e, keyQ)
		if !ok {
			continue
		}
		oldE := oldBy[v]
		if oldE == nil {
			ep := listEntryPath(p, def, []model.KeyValue{{QName: keyQ, Value: v}})
			emit(out, ds, ts, model.ChangeCreated, ep, nil, e)
			continue
		}
		delete(oldBy, v)
		if oldE == e {
			continue
		}
		ep := listEntryPath(p, def, []model.KeyValue{{QName: keyQ, Value: v}})
		diffNode(oldE, e, ep, ds, ts, out)
	}
	for _, e := range oldN.Entries {
		v, ok := entryKeyVal(e, keyQ)
		if !ok {
			continue
		}
		if _, gone := oldBy[v]; gone {
			ep := listEntryPath(p, def, []model.KeyValue{{QName: keyQ, Value: v}})
			emit(out, ds, ts, model.ChangeDeleted, ep, e, nil)
		}
	}
	// Same key set but different order.
	if len(oldN.Entries) == len(newN.Entries) && len(oldBy) == 0 {
		reordered := false
		for i := range oldN.Entries {
			ov, ok1 := entryKeyVal(oldN.Entries[i], keyQ)
			nv, ok2 := entryKeyVal(newN.Entries[i], keyQ)
			if ok1 && ok2 && ov == nv {
				continue
			}
			reordered = true
			break
		}
		if reordered {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
	}
}

func entrySig(e *model.Node, def *model.SchemaNode) (string, bool) {
	var b strings.Builder
	for _, q := range def.Keys {
		c := e.Child(q)
		if c == nil || c.Kind != model.NodeLeaf {
			return "", false
		}
		b.WriteByte(byte(c.Value.Kind))
		digits := itoa(uint64(len(c.Value.Str)))
		b.WriteString(digits)
		b.WriteByte(':')
		b.WriteString(c.Value.Str)
	}
	return b.String(), true
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func diffListMultiKey(oldN, newN *model.Node, def *model.SchemaNode, p model.Path, ds model.Datastore, ts time.Time, out *[]model.Event) {
	// Fast path: same key signatures at the same indices.
	if len(oldN.Entries) == len(newN.Entries) {
		ordered := true
		for i := range oldN.Entries {
			os, ok1 := entrySig(oldN.Entries[i], def)
			ns, ok2 := entrySig(newN.Entries[i], def)
			if !ok1 || !ok2 || os != ns {
				ordered = false
				break
			}
		}
		if ordered {
			for i := range oldN.Entries {
				oldE, newE := oldN.Entries[i], newN.Entries[i]
				if oldE == newE {
					continue
				}
				keys, _ := entryKeys(newE, def)
				ep := listEntryPath(p, def, keys)
				diffNode(oldE, newE, ep, ds, ts, out)
			}
			return
		}
	}
	oldBy := make(map[string]*model.Node, len(oldN.Entries))
	for _, e := range oldN.Entries {
		if sig, ok := entrySig(e, def); ok {
			oldBy[sig] = e
		}
	}
	for _, e := range newN.Entries {
		sig, ok := entrySig(e, def)
		if !ok {
			continue
		}
		oldE := oldBy[sig]
		if oldE == nil {
			keys, _ := entryKeys(e, def)
			ep := listEntryPath(p, def, keys)
			emit(out, ds, ts, model.ChangeCreated, ep, nil, e)
			continue
		}
		delete(oldBy, sig)
		if oldE == e {
			continue
		}
		keys, _ := entryKeys(e, def)
		ep := listEntryPath(p, def, keys)
		diffNode(oldE, e, ep, ds, ts, out)
	}
	for _, e := range oldN.Entries {
		sig, ok := entrySig(e, def)
		if !ok {
			continue
		}
		if _, gone := oldBy[sig]; gone {
			keys, _ := entryKeys(e, def)
			ep := listEntryPath(p, def, keys)
			emit(out, ds, ts, model.ChangeDeleted, ep, e, nil)
		}
	}
	if len(oldN.Entries) == len(newN.Entries) && len(oldBy) == 0 {
		reordered := false
		for i := range oldN.Entries {
			os, ok1 := entrySig(oldN.Entries[i], def)
			ns, ok2 := entrySig(newN.Entries[i], def)
			if ok1 && ok2 && os == ns {
				continue
			}
			reordered = true
			break
		}
		if reordered {
			emit(out, ds, ts, model.ChangeModified, p, oldN, newN)
		}
	}
}

func entriesIdentical(a, b []*model.Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			if a[i] == nil || b[i] == nil {
				return false
			}
			if !nodeDeepEqual(a[i], b[i]) {
				return false
			}
		}
	}
	return true
}

// nodeDeepEqual is only used for keyless lists in diff; it compares shapes and
// values without allocating.
func nodeDeepEqual(a, b *model.Node) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.Kind != b.Kind || a.QName != b.QName || a.Value != b.Value {
		return false
	}
	if !valuesEqual(a.Values, b.Values) || a.RawFormat != b.RawFormat || !bytes.Equal(a.Raw, b.Raw) {
		return false
	}
	if len(a.Children) != len(b.Children) {
		return false
	}
	for q, ac := range a.Children {
		if !nodeDeepEqual(ac, b.Children[q]) {
			return false
		}
	}
	if len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		if !nodeDeepEqual(a.Entries[i], b.Entries[i]) {
			return false
		}
	}
	return true
}
