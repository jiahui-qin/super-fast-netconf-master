package codec

import (
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func benchTree() (*richFixture, *model.Tree) {
	f := richSchemaFixture()
	return f, makeRichTree(f, 32, true)
}

func BenchmarkEncodeTreeJSON(b *testing.B) {
	f, tr := benchTree()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendTreeJSON(b *testing.B) {
	f, tr := benchTree()
	buf := make([]byte, 0, 64*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf = buf[:0]
		var err error
		buf, err = f.codec.AppendTree(buf, tr, model.EncodingJSON, api.EncodeOptions{})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeTreeXML(b *testing.B) {
	f, tr := benchTree()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAppendTreeXML(b *testing.B) {
	f, tr := benchTree()
	buf := make([]byte, 0, 64*1024)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf = buf[:0]
		var err error
		buf, err = f.codec.AppendTree(buf, tr, model.EncodingXML, api.EncodeOptions{})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeTreeJSON(b *testing.B) {
	f, tr := benchTree()
	data, err := f.codec.EncodeTree(tr, model.EncodingJSON, api.EncodeOptions{})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.DecodeTree(data, model.EncodingJSON, api.DecodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeTreeXML(b *testing.B) {
	f, tr := benchTree()
	data, err := f.codec.EncodeTree(tr, model.EncodingXML, api.EncodeOptions{})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.DecodeTree(data, model.EncodingXML, api.DecodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeNodeJSON(b *testing.B) {
	f, tr := benchTree()
	node := tr.Root.Child(f.system.QName)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.EncodeNode(node, model.EncodingJSON, api.EncodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeNodeXML(b *testing.B) {
	f, tr := benchTree()
	node := tr.Root.Child(f.system.QName)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := f.codec.EncodeNode(node, model.EncodingXML, api.EncodeOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}
