package model

import "regexp"

// SchemaKind classifies a compiled YANG schema node.
type SchemaKind uint8

const (
	SchemaContainer SchemaKind = iota
	SchemaList
	SchemaLeaf
	SchemaLeafList
	SchemaAnyData
	SchemaAnyXML
	SchemaChoice
	SchemaCase
	SchemaRPC
	SchemaAction
	SchemaNotification
	SchemaInput
	SchemaOutput
)

// IsData reports whether nodes of this kind carry data in a data tree
// (container, list, leaf, leaf-list, anydata, anyxml). Choice/case/rpc/action/
// notification/input/output are not data nodes.
func (k SchemaKind) IsData() bool {
	return k == SchemaContainer || k == SchemaList || k == SchemaLeaf ||
		k == SchemaLeafList || k == SchemaAnyData || k == SchemaAnyXML
}

// String returns a short name for k.
func (k SchemaKind) String() string {
	switch k {
	case SchemaContainer:
		return "container"
	case SchemaList:
		return "list"
	case SchemaLeaf:
		return "leaf"
	case SchemaLeafList:
		return "leaf-list"
	case SchemaAnyData:
		return "anydata"
	case SchemaAnyXML:
		return "anyxml"
	case SchemaChoice:
		return "choice"
	case SchemaCase:
		return "case"
	case SchemaRPC:
		return "rpc"
	case SchemaAction:
		return "action"
	case SchemaNotification:
		return "notification"
	case SchemaInput:
		return "input"
	case SchemaOutput:
		return "output"
	default:
		return "unknown"
	}
}

// MustExpr is a YANG must expression (P1 validation).
type MustExpr struct {
	Expr         string
	ErrorMessage string
	ErrorAppTag  string
}

// Range is one inclusive interval from a YANG range or length restriction.
// Min and Max are canonical lexical bounds ("min"/"max" are normalised to the
// type's actual bounds by the schema compiler).
type Range struct {
	Min string
	Max string
}

// Pattern is a YANG pattern restriction.
//
// Expr is the original pattern text translated to Go RE2 syntax (anchored as
// YANG requires). Re is Expr precompiled by the schema compiler and MUST be
// non-nil on every compiled schema so validation never compiles regexps on the
// hot path. internal/value falls back to compiling Expr only for hand-built
// test schemas where Re is nil.
type Pattern struct {
	Expr     string
	Re       *regexp.Regexp
	Inverted bool
}

// Enum is one enumeration item.
type Enum struct {
	Name  string
	Value int32
}

// Bit is one bits item.
type Bit struct {
	Name     string
	Position uint32
}

// TypeKind is the kind of a resolved YANG type.
type TypeKind uint8

const (
	TypeString TypeKind = iota
	TypeInt8
	TypeInt16
	TypeInt32
	TypeInt64
	TypeUint8
	TypeUint16
	TypeUint32
	TypeUint64
	TypeDecimal64
	TypeBoolean
	TypeEmpty
	TypeBinary
	TypeBits
	TypeEnumeration
	TypeUnion
	TypeIdentityRef
	TypeLeafRef
	TypeInstanceIdentifier
)

// String returns a short name for k.
func (k TypeKind) String() string {
	switch k {
	case TypeString:
		return "string"
	case TypeInt8:
		return "int8"
	case TypeInt16:
		return "int16"
	case TypeInt32:
		return "int32"
	case TypeInt64:
		return "int64"
	case TypeUint8:
		return "uint8"
	case TypeUint16:
		return "uint16"
	case TypeUint32:
		return "uint32"
	case TypeUint64:
		return "uint64"
	case TypeDecimal64:
		return "decimal64"
	case TypeBoolean:
		return "boolean"
	case TypeEmpty:
		return "empty"
	case TypeBinary:
		return "binary"
	case TypeBits:
		return "bits"
	case TypeEnumeration:
		return "enumeration"
	case TypeUnion:
		return "union"
	case TypeIdentityRef:
		return "identityref"
	case TypeLeafRef:
		return "leafref"
	case TypeInstanceIdentifier:
		return "instance-identifier"
	default:
		return "unknown"
	}
}

// IsNumeric reports whether the type kind is an integer or decimal64.
func (k TypeKind) IsNumeric() bool {
	switch k {
	case TypeInt8, TypeInt16, TypeInt32, TypeInt64,
		TypeUint8, TypeUint16, TypeUint32, TypeUint64, TypeDecimal64:
		return true
	default:
		return false
	}
}

