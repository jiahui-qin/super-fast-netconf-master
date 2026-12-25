package netconf

import (
	"fmt"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

type actionStep struct {
	q    model.QName
	def  *model.SchemaNode
	keys []model.KeyValue
}

// handleAction implements the RFC 7950 §7.15 NETCONF action invocation form:
//
//	<action xmlns="urn:ietf:params:xml:ns:yang:1">
//	  <container-or-list xmlns="...">
//	    [key leaves]
//	    ...
//	    <action-name/>            (input parameters as child elements)
//	  </container-or-list>
//	</action>
//
// A <data> wrapper around the path (as used by some clients) is also accepted.
func (s *session) handleAction(op *xmlNode) ([]*model.Error, bool) {
	if len(op.Attrs) > 0 {
		return []*model.Error{errApp(model.TagUnknownAttribute, "attributes are not allowed on <action>")}, false
	}
	pathRoots := op.Children
	if len(op.Children) == 1 && op.Children[0].Local == "data" && op.HasNonWSText == false {
		pathRoots = op.Children[0].Children
	}
	if len(pathRoots) != 1 {
		return []*model.Error{errApp(model.TagBadElement, "<action> must contain exactly one data path leading to an action")}, false
	}
	target, actionQ, actionDef, actionElem, e := s.resolveActionPath(pathRoots[0])
	if e != nil {
		return []*model.Error{e}, false
	}
	if s.svc.RPC == nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, fmt.Sprintf("action %s is not supported", actionQ))}, false
	}
	if s.actionTargetMissing(target) {
		return []*model.Error{errApp(model.TagDataMissing, fmt.Sprintf("action target %s does not exist", target))}, false
	}
	input, err := s.svc.Codec.DecodeNode(standaloneXML(actionElem), model.EncodingXML, actionDef, api.DecodeOptions{})
	if err != nil {
		return toModelErrors(err), false
	}
	outNode, err := s.svc.RPC.InvokeAction(s.ctx, target, actionQ, input)
	if err != nil {
		return toModelErrors(err), false
	}
	if outNode == nil {
		s.out.appendString("<ok/>")
		return nil, false
	}
	s.out.appendString(`<action xmlns="` + xmlnsYangAction + `">`)
	for _, st := range target {
		ns := s.srv.moduleToNS[st.QName.Module]
		s.out.appendByte('<')
		s.out.appendString(st.QName.Name)
		if ns != "" {
			s.out.appendString(` xmlns="`)
			s.out.appendEscapedAttr(ns)
			s.out.appendByte('"')
		}
		s.out.appendByte('>')
		for _, kv := range st.Keys {
			kns := s.srv.moduleToNS[kv.QName.Module]
			s.out.appendByte('<')
			s.out.appendString(kv.QName.Name)
			if kns != "" {
				s.out.appendString(` xmlns="`)
				s.out.appendEscapedAttr(kns)
				s.out.appendByte('"')
			}
			s.out.appendByte('>')
			s.out.appendEscapedText(kv.Value.Str)
			s.out.appendString("</")
			s.out.appendString(kv.QName.Name)
			s.out.appendByte('>')
		}
	}
	ans := s.srv.moduleToNS[actionQ.Module]
	s.out.appendByte('<')
	s.out.appendString(actionQ.Name)
	if ans != "" {
		s.out.appendString(` xmlns="`)
		s.out.appendEscapedAttr(ans)
		s.out.appendByte('"')
	}
	s.out.appendByte('>')
	b, err := s.svc.Codec.AppendNode(s.out.b, outNode, model.EncodingXML, api.EncodeOptions{NoWrapper: true})
	if err != nil {
		return toModelErrors(err), false
	}
	s.out.b = b
	s.out.appendString("</")
	s.out.appendString(actionQ.Name)
	s.out.appendByte('>')
	for i := len(target) - 1; i >= 0; i-- {
		s.out.appendString("</")
		s.out.appendString(target[i].QName.Name)
		s.out.appendByte('>')
	}
	s.out.appendString("</action>")
	return nil, false
}

