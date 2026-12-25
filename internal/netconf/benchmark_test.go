package netconf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func startBenchServer(b *testing.B) (*Server, *fakeStore, string) {
	b.Helper()
	schema := testSchema()
	store := newFakeStore()
	codec := newFakeCodec(schema)
	svc := api.Services{
		Schema: schema,
		Store:  store,
		Codec:  codec,
		Events: newFakeNotifier(),
		RPC:    newFakeRPC(),
		State:  &fakeState{tree: model.NewTree()},
		Auth:   fakeAuth{user: "admin", pass: "admin"},
	}
	// Small running config mirroring the bench seed shape (hostname + list).
	tree := model.NewTree()
	systemDef := schema.RootData(q(modEx, "system"))
	sys := model.NewContainer(systemDef.QName)
	sys.Def = systemDef
	hostDef := systemDef.Child(q(modEx, "hostname"))
	host := model.NewLeaf(hostDef.QName, model.StringValue("bench-router"))
	host.Def = hostDef
	sys.Children[hostDef.QName] = host
	ifaceDef := systemDef.Child(q(modEx, "interface"))
	nameDef := ifaceDef.Child(q(modEx, "name"))
	mtuDef := ifaceDef.Child(q(modEx, "mtu"))
	list := model.NewList(ifaceDef.QName)
	list.Def = ifaceDef
	for i := 0; i < 32; i++ {
		e := model.NewListEntry(ifaceDef.QName)
		e.Def = ifaceDef
		n := model.NewLeaf(nameDef.QName, model.StringValue("eth"+strconv.Itoa(i)))
		n.Def = nameDef
		m := model.NewLeaf(mtuDef.QName, model.UintValue(1500))
		m.Def = mtuDef
		e.Children[nameDef.QName] = n
		e.Children[mtuDef.QName] = m
		list.Entries = append(list.Entries, e)
	}
	sys.Children[ifaceDef.QName] = list
	tree.Root.Children[sys.QName] = sys
	store.setSnapshot(model.Running, tree)

	srv, err := New(Config{Addr: "127.0.0.1:0"}, svc)
	if err != nil {
		b.Fatalf("New: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		b.Fatalf("Start: %v", err)
	}
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	})
	return srv, store, srv.ListenAddr().String()
}

func benchReadEOM(r io.Reader) ([]byte, error) {
	var buf []byte
	var one [1]byte
	for {
		n, err := r.Read(one[:])
		if n > 0 {
			buf = append(buf, one[0])
			if len(buf) >= len(eomDelimiter) && string(buf[len(buf)-len(eomDelimiter):]) == eomDelimiter {
				return buf[:len(buf)-len(eomDelimiter)], nil
			}
		}
		if err != nil {
			return nil, err
		}
	}
}

type benchClient struct {
	ch ssh.Channel
	fr *frameReader
}

func benchOpenSession(b *testing.B, addr string) *benchClient {
	b.Helper()
	conn, err := dialSSH(addr, "admin", "admin")
	if err != nil {
		b.Errorf("dial: %v", err)
		return nil
	}
	b.Cleanup(func() { _ = conn.Close() })
	ch, reqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		b.Errorf("open channel: %v", err)
		return nil
	}
	go ssh.DiscardRequests(reqs)
	ok, err := ch.SendRequest("subsystem", true, ssh.Marshal(struct{ Name string }{Name: "netconf"}))
	if err != nil || !ok {
		b.Errorf("subsystem request: ok=%v err=%v", ok, err)
		return nil
	}
	if _, err := benchReadEOM(ch); err != nil {
		b.Errorf("read hello: %v", err)
		return nil
	}
	hello := clientHelloXML(true) + eomDelimiter
	for len(hello) > 0 {
		n, err := ch.Write([]byte(hello))
		if err != nil {
			b.Errorf("write hello: %v", err)
			return nil
		}
		hello = hello[n:]
	}
	return &benchClient{ch: ch, fr: newFrameReader(ch, true, DefaultMaxMessageBytes)}
}

func benchRequestFrame() []byte {
	payload := `<rpc message-id="bench" xmlns="` + xmlnsBase10 + `"><get-config><source><running/></source></get-config></rpc>`
	var frame []byte
	frame = append(frame, '\n', '#')
	frame = append(frame, strconv.Itoa(len(payload))...)
	frame = append(frame, '\n')
	frame = append(frame, payload...)
	frame = append(frame, '\n', '#', '#', '\n')
	return frame
}

func benchOne(b *testing.B, c *benchClient, frame []byte) {
	if c == nil {
		return
	}
	if _, err := c.ch.Write(frame); err != nil {
		b.Errorf("write request: %v", err)
		return
	}
	msg, err := c.fr.readMessage()
	if err != nil {
		if !errors.Is(err, io.EOF) {
			b.Errorf("read reply: %v", err)
		}
		return
	}
	if !bytes.Contains(msg, []byte("<data>")) || !bytes.Contains(msg, []byte("eth31")) {
		b.Errorf("unexpected reply: %s", msg)
	}
}

// BenchmarkGetConfig measures single-session NETCONF get-config round trips
// over SSH (chunked framing, response ~6 KB for 32 interfaces).
func BenchmarkGetConfig(b *testing.B) {
	_, _, addr := startBenchServer(b)
	c := benchOpenSession(b, addr)
	frame := benchRequestFrame()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchOne(b, c, frame)
	}
}

// BenchmarkGetConfigParallel measures aggregate throughput across concurrent
// SSH sessions (default parallelism: GOMAXPROCS sessions).
func BenchmarkGetConfigParallel(b *testing.B) {
	_, _, addr := startBenchServer(b)
	frame := benchRequestFrame()
	var pool sync.Pool
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		bc := &benchClient{}
		if v := pool.Get(); v != nil {
			bc = v.(*benchClient)
		} else {
			bc = benchOpenSession(b, addr)
		}
		for pb.Next() {
			benchOne(b, bc, frame)
		}
		pool.Put(bc)
	})
}
