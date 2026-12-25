package restconf

import (
	"fmt"
	"net/http"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

const dataAllow = "GET, POST, PUT, PATCH, DELETE, OPTIONS"

func (s *Server) handleData(w http.ResponseWriter, r *http.Request, raw string) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Allow", dataAllow)
		writeBytes(w, "", http.StatusOK, nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleGet(w, r, raw)
	case http.MethodPost:
		s.handlePostData(w, r, raw)
	case http.MethodPut:
		s.handlePut(w, r, raw)
	case http.MethodPatch:
		s.handlePatch(w, r, raw)
	case http.MethodDelete:
		s.handleDelete(w, r, raw)
	default:
		w.Header().Set("Allow", dataAllow)
		s.writeError(w, bestEffortEncoding(r),
			errProtocol(model.TagOperationNotSupported, "HTTP method not allowed"),
			http.StatusMethodNotAllowed, "")
	}
}

// mergedRootEntry caches one config/state root merge.
type mergedRoot struct {
	cfg    *model.Node
	state  *model.Node
	merged *model.Node
}

// mergedRoot returns mergeRoots(cfg, state), reusing the last result when both
// immutable roots are unchanged (the common case for repeated GETs).
func (s *Server) mergedRoot(cfg, state *model.Node) *model.Node {
	if state == nil {
		return cfg
	}
	if e := s.merged.Load(); e != nil && e.cfg == cfg && e.state == state {
		return e.merged
	}
	m := mergeRoots(cfg, state)
	s.merged.Store(&mergedRoot{cfg: cfg, state: state, merged: m})
	return m
}

// stateRoot returns the synthesized state tree's virtual root or nil.
func (s *Server) stateRoot() *model.Node {
	if s.svc.State == nil {
		return nil
	}
	t := s.svc.State.State()
	if t == nil || t.Root == nil {
		return nil
	}
	return t.Root
}

// lookupTarget resolves pp in root and validates a leaf-list value predicate.
func lookupTarget(root *model.Node, pp *parsedPath) (*model.Node, bool) {
	if root == nil || pp == nil || pp.err != nil {
		return nil, false
	}
	if len(pp.path) == 0 {
		return root, true
	}
	n := (&model.Tree{Root: root}).Lookup(pp.path)
	if n == nil {
		return nil, false
	}
	last := pp.path[len(pp.path)-1]
	if last.Value != nil {
		if n.Kind != model.NodeLeafList || !leafListHasValue(n, *last.Value) {
			return nil, false
		}
	}
	return n, true
}

func leafListHasValue(n *model.Node, v model.Value) bool {
	if n == nil || n.Kind != model.NodeLeafList {
		return false
	}
	for _, x := range n.Values {
		if x == v {
			return true
		}
	}
	return false
}

