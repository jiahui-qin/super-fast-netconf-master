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

// Load loads the embedded standard model set plus every *.yang file found
// (recursively) in dirs, resolves imports/revisions, applies groupings,
// augments and deviations, and compiles the schema. A module in dirs replaces
// an embedded module with the same name and revision.
//
// TODO(YANG milestone): implement. The stub keeps the signature stable.
func (r *Registry) Load(dirs ...string) error { return ErrNotImplemented }
