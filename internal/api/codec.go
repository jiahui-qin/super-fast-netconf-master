package api

import "lighty-go/internal/model"

// DecodeOptions adjusts Codec decoding.
type DecodeOptions struct {
	// Wrapper applies to XML only: the document's single root element is an
	// envelope (for example NETCONF <config> or <data>) and its children are
	// decoded as the top-level children of the result. Wrapper is false for
	// single-resource documents (RESTCONF bodies).
	Wrapper bool
}

// EncodeOptions adjusts Codec encoding.
type EncodeOptions struct {
	// Pretty indents XML/JSON output.
	Pretty bool
	// NoWrapper applies to nodes whose Def is SchemaInput or SchemaOutput:
	// emit their parameter children directly instead of wrapping them in an
	// <input>/<output> element (JSON "module:input"/"module:output"). This is
	// the NETCONF RPC form; RESTCONF uses the wrapper (default).
	NoWrapper bool
	// Content restricts output to config-only, non-config-only, or all nodes.
	Content model.ContentFilter
	// WithDefaults selects RFC 6243 default handling:
	// "" (server default: explicit), "explicit", "trim", "report-all",
	// "report-all-tagged" (P1; implementations may support only "explicit").
	WithDefaults string
}

// Codec converts between YANG-modeled XML (RFC 7950) / JSON (RFC 7951)
// documents and model trees. Implemented by internal/codec; it holds the
// compiled schema and is safe for concurrent use.
//
// Naming rules: a Node's Def identifies its schema node. XML uses the module
// namespace; JSON uses RFC 7951 module-name qualification at document top level
// and when the module differs from the parent. Choice/case names never appear
// on the wire.
type Codec interface {
	// DecodeTree decodes a complete data document into a tree.
	// XML: with Wrapper=true the root element is an envelope and its children
	// are top-level data nodes; with Wrapper=false the root element is the
	// single top-level data node. JSON: object members are top-level nodes.
	DecodeTree(data []byte, enc model.Encoding, opts DecodeOptions) (*model.Tree, error)

	// EncodeTree encodes tree as a data document. JSON is one object; XML is
	// a sequence of top-level elements (a fragment; the caller adds protocol
	// envelopes such as <data> or <config>).
	EncodeTree(tree *model.Tree, enc model.Encoding, opts EncodeOptions) ([]byte, error)

	// DecodeNode decodes one document whose root node is described by def.
	// This is used for RESTCONF resource bodies, RPC/action input (def is the
	// RPC/Action node for NETCONF, or its SchemaInput for RESTCONF) and
	// notification payloads (def is the SchemaNotification node).
	// Wrapper is ignored; the document root must correspond to def.
	DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts DecodeOptions) (*model.Node, error)

	// EncodeNode encodes node as a document with its own root element/member.
	// For Def.Kind SchemaInput/SchemaOutput the root is <input>/<output>
	// unless opts.NoWrapper is set. For a SchemaNotification it is the
	// notification element; for data nodes it is the node's QName.
	EncodeNode(node *model.Node, enc model.Encoding, opts EncodeOptions) ([]byte, error)

	// EncodeErrors encodes errs as an RFC 8040 error document
	// (ietf-restconf:errors). NETCONF builds its own <rpc-error> elements.
	EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error)
}
