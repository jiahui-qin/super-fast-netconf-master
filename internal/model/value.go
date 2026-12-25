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
	// KindInt covers int8/int16/int32. RFC 7951 §6.1: JSON number.
	KindInt
	// KindInt64 covers int64. RFC 7951 §6.1: JSON string.
	KindInt64
	// KindUint covers uint8/uint16/uint32. RFC 7951 §6.1: JSON number.
	KindUint
	// KindUint64 covers uint64. RFC 7951 §6.1: JSON string.
	KindUint64
	// KindDecimal covers decimal64. RFC 7951 §6.1: JSON string (canonical
	// lexical form with fraction-digits digits, e.g. "12.50").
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
	case KindInt64:
		return "int64"
	case KindUint:
		return "uint"
	case KindUint64:
		return "uint64"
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

// IsNumber reports whether values of kind k are encoded as JSON numbers
// under RFC 7951 §6.1. Only int8/int16/int32 (KindInt) and
// uint8/uint16/uint32 (KindUint) are JSON numbers; int64 (KindInt64), uint64
// (KindUint64) and decimal64 (KindDecimal) MUST be JSON strings. boolean is
// JSON bool, empty is [null], and all other kinds are JSON strings.
func (k ValueKind) IsNumber() bool {
	return k == KindInt || k == KindUint
}

// Value is a typed YANG leaf value in canonical lexical form.
//
// Canonical forms (implementations must normalise before storing or comparing):
//   - KindString:  the string itself.
//   - KindInt:     int8/16/32: decimal, optional leading '-', no leading zeros.
//   - KindInt64:   int64: same canonical decimal form; JSON string per RFC 7951.
//   - KindUint:    uint8/16/32: decimal, no leading zeros.
//   - KindUint64:  uint64: same canonical decimal form; JSON string per RFC 7951.
//   - KindDecimal: decimal64: exactly fraction-digits fractional digits; JSON
//     string per RFC 7951 (e.g. "12.50").
//   - KindBool:    "true" or "false" (JSON bool).
//   - KindEmpty:   "" (the presence of the Value is the value; JSON [null]).
//   - KindBinary:  standard base64 with padding (no whitespace/newlines).
//   - KindBits:    bit names separated by single spaces, ascending position order.
//   - KindEnum:    enum name.
//   - KindIdentityRef / KindInstanceID / KindAny:
//     module-name-qualified lexical form ("module:name").
//   - KindLeafRef: never produced for compiled schemas; leafref values use the
//     resolved target type's Kind and canonical form (e.g. a leafref to a
//     uint32 is KindUint [JSON number]; a leafref to int64/decimal64/uint64 is
//     KindInt64/KindDecimal/KindUint64 [JSON string]).
//
// RFC 7951 §6.1 JSON representation by Kind:
//   - JSON number: KindInt (int8/16/32), KindUint (uint8/16/32);
//   - JSON string: KindInt64, KindUint64, KindDecimal, KindString, KindBinary,
//     KindBits, KindEnum, KindIdentityRef, KindInstanceID, KindAny;
//   - JSON bool:   KindBool; JSON [null]: KindEmpty.
//
// Value is comparable with ==; equality is canonical-form equality.
// For a union, Kind reflects the member type selected during decoding so that
// JSON numbers/strings/booleans round-trip correctly.
//
// Values must be constructed with internal/value.Parse / ParseJSON / Validate;
// hand-built Values are only valid in tests.
type Value struct {
	Kind ValueKind
	Str  string
}

// String returns the canonical lexical form.
func (v Value) String() string { return v.Str }

// Int64 parses an integer value of kind KindInt (int8..int32) or KindInt64.
func (v Value) Int64() (int64, error) {
	if v.Kind != KindInt && v.Kind != KindInt64 {
		return 0, fmt.Errorf("value kind %s is not int/int64", v.Kind)
	}
	return strconv.ParseInt(v.Str, 10, 64)
}

// Uint64 parses an unsigned integer value of kind KindUint (uint8..uint32) or
// KindUint64.
func (v Value) Uint64() (uint64, error) {
	if v.Kind != KindUint && v.Kind != KindUint64 {
		return 0, fmt.Errorf("value kind %s is not uint/uint64", v.Kind)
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

// IntValue returns a canonical KindInt value (int8/int16/int32 range).
func IntValue(n int64) Value { return Value{Kind: KindInt, Str: strconv.FormatInt(n, 10)} }

// Int64Value returns a canonical KindInt64 value (int64; JSON string).
func Int64Value(n int64) Value {
	return Value{Kind: KindInt64, Str: strconv.FormatInt(n, 10)}
}

// UintValue returns a canonical KindUint value (uint8/uint16/uint32 range).
func UintValue(n uint64) Value { return Value{Kind: KindUint, Str: strconv.FormatUint(n, 10)} }

// Uint64Value returns a canonical KindUint64 value (uint64; JSON string).
func Uint64Value(n uint64) Value {
	return Value{Kind: KindUint64, Str: strconv.FormatUint(n, 10)}
}

// DecimalValue returns a KindDecimal value (decimal64; JSON string). The
// caller must supply the canonical lexical form (exact fraction-digits
// fractional digits).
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
