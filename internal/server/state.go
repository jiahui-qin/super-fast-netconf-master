package server

import (
	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// stateProvider is the MVP implementation of api.StateProvider. It is the
// single owner for synthesized state data:
//
//	ietf-yang-library:yang-library               (MVP, RFC 8525)
//	ietf-netconf-monitoring:netconf-state         (MVP subset: capabilities, schemas)
//	ietf-restconf-monitoring:restconf-state       (P1)
//
// Field ownership (docs/ARCH.md §9.4):
//   - internal/yang / models/std (W1+W7): Module metadata (Name, Revision,
//     Namespace, Features, Deviations, Source, SHA256) and the ietf-yang-library
//     / ietf-netconf-monitoring YANG models.
//   - internal/server (W6, this file): assembles the immutable synthesized
//     state tree from schema metadata and runtime capabilities.
//   - internal/netconf (W4): specifies netconf-state fields it serves and adds
//     dynamic session data (P1) by wrapping the provider if needed; exposes
//     yang-library/netconf-state through <get>. netconf-state/capabilities
//     MUST be generated with netconf.Capabilities(schema) — the same function
//     hello uses — never duplicated in this package.
//   - ietf-yang-library's datastore list uses ietf-datastores identities
//     (ds:running/candidate/startup); models/std must include
//     ietf-datastores@2018-02-14.
//   - internal/restconf (W5): exposes the same tree at
//     /restconf/data/ietf-yang-library:yang-library and
//     /restconf/data/ietf-netconf-monitoring:netconf-state, filtered by content.
//
// M4/G3 wiring implements State(); the foundation stub returns an empty
// immutable tree (no state data yet).
type stateProvider struct {
	schema *model.Schema
}

// NewStateProvider returns the runtime StateProvider for schema.
func NewStateProvider(schema *model.Schema) api.StateProvider {
	return &stateProvider{schema: schema}
}

var _ api.StateProvider = (*stateProvider)(nil)

// State returns an immutable synthesized state tree. Foundation stub: empty.
func (p *stateProvider) State() *model.Tree {
	return model.NewTree()
}
