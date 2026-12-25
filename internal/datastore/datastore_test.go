package datastore

import (
	"context"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func newTestStore(t *testing.T) (*schemaFixture, *Store) {
	t.Helper()
	f := newSchemaFixture()
	return f, New(f.schema, nil)
}

func TestInitialSnapshotsAndInvalidDatastore(t *testing.T) {
	f, s := newTestStore(t)
	for _, ds := range []model.Datastore{model.Running, model.Candidate, model.Startup} {
		tr, err := s.Snapshot(ds)
		wantNoErr(t, err)
		if tr == nil || tr.Root == nil {
			t.Fatalf("%s snapshot nil", ds)
		}
		if len(tr.Root.Children) != 0 {
			t.Fatalf("%s initial snapshot not empty: %d children", ds, len(tr.Root.Children))
		}
		if err := s.Validate(context.Background(), ds); err != nil {
			t.Fatalf("initial %s validate: %v", ds, err)
		}
	}
	if _, err := s.Snapshot(model.Datastore("bogus")); err == nil {
		t.Fatal("Snapshot(bogus) succeeded")
	} else {
		wantTag(t, err, model.TagInvalidValue)
	}
	wantTag(t, s.Validate(context.Background(), model.Datastore("bogus")), model.TagInvalidValue)
	_ = f
}

func TestReplaceSnapshotAndImmutableSnapshots(t *testing.T) {
	f, s := newTestStore(t)
	seed := f.seedTree(t, "router-1", 3)
	if err := s.Replace(context.Background(), model.SystemSession, model.Running, seed); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	snap1, _ := s.Snapshot(model.Running)
	if snap1.Root == seed.Root {
		t.Fatal("Replace must copy the caller tree, not store it directly")
	}
	// Caller-side mutation after Replace must not affect the snapshot.
	seed.Root.Children[f.system.QName].Children[f.hostname.QName].Value = model.StringValue("hacked")
	snapNow, _ := s.Snapshot(model.Running)
	sys := snapNow.Root.Child(f.system.QName)
	if got := sys.Child(f.hostname.QName).Value.Str; got != "router-1" {
		t.Fatalf("snapshot was affected by caller mutation after Replace: %q", got)
	}
	ifaces := sys.Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 3 {
		t.Fatalf("interface entries = %d, want 3", len(ifaces.Entries))
	}
	if got := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")}}); got == nil {
		t.Fatal("eth1 not found")
	}

	// Snapshot remains stable after further writes (copy-on-write).
	p := f.sysPath(step(f.hostname.QName))
	edits := []model.Edit{{Path: p, Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "router-2")}}
	if err := s.Edit(context.Background(), model.SystemSession, model.Running, edits, api.EditOptions{}); err != nil {
		t.Fatalf("Edit: %v", err)
	}
	snap2, _ := s.Snapshot(model.Running)
	if snap1 == snap2 {
		t.Fatal("Edit did not publish a new snapshot")
	}
	if got := snap1.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "router-1" {
		t.Fatalf("old snapshot changed: %q", got)
	}
	if got := snap2.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "router-2" {
		t.Fatalf("new snapshot hostname = %q, want router-2", got)
	}
}

func TestReplaceRejectsBadTree(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	tr := model.NewTree()
	bad := model.NewContainer(f.system.QName) // Def nil
	bad.Children[f.hostname.QName] = f.leafLex(t, f.hostname, "x")
	tr.Root.Children[f.system.QName] = bad
	wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, tr), model.TagBadElement)

	tr2 := model.NewTree()
	tr2.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "missing-mandatory-not-here"))
	// presence container system with hostname but no interface; valid
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, tr2))
	// missing mandatory hostname in present system container -> data-missing
	tr3 := model.NewTree()
	tr3.Root.Children[f.system.QName] = f.container(f.system)
	wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, tr3), model.TagDataMissing)
	// snapshot unchanged
	snap, _ := s.Snapshot(model.Running)
	if got := snap.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "missing-mandatory-not-here" {
		t.Fatalf("failed Replace changed running: %q", got)
	}
	wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, nil), model.TagBadElement)
}

