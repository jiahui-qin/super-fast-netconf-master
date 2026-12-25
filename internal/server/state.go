package server

import (
	"sync"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/netconf"
	"lighty-go/internal/value"
)

// stateProvider is the MVP implementation of api.StateProvider: it synthesizes
// the read-only operational state trees from compiled schema metadata
// (docs/ARCH.md §7.3):
//
//	ietf-yang-library:yang-library        module-set/module, schema, datastore, content-id
//	ietf-netconf-monitoring:netconf-state capabilities, schemas
//
// State data is never written to the configuration datastores. Nodes carry Def
// pointers to the compiled schema and canonical values parsed by
// internal/value. The tree is built once (schema is immutable after load) and
// returned on every State call.
//
// Field ownership: netconf-state/capabilities comes from netconf.Capabilities,
// the same function NETCONF hello uses, so hello and state cannot drift. The
// datastore list uses ietf-datastores identities (ds:running/candidate/startup)
// and therefore requires ietf-datastores in models/std. restconf-state is P1.
type stateProvider struct {
	schema *model.Schema
	once   sync.Once
	tree   *model.Tree
}

// NewStateProvider returns the runtime StateProvider for schema. A nil schema
// yields an empty state tree.
func NewStateProvider(schema *model.Schema) api.StateProvider {
	return &stateProvider{schema: schema}
}

var _ api.StateProvider = (*stateProvider)(nil)

// State returns the immutable synthesized state tree.
func (p *stateProvider) State() *model.Tree {
	if p == nil {
		return model.NewTree()
	}
	p.once.Do(func() { p.tree = p.build() })
	return p.tree
}

const (
	modYangLibrary       = "ietf-yang-library"
	modNetconfMonitoring = "ietf-netconf-monitoring"
	modDatastores        = "ietf-datastores"

	// Arbitrary names of the single synthesized module-set and schema.
	stateModuleSetName = "lighty"
	stateSchemaName    = "lighty"
)

func (p *stateProvider) build() *model.Tree {
	tree := model.NewTree()
	if p.schema == nil || tree.Root == nil {
		return tree
	}
	p.addYangLibrary(tree.Root)
	p.addNetconfState(tree.Root)
	return tree
}

func stateQName(module, name string) model.QName {
	return model.QName{Module: module, Name: name}
}

// --- ietf-yang-library:yang-library (RFC 8525) ---

func (p *stateProvider) addYangLibrary(root *model.Node) {
	def := p.schema.RootData(stateQName(modYangLibrary, "yang-library"))
	if def == nil || def.Kind != model.SchemaContainer {
		return
	}
	yl := newStateContainer(def)

	// module-set list: one entry describing every loaded module.
	if msDef := def.Child(stateQName(modYangLibrary, "module-set")); msDef != nil && msDef.Kind == model.SchemaList {
		ms := newStateList(msDef)
		if entry := p.moduleSetEntry(msDef); entry != nil {
			ms.Entries = []*model.Node{entry}
		}
		yl.Children[ms.QName] = ms
	}

	// schema list: one schema referencing the single module-set.
	if sDef := def.Child(stateQName(modYangLibrary, "schema")); sDef != nil && sDef.Kind == model.SchemaList {
		sl := newStateList(sDef)
		entry := newStateEntry(sDef)
		if addStateLeaf(p.schema, entry, sDef.Child(stateQName(modYangLibrary, "name")), stateSchemaName) {
			addStateLeafList(p.schema, entry, sDef.Child(stateQName(modYangLibrary, "module-set")), []string{stateModuleSetName})
			sl.Entries = append(sl.Entries, entry)
		}
		yl.Children[sl.QName] = sl
	}

	// datastore list: running, candidate, startup as ietf-datastores identities.
	if dDef := def.Child(stateQName(modYangLibrary, "datastore")); dDef != nil && dDef.Kind == model.SchemaList {
		dl := newStateList(dDef)
		nameDef := dDef.Child(stateQName(modYangLibrary, "name"))
		schemaDef := dDef.Child(stateQName(modYangLibrary, "schema"))
		for _, ds := range []string{"running", "candidate", "startup"} {
			entry := newStateEntry(dDef)
			if !addStateLeaf(p.schema, entry, nameDef, modDatastores+":"+ds) {
				continue
			}
			addStateLeaf(p.schema, entry, schemaDef, stateSchemaName)
			dl.Entries = append(dl.Entries, entry)
		}
		yl.Children[dl.QName] = dl
	}

	// content-id: mandatory; ModuleSetID changes whenever the module set does.
	addStateLeaf(p.schema, yl, def.Child(stateQName(modYangLibrary, "content-id")), p.schema.ModuleSetID)

	root.Children[yl.QName] = yl
}

func (p *stateProvider) moduleSetEntry(msDef *model.SchemaNode) *model.Node {
	entry := newStateEntry(msDef)
	if !addStateLeaf(p.schema, entry, msDef.Child(stateQName(modYangLibrary, "name")), stateModuleSetName) {
		return nil
	}
	modListDef := msDef.Child(stateQName(modYangLibrary, "module"))
	if modListDef == nil || modListDef.Kind != model.SchemaList {
		return entry
	}
	ml := newStateList(modListDef)
	for _, m := range p.schema.Modules {
		if m == nil || m.Name == "" {
			continue
		}
		if me := p.moduleEntry(modListDef, m); me != nil {
			ml.Entries = append(ml.Entries, me)
		}
	}
	entry.Children[ml.QName] = ml
	return entry
}

