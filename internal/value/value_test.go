package value

import (
	"regexp"
	"testing"

	"lighty-go/internal/model"
)

func mustParse(t *testing.T, s *model.Schema, typ *model.Type, lexical string) model.Value {
	t.Helper()
	v, err := Parse(s, typ, lexical)
	if err != nil {
		t.Fatalf("Parse(%q) failed: %v", lexical, err)
	}
	return v
}

func wantInvalid(t *testing.T, err *model.Error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected invalid-value error, got nil", what)
	}
	if err.Tag != model.TagInvalidValue {
		t.Fatalf("%s: tag = %s (%s), want invalid-value", what, err.Tag, err.Message)
	}
}

func testTypes() map[string]*model.Type {
	base := model.QName{Module: "exsys", Name: "interface-type"}
	str := &model.Type{
		Kind:     model.TypeString,
		Lengths:  []model.Range{{Min: "2", Max: "5"}},
		Patterns: []model.Pattern{{Expr: `^[a-z]+$`, Re: regexp.MustCompile(`^[a-z]+$`)}},
	}
	int8t := &model.Type{Kind: model.TypeInt8, Ranges: []model.Range{{Min: "-10", Max: "10"}}}
	uint16t := &model.Type{Kind: model.TypeUint16, Ranges: []model.Range{{Min: "1", Max: "1000"}}}
	uint32t := &model.Type{Kind: model.TypeUint32}
	bools := &model.Type{Kind: model.TypeBoolean}
	decimal := &model.Type{Kind: model.TypeDecimal64, FractionDigits: 2, Ranges: []model.Range{{Min: "0.00", Max: "100.00"}}}
	binary := &model.Type{Kind: model.TypeBinary, Lengths: []model.Range{{Min: "0", Max: "4"}}}
	bits := &model.Type{Kind: model.TypeBits, Bits: []model.Bit{{Name: "autoneg", Position: 0}, {Name: "flow-control", Position: 1}, {Name: "jumbo", Position: 2}}}
	enum := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up", Value: 0}, {Name: "down", Value: 1}, {Name: "testing", Value: 2}}}
	idref := &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{base}}
	inverted := &model.Type{
		Kind:     model.TypeString,
		Patterns: []model.Pattern{{Expr: `^bad$`, Re: regexp.MustCompile(`^bad$`), Inverted: true}},
	}

	return map[string]*model.Type{
		"string": str, "int8": int8t, "uint16": uint16t, "uint32": uint32t,
		"bool": bools, "decimal": decimal, "binary": binary, "bits": bits,
		"enum": enum, "identityref": idref, "inverted": inverted,
	}
}

func testSchema(types map[string]*model.Type) *model.Schema {
	base := model.QName{Module: "exsys", Name: "interface-type"}
	eth := model.QName{Module: "exsys", Name: "ethernet"}
	fast := model.QName{Module: "exsys", Name: "ethernet-fast"}

	targetEnum := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "target-enum"}, Kind: model.SchemaLeaf, Config: true, Type: types["enum"]}
	targetBool := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "target-bool"}, Kind: model.SchemaLeaf, Config: true, Type: types["bool"]}
	target := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "target"}, Kind: model.SchemaLeaf, Config: true, Type: types["uint32"]}

	leafRefUint := &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/exsys:target", LeafRefTarget: target}
	leafRefEnum := &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/exsys:target-enum", LeafRefTarget: targetEnum}
	leafRefBool := &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/exsys:target-bool", LeafRefTarget: targetBool}

	// Instance-identifier schema: /exsys:system/{hostname, interface[name]/mtu, interface[name]/vlan[id]/state, dns-server[.], ...}
	plainString := &model.Type{Kind: model.TypeString}
	nameLeaf := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "name"}, Kind: model.SchemaLeaf, Config: true, Type: plainString, Mandatory: true}
	mtuLeaf := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "mtu"}, Kind: model.SchemaLeaf, Config: true, Type: types["uint16"]}
	idLeaf := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "id"}, Kind: model.SchemaLeaf, Config: true, Type: types["uint16"], Mandatory: true}
	stateLeaf := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "state"}, Kind: model.SchemaLeaf, Config: false, Type: types["enum"]}
	vlanList := &model.SchemaNode{
		QName: model.QName{Module: "exsys", Name: "vlan"}, Kind: model.SchemaList, Config: true,
		Keys:       []model.QName{idLeaf.QName},
		ChildIndex: map[model.QName]*model.SchemaNode{idLeaf.QName: idLeaf, stateLeaf.QName: stateLeaf},
	}
	dnsLeafList := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "dns-server"}, Kind: model.SchemaLeafList, Config: true, Type: plainString, OrderedBy: model.OrderedByUser}
	hostnameLeaf := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "hostname"}, Kind: model.SchemaLeaf, Config: true, Type: plainString}
	ifaceList := &model.SchemaNode{
		QName: model.QName{Module: "exsys", Name: "interface"}, Kind: model.SchemaList, Config: true,
		Keys: []model.QName{nameLeaf.QName},
		ChildIndex: map[model.QName]*model.SchemaNode{
			nameLeaf.QName: nameLeaf, mtuLeaf.QName: mtuLeaf, vlanList.QName: vlanList,
		},
	}
	system := &model.SchemaNode{
		QName: model.QName{Module: "exsys", Name: "system"}, Kind: model.SchemaContainer, Config: true,
		ChildIndex: map[model.QName]*model.SchemaNode{
			hostnameLeaf.QName: hostnameLeaf, ifaceList.QName: ifaceList, dnsLeafList.QName: dnsLeafList,
		},
	}

	s := &model.Schema{
		Identities: []*model.Identity{
			{QName: base},
			{QName: eth, Bases: []model.QName{base}},
			{QName: fast, Bases: []model.QName{eth}},
		},
		IdentityIndex: map[model.QName]*model.Identity{
			base: {QName: base},
			eth:  {QName: eth, Bases: []model.QName{base}},
			fast: {QName: fast, Bases: []model.QName{eth}},
		},
		DataIndex: map[model.QName]*model.SchemaNode{
			system.QName:     system,
			target.QName:     target,
			targetEnum.QName: targetEnum,
			targetBool.QName: targetBool,
		},
	}
	// Expose the leafref types on the schema via helper fields in the test map.
	types["leafref-uint"] = leafRefUint
	types["leafref-enum"] = leafRefEnum
	types["leafref-bool"] = leafRefBool
	return s
}

