package restconf

import (
	"testing"

	"lighty-go/internal/model"
)

var (
	exsysMod   = model.QName{Module: "example-system"}
	yangLibMod = model.QName{Module: "ietf-yang-library"}
)

func qn(mod, name string) model.QName { return model.QName{Module: mod, Name: name} }

func strType() *model.Type    { return &model.Type{Kind: model.TypeString} }
func uint32Type() *model.Type { return &model.Type{Kind: model.TypeUint32} }
func boolType() *model.Type   { return &model.Type{Kind: model.TypeBoolean} }
func enumType(names ...string) *model.Type {
	t := &model.Type{Kind: model.TypeEnumeration}
	for i, n := range names {
		t.Enums = append(t.Enums, model.Enum{Name: n, Value: int32(i)})
	}
	return t
}

func leaf(mod, name string, cfg bool, typ *model.Type) *model.SchemaNode {
	return &model.SchemaNode{
		QName:  qn(mod, name),
		Kind:   model.SchemaLeaf,
		Config: cfg,
		Type:   typ,
	}
}

func container(mod, name string, cfg bool, children ...*model.SchemaNode) *model.SchemaNode {
	n := &model.SchemaNode{
		QName:      qn(mod, name),
		Kind:       model.SchemaContainer,
		Config:     cfg,
		Children:   nil,
		ChildIndex: make(map[model.QName]*model.SchemaNode),
	}
	for _, c := range children {
		addSchemaChild(n, c)
	}
	return n
}

func listNode(mod, name string, cfg bool, keys []model.QName, children ...*model.SchemaNode) *model.SchemaNode {
	n := &model.SchemaNode{
		QName:      qn(mod, name),
		Kind:       model.SchemaList,
		Config:     cfg,
		Keys:       keys,
		Children:   nil,
		ChildIndex: make(map[model.QName]*model.SchemaNode),
	}
	for _, c := range children {
		addSchemaChild(n, c)
	}
	return n
}

func leafListNode(mod, name string, cfg bool, typ *model.Type) *model.SchemaNode {
	return &model.SchemaNode{
		QName:  qn(mod, name),
		Kind:   model.SchemaLeafList,
		Config: cfg,
		Type:   typ,
	}
}

func addSchemaChild(parent, child *model.SchemaNode) {
	child.Parent = parent
	parent.Children = append(parent.Children, child)
	if parent.ChildIndex == nil {
		parent.ChildIndex = make(map[model.QName]*model.SchemaNode)
	}
	parent.ChildIndex[child.QName] = child
}

func opInputOutput(parent *model.SchemaNode, inputs ...*model.SchemaNode) (*model.SchemaNode, *model.SchemaNode) {
	in := &model.SchemaNode{
		QName:      qn(parent.QName.Module, "input"),
		Kind:       model.SchemaInput,
		Parent:     parent,
		ChildIndex: make(map[model.QName]*model.SchemaNode),
	}
	for _, c := range inputs {
		addSchemaChild(in, c)
	}
	out := &model.SchemaNode{
		QName:      qn(parent.QName.Module, "output"),
		Kind:       model.SchemaOutput,
		Parent:     parent,
		ChildIndex: make(map[model.QName]*model.SchemaNode),
	}
	result := leaf(parent.QName.Module, "result", true, strType())
	addSchemaChild(out, result)
	parent.Children = append(parent.Children, in, out)
	if parent.ChildIndex == nil {
		parent.ChildIndex = make(map[model.QName]*model.SchemaNode)
	}
	for _, c := range in.Children {
		parent.ChildIndex[c.QName] = c
	}
	return in, out
}

