package datastore

import (
	"context"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func (f *schemaFixture) multiStep(a, b string) model.PathStep {
	return model.PathStep{QName: f.multiList.QName, Keys: []model.KeyValue{
		{QName: f.multiA.QName, Value: f.pv(f.multiA, a)},
		{QName: f.multiB.QName, Value: f.pv(f.multiB, b)},
	}}
}

func TestMultiKeyListOperationsAndEvents(t *testing.T) {
	f, s := newTestStore(t)
	sub := s.Subscribe(64)
	defer sub.Close()

	// Keyed path with only a child payload fills both keys from the path.
	path := model.Path{f.multiStep("1", "2"), step(f.multiVal.QName)}
	mustEdit(t, s, model.Edit{Path: path, Op: model.OpMerge, Node: f.leafLex(t, f.multiVal, "x")})
	tr := snap(t, s, model.Running)
	ml := tr.Root.Child(f.multiList.QName)
	if ml == nil || len(ml.Entries) != 1 {
		t.Fatalf("multi list = %+v", ml)
	}
	e := ml.Entry([]model.KeyValue{
		{QName: f.multiA.QName, Value: f.pv(f.multiA, "1")},
		{QName: f.multiB.QName, Value: f.pv(f.multiB, "2")},
	})
	if e == nil || e.Child(f.multiA.QName) == nil || e.Child(f.multiB.QName) == nil {
		t.Fatalf("entry keys not filled: %+v", e)
	}
	if got := e.Child(f.multiVal.QName).Value.Str; got != "x" {
		t.Fatalf("val = %q", got)
	}
	drainEvents(sub)

	// Payload entry with all keys creates another entry; event path has both keys.
	newEntry := f.entry(f.multiList,
		f.leafLex(t, f.multiA, "3"), f.leafLex(t, f.multiB, "4"), f.leafLex(t, f.multiVal, "y"))
	mustEdit(t, s, model.Edit{Path: model.Path{{QName: f.multiList.QName}}, Op: model.OpMerge,
		Node: f.list(f.multiList, newEntry)})
	ev := waitEvent(t, sub)
	if ev.Op != model.ChangeCreated || ev.Path.String() != "/example-system:multi[example-system:a='3'][example-system:b='4']" {
		t.Fatalf("multi create event = %+v path=%s", ev, ev.Path)
	}

	// Modify a child of the entry already created via keyed path.
	mustEdit(t, s, model.Edit{Path: model.Path{f.multiStep("1", "2"), step(f.multiVal.QName)}, Op: model.OpReplace,
		Node: f.leafLex(t, f.multiVal, "z")})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeModified || ev.Path.String() != "/example-system:multi[example-system:a='1'][example-system:b='2']/example-system:val" {
		t.Fatalf("multi modified event = %+v path=%s", ev, ev.Path)
	}

	// Delete entry, event path keyed.
	mustEdit(t, s, model.Edit{Path: model.Path{f.multiStep("3", "4")}, Op: model.OpDelete})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeDeleted || ev.Path.String() != "/example-system:multi[example-system:a='3'][example-system:b='4']" || ev.Old == nil {
		t.Fatalf("multi delete event = %+v path=%s", ev, ev.Path)
	}

	// Key order mismatch -> invalid-value.
	badOrder := model.PathStep{QName: f.multiList.QName, Keys: []model.KeyValue{
		{QName: f.multiB.QName, Value: f.pv(f.multiB, "2")},
		{QName: f.multiA.QName, Value: f.pv(f.multiA, "1")},
	}}
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{badOrder, step(f.multiVal.QName)}, Op: model.OpMerge, Node: f.leafLex(t, f.multiVal, "q")}), model.TagInvalidValue)

	// Payload entry missing one key -> missing-element.
	partial := f.entry(f.multiList, f.leafLex(t, f.multiA, "5"), f.leafLex(t, f.multiVal, "v"))
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{{QName: f.multiList.QName}}, Op: model.OpMerge, Node: f.list(f.multiList, partial)}), model.TagMissingElement)

	// Duplicate multi-key entries -> data-exists.
	dupTree := model.NewTree()
	dupTree.Root.Children[f.multiList.QName] = f.list(f.multiList,
		f.entry(f.multiList, f.leafLex(t, f.multiA, "1"), f.leafLex(t, f.multiB, "2")),
		f.entry(f.multiList, f.leafLex(t, f.multiA, "1"), f.leafLex(t, f.multiB, "2")))
	me := wantTag(t, replaceRunning(t, s, dupTree), model.TagDataExists)
	if me.Path != "/example-system:multi[example-system:a='1'][example-system:b='2']" {
		t.Fatalf("multi duplicate path = %q", me.Path)
	}
}

