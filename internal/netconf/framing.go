package netconf

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
)

const eomDelimiter = "]]>]]>"

var (
	// errTooBig is returned with a truncated message prefix when an inbound
	// message exceeds the configured maximum size.
	errTooBig = errors.New("netconf: inbound message too big")
	// errBadFrame marks malformed framing (bad chunk header, zero/leading-zero
	// chunk sizes, unexpected bytes). The session must be closed.
	errBadFrame = errors.New("netconf: malformed framing")
)

// frameReader decodes RFC 6242 EOM (base:1.0) or chunked (base:1.1) messages
// from a single stream. It reuses one message buffer; callers must finish
// processing a returned message before calling readMessage again.
type frameReader struct {
	br      *bufio.Reader
	chunked bool
	max     int
	buf     []byte
	prefix  []byte
}

func newFrameReader(r io.Reader, chunked bool, max int) *frameReader {
	if max <= 0 {
		max = DefaultMaxMessageBytes
	}
	return &frameReader{
		br:      bufio.NewReaderSize(r, 8<<10),
		chunked: chunked,
		max:     max,
		buf:     make([]byte, 0, 4096),
	}
}

func (fr *frameReader) readMessage() ([]byte, error) {
	if fr.chunked {
		return fr.readChunked()
	}
	return fr.readEOM()
}

// readEOM scans until the ]]>]]> delimiter. Oversize detection happens as
// bytes arrive so a multi-megabyte prefix is never buffered past max+delimiter.
func (fr *frameReader) readEOM() ([]byte, error) {
	buf := fr.buf[:0]
	for {
		frag, err := fr.br.ReadSlice('>')
		if len(frag) > 0 {
			buf = append(buf, frag...)
			if len(buf) >= len(eomDelimiter) && bytes.HasSuffix(buf, []byte(eomDelimiter)) {
				msg := buf[:len(buf)-len(eomDelimiter)]
				if len(msg) > fr.max {
					fr.buf = buf
					return prefixOf(buf, 4096), errTooBig
				}
				fr.buf = buf[:0]
				return msg, nil
			}
			// A delimiter suffix can be at most len(eomDelimiter)-1 bytes long,
			// so once the buffer reaches max+len(eomDelimiter) without a suffix
			// the message is definitively too large.
			if len(buf) >= fr.max+len(eomDelimiter) {
				fr.buf = buf
				return prefixOf(buf, 4096), errTooBig
			}
		}
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if len(buf) > 0 && errors.Is(err, io.EOF) {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
}

func prefixOf(buf []byte, n int) []byte {
	if len(buf) < n {
		return buf
	}
	return buf[:n]
}

// readChunked implements RFC 6242 §4.2:
//
//	Chunked-Message = 1*chunk end-of-chunks
//	chunk           = LF "#" chunk-size LF chunk-data
//	end-of-chunks   = LF "##" LF
//
// chunk-size starts with 1-9 (no leading zeros, no zero-size chunks) and is at
// most 4294967295.
func (fr *frameReader) readChunked() ([]byte, error) {
	buf := fr.buf[:0]
	total := 0
	for {
		if err := fr.expectByte('\n'); err != nil {
			return nil, err
		}
		if err := fr.expectByte('#'); err != nil {
			return nil, err
		}
		b, err := fr.br.ReadByte()
		if err != nil {
			return nil, err
		}
		if b == '#' {
			if err := fr.expectByte('\n'); err != nil {
				return nil, err
			}
			fr.buf = buf[:0]
			return buf, nil
		}
		if b < '1' || b > '9' {
			return nil, errBadFrame
		}
		size := uint64(b - '0')
		for {
			c, err := fr.br.ReadByte()
			if err != nil {
				return nil, err
			}
			if c == '\n' {
				break
			}
			if c < '0' || c > '9' {
				return nil, errBadFrame
			}
			if size > (0xFFFFFFFF-uint64(c-'0'))/10 {
				return nil, errBadFrame
			}
			size = size*10 + uint64(c-'0')
		}
		if size > uint64(fr.max) || total+int(size) > fr.max {
			// Collect a small prefix so the caller can extract message-id for a
			// too-big rpc-error before closing the session.
			want := 4096 - len(buf)
			if want <= 0 {
				fr.buf = buf
				return prefixOf(buf, 4096), errTooBig
			}
			if uint64(want) > size {
				want = int(size)
			}
			start := len(buf)
			buf = growBytes(buf, start+want)
			n, _ := io.ReadFull(fr.br, buf[start:start+want])
			buf = buf[:start+n]
			fr.buf = buf
			return prefixOf(buf, 4096), errTooBig
		}
		start := len(buf)
		buf = growBytes(buf, start+int(size))
		if _, err := io.ReadFull(fr.br, buf[start:start+int(size)]); err != nil {
			return nil, err
		}
		total += int(size)
	}
}

func growBytes(b []byte, n int) []byte {
	if cap(b) >= n {
		return b[:n]
	}
	c := cap(b) * 2
	if c < n {
		c = n
	}
	nb := make([]byte, n, c)
	copy(nb, b)
	return nb
}

func (fr *frameReader) expectByte(want byte) error {
	b, err := fr.br.ReadByte()
	if err != nil {
		return err
	}
	if b != want {
		return errBadFrame
	}
	return nil
}

// prependChunkHeader writes "\n#<n>\n" immediately before payloadStart inside
// b's reserved headroom and returns the index where the frame starts.
func prependChunkHeader(b []byte, payloadStart, n int) int {
	var digits [20]byte
	d := strconv.AppendInt(digits[:0], int64(n), 10)
	var hdr [24]byte
	i := len(hdr)
	i--
	hdr[i] = '\n'
	for j := len(d) - 1; j >= 0; j-- {
		i--
		hdr[i] = d[j]
	}
	i--
	hdr[i] = '#'
	i--
	hdr[i] = '\n'
	header := hdr[i:]
	start := payloadStart - len(header)
	copy(b[start:payloadStart], header)
	return start
}
