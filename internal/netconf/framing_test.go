package netconf

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestEOMReaderBasic(t *testing.T) {
	stream := "hello]]>]]>world]]>]]>"
	fr := newFrameReader(strings.NewReader(stream), false, 1024)
	m1, err := fr.readMessage()
	if err != nil || string(m1) != "hello" {
		t.Fatalf("msg1 = %q, %v", m1, err)
	}
	m2, err := fr.readMessage()
	if err != nil || string(m2) != "world" {
		t.Fatalf("msg2 = %q, %v", m2, err)
	}
	if _, err := fr.readMessage(); !errors.Is(err, io.EOF) {
		t.Fatalf("third read err = %v, want EOF", err)
	}
}

func TestEOMReaderUTF8AndSplit(t *testing.T) {
	msg := `<rpc message-id="1">你好，世界</rpc>`
	fr := newFrameReader(iotest.OneByteReader(strings.NewReader(msg+"]]>]]>")), false, 4096)
	got, err := fr.readMessage()
	if err != nil || string(got) != msg {
		t.Fatalf("got %q err %v", got, err)
	}
}

func TestEOMReaderTooBig(t *testing.T) {
	fr := newFrameReader(strings.NewReader(`<rpc message-id="9">`+strings.Repeat("x", 100)), false, 32)
	prefix, err := fr.readMessage()
	if !errors.Is(err, errTooBig) {
		t.Fatalf("err = %v, want errTooBig", err)
	}
	if id := extractMessageID(prefix); id != "9" {
		t.Fatalf("prefix message-id = %q, prefix=%q", id, prefix)
	}
	// Exactly max bytes is accepted.
	body := strings.Repeat("a", 32)
	fr = newFrameReader(strings.NewReader(body+"]]>]]>"), false, 32)
	if got, err := fr.readMessage(); err != nil || len(got) != 32 {
		t.Fatalf("boundary = %d, %v", len(got), err)
	}
}

func TestEOMReaderTruncated(t *testing.T) {
	fr := newFrameReader(strings.NewReader(`<rpc/>`), false, 1024)
	if _, err := fr.readMessage(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("err = %v, want ErrUnexpectedEOF", err)
	}
}

func TestChunkedReaderMultiChunk(t *testing.T) {
	// Two chunks: "<rpc" (4) and ` message-id="1"/>` (17 bytes), then end.
	stream := "\n#4\n<rpc\n#17\n message-id=\"1\"/>\n##\n"
	fr := newFrameReader(strings.NewReader(stream), true, 1024)
	got, err := fr.readMessage()
	if err != nil {
		t.Fatalf("readMessage: %v", err)
	}
	if string(got) != `<rpc message-id="1"/>` {
		t.Fatalf("got %q", got)
	}
}

func TestChunkedReaderOneByteAtATimeAndConsecutive(t *testing.T) {
	stream := "\n#5\nhello\n##\n\n#6\n world\n##\n"
	fr := newFrameReader(iotest.OneByteReader(strings.NewReader(stream)), true, 1024)
	m1, err := fr.readMessage()
	if err != nil || string(m1) != "hello" {
		t.Fatalf("m1 = %q, %v", m1, err)
	}
	m2, err := fr.readMessage()
	if err != nil || string(m2) != " world" {
		t.Fatalf("m2 = %q, %v", m2, err)
	}
}

func TestChunkedReaderUTF8(t *testing.T) {
	payload := "你好"
	stream := "\n#" + string(rune('0'+len(payload))) + "\n" + payload + "\n##\n"
	fr := newFrameReader(strings.NewReader(stream), true, 64)
	got, err := fr.readMessage()
	if err != nil || string(got) != payload {
		t.Fatalf("got %q err %v", got, err)
	}
}

func TestChunkedReaderBadFrames(t *testing.T) {
	cases := []struct {
		name   string
		stream string
	}{
		{"missing initial LF", "#5\nhello\n##\n"},
		{"missing hash", "\n!5\nhello\n##\n"},
		{"zero chunk", "\n#0\n\n##\n"},
		{"leading zero", "\n#05\nhello\n##\n"},
		{"non digit size", "\n#5x\nhello\n##\n"},
		{"overflow", "\n#4294967296\nhello\n##\n"},
		{"missing end LF", "\n#5\nhello\n##"},
		{"bad end marker", "\n#5\nhello\n#x\n##\n"},
	}
	for _, tc := range cases {
		fr := newFrameReader(strings.NewReader(tc.stream), true, 1024)
		_, err := fr.readMessage()
		if err == nil {
			t.Errorf("%s: accepted %q", tc.name, tc.stream)
		}
	}
}

func TestChunkedReaderTooBig(t *testing.T) {
	fr := newFrameReader(strings.NewReader("\n#5\nhello\n"), true, 4)
	prefix, err := fr.readMessage()
	if !errors.Is(err, errTooBig) {
		t.Fatalf("err = %v, want errTooBig", err)
	}
	if string(prefix) != "hello" {
		t.Fatalf("prefix = %q", prefix)
	}
	// Huge declared size returns available prefix bytes without allocating it.
	long := []byte("\n#4000000000\n" + `<rpc message-id="huge"/>` + strings.Repeat("x", 5000))
	fr = newFrameReader(bytes.NewReader(long), true, 64)
	prefix, err = fr.readMessage()
	if !errors.Is(err, errTooBig) {
		t.Fatalf("huge err = %v, want errTooBig", err)
	}
	if id := extractMessageID(prefix); id != "huge" {
		t.Fatalf("huge prefix id = %q", id)
	}
}

func TestChunkedBoundarySize(t *testing.T) {
	body := strings.Repeat("z", 16)
	stream := "\n#16\n" + body + "\n##\n"
	fr := newFrameReader(strings.NewReader(stream), true, 16)
	got, err := fr.readMessage()
	if err != nil || len(got) != 16 {
		t.Fatalf("boundary got %d, %v", len(got), err)
	}
	// Two chunks whose total is max are accepted.
	stream2 := "\n#8\n" + strings.Repeat("a", 8) + "\n#8\n" + strings.Repeat("b", 8) + "\n##\n"
	fr = newFrameReader(strings.NewReader(stream2), true, 16)
	got, err = fr.readMessage()
	if err != nil || len(got) != 16 {
		t.Fatalf("multi boundary got %d, %v", len(got), err)
	}
	// Total exceeding max is rejected.
	stream3 := "\n#8\n" + strings.Repeat("a", 8) + "\n#9\n" + strings.Repeat("b", 9) + "\n##\n"
	fr = newFrameReader(strings.NewReader(stream3), true, 16)
	if _, err := fr.readMessage(); !errors.Is(err, errTooBig) {
		t.Fatalf("over boundary err = %v", err)
	}
}

func TestPrependChunkHeader(t *testing.T) {
	b := make([]byte, frameHeadroom+5)
	copy(b[frameHeadroom:], "hello")
	start := prependChunkHeader(b, frameHeadroom, 5)
	if got := string(b[start:frameHeadroom]); got != "\n#5\n" {
		t.Fatalf("header = %q", got)
	}
	// Multi-digit lengths.
	b = make([]byte, frameHeadroom+1234)
	start = prependChunkHeader(b, frameHeadroom, 1234)
	if got := string(b[start:frameHeadroom]); got != "\n#1234\n" {
		t.Fatalf("header = %q", got)
	}
}
