package server

import (
	"context"
	"fmt"
	"sync"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// RPCRegistry is the concrete api.RPCService implementation: it stores
// handlers registered by name and invokes them. Unregistered operations return
// a protocol operation-not-supported *model.Error; handler errors that are not
// already *model.Error are wrapped with model.AsError.
type RPCRegistry struct {
	mu      sync.RWMutex
	rpcs    map[model.QName]api.RPCHandler
	actions map[model.QName]api.RPCHandler
}

// NewRPCRegistry returns an empty registry.
func NewRPCRegistry() *RPCRegistry {
	return &RPCRegistry{
		rpcs:    make(map[model.QName]api.RPCHandler),
		actions: make(map[model.QName]api.RPCHandler),
	}
}

var _ api.RPCService = (*RPCRegistry)(nil)

func registryErr(format string, args ...any) error {
	return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, fmt.Sprintf(format, args...))
}

func notSupported(q model.QName) error {
	return model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported, fmt.Sprintf("operation %s is not registered", q))
}

func (r *RPCRegistry) register(m map[model.QName]api.RPCHandler, kind string, q model.QName, h api.RPCHandler) error {
	if q.IsZero() || q.Module == "" || q.Name == "" {
		return registryErr("register %s: zero QName", kind)
	}
	if h == nil {
		return registryErr("register %s %s: nil handler", kind, q)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := m[q]; dup {
		return registryErr("register %s %s: already registered", kind, q)
	}
	m[q] = h
	return nil
}

// RegisterRPC registers handler h for RPC q.
func (r *RPCRegistry) RegisterRPC(q model.QName, h api.RPCHandler) error {
	return r.register(r.rpcs, "rpc", q, h)
}

// RegisterAction registers handler h for action q.
func (r *RPCRegistry) RegisterAction(q model.QName, h api.RPCHandler) error {
	return r.register(r.actions, "action", q, h)
}

// InvokeRPC invokes the registered RPC q.
func (r *RPCRegistry) InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.RLock()
	h := r.rpcs[q]
	r.mu.RUnlock()
	if h == nil {
		return nil, notSupported(q)
	}
	out, err := h(ctx, nil, input)
	if err != nil {
		return nil, model.AsError(err)
	}
	return out, nil
}

// InvokeAction invokes the registered action q under target.
func (r *RPCRegistry) InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.RLock()
	h := r.actions[q]
	r.mu.RUnlock()
	if h == nil {
		return nil, notSupported(q)
	}
	out, err := h(ctx, target, input)
	if err != nil {
		return nil, model.AsError(err)
	}
	return out, nil
}

// Built-in example operation names.
//
// reset-interface and interface-state-change live in example-system; the P1
// action ping lives in the companion model example-p1 (action nodes are owned
// by the module that declares them, so its QName is example-p1:ping, NOT
// example-system:ping).
var (
	ExampleResetInterface = model.QName{Module: "example-system", Name: "reset-interface"}
	ExamplePing           = model.QName{Module: "example-p1", Name: "ping"}
	ExampleIfaceStateChg  = model.QName{Module: "example-system", Name: "interface-state-change"}
)

// RegisterBuiltinExampleHandlers registers the built-in example-system
// handlers on svc when the schema defines the corresponding operation:
//
//   - rpc reset-interface: returns output leaf result="ok"; when notifier is
//     non-nil and example-system:interface-state-change is defined, publishes
//     an EventNotification with name (from input, default ""), admin-state
//     "up" and event-time (RFC 3339 UTC).
//   - action example-p1:ping (if defined anywhere in the data schema): returns
//     output leaf result="reachable" (result leaf in module example-p1).
//
// Examples and e2e tests rely on these handlers; embedders that want different
// behaviour pass their own api.RPCService in server.Config.RPC (which replaces
// the default registry) or register before invoking.
func RegisterBuiltinExampleHandlers(svc api.RPCService, schema *model.Schema, notifier api.Notifier) error {
	if svc == nil || schema == nil {
		return registryErr("register builtin example handlers: nil service or schema")
	}
	if rpc := schema.RPC(ExampleResetInterface); rpc != nil {
		if err := svc.RegisterRPC(ExampleResetInterface, func(ctx context.Context, _ model.Path, input *model.Node) (*model.Node, error) {
			out, err := exampleOutput(schema, rpc, "ok")
			if err != nil {
				return nil, err
			}
			if notifier != nil {
				publishInterfaceStateChange(schema, notifier, input)
			}
			return out, nil
		}); err != nil {
			return err
		}
	}
	if action := findAction(schema, ExamplePing); action != nil {
		if err := svc.RegisterAction(ExamplePing, func(ctx context.Context, _ model.Path, _ *model.Node) (*model.Node, error) {
			return exampleOutput(schema, action, "reachable")
		}); err != nil {
			return err
		}
	}
	return nil
}

// exampleOutput builds the output container for op with one string leaf
// named "result". When op has no output schema it returns nil.
func exampleOutput(schema *model.Schema, op *model.SchemaNode, result string) (*model.Node, error) {
	outDef := op.Output()
	if outDef == nil {
		return nil, nil
	}
	out := model.NewContainer(outDef.QName)
	out.Def = outDef
	resultDef := outDef.Child(model.QName{Module: op.QName.Module, Name: "result"})
	if resultDef == nil {
		return out, nil
	}
	v, verr := value.Parse(schema, resultDef.Type, result)
	if verr != nil {
		return nil, verr
	}
	leaf := model.NewLeaf(resultDef.QName, v)
	leaf.Def = resultDef
	out.Children[leaf.QName] = leaf
	return out, nil
}

func publishInterfaceStateChange(schema *model.Schema, notifier api.Notifier, input *model.Node) {
	def := schema.Notification(ExampleIfaceStateChg)
	if def == nil {
		return
	}
	data := model.NewContainer(def.QName)
	data.Def = def
	set := func(name, lexical string) {
		child := def.Child(model.QName{Module: def.QName.Module, Name: name})
		if child == nil {
			return
		}
		v, err := value.Parse(schema, child.Type, lexical)
		if err != nil {
			return
		}
		leaf := model.NewLeaf(child.QName, v)
		leaf.Def = child
		data.Children[leaf.QName] = leaf
	}
	name := ""
	if input != nil {
		if n := input.Child(model.QName{Module: "example-system", Name: "name"}); n != nil && n.Kind == model.NodeLeaf {
			name = n.Value.Str
		}
	}
	set("name", name)
	set("admin-state", "up")
	set("event-time", time.Now().UTC().Format(time.RFC3339))
	notifier.Publish(model.Event{
		Kind:  model.EventNotification,
		Time:  time.Now().UTC(),
		QName: ExampleIfaceStateChg,
		Data:  data,
	})
}

// findAction walks the data schema looking for an action with QName q.
func findAction(schema *model.Schema, q model.QName) *model.SchemaNode {
	if schema == nil {
		return nil
	}
	var walk func(nodes []*model.SchemaNode) *model.SchemaNode
	walk = func(nodes []*model.SchemaNode) *model.SchemaNode {
		for _, n := range nodes {
			if a := n.Action(q); a != nil {
				return a
			}
			if res := walk(n.Children); res != nil {
				return res
			}
		}
		return nil
	}
	return walk(schema.Data)
}
