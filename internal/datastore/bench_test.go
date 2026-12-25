package datastore

import (
	"context"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

const benchInterfaceCount = 32

func benchSetup(b *testing.B) (*schemaFixture, *Store) {
	b.Helper()
	f := newSchemaFixture()
	s := New(f.schema, nil)
	if err := s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(b, "bench-router", benchInterfaceCount)); err != nil {
		b.Fatalf("Replace seed: %v", err)
	}
	return f, s
}

// BenchmarkGetSingleThread measures a lock-free snapshot lookup on one goroutine.
func BenchmarkGetSingleThread(b *testing.B) {
	f, s := benchSetup(b)
	path := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tr, err := s.Snapshot(model.Running)
		if err != nil {
			b.Fatal(err)
		}
		n := tr.Lookup(path)
		if n == nil || n.Value.Str != "1500" {
			b.Fatalf("lookup got %+v", n)
		}
	}
}

// BenchmarkGetParallel measures concurrent lock-free snapshot lookups.
func BenchmarkGetParallel(b *testing.B) {
	f, s := benchSetup(b)
	path := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			tr, err := s.Snapshot(model.Running)
			if err != nil {
				b.Error(err)
				return
			}
			n := tr.Lookup(path)
			if n == nil || n.Value.Str != "1500" {
				b.Errorf("lookup got %+v", n)
				return
			}
		}
	})
}

// BenchmarkEditConfig measures one atomic edit-config leaf edit (COW path copy,
// whole-tree validation, atomic publish, shared-subtree diff).
func BenchmarkEditConfig(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	path := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	leafA := f.leafLex(b, f.mtu, "1500")
	leafB := f.leafLex(b, f.mtu, "1600")
	edits := []model.Edit{{Path: path, Op: model.OpMerge, Node: leafA}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			edits[0].Node = leafB
		} else {
			edits[0].Node = leafA
		}
		if err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEditConfigBatch measures a multi-edit transaction touching a leaf, a
// list entry and a leaf-list.
func BenchmarkEditConfigBatch(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	hostA := f.leafLex(b, f.hostname, "bench-router")
	hostB := f.leafLex(b, f.hostname, "bench-router-2")
	mtuA := f.leafLex(b, f.mtu, "1500")
	mtuB := f.leafLex(b, f.mtu, "1600")
	dns := f.leaflist(f.dns, f.pv(f.dns, "192.0.2.1"), f.pv(f.dns, "192.0.2.2"))
	hostPath := f.sysPath(step(f.hostname.QName))
	mtuPath := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	dnsPath := f.sysPath(step(f.dns.QName))
	edits := []model.Edit{
		{Path: hostPath, Op: model.OpMerge, Node: hostA},
		{Path: mtuPath, Op: model.OpMerge, Node: mtuA},
		{Path: dnsPath, Op: model.OpReplace, Node: dns},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			edits[0].Node = hostB
			edits[1].Node = mtuB
		} else {
			edits[0].Node = hostA
			edits[1].Node = mtuA
		}
		if err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEditConfigParallel measures concurrent writers (serialised by the
// engine write lock) with concurrent snapshots readers.
func BenchmarkEditConfigParallel(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	path := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	leafA := f.leafLex(b, f.mtu, "1500")
	leafB := f.leafLex(b, f.mtu, "1600")
	editsA := []model.Edit{{Path: path, Op: model.OpMerge, Node: leafA}}
	editsB := []model.Edit{{Path: path, Op: model.OpMerge, Node: leafB}}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			i++
			edits := editsA
			if i&1 == 0 {
				edits = editsB
			}
			if err := s.Edit(ctx, model.SystemSession, model.Running, edits, api.EditOptions{}); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// BenchmarkCommit measures Commit validation + atomic publish on an unchanged
// candidate snapshot.
func BenchmarkCommit(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	if err := s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate); err != nil {
		b.Fatal(err)
	}
	if err := s.Edit(ctx, model.SessionID("bench"), model.Candidate, []model.Edit{
		{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(b, f.hostname, "committed")},
	}, api.EditOptions{}); err != nil {
		b.Fatal(err)
	}
	// One commit publishes the candidate; subsequent commits validate and
	// re-publish the same immutable snapshot.
	if err := s.Commit(ctx, model.SessionID("bench")); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Commit(ctx, model.SessionID("bench")); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEditCandidateCommit measures a full candidate edit + commit cycle.
func BenchmarkEditCandidateCommit(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	if err := s.CopyConfig(ctx, model.SystemSession, model.Running, model.Candidate); err != nil {
		b.Fatal(err)
	}
	path := f.sysPath(f.ifaceStep("eth17"), step(f.mtu.QName))
	leafA := f.leafLex(b, f.mtu, "1500")
	leafB := f.leafLex(b, f.mtu, "1600")
	edits := []model.Edit{{Path: path, Op: model.OpMerge, Node: leafA}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i&1 == 0 {
			edits[0].Node = leafB
		} else {
			edits[0].Node = leafA
		}
		if err := s.Edit(ctx, model.SessionID("bench"), model.Candidate, edits, api.EditOptions{}); err != nil {
			b.Fatal(err)
		}
		if err := s.Commit(ctx, model.SessionID("bench")); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkReplace measures a full copy-config/Replace of a 32-interface tree.
func BenchmarkReplace(b *testing.B) {
	f, s := benchSetup(b)
	ctx := context.Background()
	tree := f.seedTree(b, "bench-router", benchInterfaceCount)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.Replace(ctx, model.SystemSession, model.Running, tree); err != nil {
			b.Fatal(err)
		}
	}
}
