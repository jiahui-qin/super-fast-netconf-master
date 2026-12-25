package server

import (
	"strings"
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/netconf"
)

// --- test schema fixture ---

func tq(module, name string) model.QName { return model.QName{Module: module, Name: name} }

func tLeaf(q model.QName, typ *model.Type) *model.SchemaNode {
	return &model.SchemaNode{QName: q, Kind: model.SchemaLeaf, Type: typ}
}

func tLeafList(q model.QName, typ *model.Type) *model.SchemaNode {
	return &model.SchemaNode{QName: q, Kind: model.SchemaLeafList, Type: typ}
}

func tContainer(q model.QName, kids ...*model.SchemaNode) *model.SchemaNode {
	n := &model.SchemaNode{
		QName:      q,
		Kind:       model.SchemaContainer,
		Children:   kids,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	for _, k := range kids {
		k.Parent = n
		if k.Kind.IsData() {
			n.ChildIndex[k.QName] = k
		}
	}
	return n
}

func tList(q model.QName, keys []model.QName, kids ...*model.SchemaNode) *model.SchemaNode {
	n := &model.SchemaNode{
		QName:      q,
		Kind:       model.SchemaList,
		Keys:       keys,
		Children:   kids,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	for _, k := range kids {
		k.Parent = n
		if k.Kind.IsData() {
			n.ChildIndex[k.QName] = k
		}
	}
	return n
}

var (
	tString = &model.Type{Kind: model.TypeString}
	tURI    = &model.Type{Kind: model.TypeString}
	tID     = &model.Type{Kind: model.TypeString}
	tDSRef  = &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{tq(modDatastores, "datastore")}}
	tFormat = &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{tq(modNetconfMonitoring, "schema-format")}}
	tLoc    = &model.Type{Kind: model.TypeUnion, Union: []*model.Type{
		{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "NETCONF"}}},
		{Kind: model.TypeString},
	}}
)

func buildYangLibraryDef() *model.SchemaNode {
	const m = modYangLibrary

	modName := tLeaf(tq(m, "name"), tID)
	data := []*model.SchemaNode{
		modName,
		tLeaf(tq(m, "revision"), tString),
		tLeaf(tq(m, "namespace"), tURI),
		tLeafList(tq(m, "feature"), tID),
		tLeafList(tq(m, "deviation"), &model.Type{Kind: model.TypeLeafRef, LeafRefTarget: modName}),
	}
	modList := tList(tq(m, "module"), []model.QName{tq(m, "name")}, data...)

	msName := tLeaf(tq(m, "name"), tString)
	moduleSet := tList(tq(m, "module-set"), []model.QName{tq(m, "name")}, msName, modList)

	schemaName := tLeaf(tq(m, "name"), tString)
	schemaModuleSet := tLeafList(tq(m, "module-set"), &model.Type{Kind: model.TypeLeafRef, LeafRefTarget: msName})
	schemaList := tList(tq(m, "schema"), []model.QName{tq(m, "name")}, schemaName, schemaModuleSet)

	dsName := tLeaf(tq(m, "name"), tDSRef)
	dsSchema := tLeaf(tq(m, "schema"), &model.Type{Kind: model.TypeLeafRef, LeafRefTarget: schemaName})
	datastoreList := tList(tq(m, "datastore"), []model.QName{tq(m, "name")}, dsName, dsSchema)

	return tContainer(tq(m, "yang-library"),
		moduleSet,
		schemaList,
		datastoreList,
		tLeaf(tq(m, "content-id"), tString),
	)
}

func buildNetconfStateDef() *model.SchemaNode {
	const m = modNetconfMonitoring

	capabilities := tContainer(tq(m, "capabilities"),
		tLeafList(tq(m, "capability"), tURI),
	)

	schemaList := tList(tq(m, "schema"), []model.QName{tq(m, "identifier"), tq(m, "version"), tq(m, "format")},
		tLeaf(tq(m, "identifier"), tString),
		tLeaf(tq(m, "version"), tString),
		tLeaf(tq(m, "format"), tFormat),
		tLeaf(tq(m, "namespace"), tURI),
		tLeafList(tq(m, "location"), tLoc),
	)
	schemas := tContainer(tq(m, "schemas"), schemaList)

	return tContainer(tq(m, "netconf-state"), capabilities, schemas)
}

