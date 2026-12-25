package netconf

import (
	"net/url"
	"sort"
	"strings"

	"lighty-go/internal/model"
)

// Base NETCONF capability URIs advertised by the MVP server, in hello order
// (docs/ARCH.md §9.1). The single source for both NETCONF hello (W4) and the
// synthesized ietf-netconf-monitoring netconf-state/capabilities list (W6 via
// StateProvider), so the two cannot drift (N-18/R-11/X-05).
const (
	CapBase10          = "urn:ietf:params:netconf:base:1.0"
	CapBase11          = "urn:ietf:params:netconf:base:1.1"
	CapWritableRunning = "urn:ietf:params:netconf:capability:writable-running:1.0"
	CapCandidate       = "urn:ietf:params:netconf:capability:candidate:1.0"
	CapValidate        = "urn:ietf:params:netconf:capability:validate:1.1"
	CapStartup         = "urn:ietf:params:netconf:capability:startup:1.0"
	CapRollbackOnError = "urn:ietf:params:netconf:capability:rollback-on-error:1.0"
)

// BaseCapabilities returns the fixed MVP capability list in hello order.
func BaseCapabilities() []string {
	return []string{
		CapBase10,
		CapBase11,
		CapWritableRunning,
		CapCandidate,
		CapValidate,
		CapStartup,
		CapRollbackOnError,
	}
}

// ModuleCapability builds the RFC 6241 §5.1 module capability URI:
//
//	<namespace>?module=<name>[&revision=<rev>][&features=<f1,f2>][&deviations=<d1,d2>]
//
// revision is emitted only when non-empty; features/deviations are sorted and
// comma-joined when non-empty. Query values are URL-escaped.
func ModuleCapability(m *model.Module) string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(m.Namespace)
	b.WriteString("?module=")
	b.WriteString(url.QueryEscape(m.Name))
	if m.Revision != "" {
		b.WriteString("&revision=")
		b.WriteString(url.QueryEscape(m.Revision))
	}
	if len(m.Features) > 0 {
		b.WriteString("&features=")
		b.WriteString(escapeCapList(m.Features))
	}
	if len(m.Deviations) > 0 {
		b.WriteString("&deviations=")
		b.WriteString(escapeCapList(m.Deviations))
	}
	return b.String()
}

// escapeCapList sorts names, URL-escapes each item, and joins with commas
// (commas remain literal separators as in RFC 6241 §5.1 examples).
func escapeCapList(names []string) string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	escaped := make([]string, len(sorted))
	for i, n := range sorted {
		escaped[i] = url.QueryEscape(n)
	}
	return strings.Join(escaped, ",")
}

// Capabilities returns the complete capability list for hello and
// netconf-state: the fixed base capabilities followed by one module capability
// per loaded module, sorted by module name. Modules without a namespace are
// skipped.
func Capabilities(schema *model.Schema) []string {
	out := BaseCapabilities()
	if schema == nil {
		return out
	}
	mods := append([]*model.Module(nil), schema.Modules...)
	sort.Slice(mods, func(i, j int) bool {
		if mods[i] == nil || mods[j] == nil {
			return false
		}
		return mods[i].Name < mods[j].Name
	})
	for _, m := range mods {
		if m == nil || m.Namespace == "" || m.Name == "" {
			continue
		}
		out = append(out, ModuleCapability(m))
	}
	return out
}