// requireRunning returns the running snapshot root (empty root when nil).
func (s *Server) requireRunning() (*model.Node, *model.Error) {
	snap, err := s.svc.Store.Snapshot(model.Running)
	if err != nil {
		return nil, normalizeError(model.AsError(err))
	}
	if snap == nil || snap.Root == nil {
		return model.NewTree().Root, nil
	}
	return snap.Root, nil
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, raw string) {
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	params, perr := parseGetParams(r.URL.RawQuery)
	if perr != nil {
		s.writeError(w, enc, perr, 0, "")
		return
	}
	pp := s.parsePathCached(raw)
	if pp.err != nil {
		s.writeError(w, enc, pp.err, 0, "")
		return
	}
	var full *model.Node
	switch params.content {
	case model.ContentConfig:
		root, err := s.requireRunning()
		if err != nil {
			s.writeError(w, enc, err, 0, "")
			return
		}
		full = root
	case model.ContentNonConfig:
		full = s.stateRoot()
		if full == nil {
			full = model.NewTree().Root
		}
	case model.ContentAll:
		cfgRoot, err := s.requireRunning()
		if err != nil {
			s.writeError(w, enc, err, 0, "")
			return
		}
		full = s.mergedRoot(cfgRoot, s.stateRoot())
	}
	rootTarget := len(pp.path) == 0
	target, found := lookupTarget(full, pp)
	if !found {
		s.writeError(w, enc, errWithPath(errDataMissing("data resource not found"), pp.path), 0, "")
		return
	}

	var view *model.Node
	if params.filter != nil {
		sel := filterSelection(params.filter, s.svc.Schema, full, target)
		view, found = buildFilterView(target, sel)
		if !found {
			switch {
			case rootTarget:
				view = newContainerView(target, make(map[model.QName]*model.Node))
				found = true
			case target.Kind == model.NodeContainer || target.Kind == model.NodeListEntry:
				view = shellNode(target)
				found = true
			case target.Kind == model.NodeList:
				view = newListView(target, nil)
				found = true
			default:
				found = false
			}
		}
	} else {
		view = target
		found = true
	}
	if !found {
		s.writeError(w, enc, errWithPath(errDataMissing("data resource not found"), pp.path), 0, "")
		return
	}

	view, ok = projectContent(view, params.content)
	if !ok {
		s.writeError(w, enc, errWithPath(errDataMissing("data resource not found"), pp.path), 0, "")
		return
	}
	if params.fields != nil {
		view = projectFields(s.svc.Schema, view, params.fields)
	}
	if params.depth > 0 {
		view = projectDepth(view, params.depth)
	}

	singleLeafListValue := false
	if !rootTarget {
		last := pp.path[len(pp.path)-1]
		if last.Value != nil {
			v := *last.Value
			view = &model.Node{
				Kind:   model.NodeLeafList,
				QName:  target.QName,
				Def:    target.Def,
				Values: []model.Value{v},
			}
			singleLeafListValue = true
		}
	}
	_ = singleLeafListValue

	opts := api.EncodeOptions{Content: model.ContentAll, WithDefaults: params.withDefaults}
	if rootTarget {
		s.writeEncodedTree(w, enc, &model.Tree{Root: view}, opts)
		return
	}
	var encNode *model.Node
	switch view.Kind {
	case model.NodeListEntry:
		encNode = &model.Node{Kind: model.NodeList, QName: view.QName, Def: view.Def, Entries: []*model.Node{view}}
	case model.NodeList:
		if enc == model.EncodingXML {
			switch len(view.Entries) {
			case 0:
				s.writeError(w, enc, errWithPath(errDataMissing("list has no entries"), pp.path), 0, "")
				return
			case 1:
			default:
				s.writeError(w, enc, errWithPath(errInvalid("XML cannot represent multiple list entries; select one with keys or use JSON"), pp.path), 0, "")
				return
			}
		}
		encNode = view
	case model.NodeLeafList:
		if enc == model.EncodingXML {
			switch len(view.Values) {
			case 0:
				s.writeError(w, enc, errWithPath(errDataMissing("leaf-list has no values"), pp.path), 0, "")
				return
			case 1:
			default:
				s.writeError(w, enc, errWithPath(errInvalid("XML cannot represent multiple leaf-list values; select one or use JSON"), pp.path), 0, "")
				return
			}
		}
		encNode = view
	default:
		encNode = view
	}
	s.writeEncodedNode(w, enc, encNode, opts)
}

func checkWritableSchema(pp *parsedPath) *model.Error {
	for _, sn := range pp.steps {
		if sn != nil && !sn.Config {
			return model.NewError(model.ErrorTypeApplication, model.TagAccessDenied,
				fmt.Sprintf("data node %s is config false and cannot be modified", sn.QName))
		}
	}
	return nil
}

func decodeBody(s *Server, body []byte, enc model.Encoding, wrapper bool) (*model.Tree, *model.Error) {
	if len(body) == 0 {
		return nil, errProtocol(model.TagMalformedMessage, "empty request body")
	}
	t, err := s.svc.Codec.DecodeTree(body, enc, api.DecodeOptions{Wrapper: wrapper})
	if err != nil {
		return nil, normalizeError(model.AsError(err))
	}
	if t == nil || t.Root == nil {
		return nil, errProtocol(model.TagMalformedMessage, "empty decoded document")
	}
	return t, nil
}

func decodeResourceBody(s *Server, body []byte, enc model.Encoding, def *model.SchemaNode) (*model.Node, *model.Error) {
	if len(body) == 0 {
		return nil, errProtocol(model.TagMalformedMessage, "empty request body")
	}
	n, err := s.svc.Codec.DecodeNode(body, enc, def, api.DecodeOptions{})
	if err != nil {
		return nil, normalizeError(model.AsError(err))
	}
	if n == nil {
		return nil, errProtocol(model.TagMalformedMessage, "empty decoded resource")
	}
	return n, nil
}