// Type is a resolved YANG type with all typedef restrictions accumulated.
// Default and Units are resolved onto SchemaNode, not here.
type Type struct {
	Kind TypeKind

	// Ranges are the effective range restrictions (numeric types, decimal64).
	Ranges []Range
	// Lengths are the effective length restrictions (string, binary).
	Lengths []Range
	// Patterns are effective pattern restrictions (string), all must match.
	Patterns []Pattern

	// FractionDigits is set for TypeDecimal64.
	FractionDigits uint8

	// Enums is populated for TypeEnumeration.
	Enums []Enum
	// Bits is populated for TypeBits, in position order.
	Bits []Bit

	// Union holds the member types for TypeUnion, in declaration order.
	Union []*Type

	// IdentityBases holds the base identities for TypeIdentityRef (QName by
	// module name). Multiple bases are YANG 1.1 (P1).
	IdentityBases []QName

	// LeafRefPath is populated for TypeLeafRef. The schema compiler has
	// already resolved every prefix to a module name, e.g.
	// "/exsys:system/exsys:interface/exsys:name" (keys may use current()).
	LeafRefPath string
	// LeafRefTarget is the schema node resolved at compile time from
	// LeafRefPath (a leaf or leaf-list, possibly in another module). The
	// compiler MUST set it on every TypeLeafRef. The target's Type is the
	// referenced leaf's type; internal/value follows LeafRefTarget chains to
	// determine the value's canonical form and JSON representation category
	// (RFC 7951 §6.1: a leafref value is encoded as the target leaf's type).
	LeafRefTarget *SchemaNode
	// RequireInstance is true by default for leafref; HasRequireInstance records
	// whether YANG 1.1 require-instance was explicitly present.
	RequireInstance    bool
	HasRequireInstance bool
}

// SchemaNode is one compiled YANG schema node.
//
// ChildIndex is the O(1) lookup index for direct data children, flattened
// through choice/case nodes (case names never appear in data paths). For
// SchemaRPC and SchemaAction, ChildIndex indexes the effective input
// parameters; for SchemaInput and SchemaOutput it indexes their parameters.
// Data children always have their own QName.Module (augmenting module wins).
//
// Synthetic SchemaInput/SchemaOutput nodes carry QName
// {Module: <rpc/action module>, Name: "input"/"output"} and Parent = the
// RPC/Action node; their Children are the parameters.
type SchemaNode struct {
	QName QName
	Kind  SchemaKind

	Config    bool // effective config true/false
	Mandatory bool
	Presence  bool // container presence statement

	// Default is the effective single default (inherited through typedefs) in
	// the CANONICAL value lexical form produced by internal/value.Parse
	// (identityref module-qualified, union member canonical, int/decimal/etc
	// normalized). It is meaningful only when HasDefault is true: "" is a
	// valid default for string and empty. The schema compiler resolves
	// unqualified default QNames in the module's own namespace and uses
	// internal/value to validate/normalize every default.
	Default    string
	HasDefault bool
	// Defaults holds YANG 1.1 leaf-list default values (multiple defaults) in
	// canonical lexical form, in declaration order. Empty when absent. MVP
	// compiles and retains them; default materialisation/with-defaults is P1.
	Defaults []string
	Units    string
	Type     *Type // leaf / leaf-list only

	Keys          []QName // list keys in declaration order
	Children      []*SchemaNode
	ChildIndex    map[QName]*SchemaNode
	Actions       []*SchemaNode // container/list: YANG 1.1 actions
	Notifications []*SchemaNode // container/list: YANG 1.1 notifications
	Parent        *SchemaNode
	Description   string

	// P1 validation hooks (compiled expressions; empty when absent).
	When string
	Must []MustExpr
	// Unique holds each unique statement as a list of leaf QNames relative to
	// the list entry (direct children only in MVP).
	Unique [][]QName
	// MinElements/MaxElements apply to list/leaf-list; MaxElements == 0 means
	// unbounded.
	MinElements uint32
	MaxElements uint32
	// OrderedBy is the effective YANG ordered-by value for list/leaf-list
	// (zero value OrderedBySystem). MVP compiles and preserves it; codec and
	// datastore preserve Node.Entries/Values order for both values; RFC 7950
	// positional predicates ([N]) are only valid on ordered-by user
	// leaf-lists; RESTCONF insert/point parameters are P2.
	OrderedBy OrderedBy

	// DefaultCase is the default case name for a SchemaChoice.
	DefaultCase string
}

// OrderedBy reflects the YANG ordered-by statement for lists and leaf-lists.
type OrderedBy uint8

const (
	// OrderedBySystem is the default (system-determined order).
	OrderedBySystem OrderedBy = iota
	// OrderedByUser preserves user-specified order.
	OrderedByUser
)

// String returns the YANG spelling of o.
func (o OrderedBy) String() string {
	switch o {
	case OrderedBySystem:
		return "system"
	case OrderedByUser:
		return "user"
	default:
		return "unknown"
	}
}

