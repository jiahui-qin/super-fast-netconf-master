package model

import "strings"

// KeyValue is one list key predicate (or leaf-list value predicate) in a Path.
type KeyValue struct {
	QName QName
	Value Value
}

// PathStep is one node in a data-tree path.
//
//   - Container/leaf: Keys empty, Value nil.
//   - List: Keys holds the key values in schema key order (complete key set
//     addresses one list entry; empty Keys addresses the list collection).
//   - Leaf-list: Value addresses one leaf-list entry; Keys is empty.
type PathStep struct {
	QName QName
	Keys  []KeyValue
	Value *Value
}

// Path is an absolute data-tree path from the datastore root.
type Path []PathStep

// String renders p in the debug/error-path form
// "/module:node[k='v']/module:leaf". Error paths visible on the wire may be
// rendered by protocol layers with prefixes according to the protocol rules;
// this form is canonical and schema-independent.
func (p Path) String() string {
	if len(p) == 0 {
		return "/"
	}
	var b strings.Builder
	for _, st := range p {
		b.WriteByte('/')
		b.WriteString(st.QName.String())
		for _, kv := range st.Keys {
			b.WriteByte('[')
			b.WriteString(kv.QName.String())
			b.WriteString("='")
			b.WriteString(kv.Value.Str)
			b.WriteString("']")
		}
		if st.Value != nil {
			b.WriteString("[.='")
			b.WriteString(st.Value.Str)
			b.WriteString("']")
		}
	}
	return b.String()
}

// IsZero reports whether p has no steps.
func (p Path) IsZero() bool { return len(p) == 0 }

// Clone returns a deep copy of p.
func (p Path) Clone() Path {
	if p == nil {
		return nil
	}
	out := make(Path, len(p))
	for i, st := range p {
		out[i].QName = st.QName
		if len(st.Keys) > 0 {
			out[i].Keys = append([]KeyValue(nil), st.Keys...)
		}
		if st.Value != nil {
			v := *st.Value
			out[i].Value = &v
		}
	}
	return out
}

// Equal reports whether p and other have identical steps, keys and values.
func (p Path) Equal(other Path) bool {
	if len(p) != len(other) {
		return false
	}
	for i := range p {
		if p[i].QName != other[i].QName || len(p[i].Keys) != len(other[i].Keys) {
			return false
		}
		for j := range p[i].Keys {
			if p[i].Keys[j] != other[i].Keys[j] {
				return false
			}
		}
		if (p[i].Value == nil) != (other[i].Value == nil) {
			return false
		}
		if p[i].Value != nil && *p[i].Value != *other[i].Value {
			return false
		}
	}
	return true
}
