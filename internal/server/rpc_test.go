package server

import (
	"context"
	"testing"
	"time"

	"lighty-go/internal/model"
)

func strType() *model.Type { return &model.Type{Kind: model.TypeString} }

func exampleSchema() *model.Schema {
	mod := "example-system"
	nameLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "name"}, Kind: model.SchemaLeaf, Config: true, Type: strType()}
	resultLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "result"}, Kind: model.SchemaLeaf, Config: true, Type: strType()}
	pingMod := "example-p1"
	pingResultLeaf := &model.SchemaNode{QName: model.QName{Module: pingMod, Name: "result"}, Kind: model.SchemaLeaf, Config: true, Type: strType()}
	enumType := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up"}, {Name: "down"}, {Name: "testing"}}}
	adminLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "admin-state"}, Kind: model.SchemaLeaf, Config: false, Type: enumType}
	timeLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "event-time"}, Kind: model.SchemaLeaf, Config: false, Type: strType()}

	input := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "input"}, Kind: model.SchemaInput,
		ChildIndex: map[model.QName]*model.SchemaNode{nameLeaf.QName: nameLeaf},
		Children:   []*model.SchemaNode{nameLeaf},
	}
	output := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "output"}, Kind: model.SchemaOutput,
		ChildIndex: map[model.QName]*model.SchemaNode{resultLeaf.QName: resultLeaf},
		Children:   []*model.SchemaNode{resultLeaf},
	}
	reset := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "reset-interface"}, Kind: model.SchemaRPC,
		Children:   []*model.SchemaNode{input, output},
		ChildIndex: input.ChildIndex,
	}
	input.Parent, output.Parent = reset, reset

	pingOut := &model.SchemaNode{
		QName: model.QName{Module: pingMod, Name: "output"}, Kind: model.SchemaOutput,
		ChildIndex: map[model.QName]*model.SchemaNode{pingResultLeaf.QName: pingResultLeaf},
		Children:   []*model.SchemaNode{pingResultLeaf},
	}
	ping := &model.SchemaNode{
		QName: ExamplePing, Kind: model.SchemaAction,
		Children: []*model.SchemaNode{pingOut},
	}
	pingOut.Parent = ping
	iface := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "interface"}, Kind: model.SchemaList, Config: true,
		Actions: []*model.SchemaNode{ping},
	}
	system := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "system"}, Kind: model.SchemaContainer, Config: true,
		ChildIndex: map[model.QName]*model.SchemaNode{iface.QName: iface},
		Children:   []*model.SchemaNode{iface},
	}

	notif := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "interface-state-change"}, Kind: model.SchemaNotification,
		ChildIndex: map[model.QName]*model.SchemaNode{
			nameLeaf.QName: nameLeaf, adminLeaf.QName: adminLeaf, timeLeaf.QName: timeLeaf,
		},
	}

	return &model.Schema{
		Modules:           []*model.Module{{Name: mod, Revision: "2026-12-25"}},
		RPCs:              []*model.SchemaNode{reset},
		RPCIndex:          map[model.QName]*model.SchemaNode{reset.QName: reset},
		Data:              []*model.SchemaNode{system},
		DataIndex:         map[model.QName]*model.SchemaNode{system.QName: system},
		Notifications:     []*model.SchemaNode{notif},
		NotificationIndex: map[model.QName]*model.SchemaNode{notif.QName: notif},
	}
}

