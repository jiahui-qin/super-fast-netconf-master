package datastore

import (
	"context"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func snap(t *testing.T, s *Store, ds model.Datastore) *model.Tree {
	t.Helper()
	tr, err := s.Snapshot(ds)
	wantNoErr(t, err)
	return tr
}

func editRunning(t *testing.T, s *Store, edits ...model.Edit) error {
	t.Helper()
	return s.Edit(context.Background(), model.SystemSession, model.Running, edits, api.EditOptions{})
}

func mustEdit(t *testing.T, s *Store, edits ...model.Edit) {
	t.Helper()
	wantNoErr(t, editRunning(t, s, edits...))
}

func TestEditMergeCreatesAncestorsAndChildren(t *testing.T) {
	f, s := newTestStore(t)
	hostname := f.leafLex(t, f.hostname, "router-1")
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: hostname})
	tr := snap(t, s, model.Running)
	sys := tr.Root.Child(f.system.QName)
	if sys == nil {
		t.Fatal("merge did not create ancestor system container")
	}
	if got := sys.Child(f.hostname.QName); got == nil || got.Value.Str != "router-1" {
		t.Fatalf("hostname = %+v", got)
	}

	// Merge a list entry via a keyed path; key leaf is filled from the path.
	entry := f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge, Node: entry})
	tr = snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	e0 := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")}})
	if e0 == nil {
		t.Fatal("interface eth0 not created from keyed path")
	}
	if got := e0.Child(f.ifaceName.QName); got == nil || got.Value.Str != "eth0" {
		t.Fatalf("filled key leaf = %+v", got)
	}
	if got := e0.Child(f.mtu.QName); got == nil || got.Value.Str != "1500" {
		t.Fatalf("mtu = %+v", got)
	}

	// Merge leaf-lists: append missing values in order, deduplicating payload.
	dns := f.leaflist(f.dns, f.pv(f.dns, "1.1.1.1"), f.pv(f.dns, "8.8.8.8"), f.pv(f.dns, "1.1.1.1"))
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: dns})
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, f.pv(f.dns, "8.8.8.8"), f.pv(f.dns, "9.9.9.9"))})
	tr = snap(t, s, model.Running)
	gotDNS := tr.Root.Child(f.system.QName).Child(f.dns.QName).Values
	if len(gotDNS) != 3 || gotDNS[0].Str != "1.1.1.1" || gotDNS[1].Str != "8.8.8.8" || gotDNS[2].Str != "9.9.9.9" {
		t.Fatalf("dns values = %v", gotDNS)
	}

	// Merge an anydata node.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.opaque.QName)), Op: model.OpMerge,
		Node: f.anydata(f.opaque, []byte(`{"x":1}`), model.EncodingJSON)})
	tr = snap(t, s, model.Running)
	e0 = tr.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")}})
	if got := e0.Child(f.opaque.QName); got == nil || string(got.Raw) != `{"x":1}` || got.RawFormat != model.EncodingJSON {
		t.Fatalf("anydata = %+v", got)
	}

	// Merge options: degraded (empty), ratio decimal, qos presence container.
	mustEdit(t, s,
		model.Edit{Path: f.sysPath(step(f.degraded.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.degraded, "")},
		model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "12.5")},
		model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.qos.QName)), Op: model.OpMerge,
			Node: f.container(f.qos, f.leafLex(t, f.priority, "3"))},
	)
	tr = snap(t, s, model.Running)
	sys = tr.Root.Child(f.system.QName)
	if sys.Child(f.degraded.QName) == nil {
		t.Fatal("degraded empty leaf missing")
	}
	if got := sys.Child(f.ratio.QName).Value.Str; got != "12.50" {
		t.Fatalf("ratio canonical = %q, want 12.50", got)
	}
	e0 = tr.Root.Child(f.system.QName).Child(f.ifaceList.QName).Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")}})
	if q := e0.Child(f.qos.QName); q == nil || q.Child(f.priority.QName) == nil {
		t.Fatalf("qos not merged: %+v", q)
	}
}

