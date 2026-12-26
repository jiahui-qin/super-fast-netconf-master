package netconf

import (
	"fmt"
	"sort"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// DefaultOperation is the NETCONF edit-config default-operation value.
//
// It is distinct from model.EditOp because model.OpNone has two meanings in
// edit payloads ("inherit from parent" / "merge at edit root") and cannot also
// represent default-operation=none. internal/netconf resolves
// default-operation into explicit path-addressed model.Edit values before
// calling api.DataStore.Edit.
type DefaultOperation uint8

const (
	// DefaultMerge: payload nodes without an explicit nc:operation use merge.
	DefaultMerge DefaultOperation = iota
	// DefaultReplace: payload nodes without an explicit nc:operation use replace.
	DefaultReplace
	// DefaultNone: payload nodes without an explicit nc:operation are skipped;
	// only nodes carrying an explicit nc:operation take effect.
	DefaultNone
)

// String returns the NETCONF spelling of d.
func (d DefaultOperation) String() string {
	switch d {
	case DefaultMerge:
		return "merge"
	case DefaultReplace:
		return "replace"
	case DefaultNone:
		return "none"
	default:
		return "unknown"
	}
}

// EditsFromTree converts a decoded edit-config <config> payload tree into
// []model.Edit for api.DataStore.Edit (docs/ARCH.md §9.1).
//
//   - DefaultMerge/DefaultReplace emit one edit per top-level payload node with
//     Edit.Path = the top-level node QName, Edit.Op = OpMerge/OpReplace and
//     Edit.Node = the payload subtree (left untouched so nested Node.Op and
//     leaf-list ValueOps are applied by the datastore inheritance rules).
//   - DefaultNone walks the tree and emits path-addressed edits only for nodes
//     that carry an explicit operation (own Node.Op or a ValueOps entry on a
//     leaf-list). Paths through unannotated ancestors include list-entry keys
//     read from the entry payload (missing key -> missing-element, invalid key
//     value -> invalid-value). A list node with an explicit op and entries
//     emits per-entry edits; a leaf-list with only per-value ValueOps emits an
//     OpMerge edit at the leaf-list path with Node.Op left OpNone.
//   - Payload nodes are never mutated; payloads of emitted edits are shared.
func EditsFromTree(schema *model.Schema, tree *model.Tree, defaultOp DefaultOperation) ([]model.Edit, error) {
	if tree == nil || tree.Root == nil {
		return nil, nil
	}
	roots := orderedRootNodes(schema, tree.Root)
	switch defaultOp {
	case DefaultMerge, DefaultReplace:
		op := model.OpMerge
		if defaultOp == DefaultReplace {
			op = model.OpReplace
		}
		edits := make([]model.Edit, 0, len(roots))
		for _, n := range roots {
			edits = append(edits, model.Edit{
				Path: model.Path{{QName: n.QName}},
				Op:   op,
				Node: n,
			})
		}
		return edits, nil
	case DefaultNone:
		var edits []model.Edit
		for _, n := range roots {
			if !hasExplicitOp(n) {
				continue
			}
			p := model.Path{{QName: n.QName}}
			if err := collectNoneEdits(schema, p, n, &edits); err != nil {
				return nil, err
			}
		}
		return edits, nil
	default:
		return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("unknown default-operation %q", defaultOp.String()))
	}
}

func hasExplicitOp(n *model.Node) bool {
	if n == nil {
		return false
	}
	if n.Op != model.OpNone {
		return true
	}
	switch n.Kind {
	case model.NodeLeafList:
		for _, op := range n.ValueOps {
			if op != model.OpNone {
				return true
			}
		}
	case model.NodeList:
		for _, e := range n.Entries {
			if hasExplicitOp(e) {
				return true
			}
		}
	case model.NodeContainer, model.NodeListEntry:
		for _, c := range n.Children {
			if hasExplicitOp(c) {
				return true
			}
		}
	}
	return false
}

