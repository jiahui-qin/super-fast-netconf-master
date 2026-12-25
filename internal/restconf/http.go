package restconf

import (
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"lighty-go/internal/model"
)

// ServeHTTP implements the RESTCONF router.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r == nil || r.URL == nil {
		s.writeError(w, model.EncodingJSON, errDataMissing("invalid request"), http.StatusNotFound, "")
		return
	}
	esc := r.URL.EscapedPath()
	if esc == "/.well-known/host-meta" {
		s.handleHostMeta(w, r)
		return
	}
	rest, ok := s.matchBase(esc)
	if !ok {
		s.writeError(w, bestEffortEncoding(r), errDataMissing("unknown resource"), http.StatusNotFound, "")
		return
	}
	if s.svc.Auth != nil && !s.authenticate(w, r) {
		return
	}
	// Read-only GET/HEAD/OPTIONS never block on datastore or RPC work (snapshot
	// reads are lock-free), so skip the per-request timeout context/timer
	// allocation for them. Mutating requests and RPC invocations keep it.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		ctx, cancel := context.WithTimeout(r.Context(), DefaultRequestTimeout)
		defer cancel()
		r = r.WithContext(ctx)
	}

	seg, tail := cutSegment(rest)
	switch seg {
	case "":
		s.writeError(w, bestEffortEncoding(r), errDataMissing("RESTCONF root resource is not supported"), http.StatusNotFound, "")
	case "data":
		s.handleData(w, r, tail)
	case "operations":
		s.handleOperations(w, r, tail)
	case "modules":
		if tail != "" {
			s.writeError(w, bestEffortEncoding(r), errDataMissing("unknown resource"), http.StatusNotFound, "")
			return
		}
		s.handleModules(w, r)
	case "yang-library-version":
		if tail != "" {
			s.writeError(w, bestEffortEncoding(r), errDataMissing("unknown resource"), http.StatusNotFound, "")
			return
		}
		s.handleYangLibraryVersion(w, r)
	default:
		s.writeError(w, bestEffortEncoding(r), errDataMissing("unknown resource"), http.StatusNotFound, "")
	}
}

// matchBase strips the normalized base path from an escaped request path.
// rest is the escaped remainder without a leading slash.
func (s *Server) matchBase(esc string) (rest string, ok bool) {
	bp := s.basePath
	if esc == bp {
		return "", true
	}
	if len(esc) > len(bp) && strings.HasPrefix(esc, bp) && esc[len(bp)] == '/' {
		return esc[len(bp)+1:], true
	}
	return "", false
}

func cutSegment(rest string) (seg, tail string) {
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return rest[:i], rest[i+1:]
	}
	return rest, ""
}

