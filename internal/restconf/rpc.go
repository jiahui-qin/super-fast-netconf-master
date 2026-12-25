package restconf

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

const operationsAllow = "GET, OPTIONS"
const operationInvokeAllow = "POST, OPTIONS"

func (s *Server) handleOperations(w http.ResponseWriter, r *http.Request, tail string) {
	if r.Method == http.MethodOptions {
		allow := operationsAllow
		if tail != "" {
			allow = operationInvokeAllow
		}
		w.Header().Set("Allow", allow)
		writeBytes(w, "", http.StatusOK, nil)
		return
	}
	if tail == "" {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", operationsAllow)
			s.writeError(w, bestEffortEncoding(r),
				errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
				http.StatusMethodNotAllowed, "")
			return
		}
		enc, ok := s.negotiate(w, r)
		if !ok {
			return
		}
		writeBytes(w, mediaType(enc), http.StatusOK, s.encodeOperations(enc))
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", operationInvokeAllow)
		s.writeError(w, bestEffortEncoding(r),
			errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
			http.StatusMethodNotAllowed, "")
		return
	}
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	if strings.Contains(tail, "/") {
		s.writeError(w, enc, errDataMissing("unknown operation"), http.StatusNotFound, "")
		return
	}
	opRaw, uerr := url.PathUnescape(tail)
	if uerr != nil {
		s.writeError(w, enc, errProtocol(model.TagMalformedMessage, "invalid percent-encoding in operation name"), 0, "")
		return
	}
	mod, name, identOK := splitIdent(opRaw)
	if !identOK || mod == "" {
		s.writeError(w, enc, errInvalid(fmt.Sprintf("operation %q must be module-qualified", opRaw)), 0, "")
		return
	}
	q := model.QName{Module: mod, Name: name}
	opSchema := s.svc.Schema.RPC(q)
	if opSchema == nil {
		s.writeError(w, enc, errDataMissing(fmt.Sprintf("operation %s is not defined in the schema", q)), http.StatusNotFound, "")
		return
	}
	if s.svc.RPC == nil {
		s.writeError(w, enc, errProtocol(model.TagOperationNotSupported, "RPC service is not enabled"), http.StatusMethodNotAllowed, "")
		return
	}
	s.invokeOperation(w, r, enc, opSchema, q, nil, false)
}

// handleActionInvoke handles POST /restconf/data/<target-path>/<action>.
func (s *Server) handleActionInvoke(w http.ResponseWriter, r *http.Request, respEnc model.Encoding, act *resolvedAction) {
	if act == nil || act.schema == nil || act.target == nil {
		s.writeError(w, respEnc, errDataMissing("unknown action"), http.StatusNotFound, "")
		return
	}
	if s.svc.RPC == nil {
		s.writeError(w, respEnc, errProtocol(model.TagOperationNotSupported, "RPC service is not enabled"), http.StatusMethodNotAllowed, "")
		return
	}
	root, err := s.requireRunning()
	if err != nil {
		s.writeError(w, respEnc, err, 0, "")
		return
	}
	if _, found := lookupTarget(root, act.target); !found {
		s.writeError(w, respEnc, errWithPath(errDataMissing("action target resource does not exist"), act.target.path), 0, "")
		return
	}
	s.invokeOperation(w, r, respEnc, act.schema, act.schema.QName, act.target.path.Clone(), true)
}

func (s *Server) invokeOperation(w http.ResponseWriter, r *http.Request, respEnc model.Encoding, opSchema *model.SchemaNode, q model.QName, target model.Path, isAction bool) {
	ct := r.Header.Get("Content-Type")
	var reqEnc model.Encoding
	if ct != "" {
		e, ok := parseContentType(ct)
		if !ok {
			s.writeError(w, respEnc,
				errProtocol(model.TagOperationNotSupported, "unsupported Content-Type: "+ct),
				http.StatusUnsupportedMediaType, "")
			return
		}
		reqEnc = e
	} else {
		reqEnc = model.EncodingJSON
	}
	body, berr := readBody(r)
	if berr != nil {
		s.writeError(w, respEnc, berr, 0, "")
		return
	}
	if len(body) > 0 && ct == "" {
		s.writeError(w, respEnc,
			errProtocol(model.TagOperationNotSupported, "missing Content-Type"),
			http.StatusUnsupportedMediaType, "")
		return
	}
	var input *model.Node
	inDef := opSchema.Input()
	if len(body) > 0 {
		if inDef == nil {
			s.writeError(w, respEnc, errBadElement("operation does not accept input"), 0, "")
			return
		}
		n, derr := s.svc.Codec.DecodeNode(body, reqEnc, inDef, api.DecodeOptions{})
		if derr != nil {
			s.writeError(w, respEnc, normalizeError(model.AsError(derr)), 0, "")
			return
		}
		input = n
	}
	if e := checkMandatoryInput(inDef, input); e != nil {
		s.writeError(w, respEnc, e, 0, "")
		return
	}
	var out *model.Node
	var err error
	if isAction {
		out, err = s.svc.RPC.InvokeAction(r.Context(), target, q, input)
	} else {
		out, err = s.svc.RPC.InvokeRPC(r.Context(), q, input)
	}
	if err != nil {
		s.writeError(w, respEnc, err, 0, "")
		return
	}
	if out == nil {
		writeBytes(w, mediaType(respEnc), http.StatusOK, nil)
		return
	}
	s.writeEncodedNode(w, respEnc, out, api.EncodeOptions{Content: model.ContentAll})
}

func checkMandatoryInput(def *model.SchemaNode, input *model.Node) *model.Error {
	if def == nil {
		return nil
	}
	for _, c := range def.Children {
		if !c.Mandatory {
			continue
		}
		switch c.Kind {
		case model.SchemaLeaf, model.SchemaContainer, model.SchemaAnyData, model.SchemaAnyXML:
			if input == nil || input.Child(c.QName) == nil {
				e := model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
					fmt.Sprintf("missing mandatory input %s", c.QName))
				return e
			}
		}
	}
	return nil
}

func (s *Server) encodeOperations(enc model.Encoding) []byte {
	type op struct {
		q  model.QName
		ns string
	}
	ops := make([]op, 0, len(s.svc.Schema.RPCs))
	for _, r := range s.svc.Schema.RPCs {
		ns := ""
		if m := s.svc.Schema.Module(r.QName.Module); m != nil {
			ns = m.Namespace
		}
		ops = append(ops, op{q: r.QName, ns: ns})
	}
	sort.SliceStable(ops, func(i, j int) bool {
		if ops[i].q.Module != ops[j].q.Module {
			return ops[i].q.Module < ops[j].q.Module
		}
		return ops[i].q.Name < ops[j].q.Name
	})
	if enc == model.EncodingXML {
		b := make([]byte, 0, 128+len(ops)*64)
		b = append(b, `<operations xmlns="`+restconfNS+`">`...)
		for _, o := range ops {
			b = append(b, '<')
			b = appendXMLEscaped(b, o.q.Name)
			if o.ns != "" {
				b = append(b, ` xmlns="`...)
				b = appendXMLEscaped(b, o.ns)
				b = append(b, '"')
			}
			b = append(b, "/>"...)
		}
		b = append(b, `</operations>`...)
		return b
	}
	b := make([]byte, 0, 128+len(ops)*48)
	b = append(b, `{"ietf-restconf:operations":{`...)
	for i, o := range ops {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendJSONString(b, o.q.String())
		b = append(b, `:{}`...)
	}
	b = append(b, `}}`...)
	return b
}