func bodyListEntry(bn *model.Node) (*model.Node, *model.Error) {
	if bn == nil || bn.Kind != model.NodeList {
		return nil, errBadElement("request body must be a list resource")
	}
	if len(bn.Entries) != 1 {
		return nil, errInvalid("request body must contain exactly one list entry")
	}
	e := bn.Entries[0]
	if e == nil || e.Kind != model.NodeListEntry {
		return nil, errBadElement("invalid list entry")
	}
	return e, nil
}

func leafListSingleValue(bn *model.Node) (model.Value, *model.Error) {
	if bn == nil || bn.Kind != model.NodeLeafList {
		return model.Value{}, errBadElement("request body must be a leaf-list resource")
	}
	if len(bn.Values) != 1 {
		return model.Value{}, errInvalid("request body must contain exactly one leaf-list value")
	}
	return bn.Values[0], nil
}

func singleLeafListNode(bn *model.Node, v model.Value) *model.Node {
	return &model.Node{
		Kind:   model.NodeLeafList,
		QName:  bn.QName,
		Def:    bn.Def,
		Values: []model.Value{v},
	}
}

func extractListKeys(entry *model.Node, listSchema *model.SchemaNode, basePath model.Path) ([]model.KeyValue, *model.Error) {
	keys := make([]model.KeyValue, 0, len(listSchema.Keys))
	for _, kq := range listSchema.Keys {
		c := entry.Child(kq)
		if c == nil || c.Kind != model.NodeLeaf {
			e := model.NewError(model.ErrorTypeApplication, model.TagMissingElement,
				fmt.Sprintf("list entry is missing key leaf %s", kq))
			if !basePath.IsZero() {
				p := append(basePath.Clone(), model.PathStep{QName: kq})
				return nil, e.WithPath(p.String())
			}
			return nil, e
		}
		keys = append(keys, model.KeyValue{QName: kq, Value: c.Value})
	}
	return keys, nil
}

func checkEntryKeys(entry *model.Node, pathKeys []model.KeyValue, targetPath model.Path) *model.Error {
	for _, kv := range pathKeys {
		c := entry.Child(kv.QName)
		if c == nil {
			// datastore fills missing key leaves from the path
			continue
		}
		if c.Kind != model.NodeLeaf || c.Value != kv.Value {
			e := errInvalid(fmt.Sprintf("key %s value %q does not match URL key %q", kv.QName, c.Value.Str, kv.Value.Str))
			p := append(targetPath.Clone(), model.PathStep{QName: kv.QName})
			return e.WithPath(p.String())
		}
	}
	return nil
}

func orderedTopNodes(schema *model.Schema, tree *model.Tree) []*model.Node {
	if tree == nil || tree.Root == nil || len(tree.Root.Children) == 0 {
		return nil
	}
	out := make([]*model.Node, 0, len(tree.Root.Children))
	seen := make(map[model.QName]bool, len(tree.Root.Children))
	for _, d := range schema.Data {
		if n := tree.Root.Children[d.QName]; n != nil {
			out = append(out, n)
			seen[d.QName] = true
		}
	}
	for k, n := range tree.Root.Children {
		if !seen[k] && n != nil {
			out = append(out, n)
		}
	}
	return out
}

// --- POST ---

func (s *Server) handlePostData(w http.ResponseWriter, r *http.Request, raw string) {
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	pp := s.parsePathCached(raw)
	if pp.err != nil {
		if act := s.parseActionPath(raw); act != nil {
			s.handleActionInvoke(w, r, enc, act)
			return
		}
		s.writeError(w, enc, pp.err, 0, "")
		return
	}
	if werr := checkWritableSchema(pp); werr != nil {
		s.writeError(w, enc, werr, 0, "")
		return
	}
	reqEnc, ok := s.requireContentType(w, r, enc)
	if !ok {
		return
	}
	body, berr := readBody(r)
	if berr != nil {
		s.writeError(w, enc, berr, 0, "")
		return
	}
	if len(body) == 0 {
		s.writeError(w, enc, errProtocol(model.TagMalformedMessage, "empty request body"), 0, "")
		return
	}
	root, rerr := s.requireRunning()
	if rerr != nil {
		s.writeError(w, enc, rerr, 0, "")
		return
	}
	plan, perr := s.planPost(root, pp, body, reqEnc)
	if perr != nil {
		s.writeError(w, enc, perr, 0, "")
		return
	}
	if plan.exists {
		e := model.NewError(model.ErrorTypeApplication, model.TagResourceDenied, "resource already exists")
		if !plan.path.IsZero() {
			e = e.WithPath(plan.path.String())
		}
		s.writeError(w, enc, e, http.StatusConflict, "")
		return
	}
	err := s.svc.Store.Edit(r.Context(), restconfSession, model.Running,
		[]model.Edit{{Path: plan.path, Op: model.OpCreate, Node: plan.node}}, api.EditOptions{})
	if err != nil {
		s.writeError(w, enc, mapPostStoreError(err), 0, "")
		return
	}
	setLocation(w, r, s.basePath, plan.path)
	writeBytes(w, "", http.StatusCreated, nil)
}

