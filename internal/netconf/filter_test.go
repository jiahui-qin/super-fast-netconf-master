package netconf

import (
	"testing"

	"lighty-go/internal/model"
)

func TestParseSubtreeFilterSemantics(t *testing.T) {
	raw := `<filter type="subtree" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">` +
		`<system xmlns="` + nsEx + `"><hostname/><mtu>1500</mtu><interface><name>eth0</name></interface></system>` +
		`</filter>`
	f, err := ParseSubtreeFilter([]byte(raw))
	if err != nil {
		t.Fatalf("ParseSubtreeFilter: %v", err)
	}
	if len(f.Children) != 1 {
		t.Fatalf("root children = %d", len(f.Children))
	}
	sys := f.Children[0]
	if sys.QName.Name != "system" || sys.QName.Module != nsEx || !sys.IsContainment() {
		t.Fatalf("system filter = %+v", sys)
	}
	host := sys.Children[0]
	if host.QName.Name != "hostname" || !host.IsSelection() || host.HasContent {
		t.Fatalf("hostname filter = %+v", host)
	}
	mtu := sys.Children[1]
	if mtu.QName.Name != "mtu" || !mtu.IsContentMatch() || mtu.Content != "1500" {
		t.Fatalf("mtu filter = %+v", mtu)
	}
	iface := sys.Children[2]
	if !iface.IsContainment() || len(iface.Children) != 1 || iface.Children[0].Content != "eth0" {
		t.Fatalf("interface filter = %+v", iface)
	}

	// Empty root selects all.
	f, err = ParseSubtreeFilter([]byte(`<filter type="subtree"/>`))
	if err != nil || len(f.Children) != 0 {
		t.Fatalf("empty filter = %+v, %v", f, err)
	}
	// Default type subtests and type subtree with explicit base xmlns.
	if _, err := ParseSubtreeFilter([]byte(`<filter xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><system xmlns="` + nsEx + `"/></filter>`)); err != nil {
		t.Fatalf("default type filter: %v", err)
	}
	// Whitespace-only text in a containment element is allowed.
	f, err = ParseSubtreeFilter([]byte(`<filter type="subtree"><system xmlns="` + nsEx + `">
  <hostname/>
</system></filter>`))
	if err != nil || !f.Children[0].IsContainment() {
		t.Fatalf("whitespace containment = %+v, %v", f, err)
	}
	// Content preserves raw whitespace (no trim).
	f, err = ParseSubtreeFilter([]byte(`<filter type="subtree"><system xmlns="` + nsEx + `"><hostname> r1 </hostname></system></filter>`))
	if err != nil || f.Children[0].Children[0].Content != " r1 " {
		t.Fatalf("raw content = %+v, %v", f, err)
	}
	// Unknown loaded/unloaded namespace is kept, not an error.
	f, err = ParseSubtreeFilter([]byte(`<filter type="subtree"><top xmlns="urn:unknown-module"/></filter>`))
	if err != nil || f.Children[0].QName.Module != "urn:unknown-module" {
		t.Fatalf("unknown namespace filter = %+v, %v", f, err)
	}
}

func TestParseSubtreeFilterErrors(t *testing.T) {
	cases := []struct {
		name string
		xml  string
		typ  model.ErrorType
		tag  model.ErrorTag
	}{
		{"xpath", `<filter type="xpath" select="/system"/>`, model.ErrorTypeProtocol, model.TagOperationNotSupported},
		{"select attr", `<filter type="subtree" select="/system"/>`, model.ErrorTypeApplication, model.TagInvalidValue},
		{"bad type", `<filter type="bogus"/>`, model.ErrorTypeApplication, model.TagInvalidValue},
		{"element attr", `<filter type="subtree"><system xmlns="` + nsEx + `" foo="bar"/></filter>`, model.ErrorTypeApplication, model.TagInvalidValue},
		{"text and children", `<filter type="subtree"><system xmlns="` + nsEx + `">abc<hostname/></system></filter>`, model.ErrorTypeApplication, model.TagInvalidValue},
		{"root text", `<filter type="subtree">abc</filter>`, model.ErrorTypeApplication, model.TagInvalidValue},
		{"unbound prefix", `<filter type="subtree"><ex:system/></filter>`, model.ErrorTypeProtocol, model.TagMalformedMessage},
		{"malformed xml", `<filter type="subtree"><system></filter>`, model.ErrorTypeProtocol, model.TagMalformedMessage},
		{"wrong root", `<data/>`, model.ErrorTypeProtocol, model.TagMalformedMessage},
	}
	for _, tc := range cases {
		_, err := ParseSubtreeFilter([]byte(tc.xml))
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		me, ok := err.(*model.Error)
		if !ok {
			t.Errorf("%s: error type %T", tc.name, err)
			continue
		}
		if me.Type != tc.typ || me.Tag != tc.tag {
			t.Errorf("%s: got %s/%s, want %s/%s (%s)", tc.name, me.Type, me.Tag, tc.typ, tc.tag, me.Message)
		}
	}
}