func TestListEntryOpsInsidePayload(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)))
	// Payload entries carry their own operations: eth0 replace, eth1 delete,
	// eth2 create.
	eth0 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "7000"))
	eth0.Op = model.OpReplace
	eth1 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth1"))
	eth1.Op = model.OpDelete
	eth2 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth2"), f.leafLex(t, f.mtu, "1500"))
	eth2.Op = model.OpCreate
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpMerge,
		Node: f.list(f.ifaceList, eth0, eth1, eth2)})
	tr := snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(ifaces.Entries))
	}
	e0 := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")}})
	if e0 == nil || e0.Child(f.mtu.QName).Value.Str != "7000" || e0.Child(f.enabled.QName) != nil {
		t.Fatalf("replaced entry = %+v", e0)
	}
	if ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")}}) != nil {
		t.Fatal("eth1 not deleted")
	}
	if ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth2")}}) == nil {
		t.Fatal("eth2 not created")
	}

	// Entry delete of a missing entry inside a merge payload -> data-missing.
	missing := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "nope"))
	missing.Op = model.OpDelete
	before := snap(t, s, model.Running)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpMerge,
		Node: f.list(f.ifaceList, missing, f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth9"), f.leafLex(t, f.mtu, "1500")))}), model.TagDataMissing)
	if got := snap(t, s, model.Running); got != before {
		t.Fatal("failed list entry op published changes")
	}
}

func TestDeleteIgnoresPayloadAndListCollectionEdges(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")})
	// Edit OpDelete ignores payload content (including a nil-Def garbage tree).
	garbage := f.container(f.system)
	garbage.Def = nil
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpDelete, Node: garbage})
	tr := snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.ratio.QName) != nil {
		t.Fatal("delete with ignored payload did not delete ratio")
	}
	// Node effective delete inside a merge payload ignores its payload too.
	ratio := f.leafLex(t, f.ratio, "1.00")
	ratio.Op = model.OpDelete
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")})
	ratioBad := f.leafLex(t, f.ratio, "1.00")
	ratioBad.Def = nil
	ratioBad.Op = model.OpDelete
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: ratioBad}), model.TagBadElement)
	_ = ratio

	// Create list collection (empty payload) on existing list -> data-exists.
	emptyList := f.list(f.ifaceList)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpCreate, Node: emptyList}), model.TagDataExists)

	// On a fresh running without interface, create empty list attaches an empty
	// NodeList node; replace empty list also leaves an empty NodeList node.
	wantNoErr(t, replaceRunning(t, s, model.NewTree()))
	tr = model.NewTree()
	tr.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	wantNoErr(t, replaceRunning(t, s, tr))
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpCreate, Node: f.list(f.ifaceList)})
	tr = snap(t, s, model.Running)
	if n := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName); n == nil || n.Kind != model.NodeList || len(n.Entries) != 0 {
		t.Fatalf("empty created list = %+v", n)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpReplace, Node: f.list(f.ifaceList)})
	tr = snap(t, s, model.Running)
	if n := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName); n == nil || len(n.Entries) != 0 {
		t.Fatalf("empty replaced list = %+v", n)
	}
}

func TestCommitValidationFailureAfterSchemaChange(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, replaceRunning(t, s, f.seedTree(t, "router-1", 0)))
	wantNoErr(t, s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate))
	runBefore, _ := s.Snapshot(model.Running)
	candBefore, _ := s.Snapshot(model.Candidate)

	// Simulate a candidate snapshot that violates a constraint (here a schema
	// min-elements requirement). Commit must re-validate and leave both
	// datastores unchanged; Validate must report the problem too.
	f.ifaceList.MinElements = 1
	err := s.Commit(ctx, model.SessionID("1"))
	me := wantTag(t, err, model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:interface" {
		t.Fatalf("commit validation error path = %q", me.Path)
	}
	runAfter, _ := s.Snapshot(model.Running)
	candAfter, _ := s.Snapshot(model.Candidate)
	if runAfter != runBefore || candAfter != candBefore {
		t.Fatal("failed commit changed snapshots")
	}
	wantTag(t, s.Validate(ctx, model.Running), model.TagDataMissing)
	wantTag(t, s.Validate(ctx, model.Candidate), model.TagDataMissing)
}

func TestClearLockChecksAndUnlockSystem(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	wantNoErr(t, s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate))
	wantNoErr(t, s.Lock(model.SessionID("1"), model.Candidate))
	wantTag(t, s.Clear(ctx, model.SessionID("2"), model.Candidate), model.TagLockDenied)
	// Owner can clear candidate.
	wantNoErr(t, s.Clear(ctx, model.SessionID("1"), model.Candidate))
	// System session cannot unlock another session's lock.
	wantTag(t, s.Unlock(model.SystemSession, model.Candidate), model.TagOperationNotSupported)
	wantNoErr(t, s.Lock(model.SessionID("1"), model.Startup))
	wantTag(t, s.Clear(ctx, model.SessionID("2"), model.Startup), model.TagLockDenied)
	wantNoErr(t, s.Unlock(model.SessionID("1"), model.Candidate))
	wantNoErr(t, s.Unlock(model.SessionID("1"), model.Startup))
}