func (p *stateProvider) moduleEntry(listDef *model.SchemaNode, m *model.Module) *model.Node {
	entry := newStateEntry(listDef)
	if !addStateLeaf(p.schema, entry, listDef.Child(stateQName(modYangLibrary, "name")), m.Name) {
		return nil
	}
	// revision is not instantiated when the module has no revision statement.
	if m.Revision != "" {
		addStateLeaf(p.schema, entry, listDef.Child(stateQName(modYangLibrary, "revision")), m.Revision)
	}
	addStateLeaf(p.schema, entry, listDef.Child(stateQName(modYangLibrary, "namespace")), m.Namespace)
	if len(m.Features) > 0 {
		addStateLeafList(p.schema, entry, listDef.Child(stateQName(modYangLibrary, "feature")), m.Features)
	}
	if len(m.Deviations) > 0 {
		addStateLeafList(p.schema, entry, listDef.Child(stateQName(modYangLibrary, "deviation")), m.Deviations)
	}
	return entry
}

// --- ietf-netconf-monitoring:netconf-state (RFC 6022, MVP subset) ---

func (p *stateProvider) addNetconfState(root *model.Node) {
	def := p.schema.RootData(stateQName(modNetconfMonitoring, "netconf-state"))
	if def == nil || def.Kind != model.SchemaContainer {
		return
	}
	ns := newStateContainer(def)

	// capabilities/capability: the exact list advertised in the NETCONF hello.
	if capDef := def.Child(stateQName(modNetconfMonitoring, "capabilities")); capDef != nil && capDef.Kind == model.SchemaContainer {
		c := newStateContainer(capDef)
		llDef := capDef.Child(stateQName(modNetconfMonitoring, "capability"))
		if llDef != nil && llDef.Kind == model.SchemaLeafList {
			caps := netconf.Capabilities(p.schema)
			vals := make([]model.Value, 0, len(caps))
			for _, cap := range caps {
				if v, err := value.Parse(p.schema, llDef.Type, cap); err == nil {
					vals = append(vals, v)
				}
			}
			ll := model.NewLeafList(llDef.QName, vals...)
			ll.Def = llDef
			c.Children[ll.QName] = ll
		}
		ns.Children[c.QName] = c
	}

	// schemas/schema: one entry per loaded module in YANG format.
	if schemasDef := def.Child(stateQName(modNetconfMonitoring, "schemas")); schemasDef != nil && schemasDef.Kind == model.SchemaContainer {
		sc := newStateContainer(schemasDef)
		if slDef := schemasDef.Child(stateQName(modNetconfMonitoring, "schema")); slDef != nil && slDef.Kind == model.SchemaList {
			list := newStateList(slDef)
			for _, m := range p.schema.Modules {
				if m == nil || m.Name == "" {
					continue
				}
				entry := newStateEntry(slDef)
				if !addStateLeaf(p.schema, entry, slDef.Child(stateQName(modNetconfMonitoring, "identifier")), m.Name) {
					continue
				}
				addStateLeaf(p.schema, entry, slDef.Child(stateQName(modNetconfMonitoring, "version")), m.Revision)
				if !addStateLeaf(p.schema, entry, slDef.Child(stateQName(modNetconfMonitoring, "format")), modNetconfMonitoring+":yang") {
					continue
				}
				addStateLeaf(p.schema, entry, slDef.Child(stateQName(modNetconfMonitoring, "namespace")), m.Namespace)
				if locDef := slDef.Child(stateQName(modNetconfMonitoring, "location")); locDef != nil && locDef.Kind == model.SchemaLeafList {
					if v, err := value.Parse(p.schema, locDef.Type, "NETCONF"); err == nil {
						ll := model.NewLeafList(locDef.QName, v)
						ll.Def = locDef
						entry.Children[ll.QName] = ll
					}
				}
				list.Entries = append(list.Entries, entry)
			}
			sc.Children[list.QName] = list
		}
		ns.Children[sc.QName] = sc
	}

	root.Children[ns.QName] = ns
}

// --- node helpers ---

func newStateContainer(def *model.SchemaNode) *model.Node {
	n := model.NewContainer(def.QName)
	n.Def = def
	return n
}

func newStateList(def *model.SchemaNode) *model.Node {
	n := model.NewList(def.QName)
	n.Def = def
	return n
}

func newStateEntry(listDef *model.SchemaNode) *model.Node {
	n := model.NewListEntry(listDef.QName)
	n.Def = listDef
	return n
}

// addStateLeaf parses lexical with the leaf's schema type and adds it to
// parent. It returns false (and adds nothing) when def is missing/not a leaf or
// the value does not match the schema (for example a hand-built partial schema
// lacking the base identities).
func addStateLeaf(schema *model.Schema, parent *model.Node, def *model.SchemaNode, lexical string) bool {
	if def == nil || def.Kind != model.SchemaLeaf {
		return false
	}
	v, err := value.Parse(schema, def.Type, lexical)
	if err != nil {
		return false
	}
	leaf := model.NewLeaf(def.QName, v)
	leaf.Def = def
	parent.Children[leaf.QName] = leaf
	return true
}

// addStateLeafList parses each lexical value with the leaf-list's schema type
// and adds the leaf-list to parent. Values that do not match the schema are
// skipped.
func addStateLeafList(schema *model.Schema, parent *model.Node, def *model.SchemaNode, lexicals []string) {
	if def == nil || def.Kind != model.SchemaLeafList {
		return
	}
	vals := make([]model.Value, 0, len(lexicals))
	for _, lexical := range lexicals {
		if v, err := value.Parse(schema, def.Type, lexical); err == nil {
			vals = append(vals, v)
		}
	}
	ll := model.NewLeafList(def.QName, vals...)
	ll.Def = def
	parent.Children[ll.QName] = ll
}
