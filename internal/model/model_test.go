package model

import (
	"errors"
	"strings"
	"testing"
	"unsafe"
)

func TestQName(t *testing.T) {
	q := QName{Module: "exsys", Name: "system"}
	if got, want := q.String(), "exsys:system"; got != want {
		t.Fatalf("QName.String() = %q, want %q", got, want)
	}
	got, err := ParseQName("exsys:system")
	if err != nil || got != q {
		t.Fatalf("ParseQName() = %v, %v", got, err)
	}
	got, err = ParseQName("system")
	if err != nil || got != (QName{Name: "system"}) {
		t.Fatalf("ParseQName(unqualified) = %v, %v", got, err)
	}
	if _, err := ParseQName("a:b:c"); err == nil {
		t.Fatal("ParseQName(a:b:c) succeeded, want error")
	}
}

func TestValue(t *testing.T) {
	if v := IntValue(-42); v.Kind != KindInt || v.Str != "-42" {
		t.Fatalf("IntValue = %+v", v)
	}
	if n, err := IntValue(-42).Int64(); err != nil || n != -42 {
		t.Fatalf("Int64 = %d, %v", n, err)
	}
	if n, err := Uint64Value(18446744073709551615).Uint64(); err != nil || n != 18446744073709551615 {
		t.Fatalf("Uint64 = %d, %v", n, err)
	}
	// RFC 7951 §6.1 JSON categories: only int8..32/uint8..32 are JSON numbers;
	// int64/uint64/decimal64 are JSON strings.
	if !IntValue(1).Kind.IsNumber() || !UintValue(1).Kind.IsNumber() {
		t.Fatal("KindInt/KindUint must be JSON numbers")
	}
	for _, v := range []Value{Int64Value(1), Uint64Value(1), DecimalValue("1.00"), StringValue("x")} {
		if v.Kind.IsNumber() {
			t.Fatalf("kind %s must not be a JSON number (RFC 7951 §6.1)", v.Kind)
		}
	}
	if n, err := Int64Value(-9223372036854775808).Int64(); err != nil || n != -9223372036854775808 {
		t.Fatalf("Int64Value min = %d, %v", n, err)
	}
	if b, err := BoolValue(true).Bool(); err != nil || !b {
		t.Fatalf("Bool = %v, %v", b, err)
	}
	if v := IdentityRefValue("exsys", "ethernet"); v.Str != "exsys:ethernet" || v.Kind != KindIdentityRef {
		t.Fatalf("IdentityRefValue = %+v", v)
	}
	if v := BitsValue("a", "b"); v.Str != "a b" {
		t.Fatalf("BitsValue = %+v", v)
	}
	if v := EmptyValue(); v.Kind != KindEmpty || v.Str != "" {
		t.Fatalf("EmptyValue = %+v", v)
	}
	if _, err := StringValue("x").Int64(); err == nil {
		t.Fatal("StringValue.Int64() succeeded, want error")
	}
}

func TestPathStringAndClone(t *testing.T) {
	v := StringValue("eth0")
	p := Path{
		{QName: QName{Module: "exsys", Name: "system"}},
		{QName: QName{Module: "exsys", Name: "interface"}, Keys: []KeyValue{{QName: QName{Module: "exsys", Name: "name"}, Value: v}}},
		{QName: QName{Module: "exsys", Name: "mtu"}},
	}
	if got, want := p.String(), "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu"; got != want {
		t.Fatalf("Path.String() = %q, want %q", got, want)
	}
	if !p.Equal(p.Clone()) {
		t.Fatal("Path.Clone not equal to original")
	}
	lv := StringValue("1.1.1.1")
	pl := Path{{QName: QName{Module: "exsys", Name: "dns-server"}, Value: &lv}}
	if got, want := pl.String(), "/exsys:dns-server[.='1.1.1.1']"; got != want {
		t.Fatalf("leaf-list Path.String() = %q, want %q", got, want)
	}
	// Key values escape backslash and single quote deterministically.
	weird := StringValue(`a'b\c`)
	pq := Path{{QName: QName{Module: "exsys", Name: "interface"}, Keys: []KeyValue{{QName: QName{Module: "exsys", Name: "name"}, Value: weird}}}}
	if got, want := pq.String(), `/exsys:interface[exsys:name='a\'b\\c']`; got != want {
		t.Fatalf("escaped Path.String() = %q, want %q", got, want)
	}
}

