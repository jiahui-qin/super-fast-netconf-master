package restconf

import (
	"errors"
	"net/http"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func (s *Server) writeResponseTooBig(w http.ResponseWriter, enc model.Encoding) {
	s.writeError(w, enc,
		model.NewError(model.ErrorTypeApplication, model.TagOperationFailed,
			"response exceeds 8 MiB; use depth, fields, or filter to reduce the response"),
		http.StatusInternalServerError, "")
}

type cachedDocumentCodec interface {
	CachedNodeDocument(node *model.Node, enc model.Encoding, opts api.EncodeOptions) ([]byte, bool)
}

func (s *Server) writeEncodedNode(w http.ResponseWriter, enc model.Encoding, node *model.Node, opts api.EncodeOptions) {
	if node == nil {
		s.writeError(w, enc, model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "empty response node"), 0, "")
		return
	}
	if cd, ok := s.svc.Codec.(cachedDocumentCodec); ok {
		if data, hit := cd.CachedNodeDocument(node, enc, opts); hit {
			if len(data) > DefaultMaxResponseBytes {
				s.writeResponseTooBig(w, enc)
				return
			}
			writeBytes(w, mediaType(enc), http.StatusOK, data)
			return
		}
	}
	lb := acquireLimitBuffer(DefaultMaxResponseBytes)
	defer releaseLimitBuffer(lb)
	err := s.svc.Codec.EncodeNodeTo(lb, node, enc, opts)
	if err != nil || lb.err != nil {
		if errors.Is(err, errResponseTooBig) || errors.Is(lb.err, errResponseTooBig) {
			s.writeResponseTooBig(w, enc)
			return
		}
		s.writeError(w, enc, err, 0, "")
		return
	}
	writeBytes(w, mediaType(enc), http.StatusOK, lb.Bytes())
}

// writeEncodedTree encodes a datastore-root response. JSON is one object;
// XML is wrapped in the RFC 8040 <data xmlns="..."> envelope with a
// self-closing empty element for an empty datastore.
func (s *Server) writeEncodedTree(w http.ResponseWriter, enc model.Encoding, tree *model.Tree, opts api.EncodeOptions) {
	lb := acquireLimitBuffer(DefaultMaxResponseBytes)
	defer releaseLimitBuffer(lb)
	if enc == model.EncodingXML {
		const open = `<data xmlns="` + restconfNS + `">`
		const empty = `<data xmlns="` + restconfNS + `"/>`
		if _, err := lb.WriteString(open); err != nil {
			s.writeResponseTooBig(w, enc)
			return
		}
		before := len(lb.Bytes())
		err := s.svc.Codec.EncodeTreeTo(lb, tree, enc, opts)
		if err != nil || lb.err != nil {
			if errors.Is(err, errResponseTooBig) || errors.Is(lb.err, errResponseTooBig) {
				s.writeResponseTooBig(w, enc)
				return
			}
			s.writeError(w, enc, err, 0, "")
			return
		}
		if len(lb.Bytes()) == before {
			lb.buf = append(lb.buf[:0], empty...)
		} else if _, err := lb.WriteString("</data>"); err != nil {
			s.writeResponseTooBig(w, enc)
			return
		}
		writeBytes(w, MediaTypeXML, http.StatusOK, lb.Bytes())
		return
	}
	err := s.svc.Codec.EncodeTreeTo(lb, tree, enc, opts)
	if err != nil || lb.err != nil {
		if errors.Is(err, errResponseTooBig) || errors.Is(lb.err, errResponseTooBig) {
			s.writeResponseTooBig(w, enc)
			return
		}
		s.writeError(w, enc, err, 0, "")
		return
	}
	writeBytes(w, MediaTypeJSON, http.StatusOK, lb.Bytes())
}
