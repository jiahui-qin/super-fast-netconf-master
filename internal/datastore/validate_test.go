package datastore

import (
	"context"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func replaceRunning(t *testing.T, s *Store, tr *model.Tree) error {
	t.Helper()
	return s.Replace(context.Background(), model.SystemSession, model.Running, tr)
}

func TestValidateMandatoryAndPresence(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	// Empty tree is valid because system is a presence container.
	wantNoErr(t, replaceRunning(t, s, model.NewTree()))

	// Creating system via a child without mandatory hostname fails validation.
	edits := []model.Edit{{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))}}
	me := wantTag(t, editRunning(t, s, edits...), model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:hostname" {
		t.Fatalf("mandatory path = %q", me.Path)
	}
	if tr := snap(t, s, model.Running); len(tr.Root.Children) != 0 {
		t.Fatal("failed mandatory edit published data")
	}

	// Valid seed then delete mandatory hostname -> data-missing and rollback.
	wantNoErr(t, replaceRunning(t, s, f.seedTree(t, "router-1", 1)))
	before := snap(t, s, model.Running)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpDelete}), model.TagDataMissing)
	if got := snap(t, s, model.Running); got != before {
		t.Fatal("delete of mandatory leaf was published")
	}
	// Validate sees an invalid running snapshot if injected through a valid
	// schema-shaped tree (system without hostname).
	tr := model.NewTree()
	tr.Root.Children[f.system.QName] = f.container(f.system)
	wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, tr), model.TagDataMissing)
	wantNoErr(t, s.Validate(ctx, model.Running))
}

// miniSchema builds a schema with a non-presence container holding a mandatory
// leaf, to exercise mandatory enforcement through absent non-presence containers.
func newNonPresenceFixture() (*schemaFixture, *model.Schema, *model.SchemaNode, *model.SchemaNode) {
	f := newSchemaFixture()
	mandatoryLeaf := &model.SchemaNode{QName: qn("required-leaf"), Kind: model.SchemaLeaf, Config: true, Mandatory: true, Type: f.types["string"]}
	box := &model.SchemaNode{QName: qn("box"), Kind: model.SchemaContainer, Config: true,
		Children: []*model.SchemaNode{mandatoryLeaf}, ChildIndex: map[model.QName]*model.SchemaNode{mandatoryLeaf.QName: mandatoryLeaf}}
	f.schema.Data = append(f.schema.Data, box)
	f.schema.DataIndex[box.QName] = box
	// Presence container system also hosts a non-presence child box.
	f.system.Children = append(f.system.Children, box)
	f.system.ChildIndex[box.QName] = box
	return f, f.schema, box, mandatoryLeaf
}

func TestValidateMandatoryInNonPresenceContainer(t *testing.T) {
	f, sch, box, leaf := newNonPresenceFixture()
	s := New(sch, nil)
	ctx := context.Background()
	// Top-level box is non-presence: empty tree is invalid because required-leaf
	// is mandatory.
	err := s.Replace(ctx, model.SystemSession, model.Running, model.NewTree())
	me := wantTag(t, err, model.TagDataMissing)
	if me.Path != "/example-system:box/example-system:required-leaf" {
		t.Fatalf("non-presence mandatory path = %q", me.Path)
	}
	// Supplying box with the required leaf makes it valid.
	tr := model.NewTree()
	tr.Root.Children[box.QName] = f.container(box, f.leafRaw(leaf, model.StringValue("ok")))
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, tr))
	// Once the presence container exists, its absent non-presence child still
	// requires the mandatory leaf; supplying the child box fixes it.
	tr2 := model.NewTree()
	tr2.Root.Children[box.QName] = f.container(box, f.leafRaw(leaf, model.StringValue("ok")))
	tr2.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	me = wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, tr2), model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:box/example-system:required-leaf" {
		t.Fatalf("nested non-presence path = %q", me.Path)
	}
	tr2.Root.Children[f.system.QName].Children[box.QName] = f.container(box, f.leafRaw(leaf, model.StringValue("nested")))
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, tr2))
}

