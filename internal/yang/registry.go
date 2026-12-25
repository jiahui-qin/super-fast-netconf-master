// Package yang owns YANG 1.0/1.1 lexing, parsing, module loading (embedded
// standard models plus external directories), dependency resolution and
// schema compilation into *model.Schema. It implements api.SchemaProvider.
//
// Ownership: internal/yang is the only package that may construct or mutate
// schema nodes during compilation. After Load returns, *model.Schema is
// treated as immutable by every other package.
package yang

import (
	"errors"
	"sort"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// ErrNotImplemented is kept for source compatibility with the foundation
// skeleton; Load no longer returns it.
var ErrNotImplemented = errors.New("yang: not implemented (foundation stub)")

// Registry holds the compiled schema of loaded YANG modules.
type Registry struct {
	schema     *model.Schema
	extensions map[model.QName]*Extension
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		extensions: map[model.QName]*Extension{},
		schema: &model.Schema{
			ModuleIndex:       map[string]*model.Module{},
			DataIndex:         map[model.QName]*model.SchemaNode{},
			RPCIndex:          map[model.QName]*model.SchemaNode{},
			NotificationIndex: map[model.QName]*model.SchemaNode{},
			IdentityIndex:     map[model.QName]*model.Identity{},
		},
	}
}

var _ api.SchemaProvider = (*Registry)(nil)

// Schema returns the compiled schema. The returned value is immutable once
// Load succeeds.
func (r *Registry) Schema() *model.Schema { return r.schema }

// Extension returns the declared extension with QName q, or nil.
func (r *Registry) Extension(q model.QName) *Extension {
	if r == nil {
		return nil
	}
	return r.extensions[q]
}

// Extensions returns all declared extensions sorted by QName.
func (r *Registry) Extensions() []*Extension {
	if r == nil || len(r.extensions) == 0 {
		return nil
	}
	out := make([]*Extension, 0, len(r.extensions))
	for _, e := range r.extensions {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].QName, out[j].QName
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Name < b.Name
	})
	return out
}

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
// internal/value.ParseDefault(schema, t, moduleName, prefixes, lexical).
func (r *Registry) Load(dirs ...string) error {
	// Parse directory units first so embedded files that are byte-identical
	// to a directory override can be skipped instead of parsed twice. When no
	// directory is supplied the embedded set is loaded as before.
	dirUnits, err := loadDirUnits(dirs)
	clearPrefEntries()
	if err != nil {
		return err
	}
	var skip map[string]struct{}
	if len(dirUnits) > 0 {
		skip = make(map[string]struct{}, len(dirUnits))
		for _, u := range dirUnits {
			skip[unitKey(u.kind, u.name, u.revision)] = struct{}{}
		}
	}
	units, err := loadEmbeddedUnits(skip)
	if err != nil {
		return err
	}
	units = append(units, dirUnits...)
	mods, subs, err := buildCandidates(units)
	if err != nil {
		return err
	}
	active, subsFor, err := selectActive(mods, subs)
	if err != nil {
		return err
	}
	c := newCompiler()
	if err := c.buildModules(active, subsFor); err != nil {
		return err
	}
	if err := c.buildBaseTrees(); err != nil {
		return err
	}
	if err := c.applyAugments(); err != nil {
		return err
	}
	if err := c.buildIndexes(); err != nil {
		return err
	}
	if err := c.resolveLeafRefs(); err != nil {
		return err
	}
	if err := c.normalizeDefaults(); err != nil {
		return err
	}
	if err := c.validateSemantics(); err != nil {
		return err
	}
	c.computeModuleSetID()
	r.schema = c.schema
	r.extensions = c.extensions
	return nil
}
