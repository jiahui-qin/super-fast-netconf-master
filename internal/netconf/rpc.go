package netconf

import (
	"fmt"
	"strconv"
	"strings"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func protoChild(n *xmlNode, local string) *xmlNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Local == local && isProtoSpace(c.Space) {
			return c
		}
	}
	return nil
}

func checkNoAttrs(n *xmlNode) *model.Error {
	for _, a := range n.Attrs {
		if a.Space == xmlnsXML {
			continue
		}
		return errApp(model.TagUnknownAttribute, "unexpected attribute "+a.Local)
	}
	return nil
}

func checkChildren(n *xmlNode, allowed ...string) *model.Error {
	for _, c := range n.Children {
		ok := false
		for _, a := range allowed {
			if c.Local == a && isProtoSpace(c.Space) {
				ok = true
				break
			}
		}
		if !ok {
			return errApp(model.TagUnknownElement, "unexpected element <"+c.Local+"> in <"+n.Local+">")
		}
	}
	if n.HasNonWSText {
		return errApp(model.TagBadElement, "unexpected text in <"+n.Local+">")
	}
	return nil
}

func parseDatastoreWrapper(op *xmlNode, wrapper string) (model.Datastore, *xmlNode, *model.Error) {
	w := protoChild(op, wrapper)
	if w == nil {
		return "", nil, errProtocol(model.TagMissingElement, "missing <"+wrapper+">")
	}
	if w.HasNonWSText || len(w.Children) != 1 {
		return "", nil, errProtocol(model.TagBadElement, "<"+wrapper+"> must contain exactly one datastore element")
	}
	t := w.Children[0]
	if t.Local == "url" {
		return "", nil, errProtocol(model.TagOperationNotSupported, "url datastore addressing is not supported")
	}
	if t.HasNonWSText || len(t.Children) > 0 {
		return "", nil, errProtocol(model.TagBadElement, "datastore element <"+t.Local+"> must be empty")
	}
	if !isProtoSpace(t.Space) {
		return "", nil, errProtocol(model.TagBadElement, "invalid datastore element namespace")
	}
	ds := model.Datastore(t.Local)
	if !ds.Valid() {
		return "", nil, errProtocol(model.TagInvalidValue, "unknown datastore "+t.Local)
	}
	return ds, t, nil
}

func parseControlText(n *xmlNode, name string) (string, *model.Error) {
	if len(n.Children) > 0 {
		return "", errApp(model.TagBadElement, "<"+name+"> must not contain child elements")
	}
	return trimSpaceString(n.Text), nil
}

func (s *session) dispatchOp(op *xmlNode) ([]*model.Error, bool) {
	switch {
	case op.Space == xmlnsYangAction && op.Local == "action":
		return s.handleAction(op)
	case op.Space == xmlnsNotification && op.Local == "create-subscription":
		return s.handleCreateSubscription(op)
	case op.Space == xmlnsMonitoring && op.Local == "get-schema":
		return s.handleGetSchema(op)
	case isProtoSpace(op.Space):
		return s.handleBuiltin(op)
	default:
		mod, ok := s.srv.nsToModule[op.Space]
		if !ok {
			if op.Local == "get-schema" {
				return s.handleGetSchema(op)
			}
			return []*model.Error{errApp(model.TagUnknownNamespace, fmt.Sprintf("unknown namespace %q", op.Space))}, false
		}
		if mod == "ietf-netconf-monitoring" && op.Local == "get-schema" {
			return s.handleGetSchema(op)
		}
		q := model.QName{Module: mod, Name: op.Local}
		if rpcDef := s.svc.Schema.RPC(q); rpcDef != nil {
			return s.handleYangRPC(op, q, rpcDef)
		}
		return []*model.Error{errProtocol(model.TagOperationNotSupported, fmt.Sprintf("operation %s is not supported", q))}, false
	}
}

