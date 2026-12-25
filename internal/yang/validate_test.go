package yang

import (
	"strings"
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func mustValue(t *testing.T, s *model.Schema, def *model.SchemaNode, lex string) model.Value {
	t.Helper()
	v, err := value.Parse(s, def.Type, lex)
	if err != nil {
		t.Fatalf("parse %s %q: %v", def.QName, lex, err)
	}
	return v
}

func leafNode(t *testing.T, s *model.Schema, def *model.SchemaNode, lex string) *model.Node {
	t.Helper()
	n := model.NewLeaf(def.QName, mustValue(t, s, def, lex))
	n.Def = def
	return n
}

func rawLeaf(def *model.SchemaNode, v model.Value) *model.Node {
	n := model.NewLeaf(def.QName, v)
	n.Def = def
	return n
}

func containerNode(def *model.SchemaNode) *model.Node {
	n := model.NewContainer(def.QName)
	n.Def = def
	return n
}

func listNode(def *model.SchemaNode) *model.Node {
	n := model.NewList(def.QName)
	n.Def = def
	return n
}

func entryNode(def *model.SchemaNode) *model.Node {
	n := model.NewListEntry(def.QName)
	n.Def = def
	return n
}

func wantTag(t *testing.T, err *model.Error, tag model.ErrorTag, pathContains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error tag %s, got nil", tag)
	}
	if err.Tag != tag {
		t.Fatalf("error tag = %s, want %s (%v)", err.Tag, tag, err)
	}
	if pathContains != "" && !strings.Contains(err.Path, pathContains) {
		t.Fatalf("error path = %q, want substring %q (%v)", err.Path, pathContains, err)
	}
}

func exampleTree(t *testing.T, s *model.Schema) (*model.Tree, *model.Node, *model.SchemaNode, *model.Node) {
	t.Helper()
	sysDef := s.RootData(model.QName{Module: "example-system", Name: "system"})
	ifaceDef := sysDef.Child(model.QName{Module: "example-system", Name: "interface"})
	nameDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "name"})
	hnDef := sysDef.Child(model.QName{Module: "example-system", Name: "hostname"})
	tree := model.NewTree()
	sys := containerNode(sysDef)
	sys.Children[hnDef.QName] = leafNode(t, s, hnDef, "rt1")
	ln := listNode(ifaceDef)
	e1 := entryNode(ifaceDef)
	e1.Children[nameDef.QName] = leafNode(t, s, nameDef, "eth0")
	e2 := entryNode(ifaceDef)
	e2.Children[nameDef.QName] = leafNode(t, s, nameDef, "eth1")
	ln.Entries = []*model.Node{e1, e2}
	sys.Children[ln.QName] = ln
	tree.Root.Children[sys.QName] = sys
	return tree, sys, ifaceDef, e1
}

