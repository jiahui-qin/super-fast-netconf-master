package netconf

import "errors"

// errFastFallback signals that parseXMLFast saw a construct outside its
// conservative subset and parseXML should retry with parseXMLSlow.
var errFastFallback = errors.New("fast XML parser fallback")

// parseXMLFast is a conservative fast scanner for simple, well-formed XML
// messages (the common NETCONF RPC shape): ASCII, no entity references,
// comments, CDATA, processing instructions or directives, and element/
// attribute names limited to a plain ASCII subset. On any construct outside
// that subset it returns errFastFallback so parseXML falls back to the general
// encoding/xml-based parser, which preserves exact error diagnostics and
// handling for complex documents. Hard resource limits (too many elements)
// are returned as real errors without a fallback parse.

type fastAttr struct {
	prefix string
	local  string
	val    string
}

type fastFrame struct {
	node   *xmlNode
	start  int
	prefix string
}

func isFastNameStart(c byte) bool {
	return c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func isFastNameChar(c byte) bool {
	return isFastNameStart(c) || c == '-' || c == '.' || (c >= '0' && c <= '9')
}

func hasNonWSBytes(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if !isXMLSpace(b[i]) {
			return true
		}
	}
	return false
}

// readFastName reads an element/attribute name at data[i:]. It returns the
// raw prefix and local name (empty prefix for unqualified names) and the end
// index. ok is false for anything outside the fast subset.
func readFastName(data []byte, i int) (prefix, local string, end int, ok bool) {
	start := i
	colon := -1
	segStart := i
	for i < len(data) {
		c := data[i]
		if isXMLSpace(c) || c == '>' || c == '/' || c == '=' {
			break
		}
		if c == ':' {
			if colon >= 0 || i == segStart || !isFastNameStart(data[segStart]) {
				return "", "", start, false
			}
			colon = i
			segStart = i + 1
			i++
			continue
		}
		if !isFastNameChar(c) {
			return "", "", start, false
		}
		if i == segStart && !isFastNameStart(c) {
			return "", "", start, false
		}
		i++
	}
	if i == start || i == segStart {
		return "", "", start, false
	}
	if colon >= 0 {
		return string(data[start:colon]), string(data[colon+1 : i]), i, true
	}
	return "", string(data[start:i]), i, true
}