func (s *session) handleBuiltin(op *xmlNode) ([]*model.Error, bool) {
	switch op.Local {
	case "get":
		return s.handleGet(op, false)
	case "get-config":
		return s.handleGet(op, true)
	case "edit-config":
		return s.handleEditConfig(op)
	case "copy-config":
		return s.handleCopyConfig(op)
	case "delete-config":
		return s.handleDeleteConfig(op)
	case "lock":
		return s.handleLockUnlock(op, true)
	case "unlock":
		return s.handleLockUnlock(op, false)
	case "validate":
		return s.handleValidate(op)
	case "commit":
		return s.handleCommit(op)
	case "discard-changes":
		return s.handleDiscardChanges(op)
	case "close-session":
		return s.handleCloseSession(op)
	case "kill-session":
		return s.handleKillSession(op)
	case "get-schema":
		return s.handleGetSchema(op)
	case "create-subscription":
		return s.handleCreateSubscription(op)
	case "cancel-commit", "get-data", "edit-data":
		return []*model.Error{errProtocol(model.TagOperationNotSupported, op.Local+" is not supported")}, false
	default:
		return []*model.Error{errProtocol(model.TagOperationNotSupported, fmt.Sprintf("operation %s is not supported", op.Local))}, false
	}
}

func (s *session) handleGet(op *xmlNode, configOnly bool) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if configOnly {
		if e := checkChildren(op, "source", "filter"); e != nil {
			return []*model.Error{e}, false
		}
	} else if e := checkChildren(op, "filter"); e != nil {
		return []*model.Error{e}, false
	}
	ds := model.Running
	if configOnly {
		sd, _, e := parseDatastoreWrapper(op, "source")
		if e != nil {
			return []*model.Error{e}, false
		}
		ds = sd
	}
	var filter *model.SubtreeFilter
	if f := protoChild(op, "filter"); f != nil {
		sf, e := parseFilterNode(f)
		if e != nil {
			return []*model.Error{e}, false
		}
		filter = sf
	}
	tree, err := s.svc.Store.Snapshot(ds)
	if err != nil {
		return toModelErrors(err), false
	}
	if !configOnly && s.svc.State != nil {
		if st := s.svc.State.State(); st != nil && st.Root != nil {
			tree = mergeTrees(tree, st)
		}
	}
	if filter != nil {
		tree = applySubtreeFilter(s.svc.Schema, s.srv.nsToModule, tree, filter)
	}
	if tree == nil || tree.Root == nil || len(tree.Root.Children) == 0 {
		s.out.appendString("<data/>")
		return nil, false
	}
	opts := api.EncodeOptions{Content: model.ContentAll, ScopePrefixes: true}
	if configOnly {
		opts.Content = model.ContentConfig
	}
	s.out.appendString("<data>")
	b, err := s.svc.Codec.AppendTree(s.out.b, tree, model.EncodingXML, opts)
	if err != nil {
		return toModelErrors(err), false
	}
	s.out.b = b
	s.out.appendString("</data>")
	return nil, false
}

