package lighty

import (
	"context"
	"fmt"
	"sort"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// Datastore identifies one of the three configuration datastores.
type Datastore string

const (
	DatastoreRunning   Datastore = "running"
	DatastoreCandidate Datastore = "candidate"
	DatastoreStartup   Datastore = "startup"
)

func (d Datastore) model() (model.Datastore, error) {
	switch d {
	case DatastoreRunning:
		return model.Running, nil
	case DatastoreCandidate:
		return model.Candidate, nil
	case DatastoreStartup:
		return model.Startup, nil
	}
	return "", fmt.Errorf("lighty: unknown datastore %q (want running, candidate or startup)", string(d))
}

// Encoding selects the wire format of document-based writes: JSON is an RFC
// 7951 object; XML is an RFC 7950 document whose root is an envelope such as
// <config> or <data>.
type Encoding string

const (
	JSON Encoding = "json"
	XML  Encoding = "xml"
)

func (e Encoding) model() (model.Encoding, error) {
	switch e {
	case JSON:
		return model.EncodingJSON, nil
	case XML:
		return model.EncodingXML, nil
	}
	return "", fmt.Errorf("lighty: unknown encoding %q (want json or xml)", string(e))
}

// Node is a plain, immutable snapshot of one data-tree node. Values are in
// canonical lexical form; Kind is one of container, list, list-entry, leaf,
// leaf-list, anydata or anyxml.
type Node struct {
	Module string
	Name   string
	Kind   string
	// Value is the canonical lexical value of a leaf.
	Value string
	// Values are the canonical lexical values of a leaf-list, in order.
	Values []string
	// Children are the named children of a container or list entry, in schema
	// declaration order.
	Children []*Node
	// Entries are the entries of a list, in datastore order.
	Entries []*Node
	// Raw is the opaque payload of an anydata/anyxml node, if any.
	Raw []byte
}

// Child returns the child with the given module and local name, or nil.
func (n *Node) Child(module, name string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c != nil && c.Module == module && c.Name == name {
			return c
		}
	}
	return nil
}

// Tree is a snapshot of a datastore tree. Root is the virtual root container
// whose Children are the top-level data nodes.
type Tree struct {
	Root *Node
}

// DataStore provides read/write access to the runtime configuration
// datastores for embedders. Writes run in the system session (they bypass
// datastore locks); protocol sessions keep using their own locks.
type DataStore struct {
	store  api.DataStore
	codec  api.Codec
	schema *model.Schema
}

func newDataStore(svc api.Services) *DataStore {
	return &DataStore{store: svc.Store, codec: svc.Codec, schema: svc.Schema}
}

func (d *DataStore) available() error {
	if d == nil || d.store == nil {
		return fmt.Errorf("lighty: datastore not available")
	}
	return nil
}

// Snapshot returns an immutable copy of datastore ds captured from the
// copy-on-write snapshot. It does not take locks and never blocks writers.
func (d *DataStore) Snapshot(ds Datastore) (*Tree, error) {
	if err := d.available(); err != nil {
		return nil, err
	}
	mds, err := ds.model()
	if err != nil {
		return nil, err
	}
	t, err := d.store.Snapshot(mds)
	if err != nil {
		return nil, err
	}
	return toPublicTree(t), nil
}

// Apply merges doc into datastore ds. JSON is an RFC 7951 object; XML is an
// RFC 7950 document with an envelope root (<config>/<data>). The whole apply is
// atomic: on any validation error the datastore is unchanged.
func (d *DataStore) Apply(ctx context.Context, ds Datastore, format Encoding, doc []byte) error {
	return d.writeDocument(ctx, ds, format, doc, false)
}

// Replace atomically replaces the entire content of datastore ds with doc
// (same document shapes as Apply).
func (d *DataStore) Replace(ctx context.Context, ds Datastore, format Encoding, doc []byte) error {
	return d.writeDocument(ctx, ds, format, doc, true)
}

func (d *DataStore) writeDocument(ctx context.Context, ds Datastore, format Encoding, doc []byte, replace bool) error {
	if err := d.available(); err != nil {
		return err
	}
	if d.codec == nil {
		return fmt.Errorf("lighty: codec not available")
	}
	mds, err := ds.model()
	if err != nil {
		return err
	}
	enc, err := format.model()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tree, err := d.codec.DecodeTree(doc, enc, api.DecodeOptions{Wrapper: enc == model.EncodingXML})
	if err != nil {
		return err
	}
	if replace {
		return d.store.Replace(ctx, model.SystemSession, mds, tree)
	}
	return d.store.Edit(ctx, model.SystemSession, mds, topLevelMergeEdits(tree), api.EditOptions{})
}

