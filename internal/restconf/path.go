package restconf

import (
	"fmt"
	"net/url"
	"strings"
	"sync"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

const defaultPathCacheSize = 2048

// parsedPath is the cached result of parsing a RESTCONF data URL path.
// Cached values are immutable and shared across goroutines.
type parsedPath struct {
	raw   string
	path  model.Path
	steps []*model.SchemaNode
	err   *model.Error
}

// pathCache is a bounded, concurrency-safe map from raw escaped RESTCONF data
// path to its parsed representation. It avoids re-parsing and re-normalizing
// scalar keys on hot GET paths.
type pathCache struct {
	mu  sync.RWMutex
	m   map[string]*parsedPath
	max int
}

func (c *pathCache) init(max int) {
	c.mu.Lock()
	c.m = make(map[string]*parsedPath, 64)
	c.max = max
	c.mu.Unlock()
}

func (c *pathCache) get(raw string) *parsedPath {
	c.mu.RLock()
	p := c.m[raw]
	c.mu.RUnlock()
	return p
}

func (c *pathCache) put(raw string, p *parsedPath) {
	c.mu.Lock()
	if c.m == nil {
		c.m = make(map[string]*parsedPath, 64)
	}
	if c.max <= 0 {
		c.max = defaultPathCacheSize
	}
	if len(c.m) >= c.max {
		c.m = make(map[string]*parsedPath, 64)
	}
	c.m[raw] = p
	c.mu.Unlock()
}

// parsePathCached returns the parsed path for raw (escaped remainder after
// /restconf/data). raw "" is the datastore root.
func (s *Server) parsePathCached(raw string) *parsedPath {
	if p := s.cache.get(raw); p != nil {
		return p
	}
	p := s.parsePath(raw)
	s.cache.put(raw, p)
	return p
}

func (s *Server) parsePath(raw string) *parsedPath {
	if raw == "" {
		return &parsedPath{raw: raw, path: model.Path{}}
	}
	segs := strings.Split(raw, "/")
	for _, seg := range segs {
		if seg == "" {
			e := errProtocol(model.TagMalformedMessage, "empty path segment")
			return &parsedPath{raw: raw, err: e}
		}
	}
	schema := s.svc.Schema
	steps := make(model.Path, 0, len(segs))
	nodes := make([]*model.SchemaNode, 0, len(segs))
	var partial model.Path
	var parent *model.SchemaNode

	for i := 0; i < len(segs); i++ {
		seg := segs[i]
		identRaw, valRaw, hasEq := strings.Cut(seg, "=")
		ident, err := url.PathUnescape(identRaw)
		if err != nil {
			return &parsedPath{raw: raw, err: errProtocol(model.TagMalformedMessage, "invalid percent-encoding in path")}
		}
		mod, name, ok := splitIdent(ident)
		if !ok {
			return &parsedPath{raw: raw, err: errInvalid(fmt.Sprintf("invalid node identifier %q", ident))}
		}
		var q model.QName
		var child *model.SchemaNode
		if parent == nil {
			if mod == "" {
				return &parsedPath{raw: raw, err: errInvalid(fmt.Sprintf("top-level node %q must be module-qualified", name))}
			}
			q = model.QName{Module: mod, Name: name}
			child = schema.DataIndex[q]
		} else {
			if mod == "" {
				q = model.QName{Module: parent.QName.Module, Name: name}
			} else {
				q = model.QName{Module: mod, Name: name}
			}
			child = parent.Child(q)
		}
		if child == nil {
			p := append(partial.Clone(), model.PathStep{QName: q})
			e := errDataMissing(fmt.Sprintf("data node %s does not exist in the schema", q)).WithPath(p.String())
			return &parsedPath{raw: raw, path: steps, steps: nodes, err: e}
		}
		switch child.Kind {
		case model.SchemaList:
			if hasEq {
				if len(child.Keys) == 0 {
					e := errInvalid(fmt.Sprintf("keyless list %s cannot be addressed with '='", child.QName))
					p := append(partial.Clone(), model.PathStep{QName: child.QName})
					return &parsedPath{raw: raw, path: steps, steps: nodes, err: e.WithPath(p.String())}
				}
				keys := make([]model.KeyValue, 0, len(child.Keys))
				for k := 0; k < len(child.Keys); k++ {
					var rawKey string
					if k == 0 {
						rawKey = valRaw
					} else {
						i++
						if i >= len(segs) {
							e := errInvalid(fmt.Sprintf("list %s expects %d key values", child.QName, len(child.Keys)))
							p := append(partial.Clone(), model.PathStep{QName: child.QName})
							return &parsedPath{raw: raw, path: steps, steps: nodes, err: e.WithPath(p.String())}
						}
						rawKey = segs[i]
					}
					decoded, uerr := url.PathUnescape(rawKey)
					if uerr != nil {
						return &parsedPath{raw: raw, err: errProtocol(model.TagMalformedMessage, "invalid percent-encoding in list key")}
					}
					keyQ := child.Keys[k]
					keySchema := child.Child(keyQ)
					if keySchema == nil || keySchema.Type == nil {
						e := errInvalid(fmt.Sprintf("list %s key %s is not defined", child.QName, keyQ))
						return &parsedPath{raw: raw, err: e}
					}
					v, verr := value.Parse(schema, keySchema.Type, decoded)
					if verr != nil {
						p := append(partial.Clone(), model.PathStep{QName: child.QName})
						return &parsedPath{raw: raw, path: steps, steps: nodes, err: verr.WithPath(p.String())}
					}
					keys = append(keys, model.KeyValue{QName: keyQ, Value: v})
				}
				st := model.PathStep{QName: child.QName, Keys: keys}
				steps = append(steps, st)
				nodes = append(nodes, child)
				partial = append(partial, st)
				parent = child
				continue
			}
			if i+1 < len(segs) {
				e := errInvalid(fmt.Sprintf("list %s requires key predicates before addressing a child", child.QName))
				p := append(partial.Clone(), model.PathStep{QName: child.QName})
				return &parsedPath{raw: raw, path: steps, steps: nodes, err: e.WithPath(p.String())}
			}
			st := model.PathStep{QName: child.QName}
			steps = append(steps, st)
			nodes = append(nodes, child)
			partial = append(partial, st)
			parent = child
		case model.SchemaLeafList:
			st := model.PathStep{QName: child.QName}
			if hasEq {
				decoded, uerr := url.PathUnescape(valRaw)
				if uerr != nil {
					return &parsedPath{raw: raw, err: errProtocol(model.TagMalformedMessage, "invalid percent-encoding in leaf-list value")}
				}
				v, verr := value.Parse(schema, child.Type, decoded)
				if verr != nil {
					p := append(partial.Clone(), model.PathStep{QName: child.QName})
					return &parsedPath{raw: raw, path: steps, steps: nodes, err: verr.WithPath(p.String())}
				}
				st.Value = &v
			}
			steps = append(steps, st)
			nodes = append(nodes, child)
			partial = append(partial, st)
			parent = child
		default:
			if hasEq {
				e := errInvalid(fmt.Sprintf("node %s does not accept a key or value predicate", child.QName))
				p := append(partial.Clone(), model.PathStep{QName: child.QName})
				return &parsedPath{raw: raw, path: steps, steps: nodes, err: e.WithPath(p.String())}
			}
			st := model.PathStep{QName: child.QName}
			steps = append(steps, st)
			nodes = append(nodes, child)
			partial = append(partial, st)
			parent = child
		}
	}
	return &parsedPath{raw: raw, path: steps, steps: nodes}
}

// splitIdent splits an optionally module-qualified identifier.
func splitIdent(s string) (module, name string, ok bool) {
	if s == "" {
		return "", "", false
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		if i == 0 || i == len(s)-1 || strings.IndexByte(s[i+1:], ':') >= 0 {
			return "", "", false
		}
		module, name = s[:i], s[i+1:]
	} else {
		name = s
	}
	if !validIdent(module) && module != "" {
		return "", "", false
	}
	if !validIdent(name) {
		return "", "", false
	}
	return module, name, true
}

func validIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		case i > 0 && (c >= '0' && c <= '9' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// resolvedAction holds a parsed action target path and its schema node.
type resolvedAction struct {
	target *parsedPath
	schema *model.SchemaNode
}

// parseActionPath attempts to interpret raw as .../<action-name>. It returns
// nil when raw does not name an action attached to the target schema node.
func (s *Server) parseActionPath(raw string) *resolvedAction {
	if raw == "" {
		return nil
	}
	idx := strings.LastIndexByte(raw, '/')
	var prefix, last string
	if idx < 0 {
		prefix, last = "", raw
	} else {
		prefix, last = raw[:idx], raw[idx+1:]
	}
	if prefix == "" || last == "" || strings.Contains(last, "=") {
		return nil
	}
	ident, err := url.PathUnescape(last)
	if err != nil {
		return nil
	}
	mod, name, ok := splitIdent(ident)
	if !ok {
		return nil
	}
	pp := s.parsePathCached(prefix)
	if pp.err != nil || len(pp.steps) == 0 {
		return nil
	}
	targetSchema := pp.steps[len(pp.steps)-1]
	if targetSchema.Kind != model.SchemaContainer && targetSchema.Kind != model.SchemaList {
		return nil
	}
	if targetSchema.Kind == model.SchemaList && len(pp.path[len(pp.path)-1].Keys) == 0 {
		return nil
	}
	if len(targetSchema.Actions) == 0 {
		return nil
	}
	var action *model.SchemaNode
	if mod != "" {
		q := model.QName{Module: mod, Name: name}
		for _, a := range targetSchema.Actions {
			if a.QName == q {
				action = a
				break
			}
		}
		if action == nil {
			if resolved := s.resolveModule(mod); resolved != mod {
				q.Module = resolved
				for _, a := range targetSchema.Actions {
					if a.QName == q {
						action = a
						break
					}
				}
			}
		}
	} else {
		want := model.QName{Module: targetSchema.QName.Module, Name: name}
		for _, a := range targetSchema.Actions {
			if a.QName == want {
				action = a
				break
			}
		}
		if action == nil {
			for _, a := range targetSchema.Actions {
				if a.QName.Name == name {
					if action != nil {
						return nil // ambiguous
					}
					action = a
				}
			}
		}
	}
	if action == nil {
		return nil
	}
	return &resolvedAction{target: pp, schema: action}
}

// resolveModule maps a module name or YANG prefix to a module name.
func (s *Server) resolveModule(nameOrPrefix string) string {
	if nameOrPrefix == "" {
		return ""
	}
	if s.svc.Schema.Module(nameOrPrefix) != nil {
		return nameOrPrefix
	}
	for _, m := range s.svc.Schema.Modules {
		if m.Prefix == nameOrPrefix {
			return m.Name
		}
	}
	return nameOrPrefix
}