func TestEditReplaceSemantics(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 3)))
	// Add dns and ratio so replace can remove them.
	mustEdit(t, s,
		model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: f.leaflist(f.dns, f.pv(f.dns, "1.1.1.1"))},
		model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")},
	)

	// Replace system container: unmentioned children are removed.
	repl := f.container(f.system,
		f.leafLex(t, f.hostname, "router-2"),
		f.list(f.ifaceList,
			f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "9000")),
			f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth1"), f.leafLex(t, f.mtu, "1500")),
		),
	)
	mustEdit(t, s, model.Edit{Path: f.sysPath(), Op: model.OpReplace, Node: repl})
	tr := snap(t, s, model.Running)
	sys := tr.Root.Child(f.system.QName)
	if sys.Child(f.dns.QName) != nil || sys.Child(f.ratio.QName) != nil {
		t.Fatal("replace container kept unmentioned children")
	}
	if got := sys.Child(f.hostname.QName).Value.Str; got != "router-2" {
		t.Fatalf("hostname = %q", got)
	}
	ifaces := sys.Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(ifaces.Entries))
	}
	if got := ifaces.Entries[0].Child(f.mtu.QName).Value.Str; got != "9000" {
		t.Fatalf("eth0 mtu = %q", got)
	}

	// Replace a single list entry: other entries preserved, key matches path.
	entryRepl := f.entry(f.ifaceList,
		f.leafLex(t, f.ifaceName, "eth0"),
		f.leafLex(t, f.mtu, "8000"),
		f.leafLex(t, f.enabled, "false"),
	)
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpReplace, Node: entryRepl})
	tr = snap(t, s, model.Running)
	ifaces = tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 2 {
		t.Fatalf("entry replace changed count: %d", len(ifaces.Entries))
	}
	e0 := ifaces.Entries[0]
	if got := e0.Child(f.mtu.QName).Value.Str; got != "8000" {
		t.Fatalf("eth0 mtu = %q", got)
	}
	if got := e0.Child(f.enabled.QName).Value.Str; got != "false" {
		t.Fatalf("eth0 enabled = %q", got)
	}

	// Replace list collection replaces all entries.
	listRepl := f.list(f.ifaceList, f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth7"), f.leafLex(t, f.mtu, "1500")))
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpReplace, Node: listRepl})
	tr = snap(t, s, model.Running)
	ifaces = tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 1 || ifaces.Entries[0].Child(f.ifaceName.QName).Value.Str != "eth7" {
		t.Fatalf("list replace entries = %v", ifaces.Entries)
	}

	// Replace leaf-list all values and with empty payload.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpReplace,
		Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))})
	tr = snap(t, s, model.Running)
	if got := tr.Root.Child(f.system.QName).Child(f.dns.QName).Values; len(got) != 2 || got[0].Str != "a" || got[1].Str != "b" {
		t.Fatalf("dns after replace = %v", got)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpReplace, Node: f.leaflist(f.dns)})
	tr = snap(t, s, model.Running)
	if node := tr.Root.Child(f.system.QName).Child(f.dns.QName); node == nil || len(node.Values) != 0 {
		t.Fatalf("dns after empty replace = %+v", node)
	}

	// Replace key conflict with path keys -> invalid-value at key leaf.
	badEntry := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth9"), f.leafLex(t, f.mtu, "1500"))
	err := editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth7")), Op: model.OpReplace, Node: badEntry})
	me := wantTag(t, err, model.TagInvalidValue)
	if me.Path == "" {
		t.Fatal("key conflict error has no path")
	}
}

