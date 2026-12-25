package netconf

import (
	"context"
	"strings"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func TestGetSchema(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	source := ts.schema.Module(modEx).Source

	reply := c.rpc(`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier></get-schema>`)
	data := dataChild(t, reply)
	if data.Space != xmlnsMonitoring || data.Local != "data" {
		t.Fatalf("get-schema data element = %s %s", data.Space, data.Local)
	}
	if data.Text != source {
		t.Fatalf("get-schema text = %q, want %q", data.Text, source)
	}
	if len(data.Children) != 0 {
		t.Fatalf("get-schema data has child elements: %d", len(data.Children))
	}

	// Explicit version matches; base namespace operation form also accepted.
	c.rpcExpectOK(`<close-session/>`)
	c2 := ts.newClient(t, false)
	reply = c2.rpc(`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier><version>2026-12-25</version><format>yang</format></get-schema>`)
	if d := dataChild(t, reply); d.Text != source {
		t.Fatalf("versioned get-schema text mismatch")
	}
	reply = c2.rpc(`<get-schema><identifier>example-system</identifier></get-schema>`)
	if d := dataChild(t, reply); d.Text != source {
		t.Fatalf("base-ns get-schema text mismatch")
	}

	// Error paths.
	cases := []struct {
		xml   string
		typ   model.ErrorType
		tag   model.ErrorTag
		exact string
	}{
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>nope</identifier></get-schema>`, model.ErrorTypeApplication, model.TagDataMissing, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier><version>1999-01-01</version></get-schema>`, model.ErrorTypeApplication, model.TagDataMissing, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier><format>yin</format></get-schema>`, model.ErrorTypeProtocol, model.TagOperationNotSupported, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier><format>json</format></get-schema>`, model.ErrorTypeApplication, model.TagInvalidValue, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"></get-schema>`, model.ErrorTypeApplication, model.TagMissingElement, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>   </identifier></get-schema>`, model.ErrorTypeApplication, model.TagMissingElement, ""},
		{`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>example-system</identifier><extra/></get-schema>`, model.ErrorTypeApplication, model.TagUnknownElement, ""},
	}
	for _, tc := range cases {
		reply := c2.rpc(tc.xml)
		e := firstReplyError(t, reply)
		if e.Type != tc.typ || e.Tag != tc.tag {
			t.Errorf("get-schema %s: got %s/%s, want %s/%s", tc.xml, e.Type, e.Tag, tc.typ, tc.tag)
		}
	}
	// Source containing markup is XML-escaped. (Use a temporary module source.)
	ts.schema.ModuleIndex[modMon].Source = "module x { <tag> & }"
	reply = c2.rpc(`<get-schema xmlns="` + xmlnsMonitoring + `"><identifier>ietf-netconf-monitoring</identifier></get-schema>`)
	if got := dataChild(t, reply).Text; got != "module x { <tag> & }" {
		t.Fatalf("escaped source = %q", got)
	}
	c2.closeSession()
}

func TestYangRPCDispatch(t *testing.T) {
	ts := startTestServer(t, nil)
	rpcDef := ts.schema.RPC(q(modEx, "reset-interface"))
	outDef := rpcDef.Output()
	resDef := outDef.Child(q(modEx, "result"))
	var gotInput string
	reg := ts.svc.RPC.(*fakeRPC)
	if err := reg.RegisterRPC(q(modEx, "reset-interface"), func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error) {
		if !target.IsZero() {
			t.Errorf("RPC target = %s, want empty", target)
		}
		if input == nil {
			t.Errorf("RPC input nil")
		} else if leaf := input.Child(q(modEx, "name")); leaf != nil {
			gotInput = leaf.Value.Str
		}
		out := model.NewContainer(outDef.QName)
		out.Def = outDef
		leaf := model.NewLeaf(resDef.QName, model.StringValue("ok"))
		leaf.Def = resDef
		out.Children[resDef.QName] = leaf
		return out, nil
	}); err != nil {
		t.Fatalf("RegisterRPC: %v", err)
	}

	c := ts.newClient(t, true)
	reply := c.rpc(`<reset-interface xmlns="` + nsEx + `"><name>eth0</name></reset-interface>`)
	if gotInput != "eth0" {
		t.Fatalf("RPC input name = %q", gotInput)
	}
	res := findChildNS(t, reply, nsEx, "result")
	if res == nil || res.Text != "ok" {
		t.Fatalf("RPC output = %s", descXML(reply))
	}
	if reply.child("ok") != nil {
		t.Fatal("unexpected ok alongside output")
	}

	// Handler error is mapped to rpc-error.
	if err := reg.RegisterRPC(q(modEx, "reset-interface"), func(context.Context, model.Path, *model.Node) (*model.Node, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("duplicate RPC registration accepted by fake")
	}
	reg.overrideRPC(q(modEx, "reset-interface"), func(context.Context, model.Path, *model.Node) (*model.Node, error) {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "handler boom")
	})
	reply = c.rpc(`<reset-interface xmlns="` + nsEx + `"><name>eth0</name></reset-interface>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-failed" || e.Message != "handler boom" {
		t.Fatalf("handler error = %+v", e)
	}

	// Unknown RPC in a known module namespace -> operation-not-supported.
	reply = c.rpc(`<nope xmlns="` + nsEx + `"/>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" || e.Type != "protocol" {
		t.Fatalf("unknown RPC error = %+v", e)
	}
	// Unknown namespace -> unknown-namespace.
	reply = c.rpc(`<nope xmlns="urn:unknown"/>`)
	if e := firstReplyError(t, reply); e.Tag != "unknown-namespace" || e.Type != "application" {
		t.Fatalf("unknown namespace RPC error = %+v", e)
	}
	// Missing handler output (nil) -> <ok/>.
	reg.overrideRPC(q(modEx, "reset-interface"), func(context.Context, model.Path, *model.Node) (*model.Node, error) {
		return nil, nil
	})
	c.rpcExpectOK(`<reset-interface xmlns="` + nsEx + `"><name>eth0</name></reset-interface>`)
	c.closeSession()

	// Services.RPC == nil -> operation-not-supported.
	ts2 := startTestServer(t, func(svc *api.Services) { svc.RPC = nil })
	c2 := ts2.newClient(t, false)
	reply = c2.rpc(`<reset-interface xmlns="` + nsEx + `"><name>eth0</name></reset-interface>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" {
		t.Fatalf("nil RPC service error = %+v", e)
	}
	c2.closeSession()
}

func TestActionDispatch(t *testing.T) {
	ts := startTestServer(t, nil)
	ts.store.setSnapshot(model.Running, testConfigTree(t, ts.schema))
	// Find action schema node via the interface list.
	ifaceDef := ts.schema.RootData(q(modEx, "system")).Child(q(modEx, "interface"))
	actionDef := ifaceDef.Action(q(modEx, "ping"))
	if actionDef == nil {
		t.Fatal("test schema missing ping action")
	}
	outDef := actionDef.Output()
	resDef := outDef.Child(q(modEx, "result"))
	var gotTarget model.Path
	reg := ts.svc.RPC.(*fakeRPC)
	if err := reg.RegisterAction(q(modEx, "ping"), func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error) {
		gotTarget = target
		out := model.NewContainer(outDef.QName)
		out.Def = outDef
		leaf := model.NewLeaf(resDef.QName, model.StringValue("reachable"))
		leaf.Def = resDef
		out.Children[resDef.QName] = leaf
		return out, nil
	}); err != nil {
		t.Fatalf("RegisterAction: %v", err)
	}

	c := ts.newClient(t, true)
	reply := c.rpc(`<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name>eth0</name><ping/></interface></system></action>`)
	wantTarget := model.Path{
		{QName: q(modEx, "system")},
		{QName: q(modEx, "interface"), Keys: []model.KeyValue{{QName: q(modEx, "name"), Value: model.StringValue("eth0")}}},
	}
	if !gotTarget.Equal(wantTarget) {
		t.Fatalf("action target = %s, want %s", gotTarget, wantTarget)
	}
	act := findChildNS(t, reply, xmlnsYangAction, "action")
	if act == nil || act.Space != xmlnsYangAction {
		t.Fatalf("action reply missing: %s", descXML(reply))
	}
	sys := findChildNS(t, act, nsEx, "system")
	if sys == nil {
		t.Fatalf("action reply missing path: %s", descXML(act))
	}
	iface := findChildNS(t, sys, nsEx, "interface")
	if iface == nil {
		t.Fatalf("action reply missing interface: %s", descXML(sys))
	}
	if name := findChildNS(t, iface, nsEx, "name"); name == nil || name.Text != "eth0" {
		t.Fatalf("action reply key = %+v", name)
	}
	ping := findChildNS(t, iface, nsEx, "ping")
	if ping == nil {
		t.Fatalf("action reply missing ping: %s", descXML(iface))
	}
	if res := findChildNS(t, ping, nsEx, "result"); res == nil || res.Text != "reachable" {
		t.Fatalf("action reply result = %s", descXML(ping))
	}

	// <data>-wrapped action path accepted.
	reply = c.rpc(`<action xmlns="` + xmlnsYangAction + `"><data><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name>eth0</name><ping/></interface></system></data></action>`)
	if !strings.Contains(string(standaloneXML(reply)), ">reachable<") {
		t.Fatalf("data-wrapped action reply = %s", descXML(reply))
	}

	// Error paths.
	cases := []struct {
		name string
		xml  string
		tag  model.ErrorTag
	}{
		{"unknown action", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name>eth0</name><nope/></interface></system></action>`, "unknown-element"},
		{"missing key", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><ping/></interface></system></action>`, "missing-element"},
		{"unknown namespace", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="urn:unknown"><ping/></system></action>`, "unknown-namespace"},
		{"no action end", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"/></action>`, "missing-element"},
		{"unknown root", `<action xmlns="` + xmlnsYangAction + `"><nope xmlns="` + nsEx + `"><ping/></nope></action>`, "unknown-element"},
		{"bad key value", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name><x/></name><ping/></interface></system></action>`, "bad-element"},
		{"missing target", `<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name>eth9</name><ping/></interface></system></action>`, "data-missing"},
	}
	for _, tc := range cases {
		reply := c.rpc(tc.xml)
		if e := firstReplyError(t, reply); e.Tag != tc.tag {
			t.Errorf("action %s: error = %+v, want %s", tc.name, e, tc.tag)
		}
	}
	c.closeSession()
	// nil RPC service.
	ts2 := startTestServer(t, func(svc *api.Services) { svc.RPC = nil })
	ts2.store.setSnapshot(model.Running, testConfigTree(t, ts2.schema))
	c2 := ts2.newClient(t, true)
	reply = c2.rpc(`<action xmlns="` + xmlnsYangAction + `"><system xmlns="` + nsEx + `"><interface xmlns="` + nsEx + `"><name>eth0</name><ping/></interface></system></action>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" {
		t.Fatalf("nil RPC action error = %+v", e)
	}
	c2.closeSession()
}
