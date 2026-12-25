package netconf

import "lighty-go/internal/model"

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
// Contract:
//   - tree is decoded with api.DecodeOptions{Wrapper: true, EditAttrs: true} so
//     every payload node carries Def, Node.Op == OpNone when no nc:operation
//     attribute was present, and the explicit operation otherwise. remove is
//     supported in MVP (OpRemove, missing target is a no-op).
//   - DefaultMerge / DefaultReplace: emit one edit per top-level payload node
//     with Edit.Path = that node's path (no keys), Edit.Op = OpMerge/OpReplace,
//     Edit.Node = payload subtree. Datastore resolves inherited per-node ops.
//   - DefaultNone: walk the tree; a node with effective op (own Node.Op, else
//     inherited from an ancestor that had an explicit op) is emitted as a
//     path-addressed edit. Nodes with no explicit op and no explicit-op
//     ancestor are skipped (except a leaf-list node that has any explicit
//     per-value ValueOps entry: it is emitted at the leaf-list path with
//     Edit.Op = OpMerge and Node.Op = OpNone so the ValueOps apply). Paths
//     through list entries are built from schema keys read from the entry
//     payload (missing/invalid key is missing-element or invalid-value). A
//     list node with an explicit op and entries emits per-entry edits (or the
//     list path for an empty list delete/replace).
//   - Leaf-list payloads: codec aggregates repeated XML leaf-list elements
//     into one NodeLeafList with Values + parallel ValueOps (per-element
//     nc:operation); EditsFromTree passes the node through unchanged for
//     merge/replace roots so per-value create/delete/remove/merge operations
//     are preserved (docs/ARCH.md §6.2/§7.1).
//   - Payload nodes are not mutated.
//
// Status: foundation stub (W4 implements; tests listed in docs/ARCH.md §12.1).
func EditsFromTree(schema *model.Schema, tree *model.Tree, defaultOp DefaultOperation) ([]model.Edit, error) {
	return nil, ErrNotImplemented
}