func (s *session) handleEditConfig(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "target", "default-operation", "test-option", "error-option", "config", "url"); e != nil {
		return []*model.Error{e}, false
	}
	if protoChild(op, "url") != nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "edit-config url is not supported")}, false
	}
	target, _, e := parseDatastoreWrapper(op, "target")
	if e != nil {
		return []*model.Error{e}, false
	}
	defaultOp := DefaultMerge
	if n := protoChild(op, "default-operation"); n != nil {
		val, e := parseControlText(n, "default-operation")
		if e != nil {
			return []*model.Error{e}, false
		}
		switch val {
		case "merge":
			defaultOp = DefaultMerge
		case "replace":
			defaultOp = DefaultReplace
		case "none":
			defaultOp = DefaultNone
		default:
			return []*model.Error{errProtocol(model.TagInvalidValue, "invalid default-operation "+val)}, false
		}
	}
	testOnly := false
	if n := protoChild(op, "test-option"); n != nil {
		val, e := parseControlText(n, "test-option")
		if e != nil {
			return []*model.Error{e}, false
		}
		switch val {
		case "test-then-set":
		case "test-only":
			testOnly = true
		case "set":
			return []*model.Error{errProtocol(model.TagOperationNotSupported, "test-option=set is not supported")}, false
		default:
			return []*model.Error{errProtocol(model.TagInvalidValue, "invalid test-option "+val)}, false
		}
	}
	errorOption := "stop-on-error"
	if n := protoChild(op, "error-option"); n != nil {
		val, e := parseControlText(n, "error-option")
		if e != nil {
			return []*model.Error{e}, false
		}
		switch val {
		case "stop-on-error", "rollback-on-error", "continue-on-error":
			errorOption = val
		default:
			return []*model.Error{errProtocol(model.TagInvalidValue, "invalid error-option "+val)}, false
		}
	}
	cfgNode := protoChild(op, "config")
	if cfgNode == nil {
		return []*model.Error{errProtocol(model.TagMissingElement, "edit-config requires <config>")}, false
	}
	raw := standaloneXML(cfgNode)
	tree, err := s.svc.Codec.DecodeTree(raw, model.EncodingXML, api.DecodeOptions{Wrapper: true, EditAttrs: true})
	if err != nil {
		return toModelErrors(err), false
	}
	edits, err := EditsFromTree(s.svc.Schema, tree, defaultOp)
	if err != nil {
		return toModelErrors(err), false
	}
	opts := api.EditOptions{TestOnly: testOnly}
	if errorOption == "continue-on-error" {
		if len(edits) == 0 {
			if err := s.svc.Store.Edit(s.ctx, s.sid, target, nil, opts); err != nil {
				return toModelErrors(err), false
			}
		} else {
			var errs []*model.Error
			for _, ed := range edits {
				if err := s.svc.Store.Edit(s.ctx, s.sid, target, []model.Edit{ed}, opts); err != nil {
					errs = append(errs, normalizeError(err))
				}
			}
			if len(errs) > 0 {
				return errs, false
			}
		}
	} else {
		if err := s.svc.Store.Edit(s.ctx, s.sid, target, edits, opts); err != nil {
			return toModelErrors(err), false
		}
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleCopyConfig(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "target", "source", "url"); e != nil {
		return []*model.Error{e}, false
	}
	if protoChild(op, "url") != nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "copy-config url is not supported")}, false
	}
	target, _, e := parseDatastoreWrapper(op, "target")
	if e != nil {
		return []*model.Error{e}, false
	}
	src := protoChild(op, "source")
	if src == nil {
		return []*model.Error{errProtocol(model.TagMissingElement, "copy-config requires <source>")}, false
	}
	if src.HasNonWSText || len(src.Children) != 1 {
		return []*model.Error{errProtocol(model.TagBadElement, "<source> must contain exactly one source")}, false
	}
	sc := src.Children[0]
	switch {
	case sc.Local == "config" && isProtoSpace(sc.Space):
		tree, err := s.svc.Codec.DecodeTree(standaloneXML(sc), model.EncodingXML, api.DecodeOptions{Wrapper: true})
		if err != nil {
			return toModelErrors(err), false
		}
		if err := s.svc.Store.Replace(s.ctx, s.sid, target, tree); err != nil {
			return toModelErrors(err), false
		}
	case sc.Local == "url" && isProtoSpace(sc.Space):
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "copy-config url source is not supported")}, false
	case isProtoSpace(sc.Space) && model.Datastore(sc.Local).Valid():
		if sc.HasNonWSText || len(sc.Children) > 0 {
			return []*model.Error{errProtocol(model.TagBadElement, "datastore element must be empty")}, false
		}
		if err := s.svc.Store.CopyConfig(s.ctx, s.sid, model.Datastore(sc.Local), target); err != nil {
			return toModelErrors(err), false
		}
	default:
		return []*model.Error{errProtocol(model.TagInvalidValue, "invalid copy-config source")}, false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleDeleteConfig(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "target"); e != nil {
		return []*model.Error{e}, false
	}
	ds, _, e := parseDatastoreWrapper(op, "target")
	if e != nil {
		return []*model.Error{e}, false
	}
	if ds != model.Startup {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "delete-config only supports the startup datastore")}, false
	}
	if err := s.svc.Store.Clear(s.ctx, s.sid, ds); err != nil {
		return toModelErrors(err), false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleLockUnlock(op *xmlNode, lock bool) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "target"); e != nil {
		return []*model.Error{e}, false
	}
	ds, _, e := parseDatastoreWrapper(op, "target")
	if e != nil {
		return []*model.Error{e}, false
	}
	var err error
	if lock {
		err = s.svc.Store.Lock(s.sid, ds)
	} else {
		err = s.svc.Store.Unlock(s.sid, ds)
	}
	if err != nil {
		return toModelErrors(err), false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleValidate(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "source"); e != nil {
		return []*model.Error{e}, false
	}
	ds, _, e := parseDatastoreWrapper(op, "source")
	if e != nil {
		return []*model.Error{e}, false
	}
	if err := s.svc.Store.Validate(s.ctx, ds); err != nil {
		return toModelErrors(err), false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleCommit(op *xmlNode) ([]*model.Error, bool) {
	for _, a := range op.Attrs {
		if a.Space == xmlnsXML {
			continue
		}
		switch a.Local {
		case "confirmed", "confirm-timeout", "persist", "persist-id":
			return []*model.Error{errProtocol(model.TagOperationNotSupported, "confirmed-commit is not supported")}, false
		}
		return []*model.Error{errApp(model.TagUnknownAttribute, "unexpected attribute "+a.Local)}, false
	}
	if e := checkChildren(op); e != nil {
		return []*model.Error{e}, false
	}
	if err := s.svc.Store.Commit(s.ctx, s.sid); err != nil {
		return toModelErrors(err), false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleDiscardChanges(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op); e != nil {
		return []*model.Error{e}, false
	}
	if err := s.svc.Store.DiscardChanges(s.ctx, s.sid); err != nil {
		return toModelErrors(err), false
	}
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleCloseSession(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op); e != nil {
		return []*model.Error{e}, false
	}
	s.out.appendString("<ok/>")
	return nil, true
}

func parseSessionIDText(s string) (uint32, bool) {
	if s == "" || strings.HasPrefix(s, "0") || strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 0 {
		return 0, false
	}
	return uint32(n), true
}

func (s *session) handleKillSession(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "session-id"); e != nil {
		return []*model.Error{e}, false
	}
	n := protoChild(op, "session-id")
	if n == nil {
		return []*model.Error{errApp(model.TagMissingElement, "kill-session requires <session-id>")}, false
	}
	text, e := parseControlText(n, "session-id")
	if e != nil {
		return []*model.Error{e}, false
	}
	id, ok := parseSessionIDText(text)
	if !ok {
		return []*model.Error{errApp(model.TagInvalidValue, "invalid session-id "+text)}, false
	}
	if id == s.id {
		return []*model.Error{errApp(model.TagInvalidValue, "cannot kill the current session")}, false
	}
	target := s.srv.getSession(id)
	if target == nil {
		return []*model.Error{errApp(model.TagInvalidValue, fmt.Sprintf("session %d does not exist", id))}, false
	}
	target.close()
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) handleGetSchema(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "identifier", "version", "format"); e != nil {
		return []*model.Error{e}, false
	}
	idNode := protoChild(op, "identifier")
	if idNode == nil {
		return []*model.Error{errApp(model.TagMissingElement, "get-schema requires <identifier>")}, false
	}
	identifier, e := parseControlText(idNode, "identifier")
	if e != nil {
		return []*model.Error{e}, false
	}
	if identifier == "" {
		return []*model.Error{errApp(model.TagMissingElement, "get-schema identifier is empty")}, false
	}
	version := ""
	if vn := protoChild(op, "version"); vn != nil {
		v, e := parseControlText(vn, "version")
		if e != nil {
			return []*model.Error{e}, false
		}
		version = v
	}
	format := "yang"
	if fn := protoChild(op, "format"); fn != nil {
		f, e := parseControlText(fn, "format")
		if e != nil {
			return []*model.Error{e}, false
		}
		if f != "" {
			format = f
		}
	}
	switch format {
	case "yang":
	case "yin":
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "get-schema format=yin is not supported")}, false
	default:
		return []*model.Error{errApp(model.TagInvalidValue, "invalid get-schema format "+format)}, false
	}
	mod := s.svc.Schema.Module(identifier)
	if mod == nil {
		return []*model.Error{errApp(model.TagDataMissing, "unknown module "+identifier)}, false
	}
	if version != "" && version != mod.Revision {
		return []*model.Error{errApp(model.TagDataMissing, "unknown module revision "+identifier+"@"+version)}, false
	}
	if mod.Source == "" {
		return []*model.Error{errApp(model.TagDataMissing, "module "+identifier+" has no yang source")}, false
	}
	s.out.appendString(`<data xmlns="` + xmlnsMonitoring + `">`)
	s.out.appendEscapedText(mod.Source)
	s.out.appendString("</data>")
	return nil, false
}