func TestString(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	str := types["string"]
	if v := mustParse(t, s, str, "abc"); v != model.StringValue("abc") {
		t.Fatalf("Parse = %+v", v)
	}
	for _, bad := range []string{"a", "abcdef", "AB", "ab1"} {
		_, err := Parse(s, str, bad)
		wantInvalid(t, err, "string "+bad)
	}
	inv := types["inverted"]
	if v := mustParse(t, s, inv, "good"); v.Str != "good" {
		t.Fatalf("inverted pattern valid = %+v", v)
	}
	_, err := Parse(s, inv, "bad")
	wantInvalid(t, err, "inverted pattern bad")
}

func TestIntegers(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	int8t, u16 := types["int8"], types["uint16"]
	if v := mustParse(t, s, int8t, "0010"); v != model.IntValue(10) {
		t.Fatalf("int normalization = %+v, want 10", v)
	}
	if v := mustParse(t, s, int8t, "-10"); v != model.IntValue(-10) {
		t.Fatalf("int min = %+v", v)
	}
	for _, bad := range []string{"11", "-11", "1.5", "abc", "", " 10", "10 ", "\t10"} {
		_, err := Parse(s, int8t, bad)
		wantInvalid(t, err, "int8 "+bad)
	}
	if v := mustParse(t, s, u16, "1000"); v != model.UintValue(1000) {
		t.Fatalf("uint16 = %+v", v)
	}
	for _, bad := range []string{"0", "1001", "-1"} {
		_, err := Parse(s, u16, bad)
		wantInvalid(t, err, "uint16 "+bad)
	}
	// JSON: uint requires number, rejects string.
	v, err := ParseJSON(s, u16, JSONNumber, "42")
	if err != nil || v != model.UintValue(42) {
		t.Fatalf("ParseJSON number = %+v, %v", v, err)
	}
	_, err = ParseJSON(s, u16, JSONString, "42")
	wantInvalid(t, err, "uint JSON string")
	// Validate canonical / non-canonical.
	if err := Validate(s, u16, model.UintValue(42)); err != nil {
		t.Fatalf("Validate(42) = %v", err)
	}
	if err := Validate(s, u16, model.Value{Kind: model.KindUint, Str: "042"}); err == nil {
		t.Fatal("Validate(non-canonical 042) succeeded")
	}
	if err := Validate(s, u16, model.IntValue(42)); err == nil {
		t.Fatal("Validate(KindInt for uint16) succeeded")
	}
}

