// Package value owns scalar YANG value parsing, normalization and schema
// validation. It is the single implementation of these rules for every layer:
// internal/codec, internal/datastore, internal/netconf and internal/restconf
// must call Parse / ParseJSON / Validate instead of reimplementing type rules.
//
// It depends only on internal/model and the standard library.
//
// Rules implemented (RFC 7950 §9, RFC 7951 §6):
//   - canonical lexical forms for every built-in type (see model.Value);
//   - range / length / pattern / enum / bits / binary / decimal64 checks;
//   - union member selection (declaration order for lexical input; JSON
//     category restriction for JSON input) and nested unions;
//   - identityref qualification and derivation against model.Schema;
//   - leafref resolution to the compile-time target type (Type.LeafRefTarget):
//     the returned Value carries the TARGET type's Kind and canonical form
//     (a leafref to uint32 is KindUint and is encoded as a JSON number);
//   - instance-identifier syntax, schema path validation and canonicalization.
//
// Instance-existence checks for leafref (require-instance) evaluate the data
// tree and belong to internal/datastore; this package resolves the target type.
package value

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"lighty-go/internal/model"
)

// JSONKind is the JSON scalar category of a JSON input token (RFC 7951).
type JSONKind uint8

const (
	JSONString JSONKind = iota
	JSONNumber
	JSONBool
	JSONNull // only valid for empty, represented as [null] by the codec
)

// String returns a short name for k.
func (k JSONKind) String() string {
	switch k {
	case JSONString:
		return "string"
	case JSONNumber:
		return "number"
	case JSONBool:
		return "bool"
	case JSONNull:
		return "null"
	default:
		return "unknown"
	}
}

const (
	minInt8   = -1 << 7
	maxInt8   = 1<<7 - 1
	minInt16  = -1 << 15
	maxInt16  = 1<<15 - 1
	minInt32  = -1 << 31
	maxInt32  = 1<<31 - 1
	minInt64  = -1 << 63
	maxInt64  = 1<<63 - 1
	maxUint8  = 1<<8 - 1
	maxUint16 = 1<<16 - 1
	maxUint32 = 1<<32 - 1
	maxUint64 = 1<<64 - 1
)

func invalid(format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, fmt.Sprintf(format, args...))
}

func schemaErr(format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, fmt.Sprintf(format, args...))
}

// EffectiveType follows TypeLeafRef chains to the underlying concrete type.
// It returns operation-failed for nil types, unresolved LeafRefTarget, or
// cycles (the schema compiler must reject cycles at load time).
func EffectiveType(t *model.Type) (*model.Type, *model.Error) {
	if t == nil {
		return nil, schemaErr("value: nil type")
	}
	if t.Kind != model.TypeLeafRef {
		// Fast path: no allocation for the common non-leafref case.
		return t, nil
	}
	seen := make(map[*model.Type]bool)
	for t.Kind == model.TypeLeafRef {
		if seen[t] {
			return nil, schemaErr("leafref type cycle")
		}
		seen[t] = true
		if t.LeafRefTarget == nil || t.LeafRefTarget.Type == nil {
			return nil, schemaErr("leafref type has no resolved target (LeafRefTarget=%v)", t.LeafRefPath)
		}
		t = t.LeafRefTarget.Type
	}
	return t, nil
}

// Parse parses a YANG lexical representation (XML form) against t and returns
// a canonical Value. schema may be nil only for types that do not reference
// identities or schema paths (identityref, leafref, instance-identifier need
// schema); codecs and datastores always pass the compiled schema.
func Parse(schema *model.Schema, t *model.Type, lexical string) (model.Value, *model.Error) {
	if t == nil {
		return model.Value{}, schemaErr("value: nil type")
	}
	if t.Kind == model.TypeLeafRef {
		et, err := EffectiveType(t)
		if err != nil {
			return model.Value{}, err
		}
		return Parse(schema, et, lexical)
	}
	if t.Kind == model.TypeUnion {
		for _, m := range t.Union {
			if m == nil {
				continue
			}
			if v, err := Parse(schema, m, lexical); err == nil {
				return v, nil
			}
		}
		return model.Value{}, invalid("value %q is not valid for any member of union type", lexical)
	}
	switch t.Kind {
	case model.TypeString:
		return parseString(t, lexical)
	case model.TypeInt8, model.TypeInt16, model.TypeInt32, model.TypeInt64:
		return parseInt(t, lexical)
	case model.TypeUint8, model.TypeUint16, model.TypeUint32, model.TypeUint64:
		return parseUint(t, lexical)
	case model.TypeDecimal64:
		return parseDecimal(t, lexical)
	case model.TypeBoolean:
		return parseBool(lexical)
	case model.TypeEmpty:
		if lexical != "" {
			return model.Value{}, invalid("empty value must have no content, got %q", lexical)
		}
		return model.EmptyValue(), nil
	case model.TypeBinary:
		return parseBinary(t, lexical)
	case model.TypeBits:
		return parseBits(t, lexical)
	case model.TypeEnumeration:
		return parseEnum(t, lexical)
	case model.TypeIdentityRef:
		return parseIdentityRef(schema, t, lexical)
	case model.TypeInstanceIdentifier:
		return parseInstanceIDValue(schema, t, lexical)
	default:
		return model.Value{}, schemaErr("unsupported type kind %s", t.Kind)
	}
}