func TestValidateExampleTree(t *testing.T) {
	r := NewRegistry()
	if err := r.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := r.Schema()
	sysDef := s.RootData(model.QName{Module: "example-system", Name: "system"})
	ifaceDef := sysDef.Child(model.QName{Module: "example-system", Name: "interface"})
	nameDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "name"})
	hnDef := sysDef.Child(model.QName{Module: "example-system", Name: "hostname"})
	mtuDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "mtu"})
	parentDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "parent"})
	sibDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "sibling-name"})
	typDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "type"})
	addrDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "address"})
	endpointDef := sysDef.Child(model.QName{Module: "example-system", Name: "endpoint"})
	ipv4Def := ifaceDef.Child(model.QName{Module: "example-system", Name: "ipv4-address"})
	ipv6Def := ifaceDef.Child(model.QName{Module: "example-system", Name: "ipv6-address"})

	tree, sys, _, e1 := exampleTree(t, s)
	_ = sysDef
	_ = hnDef
	// Valid tree: parent points to eth1; sibling-name equals own key.
	e1.Children[parentDef.QName] = leafNode(t, s, parentDef, "eth1")
	e1.Children[sibDef.QName] = leafNode(t, s, sibDef, "eth0")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid tree: %v", err)
	}

	// Unknown node (known module, unknown local name).
	tree, sys, _, e1 = exampleTree(t, s)
	sys.Children[model.QName{Module: "example-system", Name: "bogus"}] = model.NewLeaf(model.QName{Module: "example-system", Name: "bogus"}, model.StringValue("x"))
	wantTag(t, ValidateTree(s, tree), model.TagUnknownElement, "/example-system:system/example-system:bogus")

	// Unknown module.
	tree, sys, _, _ = exampleTree(t, s)
	sys.Children[model.QName{Module: "ghost-mod", Name: "leaf"}] = model.NewLeaf(model.QName{Module: "ghost-mod", Name: "leaf"}, model.StringValue("x"))
	wantTag(t, ValidateTree(s, tree), model.TagUnknownNamespace, "/ghost-mod:leaf")

	// Wrong node kind.
	tree, sys, _, _ = exampleTree(t, s)
	delete(sys.Children, hnDef.QName)
	bad := model.NewContainer(hnDef.QName)
	sys.Children[hnDef.QName] = bad
	wantTag(t, ValidateTree(s, tree), model.TagBadElement, "/example-system:system/example-system:hostname")

	// Mandatory missing.
	tree, sys, _, _ = exampleTree(t, s)
	delete(sys.Children, hnDef.QName)
	wantTag(t, ValidateTree(s, tree), model.TagDataMissing, "/example-system:system/example-system:hostname")

	// Pattern/length invalid.
	tree, sys, _, _ = exampleTree(t, s)
	sys.Children[hnDef.QName] = rawLeaf(hnDef, model.StringValue("bad name!"))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:system/example-system:hostname")
	sys.Children[hnDef.QName] = rawLeaf(hnDef, model.StringValue(strings.Repeat("a", 64)))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:system/example-system:hostname")

	// Range invalid.
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[mtuDef.QName] = rawLeaf(mtuDef, model.UintValue(10))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:interface[example-system:name='eth0']/example-system:mtu")

	// identityref base itself is not a valid value.
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[typDef.QName] = rawLeaf(typDef, model.IdentityRefValue("example-system", "interface-type"))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:type")
	// valid derived identity
	e1.Children[typDef.QName] = rawLeaf(typDef, model.IdentityRefValue("example-system", "ethernet"))
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid identityref: %v", err)
	}

	// union rejects incompatible value.
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[addrDef.QName] = rawLeaf(addrDef, model.BoolValue(true))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:address")

	// instance-identifier invalid path.
	tree, sys, _, _ = exampleTree(t, s)
	sys.Children[endpointDef.QName] = rawLeaf(endpointDef, model.StringValue("/example-system:system/example-system:nope"))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:system/example-system:endpoint")
	delete(sys.Children, endpointDef.QName)
	sys.Children[endpointDef.QName] = leafNode(t, s, endpointDef, "/example-system:system/example-system:hostname")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid instance-id: %v", err)
	}

	// leafref JSON category mismatch (target is string).
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[parentDef.QName] = rawLeaf(parentDef, model.UintValue(5))
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:parent")

	// leafref dangling and valid.
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[parentDef.QName] = leafNode(t, s, parentDef, "eth9")
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:interface[example-system:name='eth0']/example-system:parent")
	e1.Children[parentDef.QName] = leafNode(t, s, parentDef, "eth1")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid leafref: %v", err)
	}
	// relative leafref sibling-name
	e1.Children[sibDef.QName] = leafNode(t, s, sibDef, "nope")
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:sibling-name")
	e1.Children[sibDef.QName] = leafNode(t, s, sibDef, "eth0")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid relative leafref: %v", err)
	}

	// choice conflict (two cases have data).
	tree, _, _, e1 = exampleTree(t, s)
	e1.Children[ipv4Def.QName] = leafNode(t, s, ipv4Def, "10.0.0.1")
	e1.Children[ipv6Def.QName] = leafNode(t, s, ipv6Def, "::1")
	err := ValidateTree(s, tree)
	wantTag(t, err, model.TagInvalidValue, "")
	if !strings.Contains(err.Message, "address-family") {
		t.Fatalf("choice conflict message = %q", err.Message)
	}

	// key missing / duplicate.
	tree, _, _, e1 = exampleTree(t, s)
	delete(e1.Children, nameDef.QName)
	wantTag(t, ValidateTree(s, tree), model.TagMissingElement, "/example-system:interface")
	tree, _, _, _ = exampleTree(t, s)
	// make second entry duplicate key
	ln := tree.Root.Children[model.QName{Module: "example-system", Name: "system"}].Children[ifaceDef.QName]
	ln.Entries[1].Children[nameDef.QName] = leafNode(t, s, nameDef, "eth0")
	wantTag(t, ValidateTree(s, tree), model.TagDataExists, "/example-system:interface[example-system:name='eth0']")

	// max-elements 64: build 65 entries.
	tree, sys, _, _ = exampleTree(t, s)
	ln = listNode(ifaceDef)
	for i := 0; i < 65; i++ {
		e := entryNode(ifaceDef)
		e.Children[nameDef.QName] = leafNode(t, s, nameDef, "i"+itoa(i))
		ln.Entries = append(ln.Entries, e)
	}
	sys.Children[ifaceDef.QName] = ln
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/example-system:system/example-system:interface")
}

