package model

import "sync/atomic"

// NodeKind classifies a data-tree node.
type NodeKind uint8

const (
	// NodeContainer holds named children.
	NodeContainer NodeKind = iota
	// NodeList is a list collection; its entries are in Node.Entries.
	NodeList
	// NodeListEntry is one list entry; key leaves are ordinary children.
	NodeListEntry
	// NodeLeaf holds one leaf value in Node.Value.
	NodeLeaf
	// NodeLeafList holds zero or more values in Node.Values.
	NodeLeafList
	// NodeAnyData holds opaque content in Node.Raw (anydata).
	NodeAnyData
	// NodeAnyXML holds opaque content in Node.Raw (anyxml).
	NodeAnyXML
)

// String returns a short name for k.
func (k NodeKind) String() string {
	switch k {
	case NodeContainer:
		return "container"
	case NodeList:
		return "list"
	case NodeListEntry:
		return "list-entry"
	case NodeLeaf:
		return "leaf"
	case NodeLeafList:
		return "leaf-list"
	case NodeAnyData:
		return "anydata"
	case NodeAnyXML:
		return "anyxml"
	default:
		return "unknown"
	}
}

// EditOp is a NETCONF/YANG edit operation.
type EditOp uint8

const (
	// OpNone means "no explicit operation". In a stored data tree it is
	// always OpNone. In an Edit payload it means inherit the parent/root
	// operation. As the root operation of a model.Edit it means OpMerge.
	OpNone EditOp = iota
	OpMerge
	OpReplace
	OpCreate
	OpDelete
	// OpRemove is NETCONF 1.1 "remove": MVP supported; identical to OpDelete
	// except a missing target/value is a silent no-op (no data-missing).
	OpRemove
)

// String returns the NETCONF spelling of o.
func (o EditOp) String() string {
	switch o {
	case OpNone:
		return "none"
	case OpMerge:
		return "merge"
	case OpReplace:
		return "replace"
	case OpCreate:
		return "create"
	case OpDelete:
		return "delete"
	case OpRemove:
		return "remove"
	default:
		return "unknown"
	}
}

// Node is a node in a YANG data tree.
//
// Containers and list entries store children in Children (by QName). Lists
// store entries in Entries. Leaves store Value; leaf-lists store Values;
// anydata/anyxml store Raw bytes with the encoding they were received in.
//
// Def points to the compiled schema node. Nodes produced by codecs and the
// datastore always have Def set to the schema node resolved at the node's
// path (pointer-identical to the compiled schema); it may be nil only for
// synthetic trees built directly in tests. DataStore.Edit/Replace reject nil
// or mismatched Def with bad-element and never rebind it; published nodes
// always have Op == OpNone (datastore treats edit input trees as read-only and
// clears Op on its own copies). Leaf-list edit payloads may also carry
// per-element operations in ValueOps (parallel to Values; XML EditAttrs
// decoding); published nodes always have ValueOps nil (datastore copies drop
// them after applying).
//
// Read-only views: protocol layers may build filtered/projected view trees
// whose container/list-entry nodes are new but whose included subtrees point
// to immutable snapshot nodes. They must never mutate shared nodes.
type Node struct {
	Kind   NodeKind
	QName  QName
	Def    *SchemaNode
	Op     EditOp
	Value  Value
	Values []Value
	// ValueOps is parallel to Values for NodeLeafList edit payloads (XML
	// EditAttrs decoding): ValueOps[i] is the explicit nc:operation on the
	// i-th repeated leaf-list element, or OpNone to inherit the node's
	// effective operation (node.Op else parent/Edit.Op). nil means all values
	// inherit. If non-nil it MUST have len(ValueOps)==len(Values); otherwise
	// DataStore.Edit returns bad-element. Stored/published nodes always have
	// ValueOps nil. See docs/ARCH.md §6.2 for per-value operation semantics.
	ValueOps  []EditOp
	Children  map[QName]*Node
	Entries   []*Node
	Raw       []byte
	RawFormat Encoding

	immutable  bool
	ordered    atomic.Pointer[orderedKids]
	jsonScalar atomic.Pointer[scalarCache]
	xmlElem    atomic.Pointer[scalarCache]
	scoped     atomic.Pointer[ScopePrefixCache]
	encoded    atomic.Pointer[encodedDocument]
}

