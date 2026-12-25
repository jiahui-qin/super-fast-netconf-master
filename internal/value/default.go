package value

import (
	"strings"

	"lighty-go/internal/model"
)

// ParseDefault parses a YANG default statement argument in the context of
// moduleName (the module whose namespace owns unprefixed QNames appearing in
// the default value) and returns its canonical lexical form for
// SchemaNode.Default / SchemaNode.Defaults.
//
// Unprefixed identityref values in the module's own namespace are qualified
// with moduleName (e.g. example-system's `default ethernet` on an identityref
// becomes "example-system:ethernet"). For unions, a first attempt is made with
// the raw lexical; if that fails and the lexical is unprefixed, the
// module-qualified form is tried (covers union members that are identityref).
// All canonicalization (int/decimal/bool/enum/bits/binary/union selection/
// leafref target type/identityref) is delegated to Parse; W1 must call this
// for every default it compiles (docs/ARCH.md §4.2/§7.2).
func ParseDefault(schema *model.Schema, t *model.Type, moduleName, lexical string) (string, *model.Error) {
	if t == nil {
		return "", schemaErr("value: nil type for default")
	}
	if moduleName == "" {
		return "", schemaErr("value: empty module name for default")
	}
	if v, err := Parse(schema, t, lexical); err == nil {
		return v.Str, nil
	} else if strings.Contains(lexical, ":") {
		return "", err
	}
	// Unprefixed value rejected in raw form: retry as a QName in the
	// declaring module's namespace (identityref, or union with an identityref
	// member).
	v, err := Parse(schema, t, moduleName+":"+lexical)
	if err != nil {
		return "", err
	}
	return v.Str, nil
}