func buildTestSchema() *model.Schema {
	s := &model.Schema{
		ModuleIndex:       make(map[string]*model.Module),
		DataIndex:         make(map[model.QName]*model.SchemaNode),
		RPCIndex:          make(map[model.QName]*model.SchemaNode),
		NotificationIndex: make(map[model.QName]*model.SchemaNode),
		IdentityIndex:     make(map[model.QName]*model.Identity),
		ModuleSetID:       "test-module-set-id",
	}
	mEx := &model.Module{
		Name:        "example-system",
		Revision:    "2026-12-25",
		Namespace:   "urn:example:yang:example-system",
		Prefix:      "exsys",
		YangVersion: "1.1",
		Features:    []string{"advanced"},
		Source:      "module example-system {}",
		SHA256:      "abc",
	}
	mYL := &model.Module{
		Name:        "ietf-yang-library",
		Revision:    "2019-06-13",
		Namespace:   "urn:ietf:params:xml:ns:yang:ietf-yang-library",
		Prefix:      "yanglib",
		YangVersion: "1.1",
	}
	s.Modules = []*model.Module{mEx, mYL}
	s.ModuleIndex[mEx.Name] = mEx
	s.ModuleIndex[mYL.Name] = mYL

	nameLeaf := leaf("example-system", "name", true, strType())
	adminState := leaf("example-system", "admin-state", true, enumType("up", "down"))
	mtu := leaf("example-system", "mtu", true, uint32Type())
	operStatus := leaf("example-system", "oper-status", false, strType())

	iface := listNode("example-system", "interface", true, []model.QName{qn("example-system", "name")},
		nameLeaf, adminState, mtu, operStatus)
	ping := &model.SchemaNode{
		QName:  qn("example-system", "ping"),
		Kind:   model.SchemaAction,
		Config: true,
		Parent: iface,
	}
	opInputOutput(ping, leaf("example-system", "uri", false, strType()))
	iface.Actions = []*model.SchemaNode{ping}

	domain := leaf("example-system", "domain", true, strType())
	uptime := leaf("example-system", "uptime", false, uint32Type())
	settings := container("example-system", "settings", true, domain, uptime)

	hostname := leaf("example-system", "hostname", true, strType())
	enabled := leaf("example-system", "enabled", true, boolType())
	dns := leafListNode("example-system", "dns-server", true, strType())
	// serial uses uint64 to exercise RFC 7951 JSON string encoding.
	serial := leaf("example-system", "serial", true, &model.Type{Kind: model.TypeUint64})
	system := container("example-system", "system", true, hostname, enabled, settings, iface, dns, serial)

	userName := leaf("example-system", "name", true, strType())
	userRole := leaf("example-system", "role", true, strType())
	user := listNode("example-system", "user", true, []model.QName{qn("example-system", "name")}, userName, userRole)

	vlanID := leaf("example-system", "id", true, uint32Type())
	vlanName := leaf("example-system", "name", true, strType())
	vlan := listNode("example-system", "vlan", true, []model.QName{qn("example-system", "id")}, vlanID, vlanName)

	routeID := leaf("example-system", "id", true, uint32Type())
	routeMetric := leaf("example-system", "metric", true, uint32Type())
	routeNexthop := leaf("example-system", "nexthop", true, strType())
	route := listNode("example-system", "route", true,
		[]model.QName{qn("example-system", "id"), qn("example-system", "metric")},
		routeID, routeMetric, routeNexthop)

	banner := leaf("example-system", "banner", true, strType())

	yLibSetID := leaf("ietf-yang-library", "module-set-id", false, strType())
	yLib := container("ietf-yang-library", "yang-library", false, yLibSetID)

	s.Data = []*model.SchemaNode{system, user, vlan, route, banner, yLib}
	for _, d := range s.Data {
		s.DataIndex[d.QName] = d
	}

	// RPC reset-interface with a mandatory input leaf.
	reset := &model.SchemaNode{
		QName:  qn("example-system", "reset-interface"),
		Kind:   model.SchemaRPC,
		Config: true,
	}
	rIn, _ := opInputOutput(reset, leaf("example-system", "name", true, strType()))
	rIn.Child(qn("example-system", "name")).Mandatory = true
	s.RPCs = []*model.SchemaNode{reset}
	s.RPCIndex[reset.QName] = reset

	// RPC noop with no input/output.
	noop := &model.SchemaNode{
		QName:  qn("example-system", "noop"),
		Kind:   model.SchemaRPC,
		Config: true,
	}
	s.RPCs = append(s.RPCs, noop)
	s.RPCIndex[noop.QName] = noop

	// Expose the action schema to the RPC helper via lookup later.
	testActionQ = ping.QName

	// Populate IdentityIndex placeholders not needed.
	return s
}

var testActionQ model.QName