func TestDecimal(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	dt := types["decimal"]
	cases := map[string]string{
		"12.5":  "12.50",
		"12.50": "12.50",
		"12":    "12.00",
		"0":     "0.00",
		"-0.00": "0.00",
		"100":   "100.00",
	}
	for in, want := range cases {
		v := mustParse(t, s, dt, in)
		if v.Kind != model.KindDecimal || v.Str != want {
			t.Fatalf("decimal %q = %+v, want %s", in, v, want)
		}
	}
	// Strict RFC 7950 §9.3.1: fractional digits must not exceed
	// fraction-digits, even when the extra digits are zero; no whitespace.
	for _, bad := range []string{"12.505", "12.500", "12.5000", "100.01", "-0.01", "1e2", "1.", ".5", "abc", " 12.5", "12.5 ", "12.5\t"} {
		_, err := Parse(s, dt, bad)
		wantInvalid(t, err, "decimal "+bad)
	}
	// RFC 7951 §6.1: decimal64 is a JSON string, never a JSON number.
	if _, err := ParseJSON(s, dt, JSONNumber, "12.5"); err == nil {
		t.Fatal("decimal64 accepted JSON number (RFC 7951 requires JSON string)")
	}
	if _, err := ParseJSON(s, dt, JSONString, "-0.5"); err == nil || err.Tag != model.TagInvalidValue {
		t.Fatalf("decimal JSON string negative range error = %v, want invalid-value", err)
	}
	if v, err := ParseJSON(s, dt, JSONString, "12.5"); err != nil || v.Kind != model.KindDecimal || v.Str != "12.50" {
		t.Fatalf("JSON decimal string = %+v, %v", v, err)
	}
	if err := Validate(s, dt, model.DecimalValue("12.50")); err != nil {
		t.Fatalf("Validate decimal = %v", err)
	}
}

