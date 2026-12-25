package restconf

import (
	"net/http"
	"sort"

	"lighty-go/internal/model"
)

const hostMetaXMLType = "application/xrd+xml"

func (s *Server) handleHostMeta(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Allow", "GET, OPTIONS")
		writeBytes(w, "", http.StatusOK, nil)
	case http.MethodGet:
		b := make([]byte, 0, 200)
		b = append(b, `<?xml version="1.0" encoding="UTF-8"?>`...)
		b = append(b, `<XRD xmlns="http://docs.oasis-open.org/ns/xri/xrd-1.0"><Link rel="`...)
		b = append(b, hostMetaRel...)
		b = append(b, `" href="`...)
		b = appendXMLEscaped(b, s.basePath)
		b = append(b, `"/></XRD>`...)
		writeBytes(w, hostMetaXMLType, http.StatusOK, b)
	default:
		w.Header().Set("Allow", "GET, OPTIONS")
		s.writeError(w, bestEffortEncoding(r),
			errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
			http.StatusMethodNotAllowed, "")
	}
}

func (s *Server) handleYangLibraryVersion(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("Allow", "GET, OPTIONS")
		writeBytes(w, "", http.StatusOK, nil)
	case http.MethodGet:
		writeBytes(w, "text/plain", http.StatusOK, []byte(yangLibraryVer))
	default:
		w.Header().Set("Allow", "GET, OPTIONS")
		s.writeError(w, bestEffortEncoding(r),
			errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
			http.StatusMethodNotAllowed, "")
	}
}

func (s *Server) handleModules(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Allow", "GET, OPTIONS")
		writeBytes(w, "", http.StatusOK, nil)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET, OPTIONS")
		s.writeError(w, bestEffortEncoding(r),
			errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
			http.StatusMethodNotAllowed, "")
		return
	}
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	writeBytes(w, mediaType(enc), http.StatusOK, s.encodeModules(enc))
}

// encodeModules produces the RFC 8040 /restconf/modules representation
// (ietf-yang-library:modules-state) derived from the compiled schema.
func (s *Server) encodeModules(enc model.Encoding) []byte {
	mods := make([]*model.Module, len(s.svc.Schema.Modules))
	copy(mods, s.svc.Schema.Modules)
	sort.SliceStable(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
	if enc == model.EncodingXML {
		b := make([]byte, 0, 256+len(mods)*320)
		b = append(b, `<modules-state xmlns="`+yangLibraryNS+`"><module-set-id>`...)
		b = appendXMLEscaped(b, s.svc.Schema.ModuleSetID)
		b = append(b, `</module-set-id>`...)
		for _, m := range mods {
			b = append(b, `<module><name>`...)
			b = appendXMLEscaped(b, m.Name)
			b = append(b, `</name><revision>`...)
			b = appendXMLEscaped(b, m.Revision)
			b = append(b, `</revision><namespace>`...)
			b = appendXMLEscaped(b, m.Namespace)
			b = append(b, `</namespace>`...)
			for _, f := range m.Features {
				b = append(b, `<feature>`...)
				b = appendXMLEscaped(b, f)
				b = append(b, `</feature>`...)
			}
			for _, d := range sortedCopy(m.Deviations) {
				b = append(b, `<deviation>`...)
				b = appendXMLEscaped(b, d)
				b = append(b, `</deviation>`...)
			}
			b = append(b, `<conformance-type>implement</conformance-type></module>`...)
		}
		b = append(b, `</modules-state>`...)
		return b
	}
	b := make([]byte, 0, 256+len(mods)*200)
	b = append(b, `{"ietf-yang-library:modules-state":{"module-set-id":`...)
	b = appendJSONString(b, s.svc.Schema.ModuleSetID)
	b = append(b, `,"module":[`...)
	for i, m := range mods {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"name":`...)
		b = appendJSONString(b, m.Name)
		b = append(b, `,"revision":`...)
		b = appendJSONString(b, m.Revision)
		b = append(b, `,"namespace":`...)
		b = appendJSONString(b, m.Namespace)
		if len(m.Features) > 0 {
			b = append(b, `,"feature":[`...)
			for j, f := range m.Features {
				if j > 0 {
					b = append(b, ',')
				}
				b = appendJSONString(b, f)
			}
			b = append(b, ']')
		}
		if len(m.Deviations) > 0 {
			b = append(b, `,"deviation":[`...)
			for j, d := range sortedCopy(m.Deviations) {
				if j > 0 {
					b = append(b, ',')
				}
				b = appendJSONString(b, d)
			}
			b = append(b, ']')
		}
		b = append(b, `,"conformance-type":"implement"}`...)
	}
	b = append(b, `]}}`...)
	return b
}

func sortedCopy(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
