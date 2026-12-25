// Package yang owns YANG 1.0/1.1 lexing, parsing, module loading (embedded
// standard models plus external directories), dependency resolution and
// schema compilation into *model.Schema. It implements api.SchemaProvider.
//
// Ownership: internal/yang is the only package that may construct or mutate
// schema nodes during compilation. After Load returns, *model.Schema is
// treated as immutable by every other package.
//
// Status: foundation stub. Parsing and compilation are implemented in the
// subsequent YANG milestone; see docs/ARCH.md.
package yang

import (
	"errors"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("yang: not implemented (foundation stub)")

// Registry holds the compiled schema of loaded YANG modules.
type Registry struct {
	schema *model.Schema
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{schema: &model.Schema{
		ModuleIndex:       map[string]*model.Module{},
		DataIndex:         map[model.QName]*model.SchemaNode{},
		RPCIndex:          map[model.QName]*model.SchemaNode{},
		NotificationIndex: map[model.QName]*model.SchemaNode{},
		IdentityIndex:     map[model.QName]*model.Identity{},
	}}
}

var _ api.SchemaProvider = (*Registry)(nil)

// Schema returns the compiled schema. The returned value is immutable once
// Load succeeds.
func (r *Registry) Schema() *model.Schema { return r.schema }

// Load loads the embedded model set (models/std + models/examples) plus every
// *.yang file found (recursively) in dirs, resolves imports and revisions,
// applies groupings/uses/refine and augments, and compiles the schema.
//
// Revision algorithm (docs/ARCH.md §7.2; models/README.md):
//   - candidates are keyed by (name, revision): a dir file overrides the
//     embedded file with the same key; two dir files with the same key fail
//     listing both paths;
//   - exactly one active revision per module name is compiled; selection is a
//     fixed point: explicit import revision-date pins the revision, otherwise
//     the latest candidate revision; conflicting pins or missing pinned
//     revisions fail naming the importers; unselected revisions are ignored.
//
// Compiler obligations (contract; docs/ARCH.md §4.2/§7.2): set
// Type.LeafRefTarget for every leafref and normalize Type.LeafRefPath with
// internal/value.ParseLeafRefPath (relative paths must start with "../");
// precompile Pattern.Re (RE2, anchored); populate Module.Features with every
// declared feature name sorted (MVP does not prune by if-feature); compile
// ordered-by into SchemaNode.OrderedBy; normalize SchemaNode.Default/
// HasDefault/Defaults to canonical lexical values via
// internal/value.ParseDefault(schema, t, moduleName, prefixes, lexical),
// where prefixes is the module's YANG prefix->module map (own prefix plus
// imports). Thus `default ethernet` and `default exsys:ethernet` both become
// "example-system:ethernet" and `default if:eth` resolves the import prefix;
// accept and structurally retain P1 statements used by embedded models
// (action, feature, must, when, anydata, leaf-list/choice default,
// require-instance false, unique, ordered-by, relative and absolute augment);
// tolerate unknown extensions. internal/yang may import internal/value.
//
// TODO(YANG milestone): implement. The stub keeps the signature stable.
func (r *Registry) Load(dirs ...string) error { return ErrNotImplemented }
