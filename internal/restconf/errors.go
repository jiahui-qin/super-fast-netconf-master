package restconf

import (
	"errors"
	"net/http"
	"sort"
	"sync"

	"lighty-go/internal/model"
)

// errResponseTooBig is returned by limitBuffer when an encoded response would
// exceed DefaultMaxResponseBytes.
var errResponseTooBig = errors.New("restconf: response exceeds 8 MiB")

// limitBuffer is an io.Writer that refuses to grow beyond max bytes.
type limitBuffer struct {
	buf []byte
	max int
	err error
}

// maxPooledLimitBuf bounds retained response buffers; larger responses are
// left to the GC instead of pinning them in the pool.
const maxPooledLimitBuf = 64 << 10

var limitBufPool = sync.Pool{
	New: func() any { return &limitBuffer{buf: make([]byte, 0, 4096)} },
}

func acquireLimitBuffer(max int) *limitBuffer {
	var b *limitBuffer
	if v := limitBufPool.Get(); v != nil {
		b = v.(*limitBuffer)
		b.buf = b.buf[:0]
		b.err = nil
	} else {
		b = &limitBuffer{buf: make([]byte, 0, 4096)}
	}
	b.max = max
	return b
}

func releaseLimitBuffer(b *limitBuffer) {
	if b == nil || cap(b.buf) > maxPooledLimitBuf {
		return
	}
	b.buf = b.buf[:0]
	b.err = nil
	b.max = 0
	limitBufPool.Put(b)
}

func newLimitBuffer(max int) *limitBuffer {
	return &limitBuffer{buf: make([]byte, 0, 512), max: max}
}

func (b *limitBuffer) Write(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(b.buf)+len(p) > b.max {
		b.err = errResponseTooBig
		return 0, b.err
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *limitBuffer) WriteString(s string) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if len(b.buf)+len(s) > b.max {
		b.err = errResponseTooBig
		return 0, b.err
	}
	b.buf = append(b.buf, s...)
	return len(s), nil
}

// reset discards contents and any sticky error (used when retrying with an
// error document after an encode failure).
func (b *limitBuffer) reset() {
	b.buf = b.buf[:0]
	b.err = nil
}

func (b *limitBuffer) Bytes() []byte { return b.buf }

// mediaType returns the RESTCONF wire media type for enc.
func mediaType(enc model.Encoding) string {
	if enc == model.EncodingXML {
		return MediaTypeXML
	}
	return MediaTypeJSON
}