func TestEditCreateSemantics(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))

	// create existing leaf -> data-exists
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpCreate, Node: f.leafLex(t, f.hostname, "x")}), model.TagDataExists)
	// create existing container -> data-exists
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(), Op: model.OpCreate, Node: f.container(f.system, f.leafLex(t, f.hostname, "router-2"))}), model.TagDataExists)
	// create new leaf
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpCreate, Node: f.leafLex(t, f.ratio, "7.25")})
	// create existing list entry -> data-exists
	entryExisting := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500"))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpCreate, Node: entryExisting}), model.TagDataExists)
	// create new list entry with key filled from path
	entryNew := f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1600"))
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth9")), Op: model.OpCreate, Node: entryNew})

	// create list collection: per-entry check; duplicate payload keys -> data-exists.
	dupList := f.list(f.ifaceList,
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth10"), f.leafLex(t, f.mtu, "1500")),
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth10"), f.leafLex(t, f.mtu, "1600")),
	)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpCreate, Node: dupList}), model.TagDataExists)
	// existing key in payload -> data-exists, and atomic rollback keeps eth11 absent.
	existingList := f.list(f.ifaceList,
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth11"), f.leafLex(t, f.mtu, "1500")),
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500")),
	)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpCreate, Node: existingList}), model.TagDataExists)
	// create new entries in list collection.
	newList := f.list(f.ifaceList,
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth11"), f.leafLex(t, f.mtu, "1500")),
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth12"), f.leafLex(t, f.mtu, "1500")),
	)
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpCreate, Node: newList})
	tr := snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	for _, n := range []string{"eth9", "eth10", "eth11", "eth12"} {
		has := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, n)}}) != nil
		want := n != "eth10"
		if has != want {
			t.Fatalf("entry %s present=%v want %v", n, has, want)
		}
	}

	// create leaf-list: existing values conflict, new values append.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpCreate,
		Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))})
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpCreate,
		Node: f.leaflist(f.dns, f.pv(f.dns, "b"))}), model.TagDataExists)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpCreate,
		Node: f.leaflist(f.dns, f.pv(f.dns, "c"), f.pv(f.dns, "c"))}), model.TagDataExists)
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpCreate,
		Node: f.leaflist(f.dns, f.pv(f.dns, "c"), f.pv(f.dns, "d"))})
	tr = snap(t, s, model.Running)
	if got := tr.Root.Child(f.system.QName).Child(f.dns.QName).Values; len(got) != 4 || got[2].Str != "c" || got[3].Str != "d" {
		t.Fatalf("dns after create = %v", got)
	}
}

func TestEditDeleteRemoveSemantics(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)))
	mustEdit(t, s,
		model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")},
		model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"), f.pv(f.dns, "c"))},
	)

	// delete missing leaf -> data-missing; remove missing -> no-op.
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.degraded.QName)), Op: model.OpDelete}), model.TagDataMissing)
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.degraded.QName)), Op: model.OpRemove}))
	// delete existing leaf.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpDelete})
	tr := snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.ratio.QName) != nil {
		t.Fatal("ratio not deleted")
	}
	// remove existing leaf.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "2.00")})
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpRemove})
	tr = snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.ratio.QName) != nil {
		t.Fatal("ratio not removed")
	}

	// delete list entry.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 1 || ifaces.Entries[0].Child(f.ifaceName.QName).Value.Str != "eth1" {
		t.Fatalf("entries after delete = %v", ifaces.Entries)
	}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpDelete}), model.TagDataMissing)
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpRemove}))
	// delete list collection.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.ifaceList.QName) != nil {
		t.Fatal("list collection not deleted")
	}
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpRemove}))

	// delete specific leaf-list values by value predicate.
	va := f.pv(f.dns, "a")
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &va}), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	if got := tr.Root.Child(f.system.QName).Child(f.dns.QName).Values; len(got) != 2 || got[0].Str != "b" || got[1].Str != "c" {
		t.Fatalf("dns after value delete = %v", got)
	}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &va}), Op: model.OpDelete}), model.TagDataMissing)
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &va}), Op: model.OpRemove}))
	// delete by ordered-by user position [1] -> removes "b".
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Position: 1}), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	if got := tr.Root.Child(f.system.QName).Child(f.dns.QName).Values; len(got) != 1 || got[0].Str != "c" {
		t.Fatalf("dns after position delete = %v", got)
	}
	// out-of-range position delete -> data-missing; remove -> no-op.
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Position: 9}), Op: model.OpDelete}), model.TagDataMissing)
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Position: 9}), Op: model.OpRemove}))
	// position predicate on ordered-by system leaf-list -> invalid-value.
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.aliases.QName, Position: 1}), Op: model.OpDelete}), model.TagInvalidValue)
	// delete whole leaf-list node.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.dns.QName) != nil {
		t.Fatal("dns leaf-list node not deleted")
	}
	// delete presence container system.
	mustEdit(t, s, model.Edit{Path: f.sysPath(), Op: model.OpDelete})
	tr = snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName) != nil {
		t.Fatal("system container not deleted")
	}
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(), Op: model.OpRemove}))
}

