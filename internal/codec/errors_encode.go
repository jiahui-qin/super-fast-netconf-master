package codec

import (
	"lighty-go/internal/model"
)

// encodeErrorsXML appends the RFC 8040 error document to dst.
func encodeErrorsXML(dst []byte, errs []*model.Error) ([]byte, *model.Error) {
	b := dst
	b = append(b, `<errors xmlns="`...)
	b = append(b, restconfNS...)
	b = append(b, '"')
	if len(errs) == 0 {
		b = append(b, "/>"...)
		return b, nil
	}
	b = append(b, '>')
	for _, e := range errs {
		if e == nil {
			continue
		}
		b = append(b, "<error>"...)
		b = appendXMLTextElem(b, "error-type", string(e.Type))
		b = appendXMLTextElem(b, "error-tag", string(e.Tag))
		if e.AppTag != "" {
			b = appendXMLTextElem(b, "error-app-tag", e.AppTag)
		}
		if e.Path != "" {
			b = appendXMLTextElem(b, "error-path", e.Path)
		}
		b = appendXMLTextElem(b, "error-message", e.Message)
		if len(e.Info) > 0 {
			b = append(b, "<error-info>"...)
			for _, k := range sortedInfoKeys(e.Info) {
				b = append(b, '<')
				b = append(b, k...)
				b = append(b, '>')
				b = appendXMLText(b, e.Info[k])
				b = append(b, "</"...)
				b = append(b, k...)
				b = append(b, '>')
			}
			b = append(b, "</error-info>"...)
		}
		b = append(b, "</error>"...)
	}
	b = append(b, "</errors>"...)
	return b, nil
}

func appendXMLTextElem(dst []byte, name, text string) []byte {
	dst = append(dst, '<')
	dst = append(dst, name...)
	dst = append(dst, '>')
	dst = appendXMLText(dst, text)
	dst = append(dst, "</"...)
	dst = append(dst, name...)
	dst = append(dst, '>')
	return dst
}

// encodeErrorsJSON appends the RFC 8040 error document to dst.
func encodeErrorsJSON(dst []byte, errs []*model.Error) ([]byte, *model.Error) {
	b := dst
	b = append(b, `{"ietf-restconf:errors":`...)
	if len(errs) == 0 {
		b = append(b, "{}"...)
		b = append(b, '}')
		return b, nil
	}
	b = append(b, `{"error":[`...)
	first := true
	for _, e := range errs {
		if e == nil {
			continue
		}
		if !first {
			b = append(b, ',')
		}
		first = false
		b = append(b, '{')
		b = appendJSONString(b, "error-type")
		b = append(b, ':')
		b = appendJSONString(b, string(e.Type))
		b = append(b, ',')
		b = appendJSONString(b, "error-tag")
		b = append(b, ':')
		b = appendJSONString(b, string(e.Tag))
		if e.AppTag != "" {
			b = append(b, ',')
			b = appendJSONString(b, "error-app-tag")
			b = append(b, ':')
			b = appendJSONString(b, e.AppTag)
		}
		if e.Path != "" {
			b = append(b, ',')
			b = appendJSONString(b, "error-path")
			b = append(b, ':')
			b = appendJSONString(b, e.Path)
		}
		b = append(b, ',')
		b = appendJSONString(b, "error-message")
		b = append(b, ':')
		b = appendJSONString(b, e.Message)
		if len(e.Info) > 0 {
			b = append(b, ',')
			b = appendJSONString(b, "error-info")
			b = append(b, ':', '{')
			for i, k := range sortedInfoKeys(e.Info) {
				if i > 0 {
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
	b = append(b, "]}}"...)
	return b, nil
}
