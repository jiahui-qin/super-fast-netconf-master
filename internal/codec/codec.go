// Package codec implements YANG-modeled XML (RFC 7950) and JSON (RFC 7951)
// encoding and decoding between wire documents and model trees, including
// type-aware value parsing/formatting, identityref/instance-identifier prefix
// handling, union selection, default handling and the RFC 8040 error document.
// It implements api.Codec.
//
// Scalar handling MUST delegate to internal/value (Parse/ParseJSON/Validate);
// this package never reimplements type rules. NETCONF edit operation
// attributes are decoded only when api.DecodeOptions.EditAttrs is set.
//
// Status: foundation stub.
package codec

import (
	"errors"
	"io"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// ErrNotImplemented is returned by foundation stubs.
var ErrNotImplemented = errors.New("codec: not implemented (foundation stub)")

// Codec encodes and decodes documents against a compiled schema. It is safe
// for concurrent use.
type Codec struct {
	schema *model.Schema
}

// New returns a Codec bound to schema.
func New(schema *model.Schema) *Codec { return &Codec{schema: schema} }

var _ api.Codec = (*Codec)(nil)

// DecodeTree decodes a data document into a tree.
func (c *Codec) DecodeTree(data []byte, enc model.Encoding, opts api.DecodeOptions) (*model.Tree, error) {
	return nil, ErrNotImplemented
}

// EncodeTree encodes tree as a data document.
func (c *Codec) EncodeTree(tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return nil, ErrNotImplemented
}

// DecodeNode decodes a document rooted at def.
func (c *Codec) DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, error) {
	return nil, ErrNotImplemented
}

// EncodeNode encodes node as a standalone document.
func (c *Codec) EncodeNode(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return nil, ErrNotImplemented
}

// EncodeErrors encodes errs as an RFC 8040 error document.
func (c *Codec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	return nil, ErrNotImplemented
}

// AppendTree appends the encoded tree document to dst.
func (c *Codec) AppendTree(dst []byte, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return nil, ErrNotImplemented
}

// AppendNode appends the encoded node document to dst.
func (c *Codec) AppendNode(dst []byte, node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	return nil, ErrNotImplemented
}

// EncodeTreeTo writes the encoded tree document to w.
func (c *Codec) EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) error {
	return ErrNotImplemented
}

// EncodeNodeTo writes the encoded node document to w.
func (c *Codec) EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts api.EncodeOptions) error {
	return ErrNotImplemented
}