type createPlan struct {
	path   model.Path
	node   *model.Node
	exists bool
}

func (s *Server) planPost(root *model.Node, pp *parsedPath, body []byte, enc model.Encoding) (*createPlan, *model.Error) {
	if len(pp.path) == 0 {
		q, perr := s.peekBodyQName(body, enc, nil)
		if perr != nil {
			return nil, perr
		}
		childSchema := s.svc.Schema.DataIndex[q]
		if childSchema == nil {
			if s.svc.Schema.Module(q.Module) == nil {
				return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownNamespace, "unknown module "+q.Module)
			}
			return nil, model.NewError(model.ErrorTypeApplication, model.TagUnknownElement, "unknown top-level resource "+q.String())
		}
		bn, derr := decodeResourceBody(s, body, enc, childSchema)
		if derr != nil {
			return nil, derr
		}
		return planCreateNode(root, childSchema, bn, model.Path{})
	}
	targetSchema := pp.steps[len(pp.steps)-1]
	last := pp.path[len(pp.path)-1]
	switch targetSchema.Kind {
	case model.SchemaContainer:
		if (&model.Tree{Root: root}).Lookup(pp.path) == nil {
			return nil, errWithPath(errDataMissing("target container does not exist"), pp.path)
		}
		q, perr := s.peekBodyQName(body, enc, targetSchema)
		if perr != nil {
			return nil, perr
		}
		childSchema := targetSchema.Child(q)
		if childSchema == nil {
			return nil, errBadElement(fmt.Sprintf("body resource %s is not a child of %s", q, targetSchema.QName))
		}
		bn, derr := decodeResourceBody(s, body, enc, childSchema)
		if derr != nil {
			return nil, derr
		}
		return planCreateNode(root, childSchema, bn, pp.path)
	case model.SchemaList:
		if len(last.Keys) == 0 {
			// POST to a list collection creates one entry.
			bn, derr := decodeResourceBody(s, body, enc, targetSchema)
			if derr != nil {
				return nil, derr
			}
			entry, err := bodyListEntry(bn)
			if err != nil {
				return nil, err
			}
			keys, err := extractListKeys(entry, targetSchema, pp.path)
			if err != nil {
				return nil, err
			}
			cp := pp.path.Clone()
			cp[len(cp)-1] = model.PathStep{QName: targetSchema.QName, Keys: keys}
			exists := false
			if ln := (&model.Tree{Root: root}).Lookup(pp.path); ln != nil && ln.Kind == model.NodeList && ln.Entry(keys) != nil {
				exists = true
			}
			return &createPlan{path: cp, node: entry, exists: exists}, nil
		}
		if (&model.Tree{Root: root}).Lookup(pp.path) == nil {
			return nil, errWithPath(errDataMissing("target list entry does not exist"), pp.path)
		}
		q, perr := s.peekBodyQName(body, enc, targetSchema)
		if perr != nil {
			return nil, perr
		}
		childSchema := targetSchema.Child(q)
		if childSchema == nil {
			return nil, errBadElement(fmt.Sprintf("body resource %s is not a child of %s", q, targetSchema.QName))
		}
		bn, derr := decodeResourceBody(s, body, enc, childSchema)
		if derr != nil {
			return nil, derr
		}
		return planCreateNode(root, childSchema, bn, pp.path)
	case model.SchemaLeafList:
		if last.Value != nil {
			return nil, errProtocol(model.TagOperationNotSupported, "POST is not supported on a leaf-list value resource")
		}
		bn, derr := decodeResourceBody(s, body, enc, targetSchema)
		if derr != nil {
			return nil, derr
		}
		v, err := leafListSingleValue(bn)
		if err != nil {
			return nil, err
		}
		vv := v
		cp := pp.path.Clone()
		cp[len(cp)-1] = model.PathStep{QName: targetSchema.QName, Value: &vv}
		exists := false
		if ll := (&model.Tree{Root: root}).Lookup(pp.path); ll != nil && ll.Kind == model.NodeLeafList && leafListHasValue(ll, v) {
			exists = true
		}
		return &createPlan{path: cp, node: singleLeafListNode(bn, v), exists: exists}, nil
	default:
		return nil, errProtocol(model.TagOperationNotSupported, "POST is not supported on this resource")
	}
}

