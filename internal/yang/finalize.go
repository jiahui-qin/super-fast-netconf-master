package yang

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func logicalParent(n *model.SchemaNode) *model.SchemaNode {
	if n == nil {
		return nil
	}
	p := n.Parent
	for p != nil && (p.Kind == model.SchemaCase || p.Kind == model.SchemaChoice) {
		p = p.Parent
	}
	return p
}

func (c *compiler) applyAugments() *Error {
	applied := map[*augmentTask]bool{}
	for {
		progress := false
		for i := 0; i < len(c.augmentOrder); i++ {
			t := c.augmentOrder[i]
			if applied[t] {
				continue
			}
			target, found, err := c.resolveAugmentTarget(t)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			if aerr := c.applyAugment(t, target); aerr != nil {
				return aerr
			}
			applied[t] = true
			progress = true
		}
		var first *augmentTask
		for _, t := range c.augmentOrder {
			if !applied[t] {
				first = t
				break
			}
		}
		if first == nil {
			return nil
		}
		if !progress {
			return c.errAt(first.ctx, first.stmt.Line, first.stmt.Col, schemaPath(first.anchor),
				"augment target %q not found", first.path)
		}
	}
}

func (c *compiler) resolveAugPathQNames(t *augmentTask) ([]model.QName, []bool, *Error) {
	raw := strings.TrimSpace(t.path)
	abs := strings.HasPrefix(raw, "/")
	if abs {
		raw = raw[1:]
	}
	if raw == "" {
		return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "augment path is empty")
	}
	parts := strings.Split(raw, "/")
	qnames := make([]model.QName, 0, len(parts))
	prefixed := make([]bool, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "invalid augment path %q", t.path)
		}
		if i := strings.IndexByte(part, ':'); i >= 0 {
			if strings.IndexByte(part[i+1:], ':') >= 0 {
				return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "invalid augment path component %q", part)
			}
			prefix, local := part[:i], part[i+1:]
			if !validIdentifier(local) {
				return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "invalid augment path component %q", part)
			}
			mod, ok := t.ctx.prefixes[prefix]
			if !ok {
				return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "unknown prefix %q in augment path %q", prefix, t.path)
			}
			qnames = append(qnames, model.QName{Module: mod, Name: local})
			prefixed = append(prefixed, true)
		} else {
			if !validIdentifier(part) {
				return nil, nil, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor), "invalid augment path component %q", part)
			}
			qnames = append(qnames, model.QName{Module: t.ctx.name, Name: part})
			prefixed = append(prefixed, false)
		}
	}
	return qnames, prefixed, nil
}

// matchChildren finds the unique schema child matching q at level.
func matchChildren(level []*model.SchemaNode, q model.QName, prefixed bool) (*model.SchemaNode, int) {
	var exact []*model.SchemaNode
	for _, ch := range level {
		if ch.QName == q {
			exact = append(exact, ch)
		}
	}
	if len(exact) > 0 {
		return exact[0], len(exact)
	}
	if prefixed {
		return nil, 0
	}
	var byName []*model.SchemaNode
	for _, ch := range level {
		if ch.QName.Name == q.Name {
			byName = append(byName, ch)
		}
	}
	if len(byName) > 0 {
		return byName[0], len(byName)
	}
	return nil, 0
}

func (c *compiler) resolveAugmentTarget(t *augmentTask) (*model.SchemaNode, bool, *Error) {
	qnames, prefixed, err := c.resolveAugPathQNames(t)
	if err != nil {
		return nil, false, err
	}
	abs := strings.HasPrefix(strings.TrimSpace(t.path), "/")
	if abs {
		var cur *model.SchemaNode
		for i, q := range qnames {
			if i == 0 {
				cur = c.schema.DataIndex[q]
				if cur == nil {
					cur = c.schema.RPCIndex[q]
				}
				if cur == nil {
					cur = c.schema.NotificationIndex[q]
				}
				if cur == nil && prefixed[i] {
					// Try local-name match at top level if unprefixed semantics
					// are not applicable; absolute paths should be exact.
					return nil, false, nil
				}
				if cur == nil {
					return nil, false, nil
				}
				continue
			}
			next, n := matchChildren(cur.Children, q, prefixed[i])
			if n > 1 {
				return nil, false, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(cur),
					"augment path %q is ambiguous at %s", t.path, q)
			}
			if next == nil {
				return nil, false, nil
			}
			cur = next
		}
		return cur, true, nil
	}
	if t.anchor == nil {
		return nil, false, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, "", "relative augment path %q has no anchor", t.path)
	}
	level := t.anchor.Children
	var cur *model.SchemaNode
	for i, q := range qnames {
		next, n := matchChildren(level, q, prefixed[i])
		if n > 1 {
			return nil, false, c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, schemaPath(t.anchor),
				"augment path %q is ambiguous at %s", t.path, q)
		}
		if next == nil {
			return nil, false, nil
		}
		cur = next
		level = cur.Children
	}
	return cur, true, nil
}