func TestBoolEmptyBinaryBitsEnum(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	if v := mustParse(t, s, types["bool"], "true"); v != model.BoolValue(true) {
		t.Fatalf("bool = %+v", v)
	}
	for _, bad := range []string{"TRUE", " true", "true "} {
		_, err := Parse(s, types["bool"], bad)
		wantInvalid(t, err, "bool "+bad)
	}
	if v := mustParse(t, s, &model.Type{Kind: model.TypeEmpty}, ""); v != model.EmptyValue() {
		t.Fatalf("empty = %+v", v)
	}
	if _, err := Parse(s, &model.Type{Kind: model.TypeEmpty}, "x"); err == nil {
		t.Fatal("empty with text accepted")
	}
	if v, err := ParseJSON(s, &model.Type{Kind: model.TypeEmpty}, JSONNull, ""); err != nil || v != model.EmptyValue() {
		t.Fatalf("JSON empty = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, types["bool"], JSONNull, ""); err == nil {
		t.Fatal("JSON null accepted for boolean")
	}
	bt := types["binary"]
	if v := mustParse(t, s, bt, "AQID"); v.Kind != model.KindBinary || v.Str != "AQID" {
		t.Fatalf("binary = %+v", v)
	}
	for _, bad := range []string{"!!!!", " AQID", "AQID ", "AQID\n", "AQ\r\nID", "AQID\r", "AQI", "AQID===="} {
		_, err := Parse(s, bt, bad)
		wantInvalid(t, err, "bad base64 "+bad)
	}
	_, err := Parse(s, bt, "AQIDBAU=") // 5 bytes > max 4
	wantInvalid(t, err, "binary length")
	bts := types["bits"]
	if v := mustParse(t, s, bts, "jumbo autoneg"); v != model.BitsValue("autoneg", "jumbo") {
		t.Fatalf("bits canonical = %+v", v)
	}
	if v := mustParse(t, s, bts, ""); v != model.BitsValue() {
		t.Fatalf("empty bits = %+v", v)
	}
	for _, bad := range []string{"jumbo jumbo", "nope", " autoneg", "autoneg ", "autoneg  jumbo", "autoneg\tjumbo"} {
		_, err := Parse(s, bts, bad)
		wantInvalid(t, err, "bad bits "+bad)
	}
	et := types["enum"]
	if v := mustParse(t, s, et, "up"); v != model.EnumValue("up") {
		t.Fatalf("enum = %+v", v)
	}
	for _, bad := range []string{"broken", " up", "up "} {
		_, err := Parse(s, et, bad)
		wantInvalid(t, err, "bad enum "+bad)
	}
}

func TestIdentityRef(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	it := types["identityref"]
	if v := mustParse(t, s, it, "exsys:ethernet"); v != model.IdentityRefValue("exsys", "ethernet") {
		t.Fatalf("identityref = %+v", v)
	}
	if v := mustParse(t, s, it, "exsys:ethernet-fast"); v.Kind != model.KindIdentityRef || v.Str != "exsys:ethernet-fast" {
		t.Fatalf("derived identityref = %+v", v)
	}
	for _, bad := range []string{"exsys:interface-type", "exsys:nope", "ethernet", "other:ethernet"} {
		_, err := Parse(s, it, bad)
		wantInvalid(t, err, "identityref "+bad)
	}
	if v, err := ParseJSON(s, it, JSONString, "exsys:ethernet"); err != nil || v.Str != "exsys:ethernet" {
		t.Fatalf("JSON identityref = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, it, JSONNumber, "1"); err == nil {
		t.Fatal("JSON number accepted for identityref")
	}
	if err := Validate(s, it, model.IdentityRefValue("exsys", "ethernet")); err != nil {
		t.Fatalf("Validate identityref = %v", err)
	}
}

func TestLeafRefResolvedTargetKind(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	lu, le, lb := types["leafref-uint"], types["leafref-enum"], types["leafref-bool"]
	// Leafref to uint32: JSON number, KindUint (RFC 7951 §6.1).
	v := mustParse(t, s, lu, "42")
	if v.Kind != model.KindUint || v.Str != "42" {
		t.Fatalf("leafref->uint lexical = %+v, want KindUint 42", v)
	}
	if v, err := ParseJSON(s, lu, JSONNumber, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("leafref->uint JSON = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, lu, JSONString, "42"); err == nil {
		t.Fatal("leafref->uint accepted JSON string")
	}
	// Leafref to enumeration: JSON string, KindEnum.
	if v, err := ParseJSON(s, le, JSONString, "up"); err != nil || v != model.EnumValue("up") {
		t.Fatalf("leafref->enum JSON = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, le, JSONNumber, "1"); err == nil {
		t.Fatal("leafref->enum accepted JSON number")
	}
	// Leafref to boolean: JSON bool, KindBool.
	if v, err := ParseJSON(s, lb, JSONBool, "true"); err != nil || v != model.BoolValue(true) {
		t.Fatalf("leafref->bool JSON = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, lb, JSONString, "true"); err == nil {
		t.Fatal("leafref->bool accepted JSON string")
	}
	// Validate accepts target-kind values and rejects a raw KindLeafRef value.
	if err := Validate(s, lu, model.UintValue(42)); err != nil {
		t.Fatalf("Validate leafref->uint = %v", err)
	}
	if err := Validate(s, lu, model.LeafRefValue("42")); err == nil {
		t.Fatal("Validate accepted KindLeafRef value for leafref->uint")
	}
	// Unresolved/cyclic leafref metadata is operation-failed.
	if _, err := Parse(s, &model.Type{Kind: model.TypeLeafRef}, "1"); err == nil || err.Tag != model.TagOperationFailed {
		t.Fatalf("unresolved leafref error = %v, want operation-failed", err)
	}
}

func TestUnion(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	// Declaration order: uint16 first, string second.
	u := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{types["uint16"], types["string"]}}
	if v := mustParse(t, s, u, "42"); v != model.UintValue(42) {
		t.Fatalf("union lexical 42 = %+v", v)
	}
	if v := mustParse(t, s, u, "abc"); v != model.StringValue("abc") {
		t.Fatalf("union lexical abc = %+v", v)
	}
	if _, err := Parse(s, u, "zz1"); err == nil {
		t.Fatal("union accepted string violating length/pattern in all members")
	}
	// JSON category selects the member regardless of declaration order.
	uStrFirst := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{types["string"], types["uint16"]}}
	if v, err := ParseJSON(s, uStrFirst, JSONNumber, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("union JSON number = %+v, %v (want uint16 member)", v, err)
	}
	if v, err := ParseJSON(s, uStrFirst, JSONString, "ab"); err != nil || v != model.StringValue("ab") {
		t.Fatalf("union JSON string = %+v, %v (want string member)", v, err)
	}
	if err := Validate(s, uStrFirst, model.UintValue(42)); err != nil {
		t.Fatalf("Validate union uint = %v", err)
	}
	if err := Validate(s, uStrFirst, model.StringValue("ab")); err != nil {
		t.Fatalf("Validate union string = %v", err)
	}
}

func TestInstanceIdentifier(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	valid := map[string]string{
		"/exsys:system/exsys:hostname":                               "/exsys:system/exsys:hostname",
		"/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu": "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu",
		// RFC 7950 quoted-string allows double quotes; canonical form uses single quotes.
		`/exsys:system/exsys:interface[exsys:name="eth0"]/exsys:mtu`:                             "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu",
		`/exsys:system/exsys:interface[exsys:name="a'b"]/exsys:mtu`:                              `/exsys:system/exsys:interface[exsys:name='a\'b']/exsys:mtu`,
		"/exsys:system/exsys:interface[exsys:name='eth0']/exsys:vlan[exsys:id='01']/exsys:state": "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:vlan[exsys:id='1']/exsys:state",
		"/exsys:system/exsys:dns-server[.='1.1.1.1']":                                            "/exsys:system/exsys:dns-server[.='1.1.1.1']",
		`/exsys:system/exsys:dns-server[.="1.1.1.1"]`:                                            "/exsys:system/exsys:dns-server[.='1.1.1.1']",
		// RFC 7950 positional predicate for ordered-by user leaf-list.
		"/exsys:system/exsys:dns-server[2]": "/exsys:system/exsys:dns-server[2]",
	}
	for in, want := range valid {
		p, err := ParseInstanceID(s, in)
		if err != nil {
			t.Fatalf("ParseInstanceID(%q) failed: %v", in, err)
		}
		if got := p.String(); got != want {
			t.Fatalf("ParseInstanceID(%q) = %q, want %q", in, got, want)
		}
	}
	invalidIDs := []string{
		"", "system", "/exsys:system/exsys:nope", "/exsys:system/exsys:interface/exsys:mtu",
		"/exsys:system/exsys:interface[exsys:name='eth0'/exsys:mtu",
		"/exsys:system/exsys:hostname[exsys:name='x']",
		"/exsys:system/exsys:interface[exsys:name='eth0']/exsys:vlan/exsys:state",
		"/exsys:system/exsys:dns-server[.='x']/",
		`/exsys:system/exsys:interface[exsys:name="eth0] /exsys:mtu`,
		"/exsys:system/exsys:dns-server[0]",    // position must be positive
		"/exsys:system/exsys:dns-server[01]",   // no leading zeros in positional predicate
		"/exsys:system/exsys:hostname[1]",      // positional predicate only on leaf-list
		"/exsys:system/exsys:interface[1]",     // not a list positional predicate
		"/exsys:system/exsys:dns-server[2][3]", // duplicate positional predicates
		"/exsys:system/exsys:dns-server[2][.='1.1.1.1']",
	}
	for _, bad := range invalidIDs {
		if _, err := ParseInstanceID(s, bad); err == nil || err.Tag != model.TagInvalidValue {
			t.Fatalf("ParseInstanceID(%q) error = %v, want invalid-value", bad, err)
		}
	}
	// Type-level parse/validate round-trips the canonical form.
	it := &model.Type{Kind: model.TypeInstanceIdentifier}
	lex := "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu"
	v, err := Parse(s, it, lex)
	if err != nil || v.Kind != model.KindInstanceID || v.Str != lex {
		t.Fatalf("Parse instance-id = %+v, %v", v, err)
	}
	if err := Validate(s, it, v); err != nil {
		t.Fatalf("Validate instance-id = %v", err)
	}
}

func TestNestedUnionJSONAndValidate(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	empty := &model.Type{Kind: model.TypeEmpty}
	inner := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{types["uint16"], types["bool"], empty}}
	nested := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{inner, types["string"]}}

	cases := []struct {
		name  string
		kind  JSONKind
		token string
		want  model.Value
	}{
		{"number->uint16", JSONNumber, "42", model.UintValue(42)},
		{"bool->bool", JSONBool, "true", model.BoolValue(true)},
		{"null->empty", JSONNull, "", model.EmptyValue()},
		{"string->string", JSONString, "ab", model.StringValue("ab")},
	}
	for _, tc := range cases {
		v, err := ParseJSON(s, nested, tc.kind, tc.token)
		if err != nil {
			t.Fatalf("%s: ParseJSON failed: %v", tc.name, err)
		}
		if v != tc.want {
			t.Fatalf("%s: ParseJSON = %+v, want %+v", tc.name, v, tc.want)
		}
		if verr := Validate(s, nested, v); verr != nil {
			t.Fatalf("%s: Validate(%+v) = %v", tc.name, v, verr)
		}
	}
	// Invalid nested-union inputs: number out of uint16 range, bad bool token,
	// and a string violating the string member's length/pattern.
	for _, tc := range []struct {
		name  string
		kind  JSONKind
		token string
	}{
		{"number overflow", JSONNumber, "70000"},
		{"bad bool", JSONBool, "yes"},
		{"bad string", JSONString, "zz1"},
	} {
		if _, err := ParseJSON(s, nested, tc.kind, tc.token); err == nil || err.Tag != model.TagInvalidValue {
			t.Fatalf("%s: error = %v, want invalid-value", tc.name, err)
		}
	}
	// Validate rejects a value that no member can produce.
	if err := Validate(s, nested, model.IntValue(42)); err == nil {
		t.Fatal("Validate accepted KindInt for nested union (uint16 member yields KindUint)")
	}
}

func TestLeafRefToUnionJSON(t *testing.T) {
	uint16t := &model.Type{Kind: model.TypeUint16}
	boolt := &model.Type{Kind: model.TypeBoolean}
	union := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{uint16t, boolt}}
	target := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "target-union"}, Kind: model.SchemaLeaf, Config: true, Type: union}
	leafref := &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/exsys:target-union", LeafRefTarget: target}
	s := &model.Schema{DataIndex: map[model.QName]*model.SchemaNode{target.QName: target}}

	if v, err := ParseJSON(s, leafref, JSONNumber, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("leafref->union JSON number = %+v, %v", v, err)
	}
	if v, err := ParseJSON(s, leafref, JSONBool, "false"); err != nil || v != model.BoolValue(false) {
		t.Fatalf("leafref->union JSON bool = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, leafref, JSONString, "42"); err == nil {
		t.Fatal("leafref->union accepted JSON string for numeric/bool union")
	}
	if v, err := Parse(s, leafref, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("leafref->union lexical = %+v, %v", v, err)
	}
	if v, err := Parse(s, leafref, "true"); err != nil || v != model.BoolValue(true) {
		t.Fatalf("leafref->union lexical bool = %+v, %v", v, err)
	}
	if err := Validate(s, leafref, model.UintValue(42)); err != nil {
		t.Fatalf("Validate leafref->union uint = %v", err)
	}
}