func testStateSchema() *model.Schema {
	yl := buildYangLibraryDef()
	ns := buildNetconfStateDef()

	modules := []*model.Module{
		{Name: "custom", Revision: "", Namespace: "urn:example:custom", YangVersion: "1.1"},
		{Name: modDatastores, Revision: "2018-02-14", Namespace: "urn:ietf:params:xml:ns:yang:ietf-datastores", YangVersion: "1.1"},
		{Name: modNetconfMonitoring, Revision: "2010-10-04", Namespace: "urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring", YangVersion: "1.0"},
		{Name: modYangLibrary, Revision: "2019-01-04", Namespace: "urn:ietf:params:xml:ns:yang:ietf-yang-library", YangVersion: "1.1",
			Features: []string{"alpha", "beta"}, Deviations: []string{"ietf-netconf-monitoring"}},
	}
	moduleIndex := make(map[string]*model.Module, len(modules))
	for _, m := range modules {
		moduleIndex[m.Name] = m
	}

	ids := []*model.Identity{
		{QName: tq(modDatastores, "datastore")},
		{QName: tq(modDatastores, "conventional"), Bases: []model.QName{tq(modDatastores, "datastore")}},
		{QName: tq(modDatastores, "running"), Bases: []model.QName{tq(modDatastores, "conventional")}},
		{QName: tq(modDatastores, "candidate"), Bases: []model.QName{tq(modDatastores, "conventional")}},
		{QName: tq(modDatastores, "startup"), Bases: []model.QName{tq(modDatastores, "conventional")}},
		{QName: tq(modNetconfMonitoring, "schema-format")},
		{QName: tq(modNetconfMonitoring, "yang"), Bases: []model.QName{tq(modNetconfMonitoring, "schema-format")}},
	}
	idIndex := make(map[model.QName]*model.Identity, len(ids))
	for _, id := range ids {
		idIndex[id.QName] = id
	}

	data := []*model.SchemaNode{yl, ns}
	dataIndex := map[model.QName]*model.SchemaNode{}
	for _, d := range data {
		dataIndex[d.QName] = d
	}

	return &model.Schema{
		Modules:           modules,
		ModuleIndex:       moduleIndex,
		Data:              data,
		DataIndex:         dataIndex,
		RPCIndex:          map[model.QName]*model.SchemaNode{},
		NotificationIndex: map[model.QName]*model.SchemaNode{},
		Identities:        ids,
		IdentityIndex:     idIndex,
		ModuleSetID:       strings.Repeat("ab", 32),
	}
}

func lookup(t *testing.T, tree *model.Tree, path ...model.QName) *model.Node {
	t.Helper()
	p := make(model.Path, len(path))
	for i, q := range path {
		p[i] = model.PathStep{QName: q}
	}
	n := tree.Lookup(p)
	if n == nil {
		t.Fatalf("node %v not found", p)
	}
	return n
}

func childrenOf(n *model.Node) []*model.Node { return n.Entries }

func leafStr(t *testing.T, parent *model.Node, q model.QName) string {
	t.Helper()
	c := parent.Child(q)
	if c == nil {
		t.Fatalf("leaf %s missing", q)
	}
	if c.Kind != model.NodeLeaf {
		t.Fatalf("%s kind = %s, want leaf", q, c.Kind)
	}
	if c.Def == nil || c.Def.QName != q {
		t.Fatalf("%s Def = %v", q, c.Def)
	}
	return c.Value.Str
}

func leafListStrs(t *testing.T, parent *model.Node, q model.QName) []string {
	t.Helper()
	c := parent.Child(q)
	if c == nil {
		t.Fatalf("leaf-list %s missing", q)
	}
	if c.Kind != model.NodeLeafList {
		t.Fatalf("%s kind = %s, want leaf-list", q, c.Kind)
	}
	if c.Def == nil || c.Def.QName != q {
		t.Fatalf("%s Def = %v", q, c.Def)
	}
	out := make([]string, len(c.Values))
	for i := range c.Values {
		out[i] = c.Values[i].Str
	}
	return out
}

// --- tests ---