func (c *compiler) applyAugment(t *augmentTask, target *model.SchemaNode) *Error {
	path := schemaPath(target)
	startChildren := len(target.Children)
	switch target.Kind {
	case model.SchemaChoice:
		if err := c.compileChoiceChildren(target, t.scope, t.stmt.Children, nil, path); err != nil {
			return err
		}
	case model.SchemaCase:
		if err := c.compileBody(target, t.scope, t.stmt.Children, bodyCase); err != nil {
			return err
		}
	case model.SchemaContainer, model.SchemaList:
		if err := c.compileBody(target, t.scope, t.stmt.Children, bodyContainer); err != nil {
			return err
		}
	case model.SchemaInput, model.SchemaOutput:
		if err := c.compileBody(target, t.scope, t.stmt.Children, bodyIO); err != nil {
			return err
		}
	case model.SchemaNotification:
		if err := c.compileBody(target, t.scope, t.stmt.Children, bodyNotification); err != nil {
			return err
		}
	default:
		return c.errAt(t.ctx, t.stmt.Line, t.stmt.Col, path,
			"augment target %s is a %s, which cannot be augmented", target.QName, target.Kind)
	}
	added := target.Children[startChildren:]
	// when on augment applies to all added nodes.
	when := ""
	for _, w := range t.stmt.children("when") {
		if !w.HasArg {
			return c.errAt(t.ctx, w.Line, w.Col, path, "when requires an expression argument")
		}
		when = combineWhen(when, w.Arg)
	}
	if when != "" {
		for _, n := range added {
			n.When = combineWhen(n.When, when)
		}
	}
	return nil
}