func TestValidateMinMaxElements(t *testing.T) {
	f := newSchemaFixture()
	f.ifaceList.MinElements = 1
	s := New(f.schema, nil)
	ctx := context.Background()
	// Empty tree valid (presence system absent).
	wantNoErr(t, replaceRunning(t, s, model.NewTree()))
	// System present without interface -> data-missing.
	tr := model.NewTree()
	tr.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	me := wantTag(t, s.Replace(ctx, model.SystemSession, model.Running, tr), model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:interface" {
		t.Fatalf("list min-elements path = %q", me.Path)
	}
	// One entry satisfies min-elements.
	tr.Root.Children[f.system.QName].Children[f.ifaceList.QName] = f.list(f.ifaceList,
		f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500")))
	wantNoErr(t, replaceRunning(t, s, tr))

	// Leaf-list min/max.
	f2 := newSchemaFixture()
	f2.dns.MinElements = 1
	f2.dns.MaxElements = 2
	s2 := New(f2.schema, nil)
	tr2 := model.NewTree()
	tr2.Root.Children[f2.system.QName] = f2.container(f2.system, f2.leafLex(t, f2.hostname, "router"))
	me = wantTag(t, s2.Replace(ctx, model.SystemSession, model.Running, tr2), model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:dns-server" {
		t.Fatalf("leaf-list min-elements path = %q", me.Path)
	}
	tr2.Root.Children[f2.system.QName].Children[f2.dns.QName] = f2.leaflist(f2.dns, f2.pv(f2.dns, "a"), f2.pv(f2.dns, "b"), f2.pv(f2.dns, "c"))
	me = wantTag(t, s2.Replace(ctx, model.SystemSession, model.Running, tr2), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:dns-server" {
		t.Fatalf("leaf-list max-elements path = %q", me.Path)
	}
	tr2.Root.Children[f2.system.QName].Children[f2.dns.QName] = f2.leaflist(f2.dns, f2.pv(f2.dns, "a"))
	wantNoErr(t, s2.Replace(ctx, model.SystemSession, model.Running, tr2))

	// List max-elements 64 (fixture default).
	f3, s3 := newTestStore(t)
	tr3 := f3.seedTree(t, "router", 65)
	me = wantTag(t, replaceRunning(t, s3, tr3), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface" {
		t.Fatalf("list max-elements path = %q", me.Path)
	}
	wantNoErr(t, replaceRunning(t, s3, f3.seedTree(t, "router", 64)))
}

func TestValidateKeysAndLeafListDuplicates(t *testing.T) {
	f, s := newTestStore(t)
	mkIface := func(name string) *model.Node {
		return f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, name), f.leafLex(t, f.mtu, "1500"))
	}
	base := func(entries ...*model.Node) *model.Tree {
		tr := model.NewTree()
		tr.Root.Children[f.system.QName] = f.container(f.system,
			f.leafLex(t, f.hostname, "router"),
			f.list(f.ifaceList, entries...))
		return tr
	}
	// Duplicate keys -> data-exists with entry path.
	err := replaceRunning(t, s, base(mkIface("eth0"), mkIface("eth0")))
	me := wantTag(t, err, model.TagDataExists)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']" {
		t.Fatalf("duplicate key path = %q", me.Path)
	}
	// Missing key -> missing-element.
	missing := f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))
	wantTag(t, replaceRunning(t, s, base(missing)), model.TagMissingElement)
	// Key with wrong Value kind -> invalid-value at entry/key.
	wrongKind := f.entry(f.ifaceList, f.leafRaw(f.ifaceName, model.UintValue(7)), f.leafLex(t, f.mtu, "1500"))
	me = wantTag(t, replaceRunning(t, s, base(wrongKind)), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='7']/example-system:name" {
		t.Fatalf("key invalid-value path = %q", me.Path)
	}
	// Key value violates length constraint (empty string).
	emptyName := f.entry(f.ifaceList, f.leafRaw(f.ifaceName, model.StringValue("")), f.leafLex(t, f.mtu, "1500"))
	wantTag(t, replaceRunning(t, s, base(emptyName)), model.TagInvalidValue)

	// Duplicate leaf-list values -> data-exists with value path.
	tr := model.NewTree()
	tr.Root.Children[f.system.QName] = f.container(f.system,
		f.leafLex(t, f.hostname, "router"),
		f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "a")))
	me = wantTag(t, replaceRunning(t, s, tr), model.TagDataExists)
	if me.Path != "/example-system:system/example-system:dns-server[.='a']" {
		t.Fatalf("duplicate leaf-list path = %q", me.Path)
	}
	// Non-canonical leaf-list value -> invalid-value with value path.
	bad := f.leaflist(f.dns, model.UintValue(5))
	tr.Root.Children[f.system.QName].Children[f.dns.QName] = bad
	me = wantTag(t, replaceRunning(t, s, tr), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:dns-server[.='5']" {
		t.Fatalf("invalid leaf-list value path = %q", me.Path)
	}
}