// collectNoneEdits recurses through payload nodes and emits edits. path is the
// full path to n (for list-entry nodes it already carries the entry keys).
func collectNoneEdits(schema *model.Schema, path model.Path, n *model.Node, out *[]model.Edit) error {
	if n == nil {
		return nil
	}
	if n.Op != model.OpNone {
		if n.Kind == model.NodeList && len(n.Entries) > 0 {
			listDef := resolveDefByPath(schema, path)
			if listDef == nil {
				listDef = n.Def
			}
			for _, e := range n.Entries {
				ep, err := entryPath(schema, path, listDef, e)
				if err != nil {
					return err
				}
				*out = append(*out, model.Edit{Path: ep, Op: n.Op, Node: e})
			}
			return nil
		}
		*out = append(*out, model.Edit{Path: path, Op: n.Op, Node: n})
		return nil
	}

	switch n.Kind {
	case model.NodeList:
		listDef := resolveDefByPath(schema, path)
		if listDef == nil {
			listDef = n.Def
		}
		for _, e := range n.Entries {
			if !hasExplicitOp(e) {
				continue
			}
			ep, err := entryPath(schema, path, listDef, e)
			if err != nil {
				return err
			}
			if err := collectNoneEdits(schema, ep, e, out); err != nil {
				return err
			}
		}
	case model.NodeContainer, model.NodeListEntry:
		def := n.Def
		if def == nil {
			def = resolveDefByPath(schema, path)
		}
		for _, c := range orderedChildNodes(schema, def, n) {
			if !hasExplicitOp(c) {
				continue
			}
			cp := appendPath(path, model.PathStep{QName: c.QName})
			if err := collectNoneEdits(schema, cp, c, out); err != nil {
				return err
			}
		}
	case model.NodeLeafList:
		if n.Op == model.OpNone {
			for _, op := range n.ValueOps {
				if op != model.OpNone {
					*out = append(*out, model.Edit{Path: path, Op: model.OpMerge, Node: n})
					return nil
				}
			}
		}
	}
	return nil
}

// entryPath replaces the trailing list collection step of listPath with the
// keyed step for one entry (or appends it when listPath does not end in the
// list step).
func entryPath(schema *model.Schema, listPath model.Path, listDef *model.SchemaNode, entry *model.Node) (model.Path, error) {
	if listDef == nil {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			fmt.Sprintf("cannot resolve list schema for %s", listPath))
	}
	if len(listDef.Keys) == 0 {
		return replaceListStep(listPath, model.PathStep{QName: listDef.QName}), nil
	}
	keys := make([]model.KeyValue, 0, len(listDef.Keys))
	for _, kq := range listDef.Keys {
		keyDef := listDef.Child(kq)
		if keyDef == nil {
			keyDef = &model.SchemaNode{QName: kq}
		}
		kc := entry.Child(kq)
		if kc == nil {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
				fmt.Sprintf("list %s entry is missing key %s", listDef.QName, kq)).
				WithPath(listPath.String())
		}
		if kc.Kind != model.NodeLeaf || keyDef.Type == nil {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("list %s key %s is not a leaf value", listDef.QName, kq)).
				WithPath(listPath.String())
		}
		v, verr := value.Parse(schema, keyDef.Type, kc.Value.Str)
		if verr != nil {
			return nil, verr.WithPath(listPath.String())
		}
		keys = append(keys, model.KeyValue{QName: keyDef.QName, Value: v})
	}
	return replaceListStep(listPath, model.PathStep{QName: listDef.QName, Keys: keys}), nil
}

func replaceListStep(p model.Path, step model.PathStep) model.Path {
	if len(p) > 0 && p[len(p)-1].QName == step.QName {
		out := p.Clone()
		out[len(out)-1] = step
		return out
	}
	return appendPath(p, step)
}

func appendPath(p model.Path, steps ...model.PathStep) model.Path {
	out := make(model.Path, len(p), len(p)+len(steps))
	copy(out, p)
	return append(out, steps...)
}

func resolveDefByPath(schema *model.Schema, path model.Path) *model.SchemaNode {
	if schema == nil || len(path) == 0 {
		return nil
	}
	def := schema.RootData(path[0].QName)
	if def == nil {
		return nil
	}
	for _, st := range path[1:] {
		if def == nil {
			return nil
		}
		def = def.Child(st.QName)
	}
	return def
}

func orderedRootNodes(schema *model.Schema, root *model.Node) []*model.Node {
	if root == nil || len(root.Children) == 0 {
		return nil
	}
	var defs []*model.SchemaNode
	if schema != nil {
		defs = schema.Data
	}
	return orderedChildNodes(schema, &model.SchemaNode{Children: defs}, root)
}

func orderedChildNodes(schema *model.Schema, def *model.SchemaNode, node *model.Node) []*model.Node {
	if node == nil || len(node.Children) == 0 {
		return nil
	}
	var defs []*model.SchemaNode
	if def != nil {
		collectDataDefs(def, &defs)
	}
	out := make([]*model.Node, 0, len(node.Children))
	seen := make(map[model.QName]bool, len(node.Children))
	for _, d := range defs {
		if c := node.Children[d.QName]; c != nil && !seen[d.QName] {
			out = append(out, c)
			seen[d.QName] = true
		}
	}
	if len(seen) == len(node.Children) {
		return out
	}
	var extra []*model.Node
	for q, c := range node.Children {
		if !seen[q] {
			extra = append(extra, c)
		}
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i].QName.String() < extra[j].QName.String() })
	return append(out, extra...)
}

func collectDataDefs(def *model.SchemaNode, out *[]*model.SchemaNode) {
	if def == nil {
		return
	}
	for _, c := range def.Children {
		switch c.Kind {
		case model.SchemaChoice, model.SchemaCase:
			collectDataDefs(c, out)
		default:
			if c.Kind.IsData() {
				*out = append(*out, c)
			}
		}
	}
}