func planCreateNode(root *model.Node, childSchema *model.SchemaNode, bn *model.Node, parentPath model.Path) (*createPlan, *model.Error) {
	if bn.QName != childSchema.QName {
		return nil, errBadElement(fmt.Sprintf("body resource %s does not match %s", bn.QName, childSchema.QName))
	}
	switch childSchema.Kind {
	case model.SchemaContainer, model.SchemaLeaf, model.SchemaAnyData, model.SchemaAnyXML:
		cp := append(parentPath.Clone(), model.PathStep{QName: childSchema.QName})
		exists := (&model.Tree{Root: root}).Lookup(cp) != nil
		return &createPlan{path: cp, node: bn, exists: exists}, nil
	case model.SchemaList:
		entry, err := bodyListEntry(bn)
		if err != nil {
			return nil, err
		}
		base := append(parentPath.Clone(), model.PathStep{QName: childSchema.QName})
		keys, err := extractListKeys(entry, childSchema, base)
		if err != nil {
			return nil, err
		}
		cp := append(parentPath.Clone(), model.PathStep{QName: childSchema.QName, Keys: keys})
		exists := false
		parentNode := (&model.Tree{Root: root}).Lookup(parentPath)
		if parentNode != nil {
			if ln := parentNode.Child(childSchema.QName); ln != nil && ln.Kind == model.NodeList && ln.Entry(keys) != nil {
				exists = true
			}
		}
		return &createPlan{path: cp, node: entry, exists: exists}, nil
	case model.SchemaLeafList:
		v, err := leafListSingleValue(bn)
		if err != nil {
			return nil, err
		}
		vv := v
		cp := append(parentPath.Clone(), model.PathStep{QName: childSchema.QName, Value: &vv})
		exists := false
		parentNode := (&model.Tree{Root: root}).Lookup(parentPath)
		if parentNode != nil {
			if ll := parentNode.Child(childSchema.QName); ll != nil && ll.Kind == model.NodeLeafList && leafListHasValue(ll, v) {
				exists = true
			}
		}
		return &createPlan{path: cp, node: singleLeafListNode(bn, v), exists: exists}, nil
	default:
		return nil, errProtocol(model.TagOperationNotSupported, "POST is not supported on this resource")
	}
}

func mapPostStoreError(err error) *model.Error {
	me := normalizeError(model.AsError(err))
	if me.Tag == model.TagDataExists {
		ne := *me
		ne.Tag = model.TagResourceDenied
		return &ne
	}
	return me
}

// --- PUT ---

func (s *Server) handlePut(w http.ResponseWriter, r *http.Request, raw string) {
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	pp := s.parsePathCached(raw)
	if pp.err != nil {
		s.writeError(w, enc, pp.err, 0, "")
		return
	}
	if werr := checkWritableSchema(pp); werr != nil {
		s.writeError(w, enc, werr, 0, "")
		return
	}
	reqEnc, ok := s.requireContentType(w, r, enc)
	if !ok {
		return
	}
	body, berr := readBody(r)
	if berr != nil {
		s.writeError(w, enc, berr, 0, "")
		return
	}
	if len(pp.path) == 0 {
		wrapper := reqEnc == model.EncodingXML
		tree, derr := decodeBody(s, body, reqEnc, wrapper)
		if derr != nil {
			s.writeError(w, enc, derr, 0, "")
			return
		}
		if err := s.svc.Store.Replace(r.Context(), restconfSession, model.Running, tree); err != nil {
			s.writeError(w, enc, err, 0, "")
			return
		}
		writeBytes(w, "", http.StatusNoContent, nil)
		return
	}
	targetSchema := pp.steps[len(pp.steps)-1]
	bn, derr := decodeResourceBody(s, body, reqEnc, targetSchema)
	if derr != nil {
		s.writeError(w, enc, derr, 0, "")
		return
	}
	root, rerr := s.requireRunning()
	if rerr != nil {
		s.writeError(w, enc, rerr, 0, "")
		return
	}
	editPath, payload, op, existed, perr := s.preparePutPatch(root, pp, bn, reqEnc, model.OpReplace, false)
	if perr != nil {
		s.writeError(w, enc, perr, 0, "")
		return
	}
	err := s.svc.Store.Edit(r.Context(), restconfSession, model.Running,
		[]model.Edit{{Path: editPath, Op: op, Node: payload}}, api.EditOptions{})
	if err != nil {
		s.writeError(w, enc, err, 0, "")
		return
	}
	if existed {
		writeBytes(w, "", http.StatusNoContent, nil)
		return
	}
	setLocation(w, r, s.basePath, pp.path)
	writeBytes(w, "", http.StatusCreated, nil)
}

