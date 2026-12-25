package codec

import (
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func exampleSystemSchema() *model.Schema {
	mod := "example-system"
	ns := "urn:example:yang:example-system"
	strType := &model.Type{Kind: model.TypeString}
	uint16Type := &model.Type{Kind: model.TypeUint16}
	nameLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "name"}, Kind: model.SchemaLeaf, Config: true, Type: strType}
	mtuLeaf := &model.SchemaNode{QName: model.QName{Module: mod, Name: "mtu"}, Kind: model.SchemaLeaf, Config: true, Type: uint16Type}
	iface := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "interface"}, Kind: model.SchemaList, Config: true,
		Keys:       []model.QName{nameLeaf.QName},
		ChildIndex: map[model.QName]*model.SchemaNode{nameLeaf.QName: nameLeaf, mtuLeaf.QName: mtuLeaf},
	}
	system := &model.SchemaNode{
		QName: model.QName{Module: mod, Name: "system"}, Kind: model.SchemaContainer, Config: true,
		ChildIndex: map[model.QName]*model.SchemaNode{iface.QName: iface},
	}

	base := model.QName{Module: mod, Name: "interface-type"}
	eth := model.QName{Module: mod, Name: "ethernet"}
	return &model.Schema{
		Modules: []*model.Module{{Name: mod, Revision: "2026-12-25", Namespace: ns, Prefix: "exsys"}},
		ModuleIndex: map[string]*model.Module{
			mod: {Name: mod, Revision: "2026-12-25", Namespace: ns, Prefix: "exsys"},
		},
		DataIndex: map[model.QName]*model.SchemaNode{system.QName: system},
		Identities: []*model.Identity{
			{QName: base},
			{QName: eth, Bases: []model.QName{base}},
		},
		IdentityIndex: map[model.QName]*model.Identity{
			base: {QName: base},
			eth:  {QName: eth, Bases: []model.QName{base}},
		},
	}
}

// TestXMLPrefixDiffersFromModuleName covers the example-system case: module
// example-system declares prefix exsys (prefix != module name). XML lexical
// "exsys:ethernet" must be rewritten to "example-system:ethernet" before
// value.Parse, which only accepts module names.
func TestXMLPrefixDiffersFromModuleName(t *testing.T) {
	schema := exampleSystemSchema()
	scope := XMLNamespaceScope{"exsys": "urn:example:yang:example-system"}

	got, err := ResolveIdentityRefXML(schema, scope, "exsys:ethernet")
	if err != nil {
		t.Fatalf("ResolveIdentityRefXML = %v", err)
	}
	if got != "example-system:ethernet" {
		t.Fatalf("ResolveIdentityRefXML = %q, want example-system:ethernet", got)
	}
	idref := &model.Type{
		Kind:          model.TypeIdentityRef,
		IdentityBases: []model.QName{{Module: "example-system", Name: "interface-type"}},
	}
	v, verr := value.Parse(schema, idref, got)
	if verr != nil || v != model.IdentityRefValue("example-system", "ethernet") {
		t.Fatalf("value.Parse(resolved identityref) = %+v, %v", v, verr)
	}
	// Passing the raw XML prefix lexical to value.Parse is rejected (this is
	// why codec must resolve first).
	if _, rawErr := value.Parse(schema, idref, "exsys:ethernet"); rawErr == nil {
		t.Fatal("value.Parse accepted unresolved XML prefix exsys:ethernet")
	}

	// Default namespace also works for an unprefixed identityref lexical.
	if got, err := ResolveIdentityRefXML(schema, XMLNamespaceScope{"": "urn:example:yang:example-system"}, "ethernet"); err != nil {
		t.Fatalf("default-namespace ResolveIdentityRefXML = %v", err)
	} else if got != "example-system:ethernet" {
		t.Fatalf("default-namespace result = %q", got)
	}

	// Unbound prefix and unknown namespace are reported as unknown-namespace.
	if _, err := ResolveIdentityRefXML(schema, scope, "other:ethernet"); err == nil || err.Tag != model.TagUnknownNamespace {
		t.Fatalf("unbound prefix error = %v, want unknown-namespace", err)
	}
	if _, err := ResolveIdentityRefXML(schema, XMLNamespaceScope{"x": "urn:other"}, "x:ethernet"); err == nil || err.Tag != model.TagUnknownNamespace {
		t.Fatalf("unknown namespace error = %v, want unknown-namespace", err)
	}
}

func TestResolveInstanceIDXMLPrefix(t *testing.T) {
	schema := exampleSystemSchema()
	scope := XMLNamespaceScope{"exsys": "urn:example:yang:example-system"}
	in := "/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu"
	want := "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu"

	got, err := ResolveInstanceIDXML(schema, scope, in)
	if err != nil {
		t.Fatalf("ResolveInstanceIDXML = %v", err)
	}
	if got != want {
		t.Fatalf("ResolveInstanceIDXML = %q, want %q", got, want)
	}
	// The rewritten value must parse as an instance-identifier.
	idType := &model.Type{Kind: model.TypeInstanceIdentifier}
	v, verr := value.Parse(schema, idType, got)
	if verr != nil {
		t.Fatalf("value.Parse(resolved instance-id) = %v", verr)
	}
	if v.Kind != model.KindInstanceID || v.Str != want {
		t.Fatalf("resolved instance-id value = %+v", v)
	}

	// Quoted values are data, not QNames: prefix-like text inside quotes is untouched.
	got, err = ResolveInstanceIDXML(schema, scope, "/exsys:system/exsys:interface[exsys:name='exsys:keep']/exsys:mtu")
	if err != nil {
		t.Fatalf("ResolveInstanceIDXML(quoted) = %v", err)
	}
	wantQ := "/example-system:system/example-system:interface[example-system:name='exsys:keep']/example-system:mtu"
	if got != wantQ {
		t.Fatalf("quoted rewrite = %q, want %q", got, wantQ)
	}

	// Double-quoted values are also data (RFC 7950 quoted-string) and untouched;
	// positional predicates contain no QName.
	got, err = ResolveInstanceIDXML(schema, scope, `/exsys:system/exsys:interface[exsys:name="exsys:keep"]/exsys:mtu`)
	if err != nil {
		t.Fatalf("ResolveInstanceIDXML(double quotes) = %v", err)
	}
	wantDQ := `/example-system:system/example-system:interface[example-system:name="exsys:keep"]/example-system:mtu`
	if got != wantDQ {
		t.Fatalf("double-quoted rewrite = %q, want %q", got, wantDQ)
	}
	got, err = ResolveInstanceIDXML(schema, scope, "/exsys:system/exsys:dns-server[2]")
	if err != nil || got != "/example-system:system/example-system:dns-server[2]" {
		t.Fatalf("positional rewrite = %q, %v", got, err)
	}

	if _, err := ResolveInstanceIDXML(schema, scope, "/nope:system/exsys:interface[exsys:name='e']/exsys:mtu"); err == nil || err.Tag != model.TagUnknownNamespace {
		t.Fatalf("unbound prefix error = %v, want unknown-namespace", err)
	}
}