func filterTestTree(t *testing.T, schema *model.Schema) *model.Tree {
	t.Helper()
	systemDef := schema.RootData(q(modEx, "system"))
	hostDef := systemDef.Child(q(modEx, "hostname"))
	mtuDef := systemDef.Child(q(modEx, "mtu"))
	dnsDef := systemDef.Child(q(modEx, "dns-server"))
	ifaceDef := systemDef.Child(q(modEx, "interface"))
	iMtuDef := ifaceDef.Child(q(modEx, "mtu"))
	adminDef := ifaceDef.Child(q(modEx, "admin-state"))
	enabledDef := ifaceDef.Child(q(modEx, "enabled"))
	nameDef := ifaceDef.Child(q(modEx, "name"))

	sys := model.NewContainer(systemDef.QName)
	sys.Def = systemDef
	sys.Children[hostDef.QName] = testLeafNode(schema, hostDef, "r1")
	sys.Children[mtuDef.QName] = testLeafNode(schema, mtuDef, "1500")
	dns := model.NewLeafList(dnsDef.QName, model.StringValue("8.8.8.8"), model.StringValue("1.1.1.1"))
	dns.Def = dnsDef
	sys.Children[dnsDef.QName] = dns

	list := model.NewList(ifaceDef.QName)
	list.Def = ifaceDef
	e0 := model.NewListEntry(ifaceDef.QName)
	e0.Def = ifaceDef
	e0.Children[nameDef.QName] = testLeafNode(schema, nameDef, "eth0")
	e0.Children[iMtuDef.QName] = testLeafNode(schema, iMtuDef, "1500")
	e0.Children[adminDef.QName] = testLeafNode(schema, adminDef, "up")
	e0.Children[enabledDef.QName] = testLeafNode(schema, enabledDef, "true")
	e1 := model.NewListEntry(ifaceDef.QName)
	e1.Def = ifaceDef
	e1.Children[nameDef.QName] = testLeafNode(schema, nameDef, "eth1")
	e1.Children[iMtuDef.QName] = testLeafNode(schema, iMtuDef, "9000")
	e1.Children[adminDef.QName] = testLeafNode(schema, adminDef, "down")
	list.Entries = []*model.Node{e0, e1}
	sys.Children[ifaceDef.QName] = list

	tree := model.NewTree()
	tree.Root.Children[sys.QName] = sys
	state := stateTree(t, schema)
	for qn, n := range state.Root.Children {
		tree.Root.Children[qn] = n
	}
	return tree
}

func applyFilterXML(t *testing.T, schema *model.Schema, tree *model.Tree, filterXML string) *model.Tree {
	t.Helper()
	f, err := ParseSubtreeFilter([]byte(filterXML))
	if err != nil {
		t.Fatalf("ParseSubtreeFilter: %v", err)
	}
	return applySubtreeFilter(schema, buildNamespaceIndex(schema), tree, f)
}

