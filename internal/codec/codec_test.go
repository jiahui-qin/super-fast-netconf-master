package codec

import (
	"bytes"
	"encoding/xml"
	"reflect"
	"strings"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

type testXMLNode struct {
	XMLName  xml.Name
	Children []testXMLNode `xml:",any"`
}

func parseTestXML(data []byte) (*testXMLNode, error) {
	var root testXMLNode
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	return &root, nil
}

func (n *testXMLNode) childNS(local, space string) *testXMLNode {
	if n == nil {
		return nil
	}
	for i := range n.Children {
		if n.Children[i].XMLName.Local == local && n.Children[i].XMLName.Space == space {
			return &n.Children[i]
		}
	}
	return nil
}

const (
	sysMod  = "example-system"
	sysNS   = "urn:example:yang:example-system"
	augMod  = "example-augment"
	augNS   = "urn:example:yang:example-augment"
	baseIID = "interface-type"
)

type richFixture struct {
	schema   *model.Schema
	codec    *Codec
	system   *model.SchemaNode
	iface    *model.SchemaNode
	nested   *model.SchemaNode
	name     *model.SchemaNode
	mtu      *model.SchemaNode
	desc     *model.SchemaNode
	status   *model.SchemaNode
	stats    *model.SchemaNode
	opaque   *model.SchemaNode
	reset    *model.SchemaNode
	rpcIn    *model.SchemaNode
	rpcOut   *model.SchemaNode
	notif    *model.SchemaNode
	hostname *model.SchemaNode
	dns      *model.SchemaNode
	endpoint *model.SchemaNode
	typ      *model.SchemaNode
	kinds    *model.SchemaNode
}

func mkLeaf(q model.QName, t *model.Type, config bool) *model.SchemaNode {
	return &model.SchemaNode{QName: q, Kind: model.SchemaLeaf, Config: config, Type: t}
}

func mkContainer(q model.QName, config bool) *model.SchemaNode {
	return &model.SchemaNode{QName: q, Kind: model.SchemaContainer, Config: config,
		ChildIndex: map[model.QName]*model.SchemaNode{}}
}

func addSchemaChild(c, ch *model.SchemaNode) {
	ch.Parent = c
	c.Children = append(c.Children, ch)
	if c.ChildIndex == nil {
		c.ChildIndex = map[model.QName]*model.SchemaNode{}
	}
	if ch.Kind.IsData() {
		c.ChildIndex[ch.QName] = ch
	}
}

func richSchemaFixture() *richFixture {
	m := &richFixture{}
	sc := model.QName{Module: sysMod}
	strT := &model.Type{Kind: model.TypeString}
	hostT := &model.Type{Kind: model.TypeString, Lengths: []model.Range{{Min: "1", Max: "63"}}}
	uint8T := &model.Type{Kind: model.TypeUint8}
	uint16T := &model.Type{Kind: model.TypeUint16}
	uint32T := &model.Type{Kind: model.TypeUint32}
	int64T := &model.Type{Kind: model.TypeInt64}
	uint64T := &model.Type{Kind: model.TypeUint64}
	decimalT := &model.Type{Kind: model.TypeDecimal64, FractionDigits: 2, Ranges: []model.Range{{Min: "0.00", Max: "100.00"}}}
	boolT := &model.Type{Kind: model.TypeBoolean}
	emptyT := &model.Type{Kind: model.TypeEmpty}
	binaryT := &model.Type{Kind: model.TypeBinary, Lengths: []model.Range{{Min: "0", Max: "1024"}}}
	bitsT := &model.Type{Kind: model.TypeBits, Bits: []model.Bit{{Name: "autoneg", Position: 0}, {Name: "flow-control", Position: 1}, {Name: "jumbo", Position: 2}}}
	enumT := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up"}, {Name: "down"}, {Name: "testing"}}}
	unionT := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{uint16T, {Kind: model.TypeString, Lengths: []model.Range{{Min: "1", Max: "64"}}}}}
	idrefT := &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{{Module: sysMod, Name: baseIID}}}
	iidT := &model.Type{Kind: model.TypeInstanceIdentifier}
	unionIDT := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{idrefT, strT}}

	m.system = mkContainer(model.QName{Module: sysMod, Name: "system"}, true)
	m.system.Presence = true

	m.hostname = mkLeaf(model.QName{Module: sysMod, Name: "hostname"}, hostT, true)
	m.hostname.Mandatory = true
	addSchemaChild(m.system, m.hostname)

	degraded := mkLeaf(model.QName{Module: sysMod, Name: "degraded"}, emptyT, true)
	addSchemaChild(m.system, degraded)

	ratio := mkLeaf(model.QName{Module: sysMod, Name: "ratio"}, decimalT, true)
	addSchemaChild(m.system, ratio)

	m.endpoint = mkLeaf(model.QName{Module: sysMod, Name: "endpoint"}, iidT, true)
	addSchemaChild(m.system, m.endpoint)

	m.dns = mkLeaf(model.QName{Module: sysMod, Name: "dns-server"}, strT, true)
	m.dns.Kind = model.SchemaLeafList
	m.dns.OrderedBy = model.OrderedByUser
	addSchemaChild(m.system, m.dns)

	m.typ = mkLeaf(model.QName{Module: sysMod, Name: "system-type"}, idrefT, true)
	addSchemaChild(m.system, m.typ)

	m.kinds = mkLeaf(model.QName{Module: sysMod, Name: "kinds"}, idrefT, true)
	m.kinds.Kind = model.SchemaLeafList
	addSchemaChild(m.system, m.kinds)

	for _, l := range []*model.SchemaNode{
		mkLeaf(model.QName{Module: sysMod, Name: "count32"}, uint32T, true),
		mkLeaf(model.QName{Module: sysMod, Name: "count64"}, int64T, true),
		mkLeaf(model.QName{Module: sysMod, Name: "big"}, uint64T, true),
		mkLeaf(model.QName{Module: sysMod, Name: "enabled"}, boolT, true),
		mkLeaf(model.QName{Module: sysMod, Name: "payload"}, binaryT, true),
		mkLeaf(model.QName{Module: sysMod, Name: "caps"}, bitsT, true),
		mkLeaf(model.QName{Module: sysMod, Name: "admin-state"}, enumT, true),
		mkLeaf(model.QName{Module: sysMod, Name: "address"}, unionT, true),
	} {
		addSchemaChild(m.system, l)
	}
	unionIDDef := mkLeaf(model.QName{Module: sysMod, Name: "union-id"}, unionIDT, true)
	addSchemaChild(m.system, unionIDDef)
	lrUnion := &model.Type{Kind: model.TypeLeafRef,
		LeafRefPath: "/example-system:system/example-system:union-id", LeafRefTarget: unionIDDef}
	addSchemaChild(m.system, mkLeaf(model.QName{Module: sysMod, Name: "union-id-ref"}, lrUnion, true))

	choice := &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "address-family"},
		Kind:  model.SchemaChoice,
	}
	cIP4 := &model.SchemaNode{QName: model.QName{Module: sysMod, Name: "ipv4"}, Kind: model.SchemaCase}
	cIP6 := &model.SchemaNode{QName: model.QName{Module: sysMod, Name: "ipv6"}, Kind: model.SchemaCase}
	ip4 := mkLeaf(model.QName{Module: sysMod, Name: "ipv4-address"}, strT, true)
	ip6 := mkLeaf(model.QName{Module: sysMod, Name: "ipv6-address"}, strT, true)
	addSchemaChild(cIP4, ip4)
	addSchemaChild(cIP6, ip6)
	choice.Children = []*model.SchemaNode{cIP4, cIP6}
	addSchemaChild(m.system, choice)
	m.system.ChildIndex[ip4.QName] = ip4
	m.system.ChildIndex[ip6.QName] = ip6

	// list interface
	m.iface = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "interface"}, Kind: model.SchemaList, Config: true,
		ChildIndex:  map[model.QName]*model.SchemaNode{},
		MaxElements: 64, OrderedBy: model.OrderedByUser,
	}
	m.name = mkLeaf(model.QName{Module: sysMod, Name: "name"}, strT, true)
	m.mtu = mkLeaf(model.QName{Module: sysMod, Name: "mtu"}, uint16T, true)
	addSchemaChild(m.iface, m.name)
	addSchemaChild(m.iface, m.mtu)
	addSchemaChild(m.iface, mkLeaf(model.QName{Module: sysMod, Name: "type"}, idrefT, true))
	addSchemaChild(m.iface, mkLeaf(model.QName{Module: sysMod, Name: "admin-state"}, enumT, true))
	addSchemaChild(m.iface, mkLeaf(model.QName{Module: sysMod, Name: "address"}, unionT, true))
	addSchemaChild(m.iface, mkLeaf(model.QName{Module: sysMod, Name: "count64"}, int64T, true))
	// leafref parent -> interface/name
	lr := &model.Type{
		Kind: model.TypeLeafRef, LeafRefPath: "/example-system:system/example-system:interface/example-system:name",
		LeafRefTarget: m.name, RequireInstance: true,
	}
	addSchemaChild(m.iface, mkLeaf(model.QName{Module: sysMod, Name: "parent"}, lr, true))
	m.iface.Keys = []model.QName{m.name.QName}

	// nested list inside interface
	m.nested = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "nested"}, Kind: model.SchemaList, Config: true,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	nid := mkLeaf(model.QName{Module: sysMod, Name: "id"}, uint8T, true)
	nlabel := mkLeaf(model.QName{Module: sysMod, Name: "label"}, strT, true)
	addSchemaChild(m.nested, nid)
	addSchemaChild(m.nested, nlabel)
	m.nested.Keys = []model.QName{nid.QName}
	addSchemaChild(m.iface, m.nested)

	// cross-module augment leaf
	m.desc = mkLeaf(model.QName{Module: augMod, Name: "description"}, strT, true)
	addSchemaChild(m.iface, m.desc)

	// state leaf
	m.status = mkLeaf(model.QName{Module: sysMod, Name: "status"}, strT, false)
	addSchemaChild(m.iface, m.status)

	addSchemaChild(m.system, m.iface)

	// config false container
	m.stats = mkContainer(model.QName{Module: sysMod, Name: "stats"}, false)
	addSchemaChild(m.stats, mkLeaf(model.QName{Module: sysMod, Name: "counter"}, uint32T, false))
	addSchemaChild(m.system, m.stats)

	m.opaque = &model.SchemaNode{QName: model.QName{Module: sysMod, Name: "opaque"}, Kind: model.SchemaAnyData, Config: true}
	addSchemaChild(m.system, m.opaque)

	// top-level rpc
	m.rpcIn = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "input"}, Kind: model.SchemaInput,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	rpcName := mkLeaf(model.QName{Module: sysMod, Name: "name"}, strT, true)
	rpcName.Mandatory = true
	addSchemaChild(m.rpcIn, rpcName)
	m.rpcOut = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "output"}, Kind: model.SchemaOutput,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	addSchemaChild(m.rpcOut, mkLeaf(model.QName{Module: sysMod, Name: "result"}, strT, true))
	m.reset = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "reset-interface"}, Kind: model.SchemaRPC,
		Children: []*model.SchemaNode{m.rpcIn, m.rpcOut},
	}
	m.rpcIn.Parent, m.rpcOut.Parent = m.reset, m.reset
	m.reset.ChildIndex = m.rpcIn.ChildIndex

	// notification
	m.notif = &model.SchemaNode{
		QName: model.QName{Module: sysMod, Name: "interface-state-change"}, Kind: model.SchemaNotification,
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	addSchemaChild(m.notif, mkLeaf(model.QName{Module: sysMod, Name: "name"}, strT, false))
	addSchemaChild(m.notif, mkLeaf(model.QName{Module: sysMod, Name: "admin-state"}, enumT, false))

	sysModule := &model.Module{Name: sysMod, Revision: "2026-12-25", Namespace: sysNS, Prefix: "exsys"}
	augModule := &model.Module{Name: augMod, Revision: "2026-12-25", Namespace: augNS, Prefix: "exaug"}
	baseQ := model.QName{Module: sysMod, Name: baseIID}
	ethQ := model.QName{Module: sysMod, Name: "ethernet"}
	loopQ := model.QName{Module: sysMod, Name: "loopback"}
	ids := []*model.Identity{
		{QName: baseQ},
		{QName: ethQ, Bases: []model.QName{baseQ}},
		{QName: loopQ, Bases: []model.QName{baseQ}},
	}
	schema := &model.Schema{
		Modules:       []*model.Module{sysModule, augModule},
		ModuleIndex:   map[string]*model.Module{sysMod: sysModule, augMod: augModule},
		Data:          []*model.SchemaNode{m.system},
		DataIndex:     map[model.QName]*model.SchemaNode{m.system.QName: m.system},
		RPCs:          []*model.SchemaNode{m.reset},
		RPCIndex:      map[model.QName]*model.SchemaNode{m.reset.QName: m.reset},
		Notifications: []*model.SchemaNode{m.notif},
		NotificationIndex: map[model.QName]*model.SchemaNode{
			m.notif.QName: m.notif,
		},
		Identities:    ids,
		IdentityIndex: map[model.QName]*model.Identity{baseQ: ids[0], ethQ: ids[1], loopQ: ids[2]},
	}
	m.schema = schema
	m.codec = New(schema)

	_ = sc
	_ = uint8T
	return m
}

