package codec

import (
	"fmt"
	"strings"

	"lighty-go/internal/model"
)

// XMLNamespaceScope maps XML prefixes to namespace URIs from the in-scope
// xmlns/xmlns:prefix declarations at the element carrying the lexical value.
// The empty prefix ("") is the default namespace (xmlns="...").
type XMLNamespaceScope map[string]string

func codecErr(tag model.ErrorTag, format string, args ...any) *model.Error {
	return model.NewError(model.ErrorTypeApplication, tag, fmt.Sprintf(format, args...))
}

// moduleNameForXMLPrefix resolves an XML prefix to the loaded YANG module name
// via the in-scope namespace declarations and the schema's module namespaces.
func moduleNameForXMLPrefix(schema *model.Schema, scope XMLNamespaceScope, prefix string) (string, *model.Error) {
	if schema == nil {
		return "", codecErr(model.TagOperationFailed, "XML prefix resolution requires a compiled schema")
	}
	ns, ok := scope[prefix]
	if !ok || ns == "" {
		return "", codecErr(model.TagUnknownNamespace, "XML prefix %q is not bound in the in-scope namespace declarations", prefix)
	}
	for _, m := range schema.Modules {
		if m.Namespace == ns {
			return m.Name, nil
		}
	}
	return "", codecErr(model.TagUnknownNamespace, "XML namespace %q (prefix %q) does not match any loaded module", ns, prefix)
}

// ResolveIdentityRefXML resolves the XML lexical form of an identityref
// ("prefix:identity", or unprefixed "identity" using the default namespace)
// to the canonical module-name-qualified form ("module:identity") that
// internal/value.Parse expects. XML prefixes need not equal module names
// (e.g. module example-system has prefix exsys: "exsys:ethernet" becomes
// "example-system:ethernet").
//
// The codec MUST call this (and then value.Parse) for XML identityref leaf
// values. JSON identityref values already use module names and must not use it.
func ResolveIdentityRefXML(schema *model.Schema, scope XMLNamespaceScope, lexical string) (string, *model.Error) {
	if lexical == "" {
		return "", codecErr(model.TagInvalidValue, "empty identityref value")
	}
	prefix, local := "", lexical
	if i := strings.IndexByte(lexical, ':'); i >= 0 {
		if i == 0 || i == len(lexical)-1 || strings.IndexByte(lexical[i+1:], ':') >= 0 {
			return "", codecErr(model.TagInvalidValue, "invalid identityref lexical value %q", lexical)
		}
		prefix, local = lexical[:i], lexical[i+1:]
	}
	module, err := moduleNameForXMLPrefix(schema, scope, prefix)
	if err != nil {
		return "", err
	}
	return module + ":" + local, nil
}

// ResolveInstanceIDXML rewrites every QName token (prefix:local) outside
// quoted predicate/leaf-list values from XML prefix to module name, so the
// result is canonical module-qualified and can be passed to
// internal/value.Parse for an instance-identifier leaf. Both single- and
// double-quoted values (RFC 7950 quoted-string) are copied verbatim; positional
// predicates like [2] contain no QName and pass through unchanged.
//
// Prefixes inside quoted values are left untouched: they are data values, not
// QName tokens. If a quoted value is typed as identityref (an identityref list
// key or leaf-list predicate), the codec resolves that value separately with
// ResolveIdentityRefXML using the key/leaf-list schema type before calling
// value.Parse.
//
// Example (module example-system, prefix exsys):
//
//	/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu
//	-> /example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu
func ResolveInstanceIDXML(schema *model.Schema, scope XMLNamespaceScope, lexical string) (string, *model.Error) {
	if lexical == "" {
		return "", codecErr(model.TagInvalidValue, "empty instance-identifier value")
	}
	var b strings.Builder
	b.Grow(len(lexical) + 16)
	i := 0
	for i < len(lexical) {
		c := lexical[i]
		if c == '\'' || c == '"' {
			// Quoted value (RFC 7950 accepts both single and double quotes):
			// copy verbatim, respecting backslash escapes.
			quote := c
			b.WriteByte(c)
			i++
			closed := false
			for i < len(lexical) {
				ch := lexical[i]
				if ch == '\\' && i+1 < len(lexical) {
					b.WriteByte(ch)
					b.WriteByte(lexical[i+1])
					i += 2
					continue
				}
				b.WriteByte(ch)
				i++
				if ch == quote {
					closed = true
					break
				}
			}
			if !closed {
				return "", codecErr(model.TagInvalidValue, "unterminated quoted value in instance-identifier %q", lexical)
			}
			continue
		}
		if isNameChar(c) || c == ':' {
			start := i
			for i < len(lexical) && (isNameChar(lexical[i]) || lexical[i] == ':') {
				i++
			}
			tok := lexical[start:i]
			if strings.Contains(tok, ":") {
				q, err := model.ParseQName(tok)
				if err != nil || q.Module == "" || q.Name == "" {
					return "", codecErr(model.TagInvalidValue, "invalid QName %q in instance-identifier %q", tok, lexical)
				}
				module, merr := moduleNameForXMLPrefix(schema, scope, q.Module)
				if merr != nil {
					return "", merr
				}
				b.WriteString(module)
				b.WriteByte(':')
				b.WriteString(q.Name)
			} else {
				b.WriteString(tok)
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), nil
}

func isNameChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
}