func TestApplySubtreeFilterSelectionAndContainment(t *testing.T) {
	schema := testSchema()
	tree := filterTestTree(t, schema)
	sys := tree.Root.Children[q(modEx, "system")]

	// Empty filter returns the tree unchanged (shared pointer).
	if got := applyFilterXML(t, schema, tree, `<filter type="subtree"/>`); got != tree {
		t.Fatal("empty filter did not return original tree")
	}
	// Container selection shares the whole subtree.
	got := applyFilterXML(t, schema, tree, `<filter type="subtree"><system xmlns="`+nsEx+`"/></filter>`)
	gsys := got.Root.Children[q(modEx, "system")]
	if gsys != sys {
		t.Fatalf("selection did not share system node (got %p want %p)", gsys, sys)
	}
	if len(got.Root.Children) != 1 {
		t.Fatalf("selection included extra top-level nodes: %d", len(got.Root.Children))
	}
	// Containment selects only matched children; original remains untouched.
	got = applyFilterXML(t, schema, tree, `<filter type="subtree"><system xmlns="`+nsEx+`"><hostname/></system></filter>`)
	gsys = got.Root.Children[q(modEx, "system")]
	if gsys == nil || gsys == sys {
		t.Fatalf("containment node = %p", gsys)
	}
	if len(gsys.Children) != 1 || gsys.Children[q(modEx, "hostname")] == nil {
		t.Fatalf("containment children = %v", gsys.Children)
	}
	if gsys.Children[q(modEx, "hostname")] != sys.Children[q(modEx, "hostname")] {
		t.Fatal("shared leaf not reused")
	}
	if len(sys.Children) != 4 || len(sys.Children[q(modEx, "interface")].Entries) != 2 {
		t.Fatal("filter mutated original tree")
	}
	// Empty numeric leaf selection = presence match (no value parsing).
	got = applyFilterXML(t, schema, tree, `<filter type="subtree"><system xmlns="`+nsEx+`"><mtu/></system></filter>`)
	gsys = got.Root.Children[q(modEx, "system")]
	if gsys == nil || gsys.Children[q(modEx, "mtu")] == nil {
		t.Fatalf("empty numeric leaf selection failed: %+v", gsys)
	}
	// Content match on string and numeric values.
	got = applyFilterXML(t, schema, tree, `<filter type="subtree"><system xmlns="`+nsEx+`"><hostname>r1</hostname><mtu>1500</mtu></system></filter>`)
	gsys = got.Root.Children[q(modEx, "system")]
	if gsys == nil || len(gsys.Children) != 2 {
		t.Fatalf("content match result = %+v", gsys)
	}
	// Non-matching content and unparsable content yield empty data (no error).
	for _, f := range []string{
		`<filter type="subtree"><system xmlns="` + nsEx + `"><hostname>r2</hostname></system></filter>`,
		`<filter type="subtree"><system xmlns="` + nsEx + `"><mtu>not-a-number</mtu></system></filter>`,
		`<filter type="subtree"><system xmlns="` + nsEx + `"><mtu>99999</mtu></system></filter>`,
		`<filter type="subtree"><unknown xmlns="` + nsEx + `"/></filter>`,
		`<filter type="subtree"><system xmlns="urn:unknown-module"/></filter>`,
	} {
		got = applyFilterXML(t, schema, tree, f)
		if got == nil || len(got.Root.Children) != 0 {
			t.Errorf("filter %s matched unexpectedly: %+v", f, got.Root.Children)
		}
	}
}

