// Package datastore implements the in-memory transactional datastore engine
// for the running, candidate and startup configuration datastores:
// snapshot reads, atomic edits, commit/discard, copy/clear, validation,
// session-scoped locks and non-blocking change subscriptions. It implements
// api.DataStore.
//
// Each datastore publishes an immutable *model.Tree with an atomic pointer, so
// Snapshot is lock-free and always consistent. Writes are serialised by one
// engine mutex, copy only the paths they modify (copy-on-write), validate the
// resulting tree and publish atomically; a failure leaves every datastore
// untouched.
package datastore

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// DefaultSubscriberBuffer is the default event buffer for subscriptions.
const DefaultSubscriberBuffer = 256

// Store is the in-memory datastore engine.
type Store struct {
	schema *model.Schema
	events api.Notifier

	writeMu sync.Mutex
	trees   [3]atomic.Pointer[model.Tree]
	empty   *model.Tree
	locks   map[model.Datastore]model.SessionID

	idx      *schemaIndex
	leafrefs sync.Map // *model.Type -> leafrefCached

	subMu sync.RWMutex
	subs  map[*changeSubscription]struct{}
}

// New returns a Store over schema. events may be nil; when non-nil, the store
// publishes model.EventDataChange after committed writes. Change events are
// also delivered to subscriptions created with Subscribe/SubscribePath.
func New(schema *model.Schema, events api.Notifier) *Store {
	empty := model.NewTree()
	empty.Root.MarkImmutable()
	s := &Store{
		schema: schema,
		events: events,
		empty:  empty,
		locks:  make(map[model.Datastore]model.SessionID),
		idx:    newSchemaIndex(schema),
		subs:   make(map[*changeSubscription]struct{}),
	}
	for i := range s.trees {
		s.trees[i].Store(s.empty)
	}
	return s
}

var _ api.DataStore = (*Store)(nil)

func (s *Store) treePtr(ds model.Datastore) (*atomic.Pointer[model.Tree], error) {
	switch ds {
	case model.Running:
		return &s.trees[0], nil
	case model.Candidate:
		return &s.trees[1], nil
	case model.Startup:
		return &s.trees[2], nil
	default:
		return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("unknown datastore %q", string(ds)))
	}
}

// Snapshot returns an immutable snapshot of ds. The returned tree must not be
// modified by callers and remains valid after later writes.
func (s *Store) Snapshot(ds model.Datastore) (*model.Tree, error) {
	ptr, err := s.treePtr(ds)
	if err != nil {
		return nil, err
	}
	return ptr.Load(), nil
}

// Edit applies edits atomically to ds.
func (s *Store) Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts api.EditOptions) error {
	ptr, err := s.treePtr(ds)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, ds); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	if len(edits) == 0 {
		s.writeMu.Unlock()
		return nil
	}
	old := ptr.Load()
	tx := newEditTxn(s, old.Root)
	for i := range edits {
		if aerr := tx.applyEdit(&edits[i]); aerr != nil {
			s.writeMu.Unlock()
			return aerr
		}
	}
	if verr := s.validateRoot(tx.root); verr != nil {
		s.writeMu.Unlock()
		return verr
	}
	if opts.TestOnly {
		s.writeMu.Unlock()
		return nil
	}
	newTree := &model.Tree{Root: tx.root}
	tx.root.MarkImmutable()
	ptr.Store(newTree)
	s.writeMu.Unlock()
	s.publishChanges(ds, old, newTree)
	return nil
}

// Replace replaces the entire content of ds with tree.
func (s *Store) Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error {
	ptr, err := s.treePtr(ds)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, ds); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	if tree == nil || tree.Root == nil {
		s.writeMu.Unlock()
		return model.NewError(model.ErrorTypeApplication, model.TagBadElement, "replace: nil tree")
	}
	copied := copyConfigNode(tree.Root)
	if verr := s.validateRoot(copied); verr != nil {
		s.writeMu.Unlock()
		return verr
	}
	copied.MarkImmutable()
	old := ptr.Load()
	newTree := &model.Tree{Root: copied}
	ptr.Store(newTree)
	s.writeMu.Unlock()
	if old != newTree {
		s.publishChanges(ds, old, newTree)
	}
	return nil
}

// copyConfigNode deep-copies an input tree, clearing edit metadata (Op and
// ValueOps). The caller's tree is never modified.
func copyConfigNode(n *model.Node) *model.Node {
	if n == nil {
		return nil
	}
	c := &model.Node{
		Kind:      n.Kind,
		QName:     n.QName,
		Def:       n.Def,
		Value:     n.Value,
		RawFormat: n.RawFormat,
	}
	if n.Values != nil {
		c.Values = append([]model.Value(nil), n.Values...)
	}
	if n.Raw != nil {
		c.Raw = append([]byte(nil), n.Raw...)
	}
	if n.Children != nil {
		c.Children = make(map[model.QName]*model.Node, len(n.Children))
		for k, v := range n.Children {
			c.Children[k] = copyConfigNode(v)
		}
	}
	if n.Entries != nil {
		c.Entries = make([]*model.Node, len(n.Entries))
		for i, e := range n.Entries {
			c.Entries[i] = copyConfigNode(e)
		}
	}
	return c
}