// EncodeCacheKey identifies one complete encoded document for an immutable
// node. Owner is the codec instance (schema) that produced the bytes; all
// other fields mirror the encode options that affect output.
type EncodeCacheKey struct {
	Owner         any
	Encoding      Encoding
	Tree          bool
	Pretty        bool
	NoWrapper     bool
	Content       ContentFilter
	WithDefaults  string
	ScopePrefixes bool
}

type encodedDocument struct {
	key  EncodeCacheKey
	data []byte
}

// CachedDocument returns cached encoded bytes for an immutable node when key
// matches, or nil/false.
func (n *Node) CachedDocument(key EncodeCacheKey) ([]byte, bool) {
	if n == nil || !n.immutable {
		return nil, false
	}
	if e := n.encoded.Load(); e != nil && e.key == key {
		return e.data, true
	}
	return nil, false
}

// StoreDocument caches data as the encoded document for key, replacing any
// entry with a different key, and returns the winning bytes.
func (n *Node) StoreDocument(key EncodeCacheKey, data []byte) []byte {
	e := &encodedDocument{key: key, data: data}
	for {
		cur := n.encoded.Load()
		if cur != nil && cur.key == key {
			return cur.data
		}
		if n.encoded.CompareAndSwap(cur, e) {
			return data
		}
	}
}

type scalarCache struct {
	data []byte
}

// ScopePrefixCache holds precomputed XML identityref prefix declarations for
// an immutable subtree root.
type ScopePrefixCache struct {
	Mods     []string
	Prefixes []string
	RawDecls [][]byte
}

// orderedKids caches the children of an immutable node in a particular
// schema parent's declaration order.
type orderedKids struct {
	def   *SchemaNode
	nodes []*Node
}

// MarkImmutable marks n and its descendants as immutable. Published datastore
// snapshots are immutable by contract; codecs may then cache derived per-node
// layout such as ordered children. Mutable caller-built trees must not be
// marked.
func (n *Node) MarkImmutable() {
	if n == nil || n.immutable {
		return
	}
	n.immutable = true
	for _, ch := range n.Children {
		ch.MarkImmutable()
	}
	for _, e := range n.Entries {
		e.MarkImmutable()
	}
}

// Immutable reports whether the node was marked immutable.
func (n *Node) Immutable() bool { return n != nil && n.immutable }

// CachedChildOrder returns the cached schema-ordered children for def, or nil.
func (n *Node) CachedChildOrder(def *SchemaNode) []*Node {
	if n == nil || !n.immutable {
		return nil
	}
	if e := n.ordered.Load(); e != nil && e.def == def {
		return e.nodes
	}
	return nil
}

// CachedJSONScalar returns the cached encoded JSON scalar for an immutable
// leaf node, or nil.
func (n *Node) CachedJSONScalar() []byte {
	if n == nil || !n.immutable {
		return nil
	}
	if e := n.jsonScalar.Load(); e != nil {
		return e.data
	}
	return nil
}

// StoreJSONScalar caches data as the encoded JSON scalar for an immutable leaf
// and returns the winning cached bytes.
func (n *Node) StoreJSONScalar(data []byte) []byte {
	e := &scalarCache{data: data}
	if n.jsonScalar.CompareAndSwap(nil, e) {
		return data
	}
	if cur := n.jsonScalar.Load(); cur != nil {
		return cur.data
	}
	return data
}

// CachedXMLElement returns cached encoded XML bytes for a simple leaf
// element, or nil.
func (n *Node) CachedXMLElement() []byte {
	if n == nil || !n.immutable {
		return nil
	}
	if e := n.xmlElem.Load(); e != nil {
		return e.data
	}
	return nil
}