func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) bool {
	user, pass, ok := r.BasicAuth()
	if ok && s.svc.Auth.Authenticate(user, pass) {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="lighty"`)
	s.writeError(w, bestEffortEncoding(r),
		errProtocol(model.TagAccessDenied, "authentication required"),
		http.StatusUnauthorized, "")
	return false
}

func bestEffortEncoding(r *http.Request) model.Encoding {
	if r == nil {
		return model.EncodingJSON
	}
	if enc, ok := negotiateAccept(r.Header.Get("Accept")); ok {
		return enc
	}
	return model.EncodingJSON
}

// negotiateAccept selects JSON or XML from an HTTP Accept header. It supports
// */*, application/*, application/yang-data+*, exact types and simple q
// values. An empty Accept defaults to JSON.
func negotiateAccept(header string) (model.Encoding, bool) {
	if strings.TrimSpace(header) == "" {
		return model.EncodingJSON, true
	}
	type cand struct {
		q     float64
		order int
	}
	var best [2]cand
	var seen [2]bool
	encs := [2]model.Encoding{model.EncodingJSON, model.EncodingXML}
	order := 0
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		order++
		fields := strings.Split(part, ";")
		mt := strings.ToLower(strings.TrimSpace(fields[0]))
		q := 1.0
		valid := mt != ""
		for _, p := range fields[1:] {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			kv := strings.SplitN(p, "=", 2)
			if len(kv) != 2 || !strings.EqualFold(strings.TrimSpace(kv[0]), "q") {
				continue
			}
			f, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64)
			if err != nil || f < 0 || f > 1 {
				valid = false
				break
			}
			q = f
		}
		if !valid || q <= 0 {
			continue
		}
		for i, enc := range encs {
			if !matchAcceptRange(mt, enc) {
				continue
			}
			if !seen[i] || q > best[i].q || (q == best[i].q && order < best[i].order) {
				best[i] = cand{q: q, order: order}
				seen[i] = true
			}
		}
	}
	if !seen[0] && !seen[1] {
		return "", false
	}
	if seen[0] && seen[1] {
		if best[0].q > best[1].q {
			return model.EncodingJSON, true
		}
		if best[1].q > best[0].q {
			return model.EncodingXML, true
		}
		if best[0].order <= best[1].order {
			return model.EncodingJSON, true
		}
		return model.EncodingXML, true
	}
	if seen[0] {
		return model.EncodingJSON, true
	}
	return model.EncodingXML, true
}

func matchAcceptRange(mt string, enc model.Encoding) bool {
	switch mt {
	case "*/*", "application/*", "application/yang-data+*":
		return true
	case MediaTypeJSON:
		return enc == model.EncodingJSON
	case MediaTypeXML:
		return enc == model.EncodingXML
	case "application/yang-data":
		return true
	}
	return false
}

// parseContentType accepts only the two RESTCONF yang-data media types.
func parseContentType(header string) (model.Encoding, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	mt, params, err := mime.ParseMediaType(header)
	if err != nil {
		return "", false
	}
	if cs, ok := params["charset"]; ok && !strings.EqualFold(cs, "utf-8") {
		return "", false
	}
	switch strings.ToLower(mt) {
	case MediaTypeJSON:
		return model.EncodingJSON, true
	case MediaTypeXML:
		return model.EncodingXML, true
	default:
		return "", false
	}
}

// negotiate selects a response encoding or writes a 406 error.
func (s *Server) negotiate(w http.ResponseWriter, r *http.Request) (model.Encoding, bool) {
	enc, ok := negotiateAccept(r.Header.Get("Accept"))
	if !ok {
		s.writeError(w, model.EncodingJSON,
			errProtocol(model.TagOperationNotSupported, "no acceptable response representation"),
			http.StatusNotAcceptable, "")
		return "", false
	}
	return enc, true
}

// requireContentType validates a mandatory request Content-Type or writes 415.
func (s *Server) requireContentType(w http.ResponseWriter, r *http.Request, respEnc model.Encoding) (model.Encoding, bool) {
	enc, ok := parseContentType(r.Header.Get("Content-Type"))
	if !ok {
		msg := "unsupported Content-Type"
		if ct := r.Header.Get("Content-Type"); ct != "" {
			msg += ": " + ct
		}
		s.writeError(w, respEnc,
			errProtocol(model.TagOperationNotSupported, msg),
			http.StatusUnsupportedMediaType, "")
		return "", false
	}
	return enc, true
}

// readBody reads the request body up to DefaultMaxBodyBytes.
func readBody(r *http.Request) ([]byte, *model.Error) {
	if r.ContentLength > DefaultMaxBodyBytes {
		return nil, errProtocol(model.TagTooBig, "request body exceeds 8 MiB")
	}
	if r.Body == nil {
		return nil, nil
	}
	lr := io.LimitReader(r.Body, DefaultMaxBodyBytes+1)
	b, err := io.ReadAll(lr)
	if err != nil {
		return nil, errProtocol(model.TagMalformedMessage, "failed to read request body")
	}
	if len(b) > DefaultMaxBodyBytes {
		return nil, errProtocol(model.TagTooBig, "request body exceeds 8 MiB")
	}
	return b, nil
}

var (
	ctJSONHeader = []string{MediaTypeJSON}
	ctXMLHeader  = []string{MediaTypeXML}

	lastDate atomic.Pointer[cachedHeader]
	lastLen  atomic.Pointer[cachedHeader]
)

type cachedHeader struct {
	n    int64
	vals []string
}

// dateHeader returns a shared Date header value refreshed once per second.
func dateHeader() []string {
	now := time.Now()
	sec := now.Unix()
	if e := lastDate.Load(); e != nil && e.n == sec {
		return e.vals
	}
	vals := []string{now.UTC().Format(http.TimeFormat)}
	lastDate.Store(&cachedHeader{n: sec, vals: vals})
	return vals
}

// lengthHeader returns a shared Content-Length header value for n, reusing the
// previous formatting when consecutive responses have the same size.
func lengthHeader(n int) []string {
	n64 := int64(n)
	if e := lastLen.Load(); e != nil && e.n == n64 {
		return e.vals
	}
	vals := []string{itoa(n)}
	lastLen.Store(&cachedHeader{n: n64, vals: vals})
	return vals
}

func writeBytes(w http.ResponseWriter, contentType string, status int, body []byte) {
	h := w.Header()
	if contentType != "" {
		switch contentType {
		case MediaTypeJSON:
			h["Content-Type"] = ctJSONHeader
		case MediaTypeXML:
			h["Content-Type"] = ctXMLHeader
		default:
			h["Content-Type"] = []string{contentType}
		}
	}
	if status != http.StatusNoContent && status != http.StatusNotModified {
		h["Content-Length"] = lengthHeader(len(body))
	}
	h["Date"] = dateHeader()
	w.WriteHeader(status)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}

// setLocation sets the Location header for a created resource.
func setLocation(w http.ResponseWriter, r *http.Request, basePath string, p model.Path) {
	path := dataURLPath(basePath, p)
	if r != nil && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		path = scheme + "://" + r.Host + path
	}
	w.Header().Set("Location", path)
}

// dataURLPath builds the percent-encoded RESTCONF data URL for p.
func dataURLPath(basePath string, p model.Path) string {
	b := make([]byte, 0, len(basePath)+8+len(p)*24)
	b = append(b, basePath...)
	b = append(b, "/data"...)
	for _, st := range p {
		b = append(b, '/')
		if st.QName.Module != "" {
			b = append(b, st.QName.Module...)
			b = append(b, ':')
		}
		b = append(b, st.QName.Name...)
		switch {
		case len(st.Keys) > 0:
			b = append(b, '=')
			for i, kv := range st.Keys {
				if i > 0 {
					b = append(b, '/')
				}
				b = append(b, escapePathSegment(kv.Value.Str)...)
			}
		case st.Value != nil:
			b = append(b, '=')
			b = append(b, escapePathSegment(st.Value.Str)...)
		case st.Position > 0:
			b = append(b, '=')
			b = append(b, strconv.FormatUint(st.Position, 10)...)
		}
	}
	return string(b)
}

// escapePathSegment percent-encodes a URL path segment value (RFC 3986 pchar
// set: unreserved plus sub-delims except that '/' and '=' in values are
// escaped because they are structural in RESTCONF key/value lists).
func escapePathSegment(s string) string {
	const upperhex = "0123456789ABCDEF"
	needs := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isPathSegmentSafe(c) {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	b := make([]byte, 0, len(s)+8)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isPathSegmentSafe(c) {
			b = append(b, c)
			continue
		}
		b = append(b, '%', upperhex[c>>4], upperhex[c&0x0f])
	}
	return string(b)
}

func isPathSegmentSafe(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	case c == '-' || c == '.' || c == '_' || c == '~':
		return true
	case c == '!' || c == '$' || c == '&' || c == '\'' || c == '(' || c == ')' ||
		c == '*' || c == '+' || c == ',' || c == ';' || c == ':' || c == '@':
		return true
	}
	return false
}