// testStateTree builds synthesized state data:
//   - example-system:system/settings/uptime (config false leaf under config wrappers)
//   - example-system:system/interface=eth0/oper-status (list entry merge)
//   - ietf-yang-library:yang-library
func testStateTree(s *model.Schema) *model.Tree {
	sysDef := s.DataIndex[qn("example-system", "system")]
	setDef := sysDef.Child(qn("example-system", "settings"))
	upDef := setDef.Child(qn("example-system", "uptime"))
	ifaceDef := sysDef.Child(qn("example-system", "interface"))
	nameDef := ifaceDef.Child(qn("example-system", "name"))
	operDef := ifaceDef.Child(qn("example-system", "oper-status"))
	yDef := s.DataIndex[qn("ietf-yang-library", "yang-library")]
	ySetDef := yDef.Child(qn("ietf-yang-library", "module-set-id"))

	t := model.NewTree()
	sys := model.NewContainer(sysDef.QName)
	sys.Def = sysDef
	set := model.NewContainer(setDef.QName)
	set.Def = setDef
	up := model.NewLeaf(upDef.QName, model.UintValue(42))
	up.Def = upDef
	set.Children[up.QName] = up

	iface := model.NewList(ifaceDef.QName)
	iface.Def = ifaceDef
	ent := model.NewListEntry(ifaceDef.QName)
	ent.Def = ifaceDef
	name := model.NewLeaf(nameDef.QName, model.StringValue("eth0"))
	name.Def = nameDef
	oper := model.NewLeaf(operDef.QName, model.StringValue("up"))
	oper.Def = operDef
	ent.Children[name.QName] = name
	ent.Children[oper.QName] = oper
	iface.Entries = append(iface.Entries, ent)

	sys.Children[set.QName] = set
	sys.Children[iface.QName] = iface
	t.Root.Children[sys.QName] = sys

	yl := model.NewContainer(yDef.QName)
	yl.Def = yDef
	ms := model.NewLeaf(ySetDef.QName, model.StringValue("test-module-set-id"))
	ms.Def = ySetDef
	yl.Children[ms.QName] = ms
	t.Root.Children[yl.QName] = yl
	return t
}