func parseXMLFast(data []byte) (*xmlNode, error) {
	if len(data) < 3 || data[0] != '<' {
		return nil, errFastFallback
	}
	if data[1] == '?' || data[1] == '!' {
		return nil, errFastFallback
	}
	// Pre-scan: reject constructs the fast path does not model (entities,
	// non-ASCII, CR, illegal control characters, comments/CDATA/PI/DTD).
	for i := 0; i < len(data); i++ {
		c := data[i]
		if c == '&' || c >= 0x80 || c == '\r' {
			return nil, errFastFallback
		}
		if c < 0x20 && c != '\t' && c != '\n' {
			return nil, errFastFallback
		}
		if c == '<' {
			if i+1 >= len(data) {
				return nil, errFastFallback
			}
			if data[i+1] == '!' || data[i+1] == '?' {
				return nil, errFastFallback
			}
		}
	}
	var arena xmlArena
	var root *xmlNode
	rootClosed := false
	var frameArr [8]fastFrame
	frames := frameArr[:0]

	i := 0
	for i < len(data) {
		if data[i] != '<' {
			start := i
			for i < len(data) && data[i] != '<' {
				i++
			}
			seg := data[start:i]
			if len(frames) == 0 {
				if hasNonWSBytes(seg) {
					return nil, errFastFallback
				}
				continue
			}
			top := frames[len(frames)-1].node
			top.Text += string(seg)
			if !top.HasNonWSText && hasNonWSBytes(seg) {
				top.HasNonWSText = true
			}
			continue
		}
		if i+1 >= len(data) {
			return nil, errFastFallback
		}
		switch data[i+1] {
		case '/':
			i += 2
			pfx, local, end, ok := readFastName(data, i)
			if !ok {
				return nil, errFastFallback
			}
			i = end
			for i < len(data) && isXMLSpace(data[i]) {
				i++
			}
			if i >= len(data) || data[i] != '>' {
				return nil, errFastFallback
			}
			i++
			if len(frames) == 0 {
				return nil, errFastFallback
			}
			fr := frames[len(frames)-1]
			if fr.prefix != pfx || fr.node.Local != local {
				return nil, errFastFallback
			}
			fr.node.Raw = data[fr.start:i]
			frames = frames[:len(frames)-1]
			if len(frames) == 0 {
				rootClosed = true
			}
		case '!', '?':
			return nil, errFastFallback
		default:
			start := i
			i++
			pfx, local, end, ok := readFastName(data, i)
			if !ok {
				return nil, errFastFallback
			}
			i = end
			var parent *xmlNode
			if len(frames) > 0 {
				parent = frames[len(frames)-1].node
			} else if root != nil || rootClosed {
				return nil, errFastFallback
			}
			node, nok := arena.alloc(local, parent)
			if !nok {
				return nil, tooManyXMLNodesErr()
			}

			var rawAttrs [8]fastAttr
			nRaw := 0
			selfClose := false
			for {
				wsStart := i
				for i < len(data) && isXMLSpace(data[i]) {
					i++
				}
				if i >= len(data) {
					return nil, errFastFallback
				}
				if data[i] == '>' {
					i++
					break
				}
				if data[i] == '/' {
					if i+1 < len(data) && data[i+1] == '>' {
						i += 2
						selfClose = true
						break
					}
					return nil, errFastFallback
				}
				if i == wsStart {
					return nil, errFastFallback
				}
				apfx, alocal, aend, aok := readFastName(data, i)
				if !aok {
					return nil, errFastFallback
				}
				i = aend
				for i < len(data) && isXMLSpace(data[i]) {
					i++
				}
				if i >= len(data) || data[i] != '=' {
					return nil, errFastFallback
				}
				i++
				for i < len(data) && isXMLSpace(data[i]) {
					i++
				}
				if i >= len(data) || (data[i] != '"' && data[i] != '\'') {
					return nil, errFastFallback
				}
				quote := data[i]
				i++
				vstart := i
				for i < len(data) && data[i] != quote {
					c := data[i]
					if c == '<' || c == '\t' || c == '\n' {
						return nil, errFastFallback
					}
					i++
				}
				if i >= len(data) {
					return nil, errFastFallback
				}
				val := string(data[vstart:i])
				i++
				if apfx == "" && alocal == "xmlns" {
					for _, d := range node.decls {
						if d.prefix == "" {
							return nil, errFastFallback
						}
					}
					node.decls = append(node.decls, xmlDecl{prefix: "", uri: val})
					continue
				}
				if apfx == "xmlns" {
					for _, d := range node.decls {
						if d.prefix == alocal {
							return nil, errFastFallback
						}
					}
					node.decls = append(node.decls, xmlDecl{prefix: alocal, uri: val})
					continue
				}
				for k := 0; k < nRaw; k++ {
					if rawAttrs[k].prefix == apfx && rawAttrs[k].local == alocal {
						return nil, errFastFallback
					}
				}
				if nRaw == len(rawAttrs) {
					return nil, errFastFallback
				}
				rawAttrs[nRaw] = fastAttr{prefix: apfx, local: alocal, val: val}
				nRaw++
			}

			if pfx != "" {
				uri, found := node.lookupPrefix(pfx, nil)
				if !found || uri == "" {
					return nil, errFastFallback
				}
				node.Space = uri
			} else {
				uri, _ := node.lookupPrefix("", nil)
				node.Space = uri
			}
			for k := 0; k < nRaw; k++ {
				ra := rawAttrs[k]
				space := ""
				if ra.prefix != "" {
					if ra.prefix == "xml" {
						space = xmlnsXML
					} else {
						uri, found := node.lookupPrefix(ra.prefix, nil)
						if !found {
							return nil, errFastFallback
						}
						space = uri
					}
				}
				node.Attrs = append(node.Attrs, xmlAttr{Space: space, Local: ra.local, Value: ra.val})
			}

			if selfClose {
				node.Raw = data[start:i]
				if parent == nil {
					root = node
					rootClosed = true
				} else {
					parent.Children = append(parent.Children, node)
				}
				continue
			}
			if parent == nil {
				root = node
			} else {
				parent.Children = append(parent.Children, node)
			}
			if len(frames) == cap(frames) {
				ncap := cap(frames) * 2
				if ncap < 8 {
					ncap = 8
				}
				nf := make([]fastFrame, len(frames), ncap)
				copy(nf, frames)
				frames = nf
			}
			frames = append(frames, fastFrame{node: node, start: start, prefix: pfx})
		}
	}
	if root == nil || !rootClosed || len(frames) != 0 {
		return nil, errFastFallback
	}
	return root, nil
}