// StoreXMLElement caches data as an encoded XML leaf element and returns the
// winning bytes.
func (n *Node) StoreXMLElement(data []byte) []byte {
	e := &scalarCache{data: data}
	if n.xmlElem.CompareAndSwap(nil, e) {
		return data
	}
	if cur := n.xmlElem.Load(); cur != nil {
		return cur.data
	}
	return data
}

// CachedScopePrefixes returns cached scoped XML prefix declarations, or nil.
func (n *Node) CachedScopePrefixes() *ScopePrefixCache {
	if n == nil || !n.immutable {
		return nil
	}
	return n.scoped.Load()
}

// StoreScopePrefixes caches scoped XML prefix declarations and returns the
// winning cache entry.
func (n *Node) StoreScopePrefixes(c *ScopePrefixCache) *ScopePrefixCache {
	if n.scoped.CompareAndSwap(nil, c) {
		return c
	}
	if cur := n.scoped.Load(); cur != nil {
		return cur
	}
	return c
}

// StoreChildOrder caches kids as the schema-ordered children for def and
// returns the winning cached slice.
func (n *Node) StoreChildOrder(def *SchemaNode, kids []*Node) []*Node {
	e := &orderedKids{def: def, nodes: kids}
	if n.ordered.CompareAndSwap(nil, e) {
		return kids
	}
	if cur := n.ordered.Load(); cur != nil && cur.def == def {
		return cur.nodes
	}
	return kids
}

// ValueOp returns the effective operation for Values[i]: ValueOps[i] when
// present and not OpNone, otherwise inherited. It returns OpNone when i is out
// of range.
func (n *Node) ValueOp(i int, inherited EditOp) EditOp {
	if n != nil && i >= 0 && i < len(n.ValueOps) {
		if op := n.ValueOps[i]; op != OpNone {
			return op
		}
	}
	return inherited
}

// NewContainer returns an empty container node with QName q.
func NewContainer(q QName) *Node {
	return &Node{Kind: NodeContainer, QName: q, Children: make(map[QName]*Node)}
}

// NewList returns an empty list collection node with QName q.
func NewList(q QName) *Node {
	return &Node{Kind: NodeList, QName: q}
}

// NewListEntry returns an empty list-entry node for the list with QName q.
func NewListEntry(q QName) *Node {
	return &Node{Kind: NodeListEntry, QName: q, Children: make(map[QName]*Node)}
}

// NewLeaf returns a leaf node with QName q and value v.
func NewLeaf(q QName, v Value) *Node {
	return &Node{Kind: NodeLeaf, QName: q, Value: v}
}

// NewLeafList returns a leaf-list node with QName q and values vals.
func NewLeafList(q QName, vals ...Value) *Node {
	return &Node{Kind: NodeLeafList, QName: q, Values: vals}
}

// NewAnyData returns an anydata node with opaque raw content in encoding enc.
func NewAnyData(q QName, raw []byte, enc Encoding) *Node {
	return &Node{Kind: NodeAnyData, QName: q, Raw: raw, RawFormat: enc}
}

// NewAnyXML returns an anyxml node with opaque raw content in encoding enc.
func NewAnyXML(q QName, raw []byte, enc Encoding) *Node {
	return &Node{Kind: NodeAnyXML, QName: q, Raw: raw, RawFormat: enc}
}

// Child returns the child of a container or list entry with QName q, or nil.
func (n *Node) Child(q QName) *Node {
	if n == nil || n.Children == nil {
		return nil
	}
	return n.Children[q]
}

// Entry returns the list entry matching every key predicate in keys, or nil.
// Keys must be the complete key set of the list. A leaf-list value predicate
// is not used here. Entries are searched in list order.
func (n *Node) Entry(keys []KeyValue) *Node {
	if n == nil || n.Kind != NodeList || len(keys) == 0 {
		return nil
	}
	for _, e := range n.Entries {
		if entryMatches(e, keys) {
			return e
		}
	}
	return nil
}