// runningFixture builds a running configuration tree used by tests.
func runningFixture(s *model.Schema) *model.Tree {
	sysDef := s.DataIndex[qn("example-system", "system")]
	hostDef := sysDef.Child(qn("example-system", "hostname"))
	setDef := sysDef.Child(qn("example-system", "settings"))
	domDef := setDef.Child(qn("example-system", "domain"))
	ifaceDef := sysDef.Child(qn("example-system", "interface"))
	nameDef := ifaceDef.Child(qn("example-system", "name"))
	adminDef := ifaceDef.Child(qn("example-system", "admin-state"))
	mtuDef := ifaceDef.Child(qn("example-system", "mtu"))
	dnsDef := sysDef.Child(qn("example-system", "dns-server"))
	serialDef := sysDef.Child(qn("example-system", "serial"))
	userDef := s.DataIndex[qn("example-system", "user")]
	uNameDef := userDef.Child(qn("example-system", "name"))
	uRoleDef := userDef.Child(qn("example-system", "role"))
	vlanDef := s.DataIndex[qn("example-system", "vlan")]
	vlanIDDef := vlanDef.Child(qn("example-system", "id"))
	vlanNameDef := vlanDef.Child(qn("example-system", "name"))
	routeDef := s.DataIndex[qn("example-system", "route")]
	routeIDDef := routeDef.Child(qn("example-system", "id"))
	routeMetricDef := routeDef.Child(qn("example-system", "metric"))
	routeNexthopDef := routeDef.Child(qn("example-system", "nexthop"))

	t := model.NewTree()
	sys := model.NewContainer(sysDef.QName)
	sys.Def = sysDef
	host := model.NewLeaf(hostDef.QName, model.StringValue("router1"))
	host.Def = hostDef
	sys.Children[host.QName] = host
	enabledDef := sysDef.Child(qn("example-system", "enabled"))
	enabled := model.NewLeaf(enabledDef.QName, model.BoolValue(true))
	enabled.Def = enabledDef
	sys.Children[enabled.QName] = enabled
	set := model.NewContainer(setDef.QName)
	set.Def = setDef
	dom := model.NewLeaf(domDef.QName, model.StringValue("example.com"))
	dom.Def = domDef
	set.Children[dom.QName] = dom
	sys.Children[set.QName] = set
	iface := model.NewList(ifaceDef.QName)
	iface.Def = ifaceDef
	for _, it := range []struct {
		name  string
		admin string
		mtu   uint64
	}{{"eth0", "up", 1500}, {"eth1", "down", 9000}} {
		ent := model.NewListEntry(ifaceDef.QName)
		ent.Def = ifaceDef
		n := model.NewLeaf(nameDef.QName, model.StringValue(it.name))
		n.Def = nameDef
		a := model.NewLeaf(adminDef.QName, model.EnumValue(it.admin))
		a.Def = adminDef
		m := model.NewLeaf(mtuDef.QName, model.UintValue(it.mtu))
		m.Def = mtuDef
		ent.Children[n.QName] = n
		ent.Children[a.QName] = a
		ent.Children[m.QName] = m
		iface.Entries = append(iface.Entries, ent)
	}
	sys.Children[iface.QName] = iface
	dns := model.NewLeafList(dnsDef.QName, model.StringValue("8.8.8.8"), model.StringValue("1.1.1.1"))
	dns.Def = dnsDef
	sys.Children[dns.QName] = dns
	serial := model.NewLeaf(serialDef.QName, model.Uint64Value(9007199254740993))
	serial.Def = serialDef
	sys.Children[serial.QName] = serial
	t.Root.Children[sys.QName] = sys

	user := model.NewList(userDef.QName)
	user.Def = userDef
	ent := model.NewListEntry(userDef.QName)
	ent.Def = userDef
	un := model.NewLeaf(uNameDef.QName, model.StringValue("alice"))
	un.Def = uNameDef
	ur := model.NewLeaf(uRoleDef.QName, model.StringValue("admin"))
	ur.Def = uRoleDef
	ent.Children[un.QName] = un
	ent.Children[ur.QName] = ur
	user.Entries = append(user.Entries, ent)
	t.Root.Children[user.QName] = user

	vlan := model.NewList(vlanDef.QName)
	vlan.Def = vlanDef
	vent := model.NewListEntry(vlanDef.QName)
	vent.Def = vlanDef
	vid := model.NewLeaf(vlanIDDef.QName, model.UintValue(10))
	vid.Def = vlanIDDef
	vnm := model.NewLeaf(vlanNameDef.QName, model.StringValue("mgmt"))
	vnm.Def = vlanNameDef
	vent.Children[vid.QName] = vid
	vent.Children[vnm.QName] = vnm
	vlan.Entries = append(vlan.Entries, vent)
	t.Root.Children[vlan.QName] = vlan

	route := model.NewList(routeDef.QName)
	route.Def = routeDef
	rent := model.NewListEntry(routeDef.QName)
	rent.Def = routeDef
	rid := model.NewLeaf(routeIDDef.QName, model.UintValue(10))
	rid.Def = routeIDDef
	rmet := model.NewLeaf(routeMetricDef.QName, model.UintValue(100))
	rmet.Def = routeMetricDef
	rnhop := model.NewLeaf(routeNexthopDef.QName, model.StringValue("192.0.2.1"))
	rnhop.Def = routeNexthopDef
	rent.Children[rid.QName] = rid
	rent.Children[rmet.QName] = rmet
	rent.Children[rnhop.QName] = rnhop
	route.Entries = append(route.Entries, rent)
	t.Root.Children[route.QName] = route
	return t
}

func mustFind(t *testing.T, schema *model.Schema, path ...string) *model.SchemaNode {
	t.Helper()
	var cur *model.SchemaNode
	for i, seg := range path {
		q, err := model.ParseQName(seg)
		if err != nil {
			t.Fatalf("parse qname %q: %v", seg, err)
		}
		if i == 0 {
			cur = schema.DataIndex[q]
		} else if cur != nil {
			cur = cur.Child(q)
		}
		if cur == nil {
			t.Fatalf("schema node %q not found at %d", seg, i)
		}
	}
	return cur
}
