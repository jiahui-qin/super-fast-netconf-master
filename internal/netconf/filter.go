package netconf

import "lighty-go/internal/model"

// ParseSubtreeFilter parses the raw XML of a NETCONF <filter type="subtree">
// element (RFC 6241 §6.1) into a tolerant model.SubtreeFilter tree.
//
// This is a NETCONF-specific, permissive filter parser owned by W4; it MUST
// NOT go through api.Codec.DecodeTree/DecodeNode (strict data decoders that
// reject empty numeric leaves as invalid-value and schema-unknown elements as
// unknown-element). Contract (docs/ARCH.md §9.1, model.SubtreeFilter):
//   - filter root attributes: type="subtree" (default when absent) is accepted;
//     type="xpath" -> operation-not-supported (no xpath capability); select or
//     other unknown attributes -> invalid-value; xmlns declarations ignored.
//   - elements become model.SubtreeFilter nodes with QName resolved from the
//     in-scope xmlns prefix/default namespace. An element bound to a namespace
//     not matching any loaded module, or an element absent from the schema, is
//     kept as a filter node that matches nothing (NOT an error).
//   - empty leaf <name/> -> HasContent=false selection/presence match;
//     text-only element -> HasContent=true content match (raw text, no trim);
//     element with child elements -> containment; element with both text and
//     children -> invalid-value.
//   - an empty filter root (no children) selects all data.
//
// Status: foundation stub (W4 implements; tests listed in docs/ARCH.md §12.1).
func ParseSubtreeFilter(data []byte) (*model.SubtreeFilter, error) {
	return nil, ErrNotImplemented
}