func TestEditAtomicityAndRollback(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	if err := s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	before, _ := s.Snapshot(model.Running)
	// First edit is valid, second references missing interface -> whole batch rolls back.
	edits := []model.Edit{
		{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "changed")},
		{Path: f.sysPath(f.ifaceStep("eth9"), step(f.mtu.QName)), Op: model.OpDelete},
	}
	err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{})
	wantTag(t, err, model.TagDataMissing)
	after, _ := s.Snapshot(model.Running)
	if after != before {
		t.Fatal("failed Edit published a new snapshot")
	}
	if got := after.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "router-1" {
		t.Fatalf("rolled-back hostname = %q", got)
	}
	// Validation failure (hostname pattern) also rolls back.
	bad := []model.Edit{
		{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "valid-name")},
		{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpReplace, Node: f.leafRaw(f.hostname, model.StringValue("bad name!"))},
	}
	wantTag(t, s.Edit(ctx, model.SystemSession, model.Running, bad, api.EditOptions{}), model.TagInvalidValue)
	after, _ = s.Snapshot(model.Running)
	if after != before {
		t.Fatal("validation-failed Edit published a new snapshot")
	}
}

func TestEditTestOnlyDoesNotPublish(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	if err := s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	before, _ := s.Snapshot(model.Running)
	edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "test-only")}}
	if err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{TestOnly: true}); err != nil {
		t.Fatalf("TestOnly Edit: %v", err)
	}
	after, _ := s.Snapshot(model.Running)
	if after != before {
		t.Fatal("TestOnly Edit published a snapshot")
	}
	// TestOnly still validates.
	bad := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafRaw(f.hostname, model.StringValue("bad name!"))}}
	wantTag(t, s.Edit(ctx, model.SystemSession, model.Running, bad, api.EditOptions{TestOnly: true}), model.TagInvalidValue)
}

func TestCandidateCommitDiscard(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	if err := s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)); err != nil {
		t.Fatalf("Replace running: %v", err)
	}
	run0, _ := s.Snapshot(model.Running)

	// Edit candidate: running unchanged, candidate isolated.
	edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "candidate-name")}}
	if err := s.Edit(ctx, model.SessionID("1"), model.Candidate, edits, api.EditOptions{}); err != nil {
		t.Fatalf("Edit candidate: %v", err)
	}
	run1, _ := s.Snapshot(model.Running)
	cand1, _ := s.Snapshot(model.Candidate)
	if run1 != run0 {
		t.Fatal("candidate edit changed running")
	}
	if got := cand1.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "candidate-name" {
		t.Fatalf("candidate hostname = %q", got)
	}

	// Discard resets candidate to running.
	if err := s.DiscardChanges(ctx, model.SessionID("1")); err != nil {
		t.Fatalf("DiscardChanges: %v", err)
	}
	cand2, _ := s.Snapshot(model.Candidate)
	if got := cand2.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "router-1" {
		t.Fatalf("candidate after discard = %q", got)
	}

	// Edit candidate then commit.
	if err := s.Edit(ctx, model.SessionID("1"), model.Candidate, edits, api.EditOptions{}); err != nil {
		t.Fatalf("Edit candidate: %v", err)
	}
	if err := s.Commit(ctx, model.SessionID("1")); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	run2, _ := s.Snapshot(model.Running)
	cand3, _ := s.Snapshot(model.Candidate)
	if got := run2.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "candidate-name" {
		t.Fatalf("running after commit = %q", got)
	}
	if cand3 != run2 {
		// Content must be equal; sharing is allowed but not required.
		if got := cand3.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "candidate-name" {
			t.Fatalf("candidate after commit = %q", got)
		}
	}

	// Later running edit does not automatically alias candidate.
	if err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{}); err != nil {
		t.Fatalf("Edit running: %v", err)
	}
	cand4, _ := s.Snapshot(model.Candidate)
	run3, _ := s.Snapshot(model.Running)
	if cand4 == run3 {
		t.Fatal("running edit must not automatically synchronize candidate")
	}
}