func setDef(n *model.Node, def *model.SchemaNode) *model.Node {
	n.Def = def
	return n
}

func makeEntry(f *richFixture, name string, mtu uint64, typ string, int64v int64, addr model.Value) *model.Node {
	e := model.NewListEntry(f.iface.QName)
	e.Def = f.iface
	add := func(def *model.SchemaNode, val model.Value) {
		l := model.NewLeaf(def.QName, val)
		l.Def = def
		e.Children[def.QName] = l
	}
	add(f.name, model.StringValue(name))
	add(f.mtu, model.UintValue(mtu))
	typeDef := f.iface.Child(model.QName{Module: sysMod, Name: "type"})
	add(typeDef, model.IdentityRefValue(sysMod, typ))
	adminDef := f.iface.Child(model.QName{Module: sysMod, Name: "admin-state"})
	add(adminDef, model.EnumValue("up"))
	addrDef := f.iface.Child(model.QName{Module: sysMod, Name: "address"})
	add(addrDef, addr)
	c64Def := f.iface.Child(model.QName{Module: sysMod, Name: "count64"})
	add(c64Def, model.Int64Value(int64v))
	parentDef := f.iface.Child(model.QName{Module: sysMod, Name: "parent"})
	add(parentDef, model.StringValue("eth0"))
	if name == "eth0" {
		nested := model.NewList(f.nested.QName)
		nested.Def = f.nested
		for i, label := range []string{"a", "b"} {
			ne := model.NewListEntry(f.nested.QName)
			ne.Def = f.nested
			idDef := f.nested.Child(model.QName{Module: sysMod, Name: "id"})
			idLeaf := model.NewLeaf(idDef.QName, model.UintValue(uint64(i+1)))
			idLeaf.Def = idDef
			ne.Children[idDef.QName] = idLeaf
			labelDef := f.nested.Child(model.QName{Module: sysMod, Name: "label"})
			lbLeaf := model.NewLeaf(labelDef.QName, model.StringValue(label))
			lbLeaf.Def = labelDef
			ne.Children[labelDef.QName] = lbLeaf
			nested.Entries = append(nested.Entries, ne)
		}
		e.Children[f.nested.QName] = nested
		desc := model.NewLeaf(f.desc.QName, model.StringValue("uplink"))
		desc.Def = f.desc
		e.Children[f.desc.QName] = desc
	}
	if name == "eth1" {
		status := model.NewLeaf(f.status.QName, model.StringValue("up"))
		status.Def = f.status
		e.Children[f.status.QName] = status
	}
	return e
}

