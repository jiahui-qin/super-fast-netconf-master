// Package codec implements YANG-modeled XML (RFC 7950) and JSON (RFC 7951)
// encoding and decoding between wire documents and model trees, including
// type-aware value parsing/formatting, identityref/instance-identifier prefix
// handling, union selection, default handling and the RFC 8040 error document.
// It implements api.Codec.
//
// Scalar handling is delegated to internal/value (Parse/ParseJSON/Validate);
// this package never reimplements type rules. NETCONF edit operation
// attributes are decoded only when api.DecodeOptions.EditAttrs is set.
package codec

import (
	"io"
	"os"
	"sort"
	"sync"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// Codec encodes and decodes documents against a compiled schema. It is safe
// for concurrent use: all caches are immutable after New.
type Codec struct {
	schema          *model.Schema
	modByName       map[string]*model.Module
	modByNS         map[string]*model.Module
	kids            map[*model.SchemaNode]*childOrder
	kidsOnce        sync.Once
	modOnce         sync.Once
	disableDocCache bool
}

// childOrderFor returns the precomputed ordered data children for def,
// building the schema-wide index on first use so startup does not pay for it
// when the codec is constructed but never encodes.
func (c *Codec) childOrderFor(def *model.SchemaNode) *childOrder {
	if c == nil || def == nil {
		return nil
	}
	c.kidsOnce.Do(c.buildChildOrders)
	return c.kids[def]
}

// childOrder is the flattened, declaration-ordered list of direct data
// children of a schema node (looking through choice/case). It lets encoders
// visit a compiled tree's children in schema order without hashing QNames or
// re-walking the schema on every node.
type childOrder struct {
	children []*model.SchemaNode
}

func (co *childOrder) indexOf(d *model.SchemaNode) int {
	for i, sd := range co.children {
		if sd == d {
			return i
		}
	}
	return -1
}

func buildChildOrder(def *model.SchemaNode) *childOrder {
	if def == nil || len(def.Children) == 0 {
		return nil
	}
	var list []*model.SchemaNode
	seenQ := map[model.QName]bool{}
	var walk func([]*model.SchemaNode) bool
	walk = func(nodes []*model.SchemaNode) bool {
		for _, sd := range nodes {
			if sd == nil {
				continue
			}
			switch sd.Kind {
			case model.SchemaChoice, model.SchemaCase:
				if !walk(sd.Children) {
					return false
				}
			case model.SchemaInput, model.SchemaOutput:
				continue
			default:
				if !sd.Kind.IsData() {
					continue
				}
				if seenQ[sd.QName] {
					// Ambiguous hand-built schema: let forEachChild take the
					// general schema-walk path.
					return false
				}
				seenQ[sd.QName] = true
				list = append(list, sd)
			}
		}
		return true
	}
	if !walk(def.Children) || len(list) == 0 {
		return nil
	}
	return &childOrder{children: list}
}

// New returns a Codec bound to schema. Setting LIGHTY_DISABLE_ENCODE_CACHE=1
// disables complete-document response caching (used by bench load runs so the
// measured request path exercises encoding instead of cache hits).
func New(schema *model.Schema) *Codec {
	return &Codec{schema: schema, disableDocCache: os.Getenv("LIGHTY_DISABLE_ENCODE_CACHE") == "1"}
}

func (c *Codec) documentCacheEnabled() bool {
	return c != nil && !c.disableDocCache
}

func (c *Codec) buildModuleIndex() {
	if c == nil || c.schema == nil {
		return
	}
	schema := c.schema
	c.modByName = make(map[string]*model.Module, len(schema.Modules)+len(schema.ModuleIndex))
	for _, m := range schema.Modules {
		if m != nil {
			c.modByName[m.Name] = m
		}
	}
	extra := make([]string, 0)
	for name, m := range schema.ModuleIndex {
		if m == nil {
			continue
		}
		if _, ok := c.modByName[name]; !ok {
			extra = append(extra, name)
		}
		c.modByName[name] = m
	}
	sort.Strings(extra)
	c.modByNS = make(map[string]*model.Module, len(c.modByName))
	for _, m := range schema.Modules {
		if m != nil && m.Namespace != "" {
			if _, ok := c.modByNS[m.Namespace]; !ok {
				c.modByNS[m.Namespace] = m
			}
		}
	}
	for _, name := range extra {
		m := c.modByName[name]
		if m != nil && m.Namespace != "" {
			if _, ok := c.modByNS[m.Namespace]; !ok {
				c.modByNS[m.Namespace] = m
			}
		}
	}
}

func (c *Codec) buildChildOrders() {
	if c.schema == nil {
		return
	}
	c.kids = make(map[*model.SchemaNode]*childOrder)
	seen := make(map[*model.SchemaNode]bool)
	var walk func(*model.SchemaNode)
	walk = func(n *model.SchemaNode) {
		if n == nil || seen[n] {
			return
		}
		seen[n] = true
		if co := buildChildOrder(n); co != nil {
			c.kids[n] = co
		}
		for _, ch := range n.Children {
			walk(ch)
		}
		for _, a := range n.Actions {
			walk(a)
		}
		for _, nf := range n.Notifications {
			walk(nf)
		}
	}
	for _, n := range c.schema.Data {
		walk(n)
	}
	for _, n := range c.schema.RPCs {
		walk(n)
	}
	for _, n := range c.schema.Notifications {
		walk(n)
	}
}

var _ api.Codec = (*Codec)(nil)

func (c *Codec) requireSchema() *model.Error {
	if c == nil || c.schema == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: a compiled schema is required")
	}
	return nil
}