// ParseJSON parses a JSON scalar token against t per RFC 7951. token is the
// decoded string content for JSONString, the number literal for JSONNumber,
// "true"/"false" for JSONBool, and "" for JSONNull.
func ParseJSON(schema *model.Schema, t *model.Type, kind JSONKind, token string) (model.Value, *model.Error) {
	if t == nil {
		return model.Value{}, schemaErr("value: nil type")
	}
	if t.Kind == model.TypeLeafRef {
		et, err := EffectiveType(t)
		if err != nil {
			return model.Value{}, err
		}
		return ParseJSON(schema, et, kind, token)
	}
	if t.Kind == model.TypeUnion {
		for _, m := range t.Union {
			if m == nil {
				continue
			}
			em, err := EffectiveType(m)
			if err != nil {
				return model.Value{}, err
			}
			if !jsonCompatible(em, kind) {
				continue
			}
			if v, err := ParseJSON(schema, m, kind, token); err == nil {
				return v, nil
			}
		}
		return model.Value{}, invalid("JSON %s value %q is not valid for any member of union type", kind, token)
	}
	switch kind {
	case JSONNull:
		if t.Kind == model.TypeEmpty {
			return model.EmptyValue(), nil
		}
		return model.Value{}, invalid("JSON null is only valid for type empty, not %s", t.Kind)
	case JSONBool:
		if t.Kind != model.TypeBoolean {
			return model.Value{}, invalid("JSON boolean is not valid for type %s", t.Kind)
		}
		return parseBool(token)
	case JSONNumber:
		// RFC 7951 §6.1: only int8/int16/int32 and uint8/uint16/uint32 are
		// JSON numbers. int64/uint64/decimal64 MUST be JSON strings (handled
		// in the JSONString branch below).
		if !isJSONNumberToken(token) {
			return model.Value{}, invalid("token %q is not a valid JSON number", token)
		}
		switch t.Kind {
		case model.TypeInt8, model.TypeInt16, model.TypeInt32:
			return parseInt(t, token)
		case model.TypeUint8, model.TypeUint16, model.TypeUint32:
			return parseUint(t, token)
		case model.TypeInt64, model.TypeUint64, model.TypeDecimal64:
			return model.Value{}, invalid("RFC 7951 requires %s to be encoded as a JSON string, not a JSON number", t.Kind)
		default:
			return model.Value{}, invalid("JSON number is not valid for type %s", t.Kind)
		}
	case JSONString:
		switch t.Kind {
		case model.TypeString:
			return parseString(t, token)
		case model.TypeBinary:
			return parseBinary(t, token)
		case model.TypeBits:
			return parseBits(t, token)
		case model.TypeEnumeration:
			return parseEnum(t, token)
		case model.TypeIdentityRef:
			return parseIdentityRef(schema, t, token)
		case model.TypeInstanceIdentifier:
			return parseInstanceIDValue(schema, t, token)
		case model.TypeInt64, model.TypeUint64:
			if !isStrictIntegerToken(token) {
				return model.Value{}, invalid("JSON string %q is not a canonical integer representation for %s", token, t.Kind)
			}
			if t.Kind == model.TypeInt64 {
				return parseInt(t, token)
			}
			return parseUint(t, token)
		case model.TypeDecimal64:
			if !isStrictDecimalToken(token) {
				return model.Value{}, invalid("JSON string %q is not a valid decimal64 representation", token)
			}
			return parseDecimal(t, token)
		default:
			return model.Value{}, invalid("JSON string is not valid for type %s", t.Kind)
		}
	default:
		return model.Value{}, schemaErr("unknown JSON kind %d", kind)
	}
}