func makeRichTree(f *richFixture, nIfaces int, includeState bool) *model.Tree {
	tr := model.NewTree()
	sys := model.NewContainer(f.system.QName)
	sys.Def = f.system
	add := func(def *model.SchemaNode, val model.Value) {
		l := model.NewLeaf(def.QName, val)
		l.Def = def
		sys.Children[def.QName] = l
	}
	add(f.hostname, model.StringValue("router-1"))
	degradedDef := f.system.Child(model.QName{Module: sysMod, Name: "degraded"})
	add(degradedDef, model.EmptyValue())
	ratioDef := f.system.Child(model.QName{Module: sysMod, Name: "ratio"})
	add(ratioDef, model.DecimalValue("12.50"))
	add(f.endpoint, model.InstanceIDValue("/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu"))
	dns := model.NewLeafList(f.dns.QName, model.StringValue("192.0.2.1"), model.StringValue("192.0.2.2"))
	dns.Def = f.dns
	sys.Children[f.dns.QName] = dns
	add(f.typ, model.IdentityRefValue(sysMod, "ethernet"))
	add(f.system.Child(model.QName{Module: sysMod, Name: "count32"}), model.UintValue(4294967295))
	add(f.system.Child(model.QName{Module: sysMod, Name: "count64"}), model.Int64Value(-9223372036854775808))
	add(f.system.Child(model.QName{Module: sysMod, Name: "big"}), model.Uint64Value(18446744073709551615))
	add(f.system.Child(model.QName{Module: sysMod, Name: "enabled"}), model.BoolValue(true))
	add(f.system.Child(model.QName{Module: sysMod, Name: "payload"}), model.BinaryValue([]byte("hello")))
	add(f.system.Child(model.QName{Module: sysMod, Name: "caps"}), model.BitsValue("autoneg", "jumbo"))
	add(f.system.Child(model.QName{Module: sysMod, Name: "admin-state"}), model.EnumValue("up"))
	add(f.system.Child(model.QName{Module: sysMod, Name: "address"}), model.UintValue(1234))
	add(f.system.Child(model.QName{Module: sysMod, Name: "ipv4-address"}), model.StringValue("192.0.2.10"))

	ifaceList := model.NewList(f.iface.QName)
	ifaceList.Def = f.iface
	for i := 0; i < nIfaces; i++ {
		name := "eth" + string(rune('0'+i))
		if i >= 10 {
			name = "eth" + itoa(i)
		}
		addr := model.StringValue("abc")
		if i%2 == 0 {
			addr = model.UintValue(uint64(1234 + i))
		}
		ifaceList.Entries = append(ifaceList.Entries, makeEntry(f, name, uint64(1500+i), "ethernet", int64(-5*i), addr))
	}
	sys.Children[f.iface.QName] = ifaceList

	if includeState {
		stats := model.NewContainer(f.stats.QName)
		stats.Def = f.stats
		counterDef := f.stats.Child(model.QName{Module: sysMod, Name: "counter"})
		c := model.NewLeaf(counterDef.QName, model.UintValue(42))
		c.Def = counterDef
		stats.Children[counterDef.QName] = c
		sys.Children[f.stats.QName] = stats
	}
	tr.Root.Children[f.system.QName] = sys
	return tr
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func nodesEqual(a, b *model.Node, path string) error {
	if (a == nil) != (b == nil) {
		return &mismatchErr{path, "nil mismatch"}
	}
	if a == nil {
		return nil
	}
	if a.Kind != b.Kind || a.QName != b.QName || a.Def != b.Def {
		return &mismatchErr{path, "kind/qname/def mismatch: " + a.Kind.String() + " " + a.QName.String() + " vs " + b.Kind.String() + " " + b.QName.String()}
	}
	if a.Kind == model.NodeLeaf {
		if a.Value != b.Value {
			return &mismatchErr{path, "value " + a.Value.String() + "/" + a.Value.Kind.String() + " vs " + b.Value.String() + "/" + b.Value.Kind.String()}
		}
	}
	if len(a.Values) != len(b.Values) {
		return &mismatchErr{path, "values length"}
	}
	for i := range a.Values {
		if a.Values[i] != b.Values[i] {
			return &mismatchErr{path, "value[" + itoa(i) + "] mismatch"}
		}
	}
	if len(a.Entries) != len(b.Entries) {
		return &mismatchErr{path, "entries length"}
	}
	for i := range a.Entries {
		if err := nodesEqual(a.Entries[i], b.Entries[i], path+"/entry"+itoa(i)); err != nil {
			return err
		}
	}
	if len(a.Children) != len(b.Children) {
		return &mismatchErr{path, "children length " + itoa(len(a.Children)) + " vs " + itoa(len(b.Children))}
	}
	for q, c := range a.Children {
		if err := nodesEqual(c, b.Children[q], path+"/"+q.String()); err != nil {
			return err
		}
	}
	if !bytes.Equal(a.Raw, b.Raw) || (len(a.Raw) > 0 && a.RawFormat != b.RawFormat) {
		return &mismatchErr{path, "raw mismatch"}
	}
	return nil
}

type mismatchErr struct {
	path, msg string
}

func (e *mismatchErr) Error() string { return e.path + ": " + e.msg }

func treesEqual(a, b *model.Tree) error {
	return nodesEqual(a.Root, b.Root, "")
}

func TestRoundTripRichTreeJSON(t *testing.T) {
	f := richSchemaFixture()
	tr := makeRichTree(f, 2, true)
	buf, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeTree JSON: %v", err)
	}
	s := string(buf)
	for _, want := range []string{
		`"example-system:system"`,
		`"hostname":"router-1"`,
		`"degraded":[null]`,
		`"ratio":"12.50"`,
		`"count32":4294967295`,
		`"count64":"-9223372036854775808"`,
		`"big":"18446744073709551615"`,
		`"enabled":true`,
		`"system-type":"example-system:ethernet"`,
		`"dns-server":["192.0.2.1","192.0.2.2"]`,
		`"interface":[`,
		`"example-augment:description":"uplink"`,
		`"nested":[`,
		`"address":"abc"`,
		`"address":1234`,
		`"parent":"eth0"`,
		`"stats":{`,
		`"counter":42`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("JSON missing %s\n%s", want, s)
		}
	}
	back, err := f.codec.DecodeTree(buf, model.EncodingJSON, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree JSON: %v", err)
	}
	if err := treesEqual(tr, back); err != nil {
		t.Fatalf("JSON roundtrip mismatch: %v", err)
	}
}