func TestApplySubtreeFilterLists(t *testing.T) {
	schema := testSchema()
	tree := filterTestTree(t, schema)
	origSys := tree.Root.Children[q(modEx, "system")]
	origList := origSys.Children[q(modEx, "interface")]

	// Key content match selects one entry.
	got := applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><interface xmlns="`+nsEx+`"><name>eth0</name></interface></system></filter>`)
	list := got.Root.Children[q(modEx, "system")].Children[q(modEx, "interface")]
	if list == nil || len(list.Entries) != 1 {
		t.Fatalf("key filtered entries = %+v", list)
	}
	e := list.Entries[0]
	if e.Children[q(modEx, "name")] == nil || e.Children[q(modEx, "name")].Value.Str != "eth0" {
		t.Fatalf("entry children = %v", e.Children)
	}
	if len(e.Children) != 1 {
		t.Fatalf("entry should contain only selected key: %v", e.Children)
	}

	// Key + extra child selection.
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><interface xmlns="`+nsEx+`"><name>eth0</name><mtu/></interface></system></filter>`)
	list = got.Root.Children[q(modEx, "system")].Children[q(modEx, "interface")]
	if len(list.Entries) != 1 || len(list.Entries[0].Children) != 2 {
		t.Fatalf("key+child entries = %+v", list.Entries)
	}
	if list.Entries[0].Children[q(modEx, "mtu")] == nil {
		t.Fatal("mtu not selected")
	}

	// Non-key content match filters entries by that leaf.
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><interface xmlns="`+nsEx+`"><mtu>9000</mtu></interface></system></filter>`)
	list = got.Root.Children[q(modEx, "system")].Children[q(modEx, "interface")]
	if len(list.Entries) != 1 || list.Entries[0].Children[q(modEx, "mtu")] == nil ||
		list.Entries[0].Children[q(modEx, "mtu")].Value.Str != "9000" {
		t.Fatalf("mtu filtered entries = %+v", list.Entries)
	}

	// Numeric key mismatch yields no entries (empty system not returned).
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><interface xmlns="`+nsEx+`"><name>eth9</name></interface></system></filter>`)
	if len(got.Root.Children) != 0 {
		t.Fatalf("non-matching key returned data: %+v", got.Root.Children)
	}

	// List selection selects all entries (shared list pointer).
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><interface xmlns="`+nsEx+`"/></system></filter>`)
	list = got.Root.Children[q(modEx, "system")].Children[q(modEx, "interface")]
	if list != origList || len(list.Entries) != 2 {
		t.Fatalf("list selection did not share list: %+v", list)
	}

	// Original tree untouched.
	if len(origList.Entries) != 2 || len(origList.Entries[0].Children) != 4 {
		t.Fatal("original list mutated")
	}
}

func TestApplySubtreeFilterLeafListAndState(t *testing.T) {
	schema := testSchema()
	tree := filterTestTree(t, schema)
	origSys := tree.Root.Children[q(modEx, "system")]

	got := applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><dns-server>8.8.8.8</dns-server></system></filter>`)
	ll := got.Root.Children[q(modEx, "system")].Children[q(modEx, "dns-server")]
	if ll == nil || len(ll.Values) != 1 || ll.Values[0].Str != "8.8.8.8" {
		t.Fatalf("leaf-list filtered = %+v", ll)
	}
	if len(origSys.Children[q(modEx, "dns-server")].Values) != 2 {
		t.Fatal("original leaf-list mutated")
	}
	// Multiple content match filters select both values (shares original list).
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><system xmlns="`+nsEx+`"><dns-server>8.8.8.8</dns-server><dns-server>1.1.1.1</dns-server></system></filter>`)
	ll = got.Root.Children[q(modEx, "system")].Children[q(modEx, "dns-server")]
	if ll != origSys.Children[q(modEx, "dns-server")] {
		t.Fatalf("all leaf-list values should share original: %+v", ll)
	}
	// State container filtering.
	got = applyFilterXML(t, schema, tree,
		`<filter type="subtree"><netconf-state xmlns="`+nsMon+`"><module-set-id>ms-1</module-set-id></netconf-state></filter>`)
	st := got.Root.Children[q(modMon, "netconf-state")]
	if st == nil || st.Children[q(modMon, "module-set-id")] == nil {
		t.Fatalf("state filter result = %+v", st)
	}
}

func TestMergeTrees(t *testing.T) {
	schema := testSchema()
	cfg := model.NewTree()
	systemDef := schema.RootData(q(modEx, "system"))
	sys := model.NewContainer(systemDef.QName)
	sys.Def = systemDef
	host := testLeafNode(schema, systemDef.Child(q(modEx, "hostname")), "r1")
	sys.Children[host.QName] = host
	cfg.Root.Children[sys.QName] = sys
	state := stateTree(t, schema)

	merged := mergeTrees(cfg, state)
	if len(merged.Root.Children) != 2 {
		t.Fatalf("merged top-level = %d", len(merged.Root.Children))
	}
	if merged.Root.Children[sys.QName] != sys {
		t.Fatal("non-overlapping config node not shared")
	}
	if merged.Root.Children[q(modMon, "netconf-state")] != state.Root.Children[q(modMon, "netconf-state")] {
		t.Fatal("state node not shared")
	}

	// Overlapping container merges children without mutating either side.
	state2 := model.NewTree()
	sysState := model.NewContainer(systemDef.QName)
	sysState.Def = systemDef
	mtu := testLeafNode(schema, systemDef.Child(q(modEx, "mtu")), "1500")
	sysState.Children[mtu.QName] = mtu
	hostConflict := testLeafNode(schema, systemDef.Child(q(modEx, "hostname")), "from-state")
	sysState.Children[hostConflict.QName] = hostConflict
	state2.Root.Children[sys.QName] = sysState
	merged = mergeTrees(cfg, state2)
	msys := merged.Root.Children[sys.QName]
	if len(msys.Children) != 2 {
		t.Fatalf("merged overlap children = %d", len(msys.Children))
	}
	if msys.Children[host.QName].Value.Str != "r1" {
		t.Fatal("config did not win scalar conflict")
	}
	if len(sys.Children) != 1 || len(sysState.Children) != 2 {
		t.Fatal("mergeTrees mutated inputs")
	}

	// List entries merge by key.
	ifaceDef := systemDef.Child(q(modEx, "interface"))
	nameDef := ifaceDef.Child(q(modEx, "name"))
	mtuDef := ifaceDef.Child(q(modEx, "mtu"))
	mkList := func(entries ...*model.Node) *model.Tree {
		t := model.NewTree()
		s := model.NewContainer(systemDef.QName)
		s.Def = systemDef
		l := model.NewList(ifaceDef.QName)
		l.Def = ifaceDef
		l.Entries = entries
		s.Children[l.QName] = l
		t.Root.Children[s.QName] = s
		return t
	}
	mkEntry := func(name, mtu string) *model.Node {
		e := model.NewListEntry(ifaceDef.QName)
		e.Def = ifaceDef
		e.Children[nameDef.QName] = testLeafNode(schema, nameDef, name)
		e.Children[mtuDef.QName] = testLeafNode(schema, mtuDef, mtu)
		return e
	}
	lt1 := mkList(mkEntry("eth0", "1500"))
	lt2 := mkList(mkEntry("eth0", "9000"), mkEntry("eth1", "1400"))
	lm := mergeTrees(lt1, lt2)
	ll := lm.Root.Children[sys.QName].Children[ifaceDef.QName]
	if len(ll.Entries) != 2 {
		t.Fatalf("merged list entries = %d", len(ll.Entries))
	}
	if ll.Entries[0].Children[mtuDef.QName].Value.Str != "1500" {
		t.Fatal("config list entry did not win conflict")
	}
}
