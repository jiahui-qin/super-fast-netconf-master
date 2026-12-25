package model

import (
	"strconv"
	"strings"
)

// KeyValue is one list key predicate (or leaf-list value predicate) in a Path.
type KeyValue struct {
	QName QName
	Value Value
}

// PathStep is one node in a data-tree path.
//
//   - Container/leaf: Keys empty, Value nil, Position 0.
//   - List: Keys holds the key values in schema key order (complete key set
//     addresses one list entry; empty Keys addresses the list collection).
//   - Leaf-list: Value addresses one leaf-list entry by value, OR Position
//     (1-based) addresses it by RFC 7950 positional predicate `[N]`; Keys is
//     empty. Position and Value are mutually exclusive.
//
// Position follows RFC 7950 instance-identifier positional predicates (for
// ordered-by user leaf-lists); Path.String renders it as `[N]`.
type PathStep struct {
	QName    QName
	Keys     []KeyValue
	Value    *Value
	Position uint64 // 1-based leaf-list position; 0 = unset
}

// Path is an absolute data-tree path from the datastore root.
type Path []PathStep

// String renders p in the canonical error-path / instance-id form
// "/module:node[module:key='v']/module:leaf". Every step and key is module-name
// qualified; key values are single-quoted with '\' and '\” escaped as "\\" and
// "\'". Both NETCONF error-path and RESTCONF error-path use this exact rendered
// form (docs/ARCH.md §8.1); instance-identifier values use it too.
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
			b.WriteString(escapePathValue(kv.Value.Str))
			b.WriteString("']")
		}
		if st.Value != nil {
			b.WriteString("[.='")
			b.WriteString(escapePathValue(st.Value.Str))
			b.WriteString("']")
		}
		if st.Position > 0 {
			b.WriteString("[")
			b.WriteString(strconv.FormatUint(st.Position, 10))
			b.WriteString("]")
		}
	}
	return b.String()
}

// escapePathValue escapes a key/leaf-list value for Path.String: backslash ->
// "\\", single quote -> "\'".
func escapePathValue(s string) string {
	if !strings.ContainsAny(s, `\'`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\', '\'':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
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
		out[i].Position = st.Position
	}
	return out
}

// Equal reports whether p and other have identical steps, keys and values.
func (p Path) Equal(other Path) bool {
	if len(p) != len(other) {
		return false
	}
	for i := range p {
		if p[i].QName != other[i].QName || len(p[i].Keys) != len(other[i].Keys) || p[i].Position != other[i].Position {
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