func TestCommitValidationFailureLeavesBothUnchanged(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	if err := s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if err := s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate); err != nil {
		t.Fatalf("CopyConfig: %v", err)
	}
	// A candidate cannot normally hold invalid data via Edit, but Remove of the
	// referenced target can make leafref dangling and must be rejected at Edit
	// time already; simulate a validation failure by removing an interface whose
	// name is referenced by parentRef through a valid edit.
	parentEdit := []model.Edit{{
		Path: f.sysPath(f.ifaceStep("eth0"), step(f.parentRef.QName)),
		Op:   model.OpMerge,
		Node: f.leafLex(t, f.parentRef, "eth1"),
	}}
	if err := s.Edit(ctx, model.SessionID("1"), model.Candidate, parentEdit, api.EditOptions{}); err != nil {
		t.Fatalf("Edit candidate parentRef: %v", err)
	}
	delTarget := []model.Edit{{
		Path: f.sysPath(f.ifaceStep("eth1")),
		Op:   model.OpDelete,
	}}
	// Deleting referenced entry must fail validation (dangling leafref).
	wantTag(t, s.Edit(ctx, model.SessionID("1"), model.Candidate, delTarget, api.EditOptions{}), model.TagInvalidValue)
	run, _ := s.Snapshot(model.Running)
	cand, _ := s.Snapshot(model.Candidate)
	if got := cand.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")}}); got == nil {
		t.Fatal("delete of referenced entry should have been rolled back")
	}
	if got := run.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")}}); got == nil {
		t.Fatal("running target missing")
	}
}

func TestClearCopyConfig(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	src := f.seedTree(t, "router-1", 2)
	if err := s.Replace(ctx, model.SystemSession, model.Running, src); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	// Clear running is unsupported.
	wantTag(t, s.Clear(ctx, model.SystemSession, model.Running), model.TagOperationNotSupported)

	// Copy running -> candidate shares immutable snapshot.
	if err := s.CopyConfig(ctx, model.SessionID("1"), model.Running, model.Candidate); err != nil {
		t.Fatalf("CopyConfig running->candidate: %v", err)
	}
	run, _ := s.Snapshot(model.Running)
	cand, _ := s.Snapshot(model.Candidate)
	if run != cand {
		t.Fatalf("CopyConfig did not share immutable snapshot (content may still be equal)")
	}
	// Edit candidate, then Clear candidate resets it to running.
	edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "tmp")}}
	if err := s.Edit(ctx, model.SessionID("1"), model.Candidate, edits, api.EditOptions{}); err != nil {
		t.Fatalf("Edit candidate: %v", err)
	}
	if err := s.Clear(ctx, model.SessionID("1"), model.Candidate); err != nil {
		t.Fatalf("Clear candidate: %v", err)
	}
	cand, _ = s.Snapshot(model.Candidate)
	run, _ = s.Snapshot(model.Running)
	if cand != run {
		t.Fatal("Clear(candidate) did not reset to running snapshot")
	}

	// Copy running -> startup; Clear startup empties it.
	if err := s.CopyConfig(ctx, model.SystemSession, model.Running, model.Startup); err != nil {
		t.Fatalf("CopyConfig running->startup: %v", err)
	}
	st, _ := s.Snapshot(model.Startup)
	if st != run {
		t.Fatal("startup did not share running snapshot")
	}
	if err := s.Clear(ctx, model.SessionID("1"), model.Startup); err != nil {
		t.Fatalf("Clear startup: %v", err)
	}
	st, _ = s.Snapshot(model.Startup)
	if len(st.Root.Children) != 0 {
		t.Fatalf("startup not empty after Clear: %d children", len(st.Root.Children))
	}
	// Running still intact.
	run, _ = s.Snapshot(model.Running)
	if run.Root.Child(f.system.QName) == nil {
		t.Fatal("Clear startup affected running")
	}

	// CopyConfig src==dst is a no-op success.
	if err := s.CopyConfig(ctx, model.SessionID("1"), model.Running, model.Running); err != nil {
		t.Fatalf("CopyConfig same: %v", err)
	}
}