func treeFixture() *Tree {
	t := NewTree()
	sys := NewContainer(QName{Module: "exsys", Name: "system"})
	hostname := NewLeaf(QName{Module: "exsys", Name: "hostname"}, StringValue("router-1"))
	list := NewList(QName{Module: "exsys", Name: "interface"})

	eth0 := NewListEntry(QName{Module: "exsys", Name: "interface"})
	eth0.Children[QName{Module: "exsys", Name: "name"}] = NewLeaf(QName{Module: "exsys", Name: "name"}, StringValue("eth0"))
	eth0.Children[QName{Module: "exsys", Name: "mtu"}] = NewLeaf(QName{Module: "exsys", Name: "mtu"}, UintValue(1500))

	eth1 := NewListEntry(QName{Module: "exsys", Name: "interface"})
	eth1.Children[QName{Module: "exsys", Name: "name"}] = NewLeaf(QName{Module: "exsys", Name: "name"}, StringValue("eth1"))

	list.Entries = []*Node{eth0, eth1}
	sys.Children[QName{Module: "exsys", Name: "hostname"}] = hostname
	sys.Children[QName{Module: "exsys", Name: "interface"}] = list
	t.Root.Children[QName{Module: "exsys", Name: "system"}] = sys
	return t
}

func TestTreeLookup(t *testing.T) {
	tr := treeFixture()
	path := Path{
		{QName: QName{Module: "exsys", Name: "system"}},
		{QName: QName{Module: "exsys", Name: "interface"}, Keys: []KeyValue{{QName: QName{Module: "exsys", Name: "name"}, Value: StringValue("eth0")}}},
		{QName: QName{Module: "exsys", Name: "mtu"}},
	}
	n := tr.Lookup(path)
	if n == nil || n.Value != UintValue(1500) {
		t.Fatalf("Lookup(mtu) = %+v", n)
	}
	missing := Path{
		{QName: QName{Module: "exsys", Name: "system"}},
		{QName: QName{Module: "exsys", Name: "interface"}, Keys: []KeyValue{{QName: QName{Module: "exsys", Name: "name"}, Value: StringValue("eth9")}}},
	}
	if n := tr.Lookup(missing); n != nil {
		t.Fatalf("Lookup(missing entry) = %+v, want nil", n)
	}
	if n := tr.Lookup(Path{{QName: QName{Module: "exsys", Name: "system"}}, {QName: QName{Module: "exsys", Name: "interface"}}}); n == nil || n.Kind != NodeList || len(n.Entries) != 2 {
		t.Fatalf("Lookup(list) = %+v", n)
	}
}

func TestNodeCloneIsDeep(t *testing.T) {
	tr := treeFixture()
	cp := tr.Clone()
	path := Path{
		{QName: QName{Module: "exsys", Name: "system"}},
		{QName: QName{Module: "exsys", Name: "interface"}, Keys: []KeyValue{{QName: QName{Module: "exsys", Name: "name"}, Value: StringValue("eth0")}}},
		{QName: QName{Module: "exsys", Name: "mtu"}},
	}
	cp.Lookup(path).Value = UintValue(9000)
	if got := tr.Lookup(path).Value; got != UintValue(1500) {
		t.Fatalf("original mutated: %+v", got)
	}
}

func TestEditOpRemoveIsMVP(t *testing.T) {
	if OpRemove.String() != "remove" {
		t.Fatalf("OpRemove.String() = %q", OpRemove.String())
	}
	// Contract: remove is an MVP-supported edit operation (not P1).
	n := &Node{Kind: NodeContainer, Op: OpRemove}
	if n.Op != OpRemove || OpNone == OpRemove {
		t.Fatalf("remove op constants broken: %d %d", n.Op, OpNone)
	}
}

func TestError(t *testing.T) {
	e := NewError(ErrorTypeApplication, TagInvalidValue, "bad mtu").WithPath("/exsys:system/exsys:mtu").WithInfo("bad-element", "mtu")
	if e.Severity != SeverityError {
		t.Fatalf("severity = %q", e.Severity)
	}
	if !HasTag(error(e), TagInvalidValue) {
		t.Fatal("HasTag(invalid-value) = false")
	}
	// WithInfo must not mutate the receiver.
	if len(e.Info) != 1 {
		t.Fatalf("receiver mutated: %+v", e.Info)
	}
	plain := AsError(errors.New("boom"))
	if plain.Tag != TagOperationFailed || plain.Err == nil {
		t.Fatalf("AsError = %+v", plain)
	}
	if AsError(e) != e {
		t.Fatal("AsError did not preserve *Error")
	}
}