var encodeBufPool = sync.Pool{
	New: func() any { return make([]byte, 0, 1024) },
}

const maxPooledCap = 1 << 20

func getEncodeBuf() []byte {
	if v := encodeBufPool.Get(); v != nil {
		return v.([]byte)[:0]
	}
	return make([]byte, 0, 1024)
}

func putEncodeBuf(b []byte) {
	if cap(b) > maxPooledCap {
		return
	}
	encodeBufPool.Put(b[:0])
}

// DecodeTree decodes a complete data document into a tree.
func (c *Codec) DecodeTree(data []byte, enc model.Encoding, opts api.DecodeOptions) (*model.Tree, error) {
	if err := c.requireSchema(); err != nil {
		return nil, err
	}
	switch enc {
	case model.EncodingXML:
		t, err := decodeTreeXML(c, data, opts)
		if err != nil {
			return nil, err
		}
		return t, nil
	case model.EncodingJSON:
		t, err := decodeTreeJSON(c, data, opts)
		if err != nil {
			return nil, err
		}
		return t, nil
	default:
		return nil, unsupportedEncoding(enc)
	}
}

// DecodeNode decodes a document rooted at def.
func (c *Codec) DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts api.DecodeOptions) (*model.Node, error) {
	if err := c.requireSchema(); err != nil {
		return nil, err
	}
	if def == nil {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: decode node requires a non-nil schema node")
	}
	switch enc {
	case model.EncodingXML:
		n, err := decodeNodeXML(c, data, def, opts)
		if err != nil {
			return nil, err
		}
		return n, nil
	case model.EncodingJSON:
		n, err := decodeNodeJSON(c, data, def, opts)
		if err != nil {
			return nil, err
		}
		return n, nil
	default:
		return nil, unsupportedEncoding(enc)
	}
}

// EncodeTree encodes tree as a data document.
func (c *Codec) EncodeTree(tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if err := c.requireSchema(); err != nil {
		return nil, err
	}
	buf := getEncodeBuf()
	out, err := c.AppendTree(buf, tree, enc, opts)
	if err != nil {
		putEncodeBuf(out)
		return nil, err
	}
	res := make([]byte, len(out))
	copy(res, out)
	putEncodeBuf(out)
	return res, nil
}

