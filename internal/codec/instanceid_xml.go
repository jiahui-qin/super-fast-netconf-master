package codec

import (
	"fmt"
	"strings"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func resolveInstanceDef(schema *model.Schema, cur *model.SchemaNode, q model.QName, first bool) *model.SchemaNode {
	if schema == nil {
		return nil
	}
	if first {
		return schema.RootData(q)
	}
	if cur == nil {
		return nil
	}
	return cur.Child(q)
}

func unescapePathValue(escaped string) (string, *model.Error) {
	if !strings.ContainsRune(escaped, '\\') {
		return escaped, nil
	}
	var b strings.Builder
	b.Grow(len(escaped))
	for i := 0; i < len(escaped); i++ {
		if escaped[i] == '\\' {
			if i+1 >= len(escaped) {
				return "", codecErr(model.TagInvalidValue, "dangling escape in quoted path value")
			}
			i++
			b.WriteByte(escaped[i])
			continue
		}
		b.WriteByte(escaped[i])
	}
	return b.String(), nil
}

func appendPathQuoted(dst []byte, s string, quote byte) []byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' || c == quote {
			dst = append(dst, '\\')
		}
		dst = append(dst, c)
	}
	return dst
}

func appendPathQuotedString(b *strings.Builder, s string, quote byte) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' || c == quote {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
}

func isIdentityRefLeafDef(def *model.SchemaNode) bool {
	if def == nil || def.Type == nil {
		return false
	}
	eff, err := value.EffectiveType(def.Type)
	return err == nil && eff.Kind == model.TypeIdentityRef
}

// rewriteInstanceIDToXML rewrites a canonical module-qualified
// instance-identifier value into XML QName lexical form using prefixes
// allocated from ps. Identityref key/leaf-list predicate values are rewritten
// using the schema type; string predicate values are copied verbatim.
func rewriteInstanceIDToXML(c *Codec, ps *prefixSet, lexical string, dst []byte) ([]byte, *model.Error) {
	if len(lexical) == 0 || lexical[0] != '/' {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
			fmt.Sprintf("codec: instance-identifier value %q must start with '/'", lexical))
	}
	schema := c.schema
	var cur *model.SchemaNode
	first := true
	i := 0
	for i < len(lexical) {
		if lexical[i] != '/' {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: unexpected character in instance-identifier %q", lexical))
		}
		dst = append(dst, '/')
		i++
		if i >= len(lexical) {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: trailing '/' in instance-identifier %q", lexical))
		}
		start := i
		for i < len(lexical) && lexical[i] != '/' && lexical[i] != '[' {
			i++
		}
		tok := strings.TrimSpace(lexical[start:i])
		q, err := model.ParseQName(tok)
		if err != nil || q.Module == "" || q.Name == "" {
			return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
				fmt.Sprintf("codec: invalid step name %q in instance-identifier %q", tok, lexical))
		}
		prefix, perr := ps.prefixFor(q.Module)
		if perr != nil {
			return nil, perr
		}
		dst = append(dst, prefix...)
		dst = append(dst, ':')
		dst = append(dst, q.Name...)
		def := resolveInstanceDef(schema, cur, q, first)
		first = false
		if def != nil {
			cur = def
		} else {
			cur = nil
		}

		for i < len(lexical) && lexical[i] == '[' {
			dst = append(dst, '[')
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				dst = append(dst, ' ')
				i++
			}
			predStart := i
			for i < len(lexical) && lexical[i] != '=' && lexical[i] != ']' {
				i++
			}
			if i < len(lexical) && lexical[i] == ']' {
				dst = append(dst, lexical[predStart:i]...)
				dst = append(dst, ']')
				i++
				continue
			}
			if i >= len(lexical) || lexical[i] != '=' {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("codec: malformed predicate in instance-identifier %q", lexical))
			}
			predRaw := lexical[predStart:i]
			predTok := strings.TrimSpace(predRaw)
			var keyDef *model.SchemaNode
			if predTok == "." {
				dst = append(dst, predTok...)
				keyDef = cur
			} else {
				kq, kerr := model.ParseQName(predTok)
				if kerr != nil || kq.Module == "" || kq.Name == "" {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
						fmt.Sprintf("codec: invalid key name %q in instance-identifier %q", predTok, lexical))
				}
				kp, kperr := ps.prefixFor(kq.Module)
				if kperr != nil {
					return nil, kperr
				}
				dst = append(dst, kp...)
				dst = append(dst, ':')
				dst = append(dst, kq.Name...)
				if cur != nil && cur.Kind == model.SchemaList {
					keyDef = cur.Child(kq)
				}
			}
			dst = append(dst, '=')
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				dst = append(dst, ' ')
				i++
			}
			if i >= len(lexical) || (lexical[i] != '\'' && lexical[i] != '"') {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("codec: expected quoted value in instance-identifier %q", lexical))
			}
			quote := lexical[i]
			dst = append(dst, quote)
			i++
			vStart := i
			for i < len(lexical) {
				ch := lexical[i]
				if ch == '\\' {
					if i+1 >= len(lexical) {
						return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
							fmt.Sprintf("codec: dangling escape in instance-identifier %q", lexical))
					}
					i += 2
					continue
				}
				if ch == quote {
					break
				}
				i++
			}
			if i >= len(lexical) {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("codec: unterminated quoted value in instance-identifier %q", lexical))
			}
			escaped := lexical[vStart:i]
			if isIdentityRefLeafDef(keyDef) {
				val, uerr := unescapePathValue(escaped)
				if uerr != nil {
					return nil, uerr
				}
				j := strings.IndexByte(val, ':')
				if j <= 0 || j == len(val)-1 || strings.IndexByte(val[j+1:], ':') >= 0 {
					return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
						fmt.Sprintf("codec: identityref key value %q is not module-qualified", val))
				}
				mod, local := val[:j], val[j+1:]
				p, perr := ps.prefixFor(mod)
				if perr != nil {
					return nil, perr
				}
				dst = appendPathQuoted(dst, p+":"+local, quote)
			} else {
				dst = append(dst, escaped...)
			}
			dst = append(dst, quote)
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				dst = append(dst, ' ')
				i++
			}
			if i >= len(lexical) || lexical[i] != ']' {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue,
					fmt.Sprintf("codec: missing ']' in instance-identifier %q", lexical))
			}
			dst = append(dst, ']')
			i++
		}
	}
	return dst, nil
}