func (s *session) handleYangRPC(op *xmlNode, q model.QName, rpcDef *model.SchemaNode) ([]*model.Error, bool) {
	if s.svc.RPC == nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, fmt.Sprintf("operation %s is not supported", q))}, false
	}
	input, err := s.svc.Codec.DecodeNode(standaloneXML(op), model.EncodingXML, rpcDef, api.DecodeOptions{})
	if err != nil {
		return toModelErrors(err), false
	}
	outNode, err := s.svc.RPC.InvokeRPC(s.ctx, q, input)
	if err != nil {
		return toModelErrors(err), false
	}
	if outNode == nil {
		s.out.appendString("<ok/>")
		return nil, false
	}
	b, err := s.svc.Codec.AppendNode(s.out.b, outNode, model.EncodingXML, api.EncodeOptions{NoWrapper: true})
	if err != nil {
		return toModelErrors(err), false
	}
	s.out.b = b
	return nil, false
}

// --- get: read-only merge of running config + StateProvider tree ---

func mergeTrees(a, b *model.Tree) *model.Tree {
	if a == nil || a.Root == nil {
		return b
	}
	if b == nil || b.Root == nil {
		return a
	}
	root := model.NewContainer(model.QName{})
	for q, c := range a.Root.Children {
		root.Children[q] = c
	}
	for q, sc := range b.Root.Children {
		if existing := root.Children[q]; existing == nil {
			root.Children[q] = sc
		} else {
			root.Children[q] = mergeNodeViews(existing, sc)
		}
	}
	return &model.Tree{Root: root}
}