func TestValidateUnique(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	mkService := func(name, port, proto string) *model.Node {
		return f.entry(f.serviceList,
			f.leafLex(t, f.serviceName, name),
			f.leafLex(t, f.servicePort, port),
			f.leafLex(t, f.serviceProto, proto))
	}
	tree := func(entries ...*model.Node) *model.Tree {
		tr := model.NewTree()
		tr.Root.Children[f.system.QName] = f.container(f.system,
			f.leafLex(t, f.hostname, "router"),
			f.list(f.serviceList, entries...))
		return tr
	}
	// Duplicate (port, proto) tuple -> data-exists at duplicate entry.
	err := replaceRunning(t, s, tree(mkService("a", "80", "tcp"), mkService("b", "80", "tcp")))
	me := wantTag(t, err, model.TagDataExists)
	if me.Path != "/example-system:system/example-system:service[example-system:name='b']" {
		t.Fatalf("unique path = %q", me.Path)
	}
	// Different tuple values are valid.
	wantNoErr(t, replaceRunning(t, s, tree(mkService("a", "80", "tcp"), mkService("b", "80", "udp"), mkService("c", "443", "tcp"))))

	// Unique conflict through Edit rolls back atomically.
	wantNoErr(t, replaceRunning(t, s, tree(mkService("a", "80", "tcp"))))
	before := snap(t, s, model.Running)
	edits := []model.Edit{
		{Path: f.sysPath(step(f.serviceList.QName)), Op: model.OpMerge, Node: f.list(f.serviceList, mkService("b", "80", "tcp"))},
	}
	wantTag(t, editRunning(t, s, edits...), model.TagDataExists)
	if got := snap(t, s, model.Running); got != before {
		t.Fatal("failed unique edit published changes")
	}
	// Missing tuple leaf entries are skipped by the MVP unique check.
	noProto := f.entry(f.serviceList, f.leafLex(t, f.serviceName, "a"), f.leafLex(t, f.servicePort, "80"))
	noProto2 := f.entry(f.serviceList, f.leafLex(t, f.serviceName, "b"), f.leafLex(t, f.servicePort, "80"))
	wantNoErr(t, replaceRunning(t, s, tree(noProto, noProto2)))
	_ = ctx
}

func TestValidateChoices(t *testing.T) {
	f, s := newTestStore(t)
	mkIface := func(extra ...*model.Node) *model.Tree {
		children := []*model.Node{f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500")}
		children = append(children, extra...)
		tr := model.NewTree()
		tr.Root.Children[f.system.QName] = f.container(f.system,
			f.leafLex(t, f.hostname, "router"),
			f.list(f.ifaceList, f.entry(f.ifaceList, children...)))
		return tr
	}
	// Both cases present -> invalid-value at the parent entry path.
	err := replaceRunning(t, s, mkIface(f.leafLex(t, f.ipv4, "1.1.1.1"), f.leafLex(t, f.ipv6, "::1")))
	me := wantTag(t, err, model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']" {
		t.Fatalf("choice conflict path = %q", me.Path)
	}
	// Single case valid; no case valid when choice is not mandatory.
	wantNoErr(t, replaceRunning(t, s, mkIface(f.leafLex(t, f.ipv4, "1.1.1.1"))))
	wantNoErr(t, replaceRunning(t, s, mkIface(f.leafLex(t, f.ipv6, "::1"))))
	wantNoErr(t, replaceRunning(t, s, mkIface()))

	// Mandatory choice requires one case.
	f2 := newSchemaFixture()
	f2.choice.Mandatory = true
	s2 := New(f2.schema, nil)
	mk2 := func(extra ...*model.Node) *model.Tree {
		children := []*model.Node{f2.leafLex(t, f2.ifaceName, "eth0")}
		children = append(children, extra...)
		tr := model.NewTree()
		tr.Root.Children[f2.system.QName] = f2.container(f2.system,
			f2.leafLex(t, f2.hostname, "router"),
			f2.list(f2.ifaceList, f2.entry(f2.ifaceList, children...)))
		return tr
	}
	me = wantTag(t, replaceRunning(t, s2, mk2()), model.TagDataMissing)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']" {
		t.Fatalf("mandatory choice path = %q", me.Path)
	}
	wantNoErr(t, replaceRunning(t, s2, mk2(f2.leafLex(t, f2.ipv4, "1.1.1.1"))))

	// Mandatory leaf inside an inactive case is not required.
	f3 := newSchemaFixture()
	f3.ipv4.Mandatory = true
	s3 := New(f3.schema, nil)
	tr3 := model.NewTree()
	tr3.Root.Children[f3.system.QName] = f3.container(f3.system,
		f3.leafLex(t, f3.hostname, "router"),
		f3.list(f3.ifaceList, f3.entry(f3.ifaceList,
			f3.leafLex(t, f3.ifaceName, "eth0"), f3.leafLex(t, f3.ipv6, "::1"))))
	wantNoErr(t, replaceRunning(t, s3, tr3))
}

