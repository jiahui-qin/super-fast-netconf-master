package datastore

import (
	"sort"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

// schemaIndex caches deterministic schema traversal orders for an immutable
// *model.Schema. It is built once in New and read-only afterwards.
type schemaIndex struct {
	top   []*model.SchemaNode
	order map[*model.SchemaNode][]*model.SchemaNode // flattened direct data children
}

func newSchemaIndex(sch *model.Schema) *schemaIndex {
	ix := &schemaIndex{order: make(map[*model.SchemaNode][]*model.SchemaNode)}
	if sch == nil {
		return ix
	}
	seenQ := make(map[model.QName]bool)
	if len(sch.Data) > 0 {
		for _, n := range sch.Data {
			if n == nil || seenQ[n.QName] {
				continue
			}
			seenQ[n.QName] = true
			ix.top = append(ix.top, n)
		}
	}
	if len(sch.DataIndex) > 0 {
		var extra []*model.SchemaNode
		for q, n := range sch.DataIndex {
			if n == nil || seenQ[q] {
				continue
			}
			seenQ[q] = true
			extra = append(extra, n)
		}
		sortSchemaNodes(extra)
		ix.top = append(ix.top, extra...)
	}
	seen := make(map[*model.SchemaNode]bool)
	var walk func(def *model.SchemaNode)
	walk = func(def *model.SchemaNode) {
		if def == nil || seen[def] {
			return
		}
		seen[def] = true
		data := orderedSchemaChildren(def)
		ix.order[def] = data
		for _, c := range data {
			walk(c)
		}
	}
	for _, d := range ix.top {
		walk(d)
	}
	return ix
}

// orderedSchemaChildren returns the direct data children of def in declaration
// order, flattening choice/case nodes. It augments the list with any ChildIndex
// entries missing from Children (sorted) so hand-built schemas remain usable.
func orderedSchemaChildren(def *model.SchemaNode) []*model.SchemaNode {
	var out []*model.SchemaNode
	seenQ := make(map[model.QName]bool)
	var walkStmts func([]*model.SchemaNode)
	walkStmts = func(list []*model.SchemaNode) {
		for _, n := range list {
			if n == nil {
				continue
			}
			switch n.Kind {
			case model.SchemaChoice, model.SchemaCase:
				walkStmts(n.Children)
			default:
				if n.Kind.IsData() && !seenQ[n.QName] {
					seenQ[n.QName] = true
					out = append(out, n)
				}
			}
		}
	}
	walkStmts(def.Children)
	if def.ChildIndex != nil {
		var extra []*model.SchemaNode
		for q, n := range def.ChildIndex {
			if n == nil || seenQ[q] {
				continue
			}
			seenQ[q] = true
			extra = append(extra, n)
		}
		sortSchemaNodes(extra)
		out = append(out, extra...)
	}
	return out
}

func sortSchemaNodes(nodes []*model.SchemaNode) {
	sort.Slice(nodes, func(i, j int) bool {
		a, b := nodes[i].QName, nodes[j].QName
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Name < b.Name
	})
}

func sortQNames(qs []model.QName) {
	sort.Slice(qs, func(i, j int) bool {
		a, b := qs[i], qs[j]
		if a.Module != b.Module {
			return a.Module < b.Module
		}
		return a.Name < b.Name
	})
}

// schemaIndex returns the lazily built schema traversal index. It is created
// on first write/validation so startup does not pay for schema walks when the
// datastore is only serving snapshots.
func (s *Store) schemaIndex() *schemaIndex {
	if s == nil {
		return nil
	}
	s.idxOnce.Do(func() {
		s.idx = newSchemaIndex(s.schema)
	})
	return s.idx
}

func (s *Store) childrenFor(def *model.SchemaNode) []*model.SchemaNode {
	if def == nil {
		return nil
	}
	if ix := s.schemaIndex(); ix != nil {
		if list, ok := ix.order[def]; ok {
			return list
		}
	}
	return orderedSchemaChildren(def)
}

// schemaChild resolves q under def (nil means schema root).
func (s *Store) schemaChild(def *model.SchemaNode, q model.QName) *model.SchemaNode {
	if def == nil {
		return s.schemaRootChild(q)
	}
	if def.ChildIndex != nil {
		if n := def.ChildIndex[q]; n != nil {
			return n
		}
	}
	for _, n := range s.childrenFor(def) {
		if n.QName == q {
			return n
		}
	}
	return nil
}

func (s *Store) schemaRootChild(q model.QName) *model.SchemaNode {
	if s.schema == nil {
		return nil
	}
	if s.schema.DataIndex != nil {
		if n := s.schema.DataIndex[q]; n != nil {
			return n
		}
	}
	if ix := s.schemaIndex(); ix != nil {
		for _, n := range ix.top {
			if n.QName == q {
				return n
			}
		}
	}
	return nil
}

// hasChildWithOtherModule reports whether def has a child with the same local
// name as q but a different module (used to distinguish unknown-namespace).
func (s *Store) hasChildWithOtherModule(def *model.SchemaNode, q model.QName) bool {
	if q.Module == "" {
		return false
	}
	var list []*model.SchemaNode
	if def == nil {
		if ix := s.schemaIndex(); ix != nil {
			list = ix.top
		}
	} else {
		list = s.childrenFor(def)
	}
	for _, n := range list {
		if n.QName.Name == q.Name && n.QName.Module != q.Module {
			return true
		}
	}
	return false
}

type leafrefCached struct {
	path *value.LeafRefPath
	err  *model.Error
}

// leafrefAST parses and caches Type.LeafRefPath for require-instance checks.
func (s *Store) leafrefAST(t *model.Type) (*value.LeafRefPath, *model.Error) {
	if v, ok := s.leafrefs.Load(t); ok {
		c := v.(leafrefCached)
		return c.path, c.err
	}
	p, err := value.ParseLeafRefPath(t.LeafRefPath)
	c := leafrefCached{path: p, err: err}
	s.leafrefs.Store(t, c)
	return p, err
}