func TestLeafRefPathSyntax(t *testing.T) {
	valid := []struct{ in, canonical string }{
		{"/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu", "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu"},
		{"../exsys:name", "../exsys:name"},
		{"../exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu", "../exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu"},
		{"../../exsys:system/exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu", "../../exsys:system/exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu"},
		{"/if:interfaces/if:interface[if:name=current()/../exsys:name]/if:enabled", "/if:interfaces/if:interface[if:name=current()/../exsys:name]/if:enabled"},
		{`/exsys:system/exsys:interface[exsys:name='a\'b\\c']/exsys:mtu`, `/exsys:system/exsys:interface[exsys:name='a\'b\\c']/exsys:mtu`},
		{`/exsys:system/exsys:interface[exsys:name="eth0"]/exsys:mtu`, `/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu`},
		{"/exsys:system / exsys:interface[ exsys:name = current() / .. / exsys:name ] / exsys:mtu", "/exsys:system/exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu"},
	}
	for _, tc := range valid {
		p, err := ParseLeafRefPath(tc.in)
		if err != nil {
			t.Fatalf("ParseLeafRefPath(%q) failed: %v", tc.in, err)
		}
		if got := p.String(); got != tc.canonical {
			t.Fatalf("ParseLeafRefPath(%q).String() = %q, want %q", tc.in, got, tc.canonical)
		}
		// Canonical string must round-trip.
		p2, err := ParseLeafRefPath(tc.canonical)
		if err != nil || p2.String() != tc.canonical {
			t.Fatalf("canonical round-trip %q: %+v, %v", tc.canonical, p2, err)
		}
	}
	invalid := []string{
		"", "/", "name", "exsys:name" /* RFC 7950 relative path must start ../ */, "../unqualified", "current()/../exsys:name",
		"/exsys:system/", "/exsys:system/exsys:interface[exsys:name]",
		"/exsys:system/exsys:interface[exsys:name=foo]",
		"/exsys:system/exsys:interface[exsys:name='x]",
		"/exsys:system/exsys:interface[exsys:name=current()]",
		"/exsys:system/exsys:interface[exsys:name='x']extra",
		"../exsys:interface[exsys:name=current()/]",
		"../exsys:interface/../exsys:other", // '..' only allowed as leading relative steps
		"/exsys:system/../exsys:other",      // absolute path cannot contain '..'
	}
	for _, bad := range invalid {
		if p, err := ParseLeafRefPath(bad); err == nil || err.Tag != model.TagInvalidValue {
			t.Fatalf("ParseLeafRefPath(%q) = %+v, %v; want invalid-value", bad, p, err)
		}
	}

	p, err := ParseLeafRefPath(`/exsys:system/exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu`)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if target, ok := p.TargetQName(); !ok || target != (model.QName{Module: "exsys", Name: "mtu"}) {
		t.Fatalf("TargetQName = %v, %v", target, ok)
	}
	pred := p.Steps[1].Preds[0]
	if pred.Key != (model.QName{Module: "exsys", Name: "name"}) || pred.HasLiteral || len(pred.Current) != 2 ||
		!pred.Current[0].Parent || pred.Current[1].QName != (model.QName{Module: "exsys", Name: "name"}) {
		t.Fatalf("predicate AST = %+v", pred)
	}
	if _, ok := (&LeafRefPath{Steps: []LeafRefStep{{Parent: true}}}).TargetQName(); ok {
		t.Fatal("TargetQName returned ok for path ending in '..'")
	}
}

