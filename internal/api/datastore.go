package api

import (
	"context"

	"lighty-go/internal/model"
)

// EditOptions controls DataStore.Edit.
type EditOptions struct {
	// TestOnly validates the edits, lock ownership and all constraints, but
	// does not publish the result. This is MVP: NETCONF test-option=test-only
	// (default test-option is test-then-set; only test-option=set is
	// unsupported in MVP and returns operation-not-supported; docs/ARCH.md
	// §9.1).
	TestOnly bool
}

// DataStore is the transactional in-memory configuration datastore engine.
//
// All methods must be safe for concurrent use by multiple goroutines. Reads
// (Snapshot) may proceed while writes are in flight and while datastores are
// locked. Writes are serialised and validated atomically: if any edit or
// validation fails, no datastore changes and no data-change events are
// emitted.
//
// Lock rules: a lock held by session S on datastore D makes Edit, Replace,
// Clear, CopyConfig (as destination), Commit (for both candidate and running)
// and Lock fail with model.TagLockDenied (Info[model.InfoSessionID] = owner)
// for any other session. The empty model.SystemSession bypasses lock checks
// and cannot acquire a lock. Reads are never blocked by locks.
//
// Semantics of individual operations are specified in docs/ARCH.md; the
// datastore must enforce the validation and error-tag mapping documented there.
type DataStore interface {
	// Snapshot returns an immutable snapshot of ds. Callers must not mutate
	// the returned Tree. Snapshots remain valid after later writes.
	Snapshot(ds model.Datastore) (*model.Tree, error)

	// Edit applies edits atomically to ds.
	Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts EditOptions) error

	// Replace atomically replaces the entire content of ds with tree
	// (copy-config from a config source, copy-config candidate->running).
	Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error

	// Clear empties ds (delete-config). Clearing Running fails with
	// operation-not-supported. Clearing Candidate resets it to the current
	// Running content; clearing Startup leaves it empty.
	Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error

	// CopyConfig atomically copies the content of src into dst.
	CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error

	// Commit validates Candidate and atomically publishes it as Running.
	// On failure Candidate and Running are unchanged.
	Commit(ctx context.Context, session model.SessionID) error

	// DiscardChanges resets Candidate to the current Running content.
	DiscardChanges(ctx context.Context, session model.SessionID) error

	// Validate checks the current content of ds against the schema without
	// modifying state.
	Validate(ctx context.Context, ds model.Datastore) error

	// Lock acquires the exclusive write lock on ds for session. It is
	// idempotent when session already owns the lock.
	Lock(session model.SessionID, ds model.Datastore) error

	// Unlock releases the lock on ds held by session. Fails with
	// operation-not-supported (or invalid-value) when session does not own it.
	Unlock(session model.SessionID, ds model.Datastore) error

	// ReleaseSession releases every lock held by session (close-session /
	// kill-session). Unknown sessions are a no-op.
	ReleaseSession(session model.SessionID)
}