// jsonCompatible reports whether an effective (non-leafref) type can accept a
// JSON scalar of category kind.
//
// A union (including a nested union member) is always compatible here: its
// members are recursively filtered/selected by ParseJSON, which checks each
// member's effective category. Returning true for TypeUnion for every JSON
// category is what makes nested union JSON number/bool/null work.
func jsonCompatible(eff *model.Type, kind JSONKind) bool {
	if eff == nil {
		return false
	}
	if eff.Kind == model.TypeUnion {
		return true
	}
	switch kind {
	case JSONNull:
		return eff.Kind == model.TypeEmpty
	case JSONBool:
		return eff.Kind == model.TypeBoolean
	case JSONNumber:
		// RFC 7951 §6.1: only 32-bit-or-smaller integers are JSON numbers.
		switch eff.Kind {
		case model.TypeInt8, model.TypeInt16, model.TypeInt32,
			model.TypeUint8, model.TypeUint16, model.TypeUint32:
			return true
		}
		return false
	case JSONString:
		switch eff.Kind {
		case model.TypeString, model.TypeBinary, model.TypeBits,
			model.TypeEnumeration, model.TypeIdentityRef,
			model.TypeInstanceIdentifier,
			model.TypeInt64, model.TypeUint64, model.TypeDecimal64:
			return true
		}
		return false
	}
	return false
}