func TestSchemaHelpers(t *testing.T) {
	base := QName{Module: "exsys", Name: "interface-type"}
	eth := QName{Module: "exsys", Name: "ethernet"}
	fast := QName{Module: "exsys", Name: "ethernet-fast"}
	s := &Schema{
		IdentityIndex: map[QName]*Identity{
			base: {QName: base},
			eth:  {QName: eth, Bases: []QName{base}},
			fast: {QName: fast, Bases: []QName{eth}},
		},
	}
	if !s.DerivesFrom(fast, base) {
		t.Fatal("DerivesFrom(fast, base) = false")
	}
	if s.DerivesFrom(base, fast) {
		t.Fatal("DerivesFrom(base, fast) = true")
	}
	if s.DerivesFrom(QName{Module: "exsys", Name: "unknown"}, base) {
		t.Fatal("DerivesFrom(unknown) = true")
	}
	// Unknown identities are false even when q == base.
	unk := QName{Module: "exsys", Name: "unknown"}
	if s.DerivesFrom(unk, unk) {
		t.Fatal("DerivesFrom(unknown, same unknown) = true, want false")
	}
	if !s.DerivesFrom(base, base) {
		t.Fatal("DerivesFrom(known base, base) = false, want true")
	}

	cont := &SchemaNode{QName: QName{Module: "exsys", Name: "system"}, Kind: SchemaContainer}
	leaf := &SchemaNode{QName: QName{Module: "exsys", Name: "hostname"}, Kind: SchemaLeaf, Parent: cont}
	cont.ChildIndex = map[QName]*SchemaNode{leaf.QName: leaf}
	if cont.Child(leaf.QName) != leaf {
		t.Fatal("Child lookup failed")
	}
	if cont.Child(QName{Module: "exsys", Name: "missing"}) != nil {
		t.Fatal("Child(missing) != nil")
	}
}

// TestMemoryFootprint records the actual struct sizes used to derive the
// memory budget in docs/ARCH.md §3.6 (run with -v to see the numbers).
func TestMemoryFootprint(t *testing.T) {
	node := int(unsafe.Sizeof(Node{}))
	pathStep := int(unsafe.Sizeof(PathStep{}))
	qname := int(unsafe.Sizeof(QName{}))
	value := int(unsafe.Sizeof(Value{}))
	t.Logf("sizeof: Node=%d PathStep=%d QName=%d Value=%d", node, pathStep, qname, value)
	if node < 128 || node > 256 {
		t.Fatalf("Node size %d outside expected 128..256; update docs/ARCH.md §3.6", node)
	}
	if strings.TrimSpace(NewTree().Root.QName.String()) != "" {
		t.Fatal("virtual root QName should be empty")
	}
}

func TestSubtreeFilterClassification(t *testing.T) {
	root := &SubtreeFilter{Children: []*SubtreeFilter{
		{QName: QName{Module: "exsys", Name: "system"}, Children: []*SubtreeFilter{
			{QName: QName{Module: "exsys", Name: "hostname"}}, // empty leaf -> presence/selection match
			{QName: QName{Module: "exsys", Name: "interface"}, Children: []*SubtreeFilter{
				{QName: QName{Module: "exsys", Name: "name"}, HasContent: true, Content: "eth0"},
			}},
		}},
	}}
	// The virtual root holds top-level filter nodes; callers treat the zero-QName
	// root separately (empty Children = select all).
	if len(root.Children) != 1 || root.Children[0].QName.Name != "system" {
		t.Fatalf("virtual root children wrong: %+v", root)
	}
	hostname := root.Children[0].Children[0]
	if !hostname.IsSelection() || hostname.IsContentMatch() || hostname.IsContainment() {
		t.Fatalf("empty leaf classification wrong: %+v", hostname)
	}
	name := root.Children[0].Children[1].Children[0]
	if name.IsSelection() || !name.IsContentMatch() || name.IsContainment() || name.Content != "eth0" {
		t.Fatalf("content match classification wrong: %+v", name)
	}
	if !root.Children[0].IsContainment() || root.Children[0].IsSelection() || root.Children[0].IsContentMatch() {
		t.Fatalf("containment classification wrong: %+v", root.Children[0])
	}
	if !(&SubtreeFilter{}).IsSelection() {
		t.Fatal("zero SubtreeFilter should be a selection node")
	}
}

func TestNodeValueOpsCloneAndEffective(t *testing.T) {
	n := NewLeafList(QName{Module: "exsys", Name: "dns-server"}, StringValue("a"), StringValue("b"), StringValue("c"))
	n.Op = OpMerge
	n.ValueOps = []EditOp{OpDelete, OpNone, OpRemove}
	if got := n.ValueOp(0, OpMerge); got != OpDelete {
		t.Fatalf("ValueOp(0) = %s, want delete", got)
	}
	if got := n.ValueOp(1, OpMerge); got != OpMerge {
		t.Fatalf("ValueOp(1) = %s, want inherited merge", got)
	}
	if got := n.ValueOp(2, OpCreate); got != OpRemove {
		t.Fatalf("ValueOp(2) = %s, want remove", got)
	}
	if got := n.ValueOp(9, OpReplace); got != OpReplace {
		t.Fatalf("ValueOp(out of range) = %s, want inherited", got)
	}
	cp := n.Clone()
	if len(cp.ValueOps) != 3 || cp.ValueOp(0, OpNone) != OpDelete {
		t.Fatalf("Clone ValueOps = %v", cp.ValueOps)
	}
	cp.ValueOps[0] = OpCreate
	if n.ValueOps[0] != OpDelete {
		t.Fatal("Clone shares ValueOps backing array")
	}
	if OrderedByUser.String() != "user" || OrderedBySystem.String() != "system" {
		t.Fatalf("OrderedBy strings = %q/%q", OrderedByUser, OrderedBySystem)
	}
}
