package model

// SubtreeFilter is a parsed RFC 6241 §6.1 NETCONF subtree filter node.
//
// It is intentionally separate from Node: a subtree filter is tolerant of
// schema-unknown elements and has "no content" selection semantics, so it MUST
// NOT be decoded through api.Codec.DecodeTree/DecodeNode (which are strict
// data decoders that reject empty numeric leaves and unknown elements).
// internal/netconf parses the raw XML of a <filter type="subtree"> element
// into this representation (W4); see docs/ARCH.md §9.1.
//
// Node classification (RFC 6241 §6.2):
//   - Selection node: no children and no content (HasContent==false,
//     len(Children)==0). A leaf/leaf-list selection matches any present value
//     (presence match, including an empty <leaf/> in the filter); a
//     container/list selection selects the node and all its children.
//   - Content match node: HasContent==true and no children. Matches when the
//     data node's value equals Content (compared after internal/value.Parse
//     canonicalization against the schema type; an unparsable or type-invalid
//     filter content simply does not match — it is not an error).
//   - Containment node: !HasContent and len(Children)>0. Matches when the data
//     node exists and (at least) the listed children match; for list nodes the
//     filter children (typically key content-match nodes) filter entries.
//
// Filter nodes whose QName.Module is not a loaded module (unknown namespace
// that is still well-formed XML, or an element absent from the schema) simply
// match nothing; filter parsing must not fail with unknown-element /
// unknown-namespace. Unbound XML prefixes are malformed XML (malformed-message).
//
// The virtual filter root has a zero QName and holds the top-level filter
// nodes in Children; an empty root Children means "select all" (no filter).
type SubtreeFilter struct {
	QName      QName
	HasContent bool
	Content    string
	Children   []*SubtreeFilter
}

// IsSelection reports whether f is a selection node (no content, no children).
func (f *SubtreeFilter) IsSelection() bool {
	return f != nil && !f.HasContent && len(f.Children) == 0
}

// IsContentMatch reports whether f is a content match node.
func (f *SubtreeFilter) IsContentMatch() bool {
	return f != nil && f.HasContent
}

// IsContainment reports whether f is a containment node.
func (f *SubtreeFilter) IsContainment() bool {
	return f != nil && !f.HasContent && len(f.Children) > 0
}