// isJSONNumberToken validates RFC 8259 JSON number syntax: optional '-', an
// integer part (0 or [1-9][0-9]*), optional fraction ('.' 1*digit) and optional
// exponent (e/E [+-] 1*digit). This rejects "+5", "007", ".5", "1.", "0x10".
// Note: YANG int/uint/decimal parsing in this package does not implement
// exponent notation, so "1e2" passes this lexical check but is then rejected
// by parseInt/parseDecimal as invalid (documented MVP limitation).
func isJSONNumberToken(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

// isStrictIntegerToken validates the canonical integer form accepted in JSON
// strings for int64/uint64: optional '-', no '+', no leading zeros, no
// whitespace/exponent. Caller enforces the unsigned range for uint64.
func isStrictIntegerToken(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	if s[i] == '0' {
		return i == len(s)-1
	}
	if s[i] < '1' || s[i] > '9' {
		return false
	}
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i == len(s)
}

// isStrictDecimalToken validates the decimal string form accepted for
// decimal64 JSON strings: optional '-', canonical integer part (no leading
// zeros except "0"), optional fraction ('.' 1*digits), no '+', whitespace or
// exponent. Fraction length is checked by parseDecimal against fraction-digits.
func isStrictDecimalToken(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}

// Validate checks that v is a canonical Value valid for t (and schema for
// identityref / leafref target type / instance-identifier). It returns nil or
// an *model.Error (usually invalid-value). anydata/anyxml nodes are not passed
// here.
func Validate(schema *model.Schema, t *model.Type, v model.Value) *model.Error {
	if t == nil {
		return schemaErr("value: nil type")
	}
	eff, err := EffectiveType(t)
	if err != nil {
		return err
	}
	kind, ok := jsonKindForValue(v.Kind)
	if !ok {
		return invalid("value kind %s cannot be validated against type %s", v.Kind, eff.Kind)
	}
	if eff.Kind == model.TypeUnion {
		for _, m := range eff.Union {
			if m == nil {
				continue
			}
			pv, perr := ParseJSON(schema, m, kind, v.Str)
			if perr == nil && pv == v {
				return nil
			}
		}
		return invalid("value %q (%s) is not valid for union type", v.Str, v.Kind)
	}
	if !jsonCompatible(eff, kind) {
		return invalid("value %q has JSON category %s, not valid for type %s", v.Str, kind, eff.Kind)
	}
	pv, perr := ParseJSON(schema, eff, kind, v.Str)
	if perr != nil {
		return perr
	}
	if pv != v {
		return invalid("value %q (%s) is not canonical for type %s (canonical %q kind %s)", v.Str, v.Kind, eff.Kind, pv.Str, pv.Kind)
	}
	return nil
}

func jsonKindForValue(k model.ValueKind) (JSONKind, bool) {
	switch k {
	case model.KindInt, model.KindUint:
		return JSONNumber, true
	case model.KindInt64, model.KindUint64, model.KindDecimal:
		return JSONString, true
	case model.KindBool:
		return JSONBool, true
	case model.KindEmpty:
		return JSONNull, true
	case model.KindString, model.KindBinary, model.KindBits, model.KindEnum,
		model.KindIdentityRef, model.KindInstanceID:
		return JSONString, true
	default:
		return JSONString, false
	}
}

func parseString(t *model.Type, lexical string) (model.Value, *model.Error) {
	if err := checkLengths(t.Lengths, uint64(utf8.RuneCountInString(lexical))); err != nil {
		return model.Value{}, err
	}
	for _, p := range t.Patterns {
		matched, err := matchPattern(p, lexical)
		if err != nil {
			return model.Value{}, schemaErr("pattern %q: %v", p.Expr, err)
		}
		if !matched {
			return model.Value{}, invalid("value %q does not match pattern %q", lexical, p.Expr)
		}
	}
	return model.StringValue(lexical), nil
}

func matchPattern(p model.Pattern, s string) (bool, error) {
	re := p.Re
	if re == nil {
		var err error
		re, err = regexp.Compile(p.Expr)
		if err != nil {
			return false, err
		}
	}
	m := re.MatchString(s)
	if p.Inverted {
		m = !m
	}
	return m, nil
}

func intBounds(k model.TypeKind) (int64, int64) {
	switch k {
	case model.TypeInt8:
		return minInt8, maxInt8
	case model.TypeInt16:
		return minInt16, maxInt16
	case model.TypeInt32:
		return minInt32, maxInt32
	case model.TypeInt64:
		return minInt64, maxInt64
	}
	return 0, 0
}

func uintBounds(k model.TypeKind) (uint64, uint64) {
	switch k {
	case model.TypeUint8:
		return 0, maxUint8
	case model.TypeUint16:
		return 0, maxUint16
	case model.TypeUint32:
		return 0, maxUint32
	case model.TypeUint64:
		return 0, maxUint64
	}
	return 0, 0
}

func parseInt(t *model.Type, raw string) (model.Value, *model.Error) {
	// Strict lexical: surrounding whitespace is not accepted (RFC 7950 §9.2;
	// JSON numbers never contain spaces).
	s := raw
	if s == "" {
		return model.Value{}, invalid("empty value for %s", t.Kind)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return model.Value{}, invalid("value %q is not a valid %s", raw, t.Kind)
	}
	lo, hi := intBounds(t.Kind)
	if n < lo || n > hi {
		return model.Value{}, invalid("value %d is out of range for %s", n, t.Kind)
	}
	if err := checkRangesSigned(t.Ranges, t.Kind, n); err != nil {
		return model.Value{}, err
	}
	if t.Kind == model.TypeInt64 {
		return model.Int64Value(n), nil
	}
	return model.IntValue(n), nil
}

func parseUint(t *model.Type, raw string) (model.Value, *model.Error) {
	s := raw
	if s == "" {
		return model.Value{}, invalid("empty value for %s", t.Kind)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return model.Value{}, invalid("value %q is not a valid %s", raw, t.Kind)
	}
	lo, hi := uintBounds(t.Kind)
	if n < lo || n > hi {
		return model.Value{}, invalid("value %d is out of range for %s", n, t.Kind)
	}
	if err := checkRangesUnsigned(t.Ranges, t.Kind, n); err != nil {
		return model.Value{}, err
	}
	if t.Kind == model.TypeUint64 {
		return model.Uint64Value(n), nil
	}
	return model.UintValue(n), nil
}

func checkRangesSigned(ranges []model.Range, k model.TypeKind, n int64) *model.Error {
	if len(ranges) == 0 {
		return nil
	}
	for _, r := range ranges {
		lo, err := parseSignedBound(r.Min, k)
		if err != nil {
			return err
		}
		hiV, err := parseSignedBound(r.Max, k)
		if err != nil {
			return err
		}
		if lo > hiV {
			return schemaErr("invalid range %q..%q", r.Min, r.Max)
		}
		if n >= lo && n <= hiV {
			return nil
		}
	}
	return invalid("value %d is outside range", n)
}

func parseSignedBound(s string, k model.TypeKind) (int64, *model.Error) {
	switch strings.TrimSpace(s) {
	case "min":
		return minInt64For(k), nil
	case "max":
		return maxInt64For(k), nil
	}
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, schemaErr("invalid range bound %q for %s", s, k)
	}
	return v, nil
}

func minInt64For(k model.TypeKind) int64 {
	lo, _ := intBounds(k)
	return lo
}

func maxInt64For(k model.TypeKind) int64 {
	_, hi := intBounds(k)
	return hi
}

