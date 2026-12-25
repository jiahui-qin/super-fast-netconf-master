package netconf

import (
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func testLeafNode(schema *model.Schema, def *model.SchemaNode, lex string) *model.Node {
	v, err := value.Parse(schema, def.Type, lex)
	if err != nil {
		panic(err)
	}
	n := model.NewLeaf(def.QName, v)
	n.Def = def
	return n
}

func testContainerNode(def *model.SchemaNode) *model.Node {
	n := model.NewContainer(def.QName)
	n.Def = def
	return n
}

func testEntryNode(def *model.SchemaNode, keys ...string) *model.Node {
	e := model.NewListEntry(def.QName)
	e.Def = def
	for i, kq := range def.Keys {
		kd := def.Child(kq)
		leaf := model.NewLeaf(kd.QName, model.StringValue(keys[i]))
		leaf.Def = kd
		e.Children[kd.QName] = leaf
	}
	return e
}

func TestEditsFromTreeMergeAndReplace(t *testing.T) {
	schema := testSchema()
	systemDef := schema.RootData(q(modEx, "system"))
	hostDef := systemDef.Child(q(modEx, "hostname"))
	sys := testContainerNode(systemDef)
	host := testLeafNode(schema, hostDef, "r1")
	sys.Children[host.QName] = host
	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys

	edits, err := EditsFromTree(schema, tree, DefaultMerge)
	if err != nil {
		t.Fatalf("EditsFromTree(merge): %v", err)
	}
	if len(edits) != 1 || edits[0].Op != model.OpMerge || edits[0].Node != sys {
		t.Fatalf("merge edits = %+v", edits)
	}
	wantPath := model.Path{{QName: sys.QName}}
	if !edits[0].Path.Equal(wantPath) {
		t.Fatalf("merge path = %s, want %s", edits[0].Path, wantPath)
	}

	edits, err = EditsFromTree(schema, tree, DefaultReplace)
	if err != nil || len(edits) != 1 || edits[0].Op != model.OpReplace || edits[0].Node != sys {
		t.Fatalf("replace edits = %+v, %v", edits, err)
	}
	// Payload untouched.
	if sys.Op != model.OpNone || host.Op != model.OpNone {
		t.Fatal("EditsFromTree mutated payload ops")
	}
	// Empty/nil tree yields no edits.
	if edits, err := EditsFromTree(schema, model.NewTree(), DefaultMerge); err != nil || len(edits) != 0 {
		t.Fatalf("empty tree = %v, %v", edits, err)
	}
	if edits, err := EditsFromTree(schema, nil, DefaultNone); err != nil || len(edits) != 0 {
		t.Fatalf("nil tree = %v, %v", edits, err)
	}
}

func TestEditsFromTreeNoneSkipsAndEmitsPaths(t *testing.T) {
	schema := testSchema()
	systemDef := schema.RootData(q(modEx, "system"))
	hostDef := systemDef.Child(q(modEx, "hostname"))
	mtuDef := systemDef.Child(q(modEx, "mtu"))
	sys := testContainerNode(systemDef)
	host := testLeafNode(schema, hostDef, "r1")
	mtu := testLeafNode(schema, mtuDef, "1500")
	mtu.Op = model.OpReplace
	sys.Children[host.QName] = host
	sys.Children[mtu.QName] = mtu
	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys

	edits, err := EditsFromTree(schema, tree, DefaultNone)
	if err != nil {
		t.Fatalf("EditsFromTree(none): %v", err)
	}
	if len(edits) != 1 {
		t.Fatalf("edits = %+v", edits)
	}
	want := model.Path{{QName: sys.QName}, {QName: mtu.QName}}
	if !edits[0].Path.Equal(want) || edits[0].Op != model.OpReplace || edits[0].Node != mtu {
		t.Fatalf("edit = path %s op %s node %p", edits[0].Path, edits[0].Op, edits[0].Node)
	}
	if host.Op != model.OpNone || sys.Op != model.OpNone {
		t.Fatal("payload mutated")
	}

	// No explicit ops anywhere -> no edits.
	sys2 := testContainerNode(systemDef)
	sys2.Children[hostDef.QName] = testLeafNode(schema, hostDef, "r2")
	tree2 := model.NewTree()
	tree2.Root.Children[sys2.QName] = sys2
	edits, err = EditsFromTree(schema, tree2, DefaultNone)
	if err != nil || len(edits) != 0 {
		t.Fatalf("unannotated none = %v, %v", edits, err)
	}
}

func TestEditsFromTreeNoneListEntriesAndKeys(t *testing.T) {
	schema := testSchema()
	systemDef := schema.RootData(q(modEx, "system"))
	ifaceDef := systemDef.Child(q(modEx, "interface"))
	mtuDef := ifaceDef.Child(q(modEx, "mtu"))
	adminDef := ifaceDef.Child(q(modEx, "admin-state"))

	sys := testContainerNode(systemDef)
	list := model.NewList(ifaceDef.QName)
	list.Def = ifaceDef
	e1 := testEntryNode(ifaceDef, "eth0")
	admin := testLeafNode(schema, adminDef, "down")
	admin.Op = model.OpDelete
	e1.Children[admin.QName] = admin
	e2 := testEntryNode(ifaceDef, "eth1")
	e2.Op = model.OpMerge
	mtu := testLeafNode(schema, mtuDef, "1500")
	e2.Children[mtu.QName] = mtu
	// A third unannotated entry is skipped.
	e3 := testEntryNode(ifaceDef, "eth2")
	list.Entries = []*model.Node{e1, e2, e3}
	sys.Children[list.QName] = list
	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys

	edits, err := EditsFromTree(schema, tree, DefaultNone)
	if err != nil {
		t.Fatalf("EditsFromTree: %v", err)
	}
	if len(edits) != 2 {
		t.Fatalf("edits count = %d: %+v", len(edits), edits)
	}
	p0 := model.Path{
		{QName: sys.QName},
		{QName: ifaceDef.QName},
		{QName: ifaceDef.QName, Keys: []model.KeyValue{{QName: q(modEx, "name"), Value: model.StringValue("eth0")}}},
		{QName: adminDef.QName},
	}
	if !edits[0].Path.Equal(p0) || edits[0].Op != model.OpDelete || edits[0].Node != admin {
		t.Fatalf("edit0 = path %s op %s", edits[0].Path, edits[0].Op)
	}
	p1 := model.Path{
		{QName: sys.QName},
		{QName: ifaceDef.QName},
		{QName: ifaceDef.QName, Keys: []model.KeyValue{{QName: q(modEx, "name"), Value: model.StringValue("eth1")}}},
	}
	if !edits[1].Path.Equal(p1) || edits[1].Op != model.OpMerge || edits[1].Node != e2 {
		t.Fatalf("edit1 = path %s op %s node %p", edits[1].Path, edits[1].Op, edits[1].Node)
	}

	// Missing key on an entry that needs a path -> missing-element.
	bad := testContainerNode(systemDef)
	badList := model.NewList(ifaceDef.QName)
	badList.Def = ifaceDef
	badEntry := model.NewListEntry(ifaceDef.QName)
	badEntry.Def = ifaceDef
	badAdmin := testLeafNode(schema, adminDef, "down")
	badAdmin.Op = model.OpDelete
	badEntry.Children[badAdmin.QName] = badAdmin
	badList.Entries = []*model.Node{badEntry}
	bad.Children[badList.QName] = badList
	badTree := model.NewTree()
	badTree.Root.Children[bad.QName] = bad
	if _, err := EditsFromTree(schema, badTree, DefaultNone); !model.HasTag(err, model.TagMissingElement) {
		t.Fatalf("missing key err = %v, want missing-element", err)
	}
}

func TestEditsFromTreeNoneListCollectionOps(t *testing.T) {
	schema := testSchema()
	systemDef := schema.RootData(q(modEx, "system"))
	ifaceDef := systemDef.Child(q(modEx, "interface"))

	// List node with explicit op and entries -> per-entry edits.
	sys := testContainerNode(systemDef)
	list := model.NewList(ifaceDef.QName)
	list.Def = ifaceDef
	list.Op = model.OpCreate
	e1 := testEntryNode(ifaceDef, "eth0")
	e2 := testEntryNode(ifaceDef, "eth1")
	list.Entries = []*model.Node{e1, e2}
	sys.Children[list.QName] = list
	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys
	edits, err := EditsFromTree(schema, tree, DefaultNone)
	if err != nil || len(edits) != 2 {
		t.Fatalf("list entries edits = %+v, %v", edits, err)
	}
	for i, wantKey := range []string{"eth0", "eth1"} {
		if edits[i].Op != model.OpCreate || edits[i].Node != list.Entries[i] {
			t.Fatalf("edit %d op/node = %s/%p", i, edits[i].Op, edits[i].Node)
		}
		if len(edits[i].Path) != 3 || edits[i].Path[2].Keys[0].Value.Str != wantKey {
			t.Fatalf("edit %d path = %s", i, edits[i].Path)
		}
	}

	// Empty list with explicit delete -> collection path edit.
	sys2 := testContainerNode(systemDef)
	list2 := model.NewList(ifaceDef.QName)
	list2.Def = ifaceDef
	list2.Op = model.OpDelete
	sys2.Children[list2.QName] = list2
	tree2 := model.NewTree()
	tree2.Root.Children[sys2.QName] = sys2
	edits, err = EditsFromTree(schema, tree2, DefaultNone)
	if err != nil || len(edits) != 1 {
		t.Fatalf("empty list edits = %+v, %v", edits, err)
	}
	want := model.Path{{QName: sys2.QName}, {QName: ifaceDef.QName}}
	if !edits[0].Path.Equal(want) || edits[0].Op != model.OpDelete || edits[0].Node != list2 {
		t.Fatalf("empty list edit = %s %s", edits[0].Path, edits[0].Op)
	}

	// Container explicit op stops recursion and keeps the subtree payload.
	sys3 := testContainerNode(systemDef)
	sys3.Op = model.OpReplace
	child := testLeafNode(schema, systemDef.Child(q(modEx, "hostname")), "r9")
	child.Op = model.OpDelete
	sys3.Children[child.QName] = child
	tree3 := model.NewTree()
	tree3.Root.Children[sys3.QName] = sys3
	edits, err = EditsFromTree(schema, tree3, DefaultNone)
	if err != nil || len(edits) != 1 {
		t.Fatalf("container explicit edits = %+v, %v", edits, err)
	}
	if edits[0].Op != model.OpReplace || edits[0].Node != sys3 || !edits[0].Path.Equal(model.Path{{QName: sys3.QName}}) {
		t.Fatalf("container explicit edit = %s %s", edits[0].Path, edits[0].Op)
	}
}

func TestEditsFromTreeNoneLeafListValueOps(t *testing.T) {
	schema := testSchema()
	systemDef := schema.RootData(q(modEx, "system"))
	dnsDef := systemDef.Child(q(modEx, "dns-server"))
	sys := testContainerNode(systemDef)
	ll := model.NewLeafList(dnsDef.QName, model.StringValue("a"), model.StringValue("b"))
	ll.Def = dnsDef
	ll.ValueOps = []model.EditOp{model.OpNone, model.OpDelete}
	sys.Children[ll.QName] = ll
	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys

	edits, err := EditsFromTree(schema, tree, DefaultNone)
	if err != nil || len(edits) != 1 {
		t.Fatalf("leaf-list valueops edits = %+v, %v", edits, err)
	}
	want := model.Path{{QName: sys.QName}, {QName: dnsDef.QName}}
	if !edits[0].Path.Equal(want) || edits[0].Op != model.OpMerge || edits[0].Node != ll {
		t.Fatalf("leaf-list edit = %s %s", edits[0].Path, edits[0].Op)
	}
	if ll.Op != model.OpNone || len(ll.ValueOps) != 2 || ll.ValueOps[1] != model.OpDelete {
		t.Fatal("leaf-list payload modified")
	}

	// All ValueOps OpNone -> skipped.
	ll2 := model.NewLeafList(dnsDef.QName, model.StringValue("a"))
	ll2.Def = dnsDef
	ll2.ValueOps = []model.EditOp{model.OpNone}
	sys2 := testContainerNode(systemDef)
	sys2.Children[ll2.QName] = ll2
	tree2 := model.NewTree()
	tree2.Root.Children[sys2.QName] = sys2
	if edits, err := EditsFromTree(schema, tree2, DefaultNone); err != nil || len(edits) != 0 {
		t.Fatalf("all-none valueops = %v, %v", edits, err)
	}
}

func TestEditsFromTreeInvalidDefaultOp(t *testing.T) {
	schema := testSchema()
	if _, err := EditsFromTree(schema, model.NewTree(), DefaultOperation(99)); !model.HasTag(err, model.TagInvalidValue) {
		t.Fatalf("invalid default op err = %v", err)
	}
}