func (s *session) resolveActionPath(root *xmlNode) (model.Path, model.QName, *model.SchemaNode, *xmlNode, *model.Error) {
	var steps []actionStep
	parentDef := (*model.SchemaNode)(nil)
	cur := root
	for {
		if cur == nil {
			return nil, model.QName{}, nil, nil, errApp(model.TagBadElement, "incomplete action path")
		}
		module, ok := s.srv.nsToModule[cur.Space]
		if !ok {
			return nil, model.QName{}, nil, nil, errApp(model.TagUnknownNamespace, fmt.Sprintf("unknown namespace %q in action path", cur.Space))
		}
		q := model.QName{Module: module, Name: cur.Local}
		var def *model.SchemaNode
		if parentDef != nil {
			if act := parentDef.Action(q); act != nil {
				path := make(model.Path, len(steps))
				for i, st := range steps {
					path[i] = model.PathStep{QName: st.q, Keys: st.keys}
				}
				return path, q, act, cur, nil
			}
			def = parentDef.Child(q)
			if def == nil {
				return nil, model.QName{}, nil, nil, errApp(model.TagUnknownElement, fmt.Sprintf("unknown element %s in action path", q))
			}
		} else {
			def = s.svc.Schema.RootData(q)
			if def == nil {
				return nil, model.QName{}, nil, nil, errApp(model.TagUnknownElement, fmt.Sprintf("unknown element %s in action path", q))
			}
		}
		step := actionStep{q: def.QName, def: def}
		if step.q.IsZero() {
			step.q = q
		}
		if def.Kind == model.SchemaList {
			keys, e := s.parseActionListKeys(def, cur)
			if e != nil {
				return nil, model.QName{}, nil, nil, e
			}
			step.keys = keys
		}
		steps = append(steps, step)

		// Find the single continuation child: an action or a nested container/list.
		// Key leaves already consumed above are skipped; any other child is invalid.
		var next *xmlNode
		keySet := make(map[model.QName]bool, len(def.Keys))
		for _, kq := range def.Keys {
			keySet[kq] = true
		}
		for _, dc := range cur.Children {
			dm, ok := s.srv.nsToModule[dc.Space]
			if !ok {
				return nil, model.QName{}, nil, nil, errApp(model.TagUnknownNamespace, fmt.Sprintf("unknown namespace %q in action path", dc.Space))
			}
			dq := model.QName{Module: dm, Name: dc.Local}
			if keySet[dq] && len(steps) > 0 && def.Kind == model.SchemaList {
				continue
			}
			if def.Action(dq) != nil {
				if next != nil {
					return nil, model.QName{}, nil, nil, errApp(model.TagBadElement, "ambiguous action path")
				}
				next = dc
				continue
			}
			childDef := def.Child(dq)
			if childDef == nil {
				return nil, model.QName{}, nil, nil, errApp(model.TagUnknownElement, fmt.Sprintf("unknown element %s in action path", dq))
			}
			switch childDef.Kind {
			case model.SchemaContainer, model.SchemaList:
				if next != nil {
					return nil, model.QName{}, nil, nil, errApp(model.TagBadElement, "ambiguous action path")
				}
				next = dc
			default:
				return nil, model.QName{}, nil, nil, errApp(model.TagBadElement, fmt.Sprintf("unexpected leaf %s in action path; only keys may appear", dq))
			}
		}
		if next == nil {
			return nil, model.QName{}, nil, nil, errApp(model.TagMissingElement, "action path does not end at an action")
		}
		parentDef = def
		cur = next
	}
}

// actionTargetMissing reports whether the action's target data node is known
// to be absent from both the running snapshot and synthesized state. If no
// snapshot is available (datastore error), it returns false so the registered
// handler remains authoritative.
func (s *session) actionTargetMissing(target model.Path) bool {
	known := false
	if tree, err := s.svc.Store.Snapshot(model.Running); err == nil && tree != nil {
		known = true
		if tree.Lookup(target) != nil {
			return false
		}
	}
	if s.svc.State != nil {
		if st := s.svc.State.State(); st != nil && st.Root != nil {
			known = true
			if st.Lookup(target) != nil {
				return false
			}
		}
	}
	return known
}

func (s *session) parseActionListKeys(listDef *model.SchemaNode, entryElem *xmlNode) ([]model.KeyValue, *model.Error) {
	keys := make([]model.KeyValue, 0, len(listDef.Keys))
	for _, kq := range listDef.Keys {
		keyDef := listDef.Child(kq)
		if keyDef == nil || keyDef.Type == nil {
			return nil, errApp(model.TagOperationFailed, fmt.Sprintf("list %s has unresolved key %s", listDef.QName, kq))
		}
		var elem *xmlNode
		for _, dc := range entryElem.Children {
			dm, ok := s.srv.nsToModule[dc.Space]
			if ok && dm == keyDef.QName.Module && dc.Local == keyDef.QName.Name {
				elem = dc
				break
			}
		}
		if elem == nil {
			return nil, errApp(model.TagMissingElement, fmt.Sprintf("list %s entry is missing key %s in action path", listDef.QName, kq))
		}
		if len(elem.Children) > 0 {
			return nil, errApp(model.TagBadElement, fmt.Sprintf("list key %s must not contain child elements", kq))
		}
		v, verr := value.Parse(s.svc.Schema, keyDef.Type, elem.Text)
		if verr != nil {
			return nil, verr
		}
		keys = append(keys, model.KeyValue{QName: keyDef.QName, Value: v})
	}
	return keys, nil
}