func checkRangesUnsigned(ranges []model.Range, k model.TypeKind, n uint64) *model.Error {
	if len(ranges) == 0 {
		return nil
	}
	_, typeHi := uintBounds(k)
	for _, r := range ranges {
		lo, err := parseUnsignedBound(r.Min, typeHi)
		if err != nil {
			return err
		}
		hiV, err := parseUnsignedBound(r.Max, typeHi)
		if err != nil {
			return err
		}
		if lo > hiV {
			return schemaErr("invalid range %q..%q", r.Min, r.Max)
		}
		if n >= lo && n <= hiV {
			return nil
		}
	}
	return invalid("value %d is outside range", n)
}

func parseUnsignedBound(s string, typeBound uint64) (uint64, *model.Error) {
	switch strings.TrimSpace(s) {
	case "min":
		return 0, nil
	case "max":
		return typeBound, nil
	}
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, schemaErr("invalid range bound %q", s)
	}
	return v, nil
}

func checkLengths(lengths []model.Range, n uint64) *model.Error {
	if len(lengths) == 0 {
		return nil
	}
	for _, r := range lengths {
		lo, hi, err := parseLengthRange(r)
		if err != nil {
			return err
		}
		if n >= lo && n <= hi {
			return nil
		}
	}
	return invalid("length %d is outside length range", n)
}

func parseLengthRange(r model.Range) (uint64, uint64, *model.Error) {
	lo, err := parseUnsignedBound(r.Min, maxUint64)
	if err != nil {
		return 0, 0, err
	}
	hi, err := parseUnsignedBound(r.Max, maxUint64)
	if err != nil {
		return 0, 0, err
	}
	if lo > hi {
		return 0, 0, schemaErr("invalid length range %q..%q", r.Min, r.Max)
	}
	return lo, hi, nil
}

func parseBool(raw string) (model.Value, *model.Error) {
	switch raw {
	case "true":
		return model.BoolValue(true), nil
	case "false":
		return model.BoolValue(false), nil
	default:
		return model.Value{}, invalid("value %q is not a valid boolean", raw)
	}
}

func parseDecimal(t *model.Type, raw string) (model.Value, *model.Error) {
	fd := int(t.FractionDigits)
	if fd < 1 || fd > 18 {
		return model.Value{}, schemaErr("invalid decimal64 fraction-digits %d", fd)
	}
	scaled, err := parseDecimalScaled(raw, fd)
	if err != nil {
		return model.Value{}, err
	}
	if len(t.Ranges) > 0 {
		matched := false
		for _, r := range t.Ranges {
			lo, hi, rerr := parseDecimalRange(r, fd)
			if rerr != nil {
				return model.Value{}, rerr
			}
			if scaled >= lo && scaled <= hi {
				matched = true
				break
			}
		}
		if !matched {
			return model.Value{}, invalid("value %q is outside decimal64 range", raw)
		}
	}
	return model.DecimalValue(formatDecimal(scaled, fd)), nil
}

func parseDecimalRange(r model.Range, fd int) (int64, int64, *model.Error) {
	parseBound := func(s string) (int64, *model.Error) {
		switch strings.TrimSpace(s) {
		case "min":
			return minInt64, nil
		case "max":
			return maxInt64, nil
		}
		return parseDecimalScaled(strings.TrimSpace(s), fd)
	}
	lo, err := parseBound(r.Min)
	if err != nil {
		return 0, 0, schemaErr("invalid decimal range bound %q: %s", r.Min, err.Message)
	}
	hi, err := parseBound(r.Max)
	if err != nil {
		return 0, 0, schemaErr("invalid decimal range bound %q: %s", r.Max, err.Message)
	}
	if lo > hi {
		return 0, 0, schemaErr("invalid decimal range %q..%q", r.Min, r.Max)
	}
	return lo, hi, nil
}