func TestValidateLeafrefRequireInstance(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	// Seed: two interfaces; eth0 has parent/sibling leafrefs pointing to eth1.
	tr := model.NewTree()
	eth0 := f.entry(f.ifaceList,
		f.leafLex(t, f.ifaceName, "eth0"),
		f.leafLex(t, f.mtu, "1500"),
		f.leafLex(t, f.parentRef, "eth1"),
		f.leafLex(t, f.siblingRef, "eth0"),
	)
	eth1 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth1"), f.leafLex(t, f.mtu, "1500"))
	tr.Root.Children[f.system.QName] = f.container(f.system,
		f.leafLex(t, f.hostname, "router"),
		f.list(f.ifaceList, eth0, eth1))
	wantNoErr(t, replaceRunning(t, s, tr))

	// Valid absolute (branch over all list entries) and relative leafrefs pass
	// via Edit too.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.parentRef.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.parentRef, "eth0")})
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.parentRef.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.parentRef, "eth1")})

	// Dangling absolute leafref -> invalid-value at the leafref leaf path.
	err := editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.parentRef.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.parentRef, "ethX")})
	me := wantTag(t, err, model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:parent" {
		t.Fatalf("dangling parent path = %q", me.Path)
	}
	// Relative sibling-name targets the same entry's name only.
	err = editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.siblingRef.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.siblingRef, "eth1")})
	me = wantTag(t, err, model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:sibling-name" {
		t.Fatalf("sibling-name path = %q", me.Path)
	}
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.siblingRef.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.siblingRef, "eth0")}))

	// Deleting the referenced entry is rejected with error-path to the dangling
	// leafref leaf; both target and candidate remain unchanged.
	wantNoErr(t, s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate))
	before := snap(t, s, model.Candidate)
	err = s.Edit(ctx, model.SystemSession, model.Candidate, []model.Edit{{Path: f.sysPath(f.ifaceStep("eth1")), Op: model.OpDelete}}, api.EditOptions{})
	me = wantTag(t, err, model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:parent" {
		t.Fatalf("delete referenced entry path = %q", me.Path)
	}
	if got := snap(t, s, model.Candidate); got != before {
		t.Fatal("failed delete of referenced entry published candidate")
	}

	// current() predicate: leafref on a leaf under system targets the interface
	// whose name equals hostname, checks its mtu.
	tr2 := model.NewTree()
	e0 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "9000"))
	e1 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth1"), f.leafLex(t, f.mtu, "1500"))
	tr2.Root.Children[f.system.QName] = f.container(f.system,
		f.leafLex(t, f.hostname, "eth1"),
		f.list(f.ifaceList, e0, e1),
		f.leafLex(t, f.selfMtu, "1500"))
	wantNoErr(t, replaceRunning(t, s, tr2))
	tr2.Root.Children[f.system.QName].Children[f.selfMtu.QName] = f.leafLex(t, f.selfMtu, "9000")
	me = wantTag(t, replaceRunning(t, s, tr2), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:self-mtu" {
		t.Fatalf("current() leafref path = %q", me.Path)
	}
	tr2.Root.Children[f.system.QName].Children[f.selfMtu.QName] = f.leafLex(t, f.selfMtu, "1500")
	wantNoErr(t, replaceRunning(t, s, tr2))
	// Hostname matching no interface -> target set empty -> invalid-value.
	tr2.Root.Children[f.system.QName].Children[f.hostname.QName] = f.leafLex(t, f.hostname, "nope")
	wantTag(t, replaceRunning(t, s, tr2), model.TagInvalidValue)

	// Cross-module leafref (top-level aux-mod:aux-ref -> example-system:hostname).
	tr3 := model.NewTree()
	tr3.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	tr3.Root.Children[f.auxRef.QName] = f.leafLex(t, f.auxRef, "router")
	wantNoErr(t, replaceRunning(t, s, tr3))
	tr3.Root.Children[f.auxRef.QName] = f.leafLex(t, f.auxRef, "other")
	me = wantTag(t, replaceRunning(t, s, tr3), model.TagInvalidValue)
	if me.Path != "/aux-mod:aux-ref" {
		t.Fatalf("cross-module leafref path = %q", me.Path)
	}

	// Leafref used as list key.
	tr4 := model.NewTree()
	tr4.Root.Children[f.system.QName] = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	tr4.Root.Children[f.linkList.QName] = f.list(f.linkList, f.entry(f.linkList, f.leafLex(t, f.linkKey, "router")))
	wantNoErr(t, replaceRunning(t, s, tr4))
	tr4.Root.Children[f.linkList.QName] = f.list(f.linkList, f.entry(f.linkList, f.leafLex(t, f.linkKey, "missing")))
	wantTag(t, replaceRunning(t, s, tr4), model.TagInvalidValue)

	// Leafref to a leaf-list target: any value in Values satisfies.
	tr5 := model.NewTree()
	tr5.Root.Children[f.sink.QName] = f.leaflist(f.sink, f.pv(f.sink, "a"), f.pv(f.sink, "b"))
	tr5.Root.Children[f.sinkRef.QName] = f.leafLex(t, f.sinkRef, "b")
	wantNoErr(t, replaceRunning(t, s, tr5))
	tr5.Root.Children[f.sinkRef.QName] = f.leafLex(t, f.sinkRef, "c")
	wantTag(t, replaceRunning(t, s, tr5), model.TagInvalidValue)
}