func encodeDocumentKey(c *Codec, enc model.Encoding, tree bool, opts api.EncodeOptions) model.EncodeCacheKey {
	return model.EncodeCacheKey{
		Owner:         c,
		Encoding:      enc,
		Tree:          tree,
		Pretty:        opts.Pretty,
		NoWrapper:     opts.NoWrapper,
		Content:       opts.Content,
		WithDefaults:  opts.WithDefaults,
		ScopePrefixes: opts.ScopePrefixes,
	}
}

// CachedTreeDocument returns previously encoded bytes for an immutable tree,
// if available for enc/opts. Callers must not mutate the returned slice.
func (c *Codec) CachedTreeDocument(tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, bool) {
	if !c.documentCacheEnabled() || tree == nil || tree.Root == nil || !enc.Valid() {
		return nil, false
	}
	return tree.Root.CachedDocument(encodeDocumentKey(c, enc, true, opts))
}

// CachedNodeDocument returns previously encoded bytes for an immutable node,
// if available for enc/opts. Callers must not mutate the returned slice.
func (c *Codec) CachedNodeDocument(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, bool) {
	if !c.documentCacheEnabled() || node == nil || !enc.Valid() {
		return nil, false
	}
	return node.CachedDocument(encodeDocumentKey(c, enc, false, opts))
}

func appendCachedDocument(dst []byte, node *model.Node, key model.EncodeCacheKey) ([]byte, bool) {
	if data, ok := node.CachedDocument(key); ok {
		return append(dst, data...), true
	}
	return dst, false
}

func storeCachedDocument(node *model.Node, key model.EncodeCacheKey, out []byte, orig int) {
	if node == nil || !node.Immutable() {
		return
	}
	if _, ok := node.CachedDocument(key); ok {
		return
	}
	data := make([]byte, len(out)-orig)
	copy(data, out[orig:])
	node.StoreDocument(key, data)
}

// AppendTree appends the encoded tree document to dst.
func (c *Codec) AppendTree(dst []byte, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if err := c.requireSchema(); err != nil {
		return dst, err
	}
	if err := validateEncodeOptions(opts); err != nil {
		return dst, err
	}
	if tree == nil || tree.Root == nil {
		return dst, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: cannot encode a nil tree or root")
	}
	useCache := c.documentCacheEnabled()
	var key model.EncodeCacheKey
	if useCache {
		key = encodeDocumentKey(c, enc, true, opts)
		if out, ok := appendCachedDocument(dst, tree.Root, key); ok {
			return out, nil
		}
	}
	orig := len(dst)
	var out []byte
	var err *model.Error
	switch enc {
	case model.EncodingXML:
		e := xmlEncoder{c: c, buf: dst, opts: opts, content: opts.Content}
		err = e.encodeTree(tree)
		out = e.buf
	case model.EncodingJSON:
		e := jsonEncoder{c: c, buf: dst, opts: opts, content: opts.Content}
		err = e.encodeTree(tree)
		out = e.buf
	default:
		return dst, unsupportedEncoding(enc)
	}
	if err != nil {
		if len(out) >= orig {
			return out[:orig], err
		}
		return dst, err
	}
	if useCache {
		storeCachedDocument(tree.Root, key, out, orig)
	}
	return out, nil
}

// EncodeNode encodes node as a standalone document.
func (c *Codec) EncodeNode(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if err := c.requireSchema(); err != nil {
		return nil, err
	}
	buf := getEncodeBuf()
	out, err := c.AppendNode(buf, node, enc, opts)
	if err != nil {
		putEncodeBuf(out)
		return nil, err
	}
	res := make([]byte, len(out))
	copy(res, out)
	putEncodeBuf(out)
	return res, nil
}