// parseDecimalScaled parses a plain decimal lexical ("-12.50", "12", "0.5")
// into an int64 scaled by 10^fd. Strict RFC 7950 §9.3.1 lexical: no surrounding
// whitespace, no exponent, and fractional digits MUST NOT exceed fd (even if
// the extra digits are zero). Fewer fractional digits are padded with zeros;
// the canonical form always has exactly fd fractional digits.
func parseDecimalScaled(s string, fd int) (int64, *model.Error) {
	if s == "" {
		return 0, invalid("empty decimal64 value")
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return 0, invalid("invalid decimal64 value")
	}
	intPart, fracPart := s, ""
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		intPart, fracPart = s[:dot], s[dot+1:]
		if fracPart == "" || intPart == "" {
			return 0, invalid("invalid decimal64 value %q", s)
		}
	}
	if !allDigits(intPart) || (fracPart != "" && !allDigits(fracPart)) {
		return 0, invalid("invalid decimal64 value")
	}
	if len(fracPart) > fd {
		return 0, invalid("decimal64 lexical value has %d fraction digits, maximum is fraction-digits=%d", len(fracPart), fd)
	}
	fracPart += strings.Repeat("0", fd-len(fracPart))
	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		digits = "0"
	}
	if neg && digits != "0" {
		digits = "-" + digits
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, invalid("decimal64 value out of range")
	}
	return n, nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func formatDecimal(scaled int64, fd int) string {
	neg := scaled < 0
	var mag uint64
	if neg {
		mag = uint64(-(scaled + 1))
		mag++
	} else {
		mag = uint64(scaled)
	}
	digits := strconv.FormatUint(mag, 10)
	if len(digits) <= fd {
		digits = strings.Repeat("0", fd+1-len(digits)) + digits
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	b.WriteString(digits[:len(digits)-fd])
	b.WriteByte('.')
	b.WriteString(digits[len(digits)-fd:])
	return b.String()
}

func parseBinary(t *model.Type, raw string) (model.Value, *model.Error) {
	// Strict base64 (RFC 4648 standard alphabet + padding): reject CR/LF and
	// all whitespace. Go's base64.StdEncoding.DecodeString silently ignores
	// '\r' and '\n', so validate the alphabet and length explicitly first.
	if !isStrictBase64(raw) {
		return model.Value{}, invalid("value is not strict base64 (only A-Z a-z 0-9 + / =, padded, no whitespace)")
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return model.Value{}, invalid("value is not valid base64: %v", err)
	}
	if err := checkLengths(t.Lengths, uint64(len(b))); err != nil {
		return model.Value{}, err
	}
	return model.BinaryValue(b), nil
}

// isStrictBase64 checks standard base64 alphabet, padded length multiple of
// four, and '=' only in the final two positions. Empty input is valid.
func isStrictBase64(s string) bool {
	if s == "" {
		return true
	}
	if len(s)%4 != 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
		case c == '=':
			if i < len(s)-2 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func parseBits(t *model.Type, raw string) (model.Value, *model.Error) {
	// Strict bits lexical: names separated by single spaces, no leading,
	// trailing, or repeated whitespace, no tabs/newlines. Empty means no bits.
	if raw == "" {
		return model.BitsValue(), nil
	}
	if strings.HasPrefix(raw, " ") || strings.HasSuffix(raw, " ") || strings.Contains(raw, "  ") ||
		strings.ContainsAny(raw, "\t\n\r") {
		return model.Value{}, invalid("bits value %q has invalid whitespace", raw)
	}
	fields := strings.Split(raw, " ")
	positions := make(map[string]uint32, len(t.Bits))
	for _, b := range t.Bits {
		positions[b.Name] = b.Position
	}
	type nb struct {
		name string
		pos  uint32
	}
	seen := make(map[string]bool, len(fields))
	list := make([]nb, 0, len(fields))
	for _, f := range fields {
		pos, ok := positions[f]
		if !ok {
			return model.Value{}, invalid("unknown bit %q", f)
		}
		if seen[f] {
			return model.Value{}, invalid("duplicate bit %q", f)
		}
		seen[f] = true
		list = append(list, nb{name: f, pos: pos})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].pos < list[j].pos })
	names := make([]string, len(list))
	for i, b := range list {
		names[i] = b.name
	}
	return model.BitsValue(names...), nil
}

func parseEnum(t *model.Type, raw string) (model.Value, *model.Error) {
	s := raw
	for _, e := range t.Enums {
		if e.Name == s {
			return model.EnumValue(s), nil
		}
	}
	return model.Value{}, invalid("value %q is not a valid enumeration item", raw)
}