// Validate checks datastore ds against the schema without modifying it.
func (d *DataStore) Validate(ctx context.Context, ds Datastore) error {
	if err := d.available(); err != nil {
		return err
	}
	mds, err := ds.model()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return d.store.Validate(ctx, mds)
}

// Clear empties datastore ds (clearing running is rejected by the datastore).
func (d *DataStore) Clear(ctx context.Context, ds Datastore) error {
	if err := d.available(); err != nil {
		return err
	}
	mds, err := ds.model()
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return d.store.Clear(ctx, model.SystemSession, mds)
}

// Commit validates and publishes the candidate datastore as running.
func (d *DataStore) Commit(ctx context.Context) error {
	if err := d.available(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return d.store.Commit(ctx, model.SystemSession)
}

// DiscardChanges resets the candidate datastore to the running content.
func (d *DataStore) DiscardChanges(ctx context.Context) error {
	if err := d.available(); err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return d.store.DiscardChanges(ctx, model.SystemSession)
}

// topLevelMergeEdits turns each top-level node of a decoded document into a
// merge edit rooted at its absolute path, in deterministic QName order.
func topLevelMergeEdits(t *model.Tree) []model.Edit {
	if t == nil || t.Root == nil || len(t.Root.Children) == 0 {
		return nil
	}
	names := make([]model.QName, 0, len(t.Root.Children))
	for q := range t.Root.Children {
		names = append(names, q)
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i].Module != names[j].Module {
			return names[i].Module < names[j].Module
		}
		return names[i].Name < names[j].Name
	})
	edits := make([]model.Edit, 0, len(names))
	for _, q := range names {
		child := t.Root.Children[q]
		if child == nil {
			continue
		}
		edits = append(edits, model.Edit{
			Path: model.Path{{QName: q}},
			Op:   model.OpMerge,
			Node: child,
		})
	}
	return edits
}

func toPublicTree(t *model.Tree) *Tree {
	if t == nil || t.Root == nil {
		return &Tree{Root: &Node{Kind: model.NodeContainer.String()}}
	}
	return &Tree{Root: toPublicNode(t.Root)}
}

func toPublicNode(n *model.Node) *Node {
	if n == nil {
		return nil
	}
	p := &Node{
		Module: n.QName.Module,
		Name:   n.QName.Name,
		Kind:   n.Kind.String(),
		Value:  n.Value.Str,
	}
	switch n.Kind {
	case model.NodeLeafList:
		if len(n.Values) > 0 {
			p.Values = make([]string, len(n.Values))
			for i := range n.Values {
				p.Values[i] = n.Values[i].Str
			}
		}
	case model.NodeContainer, model.NodeListEntry:
		p.Children = orderedPublicChildren(n)
	case model.NodeList:
		if len(n.Entries) > 0 {
			p.Entries = make([]*Node, len(n.Entries))
			for i, e := range n.Entries {
				p.Entries[i] = toPublicNode(e)
			}
		}
	}
	if len(n.Raw) > 0 {
		p.Raw = append([]byte(nil), n.Raw...)
	}
	return p
}

// orderedPublicChildren copies n's children in schema declaration order,
// appending any children not described by the schema in sorted QName order.
func orderedPublicChildren(n *model.Node) []*Node {
	if len(n.Children) == 0 {
		return nil
	}
	out := make([]*Node, 0, len(n.Children))
	seen := make(map[model.QName]bool, len(n.Children))
	for _, q := range schemaChildOrder(n.Def) {
		if seen[q] {
			continue
		}
		seen[q] = true
		if c := n.Children[q]; c != nil {
			out = append(out, toPublicNode(c))
		}
	}
	if len(out) == len(n.Children) {
		return out
	}
	rest := make([]model.QName, 0, len(n.Children)-len(out))
	for q := range n.Children {
		if !seen[q] {
			rest = append(rest, q)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		if rest[i].Module != rest[j].Module {
			return rest[i].Module < rest[j].Module
		}
		return rest[i].Name < rest[j].Name
	})
	for _, q := range rest {
		if c := n.Children[q]; c != nil {
			out = append(out, toPublicNode(c))
		}
	}
	return out
}

// schemaChildOrder lists the data-node QNames declared under def in
// declaration order, flattening choice/case nodes.
func schemaChildOrder(def *model.SchemaNode) []model.QName {
	if def == nil {
		return nil
	}
	var out []model.QName
	var walk func(nodes []*model.SchemaNode)
	walk = func(nodes []*model.SchemaNode) {
		for _, c := range nodes {
			if c == nil {
				continue
			}
			if c.Kind == model.SchemaChoice || c.Kind == model.SchemaCase {
				walk(c.Children)
				continue
			}
			if c.Kind.IsData() {
				out = append(out, c.QName)
			}
		}
	}
	walk(def.Children)
	return out
}