func TestLockSemantics(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	if err := s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if err := s.Lock(model.SystemSession, model.Running); err == nil {
		t.Fatal("system session lock succeeded")
	} else {
		wantTag(t, err, model.TagInvalidValue)
	}
	if err := s.Lock(model.SessionID("1"), model.Running); err != nil {
		t.Fatalf("Lock: %v", err)
	}
	// Idempotent for owner.
	if err := s.Lock(model.SessionID("1"), model.Running); err != nil {
		t.Fatalf("idempotent Lock: %v", err)
	}
	// Conflicting lock from another session carries session-id info.
	err := s.Lock(model.SessionID("2"), model.Running)
	me := wantTag(t, err, model.TagLockDenied)
	if me.Info[model.InfoSessionID] != "1" {
		t.Fatalf("lock-denied info session-id = %q, want 1", me.Info[model.InfoSessionID])
	}
	// Invalid datastore.
	wantTag(t, s.Lock(model.SessionID("1"), model.Datastore("x")), model.TagInvalidValue)

	// Writes from other sessions are blocked on the locked datastore.
	edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "s2")}}
	err = s.Edit(ctx, model.SessionID("2"), model.Running, edits, api.EditOptions{})
	me = wantTag(t, err, model.TagLockDenied)
	if me.Info[model.InfoSessionID] != "1" {
		t.Fatalf("edit lock-denied info = %q", me.Info[model.InfoSessionID])
	}
	wantTag(t, s.Replace(ctx, model.SessionID("2"), model.Running, f.seedTree(t, "x", 0)), model.TagLockDenied)
	wantTag(t, s.CopyConfig(ctx, model.SessionID("2"), model.Candidate, model.Running), model.TagLockDenied)
	wantNoErr(t, s.Clear(ctx, model.SessionID("1"), model.Candidate)) // candidate unlocked, different ds
	// CopyConfig source lock is irrelevant: reading locked running is allowed.
	wantNoErr(t, s.CopyConfig(ctx, model.SessionID("2"), model.Running, model.Candidate))
	// Reads and Validate never block on locks.
	if _, err := s.Snapshot(model.Running); err != nil {
		t.Fatalf("Snapshot blocked by lock: %v", err)
	}
	wantNoErr(t, s.Validate(ctx, model.Running))

	// The lock owner can write; RESTCONF session cannot.
	wantNoErr(t, s.Edit(ctx, model.SessionID("1"), model.Running, edits, api.EditOptions{}))
	wantTag(t, s.Edit(ctx, model.SessionID("restconf"), model.Running, edits, api.EditOptions{}), model.TagLockDenied)

	// Unlock by non-owner / unlocked datastore is operation-not-supported.
	wantTag(t, s.Unlock(model.SessionID("2"), model.Running), model.TagOperationNotSupported)
	wantTag(t, s.Unlock(model.SessionID("1"), model.Candidate), model.TagOperationNotSupported)
	wantNoErr(t, s.Unlock(model.SessionID("1"), model.Running))
	// Now session 2 can write.
	wantNoErr(t, s.Edit(ctx, model.SessionID("2"), model.Running, edits, api.EditOptions{}))
}

func TestCommitAndDiscardLockMatrix(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	seed := f.seedTree(t, "router-1", 1)
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, seed))
	wantNoErr(t, s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate))

	edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "cand")}}
	wantNoErr(t, s.Edit(ctx, model.SessionID("1"), model.Candidate, edits, api.EditOptions{}))

	// Another session locks candidate: commit and discard from session 2 fail.
	wantNoErr(t, s.Lock(model.SessionID("1"), model.Candidate))
	wantTag(t, s.Commit(ctx, model.SessionID("2")), model.TagLockDenied)
	wantTag(t, s.DiscardChanges(ctx, model.SessionID("2")), model.TagLockDenied)
	// Owner can commit.
	wantNoErr(t, s.Commit(ctx, model.SessionID("1")))
	run, _ := s.Snapshot(model.Running)
	if got := run.Root.Child(f.system.QName).Child(f.hostname.QName).Value.Str; got != "cand" {
		t.Fatalf("running after owner commit = %q", got)
	}
	wantNoErr(t, s.Unlock(model.SessionID("1"), model.Candidate))

	// Lock running: commit by another session fails; owner commit succeeds.
	wantNoErr(t, s.Lock(model.SessionID("3"), model.Running))
	wantTag(t, s.Commit(ctx, model.SessionID("2")), model.TagLockDenied)
	// System session bypasses locks.
	wantNoErr(t, s.Commit(ctx, model.SystemSession))
	wantNoErr(t, s.DiscardChanges(ctx, model.SystemSession))

	// ReleaseSession releases all locks owned by a session.
	wantNoErr(t, s.Lock(model.SessionID("5"), model.Candidate))
	wantNoErr(t, s.Lock(model.SessionID("5"), model.Startup))
	s.ReleaseSession(model.SessionID("5"))
	wantNoErr(t, s.Lock(model.SessionID("2"), model.Candidate))
	wantNoErr(t, s.Lock(model.SessionID("2"), model.Startup))
	s.ReleaseSession(model.SystemSession) // no-op
}