func parseIdentityRef(schema *model.Schema, t *model.Type, raw string) (model.Value, *model.Error) {
	// value.Parse accepts canonical module-name qualification only. XML codecs
	// must resolve in-scope xmlns prefixes to module names first (see
	// codec.ResolveIdentityRefXML); JSON already uses module names.
	s := raw
	q, err := model.ParseQName(s)
	if err != nil || q.Module == "" || q.Name == "" {
		return model.Value{}, invalid("identityref value %q must be module-qualified (module:identity); XML prefixes must be resolved by the codec first", raw)
	}
	if schema == nil {
		return model.Value{}, schemaErr("identityref requires a compiled schema")
	}
	if schema.Identity(q) == nil {
		return model.Value{}, invalid("unknown identity %q", s)
	}
	if len(t.IdentityBases) == 0 {
		return model.Value{}, schemaErr("identityref type on %s has no base identity", q)
	}
	for _, base := range t.IdentityBases {
		// The base identity itself is abstract and not an assignable value
		// (protocol-scope Y-06); only strictly derived identities are valid.
		if q == base || !schema.DerivesFrom(q, base) {
			return model.Value{}, invalid("identity %q is not derived from base %q", s, base)
		}
	}
	return model.IdentityRefValue(q.Module, q.Name), nil
}

func parseInstanceIDValue(schema *model.Schema, t *model.Type, raw string) (model.Value, *model.Error) {
	if schema == nil {
		return model.Value{}, schemaErr("instance-identifier requires a compiled schema")
	}
	p, err := ParseInstanceID(schema, raw)
	if err != nil {
		return model.Value{}, err
	}
	return model.InstanceIDValue(p.String()), nil
}

// ParseInstanceID parses an instance-identifier lexical value using module-name
// qualified steps (as produced by model.Path.String), validates every step
// against schema, normalizes list key and leaf-list values through Parse, and
// returns the canonical Path.
//
// Grammar: "/" step ("/" step)*; step = qname predicate*; predicate =
// "[" ( qname | "." ) "=" "'" value "'" "]". Within a quoted value, "\\" and
// "\'" are escapes. A list step must carry exactly the schema's keys (in any
// predicate order); they are returned in schema key order. Leaf-list values use
// the "[.='value']" predicate.
func ParseInstanceID(schema *model.Schema, lexical string) (model.Path, *model.Error) {
	if schema == nil {
		return nil, schemaErr("instance-identifier requires a compiled schema")
	}
	s := lexical
	if len(s) == 0 || s[0] != '/' {
		return nil, invalid("instance-identifier %q must start with '/'", lexical)
	}
	i := 1
	var raw model.Path
	for {
		if i >= len(s) {
			if len(raw) == 0 {
				return nil, invalid("instance-identifier %q has no steps", lexical)
			}
			break
		}
		start := i
		for i < len(s) && s[i] != '/' && s[i] != '[' {
			i++
		}
		name := strings.TrimSpace(s[start:i])
		q, err := model.ParseQName(name)
		if err != nil || q.Module == "" || q.Name == "" {
			return nil, invalid("invalid node name %q in instance-identifier", name)
		}
		step := model.PathStep{QName: q}
		for i < len(s) && s[i] == '[' {
			i++
			for i < len(s) && s[i] == ' ' {
				i++
			}
			pstart := i
			for i < len(s) && s[i] != '=' && s[i] != ']' {
				i++
			}
			if i >= len(s) {
				return nil, invalid("unterminated predicate in instance-identifier %q", lexical)
			}
			predTok := strings.TrimSpace(s[pstart:i])
			if s[i] == ']' {
				// RFC 7950 positional predicate: "[" positive-integer-value "]".
				i++ // ']'
				if predTok == "" || predTok[0] == '0' || !allDigits(predTok) {
					return nil, invalid("invalid positional predicate [%s] in instance-identifier %q", predTok, lexical)
				}
				pos, perr := strconv.ParseUint(predTok, 10, 64)
				if perr != nil || pos == 0 {
					return nil, invalid("invalid positional predicate [%s] in instance-identifier %q", predTok, lexical)
				}
				if step.Position != 0 || step.Value != nil || len(step.Keys) > 0 {
					return nil, invalid("mixed or duplicate predicates in instance-identifier %q", lexical)
				}
				step.Position = pos
				continue
			}
			// Key or leaf-list value predicate: "[" key "=" quoted "]".
			keyName := predTok
			i++ // '='
			for i < len(s) && s[i] == ' ' {
				i++
			}
			if i >= len(s) || (s[i] != '\'' && s[i] != '"') {
				return nil, invalid("predicate value must be single- or double-quoted in instance-identifier %q", lexical)
			}
			quote := s[i]
			i++
			var vb strings.Builder
			closed := false
			for i < len(s) {
				c := s[i]
				if c == '\\' {
					if i+1 >= len(s) {
						return nil, invalid("dangling escape in instance-identifier %q", lexical)
					}
					vb.WriteByte(s[i+1])
					i += 2
					continue
				}
				if c == quote {
					i++
					closed = true
					break
				}
				vb.WriteByte(c)
				i++
			}
			if !closed {
				return nil, invalid("unterminated quoted value in instance-identifier %q", lexical)
			}
			for i < len(s) && s[i] == ' ' {
				i++
			}
			if i >= len(s) || s[i] != ']' {
				return nil, invalid("missing ']' in instance-identifier %q", lexical)
			}
			i++
			val := vb.String()
			if step.Position != 0 {
				return nil, invalid("mixed positional and value predicates in instance-identifier %q", lexical)
			}
			if keyName == "." {
				if step.Value != nil {
					return nil, invalid("duplicate leaf-list predicate in instance-identifier %q", lexical)
				}
				v := model.StringValue(val)
				step.Value = &v
				continue
			}
			kq, err := model.ParseQName(keyName)
			if err != nil || kq.Module == "" || kq.Name == "" {
				return nil, invalid("invalid key name %q in instance-identifier", keyName)
			}
			step.Keys = append(step.Keys, model.KeyValue{QName: kq, Value: model.StringValue(val)})
		}
		if step.Value != nil && len(step.Keys) > 0 {
			return nil, invalid("mixed key and leaf-list predicates in instance-identifier %q", lexical)
		}
		raw = append(raw, step)
		if i >= len(s) {
			break
		}
		if s[i] != '/' {
			return nil, invalid("unexpected character %q in instance-identifier %q", s[i], lexical)
		}
		i++
		if i >= len(s) {
			return nil, invalid("trailing '/' in instance-identifier %q", lexical)
		}
	}
	return normalizeInstanceID(schema, raw)
}