func TestStateProviderYangLibrary(t *testing.T) {
	schema := testStateSchema()
	p := NewStateProvider(schema)
	tree := p.State()
	yl := lookup(t, tree, tq(modYangLibrary, "yang-library"))

	if got := leafStr(t, yl, tq(modYangLibrary, "content-id")); got != schema.ModuleSetID {
		t.Fatalf("content-id = %q, want %q", got, schema.ModuleSetID)
	}

	// module-set list: one entry named lighty containing all modules.
	msList := yl.Child(tq(modYangLibrary, "module-set"))
	if msList == nil || msList.Kind != model.NodeList || len(msList.Entries) != 1 {
		t.Fatalf("module-set list = %+v", msList)
	}
	msEntry := msList.Entries[0]
	if msEntry.Kind != model.NodeListEntry || msEntry.Def == nil || msEntry.Def.QName != tq(modYangLibrary, "module-set") {
		t.Fatalf("module-set entry kind/def = %v / %v", msEntry.Kind, msEntry.Def)
	}
	if got := leafStr(t, msEntry, tq(modYangLibrary, "name")); got != stateModuleSetName {
		t.Fatalf("module-set name = %q", got)
	}
	modList := msEntry.Child(tq(modYangLibrary, "module"))
	if modList == nil || modList.Kind != model.NodeList || len(modList.Entries) != len(schema.Modules) {
		t.Fatalf("module list entries = %d, want %d", len(modList.Entries), len(schema.Modules))
	}
	byName := make(map[string]*model.Node, len(modList.Entries))
	for _, e := range modList.Entries {
		byName[leafStr(t, e, tq(modYangLibrary, "name"))] = e
	}
	ylMod := byName[modYangLibrary]
	if ylMod == nil {
		t.Fatal("module ietf-yang-library missing from yang-library")
	}
	if got := leafStr(t, ylMod, tq(modYangLibrary, "revision")); got != "2019-01-04" {
		t.Fatalf("revision = %q", got)
	}
	if got := leafStr(t, ylMod, tq(modYangLibrary, "namespace")); got != "urn:ietf:params:xml:ns:yang:ietf-yang-library" {
		t.Fatalf("namespace = %q", got)
	}
	if got := leafListStrs(t, ylMod, tq(modYangLibrary, "feature")); len(got) != 2 || got[0] != "alpha" || got[1] != "beta" {
		t.Fatalf("features = %v", got)
	}
	if got := leafListStrs(t, ylMod, tq(modYangLibrary, "deviation")); len(got) != 1 || got[0] != modNetconfMonitoring {
		t.Fatalf("deviations = %v", got)
	}
	// Module without revision statement: revision leaf is not instantiated.
	if custom := byName["custom"]; custom == nil {
		t.Fatal("module custom missing")
	} else if r := custom.Child(tq(modYangLibrary, "revision")); r != nil {
		t.Fatalf("custom revision leaf present: %+v", r)
	}

	// schema list: one entry referencing the module-set.
	sList := yl.Child(tq(modYangLibrary, "schema"))
	if sList == nil || sList.Kind != model.NodeList || len(sList.Entries) != 1 {
		t.Fatalf("schema list = %+v", sList)
	}
	sEntry := sList.Entries[0]
	if got := leafStr(t, sEntry, tq(modYangLibrary, "name")); got != stateSchemaName {
		t.Fatalf("schema name = %q", got)
	}
	if got := leafListStrs(t, sEntry, tq(modYangLibrary, "module-set")); len(got) != 1 || got[0] != stateModuleSetName {
		t.Fatalf("schema module-set = %v", got)
	}

	// datastore list: running/candidate/startup with ietf-datastores identities.
	dList := yl.Child(tq(modYangLibrary, "datastore"))
	if dList == nil || dList.Kind != model.NodeList || len(dList.Entries) != 3 {
		t.Fatalf("datastore list = %+v", dList)
	}
	for i, want := range []string{"ietf-datastores:running", "ietf-datastores:candidate", "ietf-datastores:startup"} {
		e := dList.Entries[i]
		name := e.Child(tq(modYangLibrary, "name"))
		if name == nil || name.Value.Kind != model.KindIdentityRef || name.Value.Str != want {
			t.Fatalf("datastore[%d] name = %+v, want %q", i, name, want)
		}
		if got := leafStr(t, e, tq(modYangLibrary, "schema")); got != stateSchemaName {
			t.Fatalf("datastore[%d] schema = %q", i, got)
		}
	}
}