// Clear empties ds. Running is rejected; Candidate resets to the current
// Running content; Startup becomes empty.
func (s *Store) Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error {
	ptr, err := s.treePtr(ds)
	if err != nil {
		return err
	}
	if ds == model.Running {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
			"running datastore cannot be cleared")
	}
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, ds); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	old := ptr.Load()
	var newTree *model.Tree
	if ds == model.Candidate {
		newTree = s.trees[0].Load()
	} else {
		newTree = s.empty
	}
	ptr.Store(newTree)
	s.writeMu.Unlock()
	if old != newTree {
		s.publishChanges(ds, old, newTree)
	}
	return nil
}

// CopyConfig atomically copies src into dst. The source snapshot is shared
// (immutable); only dst's lock is checked.
func (s *Store) CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error {
	srcPtr, err := s.treePtr(src)
	if err != nil {
		return err
	}
	dstPtr, err := s.treePtr(dst)
	if err != nil {
		return err
	}
	if src == dst {
		return nil
	}
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, dst); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	newTree := srcPtr.Load()
	if verr := s.validateRoot(newTree.Root); verr != nil {
		s.writeMu.Unlock()
		return verr
	}
	old := dstPtr.Load()
	dstPtr.Store(newTree)
	s.writeMu.Unlock()
	if old != newTree {
		s.publishChanges(dst, old, newTree)
	}
	return nil
}

// Commit validates Candidate and atomically publishes it as Running. Both
// running (destination) and candidate (source) locks are checked.
func (s *Store) Commit(ctx context.Context, session model.SessionID) error {
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, model.Running); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	if lerr := s.checkLocked(session, model.Candidate); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	cand := s.trees[1].Load()
	if verr := s.validateRoot(cand.Root); verr != nil {
		s.writeMu.Unlock()
		return verr
	}
	oldRun := s.trees[0].Load()
	s.trees[0].Store(cand)
	s.writeMu.Unlock()
	if oldRun != cand {
		s.publishChanges(model.Running, oldRun, cand)
	}
	return nil
}

// DiscardChanges resets Candidate to the current Running content.
func (s *Store) DiscardChanges(ctx context.Context, session model.SessionID) error {
	s.writeMu.Lock()
	if lerr := s.checkLocked(session, model.Candidate); lerr != nil {
		s.writeMu.Unlock()
		return lerr
	}
	oldCand := s.trees[1].Load()
	run := s.trees[0].Load()
	s.trees[1].Store(run)
	s.writeMu.Unlock()
	if oldCand != run {
		s.publishChanges(model.Candidate, oldCand, run)
	}
	return nil
}

// Validate checks the current content of ds against the schema without
// modifying state. It never blocks on datastore locks.
func (s *Store) Validate(ctx context.Context, ds model.Datastore) error {
	ptr, err := s.treePtr(ds)
	if err != nil {
		return err
	}
	if verr := s.validateRoot(ptr.Load().Root); verr != nil {
		return verr
	}
	return nil
}

// Lock acquires the exclusive write lock on ds for session.
func (s *Store) Lock(session model.SessionID, ds model.Datastore) error {
	if _, err := s.treePtr(ds); err != nil {
		return err
	}
	if session == model.SystemSession {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			"system session cannot acquire datastore locks")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if owner, ok := s.locks[ds]; ok {
		if owner == session {
			return nil
		}
		return lockDenied(ds, owner)
	}
	s.locks[ds] = session
	return nil
}

// Unlock releases the lock on ds held by session.
func (s *Store) Unlock(session model.SessionID, ds model.Datastore) error {
	if _, err := s.treePtr(ds); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	owner, ok := s.locks[ds]
	if !ok || owner != session {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported,
			fmt.Sprintf("datastore %s is not locked by this session", ds))
	}
	delete(s.locks, ds)
	return nil
}

// ReleaseSession releases every lock held by session.
func (s *Store) ReleaseSession(session model.SessionID) {
	if session == model.SystemSession {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	for ds, owner := range s.locks {
		if owner == session {
			delete(s.locks, ds)
		}
	}
}

// checkLocked enforces the lock matrix; s.writeMu must be held.
func (s *Store) checkLocked(session model.SessionID, ds model.Datastore) error {
	if session == model.SystemSession {
		return nil
	}
	if owner, ok := s.locks[ds]; ok && owner != session {
		return lockDenied(ds, owner)
	}
	return nil
}

func lockDenied(ds model.Datastore, owner model.SessionID) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagLockDenied,
		fmt.Sprintf("datastore %s is locked by session %s", ds, owner)).
		WithInfo(model.InfoSessionID, string(owner))
}