func normalizeInstanceID(schema *model.Schema, raw model.Path) (model.Path, *model.Error) {
	out := make(model.Path, len(raw))
	var cur *model.SchemaNode
	for idx, st := range raw {
		var def *model.SchemaNode
		if idx == 0 {
			def = schema.RootData(st.QName)
		} else {
			def = cur.Child(st.QName)
		}
		if def == nil {
			return nil, invalid("unknown node %s in instance-identifier", st.QName)
		}
		switch def.Kind {
		case model.SchemaList:
			if st.Position != 0 {
				return nil, invalid("list %s does not accept positional predicates", st.QName)
			}
			if len(def.Keys) == 0 {
				if len(st.Keys) > 0 || st.Value != nil {
					return nil, invalid("keyless list %s cannot have predicates", st.QName)
				}
			} else {
				if len(st.Keys) != len(def.Keys) || st.Value != nil {
					return nil, invalid("list %s requires %d key predicates", st.QName, len(def.Keys))
				}
				byName := make(map[model.QName]model.KeyValue, len(st.Keys))
				for _, kv := range st.Keys {
					if _, dup := byName[kv.QName]; dup {
						return nil, invalid("duplicate key %s in instance-identifier", kv.QName)
					}
					byName[kv.QName] = kv
				}
				normKeys := make([]model.KeyValue, len(def.Keys))
				for j, kq := range def.Keys {
					kv, ok := byName[kq]
					if !ok {
						return nil, invalid("missing key %s for list %s", kq, st.QName)
					}
					keyDef := def.Child(kq)
					if keyDef == nil || keyDef.Type == nil {
						return nil, schemaErr("list %s key %s has no type", st.QName, kq)
					}
					pv, verr := Parse(schema, keyDef.Type, kv.Value.Str)
					if verr != nil {
						return nil, verr
					}
					normKeys[j] = model.KeyValue{QName: kq, Value: pv}
				}
				st.Keys = normKeys
			}
		case model.SchemaLeafList:
			if len(st.Keys) > 0 {
				return nil, invalid("leaf-list %s does not accept key predicates", st.QName)
			}
			if st.Position != 0 && st.Value != nil {
				return nil, invalid("leaf-list %s cannot have both positional and value predicates", st.QName)
			}
			if st.Position != 0 && def.OrderedBy != model.OrderedByUser {
				return nil, invalid("positional predicate is only valid for ordered-by user leaf-list %s", st.QName)
			}
			if st.Value != nil {
				if def.Type == nil {
					return nil, schemaErr("leaf-list %s has no type", st.QName)
				}
				pv, verr := Parse(schema, def.Type, st.Value.Str)
				if verr != nil {
					return nil, verr
				}
				st.Value = &pv
			}
		default:
			if len(st.Keys) > 0 || st.Value != nil || st.Position != 0 {
				return nil, invalid("node %s does not accept predicates", st.QName)
			}
		}
		out[idx] = st
		cur = def
	}
	return out, nil
}