// httpStatusForError maps RFC 8040 error-tag to HTTP status (docs/ARCH.md §8.3).
func httpStatusForError(e *model.Error) int {
	if e == nil {
		return http.StatusInternalServerError
	}
	switch e.Tag {
	case model.TagInvalidValue, model.TagMissingAttribute, model.TagBadAttribute,
		model.TagUnknownAttribute, model.TagMissingElement, model.TagBadElement,
		model.TagUnknownElement, model.TagUnknownNamespace, model.TagMalformedMessage:
		return http.StatusBadRequest
	case model.TagAccessDenied:
		return http.StatusForbidden
	case model.TagDataMissing:
		return http.StatusNotFound
	case model.TagOperationNotSupported:
		return http.StatusMethodNotAllowed
	case model.TagDataExists, model.TagInUse, model.TagLockDenied, model.TagResourceDenied:
		return http.StatusConflict
	case model.TagTooBig:
		return http.StatusRequestEntityTooLarge
	case model.TagRollbackFailed, model.TagOperationFailed:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

func normalizeError(e *model.Error) *model.Error {
	if e == nil {
		return model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "unknown error")
	}
	c := *e
	if c.Type == "" {
		c.Type = model.ErrorTypeApplication
	}
	if c.Tag == "" {
		c.Tag = model.TagOperationFailed
	}
	if c.Severity == "" {
		c.Severity = model.SeverityError
	}
	return &c
}

// encodeErrors produces the RFC 8040 ietf-restconf:errors document. Per
// api.Codec contract it delegates to Codec.EncodeErrors; when the codec is
// unavailable or fails (for example a foundation stub), an equivalent
// standards-compliant fallback encoder is used so error responses never break.
func (s *Server) encodeErrors(errs []*model.Error, enc model.Encoding) []byte {
	norm := make([]*model.Error, len(errs))
	for i, e := range errs {
		norm[i] = normalizeError(e)
	}
	if s != nil && s.svc.Codec != nil {
		if b, err := s.svc.Codec.EncodeErrors(norm, enc); err == nil && len(b) > 0 {
			return b
		}
	}
	return encodeErrorsFallback(norm, enc)
}

// encodeErrorsFallback hand-encodes ietf-restconf:errors/json or xml without
// reflection.
func encodeErrorsFallback(errs []*model.Error, enc model.Encoding) []byte {
	if enc == model.EncodingXML {
		return encodeErrorsXML(errs)
	}
	return encodeErrorsJSON(errs)
}

func encodeErrorsJSON(errs []*model.Error) []byte {
	b := make([]byte, 0, 128+len(errs)*160)
	b = append(b, `{"ietf-restconf:errors":{`...)
	if len(errs) > 0 {
		b = append(b, `"error":[`...)
		for i, e := range errs {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, `{"error-type":`...)
			b = appendJSONString(b, string(e.Type))
			b = append(b, `,"error-tag":`...)
			b = appendJSONString(b, string(e.Tag))
			if e.AppTag != "" {
				b = append(b, `,"error-app-tag":`...)
				b = appendJSONString(b, e.AppTag)
			}
			if e.Path != "" {
				b = append(b, `,"error-path":`...)
				b = appendJSONString(b, e.Path)
			}
			b = append(b, `,"error-message":`...)
			b = appendJSONString(b, e.Message)
			if len(e.Info) > 0 {
				b = append(b, `,"error-info":{`...)
				keys := make([]string, 0, len(e.Info))
				for k := range e.Info {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for j, k := range keys {
					if j > 0 {
						b = append(b, ',')
					}
					b = appendJSONString(b, k)
					b = append(b, ':')
					b = appendJSONString(b, e.Info[k])
				}
				b = append(b, '}')
			}
			b = append(b, '}')
		}
		b = append(b, ']')
	}
	b = append(b, `}}`...)
	return b
}

func encodeErrorsXML(errs []*model.Error) []byte {
	b := make([]byte, 0, 128+len(errs)*200)
	b = append(b, `<errors xmlns="`+restconfNS+`">`...)
	for _, e := range errs {
		b = append(b, `<error><error-type>`...)
		b = appendXMLEscaped(b, string(e.Type))
		b = append(b, `</error-type><error-tag>`...)
		b = appendXMLEscaped(b, string(e.Tag))
		b = append(b, `</error-tag>`...)
		if e.AppTag != "" {
			b = append(b, `<error-app-tag>`...)
			b = appendXMLEscaped(b, e.AppTag)
			b = append(b, `</error-app-tag>`...)
		}
		if e.Path != "" {
			b = append(b, `<error-path>`...)
			b = appendXMLEscaped(b, e.Path)
			b = append(b, `</error-path>`...)
		}
		b = append(b, `<error-message>`...)
		b = appendXMLEscaped(b, e.Message)
		b = append(b, `</error-message>`...)
		if len(e.Info) > 0 {
			b = append(b, `<error-info>`...)
			keys := make([]string, 0, len(e.Info))
			for k := range e.Info {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				b = append(b, '<')
				b = appendXMLEscaped(b, k)
				b = append(b, '>')
				b = appendXMLEscaped(b, e.Info[k])
				b = append(b, '<', '/')
				b = appendXMLEscaped(b, k)
				b = append(b, '>')
			}
			b = append(b, `</error-info>`...)
		}
		b = append(b, `</error>`...)
	}
	b = append(b, `</errors>`...)
	return b
}

func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		if start < i {
			dst = append(dst, s[start:i]...)
		}
		switch c {
		case '"':
			dst = append(dst, '\\', '"')
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			const hex = "0123456789abcdef"
			dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&0x0f])
		}
		start = i + 1
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	dst = append(dst, '"')
	return dst
}

func appendXMLEscaped(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '&':
			dst = append(dst, "&amp;"...)
		case '<':
			dst = append(dst, "&lt;"...)
		case '>':
			dst = append(dst, "&gt;"...)
		case '"':
			dst = append(dst, "&quot;"...)
		case '\'':
			dst = append(dst, "&apos;"...)
		default:
			dst = append(dst, c)
		}
	}
	return dst
}

// writeError writes an RFC 8040 error document. status==0 derives the status
// from the error tag. allow optionally sets the Allow header (405).
func (s *Server) writeError(w http.ResponseWriter, enc model.Encoding, err error, status int, allow string) {
	me := normalizeError(model.AsError(err))
	if status == 0 {
		status = httpStatusForError(me)
	}
	if allow != "" {
		w.Header().Set("Allow", allow)
	}
	body := s.encodeErrors([]*model.Error{me}, enc)
	w.Header().Set("Content-Type", mediaType(enc))
	w.Header().Set("Content-Length", itoa(len(body)))
	w.WriteHeader(status)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	if n < 0 {
		return "-" + itoa(-n)
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func errInvalid(msg string) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, msg)
}

func errBadElement(msg string) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagBadElement, msg)
}

func errDataMissing(msg string) *model.Error {
	return model.NewError(model.ErrorTypeApplication, model.TagDataMissing, msg)
}

func errProtocol(tag model.ErrorTag, msg string) *model.Error {
	return model.NewError(model.ErrorTypeProtocol, tag, msg)
}

func errWithPath(e *model.Error, p model.Path) *model.Error {
	if e == nil || p.IsZero() {
		return e
	}
	return e.WithPath(p.String())
}