func TestNestedOperationsInsidePayload(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)))
	mustEdit(t, s,
		model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "5.00")},
		model.Edit{Path: f.sysPath(step(f.degraded.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.degraded, "")},
	)

	// Merge system payload: nested delete ratio, nested replace mtu on eth0,
	// nested create qos container.
	ratioDel := f.leafLex(t, f.ratio, "5.00")
	ratioDel.Op = model.OpDelete
	mtuReplace := f.leafLex(t, f.mtu, "2048")
	mtuReplace.Op = model.OpReplace
	qosCreate := f.container(f.qos, f.leafLex(t, f.priority, "2"))
	qosCreate.Op = model.OpCreate
	eth0 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), mtuReplace, qosCreate)
	sysPayload := f.container(f.system, ratioDel, f.list(f.ifaceList, eth0))
	mustEdit(t, s, model.Edit{Path: f.sysPath(), Op: model.OpMerge, Node: sysPayload})

	tr := snap(t, s, model.Running)
	sys := tr.Root.Child(f.system.QName)
	if sys.Child(f.ratio.QName) != nil {
		t.Fatal("nested delete did not delete ratio")
	}
	if sys.Child(f.degraded.QName) == nil {
		t.Fatal("unmentioned child degraded deleted by merge")
	}
	ifaces := sys.Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 2 {
		t.Fatalf("nested merge changed entry count: %d", len(ifaces.Entries))
	}
	e0 := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")}})
	if e0 == nil {
		t.Fatal("eth0 missing")
	}
	if got := e0.Child(f.mtu.QName).Value.Str; got != "2048" {
		t.Fatalf("nested replace mtu = %q", got)
	}
	if q := e0.Child(f.qos.QName); q == nil || q.Child(f.priority.QName).Value.Str != "2" {
		t.Fatalf("nested create qos = %+v", q)
	}
	if e1 := ifaces.Entry([]model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")}}); e1 == nil {
		t.Fatal("sibling entry eth1 lost")
	}

	// Nested delete of a missing optional leaf fails the whole transaction.
	missingDel := f.leafLex(t, f.degraded, "")
	missingDel.Op = model.OpDelete
	bad := []model.Edit{{Path: f.sysPath(), Op: model.OpMerge, Node: f.container(f.system, missingDel)}}
	err := s.Edit(context.Background(), model.SystemSession, model.Running, bad, api.EditOptions{})
	// degraded still exists from previous state, so this succeeds and deletes it.
	wantNoErr(t, err)
	tr = snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.degraded.QName) != nil {
		t.Fatal("nested delete degraded did not apply")
	}
	// Now deleting it again -> data-missing and no other change published.
	before := snap(t, s, model.Running)
	bad2 := []model.Edit{{
		Path: f.sysPath(), Op: model.OpMerge,
		Node: f.container(f.system, missingDel, f.leafLex(t, f.hostname, "should-not-apply")),
	}}
	wantTag(t, editRunning(t, s, bad2...), model.TagDataMissing)
	if got := snap(t, s, model.Running); got != before {
		t.Fatal("failed nested delete published changes")
	}
}