func mergeNodeViews(a, b *model.Node) *model.Node {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	if a.QName != b.QName {
		return a
	}
	switch {
	case a.Kind == model.NodeContainer && b.Kind == model.NodeContainer,
		a.Kind == model.NodeListEntry && b.Kind == model.NodeListEntry:
		def := a.Def
		if def == nil {
			def = b.Def
		}
		children := make(map[model.QName]*model.Node, len(a.Children)+len(b.Children))
		for q, c := range a.Children {
			children[q] = c
		}
		for q, c := range b.Children {
			if existing := children[q]; existing == nil {
				children[q] = c
			} else {
				children[q] = mergeNodeViews(existing, c)
			}
		}
		return &model.Node{Kind: a.Kind, QName: a.QName, Def: def, Children: children}
	case a.Kind == model.NodeList && b.Kind == model.NodeList:
		def := a.Def
		if def == nil {
			def = b.Def
		}
		entries := make([]*model.Node, 0, len(a.Entries)+len(b.Entries))
		entries = append(entries, a.Entries...)
		for _, be := range b.Entries {
			idx := -1
			if def != nil {
				for i, ae := range entries {
					if listEntriesShareKey(def, ae, be) {
						idx = i
						break
					}
				}
			}
			if idx >= 0 {
				entries[idx] = mergeNodeViews(entries[idx], be)
			} else {
				entries = append(entries, be)
			}
		}
		return &model.Node{Kind: model.NodeList, QName: a.QName, Def: def, Entries: entries}
	case a.Kind == model.NodeLeafList && b.Kind == model.NodeLeafList:
		vals := append([]model.Value(nil), a.Values...)
		for _, v := range b.Values {
			found := false
			for _, av := range vals {
				if av == v {
					found = true
					break
				}
			}
			if !found {
				vals = append(vals, v)
			}
		}
		if len(vals) == len(a.Values) {
			return a
		}
		return &model.Node{Kind: model.NodeLeafList, QName: a.QName, Def: a.Def, Values: vals}
	default:
		// Config wins on scalar conflicts; mismatched kinds keep config.
		return a
	}
}

func listEntriesShareKey(def *model.SchemaNode, a, b *model.Node) bool {
	if def == nil || len(def.Keys) == 0 {
		return false
	}
	for _, kq := range def.Keys {
		ac := a.Child(kq)
		bc := b.Child(kq)
		if ac == nil || bc == nil || ac.Value != bc.Value {
			return false
		}
	}
	return true
}