func TestValidateLeafRefPredicates(t *testing.T) {
	files := map[string]string{
		"lrp.yang": `module lrp {
  yang-version 1.1;
  namespace "urn:test:lrp";
  prefix lrp;
  list item {
    key "name";
    leaf name { type string; }
    leaf ref { type string; }
  }
  list link {
    key "id";
    leaf id { type string; }
    leaf item-ref { type string; }
    leaf target {
      type leafref {
        path "/lrp:item[lrp:name=current()/../lrp:item-ref]/lrp:ref";
      }
    }
    leaf anyref {
      type leafref { path "/lrp:item/lrp:name"; }
    }
    leaf loose {
      type leafref {
        path "/lrp:item/lrp:name";
        require-instance false;
      }
    }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	itemDef := s.RootData(model.QName{Module: "lrp", Name: "item"})
	linkDef := s.RootData(model.QName{Module: "lrp", Name: "link"})
	itemName := itemDef.Child(model.QName{Module: "lrp", Name: "name"})
	itemRef := itemDef.Child(model.QName{Module: "lrp", Name: "ref"})
	linkID := linkDef.Child(model.QName{Module: "lrp", Name: "id"})
	linkItemRef := linkDef.Child(model.QName{Module: "lrp", Name: "item-ref"})
	linkTarget := linkDef.Child(model.QName{Module: "lrp", Name: "target"})
	linkAny := linkDef.Child(model.QName{Module: "lrp", Name: "anyref"})
	linkLoose := linkDef.Child(model.QName{Module: "lrp", Name: "loose"})
	if linkTarget.Type.LeafRefTarget != itemRef {
		t.Fatalf("predicate leafref target = %+v", linkTarget.Type.LeafRefTarget)
	}
	build := func() (*model.Tree, *model.Node) {
		tree := model.NewTree()
		items := listNode(itemDef)
		for _, kv := range [][2]string{{"a", "ra"}, {"b", "rb"}} {
			e := entryNode(itemDef)
			e.Children[itemName.QName] = leafNode(t, s, itemName, kv[0])
			e.Children[itemRef.QName] = leafNode(t, s, itemRef, kv[1])
			items.Entries = append(items.Entries, e)
		}
		links := listNode(linkDef)
		e := entryNode(linkDef)
		e.Children[linkID.QName] = leafNode(t, s, linkID, "1")
		e.Children[linkItemRef.QName] = leafNode(t, s, linkItemRef, "a")
		e.Children[linkTarget.QName] = leafNode(t, s, linkTarget, "ra")
		e.Children[linkAny.QName] = leafNode(t, s, linkAny, "b")
		e.Children[linkLoose.QName] = leafNode(t, s, linkLoose, "not-there")
		links.Entries = append(links.Entries, e)
		tree.Root.Children[itemDef.QName] = items
		tree.Root.Children[linkDef.QName] = links
		return tree, e
	}
	tree, e := build()
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid predicate leafrefs: %v", err)
	}
	// Wrong target value for matching predicate entry.
	e.Children[linkTarget.QName] = leafNode(t, s, linkTarget, "rb")
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/lrp:link[lrp:id='1']/lrp:target")
	// Predicate key that matches no entry.
	e.Children[linkTarget.QName] = leafNode(t, s, linkTarget, "ra")
	e.Children[linkItemRef.QName] = leafNode(t, s, linkItemRef, "missing")
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/lrp:target")
	// anyref no predicate branches all entries.
	e.Children[linkItemRef.QName] = leafNode(t, s, linkItemRef, "a")
	e.Children[linkAny.QName] = leafNode(t, s, linkAny, "zzz")
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/lrp:anyref")
	// loose (require-instance false) accepts dangling.
	e.Children[linkAny.QName] = leafNode(t, s, linkAny, "b")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("require-instance false: %v", err)
	}
	// SkipLeafRefInstance option skips dangling checks.
	e.Children[linkAny.QName] = leafNode(t, s, linkAny, "zzz")
	if err := ValidateTreeWithOptions(s, tree, ValidateOptions{SkipLeafRefInstance: true}); err != nil {
		t.Fatalf("SkipLeafRefInstance: %v", err)
	}
}

func TestValidateValueTypes(t *testing.T) {
	files := map[string]string{
		"vtypes.yang": `module vtypes {
  yang-version 1.1;
  namespace "urn:test:vt";
  prefix vt;
  identity base;
  identity derived { base base; }
  list l {
    key "k";
    leaf k { type string; }
    leaf lr { type leafref { path "../vt:k"; } }
  }
  container c {
    leaf str { type string { length "2..4"; pattern "[a-z]+"; } }
    leaf dec { type decimal64 { fraction-digits 2; range "0.00..10.00"; } }
    leaf bits { type bits { bit a; bit b { position 1; } } }
    leaf en { type enumeration { enum one; enum two; } }
    leaf id { type identityref { base base; } }
    leaf b64 { type binary; }
    leaf un { type union { type uint8; type string { length "1..2"; } } }
    leaf iid { type instance-identifier; }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	cDef := s.RootData(model.QName{Module: "vtypes", Name: "c"})
	get := func(name string) *model.SchemaNode { return cDef.Child(model.QName{Module: "vtypes", Name: name}) }
	build := func() (*model.Tree, *model.Node) {
		tree := model.NewTree()
		c := containerNode(cDef)
		tree.Root.Children[cDef.QName] = c
		return tree, c
	}
	set := func(c *model.Node, def *model.SchemaNode, v model.Value) { c.Children[def.QName] = rawLeaf(def, v) }

	// Valid values.
	tree, c := build()
	set(c, get("str"), model.StringValue("abc"))
	set(c, get("dec"), model.DecimalValue("1.50"))
	set(c, get("bits"), model.BitsValue("a", "b"))
	set(c, get("en"), model.EnumValue("one"))
	set(c, get("id"), model.IdentityRefValue("vtypes", "derived"))
	set(c, get("b64"), model.BinaryValue([]byte("abc")))
	set(c, get("un"), model.UintValue(5))
	set(c, get("iid"), model.InstanceIDValue("/vtypes:c/vtypes:en"))
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid value types: %v", err)
	}
	// Each invalid value is rejected with the leaf path.
	bad := []struct {
		name string
		val  model.Value
	}{
		{"str", model.StringValue("a")},
		{"str", model.StringValue("AB")},
		{"dec", model.DecimalValue("10.50")},
		{"dec", model.DecimalValue("1.5")}, // non-canonical
		{"bits", model.BitsValue("c")},
		{"bits", model.BitsValue("b", "a")},
		{"en", model.EnumValue("three")},
		{"id", model.IdentityRefValue("vtypes", "base")},
		{"b64", model.Value{Kind: model.KindBinary, Str: "!!!"}},
		{"un", model.UintValue(300)},
		{"un", model.StringValue("abc")},
		{"un", model.BoolValue(true)},
		{"iid", model.InstanceIDValue("/vtypes:c/vtypes:nope")},
	}
	for _, tc := range bad {
		tree, c := build()
		set(c, get(tc.name), tc.val)
		err := ValidateTree(s, tree)
		wantTag(t, err, model.TagInvalidValue, "/vtypes:c/vtypes:"+tc.name)
	}
	// Leafref type/category mismatch.
	lDef := s.RootData(model.QName{Module: "vtypes", Name: "l"})
	kDef := lDef.Child(model.QName{Module: "vtypes", Name: "k"})
	lrDef := lDef.Child(model.QName{Module: "vtypes", Name: "lr"})
	tree = model.NewTree()
	ln := listNode(lDef)
	e := entryNode(lDef)
	e.Children[kDef.QName] = leafNode(t, s, kDef, "k1")
	e.Children[lrDef.QName] = rawLeaf(lrDef, model.UintValue(1))
	ln.Entries = append(ln.Entries, e)
	tree.Root.Children[lDef.QName] = ln
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/vtypes:lr")
	e.Children[lrDef.QName] = leafNode(t, s, lrDef, "k1")
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("valid leafref: %v", err)
	}
}

func TestValidateStructureAndDefaults(t *testing.T) {
	files := map[string]string{
		"valmod.yang": `module valmod {
  yang-version 1.1;
  namespace "urn:test:val";
  prefix vm;
  container root {
    leaf must-have { type string; mandatory true; }
    leaf-list tags { type string; min-elements 1; max-elements 3; ordered-by user; }
    list item {
      key "name kind";
      unique "ip";
      min-elements 1;
      max-elements 2;
      leaf name { type string; }
      leaf kind { type uint8; }
      leaf ip { type string; }
    }
    choice mode {
      mandatory true;
      case fast { leaf fast-val { type uint16; } }
      case safe { leaf safe-val { type boolean; } }
    }
    leaf-list defaults-ll { type string; default "x"; default "y"; }
    container np { leaf d { type uint8; default 7; } }
    container pres { presence "p"; leaf d { type uint8; default 8; } }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	rootDef := s.RootData(model.QName{Module: "valmod", Name: "root"})
	get := func(name string) *model.SchemaNode { return rootDef.Child(model.QName{Module: "valmod", Name: name}) }
	itemDef := get("item")
	npDef := get("np")
	npD := npDef.Child(model.QName{Module: "valmod", Name: "d"})
	itemName := itemDef.Child(model.QName{Module: "valmod", Name: "name"})
	itemKind := itemDef.Child(model.QName{Module: "valmod", Name: "kind"})
	itemIP := itemDef.Child(model.QName{Module: "valmod", Name: "ip"})

	build := func() (*model.Tree, *model.Node, *model.Node) {
		tree := model.NewTree()
		root := containerNode(rootDef)
		tree.Root.Children[rootDef.QName] = root
		root.Children[get("must-have").QName] = leafNode(t, s, get("must-have"), "x")
		root.Children[get("tags").QName] = model.NewLeafList(get("tags").QName, model.StringValue("t1"))
		root.Children[get("tags").QName].Def = get("tags")
		items := listNode(itemDef)
		e := entryNode(itemDef)
		e.Children[itemName.QName] = leafNode(t, s, itemName, "n1")
		e.Children[itemKind.QName] = leafNode(t, s, itemKind, "1")
		e.Children[itemIP.QName] = leafNode(t, s, itemIP, "10.0.0.1")
		items.Entries = append(items.Entries, e)
		root.Children[itemDef.QName] = items
		root.Children[get("fast-val").QName] = leafNode(t, s, get("fast-val"), "5")
		return tree, root, e
	}
	if _, _, _ = build(); true {
		tree, _, _ := build()
		if err := ValidateTree(s, tree); err != nil {
			t.Fatalf("valid valmod tree: %v", err)
		}
	}

	// Mandatory leaf missing.
	tree, root, _ := build()
	delete(root.Children, get("must-have").QName)
	wantTag(t, ValidateTree(s, tree), model.TagDataMissing, "/valmod:root/valmod:must-have")

	// Mandatory choice missing.
	tree, root, _ = build()
	delete(root.Children, get("fast-val").QName)
	err := ValidateTree(s, tree)
	wantTag(t, err, model.TagDataMissing, "/valmod:root")
	if !strings.Contains(err.Message, "mode") {
		t.Fatalf("mandatory choice message = %q", err.Message)
	}
	// Choice conflict.
	tree, root, _ = build()
	root.Children[get("safe-val").QName] = leafNode(t, s, get("safe-val"), "true")
	err = ValidateTree(s, tree)
	wantTag(t, err, model.TagInvalidValue, "/valmod:root")
	if !strings.Contains(err.Message, "mode") {
		t.Fatalf("choice conflict message = %q", err.Message)
	}

	// leaf-list min-elements when absent and when empty; max and duplicates.
	tree, root, _ = build()
	delete(root.Children, get("tags").QName)
	wantTag(t, ValidateTree(s, tree), model.TagDataMissing, "/valmod:root/valmod:tags")
	tree, root, _ = build()
	root.Children[get("tags").QName].Values = nil
	wantTag(t, ValidateTree(s, tree), model.TagDataMissing, "/valmod:tags")
	tree, root, _ = build()
	ll := root.Children[get("tags").QName]
	ll.Values = []model.Value{model.StringValue("a"), model.StringValue("b"), model.StringValue("c"), model.StringValue("d")}
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/valmod:tags")
	ll.Values = []model.Value{model.StringValue("a"), model.StringValue("a")}
	wantTag(t, ValidateTree(s, tree), model.TagDataExists, "/valmod:tags")

	// list min-elements when absent.
	tree, root, _ = build()
	delete(root.Children, itemDef.QName)
	wantTag(t, ValidateTree(s, tree), model.TagDataMissing, "/valmod:root/valmod:item")

	// list max-elements.
	tree, root, _ = build()
	items := root.Children[itemDef.QName]
	for i := 0; i < 2; i++ {
		e := entryNode(itemDef)
		e.Children[itemName.QName] = leafNode(t, s, itemName, "x"+itoa(i))
		e.Children[itemKind.QName] = leafNode(t, s, itemKind, "2")
		e.Children[itemIP.QName] = leafNode(t, s, itemIP, "10.0.0.9"+itoa(i))
		items.Entries = append(items.Entries, e)
	}
	wantTag(t, ValidateTree(s, tree), model.TagInvalidValue, "/valmod:root/valmod:item")

	// missing key leaf (composite key).
	tree, root, e := build()
	delete(e.Children, itemKind.QName)
	wantTag(t, ValidateTree(s, tree), model.TagMissingElement, "/valmod:root/valmod:item")

	// duplicate composite key.
	tree, root, e = build()
	items = root.Children[itemDef.QName]
	e2 := entryNode(itemDef)
	e2.Children[itemName.QName] = leafNode(t, s, itemName, "n1")
	e2.Children[itemKind.QName] = leafNode(t, s, itemKind, "1")
	e2.Children[itemIP.QName] = leafNode(t, s, itemIP, "10.0.0.2")
	items.Entries = append(items.Entries, e2)
	wantTag(t, ValidateTree(s, tree), model.TagDataExists, "/valmod:item[valmod:name='n1'][valmod:kind='1']")

	// unique violation (different keys, same ip).
	tree, root, e = build()
	e.Children[itemIP.QName] = leafNode(t, s, itemIP, "10.0.0.1")
	items = root.Children[itemDef.QName]
	e2 = entryNode(itemDef)
	e2.Children[itemName.QName] = leafNode(t, s, itemName, "n2")
	e2.Children[itemKind.QName] = leafNode(t, s, itemKind, "2")
	e2.Children[itemIP.QName] = leafNode(t, s, itemIP, "10.0.0.1")
	items.Entries = append(items.Entries, e2)
	err = ValidateTree(s, tree)
	wantTag(t, err, model.TagDataExists, "/valmod:item")
	if !strings.Contains(err.Message, "unique") {
		t.Fatalf("unique error message = %q", err.Message)
	}

	// Unique incomplete tuple is ignored.
	tree, root, e = build()
	delete(e.Children, itemIP.QName)
	items = root.Children[itemDef.QName]
	e2 = entryNode(itemDef)
	e2.Children[itemName.QName] = leafNode(t, s, itemName, "n2")
	e2.Children[itemKind.QName] = leafNode(t, s, itemKind, "2")
	items.Entries = append(items.Entries, e2)
	if err := ValidateTree(s, tree); err != nil {
		t.Fatalf("incomplete unique tuple should be ignored: %v", err)
	}

	// Default materialisation.
	tree, root, _ = build()
	// keep np absent and pres absent; defaults-ll absent
	out := MaterializeDefaults(s, tree)
	outRoot := out.Root.Children[rootDef.QName]
	if outRoot == nil {
		t.Fatal("materialized root missing")
	}
	dll := outRoot.Child(get("defaults-ll").QName)
	if dll == nil || len(dll.Values) != 2 || dll.Values[0].Str != "x" || dll.Values[1].Str != "y" {
		t.Fatalf("materialized leaf-list defaults = %+v", dll)
	}
	np := outRoot.Child(get("np").QName)
	if np == nil {
		t.Fatal("non-presence container with default not materialized")
	}
	d := np.Child(npD.QName)
	if d == nil || d.Value.Str != "7" || d.Value.Kind != model.KindUint {
		t.Fatalf("materialized np.d = %+v", d)
	}
	if outRoot.Child(get("pres").QName) != nil {
		t.Fatal("presence container must not be created by default materialisation")
	}
	if root.Child(get("np").QName) != nil || root.Child(get("defaults-ll").QName) != nil {
		t.Fatal("MaterializeDefaults mutated input tree")
	}
	if err := ValidateTree(s, out); err != nil {
		t.Fatalf("validate materialized tree: %v", err)
	}
	// Existing value is not overwritten; existing np fills default.
	tree, root, _ = build()
	np = containerNode(npDef)
	np.Children[npD.QName] = rawLeaf(npD, model.UintValue(3))
	root.Children[npDef.QName] = np
	root.Children[get("defaults-ll").QName] = model.NewLeafList(get("defaults-ll").QName, model.StringValue("keep"))
	out = MaterializeDefaults(s, tree)
	outRoot = out.Root.Children[rootDef.QName]
	if got := outRoot.Child(npDef.QName).Child(npD.QName); got.Value.Str != "3" {
		t.Fatalf("existing default overwritten: %+v", got)
	}
	if got := outRoot.Child(get("defaults-ll").QName); len(got.Values) != 1 || got.Values[0].Str != "keep" {
		t.Fatalf("existing leaf-list overwritten: %+v", got)
	}
}

func TestValidateConfigFalseAndNode(t *testing.T) {
	files := map[string]string{
		"cfgstate.yang": `module cfgstate {
  yang-version 1.1;
  namespace "urn:test:cs";
  prefix cs;
  container st { config false; leaf v { type string; } }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	stDef := s.RootData(model.QName{Module: "cfgstate", Name: "st"})
	vDef := stDef.Child(model.QName{Module: "cfgstate", Name: "v"})
	tree := model.NewTree()
	st := containerNode(stDef)
	st.Children[vDef.QName] = leafNode(t, s, vDef, "x")
	tree.Root.Children[stDef.QName] = st
	wantTag(t, ValidateTree(s, tree), model.TagAccessDenied, "/cfgstate:st")
	if err := ValidateTreeWithOptions(s, tree, ValidateOptions{AllowState: true}); err != nil {
		t.Fatalf("AllowState validate: %v", err)
	}

	// ValidateNode on RPC input.
	r2 := NewRegistry()
	if err := r2.Load(); err != nil {
		t.Fatal(err)
	}
	s2 := r2.Schema()
	rpc := s2.RPC(model.QName{Module: "example-system", Name: "reset-interface"})
	inDef := rpc.Input()
	nameDef := inDef.Child(model.QName{Module: "example-system", Name: "name"})
	in := containerNode(inDef)
	in.Children[nameDef.QName] = leafNode(t, s2, nameDef, "eth0")
	if err := ValidateNode(s2, inDef, in); err != nil {
		t.Fatalf("valid rpc input: %v", err)
	}
	delete(in.Children, nameDef.QName)
	wantTag(t, ValidateNode(s2, inDef, in), model.TagDataMissing, "/example-system:input/example-system:name")
	in.Children[nameDef.QName] = leafNode(t, s2, nameDef, "eth0")
	in.QName = model.QName{Module: "other", Name: "input"}
	wantTag(t, ValidateNode(s2, inDef, in), model.TagBadElement, "")
}

func TestMaterializeDefaultsChoiceAndContainers(t *testing.T) {
	files := map[string]string{
		"defmat.yang": `module defmat {
  yang-version 1.1;
  namespace "urn:test:dm";
  prefix dm;
  container root {
    choice mode {
      default fast;
      case fast { leaf speed { type uint8; default 10; } }
      case safe { leaf level { type uint8; default 1; } }
    }
    container outer {
      container inner { leaf deep { type string; default "d"; } }
    }
    container pres { presence "p"; leaf v { type uint8; default 5; } }
    leaf top { type uint16; default 1500; }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	rootDef := s.RootData(model.QName{Module: "defmat", Name: "root"})
	// Empty tree: non-presence root is created because it carries defaults;
	// choice default case, nested non-presence containers and default leaf are
	// materialised; presence container is not created.
	tree := model.NewTree()
	out := MaterializeDefaults(s, tree)
	root := out.Root.Children[rootDef.QName]
	if root == nil {
		t.Fatal("root container not materialised")
	}
	if got := root.Child(model.QName{Module: "defmat", Name: "top"}); got == nil || got.Value.Str != "1500" {
		t.Fatalf("top default = %+v", got)
	}
	if got := root.Child(model.QName{Module: "defmat", Name: "speed"}); got == nil || got.Value.Str != "10" {
		t.Fatalf("choice default case leaf = %+v", got)
	}
	if root.Child(model.QName{Module: "defmat", Name: "level"}) != nil {
		t.Fatal("non-default choice case leaf materialised")
	}
	outer := root.Child(model.QName{Module: "defmat", Name: "outer"})
	if outer == nil {
		t.Fatal("nested non-presence container not materialised")
	}
	inner := outer.Child(model.QName{Module: "defmat", Name: "inner"})
	if inner == nil {
		t.Fatal("deep non-presence container not materialised")
	}
	if d := inner.Child(model.QName{Module: "defmat", Name: "deep"}); d == nil || d.Value.Str != "d" {
		t.Fatalf("deep default = %+v", d)
	}
	if root.Child(model.QName{Module: "defmat", Name: "pres"}) != nil {
		t.Fatal("presence container materialised")
	}
	if err := ValidateTree(s, out); err != nil {
		t.Fatalf("validate materialized defaults: %v", err)
	}
	// Existing data selects a non-default case and is not overwritten.
	tree2 := model.NewTree()
	root2 := containerNode(rootDef)
	root2.Children[model.QName{Module: "defmat", Name: "level"}] = model.NewLeaf(model.QName{Module: "defmat", Name: "level"}, model.UintValue(7))
	tree2.Root.Children[rootDef.QName] = root2
	out2 := MaterializeDefaults(s, tree2)
	rootOut := out2.Root.Children[rootDef.QName]
	if rootOut.Child(model.QName{Module: "defmat", Name: "speed"}) != nil {
		t.Fatal("default case leaf added although another case is selected")
	}
	if got := rootOut.Child(model.QName{Module: "defmat", Name: "level"}); got == nil || got.Value.Str != "7" {
		t.Fatalf("existing level = %+v", got)
	}
}

func TestMaterializeDefaultsExample(t *testing.T) {
	r := NewRegistry()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	s := r.Schema()
	tree, _, _, e1 := exampleTree(t, s)
	out := MaterializeDefaults(s, tree)
	sysOut := out.Root.Children[model.QName{Module: "example-system", Name: "system"}]
	ifaceOut := sysOut.Children[model.QName{Module: "example-system", Name: "interface"}]
	for _, e := range ifaceOut.Entries {
		for name, want := range map[string]string{
			"mtu": "1500", "enabled": "true", "type": "example-system:ethernet", "admin-state": "up",
		} {
			c := e.Child(model.QName{Module: "example-system", Name: name})
			if c == nil || c.Value.Str != want {
				t.Fatalf("interface entry default %s = %+v, want %q", name, c, want)
			}
		}
		if e.Child(model.QName{Module: "example-system", Name: "qos"}) != nil {
			t.Fatal("presence container qos materialised")
		}
	}
	if err := ValidateTree(s, out); err != nil {
		t.Fatalf("validate materialized example: %v", err)
	}
	if e1.Child(model.QName{Module: "example-system", Name: "mtu"}) != nil {
		t.Fatal("example input tree mutated")
	}
}

func TestValidateAbsentConfigFalseDoesNotRequireMandatory(t *testing.T) {
	files := map[string]string{
		"cfgstate.yang": `module cfgstate {
  yang-version 1.1;
  namespace "urn:test:cs";
  prefix cs;
  container st {
    config false;
    leaf required { type string; mandatory true; }
  }
}`,
	}
	r := loadFiles(t, files)
	s := r.Schema()
	// Config datastores never store state; absent state must not trigger
	// mandatory data-missing (ARCH §6.5 item 7).
	if err := ValidateTree(s, model.NewTree()); err != nil {
		t.Fatalf("ValidateTree(empty) = %v, want nil", err)
	}
	// Present state data is still rejected with access-denied.
	stDef := s.RootData(model.QName{Module: "cfgstate", Name: "st"})
	reqDef := stDef.Child(model.QName{Module: "cfgstate", Name: "required"})
	tree := model.NewTree()
	st := containerNode(stDef)
	st.Children[reqDef.QName] = leafNode(t, s, reqDef, "x")
	tree.Root.Children[stDef.QName] = st
	wantTag(t, ValidateTree(s, tree), model.TagAccessDenied, "/cfgstate:st")
	// AllowState validates the state tree itself, including existence.
	if err := ValidateTreeWithOptions(s, tree, ValidateOptions{AllowState: true}); err != nil {
		t.Fatalf("AllowState with required present: %v", err)
	}
	emptyState := model.NewTree()
	emptyState.Root.Children[stDef.QName] = containerNode(stDef)
	err := ValidateTreeWithOptions(s, emptyState, ValidateOptions{AllowState: true})
	wantTag(t, err, model.TagDataMissing, "/cfgstate:st/cfgstate:required")
}