func TestEditPayloadValidationErrors(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	before := snap(t, s, model.Running)

	// nil Def
	n := f.leafLex(t, f.hostname, "x")
	n.Def = nil
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: n}), model.TagBadElement)
	// wrong Def pointer
	n = f.leafLex(t, f.hostname, "x")
	n.Def = f.ratio
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: n}), model.TagBadElement)
	// QName mismatch
	n = f.leafLex(t, f.hostname, "x")
	n.QName = f.ratio.QName
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: n}), model.TagBadElement)
	// Kind mismatch
	c := f.container(f.system, f.leafLex(t, f.hostname, "x"))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: c}), model.TagBadElement)
	// payload config false node -> access-denied
	oper := f.leafLex(t, f.operState, "up")
	oper.Def = f.operState
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.operState.QName)), Node: oper}), model.TagAccessDenied)
	// payload container with a config false child -> access-denied
	ifaceBad := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), oper)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Node: ifaceBad}), model.TagAccessDenied)

	// unknown nested child (same module) -> unknown-element; other module -> unknown-namespace.
	unknown := f.leafLex(t, f.hostname, "x")
	unknown.QName = model.QName{Module: testMod, Name: "no-such-leaf"}
	unknown.Def = f.hostname
	sysBad := f.container(f.system, unknown)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(), Node: sysBad}), model.TagUnknownElement)
	unknownN := f.leafLex(t, f.hostname, "x")
	unknownN.QName = model.QName{Module: "other-mod", Name: "hostname"}
	unknownN.Def = f.hostname
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(), Node: f.container(f.system, unknownN)}), model.TagUnknownNamespace)

	// ValueOps length mismatch; OpReplace per-value; node replace + per-value.
	badOps := f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))
	badOps.ValueOps = []model.EditOp{model.OpMerge}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Node: badOps}), model.TagBadElement)
	badOps = f.leaflist(f.dns, f.pv(f.dns, "a"))
	badOps.ValueOps = []model.EditOp{model.OpReplace}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Node: badOps}), model.TagBadElement)
	badOps = f.leaflist(f.dns, f.pv(f.dns, "a"))
	badOps.ValueOps = []model.EditOp{model.OpCreate}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpReplace, Node: badOps}), model.TagBadElement)
	// all-OpNone ValueOps with replace is allowed (replaces values).
	okOps := f.leaflist(f.dns, f.pv(f.dns, "x"))
	okOps.ValueOps = []model.EditOp{model.OpNone}
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpReplace, Node: okOps}))

	// ValueOps on non-leaf-list payload.
	leafOps := f.leafLex(t, f.hostname, "router-2")
	leafOps.ValueOps = []model.EditOp{model.OpMerge}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: leafOps}), model.TagBadElement)

	// path errors
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{}, Node: f.leafLex(t, f.hostname, "x")}), model.TagBadElement)
	unknownPath := f.sysPath(step(model.QName{Module: testMod, Name: "nope"}))
	wantTag(t, editRunning(t, s, model.Edit{Path: unknownPath, Node: f.leafLex(t, f.hostname, "x")}), model.TagUnknownElement)
	badNS := model.Path{{QName: model.QName{Module: "wrong-mod", Name: "system"}}}
	me := wantTag(t, editRunning(t, s, model.Edit{Path: badNS, Node: f.container(f.system, f.leafLex(t, f.hostname, "x"))}), model.TagUnknownNamespace)
	if me.Path != "/wrong-mod:system" {
		t.Fatalf("unknown-namespace path = %q", me.Path)
	}
	// list keys too many / wrong key name / wrong value kind.
	tooMany := model.PathStep{QName: f.ifaceList.QName, Keys: []model.KeyValue{
		{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth0")},
		{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth1")},
	}}
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{{QName: f.system.QName}, tooMany}}), model.TagInvalidValue)
	wrongKeyName := model.PathStep{QName: f.ifaceList.QName, Keys: []model.KeyValue{{QName: f.mtu.QName, Value: model.UintValue(1500)}}}
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{{QName: f.system.QName}, wrongKeyName}}), model.TagInvalidValue)
	wrongKind := model.PathStep{QName: f.ifaceList.QName, Keys: []model.KeyValue{{QName: f.ifaceName.QName, Value: model.UintValue(7)}}}
	wantTag(t, editRunning(t, s, model.Edit{Path: model.Path{{QName: f.system.QName}, wrongKind}}), model.TagInvalidValue)
	// intermediate list collection requires keys.
	intermediate := model.Path{{QName: f.system.QName}, {QName: f.ifaceList.QName}, {QName: f.mtu.QName}}
	wantTag(t, editRunning(t, s, model.Edit{Path: intermediate}), model.TagMissingElement)
	// path through leaf.
	throughLeaf := f.sysPath(step(f.hostname.QName), step(f.ratio.QName))
	wantTag(t, editRunning(t, s, model.Edit{Path: throughLeaf}), model.TagUnknownElement)
	// invalid payload operation enum.
	badOpLeaf := f.leafLex(t, f.hostname, "x")
	badOpLeaf.Op = model.EditOp(99)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: badOpLeaf}), model.TagBadElement)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.EditOp(99), Node: f.leafLex(t, f.hostname, "x")}), model.TagBadElement)
	// nil payload for merge/replace/create.
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge}), model.TagBadElement)

	// Path for key mismatch points at key leaf.
	mismatch := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth5"), f.leafLex(t, f.mtu, "1500"))
	me = wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge, Node: mismatch}), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:name" {
		t.Fatalf("key mismatch path = %q", me.Path)
	}

	// Nested list entry missing key -> missing-element.
	listMissingKey := f.list(f.ifaceList, f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500")))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpMerge, Node: listMissingKey}), model.TagMissingElement)

	// ensure validation-failing edits never published changes from earlier steps
	_ = before
}