func TestRPCRegistryRegisterAndInvoke(t *testing.T) {
	reg := NewRPCRegistry()
	q := model.QName{Module: "m", Name: "op"}
	if err := reg.RegisterRPC(q, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if err := reg.RegisterRPC(model.QName{}, func(context.Context, model.Path, *model.Node) (*model.Node, error) { return nil, nil }); err == nil {
		t.Fatal("zero QName accepted")
	}
	if err := reg.RegisterRPC(q, func(context.Context, model.Path, *model.Node) (*model.Node, error) {
		return model.NewLeaf(model.QName{Module: "m", Name: "out"}, model.StringValue("x")), nil
	}); err != nil {
		t.Fatalf("RegisterRPC = %v", err)
	}
	if err := reg.RegisterRPC(q, func(context.Context, model.Path, *model.Node) (*model.Node, error) { return nil, nil }); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	out, err := reg.InvokeRPC(context.Background(), q, nil)
	if err != nil || out == nil || out.Value.Str != "x" {
		t.Fatalf("InvokeRPC = %+v, %v", out, err)
	}
	// Unregistered operations are protocol operation-not-supported.
	_, err = reg.InvokeRPC(context.Background(), model.QName{Module: "m", Name: "missing"}, nil)
	if !model.HasTag(err, model.TagOperationNotSupported) {
		t.Fatalf("unregistered error = %v, want operation-not-supported", err)
	}
	if me := model.AsError(err); me.Type != model.ErrorTypeProtocol {
		t.Fatalf("unregistered error type = %s, want protocol", me.Type)
	}
	// Generic handler errors are wrapped as operation-failed.
	if err := reg.RegisterRPC(model.QName{Module: "m", Name: "boom"}, func(context.Context, model.Path, *model.Node) (*model.Node, error) {
		return nil, context.DeadlineExceeded
	}); err != nil {
		t.Fatalf("RegisterRPC(boom) = %v", err)
	}
	_, err = reg.InvokeRPC(context.Background(), model.QName{Module: "m", Name: "boom"}, nil)
	if !model.HasTag(err, model.TagOperationFailed) {
		t.Fatalf("handler error = %v, want operation-failed", err)
	}
}

func TestBuiltinExampleHandlers(t *testing.T) {
	schema := exampleSchema()
	bus := NewEventBus()
	sub := bus.Subscribe(4)
	reg := NewRPCRegistry()
	if err := RegisterBuiltinExampleHandlers(reg, schema, bus); err != nil {
		t.Fatalf("RegisterBuiltinExampleHandlers = %v", err)
	}

	// reset-interface with input name.
	rpcDef := schema.RPC(ExampleResetInterface)
	input := model.NewContainer(rpcDef.Input().QName)
	input.Def = rpcDef.Input()
	nameDef := rpcDef.Input().Child(model.QName{Module: "example-system", Name: "name"})
	name := model.NewLeaf(nameDef.QName, model.StringValue("eth0"))
	name.Def = nameDef
	input.Children[name.QName] = name

	out, err := reg.InvokeRPC(context.Background(), ExampleResetInterface, input)
	if err != nil {
		t.Fatalf("InvokeRPC(reset-interface) = %v", err)
	}
	if out == nil || out.Def != rpcDef.Output() {
		t.Fatalf("output = %+v, want Def=output", out)
	}
	res := out.Child(model.QName{Module: "example-system", Name: "result"})
	if res == nil || res.Value != model.StringValue("ok") {
		t.Fatalf("output result = %+v, want ok", res)
	}

	// The built-in handler publishes interface-state-change.
	select {
	case ev := <-sub.Events():
		if ev.Kind != model.EventNotification || ev.QName != ExampleIfaceStateChg || ev.Data == nil {
			t.Fatalf("notification event = %+v", ev)
		}
		if got := ev.Data.Child(model.QName{Module: "example-system", Name: "name"}); got == nil || got.Value.Str != "eth0" {
			t.Fatalf("notification name = %+v", got)
		}
		if got := ev.Data.Child(model.QName{Module: "example-system", Name: "admin-state"}); got == nil || got.Value.Kind != model.KindEnum || got.Value.Str != "up" {
			t.Fatalf("notification admin-state = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no notification published by reset-interface")
	}

	// action example-p1:ping returns result=reachable (result leaf in example-p1).
	out, err = reg.InvokeAction(context.Background(), model.Path{{QName: model.QName{Module: "example-system", Name: "interface"}}}, ExamplePing, nil)
	if err != nil {
		t.Fatalf("InvokeAction(ping) = %v", err)
	}
	if res := out.Child(model.QName{Module: "example-p1", Name: "result"}); res == nil || res.Value.Str != "reachable" {
		t.Fatalf("ping output = %+v", out)
	}
	if out.Def == nil || out.Def.QName.Module != "example-p1" {
		t.Fatalf("ping output Def = %+v, want module example-p1", out.Def)
	}

	// A schema without example operations registers nothing and succeeds.
	empty := &model.Schema{
		RPCIndex:          map[model.QName]*model.SchemaNode{},
		NotificationIndex: map[model.QName]*model.SchemaNode{},
		DataIndex:         map[model.QName]*model.SchemaNode{},
	}
	if err := RegisterBuiltinExampleHandlers(reg, empty, nil); err != nil {
		t.Fatalf("RegisterBuiltinExampleHandlers(empty schema) = %v", err)
	}
}
