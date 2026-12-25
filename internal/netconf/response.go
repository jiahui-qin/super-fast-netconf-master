package netconf

import (
	"sort"
	"sync"

	"lighty-go/internal/model"
)

// frameHeadroom is reserved at the start of every outbound buffer so a chunk
// header ("\n#<len>\n", at most 17 bytes) can be written in place without
// copying the payload.
const frameHeadroom = 20

// maxPooledBufCap bounds retained encode buffers; larger responses are left to
// the GC to avoid pinning multi-megabyte buffers in the pool.
const maxPooledBufCap = 64 << 10

type outBuf struct {
	b []byte
}

var outBufPool = sync.Pool{
	New: func() any { return &outBuf{b: make([]byte, frameHeadroom, 2048)} },
}

func acquireOutBuf() *outBuf {
	if v := outBufPool.Get(); v != nil {
		o := v.(*outBuf)
		o.b = o.b[:frameHeadroom]
		return o
	}
	return &outBuf{b: make([]byte, frameHeadroom, 2048)}
}

func releaseOutBuf(o *outBuf) {
	if o != nil && cap(o.b) <= maxPooledBufCap {
		o.b = o.b[:frameHeadroom]
		outBufPool.Put(o)
	}
}

func (o *outBuf) reset()                { o.b = o.b[:frameHeadroom] }
func (o *outBuf) payloadLen() int       { return len(o.b) - frameHeadroom }
func (o *outBuf) appendString(s string) { o.b = append(o.b, s...) }
func (o *outBuf) appendByte(c byte)     { o.b = append(o.b, c) }
func (o *outBuf) appendBytes(b []byte)  { o.b = append(o.b, b...) }
func (o *outBuf) appendEscapedText(s string) {
	o.b = appendXMLText(o.b, s)
}
func (o *outBuf) appendEscapedAttr(s string) {
	o.b = appendXMLAttrValue(o.b, s)
}

// beginReply resets the buffer and writes the <rpc-reply> opening tag. When
// hasID is false the message-id attribute is omitted (used only when the
// request lacked a usable message-id).
func (o *outBuf) beginReply(messageID string, hasID bool) {
	o.reset()
	o.appendString(`<rpc-reply xmlns="` + xmlnsBase10 + `"`)
	if hasID {
		o.appendString(` message-id="`)
		o.appendEscapedAttr(messageID)
		o.appendByte('"')
	}
	o.appendByte('>')
}

func (o *outBuf) endReply() {
	o.appendString("</rpc-reply>")
}

// appendRPCError renders one RFC 6241 <rpc-error> element.
func (o *outBuf) appendRPCError(me *model.Error) {
	if me == nil {
		return
	}
	o.appendString("<rpc-error><error-type>")
	o.appendEscapedText(string(me.Type))
	o.appendString("</error-type><error-tag>")
	o.appendEscapedText(string(me.Tag))
	o.appendString("</error-tag><error-severity>")
	o.appendEscapedText(string(me.Severity))
	o.appendString("</error-severity>")
	if me.AppTag != "" {
		o.appendString("<error-app-tag>")
		o.appendEscapedText(me.AppTag)
		o.appendString("</error-app-tag>")
	}
	if me.Path != "" {
		o.appendString("<error-path>")
		o.appendEscapedText(me.Path)
		o.appendString("</error-path>")
	}
	if me.Message != "" {
		o.appendString(`<error-message xml:lang="en">`)
		o.appendEscapedText(me.Message)
		o.appendString("</error-message>")
	}
	if len(me.Info) > 0 {
		o.appendString("<error-info>")
		keys := make([]string, 0, len(me.Info))
		for k := range me.Info {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := me.Info[k]
			if isXMLName(k) {
				o.appendByte('<')
				o.appendString(k)
				o.appendByte('>')
				o.appendEscapedText(v)
				o.appendString("</")
				o.appendString(k)
				o.appendByte('>')
			} else {
				o.appendString(`<info key="`)
				o.appendEscapedAttr(k)
				o.appendString(`">`)
				o.appendEscapedText(v)
				o.appendString("</info>")
			}
		}
		o.appendString("</error-info>")
	}
	o.appendString("</rpc-error>")
}

// normalizeError converts any error to a fully populated *model.Error copy.
func normalizeError(err error) *model.Error {
	if err == nil {
		return nil
	}
	me := model.AsError(err)
	c := *me
	if c.Type == "" {
		c.Type = model.ErrorTypeApplication
	}
	if c.Tag == "" {
		c.Tag = model.TagOperationFailed
	}
	if c.Severity == "" {
		c.Severity = model.SeverityError
	}
	if c.Message == "" && c.Err != nil {
		c.Message = c.Err.Error()
	}
	return &c
}

func errProtocol(tag model.ErrorTag, msg string) *model.Error {
	return model.NewError(model.ErrorTypeProtocol, tag, msg)
}

func errApp(tag model.ErrorTag, msg string) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, msg)
}

func toModelErrors(err error) []*model.Error {
	if err == nil {
		return nil
	}
	return []*model.Error{normalizeError(err)}
}

// appendServerHello builds the EOM-framed server hello.
func appendServerHello(dst []byte, schema *model.Schema, sessionID uint32) []byte {
	dst = append(dst, `<?xml version="1.0" encoding="UTF-8"?><hello xmlns="`...)
	dst = append(dst, xmlnsBase10...)
	dst = append(dst, `"><capabilities>`...)
	for _, cap := range Capabilities(schema) {
		dst = append(dst, "<capability>"...)
		dst = appendXMLText(dst, cap)
		dst = append(dst, "</capability>"...)
	}
	dst = append(dst, `</capabilities><session-id>`...)
	dst = appendUint(dst, uint64(sessionID))
	dst = append(dst, `</session-id></hello>`...)
	return dst
}

func appendUint(dst []byte, n uint64) []byte {
	var tmp [20]byte
	i := len(tmp)
	if n == 0 {
		return append(dst, '0')
	}
	for n > 0 {
		i--
		tmp[i] = byte('0' + n%10)
		n /= 10
	}
	return append(dst, tmp[i:]...)
}

// parseClientHello extracts the capability list from a client hello. Any
// malformed hello (including an unbound prefix) fails the session.
func parseClientHello(data []byte) ([]string, error) {
	root, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	if root.Local != "hello" {
		return nil, errProtocol(model.TagMalformedMessage, "expected <hello>")
	}
	if root.Space != "" && root.Space != xmlnsBase10 && root.Space != xmlnsBase11 {
		return nil, errProtocol(model.TagMalformedMessage, "unexpected hello namespace")
	}
	capsElem := root.child("capabilities")
	if capsElem == nil {
		return nil, errProtocol(model.TagMalformedMessage, "hello is missing <capabilities>")
	}
	if capsElem.HasNonWSText {
		return nil, errProtocol(model.TagMalformedMessage, "unexpected text in <capabilities>")
	}
	var caps []string
	for _, c := range capsElem.Children {
		if c.Local != "capability" {
			continue
		}
		if len(c.Children) > 0 {
			continue
		}
		caps = append(caps, trimSpaceString(c.Text))
	}
	return caps, nil
}

func trimSpaceString(s string) string {
	i, j := 0, len(s)
	for i < j && isXMLSpace(s[i]) {
		i++
	}
	for j > i && isXMLSpace(s[j-1]) {
		j--
	}
	return s[i:j]
}
