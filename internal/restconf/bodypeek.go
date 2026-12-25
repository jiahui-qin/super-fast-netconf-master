package restconf

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"lighty-go/internal/model"
)

// peekBodyQName extracts the root resource QName from a single-resource request
// body without fully decoding it. RESTCONF needs it so the schema-aware codec
// can be invoked with DecodeNode(def) for nested targets (for example POST to
// a container creates a child whose schema node is selected by its name).
func (s *Server) peekBodyQName(body []byte, enc model.Encoding, parent *model.SchemaNode) (model.QName, *model.Error) {
	if enc == model.EncodingXML {
		local, ns, err := peekXMLRoot(body)
		if err != nil {
			return model.QName{}, err
		}
		var mod string
		if ns == "" {
			if parent == nil {
				return model.QName{}, model.NewError(model.ErrorTypeApplication, model.TagUnknownNamespace,
					fmt.Sprintf("XML root <%s> has no namespace", local))
			}
			mod = parent.QName.Module
		} else {
			for _, m := range s.svc.Schema.Modules {
				if m.Namespace == ns {
					mod = m.Name
					break
				}
			}
			if mod == "" {
				return model.QName{}, model.NewError(model.ErrorTypeApplication, model.TagUnknownNamespace,
					"unknown XML namespace "+ns)
			}
		}
		if !validIdent(local) {
			return model.QName{}, errProtocol(model.TagMalformedMessage, "invalid XML element name")
		}
		return model.QName{Module: mod, Name: local}, nil
	}
	key, err := peekJSONRootName(body)
	if err != nil {
		return model.QName{}, err
	}
	mod, name, hasMod := strings.Cut(key, ":")
	if hasMod {
		if !validIdent(mod) || !validIdent(name) {
			return model.QName{}, errProtocol(model.TagMalformedMessage, "invalid JSON member name")
		}
		return model.QName{Module: mod, Name: name}, nil
	}
	if parent == nil {
		return model.QName{}, errProtocol(model.TagMalformedMessage, "top-level JSON member must be module-qualified")
	}
	if !validIdent(name) {
		return model.QName{}, errProtocol(model.TagMalformedMessage, "invalid JSON member name")
	}
	return model.QName{Module: parent.QName.Module, Name: name}, nil
}

func peekJSONRootName(data []byte) (string, *model.Error) {
	i := 0
	for i < len(data) && isJSONSpace(data[i]) {
		i++
	}
	if i >= len(data) || data[i] != '{' {
		return "", errProtocol(model.TagMalformedMessage, "JSON body must be an object")
	}
	i++
	for i < len(data) && isJSONSpace(data[i]) {
		i++
	}
	if i >= len(data) || data[i] == '}' {
		return "", errProtocol(model.TagMalformedMessage, "empty JSON object")
	}
	if data[i] != '"' {
		return "", errProtocol(model.TagMalformedMessage, "invalid JSON object member")
	}
	key, next, err := scanJSONString(data, i)
	if err != nil {
		return "", err
	}
	i = next
	for i < len(data) && isJSONSpace(data[i]) {
		i++
	}
	if i >= len(data) || data[i] != ':' {
		return "", errProtocol(model.TagMalformedMessage, "invalid JSON object after member name")
	}
	return key, nil
}

func isJSONSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func scanJSONString(data []byte, i int) (string, int, *model.Error) {
	if i >= len(data) || data[i] != '"' {
		return "", i, errProtocol(model.TagMalformedMessage, "expected JSON string")
	}
	i++
	var b strings.Builder
	for i < len(data) {
		c := data[i]
		if c == '"' {
			return b.String(), i + 1, nil
		}
		if c == '\\' {
			i++
			if i >= len(data) {
				return "", i, errProtocol(model.TagMalformedMessage, "unterminated JSON escape")
			}
			switch data[i] {
			case '"', '\\', '/':
				b.WriteByte(data[i])
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if i+4 >= len(data) {
					return "", i, errProtocol(model.TagMalformedMessage, "invalid JSON unicode escape")
				}
				n, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 32)
				if err != nil {
					return "", i, errProtocol(model.TagMalformedMessage, "invalid JSON unicode escape")
				}
				var buf [utf8.UTFMax]byte
				s := utf8.AppendRune(buf[:0], rune(n))
				b.Write(s)
				i += 4
			default:
				return "", i, errProtocol(model.TagMalformedMessage, "invalid JSON escape")
			}
			i++
			continue
		}
		if c < 0x20 {
			return "", i, errProtocol(model.TagMalformedMessage, "control character in JSON string")
		}
		b.WriteByte(c)
		i++
	}
	return "", i, errProtocol(model.TagMalformedMessage, "unterminated JSON string")
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// peekXMLRoot finds the root element's local name and resolved namespace URI
// (handling an optional XML declaration and comments before the root).
func peekXMLRoot(data []byte) (local, ns string, err *model.Error) {
	i := 0
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		i = 3
	}
	for {
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i >= len(data) || data[i] != '<' {
			return "", "", errProtocol(model.TagMalformedMessage, "invalid XML body")
		}
		if i+1 < len(data) && data[i+1] == '?' {
			end := strings.Index(string(data[i:]), "?>")
			if end < 0 {
				return "", "", errProtocol(model.TagMalformedMessage, "unterminated XML declaration")
			}
			i += end + 2
			continue
		}
		if i+3 < len(data) && string(data[i:i+4]) == "<!--" {
			end := strings.Index(string(data[i:]), "-->")
			if end < 0 {
				return "", "", errProtocol(model.TagMalformedMessage, "unterminated XML comment")
			}
			i += end + 3
			continue
		}
		break
	}
	if i+1 >= len(data) || data[i+1] == '/' || data[i+1] == '!' {
		return "", "", errProtocol(model.TagMalformedMessage, "invalid XML root element")
	}
	i++ // '<'
	start := i
	for i < len(data) && !isXMLSpace(data[i]) && data[i] != '>' && data[i] != '/' {
		i++
	}
	rawName := string(data[start:i])
	if rawName == "" {
		return "", "", errProtocol(model.TagMalformedMessage, "missing XML root element name")
	}
	attrs := make(map[string]string, 4)
	for i < len(data) && data[i] != '>' {
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i >= len(data) {
			return "", "", errProtocol(model.TagMalformedMessage, "unterminated XML start tag")
		}
		if data[i] == '/' {
			i++
			continue
		}
		an := i
		for i < len(data) && !isXMLSpace(data[i]) && data[i] != '=' && data[i] != '>' && data[i] != '/' {
			i++
		}
		attrName := string(data[an:i])
		for i < len(data) && isXMLSpace(data[i]) {
			i++
		}
		if i < len(data) && data[i] == '=' {
			i++
			for i < len(data) && isXMLSpace(data[i]) {
				i++
			}
			if i >= len(data) || (data[i] != '"' && data[i] != '\'') {
				return "", "", errProtocol(model.TagMalformedMessage, "invalid XML attribute value")
			}
			quote := data[i]
			i++
			vs := i
			for i < len(data) && data[i] != quote {
				i++
			}
			if i >= len(data) {
				return "", "", errProtocol(model.TagMalformedMessage, "unterminated XML attribute")
			}
			if attrName != "" {
				attrs[attrName] = string(data[vs:i])
			}
			i++
		} else if attrName == "" {
			return "", "", errProtocol(model.TagMalformedMessage, "malformed XML attribute")
		}
	}
	var prefix string
	local = rawName
	if j := strings.IndexByte(rawName, ':'); j >= 0 {
		prefix = rawName[:j]
		local = rawName[j+1:]
	}
	if local == "" {
		return "", "", errProtocol(model.TagMalformedMessage, "invalid XML element name")
	}
	if prefix != "" {
		ns = attrs["xmlns:"+prefix]
	} else {
		ns = attrs["xmlns"]
	}
	return local, ns, nil
}
