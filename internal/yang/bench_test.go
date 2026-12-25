package yang

import (
	"testing"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func benchSchema(b *testing.B) *model.Schema {
	b.Helper()
	r := NewRegistry()
	if err := r.Load(); err != nil {
		b.Fatalf("Load: %v", err)
	}
	return r.Schema()
}

func benchExampleTree(b *testing.B, s *model.Schema, count int) *model.Tree {
	b.Helper()
	sysDef := s.RootData(model.QName{Module: "example-system", Name: "system"})
	ifaceDef := sysDef.Child(model.QName{Module: "example-system", Name: "interface"})
	hnDef := sysDef.Child(model.QName{Module: "example-system", Name: "hostname"})
	nameDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "name"})
	mtuDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "mtu"})
	enabledDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "enabled"})
	typeDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "type"})
	adminDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "admin-state"})
	parentDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "parent"})
	sibDef := ifaceDef.Child(model.QName{Module: "example-system", Name: "sibling-name"})
	parse := func(def *model.SchemaNode, lex string) *model.Node {
		n := leafNodeBench(b, s, def, lex)
		return n
	}
	tree := model.NewTree()
	sys := model.NewContainer(sysDef.QName)
	sys.Def = sysDef
	sys.Children[hnDef.QName] = parse(hnDef, "bench-router")
	ln := model.NewList(ifaceDef.QName)
	ln.Def = ifaceDef
	for i := 0; i < count; i++ {
		name := "eth" + itoa(i)
		e := model.NewListEntry(ifaceDef.QName)
		e.Def = ifaceDef
		e.Children[nameDef.QName] = parse(nameDef, name)
		e.Children[mtuDef.QName] = parse(mtuDef, "1500")
		e.Children[enabledDef.QName] = parse(enabledDef, "true")
		e.Children[typeDef.QName] = parse(typeDef, "example-system:ethernet")
		e.Children[adminDef.QName] = parse(adminDef, "up")
		e.Children[parentDef.QName] = parse(parentDef, "eth0")
		e.Children[sibDef.QName] = parse(sibDef, name)
		ln.Entries = append(ln.Entries, e)
	}
	sys.Children[ln.QName] = ln
	tree.Root.Children[sys.QName] = sys
	return tree
}

func leafNodeBench(b *testing.B, s *model.Schema, def *model.SchemaNode, lex string) *model.Node {
	b.Helper()
	v, err := value.Parse(s, def.Type, lex)
	if err != nil {
		b.Fatalf("parse %s %q: %v", def.QName, lex, err)
	}
	n := model.NewLeaf(def.QName, v)
	n.Def = def
	return n
}

func BenchmarkLoadEmbedded(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r := NewRegistry()
		if err := r.Load(); err != nil {
			b.Fatalf("Load: %v", err)
		}
	}
}

func BenchmarkParseModuleSource(b *testing.B) {
	r := NewRegistry()
	if err := r.Load(); err != nil {
		b.Fatal(err)
	}
	src := r.Schema().Module("ietf-interfaces").Source
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := parseSource("bench.yang", src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSchemaIndexLookup(b *testing.B) {
	s := benchSchema(b)
	sysQ := model.QName{Module: "example-system", Name: "system"}
	sys := s.RootData(sysQ)
	iface := sys.Child(model.QName{Module: "example-system", Name: "interface"})
	mtuQ := model.QName{Module: "example-system", Name: "mtu"}
	nameQ := model.QName{Module: "example-system", Name: "name"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if s.RootData(sysQ) == nil || sys.Child(model.QName{Module: "example-system", Name: "interface"}) == nil {
			b.Fatal("lookup failed")
		}
		if iface.Child(mtuQ) == nil || iface.Child(nameQ) == nil {
			b.Fatal("child lookup failed")
		}
	}
}

func BenchmarkValidateTree(b *testing.B) {
	s := benchSchema(b)
	tree := benchExampleTree(b, s, 32)
	if err := ValidateTree(s, tree); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ValidateTree(s, tree); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateTree64(b *testing.B) {
	s := benchSchema(b)
	tree := benchExampleTree(b, s, 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ValidateTree(s, tree); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMaterializeDefaults(b *testing.B) {
	s := benchSchema(b)
	tree := benchExampleTree(b, s, 32)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := MaterializeDefaults(s, tree)
		if out == tree {
			b.Fatal("no copy")
		}
	}
}