func TestStateProviderNetconfState(t *testing.T) {
	schema := testStateSchema()
	tree := NewStateProvider(schema).State()
	ns := lookup(t, tree, tq(modNetconfMonitoring, "netconf-state"))

	caps := leafListStrs(t, ns.Child(tq(modNetconfMonitoring, "capabilities")), tq(modNetconfMonitoring, "capability"))
	wantCaps := netconf.Capabilities(schema)
	if len(caps) != len(wantCaps) {
		t.Fatalf("capability count = %d, want %d", len(caps), len(wantCaps))
	}
	for i := range caps {
		if caps[i] != wantCaps[i] {
			t.Fatalf("capability[%d] = %q, want %q", i, caps[i], wantCaps[i])
		}
	}

	sList := ns.Child(tq(modNetconfMonitoring, "schemas")).Child(tq(modNetconfMonitoring, "schema"))
	if sList == nil || sList.Kind != model.NodeList || len(sList.Entries) != len(schema.Modules) {
		t.Fatalf("schema entries = %+v, want %d", sList, len(schema.Modules))
	}
	for i, m := range schema.Modules {
		e := sList.Entries[i]
		if got := leafStr(t, e, tq(modNetconfMonitoring, "identifier")); got != m.Name {
			t.Fatalf("schema[%d] identifier = %q, want %q", i, got, m.Name)
		}
		v := e.Child(tq(modNetconfMonitoring, "version"))
		if v == nil || v.Value.Str != m.Revision {
			t.Fatalf("schema[%d] version = %+v, want %q", i, v, m.Revision)
		}
		fmtLeaf := e.Child(tq(modNetconfMonitoring, "format"))
		if fmtLeaf == nil || fmtLeaf.Value.Kind != model.KindIdentityRef || fmtLeaf.Value.Str != "ietf-netconf-monitoring:yang" {
			t.Fatalf("schema[%d] format = %+v", i, fmtLeaf)
		}
		if got := leafStr(t, e, tq(modNetconfMonitoring, "namespace")); got != m.Namespace {
			t.Fatalf("schema[%d] namespace = %q, want %q", i, got, m.Namespace)
		}
		if got := leafListStrs(t, e, tq(modNetconfMonitoring, "location")); len(got) != 1 || got[0] != "NETCONF" {
			t.Fatalf("schema[%d] location = %v", i, got)
		}
	}
}

func TestStateProviderCachesAndAllNodesHaveDefs(t *testing.T) {
	p := NewStateProvider(testStateSchema())
	t1 := p.State()
	t2 := p.State()
	if t1 != t2 {
		t.Fatal("State() returned different trees; expected a cached immutable tree")
	}
	var walk func(n *model.Node)
	walk = func(n *model.Node) {
		if n.Def == nil {
			t.Fatalf("node %s has nil Def", n.QName)
		}
		if n.Def.QName != n.QName {
			t.Fatalf("node %s Def.QName = %s", n.QName, n.Def.QName)
		}
		for _, c := range n.Children {
			walk(c)
		}
		for _, e := range n.Entries {
			if e.Def == nil {
				t.Fatalf("list entry %s has nil Def", e.QName)
			}
			if e.Kind != model.NodeListEntry {
				t.Fatalf("list entry kind = %s", e.Kind)
			}
			for _, c := range e.Children {
				walk(c)
			}
		}
	}
	for _, top := range t1.Root.Children {
		walk(top)
	}
}

func TestStateProviderNilAndPartialSchemas(t *testing.T) {
	if got := NewStateProvider(nil).State(); got == nil || len(got.Root.Children) != 0 {
		t.Fatalf("nil schema state = %+v", got)
	}

	// No ietf-yang-library data node and no netconf-state: empty tree.
	empty := testStateSchema()
	empty.Data = nil
	empty.DataIndex = map[model.QName]*model.SchemaNode{}
	if got := NewStateProvider(empty).State(); len(got.Root.Children) != 0 {
		t.Fatalf("empty schema state children = %d", len(got.Root.Children))
	}

	// Only yang-library present: netconf-state omitted.
	onlyYL := testStateSchema()
	yl := buildYangLibraryDef()
	onlyYL.Data = []*model.SchemaNode{yl}
	onlyYL.DataIndex = map[model.QName]*model.SchemaNode{yl.QName: yl}
	got := NewStateProvider(onlyYL).State()
	if len(got.Root.Children) != 1 || got.Root.Child(yl.QName) == nil {
		t.Fatalf("only-yang-library state = %+v", got.Root.Children)
	}

	// without the ietf-datastores identities, datastore entries that cannot be
	// canonicalized are skipped (no panic, no invalid values).
	noDS := testStateSchema()
	noDS.IdentityIndex = map[model.QName]*model.Identity{}
	noDS.Identities = nil
	if s := lookup(t, NewStateProvider(noDS).State(),
		tq(modYangLibrary, "yang-library")).Child(tq(modYangLibrary, "datastore")); s == nil || len(s.Entries) != 0 {
		t.Fatalf("datastore list without identities = %+v", s)
	}
}
