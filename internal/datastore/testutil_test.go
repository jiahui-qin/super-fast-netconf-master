package datastore

import (
	"regexp"
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

const testMod = "example-system"

func qn(name string) model.QName { return model.QName{Module: testMod, Name: name} }

// schemaFixture mirrors the relevant parts of example-system plus fixtures for
// unique, choice, cross-module leafref and current() predicates.
type schemaFixture struct {
	schema *model.Schema

	system, hostname, degraded, ratio, endpoint, dns, aliases, selfMtu *model.SchemaNode
	ifaceList, ifaceName, mtu, enabled, ifaceType, adminState          *model.SchemaNode
	capabilities, address, parentRef, siblingRef, payload              *model.SchemaNode
	description, ipv4, ipv6, qos, priority, opaque, operState          *model.SchemaNode
	choice                                                             *model.SchemaNode
	serviceList, serviceName, servicePort, serviceProto                *model.SchemaNode
	auxRef, sink, sinkRef                                              *model.SchemaNode
	linkList, linkKey                                                  *model.SchemaNode
	multiList, multiA, multiB, multiVal                                *model.SchemaNode

	types map[string]*model.Type
}

func newSchemaFixture() *schemaFixture {
	f := &schemaFixture{types: make(map[string]*model.Type)}

	plainString := &model.Type{Kind: model.TypeString}
	hostnameType := &model.Type{
		Kind:     model.TypeString,
		Lengths:  []model.Range{{Min: "1", Max: "63"}},
		Patterns: []model.Pattern{{Expr: `^[a-zA-Z0-9][a-zA-Z0-9.-]*$`, Re: regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*$`)}},
	}
	nameType := &model.Type{Kind: model.TypeString, Lengths: []model.Range{{Min: "1", Max: "64"}}}
	mtuType := &model.Type{Kind: model.TypeUint16, Ranges: []model.Range{{Min: "68", Max: "9216"}}}
	boolType := &model.Type{Kind: model.TypeBoolean}
	uint8Type := &model.Type{Kind: model.TypeUint8, Ranges: []model.Range{{Min: "0", Max: "7"}}}
	decimalType := &model.Type{Kind: model.TypeDecimal64, FractionDigits: 2, Ranges: []model.Range{{Min: "0.00", Max: "100.00"}}}
	binaryType := &model.Type{Kind: model.TypeBinary, Lengths: []model.Range{{Min: "0", Max: "1024"}}}
	bitsType := &model.Type{Kind: model.TypeBits, Bits: []model.Bit{{Name: "autoneg", Position: 0}, {Name: "flow-control", Position: 1}, {Name: "jumbo", Position: 2}}}
	enumType := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up", Value: 0}, {Name: "down", Value: 1}, {Name: "testing", Value: 2}}}
	baseID := qn("interface-type")
	ethID := qn("ethernet")
	loopID := qn("loopback")
	idRefType := &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{baseID}}
	unionType := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{
		{Kind: model.TypeUint16},
		{Kind: model.TypeString, Lengths: []model.Range{{Min: "1", Max: "64"}}},
	}}
	protoType := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "tcp", Value: 0}, {Name: "udp", Value: 1}}}
	f.types["string"] = plainString
	f.types["hostname"] = hostnameType
	f.types["name"] = nameType
	f.types["mtu"] = mtuType
	f.types["bool"] = boolType
	f.types["uint8"] = uint8Type
	f.types["decimal"] = decimalType
	f.types["binary"] = binaryType
	f.types["bits"] = bitsType
	f.types["enum"] = enumType
	f.types["identityref"] = idRefType
	f.types["union"] = unionType
	f.types["proto"] = protoType

	leaf := func(name string, typ *model.Type, cfg ...func(*model.SchemaNode)) *model.SchemaNode {
		n := &model.SchemaNode{QName: qn(name), Kind: model.SchemaLeaf, Config: true, Type: typ}
		for _, c := range cfg {
			c(n)
		}
		return n
	}
	mandatory := func(n *model.SchemaNode) { n.Mandatory = true }
	def := func(d string) func(*model.SchemaNode) {
		return func(n *model.SchemaNode) { n.Default = d; n.HasDefault = true }
	}

	f.hostname = leaf("hostname", hostnameType, mandatory)
	f.degraded = leaf("degraded", &model.Type{Kind: model.TypeEmpty})
	f.ratio = leaf("ratio", decimalType)
	f.endpoint = leaf("endpoint", &model.Type{Kind: model.TypeInstanceIdentifier})
	f.dns = &model.SchemaNode{QName: qn("dns-server"), Kind: model.SchemaLeafList, Config: true, Type: plainString, OrderedBy: model.OrderedByUser}
	f.aliases = &model.SchemaNode{QName: qn("aliases"), Kind: model.SchemaLeafList, Config: true, Type: plainString, OrderedBy: model.OrderedBySystem}

	f.ifaceName = leaf("name", nameType, mandatory)
	f.mtu = leaf("mtu", mtuType, def("1500"))
	f.enabled = leaf("enabled", boolType, def("true"))
	f.ifaceType = leaf("type", idRefType, def("example-system:ethernet"))
	f.adminState = leaf("admin-state", enumType, def("up"))
	f.capabilities = leaf("capabilities", bitsType)
	f.address = leaf("address", unionType)
	f.payload = leaf("payload", binaryType)
	f.ipv4 = leaf("ipv4-address", plainString)
	f.ipv6 = leaf("ipv6-address", plainString)
	f.priority = leaf("priority", uint8Type)
	f.description = leaf("description", plainString)
	f.opaque = &model.SchemaNode{QName: qn("opaque"), Kind: model.SchemaAnyData, Config: true}
	f.operState = &model.SchemaNode{QName: qn("oper-state"), Kind: model.SchemaLeaf, Config: false, Type: plainString}

	// Leafrefs (declared after their target leaves exist).
	f.parentRef = leaf("parent", &model.Type{
		Kind: model.TypeLeafRef, LeafRefPath: "/example-system:system/example-system:interface/example-system:name",
		LeafRefTarget: f.ifaceName, RequireInstance: true, HasRequireInstance: true,
	})
	f.siblingRef = leaf("sibling-name", &model.Type{
		Kind: model.TypeLeafRef, LeafRefPath: "../example-system:name",
		LeafRefTarget: f.ifaceName, RequireInstance: true, HasRequireInstance: true,
	})
	f.selfMtu = leaf("self-mtu", &model.Type{
		Kind: model.TypeLeafRef, LeafRefPath: "../example-system:interface[example-system:name=current()/../example-system:hostname]/example-system:mtu",
		LeafRefTarget: f.mtu, RequireInstance: true, HasRequireInstance: true,
	})

	f.qos = &model.SchemaNode{QName: qn("qos"), Kind: model.SchemaContainer, Config: true, Presence: true,
		ChildIndex: map[model.QName]*model.SchemaNode{f.priority.QName: f.priority}}
	f.qos.Children = []*model.SchemaNode{f.priority}

	caseIPv4 := &model.SchemaNode{QName: model.QName{Module: testMod, Name: "ipv4"}, Kind: model.SchemaCase}
	caseIPv4.Children = []*model.SchemaNode{f.ipv4}
	caseIPv6 := &model.SchemaNode{QName: model.QName{Module: testMod, Name: "ipv6"}, Kind: model.SchemaCase}
	caseIPv6.Children = []*model.SchemaNode{f.ipv6}
	f.choice = &model.SchemaNode{QName: qn("address-family"), Kind: model.SchemaChoice, DefaultCase: "ipv4"}
	f.choice.Children = []*model.SchemaNode{caseIPv4, caseIPv6}

	f.ifaceList = &model.SchemaNode{
		QName: qn("interface"), Kind: model.SchemaList, Config: true,
		Keys:        []model.QName{f.ifaceName.QName},
		OrderedBy:   model.OrderedByUser,
		MaxElements: 64,
	}
	// use of child index built below
	f.ifaceList.Children = []*model.SchemaNode{
		f.ifaceName, f.mtu, f.enabled, f.ifaceType, f.adminState, f.capabilities,
		f.address, f.parentRef, f.siblingRef, f.payload, f.choice, f.qos,
		f.opaque, f.description, f.operState,
	}
	f.ifaceList.ChildIndex = make(map[model.QName]*model.SchemaNode)
	for _, c := range f.ifaceList.Children {
		if c.Kind == model.SchemaChoice {
			for _, cs := range c.Children {
				for _, cc := range cs.Children {
					f.ifaceList.ChildIndex[cc.QName] = cc
				}
			}
			continue
		}
		f.ifaceList.ChildIndex[c.QName] = c
	}

	f.serviceName = leaf("name", plainString, mandatory)
	f.servicePort = leaf("port", &model.Type{Kind: model.TypeUint16, Ranges: []model.Range{{Min: "1", Max: "65535"}}})
	f.serviceProto = leaf("proto", protoType)
	f.serviceList = &model.SchemaNode{
		QName: qn("service"), Kind: model.SchemaList, Config: true,
		Keys:       []model.QName{f.serviceName.QName},
		Children:   []*model.SchemaNode{f.serviceName, f.servicePort, f.serviceProto},
		ChildIndex: map[model.QName]*model.SchemaNode{f.serviceName.QName: f.serviceName, f.servicePort.QName: f.servicePort, f.serviceProto.QName: f.serviceProto},
		Unique:     [][]model.QName{{f.servicePort.QName, f.serviceProto.QName}},
	}

	f.system = &model.SchemaNode{QName: qn("system"), Kind: model.SchemaContainer, Config: true, Presence: true}
	f.system.Children = []*model.SchemaNode{
		f.hostname, f.degraded, f.ratio, f.endpoint, f.dns, f.aliases, f.ifaceList,
		f.selfMtu, f.serviceList,
	}
	f.system.ChildIndex = make(map[model.QName]*model.SchemaNode)
	for _, c := range f.system.Children {
		f.system.ChildIndex[c.QName] = c
	}

	auxMod := "aux-mod"
	f.auxRef = &model.SchemaNode{QName: model.QName{Module: auxMod, Name: "aux-ref"}, Kind: model.SchemaLeaf, Config: true,
		Type: &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/example-system:system/example-system:hostname",
			LeafRefTarget: f.hostname, RequireInstance: true, HasRequireInstance: true}}
	f.sink = &model.SchemaNode{QName: qn("sink"), Kind: model.SchemaLeafList, Config: true, Type: plainString}
	f.sinkRef = leaf("sink-ref", &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/example-system:sink",
		LeafRefTarget: f.sink, RequireInstance: true, HasRequireInstance: true})
	f.linkKey = &model.SchemaNode{QName: qn("ref"), Kind: model.SchemaLeaf, Config: true,
		Type: &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/example-system:system/example-system:hostname",
			LeafRefTarget: f.hostname, RequireInstance: true, HasRequireInstance: true}}
	f.linkList = &model.SchemaNode{QName: qn("link"), Kind: model.SchemaList, Config: true,
		Keys: []model.QName{f.linkKey.QName}, Children: []*model.SchemaNode{f.linkKey},
		ChildIndex: map[model.QName]*model.SchemaNode{f.linkKey.QName: f.linkKey}}

	f.multiA = leaf("a", plainString, mandatory)
	f.multiB = leaf("b", plainString, mandatory)
	f.multiVal = leaf("val", plainString)
	f.multiList = &model.SchemaNode{QName: qn("multi"), Kind: model.SchemaList, Config: true,
		Keys:       []model.QName{f.multiA.QName, f.multiB.QName},
		Children:   []*model.SchemaNode{f.multiA, f.multiB, f.multiVal},
		ChildIndex: map[model.QName]*model.SchemaNode{f.multiA.QName: f.multiA, f.multiB.QName: f.multiB, f.multiVal.QName: f.multiVal}}

	baseQ := qn("interface-type")
	f.schema = &model.Schema{
		Modules: []*model.Module{
			{Name: testMod, Namespace: "urn:example:yang:example-system", Prefix: "exsys", YangVersion: "1.1"},
			{Name: auxMod, Namespace: "urn:example:yang:aux-mod", Prefix: "aux", YangVersion: "1.1"},
		},
		ModuleIndex: map[string]*model.Module{
			testMod: {Name: testMod, Namespace: "urn:example:yang:example-system", Prefix: "exsys", YangVersion: "1.1"},
			auxMod:  {Name: auxMod, Namespace: "urn:example:yang:aux-mod", Prefix: "aux", YangVersion: "1.1"},
		},
		Identities:    []*model.Identity{{QName: baseQ}, {QName: ethID, Bases: []model.QName{baseQ}}, {QName: loopID, Bases: []model.QName{baseQ}}},
		IdentityIndex: map[model.QName]*model.Identity{baseQ: {QName: baseQ}, ethID: {QName: ethID, Bases: []model.QName{baseQ}}, loopID: {QName: loopID, Bases: []model.QName{baseQ}}},
		Data:          []*model.SchemaNode{f.system, f.auxRef, f.linkList, f.sink, f.sinkRef, f.multiList},
		DataIndex: map[model.QName]*model.SchemaNode{
			f.system.QName:    f.system,
			f.auxRef.QName:    f.auxRef,
			f.linkList.QName:  f.linkList,
			f.sink.QName:      f.sink,
			f.sinkRef.QName:   f.sinkRef,
			f.multiList.QName: f.multiList,
		},
	}
	return f
}

func (f *schemaFixture) pv(def *model.SchemaNode, lex string) model.Value {
	v, err := value.Parse(f.schema, def.Type, lex)
	if err != nil {
		panic(err)
	}
	return v
}

func (f *schemaFixture) tv(t testing.TB, def *model.SchemaNode, lex string) model.Value {
	t.Helper()
	v, err := value.Parse(f.schema, def.Type, lex)
	if err != nil {
		t.Fatalf("Parse(%s, %q): %v", def.QName, lex, err)
	}
	return v
}

func (f *schemaFixture) leaf(def *model.SchemaNode, v model.Value) *model.Node {
	n := model.NewLeaf(def.QName, v)
	n.Def = def
	return n
}

func (f *schemaFixture) leafLex(t testing.TB, def *model.SchemaNode, lex string) *model.Node {
	t.Helper()
	return f.leaf(def, f.tv(t, def, lex))
}

func (f *schemaFixture) leafRaw(def *model.SchemaNode, v model.Value) *model.Node {
	n := model.NewLeaf(def.QName, v)
	n.Def = def
	return n
}

func (f *schemaFixture) container(def *model.SchemaNode, children ...*model.Node) *model.Node {
	n := model.NewContainer(def.QName)
	n.Def = def
	for _, c := range children {
		n.Children[c.QName] = c
	}
	return n
}

func (f *schemaFixture) entry(listDef *model.SchemaNode, children ...*model.Node) *model.Node {
	n := model.NewListEntry(listDef.QName)
	n.Def = listDef
	for _, c := range children {
		n.Children[c.QName] = c
	}
	return n
}

func (f *schemaFixture) list(listDef *model.SchemaNode, entries ...*model.Node) *model.Node {
	n := model.NewList(listDef.QName)
	n.Def = listDef
	n.Entries = entries
	return n
}

func (f *schemaFixture) leaflist(def *model.SchemaNode, vals ...model.Value) *model.Node {
	n := model.NewLeafList(def.QName, vals...)
	n.Def = def
	return n
}

func (f *schemaFixture) anydata(def *model.SchemaNode, raw []byte, enc model.Encoding) *model.Node {
	n := model.NewAnyData(def.QName, raw, enc)
	n.Def = def
	return n
}

func (f *schemaFixture) ifaceStep(name string) model.PathStep {
	return model.PathStep{QName: f.ifaceList.QName, Keys: []model.KeyValue{{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, name)}}}
}

func (f *schemaFixture) sysPath(rest ...model.PathStep) model.Path {
	p := make(model.Path, 0, 1+len(rest))
	p = append(p, model.PathStep{QName: f.system.QName})
	return append(p, rest...)
}

func step(q model.QName) model.PathStep { return model.PathStep{QName: q} }

// Seed-like tree: system with hostname and count interfaces.
func (f *schemaFixture) seedTree(t testing.TB, hostname string, count int) *model.Tree {
	t.Helper()
	f.ifaceList.MaxElements = 64
	var entries []*model.Node
	for i := 0; i < count; i++ {
		name := "eth" + itoa(uint64(i))
		e := f.entry(f.ifaceList,
			f.leafLex(t, f.ifaceName, name),
			f.leafLex(t, f.mtu, "1500"),
			f.leafLex(t, f.enabled, "true"),
			f.leafLex(t, f.ifaceType, "example-system:ethernet"),
			f.leafLex(t, f.adminState, "up"),
		)
		entries = append(entries, e)
	}
	sys := f.container(f.system,
		f.leafLex(t, f.hostname, hostname),
		f.list(f.ifaceList, entries...),
	)
	tr := model.NewTree()
	tr.Root.Children[f.system.QName] = sys
	return tr
}

func wantTag(t *testing.T, err error, tag model.ErrorTag) *model.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error tag %s, got nil", tag)
	}
	me := model.AsError(err)
	if me.Tag != tag {
		t.Fatalf("error tag = %s, want %s (message: %s)", me.Tag, tag, me.Message)
	}
	if me.Type != model.ErrorTypeApplication {
		t.Fatalf("error type = %s, want application", me.Type)
	}
	return me
}

func wantNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", model.AsError(err))
	}
}