func TestRoundTripRichTreeXML(t *testing.T) {
	f := richSchemaFixture()
	tr := makeRichTree(f, 2, true)
	buf, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeTree XML: %v", err)
	}
	s := string(buf)
	for _, want := range []string{
		`<system xmlns="urn:example:yang:example-system">`,
		`<hostname>router-1</hostname>`,
		`<degraded/>`,
		`<ratio>12.50</ratio>`,
		`<count64>-9223372036854775808</count64>`,
		`<big>18446744073709551615</big>`,
		`<enabled>true</enabled>`,
		`<system-type xmlns:exsys="urn:example:yang:example-system">exsys:ethernet</system-type>`,
		`<description xmlns="urn:example:yang:example-augment">uplink</description>`,
		`<dns-server>192.0.2.1</dns-server>`,
		`<dns-server>192.0.2.2</dns-server>`,
		`<nested>`,
		`<address>1234</address>`,
		`<address>abc</address>`,
		`<stats>`,
		`<counter>42</counter>`,
		`xmlns:exsys="urn:example:yang:example-system">/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu</endpoint>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("XML missing %s\n%s", want, s)
		}
	}
	// XML DecodeTree requires Wrapper=false for a single top-level node per contract.
	back, err := f.codec.DecodeTree(buf, model.EncodingXML, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree XML: %v", err)
	}
	if err := treesEqual(tr, back); err != nil {
		t.Fatalf("XML roundtrip mismatch: %v", err)
	}
}

func TestXMLEnvelopeAndNamespaces(t *testing.T) {
	f := richSchemaFixture()
	doc := `<data xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <system xmlns="urn:example:yang:example-system">
    <hostname>r1</hostname>
    <system-type xmlns:foo="urn:example:yang:example-system">foo:loopback</system-type>
    <interface>
      <name>eth0</name>
      <type xmlns:bar="urn:example:yang:example-system">bar:ethernet</type>
      <description xmlns="urn:example:yang:example-augment">x</description>
      <status>up</status>
    </interface>
  </system>
</data>`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{Wrapper: true})
	if err != nil {
		t.Fatalf("DecodeTree wrapper: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	if sys == nil || sys.Def != f.system {
		t.Fatal("system node missing or wrong Def")
	}
	if got := sys.Child(f.typ.QName); got == nil || got.Value != model.IdentityRefValue(sysMod, "loopback") {
		t.Fatalf("system-type = %+v", got)
	}
	iface := sys.Child(f.iface.QName)
	if iface == nil || len(iface.Entries) != 1 {
		t.Fatal("interface list missing")
	}
	e := iface.Entries[0]
	if e.Def != f.iface || e.Child(f.name.QName).Value != model.StringValue("eth0") {
		t.Fatalf("entry = %+v", e)
	}
	if e.Child(f.desc.QName) == nil || e.Child(f.desc.QName).Def != f.desc {
		t.Fatal("augment description missing or wrong Def")
	}
	if e.Child(f.status.QName) == nil || e.Child(f.status.QName).Def.Config {
		t.Fatal("status state leaf wrong")
	}
	// Default namespace identityref: unprefixed value in element's default namespace.
	doc2 := `<system xmlns="urn:example:yang:example-system"><system-type>ethernet</system-type></system>`
	tr2, err := f.codec.DecodeTree([]byte(doc2), model.EncodingXML, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("Decode default-ns identityref: %v", err)
	}
	got := tr2.Root.Child(f.system.QName).Child(f.typ.QName)
	if got == nil || got.Value != model.IdentityRefValue(sysMod, "ethernet") {
		t.Fatalf("default-ns identityref = %+v", got)
	}
}

func TestXMLInstanceIdentifierAndPrefixes(t *testing.T) {
	f := richSchemaFixture()
	// Rewrite encode/decode with non-module prefix.
	doc := `<endpoint xmlns="urn:example:yang:example-system" xmlns:x="urn:example:yang:example-system">/x:system/x:interface[x:name='eth0']/x:mtu</endpoint>`
	node, err := f.codec.DecodeNode([]byte(doc), model.EncodingXML, f.endpoint, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode instance-id: %v", err)
	}
	want := model.InstanceIDValue("/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu")
	if node.Value != want {
		t.Fatalf("instance-id = %v, want %v", node.Value, want)
	}
	// Prefix-looking text inside a string key predicate is data, not a QName.
	docQ := `<endpoint xmlns="urn:example:yang:example-system" xmlns:x="urn:example:yang:example-system">/x:system/x:interface[x:name='exsys:keep']/x:mtu</endpoint>`
	nodeQ, err := f.codec.DecodeNode([]byte(docQ), model.EncodingXML, f.endpoint, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode quoted colon: %v", err)
	}
	wantQ := model.InstanceIDValue("/example-system:system/example-system:interface[example-system:name='exsys:keep']/example-system:mtu")
	if nodeQ.Value != wantQ {
		t.Fatalf("quoted colon instance-id = %v, want %v", nodeQ.Value, wantQ)
	}
	// Encode rewrites module names to XML prefixes and declares them.
	enc, err := f.codec.EncodeNode(modelSetDef(model.NewLeaf(f.endpoint.QName, want), f.endpoint), model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode instance-id: %v", err)
	}
	if !strings.Contains(string(enc), `xmlns:exsys="urn:example:yang:example-system">/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu</endpoint>`) {
		t.Fatalf("encoded instance-id = %s", enc)
	}
	// Leaf-list predicate whose value type is identityref: quoted prefix is resolved.
	docLL := `<endpoint xmlns="urn:example:yang:example-system" xmlns:x="urn:example:yang:example-system">/x:system/x:kinds[.='x:ethernet']</endpoint>`
	nodeLL, err := f.codec.DecodeNode([]byte(docLL), model.EncodingXML, f.endpoint, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode identityref leaf-list predicate: %v", err)
	}
	wantLL := model.InstanceIDValue("/example-system:system/example-system:kinds[.='example-system:ethernet']")
	if nodeLL.Value != wantLL {
		t.Fatalf("identityref leaf-list instance-id = %v, want %v", nodeLL.Value, wantLL)
	}
	encLL, err := f.codec.EncodeNode(modelSetDef(model.NewLeaf(f.endpoint.QName, wantLL), f.endpoint), model.EncodingXML, api.EncodeOptions{})
	if err != nil || !strings.Contains(string(encLL), `>/exsys:system/exsys:kinds[.='exsys:ethernet']</endpoint>`) {
		t.Fatalf("encoded identityref leaf-list instance-id = %s, %v", encLL, err)
	}
	// Double quotes and positional predicates decode to canonical single-quote/pos form.
	docDQ := `<endpoint xmlns="urn:example:yang:example-system" xmlns:x="urn:example:yang:example-system">/x:system/x:interface[x:name="eth0"]/x:mtu</endpoint>`
	nodeDQ, err := f.codec.DecodeNode([]byte(docDQ), model.EncodingXML, f.endpoint, api.DecodeOptions{})
	if err != nil || nodeDQ.Value != want {
		t.Fatalf("double-quote instance-id = %v, %v", nodeDQ, err)
	}
	docPos := `<endpoint xmlns="urn:example:yang:example-system" xmlns:x="urn:example:yang:example-system">/x:system/x:dns-server[2]</endpoint>`
	nodePos, err := f.codec.DecodeNode([]byte(docPos), model.EncodingXML, f.endpoint, api.DecodeOptions{})
	if err != nil || nodePos.Value != model.InstanceIDValue("/example-system:system/example-system:dns-server[2]") {
		t.Fatalf("positional instance-id = %v, %v", nodePos, err)
	}

	// Unbound prefix -> unknown-namespace with path.
	bad := `<system xmlns="urn:example:yang:example-system"><endpoint>/nope:system</endpoint></system>`
	_, derr := f.codec.DecodeTree([]byte(bad), model.EncodingXML, api.DecodeOptions{})
	if derr == nil || !model.HasTag(derr, model.TagUnknownNamespace) {
		t.Fatalf("unbound prefix error = %v, want unknown-namespace", derr)
	}
	if me := model.AsError(derr); me.Path != "/example-system:system/example-system:endpoint" {
		t.Fatalf("unbound prefix path = %q", me.Path)
	}
}

func modelSetDef(n *model.Node, def *model.SchemaNode) *model.Node {
	n.Def = def
	return n
}

func TestJSONUnionAndRFC7951Categories(t *testing.T) {
	f := richSchemaFixture()
	// union uint16|string: JSON number selects uint16, JSON string selects string even if numeric-looking.
	doc := `{"example-system:system":{"address":123,"interface":[{"name":"e0","address":"1234","count64":"-7"}]}}`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingJSON, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree union: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	if v := sys.Child(f.system.Child(model.QName{Module: sysMod, Name: "address"}).QName).Value; v.Kind != model.KindUint || v.Str != "123" {
		t.Fatalf("number union = %+v", v)
	}
	e := sys.Child(f.iface.QName).Entries[0]
	addrDef := f.iface.Child(model.QName{Module: sysMod, Name: "address"})
	if v := e.Child(addrDef.QName).Value; v.Kind != model.KindString || v.Str != "1234" {
		t.Fatalf("string union = %+v", v)
	}
	c64Def := f.iface.Child(model.QName{Module: sysMod, Name: "count64"})
	if v := e.Child(c64Def.QName).Value; v.Kind != model.KindInt64 || v.Str != "-7" {
		t.Fatalf("int64 union = %+v", v)
	}
	// XML lexical union order: numeric-looking text selects uint16.
	xmlDoc := `<system xmlns="urn:example:yang:example-system"><address>1234</address></system>`
	xtr, err := f.codec.DecodeTree([]byte(xmlDoc), model.EncodingXML, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("XML union: %v", err)
	}
	xv := xtr.Root.Child(f.system.QName).Child(f.system.Child(model.QName{Module: sysMod, Name: "address"}).QName).Value
	if xv.Kind != model.KindUint || xv.Str != "1234" {
		t.Fatalf("XML union = %+v", xv)
	}
	// int64/decimal must be JSON strings (RFC 7951 §6.1).
	for _, doc := range []string{
		`{"example-system:system":{"count64":123}}`,
		`{"example-system:system":{"big":123}}`,
		`{"example-system:system":{"ratio":12.5}}`,
	} {
		_, derr := f.codec.DecodeTree([]byte(doc), model.EncodingJSON, api.DecodeOptions{})
		if derr == nil || !model.HasTag(derr, model.TagInvalidValue) {
			t.Fatalf("JSON number for 64/decimal: %v, want invalid-value", derr)
		}
		if me := model.AsError(derr); !strings.HasPrefix(me.Path, "/example-system:system/example-system:") {
			t.Fatalf("path = %q", me.Path)
		}
	}
	// JSON number lexical strictness is delegated to value.ParseJSON.
	for _, bad := range []string{
		`{"example-system:system":{"count32":+5}}`,
		`{"example-system:system":{"count32":007}}`,
		`{"example-system:system":{"count32":1e2}}`,
	} {
		if _, derr := f.codec.DecodeTree([]byte(bad), model.EncodingJSON, api.DecodeOptions{}); derr == nil || !model.HasTag(derr, model.TagInvalidValue) {
			t.Fatalf("bad number %s error = %v, want invalid-value", bad, derr)
		}
	}
	// Empty is [null]; bare null rejected.
	if _, derr := f.codec.DecodeTree([]byte(`{"example-system:system":{"degraded":null}}`), model.EncodingJSON, api.DecodeOptions{}); derr == nil || !model.HasTag(derr, model.TagInvalidValue) {
		t.Fatalf("bare null error = %v", derr)
	}
	etr, err := f.codec.DecodeTree([]byte(`{"example-system:system":{"degraded":[null]}}`), model.EncodingJSON, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("empty [null]: %v", err)
	}
	degDef := f.system.Child(model.QName{Module: sysMod, Name: "degraded"})
	if v := etr.Root.Child(f.system.QName).Child(degDef.QName).Value; v != model.EmptyValue() {
		t.Fatalf("empty value = %+v", v)
	}
}

func TestXMLEditAttrsAndLeafListValueOps(t *testing.T) {
	f := richSchemaFixture()
	doc := `<config xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <system xmlns="urn:example:yang:example-system">
    <hostname xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0" nc:operation="replace">h</hostname>
    <dns-server xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0" nc:operation="delete">192.0.2.1</dns-server>
    <dns-server xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.1" nc:operation="create">192.0.2.9</dns-server>
    <interface xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.1" nc:operation="create"><name>eth0</name></interface>
  </system>
</config>`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{Wrapper: true, EditAttrs: true})
	if err != nil {
		t.Fatalf("DecodeTree edit: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	h := sys.Child(f.hostname.QName)
	if h == nil || h.Op != model.OpReplace {
		t.Fatalf("hostname op = %+v", h)
	}
	dns := sys.Child(f.dns.QName)
	if dns == nil || len(dns.Values) != 2 || len(dns.ValueOps) != 2 {
		t.Fatalf("dns = %+v", dns)
	}
	if dns.Values[0] != model.StringValue("192.0.2.1") || dns.Values[1] != model.StringValue("192.0.2.9") {
		t.Fatalf("dns values = %+v", dns.Values)
	}
	if dns.ValueOps[0] != model.OpDelete || dns.ValueOps[1] != model.OpCreate || dns.Op != model.OpNone {
		t.Fatalf("dns ops = %+v node op=%v", dns.ValueOps, dns.Op)
	}
	iface := sys.Child(f.iface.QName)
	if iface == nil || len(iface.Entries) != 1 || iface.Entries[0].Op != model.OpCreate {
		t.Fatalf("iface entry op = %+v", iface)
	}
	if iface.Entries[0].Child(f.name.QName).Op != model.OpNone {
		t.Fatal("child name inherited wrong explicit op")
	}
	// Encoding writes Node.Op and per-value ValueOps.
	enc, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeTree edit: %v", err)
	}
	es := string(enc)
	for _, want := range []string{
		`nc:operation="replace"`,
		`nc:operation="delete">192.0.2.1<`,
		`nc:operation="create">192.0.2.9<`,
		`nc:operation="create"><name>eth0</name>`,
	} {
		if !strings.Contains(es, want) {
			t.Errorf("encoded edit XML missing %s\n%s", want, es)
		}
	}
	// Roundtrip edit payload preserves Ops and ValueOps.
	tr2, err := f.codec.DecodeTree(enc, model.EncodingXML, api.DecodeOptions{EditAttrs: true})
	if err != nil {
		t.Fatalf("DecodeTree encoded edit: %v", err)
	}
	sys2 := tr2.Root.Child(f.system.QName)
	if sys2.Child(f.hostname.QName).Op != model.OpReplace {
		t.Fatal("encoded edit lost hostname Op")
	}
	dns2 := sys2.Child(f.dns.QName)
	if !reflect.DeepEqual(dns2.ValueOps, []model.EditOp{model.OpDelete, model.OpCreate}) {
		t.Fatalf("encoded edit dns ValueOps = %v", dns2.ValueOps)
	}
	if sys2.Child(f.iface.QName).Entries[0].Op != model.OpCreate {
		t.Fatal("encoded edit lost entry Op")
	}

	// EditAttrs=false: nc:operation is an unknown attribute, not silently ignored.
	_, derr := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{Wrapper: true})
	if derr == nil || !model.HasTag(derr, model.TagUnknownAttribute) {
		t.Fatalf("EditAttrs=false error = %v, want unknown-attribute", derr)
	}
	// invalid operation value -> bad-attribute.
	badOp := `<config xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><system xmlns="urn:example:yang:example-system"><hostname xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0" nc:operation="bogus">h</hostname></system></config>`
	_, berr := f.codec.DecodeTree([]byte(badOp), model.EncodingXML, api.DecodeOptions{Wrapper: true, EditAttrs: true})
	if berr == nil || !model.HasTag(berr, model.TagBadAttribute) {
		t.Fatalf("invalid op error = %v, want bad-attribute", berr)
	}
	unknownAttr := `<system xmlns="urn:example:yang:example-system" bogus="1"/>`
	if _, err := f.codec.DecodeTree([]byte(unknownAttr), model.EncodingXML, api.DecodeOptions{}); err == nil || !model.HasTag(err, model.TagUnknownAttribute) {
		t.Fatalf("unknown attr error = %v, want unknown-attribute", err)
	}
}