func TestValidateLeafrefRequireInstanceFalse(t *testing.T) {
	f := newSchemaFixture()
	// Explicit require-instance false: dangling values pass type validation.
	f.parentRef.Type.RequireInstance = false
	f.parentRef.Type.HasRequireInstance = true
	s := New(f.schema, nil)
	tr := f.seedTree(t, "router", 1)
	eth0 := tr.Root.Children[f.system.QName].Child(f.ifaceList.QName).Entries[0]
	eth0.Children[f.parentRef.QName] = f.leafLex(t, f.parentRef, "does-not-exist")
	wantNoErr(t, replaceRunning(t, s, tr))
}

func TestValidateValueConstraints(t *testing.T) {
	f, s := newTestStore(t)
	mkTree := func(mutate func(sys *model.Node, iface *model.Node)) *model.Tree {
		eth0 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500"))
		sys := f.container(f.system, f.leafLex(t, f.hostname, "router"), f.list(f.ifaceList, eth0))
		mutate(sys, eth0)
		tr := model.NewTree()
		tr.Root.Children[f.system.QName] = sys
		return tr
	}
	// Range bounds on mtu.
	mtuLow := mkTree(func(_ *model.Node, e *model.Node) { e.Children[f.mtu.QName] = f.leafRaw(f.mtu, model.UintValue(67)) })
	me := wantTag(t, replaceRunning(t, s, mtuLow), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu" {
		t.Fatalf("mtu range path = %q", me.Path)
	}
	mtuHigh := mkTree(func(_ *model.Node, e *model.Node) { e.Children[f.mtu.QName] = f.leafRaw(f.mtu, model.UintValue(9217)) })
	wantTag(t, replaceRunning(t, s, mtuHigh), model.TagInvalidValue)
	// Hostname pattern.
	badHost := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.hostname.QName] = f.leafRaw(f.hostname, model.StringValue("-bad"))
	})
	me = wantTag(t, replaceRunning(t, s, badHost), model.TagInvalidValue)
	if me.Path != "/example-system:system/example-system:hostname" {
		t.Fatalf("hostname pattern path = %q", me.Path)
	}
	// Identityref: base itself is not assignable; unknown identity rejected;
	// derived loopback accepted.
	baseVal := f.leafRaw(f.ifaceType, model.IdentityRefValue(testMod, "interface-type"))
	badID := mkTree(func(_ *model.Node, e *model.Node) { e.Children[f.ifaceType.QName] = baseVal })
	wantTag(t, replaceRunning(t, s, badID), model.TagInvalidValue)
	unknownVal := f.leafRaw(f.ifaceType, model.IdentityRefValue(testMod, "nope"))
	badID = mkTree(func(_ *model.Node, e *model.Node) { e.Children[f.ifaceType.QName] = unknownVal })
	wantTag(t, replaceRunning(t, s, badID), model.TagInvalidValue)
	okID := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.ifaceType.QName] = f.leafLex(t, f.ifaceType, "example-system:loopback")
	})
	wantNoErr(t, replaceRunning(t, s, okID))
	// Union: uint16 lexical and string lexical select different Kinds; empty
	// string violates string length 1..64.
	uInt := mkTree(func(_ *model.Node, e *model.Node) { e.Children[f.address.QName] = f.leafLex(t, f.address, "8080") })
	wantNoErr(t, replaceRunning(t, s, uInt))
	uStr := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.address.QName] = f.leafLex(t, f.address, "host.local")
	})
	wantNoErr(t, replaceRunning(t, s, uStr))
	uBad := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.address.QName] = f.leafRaw(f.address, model.StringValue(""))
	})
	wantTag(t, replaceRunning(t, s, uBad), model.TagInvalidValue)
	// decimal64 must be canonical with exact fraction digits and range.
	decBad := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.ratio.QName] = f.leafRaw(f.ratio, model.DecimalValue("12.500"))
	})
	wantTag(t, replaceRunning(t, s, decBad), model.TagInvalidValue)
	decRange := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.ratio.QName] = f.leafRaw(f.ratio, model.DecimalValue("100.01"))
	})
	wantTag(t, replaceRunning(t, s, decRange), model.TagInvalidValue)
	decOK := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.ratio.QName] = f.leafRaw(f.ratio, model.DecimalValue("12.50"))
	})
	wantNoErr(t, replaceRunning(t, s, decOK))
	// bits canonical order.
	bitsBad := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.capabilities.QName] = f.leafRaw(f.capabilities, model.BitsValue("jumbo", "autoneg"))
	})
	wantTag(t, replaceRunning(t, s, bitsBad), model.TagInvalidValue)
	bitsOK := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.capabilities.QName] = f.leafRaw(f.capabilities, model.BitsValue("autoneg", "jumbo"))
	})
	wantNoErr(t, replaceRunning(t, s, bitsOK))
	// binary strict base64.
	binBad := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.payload.QName] = f.leafRaw(f.payload, model.Value{Kind: model.KindBinary, Str: "a"})
	})
	wantTag(t, replaceRunning(t, s, binBad), model.TagInvalidValue)
	binOK := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.payload.QName] = f.leafRaw(f.payload, model.BinaryValue([]byte("hi")))
	})
	wantNoErr(t, replaceRunning(t, s, binOK))
	// enumeration.
	enumBad := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.adminState.QName] = f.leafRaw(f.adminState, model.EnumValue("bogus"))
	})
	wantTag(t, replaceRunning(t, s, enumBad), model.TagInvalidValue)
	// empty leaf rejects non-empty kind.
	emptyBad := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.degraded.QName] = f.leafRaw(f.degraded, model.StringValue("x"))
	})
	wantTag(t, replaceRunning(t, s, emptyBad), model.TagInvalidValue)
	// instance-identifier invalid canonical path.
	iidBad := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.endpoint.QName] = f.leafRaw(f.endpoint, model.InstanceIDValue("/bad-path"))
	})
	wantTag(t, replaceRunning(t, s, iidBad), model.TagInvalidValue)
	iidOK := mkTree(func(sys *model.Node, _ *model.Node) {
		sys.Children[f.endpoint.QName] = f.leafLex(t, f.endpoint, "/example-system:system/example-system:hostname")
	})
	wantNoErr(t, replaceRunning(t, s, iidOK))
	// anydata invalid RawFormat.
	anyBad := mkTree(func(_ *model.Node, e *model.Node) {
		e.Children[f.opaque.QName] = f.anydata(f.opaque, []byte("{}"), model.Encoding("yaml"))
	})
	wantTag(t, replaceRunning(t, s, anyBad), model.TagInvalidValue)
}