// preparePutPatch validates the decoded single-resource body against target
// pp and builds the edit path/payload. For PATCH (patch==true) merge semantics
// are used; for PUT replace semantics (except single leaf-list value create).
func (s *Server) preparePutPatch(root *model.Node, pp *parsedPath, bn *model.Node, enc model.Encoding, op model.EditOp, patch bool) (editPath model.Path, payload *model.Node, outOp model.EditOp, existed bool, err *model.Error) {
	outOp = op
	targetSchema := pp.steps[len(pp.steps)-1]
	last := pp.path[len(pp.path)-1]
	_, existed = lookupTarget(root, pp)

	if patch && !existed {
		return nil, nil, 0, false, errWithPath(errDataMissing("target resource does not exist"), pp.path)
	}
	if bn == nil || bn.QName != targetSchema.QName {
		q := model.QName{}
		if bn != nil {
			q = bn.QName
		}
		return nil, nil, 0, false, errBadElement(fmt.Sprintf("body resource %s does not match target %s", q, targetSchema.QName))
	}
	switch targetSchema.Kind {
	case model.SchemaContainer:
		if bn.Kind != model.NodeContainer {
			return nil, nil, 0, false, errBadElement("body must be a container")
		}
		editPath = pp.path.Clone()
		payload = bn
	case model.SchemaLeaf:
		if bn.Kind != model.NodeLeaf {
			return nil, nil, 0, false, errBadElement("body must be a leaf")
		}
		editPath = pp.path.Clone()
		payload = bn
	case model.SchemaAnyData:
		if bn.Kind != model.NodeAnyData {
			return nil, nil, 0, false, errBadElement("body must be anydata")
		}
		editPath = pp.path.Clone()
		payload = bn
	case model.SchemaAnyXML:
		if bn.Kind != model.NodeAnyXML {
			return nil, nil, 0, false, errBadElement("body must be anyxml")
		}
		editPath = pp.path.Clone()
		payload = bn
	case model.SchemaList:
		if bn.Kind != model.NodeList {
			return nil, nil, 0, false, errBadElement("body must be a list resource")
		}
		if len(last.Keys) > 0 {
			entry, e := bodyListEntry(bn)
			if e != nil {
				return nil, nil, 0, false, e
			}
			if e := checkEntryKeys(entry, last.Keys, pp.path); e != nil {
				return nil, nil, 0, false, e
			}
			editPath = pp.path.Clone()
			payload = entry
		} else {
			if enc == model.EncodingXML && len(bn.Entries) > 1 {
				return nil, nil, 0, false, errWithPath(errInvalid("XML cannot represent multiple list entries"), pp.path)
			}
			editPath = pp.path.Clone()
			payload = bn
		}
	case model.SchemaLeafList:
		if bn.Kind != model.NodeLeafList {
			return nil, nil, 0, false, errBadElement("body must be a leaf-list resource")
		}
		if last.Value != nil {
			if len(bn.Values) != 1 || bn.Values[0] != *last.Value {
				return nil, nil, 0, false, errWithPath(errInvalid("leaf-list value in body does not match URL value"), pp.path)
			}
			editPath = pp.path.Clone()
			editPath[len(editPath)-1].Value = nil
			payload = singleLeafListNode(bn, bn.Values[0])
			if !patch {
				outOp = model.OpMerge
			}
		} else {
			if enc == model.EncodingXML && len(bn.Values) > 1 {
				return nil, nil, 0, false, errWithPath(errInvalid("XML cannot represent multiple leaf-list values"), pp.path)
			}
			editPath = pp.path.Clone()
			payload = bn
		}
	default:
		return nil, nil, 0, false, errProtocol(model.TagOperationNotSupported, "unsupported target resource kind")
	}
	return editPath, payload, outOp, existed, nil
}