func TestPathPredicateValidationErrors(t *testing.T) {
	f, s := newTestStore(t)
	v := f.pv(f.dns, "a")
	// Value and position predicates together.
	mixed := f.sysPath(model.PathStep{QName: f.dns.QName, Value: &v, Position: 1})
	wantTag(t, editRunning(t, s, model.Edit{Path: mixed, Op: model.OpDelete}), model.TagInvalidValue)
	// Leaf-list value predicate on a non-final step.
	nonFinal := f.sysPath(model.PathStep{QName: f.dns.QName, Value: &v}, step(f.hostname.QName))
	wantTag(t, editRunning(t, s, model.Edit{Path: nonFinal, Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "x")}), model.TagInvalidValue)
	// Predicate on a non-list node.
	badLeaf := f.sysPath(model.PathStep{QName: f.hostname.QName, Keys: []model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "x")}}})
	wantTag(t, editRunning(t, s, model.Edit{Path: badLeaf, Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "x")}), model.TagInvalidValue)
	badLeafVal := f.sysPath(model.PathStep{QName: f.hostname.QName, Value: &v})
	wantTag(t, editRunning(t, s, model.Edit{Path: badLeafVal, Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "x")}), model.TagInvalidValue)
	// Position on a list step.
	badListPos := f.sysPath(model.PathStep{QName: f.ifaceList.QName, Position: 1})
	wantTag(t, editRunning(t, s, model.Edit{Path: badListPos, Op: model.OpDelete}), model.TagInvalidValue)
	// Keys on a leaf-list step.
	vb := f.pv(f.dns, "b")
	badLLKeys := f.sysPath(model.PathStep{QName: f.dns.QName, Keys: []model.KeyValue{{QName: f.ifaceName.QName, Value: vb}}, Value: &vb})
	wantTag(t, editRunning(t, s, model.Edit{Path: badLLKeys, Op: model.OpDelete}), model.TagInvalidValue)
	// Leaf-list path value that is not canonical for the type.
	badVal := model.UintValue(9)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &badVal}), Op: model.OpDelete}), model.TagInvalidValue)
}

func TestComponentEventPathMatchingHelpers(t *testing.T) {
	f, s := newTestStore(t)
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: f.leafLex(t, f.hostname, "router")})
	// Subscribe to a keyed list entry path and a leaf-list value path.
	eth0Sub := s.SubscribePath(f.sysPath(f.ifaceStep("eth0"), step(f.mtu.QName)), 8)
	va := f.pv(f.dns, "a")
	dnsSub := s.SubscribePath(f.sysPath(model.PathStep{QName: f.dns.QName, Value: &va}), 8)
	defer eth0Sub.Close()
	defer dnsSub.Close()
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))})
	if got := len(drainEvents(eth0Sub)); got != 1 {
		t.Fatalf("entry path subscription events = %d, want 1 (ancestor list create)", got)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.mtu.QName)), Op: model.OpReplace,
		Node: f.leafLex(t, f.mtu, "2000")})
	if got := len(drainEvents(eth0Sub)); got != 1 {
		t.Fatalf("mtu path subscription events = %d, want 1", got)
	}
	// Whole leaf-list Modified event matches a value-specific subscription.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, va)})
	if got := len(drainEvents(dnsSub)); got != 1 {
		t.Fatalf("leaf-list value subscription events = %d, want 1", got)
	}
	_ = api.EditOptions{}
}

func TestNodeListPayloadForEntryTarget(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))

	// NodeList wrapper with one entry (key present) creates the target entry.
	entry := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth4"), f.leafLex(t, f.mtu, "1500"))
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth4")), Op: model.OpCreate,
		Node: f.list(f.ifaceList, entry)})
	tr := snap(t, s, model.Running)
	e := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{
		{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth4")}})
	if e == nil || e.Child(f.mtu.QName).Value.Str != "1500" {
		t.Fatalf("eth4 not created via NodeList entry payload: %+v", e)
	}
	// Wrapper entry missing key can be filled from the path.
	entryNoKey := f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1600"))
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth5")), Op: model.OpMerge,
		Node: f.list(f.ifaceList, entryNoKey)})
	tr = snap(t, s, model.Running)
	e = tr.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{
		{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth5")}})
	if e == nil || e.Child(f.mtu.QName).Value.Str != "1600" {
		t.Fatalf("eth5 not created with filled key: %+v", e)
	}
	// More than one wrapper entry -> bad-element.
	two := f.list(f.ifaceList,
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth6"), f.leafLex(t, f.mtu, "1500")),
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth7"), f.leafLex(t, f.mtu, "1500")))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth6")), Op: model.OpMerge, Node: two}), model.TagBadElement)
	// Wrapper key mismatch path key -> invalid-value.
	mismatch := f.list(f.ifaceList, f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth9"), f.leafLex(t, f.mtu, "1500")))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth6")), Op: model.OpMerge, Node: mismatch}), model.TagInvalidValue)
	// Wrapper entry inherits wrapper op unless it overrides it.
	eth8 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth8"), f.leafLex(t, f.mtu, "1500"))
	eth8.Op = model.OpReplace
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth8")), Op: model.OpCreate, Node: f.list(f.ifaceList, eth8)})
}