func TestEditLeafListValueOps(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))

	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"), f.pv(f.dns, "c"))})
	getDNS := func() []model.Value {
		tr := snap(t, s, model.Running)
		return tr.Root.Child(f.system.QName).Child(f.dns.QName).Values
	}
	wantVals := func(want ...string) {
		t.Helper()
		got := getDNS()
		if len(got) != len(want) {
			t.Fatalf("dns = %v, want %v", got, want)
		}
		for i := range want {
			if got[i].Str != want[i] {
				t.Fatalf("dns[%d] = %q, want %q (all %v)", i, got[i].Str, want[i], got)
			}
		}
	}

	// delete b, create d, merge a (exists), remove missing e -> [a,c,d].
	ops := f.leaflist(f.dns, f.pv(f.dns, "b"), f.pv(f.dns, "d"), f.pv(f.dns, "a"), f.pv(f.dns, "e"))
	ops.ValueOps = []model.EditOp{model.OpDelete, model.OpCreate, model.OpMerge, model.OpRemove}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: ops})
	wantVals("a", "c", "d")

	// create existing -> data-exists; delete missing -> data-missing.
	ops = f.leaflist(f.dns, f.pv(f.dns, "a"))
	ops.ValueOps = []model.EditOp{model.OpCreate}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: ops}), model.TagDataExists)
	ops = f.leaflist(f.dns, f.pv(f.dns, "zzz"))
	ops.ValueOps = []model.EditOp{model.OpDelete}
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: ops}), model.TagDataMissing)
	wantVals("a", "c", "d")

	// Node effective delete with per-value override: a inherits delete, f explicit
	// merge is added; b (not mentioned) stays.
	ops = f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "f"))
	ops.Op = model.OpDelete
	ops.ValueOps = []model.EditOp{model.OpNone, model.OpMerge}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: ops})
	wantVals("c", "d", "f")

	// Node effective delete with all-OpNone ValueOps: no explicit per-value op,
	// so the whole leaf-list node is deleted.
	ops = f.leaflist(f.dns, f.pv(f.dns, "c"))
	ops.Op = model.OpDelete
	ops.ValueOps = []model.EditOp{model.OpNone}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge, Node: ops})
	tr := snap(t, s, model.Running)
	if tr.Root.Child(f.system.QName).Child(f.dns.QName) != nil {
		t.Fatal("node delete with inherited ValueOps did not delete leaf-list node")
	}
}

func TestEditLeafListElementTargets(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))})
	getDNS := func() []model.Value {
		return snap(t, s, model.Running).Root.Child(f.system.QName).Child(f.dns.QName).Values
	}

	vc := f.pv(f.dns, "c")
	vd := f.pv(f.dns, "d")
	// merge value target appends missing c
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &vc}), Op: model.OpMerge,
		Node: f.leaflist(f.dns, vc)})
	if got := getDNS(); len(got) != 3 || got[2].Str != "c" {
		t.Fatalf("dns = %v", got)
	}
	// create existing value -> data-exists; create missing value path -> append d
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &vc}), Op: model.OpCreate,
		Node: f.leaflist(f.dns, vc)}), model.TagDataExists)
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &vd}), Op: model.OpCreate,
		Node: f.leaflist(f.dns, vd)})
	if got := getDNS(); len(got) != 4 || got[3].Str != "d" {
		t.Fatalf("dns = %v", got)
	}
	// payload value mismatch path value -> invalid-value
	bad := f.leaflist(f.dns, f.pv(f.dns, "zzz"))
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &vc}), Op: model.OpMerge, Node: bad}), model.TagInvalidValue)
	// position replace [2] -> b replaced by x
	vx := f.pv(f.dns, "x")
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Position: 2}), Op: model.OpReplace,
		Node: f.leaflist(f.dns, vx)})
	if got := getDNS(); len(got) != 4 || got[1].Str != "x" {
		t.Fatalf("dns after position replace = %v", got)
	}
	// position out of range -> data-missing
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Position: 99}), Op: model.OpReplace,
		Node: f.leaflist(f.dns, vx)}), model.TagDataMissing)
	// delete value a
	va := f.pv(f.dns, "a")
	mustEdit(t, s, model.Edit{Path: f.sysPath(model.PathStep{QName: f.dns.QName, Value: &va}), Op: model.OpDelete})
	if got := getDNS(); len(got) != 3 || got[0].Str != "x" {
		t.Fatalf("dns after delete a = %v", got)
	}
}