// resolveInstanceIDQuotedValues resolves XML prefixes inside quoted predicate
// values of an instance-identifier when the predicate key/leaf-list type is
// identityref. The input must already have had QName tokens outside quotes
// canonicalized by ResolveInstanceIDXML.
func resolveInstanceIDQuotedValues(schema *model.Schema, scope XMLNamespaceScope, lexical string) (string, *model.Error) {
	if len(lexical) == 0 || lexical[0] != '/' {
		return lexical, nil
	}
	var b strings.Builder
	b.Grow(len(lexical))
	var cur *model.SchemaNode
	first := true
	i := 0
	for i < len(lexical) {
		if lexical[i] != '/' {
			b.WriteString(lexical[i:])
			break
		}
		b.WriteByte('/')
		i++
		start := i
		for i < len(lexical) && lexical[i] != '/' && lexical[i] != '[' {
			i++
		}
		rawTok := lexical[start:i]
		b.WriteString(rawTok)
		tok := strings.TrimSpace(rawTok)
		q, err := model.ParseQName(tok)
		if err == nil && q.Module != "" && q.Name != "" {
			def := resolveInstanceDef(schema, cur, q, first)
			first = false
			if def != nil {
				cur = def
			} else {
				cur = nil
			}
		} else {
			first = false
			cur = nil
		}
		for i < len(lexical) && lexical[i] == '[' {
			b.WriteByte('[')
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				b.WriteByte(lexical[i])
				i++
			}
			predStart := i
			for i < len(lexical) && lexical[i] != '=' && lexical[i] != ']' {
				i++
			}
			if i < len(lexical) && lexical[i] == ']' {
				b.WriteString(lexical[predStart : i+1])
				i++
				continue
			}
			if i >= len(lexical) || lexical[i] != '=' {
				b.WriteString(lexical[predStart:])
				return b.String(), nil
			}
			predRaw := lexical[predStart:i]
			predTok := strings.TrimSpace(predRaw)
			b.WriteString(predRaw)
			b.WriteByte('=')
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				b.WriteByte(lexical[i])
				i++
			}
			if i >= len(lexical) || (lexical[i] != '\'' && lexical[i] != '"') {
				b.WriteString(lexical[i:])
				return b.String(), nil
			}
			quote := lexical[i]
			b.WriteByte(quote)
			i++
			vStart := i
			for i < len(lexical) {
				ch := lexical[i]
				if ch == '\\' {
					if i+1 < len(lexical) {
						i += 2
						continue
					}
					break
				}
				if ch == quote {
					break
				}
				i++
			}
			if i >= len(lexical) {
				b.WriteString(lexical[vStart:])
				return b.String(), nil
			}
			escaped := lexical[vStart:i]
			var keyDef *model.SchemaNode
			if predTok == "." {
				keyDef = cur
			} else if cur != nil && cur.Kind == model.SchemaList {
				if kq, kerr := model.ParseQName(predTok); kerr == nil {
					keyDef = cur.Child(kq)
				}
			}
			if isIdentityRefLeafDef(keyDef) {
				val, uerr := unescapePathValue(escaped)
				if uerr != nil {
					return "", uerr
				}
				canon, rerr := ResolveIdentityRefXML(schema, scope, val)
				if rerr != nil {
					return "", rerr
				}
				appendPathQuotedString(&b, canon, quote)
			} else {
				b.WriteString(escaped)
			}
			b.WriteByte(quote)
			i++
			for i < len(lexical) && lexical[i] == ' ' {
				b.WriteByte(lexical[i])
				i++
			}
			if i < len(lexical) && lexical[i] == ']' {
				b.WriteByte(']')
				i++
			}
		}
	}
	return b.String(), nil
}
