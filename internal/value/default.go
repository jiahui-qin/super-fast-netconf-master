package value

import (
	"strings"

	"lighty-go/internal/model"
)

// ParseDefault parses a YANG default statement argument and returns its
// canonical lexical form for SchemaNode.Default / SchemaNode.Defaults.
//
// Context:
//   - moduleName is the module whose namespace owns unprefixed QNames in the
//     default value (the declaring/refining module).
//   - prefixes maps YANG prefixes to module names (the declaring module's own
//     prefix plus its imported module prefixes); it may be nil only when the
//     default is unprefixed or already module-name qualified. W1 builds this
//     map from the module/import statements: e.g. example-system has
//     prefixes{"exsys": "example-system"} so `default exsys:ethernet` and
//     `default ethernet` both normalize to "example-system:ethernet"; an
//     imported prefix such as {"if": "ietf-interfaces"} makes
//     `default if:ethernetCsmacd` normalize to "ietf-interfaces:ethernetCsmacd".
//
// Resolution: the raw lexical is tried first (covers string/enum/plain
// identityref with module names). If that fails, a QName prefix (or unprefixed
// identityref in the module's own namespace) is rewritten to its module name
// and parsing is retried; this covers identityref and unions with an
// identityref member. All canonicalization (int/decimal/bool/enum/bits/
// binary/union selection/leafref target type/identityref) is delegated to
// Parse. W1 MUST call this for every default it compiles (docs/ARCH.md
// §4.2/§7.2).
func ParseDefault(schema *model.Schema, t *model.Type, moduleName string, prefixes map[string]string, lexical string) (string, *model.Error) {
	if t == nil {
		return "", schemaErr("value: nil type for default")
	}
	if moduleName == "" {
		return "", schemaErr("value: empty module name for default")
	}
	if v, err := Parse(schema, t, lexical); err == nil {
		return v.Str, nil
	}
	rewritten, ok := rewriteDefaultQName(moduleName, prefixes, lexical)
	if !ok || rewritten == lexical {
		// Re-run to return the most relevant error.
		if _, err := Parse(schema, t, lexical); err != nil {
			return "", err
		}
		return "", invalid("default value %q could not be normalized", lexical)
	}
	v, err := Parse(schema, t, rewritten)
	if err != nil {
		return "", err
	}
	return v.Str, nil
}

// rewriteDefaultQName rewrites a YANG-prefixed default lexical ("prefix:name")
// to module-name qualification, or an unprefixed lexical to the declaring
// module's namespace. It returns ok=false when a prefix is not in prefixes.
func rewriteDefaultQName(moduleName string, prefixes map[string]string, lexical string) (string, bool) {
	if i := strings.IndexByte(lexical, ':'); i >= 0 {
		if i == 0 || i == len(lexical)-1 || strings.IndexByte(lexical[i+1:], ':') >= 0 {
			return "", false
		}
		prefix, local := lexical[:i], lexical[i+1:]
		mod, ok := prefixes[prefix]
		if !ok || mod == "" {
			return "", false
		}
		return mod + ":" + local, true
	}
	return moduleName + ":" + lexical, true
}
