// Package datastore implements the in-memory transactional datastore engine
// for the running, candidate and startup configuration datastores:
// snapshot reads, atomic edits, commit/discard, copy/clear, validate and
// session-scoped locks. It implements api.DataStore.
//
// Planned design (see docs/ARCH.md): immutable copy-on-write data trees
// published by atomic pointer swap, so Snapshot is lock-free and always
// consistent, and transactions/rollback are naturally atomic.
//
// Status: foundation stub.
package datastore

import (
	"context"
	"errors"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("datastore: not implemented (foundation stub)")

// Store is the in-memory datastore engine.
type Store struct {
	schema *model.Schema
	events api.Notifier
}

// New returns a Store over schema. events may be nil; when non-nil, the store
// publishes model.EventDataChange after committed writes.
func New(schema *model.Schema, events api.Notifier) *Store {
	return &Store{schema: schema, events: events}
}

var _ api.DataStore = (*Store)(nil)

// Snapshot returns an immutable snapshot of ds.
func (s *Store) Snapshot(ds model.Datastore) (*model.Tree, error) { return nil, ErrNotImplemented }

// Edit applies edits atomically to ds.
func (s *Store) Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts api.EditOptions) error {
	return ErrNotImplemented
}

// Replace replaces the entire content of ds with tree.
func (s *Store) Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error {
	return ErrNotImplemented
}

// Clear empties ds.
func (s *Store) Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error {
	return ErrNotImplemented
}

// CopyConfig copies src into dst.
func (s *Store) CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error {
	return ErrNotImplemented
}

// Commit publishes candidate as running.
func (s *Store) Commit(ctx context.Context, session model.SessionID) error {
	return ErrNotImplemented
}

// DiscardChanges resets candidate to running.
func (s *Store) DiscardChanges(ctx context.Context, session model.SessionID) error {
	return ErrNotImplemented
}

// Validate checks the content of ds against the schema.
func (s *Store) Validate(ctx context.Context, ds model.Datastore) error { return ErrNotImplemented }

// Lock acquires the exclusive write lock on ds for session.
func (s *Store) Lock(session model.SessionID, ds model.Datastore) error { return ErrNotImplemented }

// Unlock releases the lock on ds held by session.
func (s *Store) Unlock(session model.SessionID, ds model.Datastore) error { return ErrNotImplemented }

// ReleaseSession releases all locks held by session.
func (s *Store) ReleaseSession(session model.SessionID) {}