// AppendNode appends the encoded node document to dst.
func (c *Codec) AppendNode(dst []byte, node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, error) {
	if err := c.requireSchema(); err != nil {
		return dst, err
	}
	if err := validateEncodeOptions(opts); err != nil {
		return dst, err
	}
	if node == nil {
		return dst, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: cannot encode a nil node")
	}
	useCache := c.documentCacheEnabled()
	var key model.EncodeCacheKey
	if useCache {
		key = encodeDocumentKey(c, enc, false, opts)
		if out, ok := appendCachedDocument(dst, node, key); ok {
			return out, nil
		}
	}
	orig := len(dst)
	var out []byte
	var err *model.Error
	switch enc {
	case model.EncodingXML:
		e := xmlEncoder{c: c, buf: dst, opts: opts, content: opts.Content}
		err = e.encodeNode(node)
		out = e.buf
	case model.EncodingJSON:
		e := jsonEncoder{c: c, buf: dst, opts: opts, content: opts.Content}
		err = e.encodeNode(node)
		out = e.buf
	default:
		return dst, unsupportedEncoding(enc)
	}
	if err != nil {
		if len(out) >= orig {
			return out[:orig], err
		}
		return dst, err
	}
	if useCache {
		storeCachedDocument(node, key, out, orig)
	}
	return out, nil
}

// EncodeTreeTo writes the encoded tree document to w.
func (c *Codec) EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts api.EncodeOptions) error {
	if w == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: EncodeTreeTo requires a non-nil writer")
	}
	if err := c.requireSchema(); err != nil {
		return err
	}
	if err := validateEncodeOptions(opts); err != nil {
		return err
	}
	if tree != nil && tree.Root != nil && enc.Valid() {
		key := encodeDocumentKey(c, enc, true, opts)
		if data, ok := tree.Root.CachedDocument(key); ok {
			if werr := writeAll(w, data); werr != nil {
				return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
					"codec: writing encoded tree failed").WithCause(werr)
			}
			return nil
		}
	}
	buf := getEncodeBuf()
	out, err := c.AppendTree(buf, tree, enc, opts)
	if err != nil {
		putEncodeBuf(out)
		return err
	}
	werr := writeAll(w, out)
	putEncodeBuf(out)
	if werr != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: writing encoded tree failed").WithCause(werr)
	}
	return nil
}

// EncodeNodeTo writes the encoded node document to w.
func (c *Codec) EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts api.EncodeOptions) error {
	if w == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: EncodeNodeTo requires a non-nil writer")
	}
	if err := c.requireSchema(); err != nil {
		return err
	}
	if err := validateEncodeOptions(opts); err != nil {
		return err
	}
	if node != nil && enc.Valid() {
		key := encodeDocumentKey(c, enc, false, opts)
		if data, ok := node.CachedDocument(key); ok {
			if werr := writeAll(w, data); werr != nil {
				return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
					"codec: writing encoded node failed").WithCause(werr)
			}
			return nil
		}
	}
	buf := getEncodeBuf()
	out, err := c.AppendNode(buf, node, enc, opts)
	if err != nil {
		putEncodeBuf(out)
		return err
	}
	werr := writeAll(w, out)
	putEncodeBuf(out)
	if werr != nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"codec: writing encoded node failed").WithCause(werr)
	}
	return nil
}

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

// EncodeErrors encodes errs as an RFC 8040 error document.
func (c *Codec) EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error) {
	buf := getEncodeBuf()
	var out []byte
	var err *model.Error
	switch enc {
	case model.EncodingXML:
		out, err = encodeErrorsXML(buf, errs)
	case model.EncodingJSON:
		out, err = encodeErrorsJSON(buf, errs)
	default:
		putEncodeBuf(buf)
		return nil, unsupportedEncoding(enc)
	}
	if err != nil {
		putEncodeBuf(out)
		return nil, err
	}
	res := make([]byte, len(out))
	copy(res, out)
	putEncodeBuf(out)
	return res, nil
}

func sortedInfoKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