func TestParseDefaultExampleSystem(t *testing.T) {
	mod := "example-system"
	otherMod := "ifm"
	base := model.QName{Module: mod, Name: "interface-type"}
	eth := model.QName{Module: mod, Name: "ethernet"}
	otherEth := model.QName{Module: otherMod, Name: "eth"}
	s := &model.Schema{
		Modules: []*model.Module{
			{Name: mod, Revision: "2026-12-25", Namespace: "urn:example:yang:example-system", Prefix: "exsys"},
			{Name: otherMod, Revision: "2018-02-20", Namespace: "urn:example:yang:ifm", Prefix: "if"},
		},
		IdentityIndex: map[model.QName]*model.Identity{
			base:     {QName: base},
			eth:      {QName: eth, Bases: []model.QName{base}},
			otherEth: {QName: otherEth, Bases: []model.QName{base}},
		},
	}
	// W1 builds prefixes from the module/import statements.
	prefixes := map[string]string{"exsys": mod, "if": otherMod}
	idref := &model.Type{Kind: model.TypeIdentityRef, IdentityBases: []model.QName{base}}
	union := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{
		&model.Type{Kind: model.TypeUint16},
		idref,
	}}
	enum := &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up"}, {Name: "down"}}}

	cases := []struct {
		name   string
		typ    *model.Type
		module string
		in     string
		want   string
	}{
		// example-system: leaf type is identityref base interface-type default ethernet
		{"identityref default unprefixed", idref, mod, "ethernet", "example-system:ethernet"},
		{"identityref default own YANG prefix", idref, mod, "exsys:ethernet", "example-system:ethernet"},
		{"identityref default imported YANG prefix", idref, mod, "if:eth", "ifm:eth"},
		{"identityref default qualified", idref, mod, "example-system:ethernet", "example-system:ethernet"},
		{"union default picks uint16", union, mod, "1500", "1500"},
		{"union default picks identityref unprefixed", union, mod, "ethernet", "example-system:ethernet"},
		{"union default picks identityref prefixed", union, mod, "if:eth", "ifm:eth"},
		{"enum default", enum, mod, "up", "up"},
		{"string default preserved", &model.Type{Kind: model.TypeString}, mod, "ethernet", "ethernet"},
		{"string default with colon not rewritten", &model.Type{Kind: model.TypeString}, mod, "exsys:literal", "exsys:literal"},
		{"uint16 default canonical", &model.Type{Kind: model.TypeUint16}, mod, "001500", "1500"},
	}
	for _, tc := range cases {
		got, err := ParseDefault(s, tc.typ, tc.module, prefixes, tc.in)
		if err != nil {
			t.Fatalf("%s: ParseDefault(%q) failed: %v", tc.name, tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%s: ParseDefault(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		typ  *model.Type
		in   string
	}{
		{"unknown identity", idref, "nope"},
		{"unknown YANG prefix", idref, "zz:eth"},
		{"base identity not assignable", idref, "interface-type"},
		{"bad enum", enum, "broken"},
	} {
		if _, err := ParseDefault(s, tc.typ, mod, prefixes, tc.in); err == nil || err.Tag != model.TagInvalidValue {
			t.Fatalf("%s: error = %v, want invalid-value", tc.name, err)
		}
	}
}

func TestRFC7951Int64Uint64DecimalJSONStrings(t *testing.T) {
	int64t := &model.Type{Kind: model.TypeInt64}
	uint64t := &model.Type{Kind: model.TypeUint64}
	dec := &model.Type{Kind: model.TypeDecimal64, FractionDigits: 2}
	u16 := &model.Type{Kind: model.TypeUint16}
	s := &model.Schema{}

	// int64: JSON string only.
	if v, err := ParseJSON(s, int64t, JSONString, "-9223372036854775808"); err != nil || v.Kind != model.KindInt64 || v.Str != "-9223372036854775808" {
		t.Fatalf("int64 JSON string = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, int64t, JSONNumber, "123"); err == nil {
		t.Fatal("int64 accepted JSON number (RFC 7951 §6.1 requires JSON string)")
	}
	if err := Validate(s, int64t, model.Int64Value(-9223372036854775808)); err != nil {
		t.Fatalf("Validate int64 = %v", err)
	}
	if err := Validate(s, int64t, model.IntValue(1)); err == nil {
		t.Fatal("Validate accepted KindInt for int64")
	}

	// uint64: JSON string only.
	if v, err := ParseJSON(s, uint64t, JSONString, "18446744073709551615"); err != nil || v.Kind != model.KindUint64 || v.Str != "18446744073709551615" {
		t.Fatalf("uint64 JSON string = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, uint64t, JSONNumber, "1"); err == nil {
		t.Fatal("uint64 accepted JSON number (RFC 7951 §6.1 requires JSON string)")
	}
	if _, err := ParseJSON(s, uint64t, JSONString, "-1"); err == nil {
		t.Fatal("uint64 accepted negative JSON string")
	}
	if err := Validate(s, uint64t, model.Uint64Value(18446744073709551615)); err != nil {
		t.Fatalf("Validate uint64 = %v", err)
	}

	// decimal64: JSON string only.
	if v, err := ParseJSON(s, dec, JSONString, "12.5"); err != nil || v.Kind != model.KindDecimal || v.Str != "12.50" {
		t.Fatalf("decimal JSON string = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, dec, JSONNumber, "12.5"); err == nil {
		t.Fatal("decimal64 accepted JSON number (RFC 7951 §6.1 requires JSON string)")
	}
	if err := Validate(s, dec, model.DecimalValue("12.50")); err != nil {
		t.Fatalf("Validate decimal = %v", err)
	}

	// Strict JSON number / numeric-string lexical (no '+', no leading zeros).
	for _, bad := range []string{"+5", "007", "01", ".5", "1.", "1e2", "0x10", " 1", "1 "} {
		if _, err := ParseJSON(s, u16, JSONNumber, bad); err == nil {
			t.Fatalf("uint16 accepted invalid JSON number token %q", bad)
		}
	}
	for _, bad := range []string{"+5", "007", "01", " 5", "5 ", "1e2"} {
		if _, err := ParseJSON(s, int64t, JSONString, bad); err == nil {
			t.Fatalf("int64 accepted non-canonical JSON string %q", bad)
		}
		if _, err := ParseJSON(s, dec, JSONString, bad); err == nil {
			t.Fatalf("decimal accepted non-canonical JSON string %q", bad)
		}
	}
	if v, err := ParseJSON(s, u16, JSONNumber, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("uint16 JSON number 42 = %+v, %v", v, err)
	}
	// "-0" is a valid JSON number token, but not a valid uint lexical value.
	if _, err := ParseJSON(s, u16, JSONNumber, "-0"); err == nil {
		t.Fatal("uint16 accepted JSON number -0")
	}
	if v, err := ParseJSON(s, &model.Type{Kind: model.TypeInt32}, JSONNumber, "-0"); err != nil || v != model.IntValue(0) {
		t.Fatalf("int32 JSON number -0 = %+v, %v", v, err)
	}

	// Union JSON category selection with int64 vs uint16.
	u := &model.Type{Kind: model.TypeUnion, Union: []*model.Type{int64t, u16}}
	if v, err := ParseJSON(s, u, JSONNumber, "42"); err != nil || v != model.UintValue(42) {
		t.Fatalf("union[int64,uint16] JSON number = %+v, %v (want uint16)", v, err)
	}
	if v, err := ParseJSON(s, u, JSONString, "42"); err != nil || v != model.Int64Value(42) {
		t.Fatalf("union[int64,uint16] JSON string = %+v, %v (want int64)", v, err)
	}

	// Leafref to int64 carries KindInt64 and is JSON string; leafref to decimal is JSON string.
	targetI64 := &model.SchemaNode{QName: model.QName{Module: "m", Name: "i64"}, Kind: model.SchemaLeaf, Config: true, Type: int64t}
	lr := &model.Type{Kind: model.TypeLeafRef, LeafRefPath: "/m:i64", LeafRefTarget: targetI64}
	if v, err := ParseJSON(s, lr, JSONString, "-7"); err != nil || v.Kind != model.KindInt64 || v.Str != "-7" {
		t.Fatalf("leafref->int64 JSON string = %+v, %v", v, err)
	}
	if _, err := ParseJSON(s, lr, JSONNumber, "7"); err == nil {
		t.Fatal("leafref->int64 accepted JSON number")
	}
}

func TestInstanceIDDoubleQuotesAndPosition(t *testing.T) {
	types := testTypes()
	s := testSchema(types)
	// Double-quoted key value containing a single quote and an escaped double quote.
	p, err := ParseInstanceID(s, `/exsys:system/exsys:interface[exsys:name="a\"b'c"]/exsys:mtu`)
	if err != nil {
		t.Fatalf("double-quoted ParseInstanceID failed: %v", err)
	}
	if got, want := p.String(), `/exsys:system/exsys:interface[exsys:name='a"b\'c']/exsys:mtu`; got != want {
		t.Fatalf("double-quoted canonical = %q, want %q", got, want)
	}
	// Positional leaf-list predicate.
	p, err = ParseInstanceID(s, "/exsys:system/exsys:dns-server[3]")
	if err != nil {
		t.Fatalf("positional ParseInstanceID failed: %v", err)
	}
	if len(p) != 2 || p[1].Position != 3 || p[1].Value != nil || p.String() != "/exsys:system/exsys:dns-server[3]" {
		t.Fatalf("positional path = %+v (%q)", p, p.String())
	}
	// Positional predicate on ordered-by system leaf-list is rejected.
	types2 := testTypes()
	s2 := testSchema(types2)
	// Build a system-ordered leaf-list schema for the negative case.
	dns := &model.SchemaNode{QName: model.QName{Module: "exsys", Name: "dns-server"}, Kind: model.SchemaLeafList, Config: true, Type: &model.Type{Kind: model.TypeString}}
	sys := &model.SchemaNode{
		QName: model.QName{Module: "exsys", Name: "system"}, Kind: model.SchemaContainer, Config: true,
		ChildIndex: map[model.QName]*model.SchemaNode{dns.QName: dns},
	}
	s2.DataIndex[model.QName{Module: "exsys", Name: "system"}] = sys
	if _, err := ParseInstanceID(s2, "/exsys:system/exsys:dns-server[1]"); err == nil || err.Tag != model.TagInvalidValue {
		t.Fatalf("position on ordered-by system leaf-list error = %v, want invalid-value", err)
	}
}