// --- PATCH ---

func (s *Server) handlePatch(w http.ResponseWriter, r *http.Request, raw string) {
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	pp := s.parsePathCached(raw)
	if pp.err != nil {
		s.writeError(w, enc, pp.err, 0, "")
		return
	}
	if werr := checkWritableSchema(pp); werr != nil {
		s.writeError(w, enc, werr, 0, "")
		return
	}
	reqEnc, ok := s.requireContentType(w, r, enc)
	if !ok {
		return
	}
	body, berr := readBody(r)
	if berr != nil {
		s.writeError(w, enc, berr, 0, "")
		return
	}
	root, rerr := s.requireRunning()
	if rerr != nil {
		s.writeError(w, enc, rerr, 0, "")
		return
	}
	if len(pp.path) == 0 {
		wrapper := reqEnc == model.EncodingXML
		tree, derr := decodeBody(s, body, reqEnc, wrapper)
		if derr != nil {
			s.writeError(w, enc, derr, 0, "")
			return
		}
		top := orderedTopNodes(s.svc.Schema, tree)
		edits := make([]model.Edit, 0, len(top))
		for _, n := range top {
			if s.svc.Schema.DataIndex[n.QName] == nil {
				s.writeError(w, enc, errBadElement(fmt.Sprintf("unknown top-level resource %s", n.QName)), 0, "")
				return
			}
			edits = append(edits, model.Edit{
				Path: model.Path{{QName: n.QName}},
				Op:   model.OpMerge,
				Node: n,
			})
		}
		if len(edits) == 0 {
			writeBytes(w, "", http.StatusNoContent, nil)
			return
		}
		if err := s.svc.Store.Edit(r.Context(), restconfSession, model.Running, edits, api.EditOptions{}); err != nil {
			s.writeError(w, enc, err, 0, "")
			return
		}
		writeBytes(w, "", http.StatusNoContent, nil)
		return
	}
	targetSchema := pp.steps[len(pp.steps)-1]
	bn, derr := decodeResourceBody(s, body, reqEnc, targetSchema)
	if derr != nil {
		s.writeError(w, enc, derr, 0, "")
		return
	}
	editPath, payload, op, _, perr := s.preparePutPatch(root, pp, bn, reqEnc, model.OpMerge, true)
	if perr != nil {
		s.writeError(w, enc, perr, 0, "")
		return
	}
	err := s.svc.Store.Edit(r.Context(), restconfSession, model.Running,
		[]model.Edit{{Path: editPath, Op: op, Node: payload}}, api.EditOptions{})
	if err != nil {
		s.writeError(w, enc, err, 0, "")
		return
	}
	writeBytes(w, "", http.StatusNoContent, nil)
}

// --- DELETE ---

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, raw string) {
	enc, ok := s.negotiate(w, r)
	if !ok {
		return
	}
	pp := s.parsePathCached(raw)
	if pp.err != nil {
		s.writeError(w, enc, pp.err, 0, "")
		return
	}
	if len(pp.path) == 0 {
		s.writeError(w, enc, errProtocol(model.TagOperationNotSupported, "cannot DELETE the datastore root"),
			http.StatusMethodNotAllowed, "GET, POST, PUT, PATCH, OPTIONS")
		return
	}
	if werr := checkWritableSchema(pp); werr != nil {
		s.writeError(w, enc, werr, 0, "")
		return
	}
	root, rerr := s.requireRunning()
	if rerr != nil {
		s.writeError(w, enc, rerr, 0, "")
		return
	}
	if _, found := lookupTarget(root, pp); !found {
		s.writeError(w, enc, errWithPath(errDataMissing("target resource does not exist"), pp.path), 0, "")
		return
	}
	err := s.svc.Store.Edit(r.Context(), restconfSession, model.Running,
		[]model.Edit{{Path: pp.path.Clone(), Op: model.OpDelete, Node: nil}}, api.EditOptions{})
	if err != nil {
		s.writeError(w, enc, err, 0, "")
		return
	}
	writeBytes(w, "", http.StatusNoContent, nil)
}