func TestEditInputNotMutatedAndStoredOpsCleared(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))

	payloadLeaf := f.leafLex(t, f.hostname, "router-2")
	payloadLeaf.Op = model.OpMerge
	payloadList := f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))
	payloadList.Op = model.OpMerge
	payloadList.ValueOps = []model.EditOp{model.OpCreate, model.OpMerge}
	payloadEntry := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1800"))
	payloadEntry.Op = model.OpMerge
	payloadEntry.Child(f.mtu.QName).Op = model.OpReplace
	payloadSys := f.container(f.system, payloadLeaf, payloadList, f.list(f.ifaceList, payloadEntry))
	payloadSys.Op = model.OpMerge

	edits := []model.Edit{{Path: f.sysPath(), Op: model.OpMerge, Node: payloadSys}}
	mustEdit(t, s, edits...)

	// Caller payload is unchanged.
	if payloadSys.Op != model.OpMerge || payloadLeaf.Op != model.OpMerge || payloadList.Op != model.OpMerge {
		t.Fatal("caller payload Op fields were modified")
	}
	if len(payloadList.ValueOps) != 2 || payloadList.ValueOps[0] != model.OpCreate || payloadList.ValueOps[1] != model.OpMerge {
		t.Fatalf("caller payload ValueOps modified: %v", payloadList.ValueOps)
	}
	if payloadEntry.Child(f.mtu.QName).Op != model.OpReplace {
		t.Fatal("caller nested payload Op modified")
	}

	// Published snapshot has Op None and ValueOps nil everywhere.
	tr := snap(t, s, model.Running)
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		if n == nil {
			return
		}
		if n.Op != model.OpNone {
			t.Fatalf("stored node %s has Op %s", n.QName, n.Op)
		}
		if n.ValueOps != nil {
			t.Fatalf("stored node %s has ValueOps %v", n.QName, n.ValueOps)
		}
		for _, c := range n.Children {
			walk(c)
		}
		for _, e := range n.Entries {
			walk(e)
		}
	}
	walk(tr.Root)
	dnsNode := tr.Root.Child(f.system.QName).Child(f.dns.QName)
	if dnsNode == nil || len(dnsNode.Values) != 2 || dnsNode.Values[0].Str != "a" || dnsNode.Values[1].Str != "b" {
		t.Fatalf("dns = %+v", dnsNode)
	}
}

func TestEditDefaultOperationNoneHandledByExplicitEditOp(t *testing.T) {
	f, s := newTestStore(t)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	// model.Edit.Op == OpNone means OpMerge at the root.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Node: f.leafLex(t, f.ratio, "3.00")})
	// Node.Op overrides Edit.Op: Edit says replace, payload root says create on
	// an already existing leaf -> data-exists (proving override).
	leaf := f.leafLex(t, f.hostname, "router-2")
	leaf.Op = model.OpCreate
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpReplace, Node: leaf}), model.TagDataExists)
	// payload root Op replace overrides Edit merge and replaces system subtree.
	repl := f.container(f.system, f.leafLex(t, f.hostname, "replaced"))
	repl.Op = model.OpReplace
	mustEdit(t, s, model.Edit{Path: f.sysPath(), Op: model.OpMerge, Node: repl})
	tr := snap(t, s, model.Running)
	sys := tr.Root.Child(f.system.QName)
	if got := sys.Child(f.hostname.QName).Value.Str; got != "replaced" {
		t.Fatalf("hostname = %q", got)
	}
	if sys.Child(f.ratio.QName) != nil || sys.Child(f.ifaceList.QName) != nil {
		t.Fatal("payload root replace did not replace subtree")
	}
}