func TestXMLAndJSONErrors(t *testing.T) {
	f := richSchemaFixture()
	cases := []struct {
		name string
		data string
		enc  model.Encoding
		opts api.DecodeOptions
		tag  model.ErrorTag
		path string
	}{
		{
			name: "xml unknown namespace",
			data: `<system xmlns="urn:nope"/>`,
			enc:  model.EncodingXML,
			tag:  model.TagUnknownNamespace,
		},
		{
			name: "xml unknown element",
			data: `<system xmlns="urn:example:yang:example-system"><nope/></system>`,
			enc:  model.EncodingXML,
			tag:  model.TagUnknownElement,
			path: "/example-system:system/example-system:nope",
		},
		{
			name: "xml duplicate leaf",
			data: `<system xmlns="urn:example:yang:example-system"><hostname>a</hostname><hostname>b</hostname></system>`,
			enc:  model.EncodingXML,
			tag:  model.TagBadElement,
		},
		{
			name: "xml leaf child",
			data: `<system xmlns="urn:example:yang:example-system"><hostname><x/></hostname></system>`,
			enc:  model.EncodingXML,
			tag:  model.TagBadElement,
		},
		{
			name: "xml strict whitespace",
			data: `<system xmlns="urn:example:yang:example-system"><interface><name>eth0</name><mtu> 1500 </mtu></interface></system>`,
			enc:  model.EncodingXML,
			tag:  model.TagInvalidValue,
			path: "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu",
		},
		{
			name: "xml malformed",
			data: `<system xmlns="urn:example:yang:example-system"><hostname>a</system>`,
			enc:  model.EncodingXML,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "xml dtd",
			data: `<!DOCTYPE foo [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><system xmlns="urn:example:yang:example-system"/>`,
			enc:  model.EncodingXML,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "xml wrapper mismatch",
			data: `<system xmlns="urn:example:yang:example-system"><hostname>a</hostname></system><system xmlns="urn:example:yang:example-system"/>`,
			enc:  model.EncodingXML,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "json top-level unqualified",
			data: `{"system":{"hostname":"a"}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "json unknown module",
			data: `{"nope:system":{}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagUnknownNamespace,
		},
		{
			name: "json unknown field",
			data: `{"example-system:system":{"nope":"x"}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagUnknownElement,
			path: "/example-system:system/example-system:nope",
		},
		{
			name: "json duplicate field",
			data: `{"example-system:system":{"hostname":"a","hostname":"b"}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "json malformed",
			data: `{"example-system:system":`,
			enc:  model.EncodingJSON,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "json trailing comma",
			data: `{"example-system:system":{"hostname":"a",}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagMalformedMessage,
		},
		{
			name: "json list shape",
			data: `{"example-system:system":{"interface":{"name":"x"}}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagBadElement,
		},
		{
			name: "json type error path",
			data: `{"example-system:system":{"interface":[{"name":"eth0","mtu":70000}]}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagInvalidValue,
			path: "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu",
		},
		{
			name: "json wrong augment module qualification",
			data: `{"example-system:system":{"interface":[{"name":"eth0","example-system:description":"x"}]}}`,
			enc:  model.EncodingJSON,
			tag:  model.TagUnknownNamespace,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.codec.DecodeTree([]byte(tc.data), tc.enc, tc.opts)
			if err == nil {
				t.Fatalf("expected error %s", tc.tag)
			}
			me := model.AsError(err)
			if me.Tag != tc.tag {
				t.Fatalf("tag = %s (%v), want %s", me.Tag, err, tc.tag)
			}
			if tc.path != "" && me.Path != tc.path {
				t.Fatalf("path = %q, want %q (%v)", me.Path, tc.path, err)
			}
		})
	}
}

func TestAnydataSameEncodingRoundTrip(t *testing.T) {
	f := richSchemaFixture()
	xmlIn := `<opaque xmlns="urn:example:yang:example-system"><x xmlns="urn:other">hi</x></opaque>`
	n, err := f.codec.DecodeNode([]byte(xmlIn), model.EncodingXML, f.opaque, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode anydata XML: %v", err)
	}
	if n.Kind != model.NodeAnyData || n.RawFormat != model.EncodingXML || string(n.Raw) != `<x xmlns="urn:other">hi</x>` {
		t.Fatalf("anydata node = %+v raw=%q", n, n.Raw)
	}
	out, err := f.codec.EncodeNode(n, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode anydata XML: %v", err)
	}
	if string(out) != xmlIn {
		t.Fatalf("anydata XML roundtrip = %s, want %s", out, xmlIn)
	}
	if _, err := f.codec.EncodeNode(n, model.EncodingJSON, api.EncodeOptions{}); err == nil || !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("cross encode error = %v, want operation-not-supported", err)
	}
	jsonIn := `{"example-system:opaque":{"a":[1,2],"b":"x"}}`
	nj, err := f.codec.DecodeNode([]byte(jsonIn), model.EncodingJSON, f.opaque, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode anydata JSON: %v", err)
	}
	if nj.RawFormat != model.EncodingJSON || string(nj.Raw) != `{"a":[1,2],"b":"x"}` {
		t.Fatalf("anydata JSON raw = %q", nj.Raw)
	}
	outj, err := f.codec.EncodeNode(nj, model.EncodingJSON, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode anydata JSON: %v", err)
	}
	if string(outj) != jsonIn {
		t.Fatalf("anydata JSON roundtrip = %s", outj)
	}
	if _, err := f.codec.EncodeNode(nj, model.EncodingXML, api.EncodeOptions{}); err == nil || !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("cross encode XML error = %v, want operation-not-supported", err)
	}
}

func TestRPCInputOutputAndNotification(t *testing.T) {
	f := richSchemaFixture()
	// NETCONF-style: DecodeNode with RPC def, root is operation element.
	inXML := `<reset-interface xmlns="urn:example:yang:example-system"><name>eth0</name></reset-interface>`
	inNode, err := f.codec.DecodeNode([]byte(inXML), model.EncodingXML, f.reset, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode RPC XML: %v", err)
	}
	if inNode.Def != f.rpcIn || inNode.QName != f.rpcIn.QName || inNode.Kind != model.NodeContainer {
		t.Fatalf("RPC input node = %+v", inNode)
	}
	nameDef := f.rpcIn.Child(model.QName{Module: sysMod, Name: "name"})
	if inNode.Child(nameDef.QName) == nil || inNode.Child(nameDef.QName).Value != model.StringValue("eth0") {
		t.Fatalf("RPC input children = %+v", inNode.Children)
	}
	// Missing mandatory parameter -> missing-element with path.
	_, merr := f.codec.DecodeNode([]byte(`<reset-interface xmlns="urn:example:yang:example-system"/>`), model.EncodingXML, f.reset, api.DecodeOptions{})
	if merr == nil || !model.HasTag(merr, model.TagMissingElement) {
		t.Fatalf("missing param error = %v, want missing-element", merr)
	}
	if me := model.AsError(merr); me.Path != "/example-system:reset-interface/example-system:name" {
		t.Fatalf("missing param path = %q", me.Path)
	}
	// RESTCONF Input def with XML wrapper root <input>.
	inXML2 := `<input xmlns="urn:example:yang:example-system"><name>eth1</name></input>`
	inNode2, err := f.codec.DecodeNode([]byte(inXML2), model.EncodingXML, f.rpcIn, api.DecodeOptions{})
	if err != nil || inNode2.Def != f.rpcIn || inNode2.Child(nameDef.QName).Value != model.StringValue("eth1") {
		t.Fatalf("DecodeNode input XML = %+v, %v", inNode2, err)
	}
	jsonIn := `{"example-system:input":{"name":"eth2"}}`
	inNodeJ, err := f.codec.DecodeNode([]byte(jsonIn), model.EncodingJSON, f.rpcIn, api.DecodeOptions{})
	if err != nil || inNodeJ.Def != f.rpcIn || inNodeJ.Child(nameDef.QName).Value != model.StringValue("eth2") {
		t.Fatalf("DecodeNode input JSON = %+v, %v", inNodeJ, err)
	}
	// RPC def with JSON root operation key works too.
	inNodeJR, err := f.codec.DecodeNode([]byte(`{"example-system:reset-interface":{"name":"eth3"}}`), model.EncodingJSON, f.reset, api.DecodeOptions{})
	if err != nil || inNodeJR.Def != f.rpcIn || inNodeJR.Child(nameDef.QName).Value != model.StringValue("eth3") {
		t.Fatalf("DecodeNode RPC JSON = %+v, %v", inNodeJR, err)
	}

	// Output encoding forms.
	outNode := model.NewContainer(f.rpcOut.QName)
	outNode.Def = f.rpcOut
	resDef := f.rpcOut.Child(model.QName{Module: sysMod, Name: "result"})
	resLeaf := model.NewLeaf(resDef.QName, model.StringValue("ok"))
	resLeaf.Def = resDef
	outNode.Children[resDef.QName] = resLeaf
	xmlBare, err := f.codec.EncodeNode(outNode, model.EncodingXML, api.EncodeOptions{NoWrapper: true})
	if err != nil {
		t.Fatalf("EncodeNode output bare: %v", err)
	}
	if string(xmlBare) != `<result xmlns="urn:example:yang:example-system">ok</result>` {
		t.Fatalf("XML NoWrapper output = %s", xmlBare)
	}
	xmlWrapped, err := f.codec.EncodeNode(outNode, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode output wrapped: %v", err)
	}
	if string(xmlWrapped) != `<output xmlns="urn:example:yang:example-system"><result>ok</result></output>` {
		t.Fatalf("XML wrapped output = %s", xmlWrapped)
	}
	jsonWrapped, err := f.codec.EncodeNode(outNode, model.EncodingJSON, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode output JSON: %v", err)
	}
	if string(jsonWrapped) != `{"example-system:output":{"result":"ok"}}` {
		t.Fatalf("JSON wrapped output = %s", jsonWrapped)
	}
	jsonBare, err := f.codec.EncodeNode(outNode, model.EncodingJSON, api.EncodeOptions{NoWrapper: true})
	if err != nil {
		t.Fatalf("EncodeNode output JSON bare: %v", err)
	}
	if string(jsonBare) != `{"result":"ok"}` {
		t.Fatalf("JSON bare output = %s", jsonBare)
	}

	// Notification encode/decode.
	notif := model.NewContainer(f.notif.QName)
	notif.Def = f.notif
	nnDef := f.notif.Child(model.QName{Module: sysMod, Name: "name"})
	nn := model.NewLeaf(nnDef.QName, model.StringValue("eth0"))
	nn.Def = nnDef
	notif.Children[nnDef.QName] = nn
	nx, err := f.codec.EncodeNode(notif, model.EncodingXML, api.EncodeOptions{})
	if err != nil || string(nx) != `<interface-state-change xmlns="urn:example:yang:example-system"><name>eth0</name></interface-state-change>` {
		t.Fatalf("notification XML = %s, %v", nx, err)
	}
	nxm, err := f.codec.DecodeNode(nx, model.EncodingXML, f.notif, api.DecodeOptions{})
	if err != nil || nxm.Def != f.notif || nxm.Child(nnDef.QName).Value != model.StringValue("eth0") {
		t.Fatalf("notification XML decode = %+v, %v", nxm, err)
	}
	nj, err := f.codec.EncodeNode(notif, model.EncodingJSON, api.EncodeOptions{})
	if err != nil || string(nj) != `{"example-system:interface-state-change":{"name":"eth0"}}` {
		t.Fatalf("notification JSON = %s, %v", nj, err)
	}
	njm, err := f.codec.DecodeNode(nj, model.EncodingJSON, f.notif, api.DecodeOptions{})
	if err != nil || njm.Def != f.notif || njm.Child(nnDef.QName).Value != model.StringValue("eth0") {
		t.Fatalf("notification JSON decode = %+v, %v", njm, err)
	}
}

func TestListAndLeafListRootEncoding(t *testing.T) {
	f := richSchemaFixture()
	tr := makeRichTree(f, 2, false)
	list := tr.Root.Child(f.system.QName).Child(f.iface.QName)
	if len(list.Entries) != 2 {
		t.Fatal("fixture entries")
	}
	// JSON single list entry resource: array of one object.
	oneList := model.NewList(f.iface.QName)
	oneList.Def = f.iface
	oneList.Entries = list.Entries[:1]
	jb, err := f.codec.EncodeNode(oneList, model.EncodingJSON, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode list JSON: %v", err)
	}
	if !strings.HasPrefix(string(jb), `{"example-system:interface":[{`) {
		t.Fatalf("JSON list root = %s", jb)
	}
	dn, err := f.codec.DecodeNode(jb, model.EncodingJSON, f.iface, api.DecodeOptions{})
	if err != nil || dn.Kind != model.NodeList || len(dn.Entries) != 1 {
		t.Fatalf("DecodeNode list JSON = %+v, %v", dn, err)
	}
	if err := nodesEqual(oneList, dn, "list"); err != nil {
		t.Fatalf("list JSON roundtrip: %v", err)
	}
	// XML single list entry: one <interface> root.
	xb, err := f.codec.EncodeNode(oneList, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode list XML: %v", err)
	}
	if !strings.HasPrefix(string(xb), `<interface xmlns="urn:example:yang:example-system">`) {
		t.Fatalf("XML list root = %s", xb)
	}
	if _, err := f.codec.EncodeNode(list, model.EncodingXML, api.EncodeOptions{}); err == nil || !model.HasTag(err, model.TagInvalidValue) {
		t.Fatalf("XML multi-entry list encode error = %v, want invalid-value", err)
	}
	dx, err := f.codec.DecodeNode(xb, model.EncodingXML, f.iface, api.DecodeOptions{})
	if err != nil || dx.Kind != model.NodeList || len(dx.Entries) != 1 {
		t.Fatalf("DecodeNode list XML = %+v, %v", dx, err)
	}
	if err := nodesEqual(oneList, dx, "listXML"); err != nil {
		t.Fatalf("list XML roundtrip: %v", err)
	}
	// JSON list collection with two entries.
	twoList := model.NewList(f.iface.QName)
	twoList.Def = f.iface
	twoList.Entries = list.Entries
	jb2, err := f.codec.EncodeNode(twoList, model.EncodingJSON, api.EncodeOptions{Pretty: true})
	if err != nil {
		t.Fatalf("EncodeNode list2 JSON: %v", err)
	}
	if !strings.Contains(string(jb2), "\n  \"example-system:interface\": [\n") {
		t.Fatalf("pretty JSON list = %s", jb2)
	}
	dn2, err := f.codec.DecodeNode(jb2, model.EncodingJSON, f.iface, api.DecodeOptions{})
	if err != nil || len(dn2.Entries) != 2 {
		t.Fatalf("DecodeNode list2 JSON = %+v, %v", dn2, err)
	}
	if err := nodesEqual(twoList, dn2, "list2"); err != nil {
		t.Fatalf("list2 JSON roundtrip: %v", err)
	}

	// leaf-list root: JSON array (even one value), XML single element.
	ll := model.NewLeafList(f.dns.QName, model.StringValue("192.0.2.1"), model.StringValue("192.0.2.2"))
	ll.Def = f.dns
	lj, err := f.codec.EncodeNode(ll, model.EncodingJSON, api.EncodeOptions{})
	if err != nil || string(lj) != `{"example-system:dns-server":["192.0.2.1","192.0.2.2"]}` {
		t.Fatalf("leaf-list JSON = %s, %v", lj, err)
	}
	ld, err := f.codec.DecodeNode(lj, model.EncodingJSON, f.dns, api.DecodeOptions{})
	if err != nil || !reflect.DeepEqual(ld.Values, ll.Values) {
		t.Fatalf("leaf-list JSON decode = %+v, %v", ld, err)
	}
	oneLL := model.NewLeafList(f.dns.QName, model.StringValue("192.0.2.1"))
	oneLL.Def = f.dns
	lx, err := f.codec.EncodeNode(oneLL, model.EncodingXML, api.EncodeOptions{})
	if err != nil || string(lx) != `<dns-server xmlns="urn:example:yang:example-system">192.0.2.1</dns-server>` {
		t.Fatalf("leaf-list XML = %s, %v", lx, err)
	}
	if _, err := f.codec.EncodeNode(ll, model.EncodingXML, api.EncodeOptions{}); err == nil || !model.HasTag(err, model.TagInvalidValue) {
		t.Fatalf("XML multi leaf-list encode error = %v, want invalid-value", err)
	}
	lxd, err := f.codec.DecodeNode(lx, model.EncodingXML, f.dns, api.DecodeOptions{})
	if err != nil || !reflect.DeepEqual(lxd.Values, oneLL.Values) {
		t.Fatalf("leaf-list XML decode = %+v, %v", lxd, err)
	}
}

func TestContentFilterAndPrettyAndBufferAPIs(t *testing.T) {
	f := richSchemaFixture()
	tr := makeRichTree(f, 2, true)

	// ContentConfig excludes state; ContentNonConfig retains structural wrappers.
	cfg, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{Content: model.ContentConfig})
	if err != nil {
		t.Fatalf("ContentConfig encode: %v", err)
	}
	if !strings.Contains(string(cfg), `"hostname"`) || strings.Contains(string(cfg), `"status"`) || strings.Contains(string(cfg), `"counter"`) {
		t.Fatalf("ContentConfig = %s", cfg)
	}
	noncfg, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{Content: model.ContentNonConfig})
	if err != nil {
		t.Fatalf("ContentNonConfig encode: %v", err)
	}
	if strings.Contains(string(noncfg), `"hostname"`) || !strings.Contains(string(noncfg), `"status"`) || !strings.Contains(string(noncfg), `"counter"`) {
		t.Fatalf("ContentNonConfig = %s", noncfg)
	}
	if !strings.Contains(string(noncfg), `"example-system:system"`) {
		t.Fatalf("ContentNonConfig lost system wrapper: %s", noncfg)
	}
	// XML content filter too.
	xcfg, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{Content: model.ContentConfig})
	if err != nil || !strings.Contains(string(xcfg), "<hostname>router-1</hostname>") || strings.Contains(string(xcfg), "<status>") || strings.Contains(string(xcfg), "<counter>") {
		t.Fatalf("XML ContentConfig = %s, %v", xcfg, err)
	}
	xnoncfg, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{Content: model.ContentNonConfig})
	if err != nil || strings.Contains(string(xnoncfg), "<hostname>") || !strings.Contains(string(xnoncfg), "<status>up</status>") || !strings.Contains(string(xnoncfg), "<counter>42</counter>") {
		t.Fatalf("XML ContentNonConfig = %s, %v", xnoncfg, err)
	}

	// Pretty round-trip validity.
	pj, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{Pretty: true})
	if err != nil {
		t.Fatalf("pretty JSON: %v", err)
	}
	if !strings.Contains(string(pj), "\n  \"example-system:system\": {\n") {
		t.Fatalf("pretty JSON shape:\n%s", pj)
	}
	if _, err := f.codec.DecodeTree(pj, model.EncodingJSON, api.DecodeOptions{}); err != nil {
		t.Fatalf("decode pretty JSON: %v", err)
	}
	px, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{Pretty: true})
	if err != nil {
		t.Fatalf("pretty XML: %v", err)
	}
	if !strings.Contains(string(px), "<system xmlns=\"urn:example:yang:example-system\">\n  <hostname>router-1</hostname>\n") {
		t.Fatalf("pretty XML shape:\n%s", px)
	}
	if _, err := f.codec.DecodeTree(px, model.EncodingXML, api.DecodeOptions{}); err != nil {
		t.Fatalf("decode pretty XML: %v", err)
	}

	// AppendTree/AppendNode must equal Encode* exactly.
	for _, enc := range []model.Encoding{model.EncodingJSON, model.EncodingXML} {
		base, err := f.codec.EncodeTree(tr, enc, api.EncodeOptions{})
		if err != nil {
			t.Fatalf("EncodeTree %s: %v", enc, err)
		}
		pre := []byte("PRE:")
		app, err := f.codec.AppendTree(pre, tr, enc, api.EncodeOptions{})
		if err != nil {
			t.Fatalf("AppendTree %s: %v", enc, err)
		}
		if !bytes.Equal(app, append([]byte("PRE:"), base...)) {
			t.Fatalf("AppendTree %s mismatch", enc)
		}
		var buf bytes.Buffer
		if err := f.codec.EncodeTreeTo(&buf, tr, enc, api.EncodeOptions{}); err != nil {
			t.Fatalf("EncodeTreeTo %s: %v", enc, err)
		}
		if !bytes.Equal(buf.Bytes(), base) {
			t.Fatalf("EncodeTreeTo %s mismatch", enc)
		}
		node := tr.Root.Child(f.system.QName)
		nbase, err := f.codec.EncodeNode(node, enc, api.EncodeOptions{})
		if err != nil {
			t.Fatalf("EncodeNode %s: %v", enc, err)
		}
		napp, err := f.codec.AppendNode(pre, node, enc, api.EncodeOptions{})
		if err != nil || !bytes.Equal(napp, append([]byte("PRE:"), nbase...)) {
			t.Fatalf("AppendNode %s mismatch: %v", enc, err)
		}
		buf.Reset()
		if err := f.codec.EncodeNodeTo(&buf, node, enc, api.EncodeOptions{}); err != nil || !bytes.Equal(buf.Bytes(), nbase) {
			t.Fatalf("EncodeNodeTo %s mismatch: %v", enc, err)
		}
	}

	// Append error leaves caller prefix untouched.
	pre := []byte("keep")
	out, err := f.codec.AppendTree(pre, nil, model.EncodingJSON, api.EncodeOptions{})
	if err == nil || !bytes.Equal(out, pre) {
		t.Fatalf("AppendTree nil error/prefix = %q, %v", out, err)
	}

	// Unsupported options/encoding.
	if _, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{WithDefaults: "report-all"}); err == nil || !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("WithDefaults error = %v, want operation-not-supported", err)
	}
	if _, err := f.codec.DecodeTree([]byte("{}"), model.Encoding("yaml"), api.DecodeOptions{}); err == nil || !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("unknown encoding error = %v", err)
	}

	// Empty tree/document.
	empty := model.NewTree()
	ej, err := f.codec.EncodeTree(empty, model.EncodingJSON, api.EncodeOptions{})
	if err != nil || string(ej) != "{}" {
		t.Fatalf("empty JSON = %q, %v", ej, err)
	}
	ex, err := f.codec.EncodeTree(empty, model.EncodingXML, api.EncodeOptions{})
	if err != nil || len(ex) != 0 {
		t.Fatalf("empty XML = %q, %v", ex, err)
	}
	if _, err := f.codec.DecodeTree([]byte("{}"), model.EncodingJSON, api.DecodeOptions{}); err != nil {
		t.Fatalf("decode empty JSON: %v", err)
	}
	if _, err := f.codec.DecodeTree(nil, model.EncodingXML, api.DecodeOptions{}); err == nil || !model.HasTag(err, model.TagMalformedMessage) {
		t.Fatalf("decode empty XML error = %v", err)
	}
}

func TestEncodeErrors(t *testing.T) {
	f := richSchemaFixture()
	ej, err := f.codec.EncodeErrors(nil, model.EncodingJSON)
	if err != nil || string(ej) != `{"ietf-restconf:errors":{}}` {
		t.Fatalf("empty errors JSON = %s, %v", ej, err)
	}
	ex, err := f.codec.EncodeErrors(nil, model.EncodingXML)
	if err != nil || string(ex) != `<errors xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"/>` {
		t.Fatalf("empty errors XML = %s, %v", ex, err)
	}
	e := model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "bad value").
		WithPath("/example-system:system/example-system:hostname").
		WithAppTag("bad-host").
		WithInfo("session-id", "7").
		WithInfo("bad-element", "hostname")
	ej, err = f.codec.EncodeErrors([]*model.Error{e}, model.EncodingJSON)
	if err != nil {
		t.Fatalf("EncodeErrors JSON: %v", err)
	}
	wantJSON := `{"ietf-restconf:errors":{"error":[{"error-type":"application","error-tag":"invalid-value","error-app-tag":"bad-host","error-path":"/example-system:system/example-system:hostname","error-message":"bad value","error-info":{"bad-element":"hostname","session-id":"7"}}]}}`
	if string(ej) != wantJSON {
		t.Fatalf("errors JSON = %s\nwant %s", ej, wantJSON)
	}
	ex, err = f.codec.EncodeErrors([]*model.Error{e}, model.EncodingXML)
	if err != nil {
		t.Fatalf("EncodeErrors XML: %v", err)
	}
	wantXML := `<errors xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><error><error-type>application</error-type><error-tag>invalid-value</error-tag><error-app-tag>bad-host</error-app-tag><error-path>/example-system:system/example-system:hostname</error-path><error-message>bad value</error-message><error-info><bad-element>hostname</bad-element><session-id>7</session-id></error-info></error></errors>`
	if string(ex) != wantXML {
		t.Fatalf("errors XML = %s\nwant %s", ex, wantXML)
	}
}

func TestXMLDuplicateLeafListAggregation(t *testing.T) {
	f := richSchemaFixture()
	doc := `<system xmlns="urn:example:yang:example-system"><dns-server>1.1.1.1</dns-server><dns-server>2.2.2.2</dns-server></system>`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree: %v", err)
	}
	ll := tr.Root.Child(f.system.QName).Child(f.dns.QName)
	want := []model.Value{model.StringValue("1.1.1.1"), model.StringValue("2.2.2.2")}
	if ll == nil || !reflect.DeepEqual(ll.Values, want) || ll.ValueOps != nil {
		t.Fatalf("leaf-list aggregation = %+v", ll)
	}
}

func TestJSONRankingAndLeafListArray(t *testing.T) {
	f := richSchemaFixture()
	doc := `{"example-system:system":{"dns-server":["a","b"],"interface":[]}}`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingJSON, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	if got := sys.Child(f.dns.QName); got == nil || len(got.Values) != 2 {
		t.Fatalf("leaf-list = %+v", got)
	}
	if got := sys.Child(f.iface.QName); got == nil || got.Kind != model.NodeList || len(got.Entries) != 0 {
		t.Fatalf("empty list = %+v", got)
	}
}

func TestScalarEscapingRoundTrip(t *testing.T) {
	f := richSchemaFixture()
	special := "a&<>\"'\r\nb"
	for _, enc := range []model.Encoding{model.EncodingXML, model.EncodingJSON} {
		tr := model.NewTree()
		sys := model.NewContainer(f.system.QName)
		sys.Def = f.system
		h := model.NewLeaf(f.hostname.QName, model.StringValue(special))
		h.Def = f.hostname
		sys.Children[f.hostname.QName] = h
		tr.Root.Children[f.system.QName] = sys
		b, err := f.codec.EncodeTree(tr, enc, api.EncodeOptions{})
		if err != nil {
			t.Fatalf("encode %s: %v", enc, err)
		}
		if enc == model.EncodingXML {
			if !strings.Contains(string(b), "&amp;&lt;&gt;") || !strings.Contains(string(b), "&#xD;") {
				t.Fatalf("XML escaping missing: %s", b)
			}
		} else {
			if !strings.Contains(string(b), `\"`) || !strings.Contains(string(b), `\r\n`) {
				t.Fatalf("JSON escaping missing: %s", b)
			}
		}
		back, err := f.codec.DecodeTree(b, enc, api.DecodeOptions{})
		if err != nil {
			t.Fatalf("decode %s: %v", enc, err)
		}
		got := back.Root.Child(f.system.QName).Child(f.hostname.QName)
		if got == nil || got.Value != model.StringValue(special) {
			t.Fatalf("%s roundtrip = %+v, want %q", enc, got, special)
		}
	}
}

func TestXMLEditAttrsCollectionOpsAndEmptyDelete(t *testing.T) {
	f := richSchemaFixture()
	nc := `xmlns:nc="urn:ietf:params:xml:ns:netconf:base:1.0"`
	doc := `<config xmlns="urn:ietf:params:xml:ns:netconf:base:1.0"><system xmlns="` + sysNS + `" ` + nc + `>
  <interface nc:operation="delete"/>
  <count32 nc:operation="delete"/>
  <dns-server nc:operation="replace">a</dns-server>
  <dns-server>b</dns-server>
</system></config>`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{Wrapper: true, EditAttrs: true})
	if err != nil {
		t.Fatalf("DecodeTree edit collection ops: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	iface := sys.Child(f.iface.QName)
	if iface == nil || iface.Kind != model.NodeList || iface.Op != model.OpDelete || len(iface.Entries) != 0 {
		t.Fatalf("empty list delete = %+v", iface)
	}
	countDef := model.QName{Module: sysMod, Name: "count32"}
	count := sys.Child(countDef)
	if count == nil || count.Kind != model.NodeLeaf || count.Op != model.OpDelete {
		t.Fatalf("empty leaf delete = %+v", count)
	}
	dns := sys.Child(f.dns.QName)
	if dns == nil || dns.Op != model.OpReplace || len(dns.Values) != 2 {
		t.Fatalf("leaf-list replace = %+v", dns)
	}
	for _, vop := range dns.ValueOps {
		if vop != model.OpNone {
			t.Fatalf("leaf-list replace has per-value op %v", vop)
		}
	}
	// Round-trip through the encoder and decoder preserves the operations.
	enc, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeTree edit collection ops: %v", err)
	}
	es := string(enc)
	for _, want := range []string{
		`nc:operation="delete"`,
		`nc:operation="replace"`,
	} {
		if !strings.Contains(es, want) {
			t.Errorf("encoded edit missing %s:\n%s", want, es)
		}
	}
	tr2, err := f.codec.DecodeTree(enc, model.EncodingXML, api.DecodeOptions{EditAttrs: true})
	if err != nil {
		t.Fatalf("DecodeTree encoded collection ops: %v", err)
	}
	sys2 := tr2.Root.Child(f.system.QName)
	if got := sys2.Child(f.iface.QName); got == nil || got.Op != model.OpDelete || len(got.Entries) != 0 {
		t.Fatalf("roundtrip list delete = %+v", got)
	}
	if got := sys2.Child(countDef); got == nil || got.Op != model.OpDelete {
		t.Fatalf("roundtrip leaf delete = %+v", got)
	}
	if got := sys2.Child(f.dns.QName); got == nil || got.Op != model.OpReplace || len(got.Values) != 2 {
		t.Fatalf("roundtrip leaf-list replace = %+v", got)
	}
}

func TestAnydataXMLNamespacePreservation(t *testing.T) {
	f := richSchemaFixture()
	// Prefix declared on the anydata element itself must stay bound in Raw.
	in := `<opaque xmlns="` + sysNS + `" xmlns:p="urn:other"><p:x/></opaque>`
	n, err := f.codec.DecodeNode([]byte(in), model.EncodingXML, f.opaque, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode anydata prefix: %v", err)
	}
	if !bytes.Contains(n.Raw, []byte(`xmlns:p="urn:other"`)) {
		t.Fatalf("anydata Raw lost prefix binding: %q", n.Raw)
	}
	out, err := f.codec.EncodeNode(n, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode anydata prefix: %v", err)
	}
	root, err := parseTestXML(out)
	if err != nil {
		t.Fatalf("encoded anydata not well-formed: %v\n%s", err, out)
	}
	if root.childNS("x", "urn:other") == nil {
		t.Fatalf("encoded anydata prefix did not resolve to urn:other: %s", out)
	}
	// Non-default ancestor/default namespace must be preserved for unprefixed
	// inner elements.
	in2 := `<ex:opaque xmlns:ex="` + sysNS + `" xmlns="urn:other"><x/></ex:opaque>`
	n2, err := f.codec.DecodeNode([]byte(in2), model.EncodingXML, f.opaque, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeNode anydata default ns: %v", err)
	}
	if !bytes.Contains(n2.Raw, []byte(`xmlns="urn:other"`)) {
		t.Fatalf("anydata Raw lost default namespace: %q", n2.Raw)
	}
	out2, err := f.codec.EncodeNode(n2, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		t.Fatalf("EncodeNode anydata default ns: %v", err)
	}
	if _, err := parseTestXML(out2); err != nil {
		t.Fatalf("encoded anydata default ns not well-formed: %v\n%s", err, out2)
	}
}

func TestXMLUnionIdentityRefPrefixResolution(t *testing.T) {
	f := richSchemaFixture()
	doc := `<system xmlns="` + sysNS + `" xmlns:ex="` + sysNS + `"><union-id>ex:ethernet</union-id><union-id-ref>ex:loopback</union-id-ref></system>`
	tr, err := f.codec.DecodeTree([]byte(doc), model.EncodingXML, api.DecodeOptions{})
	if err != nil {
		t.Fatalf("DecodeTree union identityref: %v", err)
	}
	sys := tr.Root.Child(f.system.QName)
	for _, name := range []string{"union-id", "union-id-ref"} {
		leaf := sys.Child(model.QName{Module: sysMod, Name: name})
		if leaf == nil || leaf.Value.Kind != model.KindIdentityRef {
			t.Fatalf("%s = %+v, want identityref value", name, leaf)
		}
	}
	if got := sys.Child(model.QName{Module: sysMod, Name: "union-id"}).Value.Str; got != "example-system:ethernet" {
		t.Fatalf("union-id = %q, want example-system:ethernet", got)
	}
}