func TestValidateMalformedStoredTrees(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	mkSys := func(sys *model.Node) *model.Tree {
		tr := model.NewTree()
		tr.Root.Children[f.system.QName] = sys
		return tr
	}
	// Wrong Def pointer.
	sys := f.container(f.system, f.leafLex(t, f.hostname, "router"))
	sys.Child(f.hostname.QName).Def = f.ratio
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagBadElement)
	// QName mismatch with Def.
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	sys.Child(f.hostname.QName).QName = f.ratio.QName
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagBadElement)
	// Kind mismatch.
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	sys.Child(f.hostname.QName).Kind = model.NodeContainer
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagBadElement)
	// Unknown child and unknown namespace.
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	uk := f.leafLex(t, f.hostname, "x")
	uk.QName = model.QName{Module: testMod, Name: "nope"}
	sys.Children[uk.QName] = uk
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagUnknownElement)
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	un := f.leafLex(t, f.hostname, "x")
	un.QName = model.QName{Module: "wrong-mod", Name: "hostname"}
	sys.Children[un.QName] = un
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagUnknownNamespace)
	// config false node in stored tree -> access-denied.
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"))
	ethOper := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.operState, "up"))
	sys.Children[f.ifaceList.QName] = f.list(f.ifaceList, ethOper)
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagAccessDenied)
	// Wrong root shape.
	tr := model.NewTree()
	tr.Root.Def = f.system
	wantTag(t, replaceRunning(t, s, tr), model.TagBadElement)
	tr = model.NewTree()
	tr.Root.Kind = model.NodeLeaf
	wantTag(t, replaceRunning(t, s, tr), model.TagBadElement)
	// List node with Children map is malformed.
	badList := f.list(f.ifaceList)
	badList.Children = map[model.QName]*model.Node{f.hostname.QName: f.leafLex(t, f.hostname, "x")}
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"), badList)
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagBadElement)
	// List entry with wrong Def.
	badEntry := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"))
	badEntry.Def = f.system
	sys = f.container(f.system, f.leafLex(t, f.hostname, "router"), f.list(f.ifaceList, badEntry))
	wantTag(t, replaceRunning(t, s, mkSys(sys)), model.TagBadElement)
	// Input tree edit metadata is ignored/cleared by Replace and validation
	// rejects nothing because the published copy clears it.
	leaf := f.leafLex(t, f.hostname, "meta")
	leaf.Op = model.OpDelete
	sys = f.container(f.system, leaf)
	wantNoErr(t, replaceRunning(t, s, mkSys(sys)))
	got := snap(t, s, model.Running).Root.Child(f.system.QName).Child(f.hostname.QName)
	if got == nil || got.Op != model.OpNone {
		t.Fatalf("Replace did not clear Op: %+v", got)
	}
	_ = ctx
}

func TestValidateAbsentConfigFalseMandatory(t *testing.T) {
	f := newSchemaFixture()
	stateLeaf := &model.SchemaNode{QName: qn("counter"), Kind: model.SchemaLeaf, Config: false, Mandatory: true, Type: f.types["string"]}
	state := &model.SchemaNode{
		QName: qn("stats"), Kind: model.SchemaContainer, Config: false,
		Children:   []*model.SchemaNode{stateLeaf},
		ChildIndex: map[model.QName]*model.SchemaNode{stateLeaf.QName: stateLeaf},
	}
	f.schema.Data = append(f.schema.Data, state)
	f.schema.DataIndex[state.QName] = state
	s := New(f.schema, nil)

	// State schema is absent from configuration datastores; its mandatory
	// child must not make an empty configuration invalid (ARCH §6.5 item 7).
	wantNoErr(t, replaceRunning(t, s, model.NewTree()))
	// Present config-false data is still rejected with access-denied.
	tr := model.NewTree()
	tr.Root.Children[state.QName] = f.container(state, f.leafRaw(stateLeaf, model.StringValue("1")))
	wantTag(t, replaceRunning(t, s, tr), model.TagAccessDenied)
}