// Child returns the direct data child with QName q, looking through
// choice/case nodes. It returns nil when absent.
func (n *SchemaNode) Child(q QName) *SchemaNode {
	if n == nil || n.ChildIndex == nil {
		return nil
	}
	return n.ChildIndex[q]
}

// Action returns the action child with QName q, or nil.
func (n *SchemaNode) Action(q QName) *SchemaNode {
	if n == nil {
		return nil
	}
	for _, a := range n.Actions {
		if a.QName == q {
			return a
		}
	}
	return nil
}

// Notification returns the nested notification child with QName q, or nil.
func (n *SchemaNode) Notification(q QName) *SchemaNode {
	if n == nil {
		return nil
	}
	for _, x := range n.Notifications {
		if x.QName == q {
			return x
		}
	}
	return nil
}

// Input returns the SchemaInput child of an RPC/action node, or nil.
func (n *SchemaNode) Input() *SchemaNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == SchemaInput {
			return c
		}
	}
	return nil
}

// Output returns the SchemaOutput child of an RPC/action node, or nil.
func (n *SchemaNode) Output() *SchemaNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Kind == SchemaOutput {
			return c
		}
	}
	return nil
}

// Import records one YANG import statement.
type Import struct {
	Module   string
	Revision string
	Prefix   string
}

// Module is metadata for one loaded YANG module.
type Module struct {
	Name        string
	Revision    string // "" if the module has no revision statement
	Namespace   string
	Prefix      string
	YangVersion string // "1.0" or "1.1"
	Imports     []Import
	Includes    []string
	// Features lists the enabled feature names for this module, sorted
	// ascending. MVP compiler: every declared feature is enabled and listed
	// here; the schema is not pruned by if-feature. P1 feature selection may
	// disable features (then only enabled names are listed and schema pruned).
	Features []string
	// Deviations lists names of deviation modules applied to this module (P1).
	Deviations []string
	// Source is the original YANG text, used by NETCONF get-schema.
	Source string
	// Origin identifies where the module came from ("embedded:...", file path).
	Origin string
	// SHA256 is the hex digest of Source.
	SHA256 string
}

// Identity is one YANG identity.
type Identity struct {
	QName       QName
	Bases       []QName
	Description string
}

// Schema is the immutable compiled model context shared by all components.
type Schema struct {
	Modules           []*Module
	ModuleIndex       map[string]*Module
	Data              []*SchemaNode
	DataIndex         map[QName]*SchemaNode
	RPCs              []*SchemaNode
	RPCIndex          map[QName]*SchemaNode
	Notifications     []*SchemaNode
	NotificationIndex map[QName]*SchemaNode
	Identities        []*Identity
	IdentityIndex     map[QName]*Identity
	// ModuleSetID is a deterministic digest over the loaded modules (RFC 8525).
	ModuleSetID string
}

// Module returns the loaded module with name, or nil.
func (s *Schema) Module(name string) *Module {
	if s == nil {
		return nil
	}
	return s.ModuleIndex[name]
}

// RootData returns the top-level data node with QName q, or nil.
func (s *Schema) RootData(q QName) *SchemaNode {
	if s == nil {
		return nil
	}
	return s.DataIndex[q]
}

// Identity returns the identity with QName q, or nil.
func (s *Schema) Identity(q QName) *Identity {
	if s == nil {
		return nil
	}
	return s.IdentityIndex[q]
}

// RPC returns the top-level RPC with QName q, or nil.
func (s *Schema) RPC(q QName) *SchemaNode {
	if s == nil {
		return nil
	}
	return s.RPCIndex[q]
}

// Notification returns the top-level notification with QName q, or nil.
func (s *Schema) Notification(q QName) *SchemaNode {
	if s == nil {
		return nil
	}
	return s.NotificationIndex[q]
}

// DerivesFrom reports whether identity q is base or is transitively derived
// from base via identity base statements. Unknown identities (q or base not in
// IdentityIndex) return false, including the q == base case.
func (s *Schema) DerivesFrom(q, base QName) bool {
	if s == nil || q.IsZero() || base.IsZero() {
		return false
	}
	if s.IdentityIndex[q] == nil || s.IdentityIndex[base] == nil {
		return false
	}
	if q == base {
		return true
	}
	seen := make(map[QName]bool)
	stack := []QName{q}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[cur] {
			continue
		}
		seen[cur] = true
		id := s.IdentityIndex[cur]
		if id == nil {
			continue
		}
		for _, b := range id.Bases {
			if b == base {
				return true
			}
			stack = append(stack, b)
		}
	}
	return false
}