func (c *compiler) buildIndexes() *Error {
	for _, n := range c.schema.Data {
		if err := c.indexNode(n); err != nil {
			return err
		}
	}
	for _, n := range c.schema.RPCs {
		if err := c.indexNode(n); err != nil {
			return err
		}
	}
	for _, n := range c.schema.Notifications {
		if err := c.indexNode(n); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) flattenChildren(children []*model.SchemaNode, idx map[model.QName]*model.SchemaNode, owner *model.SchemaNode) *Error {
	for _, ch := range children {
		switch ch.Kind {
		case model.SchemaChoice, model.SchemaCase:
			if err := c.flattenChildren(ch.Children, idx, owner); err != nil {
				return err
			}
		default:
			if prev := idx[ch.QName]; prev != nil {
				st := c.nodeStmt[ch]
				if st == nil {
					st = c.nodeStmt[prev]
				}
				if st == nil {
					st = &Stmt{}
				}
				return stmtErr(st, childPath(owner, ch.QName),
					"duplicate node %s in %s (ambiguous through choice/case)", ch.QName, owner.QName)
			}
			idx[ch.QName] = ch
		}
	}
	return nil
}

func (c *compiler) indexNode(n *model.SchemaNode) *Error {
	switch n.Kind {
	case model.SchemaChoice:
		for _, cs := range n.Children {
			if err := c.indexNode(cs); err != nil {
				return err
			}
		}
		return nil
	case model.SchemaCase:
		for _, ch := range n.Children {
			if err := c.indexNode(ch); err != nil {
				return err
			}
		}
		idx := map[model.QName]*model.SchemaNode{}
		if err := c.flattenChildren(n.Children, idx, n); err != nil {
			return err
		}
		n.ChildIndex = idx
		return nil
	case model.SchemaRPC, model.SchemaAction:
		for _, ch := range n.Children {
			if err := c.indexNode(ch); err != nil {
				return err
			}
		}
		if in := n.Input(); in != nil {
			n.ChildIndex = in.ChildIndex
		} else {
			n.ChildIndex = nil
		}
		return nil
	default:
		for _, ch := range n.Children {
			if err := c.indexNode(ch); err != nil {
				return err
			}
		}
		for _, a := range n.Actions {
			if err := c.indexNode(a); err != nil {
				return err
			}
		}
		for _, nf := range n.Notifications {
			if err := c.indexNode(nf); err != nil {
				return err
			}
		}
		switch n.Kind {
		case model.SchemaContainer, model.SchemaList, model.SchemaInput,
			model.SchemaOutput, model.SchemaNotification:
			idx := map[model.QName]*model.SchemaNode{}
			if err := c.flattenChildren(n.Children, idx, n); err != nil {
				return err
			}
			n.ChildIndex = idx
		}
		return nil
	}
}

func (c *compiler) childByQName(cur *model.SchemaNode, q model.QName) *model.SchemaNode {
	if cur == nil {
		return nil
	}
	if ch := cur.Child(q); ch != nil {
		return ch
	}
	// Fallback for nodes without a populated ChildIndex (choice/case names).
	for _, ch := range cur.Children {
		if ch.QName == q {
			return ch
		}
	}
	return nil
}

func (c *compiler) leafRefErr(task *leafRefTask, format string, args ...any) *Error {
	meta := task.meta
	e := &Error{Line: meta.line, Col: meta.col, Path: schemaPath(task.node), Msg: fmt.Sprintf(format, args...)}
	if meta.ctx != nil {
		e.Origin = meta.ctx.origin
		e.Module = meta.ctx.name
	}
	return e
}

func (c *compiler) resolvePathTarget(task *leafRefTask, p *value.LeafRefPath) (*model.SchemaNode, *Error) {
	var cur *model.SchemaNode
	if p.Absolute {
		for i, step := range p.Steps {
			if step.Parent {
				return nil, c.leafRefErr(task, "leafref path %q: invalid leading '..'", task.meta.normPath)
			}
			if i == 0 {
				cur = c.schema.DataIndex[step.QName]
				if cur == nil {
					if c.schema.ModuleIndex[step.QName.Module] == nil {
						return nil, c.leafRefErr(task, "leafref path %q: unknown module %q", task.meta.normPath, step.QName.Module)
					}
					return nil, c.leafRefErr(task, "leafref path %q: node %s not found", task.meta.normPath, step.QName)
				}
				continue
			}
			next := c.childByQName(cur, step.QName)
			if next == nil {
				return nil, c.leafRefErr(task, "leafref path %q: node %s not found under %s", task.meta.normPath, step.QName, cur.QName)
			}
			cur = next
		}
	} else {
		cur = task.node
		for _, step := range p.Steps {
			if step.Parent {
				cur = logicalParent(cur)
				if cur == nil {
					return nil, c.leafRefErr(task, "leafref path %q escapes the schema root", task.meta.normPath)
				}
				continue
			}
			if cur == nil || (cur.Kind != model.SchemaContainer && cur.Kind != model.SchemaList &&
				cur.Kind != model.SchemaInput && cur.Kind != model.SchemaOutput &&
				cur.Kind != model.SchemaNotification && cur.Kind != model.SchemaCase &&
				cur.Kind != model.SchemaChoice && cur.Kind != model.SchemaRPC && cur.Kind != model.SchemaAction) {
				return nil, c.leafRefErr(task, "leafref path %q: %s has no child %s", task.meta.normPath, cur.QName, step.QName)
			}
			next := c.childByQName(cur, step.QName)
			if next == nil {
				return nil, c.leafRefErr(task, "leafref path %q: node %s not found under %s", task.meta.normPath, step.QName, cur.QName)
			}
			cur = next
		}
	}
	if cur == nil {
		return nil, c.leafRefErr(task, "leafref path %q did not resolve", task.meta.normPath)
	}
	return cur, nil
}

func (c *compiler) validateLeafRefStepPreds(task *leafRefTask, list *model.SchemaNode, preds []value.LeafRefPred) *Error {
	if len(preds) == 0 {
		return nil
	}
	if list.Kind != model.SchemaList {
		return c.leafRefErr(task, "leafref path %q: predicates are only allowed on list steps, not %s (%s)",
			task.meta.normPath, list.QName, list.Kind)
	}
	keySet := map[model.QName]bool{}
	for _, k := range list.Keys {
		keySet[k] = true
	}
	for _, pred := range preds {
		if !keySet[pred.Key] {
			return c.leafRefErr(task, "leafref path %q: predicate key %s is not a key of list %s",
				task.meta.normPath, pred.Key, list.QName)
		}
		keyLeaf := c.childByQName(list, pred.Key)
		if keyLeaf == nil {
			return c.leafRefErr(task, "leafref path %q: key leaf %s not found in list %s",
				task.meta.normPath, pred.Key, list.QName)
		}
		if pred.HasLiteral {
			if _, perr := value.Parse(c.schema, keyLeaf.Type, pred.Literal); perr != nil {
				return c.leafRefErr(task, "leafref path %q: literal %q is invalid for key %s: %s",
					task.meta.normPath, pred.Literal, pred.Key, perr.Message)
			}
			continue
		}
		cur := task.node
		for _, es := range pred.Current {
			if es.Parent {
				cur = logicalParent(cur)
				if cur == nil {
					return c.leafRefErr(task, "leafref path %q: current() expression escapes the schema root", task.meta.normPath)
				}
				continue
			}
			next := c.childByQName(cur, es.QName)
			if next == nil {
				return c.leafRefErr(task, "leafref path %q: current() node %s not found under %s",
					task.meta.normPath, es.QName, cur.QName)
			}
			cur = next
		}
		if cur.Kind != model.SchemaLeaf && cur.Kind != model.SchemaLeafList {
			return c.leafRefErr(task, "leafref path %q: current() expression must resolve to a leaf or leaf-list, got %s",
				task.meta.normPath, cur.QName)
		}
	}
	return nil
}

func (c *compiler) validateLeafRefPredPath(task *leafRefTask, p *value.LeafRefPath) *Error {
	var cur *model.SchemaNode
	if p.Absolute {
		for i, step := range p.Steps {
			if i == 0 {
				cur = c.schema.DataIndex[step.QName]
			} else {
				cur = c.childByQName(cur, step.QName)
			}
			if cur == nil {
				break
			}
			if err := c.validateLeafRefStepPreds(task, cur, step.Preds); err != nil {
				return err
			}
		}
		return nil
	}
	cur = task.node
	for _, step := range p.Steps {
		if step.Parent {
			cur = logicalParent(cur)
			if cur == nil {
				break
			}
			continue
		}
		cur = c.childByQName(cur, step.QName)
		if cur == nil {
			break
		}
		if err := c.validateLeafRefStepPreds(task, cur, step.Preds); err != nil {
			return err
		}
	}
	return nil
}

func (c *compiler) resolveLeafRefs() *Error {
	asts := make([]*value.LeafRefPath, len(c.leafRefs))
	// Pass 1: resolve every leafref target so predicate validation (which may
	// parse key values whose type is itself a leafref) sees resolved types.
	for i, task := range c.leafRefs {
		p, perr := value.ParseLeafRefPath(task.meta.normPath)
		if perr != nil {
			return c.leafRefErr(task, "leafref path %q: %s", task.meta.normPath, perr.Message)
		}
		asts[i] = p
		target, rerr := c.resolvePathTarget(task, p)
		if rerr != nil {
			return rerr
		}
		if target.Kind != model.SchemaLeaf && target.Kind != model.SchemaLeafList {
			return c.leafRefErr(task, "leafref path %q: target %s is a %s, not a leaf or leaf-list",
				task.meta.normPath, target.QName, target.Kind)
		}
		task.typ.LeafRefTarget = target
	}
	// Pass 2: validate predicates (list keys, literal values, current() shape).
	for i, task := range c.leafRefs {
		if err := c.validateLeafRefPredPath(task, asts[i]); err != nil {
			return err
		}
	}
	// Detect cycles through leafref targets and unions.
	done := map[*model.Type]bool{}
	visiting := map[*model.Type]bool{}
	var visit func(t *model.Type) bool
	visit = func(t *model.Type) bool {
		if t == nil || done[t] {
			return false
		}
		if visiting[t] {
			return true
		}
		visiting[t] = true
		cycle := false
		switch t.Kind {
		case model.TypeLeafRef:
			if t.LeafRefTarget != nil && t.LeafRefTarget.Type != nil {
				cycle = visit(t.LeafRefTarget.Type)
			}
		case model.TypeUnion:
			for _, m := range t.Union {
				if visit(m) {
					cycle = true
					break
				}
			}
		}
		visiting[t] = false
		done[t] = true
		return cycle
	}
	for _, task := range c.leafRefs {
		if visit(task.typ) {
			return c.leafRefErr(task, "leafref path %q creates a type cycle", task.meta.normPath)
		}
	}
	return nil
}

type nodePath struct {
	node *model.SchemaNode
	path string
}

func sortNodesByPath(nodes map[*model.SchemaNode]*defaultTask) []nodePath {
	out := make([]nodePath, 0, len(nodes))
	for node := range nodes {
		out = append(out, nodePath{node: node, path: schemaPath(node)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func sortNodesByPathTasks(nodes map[*model.SchemaNode][]*defaultTask) []nodePath {
	out := make([]nodePath, 0, len(nodes))
	for node := range nodes {
		out = append(out, nodePath{node: node, path: schemaPath(node)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func (c *compiler) normalizeDefaults() *Error {
	singleNodes := sortNodesByPath(c.singleDefault)
	for _, np := range singleNodes {
		node := np.node
		task := c.singleDefault[node]
		if node.Mandatory {
			if task.explicit {
				return &Error{Origin: task.origin, Module: task.moduleName, Line: task.line, Col: task.col,
					Path: schemaPath(node), Msg: fmt.Sprintf("mandatory leaf cannot have a default value")}
			}
			continue // inherited typedef default is ignored for mandatory leaves
		}
		canon, err := value.ParseDefault(c.schema, node.Type, task.moduleName, task.prefixes, task.lexical)
		if err != nil {
			return &Error{Origin: task.origin, Module: task.moduleName, Line: task.line, Col: task.col,
				Path: schemaPath(node), Msg: fmt.Sprintf("invalid default value %q: %s", task.lexical, err.Message), Cause: err}
		}
		node.Default = canon
		node.HasDefault = true
	}
	listNodes := sortNodesByPathTasks(c.listDefaults)
	for _, np := range listNodes {
		node := np.node
		tasks := c.listDefaults[node]
		if len(tasks) == 0 {
			continue
		}
		if node.MinElements > 0 {
			for _, t := range tasks {
				if t.explicit {
					return &Error{Origin: t.origin, Module: t.moduleName, Line: t.line, Col: t.col,
						Path: schemaPath(node), Msg: "leaf-list default cannot be combined with min-elements > 0"}
				}
			}
			continue
		}
		seen := map[string]bool{}
		var vals []string
		for _, t := range tasks {
			canon, err := value.ParseDefault(c.schema, node.Type, t.moduleName, t.prefixes, t.lexical)
			if err != nil {
				return &Error{Origin: t.origin, Module: t.moduleName, Line: t.line, Col: t.col,
					Path: schemaPath(node), Msg: fmt.Sprintf("invalid default value %q: %s", t.lexical, err.Message), Cause: err}
			}
			if seen[canon] {
				return &Error{Origin: t.origin, Module: t.moduleName, Line: t.line, Col: t.col,
					Path: schemaPath(node), Msg: fmt.Sprintf("duplicate leaf-list default value %q", canon)}
			}
			seen[canon] = true
			vals = append(vals, canon)
		}
		node.Defaults = vals
	}
	return nil
}

func (c *compiler) walkAll(fn func(*model.SchemaNode) *Error) *Error {
	var walk func(n *model.SchemaNode) *Error
	walk = func(n *model.SchemaNode) *Error {
		if n == nil {
			return nil
		}
		if err := fn(n); err != nil {
			return err
		}
		for _, ch := range n.Children {
			if err := walk(ch); err != nil {
				return err
			}
		}
		for _, a := range n.Actions {
			if err := walk(a); err != nil {
				return err
			}
		}
		for _, nf := range n.Notifications {
			if err := walk(nf); err != nil {
				return err
			}
		}
		return nil
	}
	for _, n := range c.schema.Data {
		if err := walk(n); err != nil {
			return err
		}
	}
	for _, n := range c.schema.RPCs {
		if err := walk(n); err != nil {
			return err
		}
	}
	for _, n := range c.schema.Notifications {
		if err := walk(n); err != nil {
			return err
		}
	}
	return nil
}

var emptyStmt Stmt

func (c *compiler) validateSemantics() *Error {
	return c.walkAll(func(n *model.SchemaNode) *Error {
		st := c.nodeStmt[n]
		if st == nil {
			st = &emptyStmt
		}
		switch n.Kind {
		case model.SchemaLeaf:
			if n.Mandatory && n.HasDefault {
				return stmtErr(st, schemaPath(n), "mandatory leaf cannot have a default value")
			}
		case model.SchemaLeafList:
			if n.MinElements > 0 && len(n.Defaults) > 0 {
				return stmtErr(st, schemaPath(n), "leaf-list default cannot be combined with min-elements > 0")
			}
			if n.MaxElements > 0 && n.MinElements > n.MaxElements {
				return stmtErr(st, schemaPath(n), "min-elements %d exceeds max-elements %d", n.MinElements, n.MaxElements)
			}
		case model.SchemaList:
			if n.MaxElements > 0 && n.MinElements > n.MaxElements {
				return stmtErr(st, schemaPath(n), "min-elements %d exceeds max-elements %d", n.MinElements, n.MaxElements)
			}
			if n.Config && len(n.Keys) == 0 {
				return stmtErr(st, schemaPath(n), "list %s is config true and requires a key statement", n.QName)
			}
			direct := map[model.QName]*model.SchemaNode{}
			for _, ch := range directDataChildren(n) {
				direct[ch.QName] = ch
			}
			for _, k := range n.Keys {
				kl := direct[k]
				if kl == nil {
					return stmtErr(st, schemaPath(n), "key leaf %s not found in list %s", k, n.QName)
				}
				if kl.Kind != model.SchemaLeaf {
					return stmtErr(st, schemaPath(n), "key %s refers to a %s, not a leaf", k, kl.Kind)
				}
				if n.Config && !kl.Config {
					return stmtErr(st, schemaPath(n), "key leaf %s must be config true", k)
				}
			}
			for _, tuple := range n.Unique {
				for _, u := range tuple {
					ul := direct[u]
					if ul == nil {
						// MVP unique tuples reference direct leaf children.
						if f := n.Child(u); f == nil || f.Kind != model.SchemaLeaf {
							return stmtErr(st, schemaPath(n), "unique leaf %s not found in list %s", u, n.QName)
						}
					} else if ul.Kind != model.SchemaLeaf {
						return stmtErr(st, schemaPath(n), "unique %s refers to a %s, not a leaf", u, ul.Kind)
					}
				}
			}
		case model.SchemaChoice:
			if n.Mandatory && n.DefaultCase != "" {
				return stmtErr(st, schemaPath(n), "mandatory choice cannot have a default case")
			}
			if n.DefaultCase != "" {
				found := false
				for _, cs := range n.Children {
					if cs.QName.Name == n.DefaultCase {
						found = true
						break
					}
				}
				if !found {
					return stmtErr(st, schemaPath(n), "default case %q not found in choice %s", n.DefaultCase, n.QName)
				}
			}
		}
		return nil
	})
}

func (c *compiler) computeModuleSetID() {
	var b strings.Builder
	for _, m := range c.schema.Modules {
		b.WriteString("lighty-go/v1 ")
		b.WriteString(m.Name)
		b.WriteByte('@')
		b.WriteString(m.Revision)
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(b.String()))
	c.schema.ModuleSetID = hex.EncodeToString(sum[:])
}
