package model

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// ValueKind classifies a leaf value. It records both the YANG scalar family
// and how the value is represented in RFC 7951 JSON (number, boolean, string,
// or the special empty encoding).
type ValueKind uint8

const (
	// KindString covers string and any string-like lexical value.
	KindString ValueKind = iota
	// KindInt covers int8/int16/int32/int64.
	KindInt
	// KindUint covers uint8/uint16/uint32/uint64.
	KindUint
	// KindDecimal covers decimal64.
	KindDecimal
	// KindBool covers boolean.
	KindBool
	// KindEmpty covers empty.
	KindEmpty
	// KindBinary covers binary (canonical form is standard base64 with padding).
	KindBinary
	// KindBits covers bits (canonical form is space-separated bit names in
	// ascending position order).
	KindBits
	// KindEnum covers enumeration (canonical form is the enum name).
	KindEnum
	// KindIdentityRef covers identityref (canonical form is "module:identity"
	// using the defining module name, never a prefix).
	KindIdentityRef
	// KindInstanceID covers instance-identifier (canonical form uses
	// "module:name" path steps and schema key order).
	KindInstanceID
	// KindLeafRef is reserved for an unresolved leafref. Compiled leafref
	// types always have Type.LeafRefTarget set, and internal/value.Parse /
	// Validate return a Value with the *target type's* Kind and canonical form
	// (RFC 7951 §6.1), so KindLeafRef is never produced for compiled schemas.
	KindLeafRef
	// KindAny covers anydata/anyxml opaque leaves.
	KindAny
)

// String returns a short name for k.
func (k ValueKind) String() string {
	switch k {
	case KindString:
		return "string"
	case KindInt:
		return "int"
	case KindUint:
		return "uint"
	case KindDecimal:
		return "decimal"
	case KindBool:
		return "bool"
	case KindEmpty:
		return "empty"
	case KindBinary:
		return "binary"
	case KindBits:
		return "bits"
	case KindEnum:
		return "enum"
	case KindIdentityRef:
		return "identityref"
	case KindInstanceID:
		return "instance-identifier"
	case KindLeafRef:
		return "leafref"
	case KindAny:
		return "any"
	default:
		return fmt.Sprintf("kind(%d)", uint8(k))
	}
}

// IsNumber reports whether values of kind k are encoded as JSON numbers.
func (k ValueKind) IsNumber() bool {
	return k == KindInt || k == KindUint || k == KindDecimal
}

// Value is a typed YANG leaf value in canonical lexical form.
//
// Canonical forms (implementations must normalise before storing or comparing):
//   - KindString:  the string itself.
//   - KindInt:     decimal, optional leading '-', no leading zeros ("0" for zero).
//   - KindUint:    decimal, no leading zeros.
//   - KindDecimal: decimal with exactly fraction-digits fractional digits.
//   - KindBool:    "true" or "false".
//   - KindEmpty:   "" (the presence of the Value is the value).
//   - KindBinary:  standard base64 with padding.
//   - KindBits:    bit names separated by single spaces, ascending position order.
//   - KindEnum:    enum name.
//   - KindIdentityRef / KindInstanceID / KindAny:
//     module-name-qualified lexical form ("module:name").
//   - KindLeafRef: never produced for compiled schemas; leafref values use the
//     resolved target type's Kind and canonical form (e.g. a leafref to a
//     uint32 is KindUint and encodes as a JSON number).
//
// Value is comparable with ==; equality is canonical-form equality.
// For a union, Kind reflects the member type selected during decoding so that
// JSON numbers/booleans round-trip correctly.
//
// Values must be constructed with internal/value.Parse / ParseJSON / Validate;
// hand-built Values are only valid in tests.
type Value struct {
	Kind ValueKind
	Str  string
}

// String returns the canonical lexical form.
func (v Value) String() string { return v.Str }

// Int64 parses an integer value. It fails if Kind is not KindInt.
func (v Value) Int64() (int64, error) {
	if v.Kind != KindInt {
		return 0, fmt.Errorf("value kind %s is not int", v.Kind)
	}
	return strconv.ParseInt(v.Str, 10, 64)
}

// Uint64 parses an unsigned integer value. It fails if Kind is not KindUint.
func (v Value) Uint64() (uint64, error) {
	if v.Kind != KindUint {
		return 0, fmt.Errorf("value kind %s is not uint", v.Kind)
	}
	return strconv.ParseUint(v.Str, 10, 64)
}

// Bool parses a boolean value. It fails if Kind is not KindBool.
func (v Value) Bool() (bool, error) {
	if v.Kind != KindBool {
		return false, fmt.Errorf("value kind %s is not bool", v.Kind)
	}
	switch v.Str {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", v.Str)
	}
}

// StringValue returns a KindString value.
func StringValue(s string) Value { return Value{Kind: KindString, Str: s} }

// IntValue returns a canonical KindInt value.
func IntValue(n int64) Value { return Value{Kind: KindInt, Str: strconv.FormatInt(n, 10)} }

// UintValue returns a canonical KindUint value.
func UintValue(n uint64) Value { return Value{Kind: KindUint, Str: strconv.FormatUint(n, 10)} }

// DecimalValue returns a KindDecimal value. The caller must supply the
// canonical lexical form (exact fraction-digits fractional digits).
func DecimalValue(canonical string) Value { return Value{Kind: KindDecimal, Str: canonical} }

// BoolValue returns a KindBool value.
func BoolValue(b bool) Value {
	if b {
		return Value{Kind: KindBool, Str: "true"}
	}
	return Value{Kind: KindBool, Str: "false"}
}

// EmptyValue returns the single KindEmpty value.
func EmptyValue() Value { return Value{Kind: KindEmpty} }

// BinaryValue returns a KindBinary value with base64-encoded payload.
func BinaryValue(b []byte) Value {
	return Value{Kind: KindBinary, Str: base64.StdEncoding.EncodeToString(b)}
}

// BitsValue returns a KindBits value from bit names in canonical order.
func BitsValue(names ...string) Value {
	return Value{Kind: KindBits, Str: strings.Join(names, " ")}
}

// EnumValue returns a KindEnum value.
func EnumValue(name string) Value { return Value{Kind: KindEnum, Str: name} }

// IdentityRefValue returns a KindIdentityRef value ("module:identity").
func IdentityRefValue(module, name string) Value {
	return Value{Kind: KindIdentityRef, Str: module + ":" + name}
}

// InstanceIDValue returns a KindInstanceID value in canonical module-qualified form.
func InstanceIDValue(canonical string) Value { return Value{Kind: KindInstanceID, Str: canonical} }

// LeafRefValue returns a KindLeafRef value.
func LeafRefValue(canonical string) Value { return Value{Kind: KindLeafRef, Str: canonical} }

// AnyValue returns a KindAny value.
func AnyValue(s string) Value { return Value{Kind: KindAny, Str: s} }