func entryMatches(e *Node, keys []KeyValue) bool {
	if e == nil {
		return false
	}
	for _, kv := range keys {
		c := e.Child(kv.QName)
		if c == nil || c.Kind != NodeLeaf || c.Value != kv.Value {
			return false
		}
	}
	return true
}

// Clone returns a deep copy of n (including Op, Def pointer and Raw bytes).
func (n *Node) Clone() *Node {
	if n == nil {
		return nil
	}
	c := &Node{
		Kind:      n.Kind,
		QName:     n.QName,
		Def:       n.Def,
		Op:        n.Op,
		Value:     n.Value,
		RawFormat: n.RawFormat,
	}
	if n.Values != nil {
		c.Values = append([]Value(nil), n.Values...)
	}
	if n.ValueOps != nil {
		c.ValueOps = append([]EditOp(nil), n.ValueOps...)
	}
	if n.Raw != nil {
		c.Raw = append([]byte(nil), n.Raw...)
	}
	if n.Children != nil {
		c.Children = make(map[QName]*Node, len(n.Children))
		for k, v := range n.Children {
			c.Children[k] = v.Clone()
		}
	}
	if n.Entries != nil {
		c.Entries = make([]*Node, len(n.Entries))
		for i, e := range n.Entries {
			c.Entries[i] = e.Clone()
		}
	}
	return c
}

// Tree is a data tree with a virtual root container. Root is never nil for
// trees returned by codecs and DataStore.Snapshot, and Root.Children are the
// top-level data nodes.
type Tree struct {
	Root *Node
}

// NewTree returns an empty tree.
func NewTree() *Tree {
	return &Tree{Root: NewContainer(QName{})}
}

// Clone returns a deep copy of t.
func (t *Tree) Clone() *Tree {
	if t == nil {
		return nil
	}
	return &Tree{Root: t.Root.Clone()}
}

// Edit is one edit-config/RESTCONF write applied atomically by DataStore.Edit.
//
// Path addresses the target node (absolute, list steps carry keys). Node is
// the payload subtree; its QName must equal the last Path step's QName (or
// Node may be nil for delete/remove). Op is the operation inherited by payload
// nodes that do not carry their own explicit Node.Op; OpNone means OpMerge.
// Callers must not use OpNone to mean "do nothing": default-operation=none is
// resolved by internal/netconf.EditsFromTree, which emits only path-addressed
// edits for nodes with an explicit operation.
//
// When Path addresses a specific list entry, missing key leaves in the
// payload are filled from Path.Keys; key leaves present in the payload must
// match Path.Keys. All key/value comparisons use canonical model.Value values
// produced by internal/value.Parse (never hand-built mismatched Kinds).
//
// Semantics of merge/replace/create/delete/remove and per-node Node.Op are
// specified in docs/ARCH.md §"Edit semantics".
type Edit struct {
	Path Path
	Op   EditOp
	Node *Node
}

// Lookup returns the node addressed by path p, or nil when absent.
//
// A list step with Keys selects one entry; a list step without Keys returns
// the list node and can be the last step only. A leaf-list step with Value
// or Position returns the leaf-list node (callers check node.Values for the
// value / index Position-1). Choice/case names never appear in paths.
func (t *Tree) Lookup(p Path) *Node {
	if t == nil || t.Root == nil {
		return nil
	}
	cur := t.Root
	for _, st := range p {
		child := cur.Child(st.QName)
		if child == nil {
			return nil
		}
		if child.Kind == NodeList && len(st.Keys) > 0 {
			e := child.Entry(st.Keys)
			if e == nil {
				return nil
			}
			cur = e
			continue
		}
		// Traversal continues into a non-list child. A list node without keys
		// has no Children, so a following step fails, as intended.
		cur = child
	}
	return cur
}
