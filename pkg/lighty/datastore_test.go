package lighty

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func dq(module, name string) model.QName { return model.QName{Module: module, Name: name} }

type fakeStore struct {
	api.DataStore
	mu sync.Mutex

	snap      *model.Tree
	snapErr   error
	snapDS    model.Datastore
	snapCalls int

	editCalls   int
	edits       []model.Edit
	editSession model.SessionID
	editDS      model.Datastore
	editOpts    api.EditOptions
	editErr     error

	replaceCalls   int
	replaceTree    *model.Tree
	replaceSession model.SessionID
	replaceDS      model.Datastore
	replaceErr     error

	validateCalls int
	validateDS    model.Datastore
	validateErr   error

	clearCalls   int
	clearSession model.SessionID
	clearDS      model.Datastore
	clearErr     error

	commitCalls   int
	commitSession model.SessionID
	commitErr     error

	discardCalls   int
	discardSession model.SessionID
	discardErr     error
}

func (f *fakeStore) Snapshot(ds model.Datastore) (*model.Tree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapCalls++
	f.snapDS = ds
	return f.snap, f.snapErr
}

func (f *fakeStore) Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts api.EditOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.editCalls++
	f.editSession, f.editDS, f.edits, f.editOpts = session, ds, edits, opts
	return f.editErr
}

func (f *fakeStore) Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaceCalls++
	f.replaceSession, f.replaceDS, f.replaceTree = session, ds, tree
	return f.replaceErr
}

func (f *fakeStore) Validate(ctx context.Context, ds model.Datastore) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.validateCalls++
	f.validateDS = ds
	return f.validateErr
}

func (f *fakeStore) Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearCalls++
	f.clearSession, f.clearDS = session, ds
	return f.clearErr
}

func (f *fakeStore) Commit(ctx context.Context, session model.SessionID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commitCalls++
	f.commitSession = session
	return f.commitErr
}

func (f *fakeStore) DiscardChanges(ctx context.Context, session model.SessionID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discardCalls++
	f.discardSession = session
	return f.discardErr
}

type fakeCodec struct {
	api.Codec
	mu    sync.Mutex
	calls int
	got   []byte
	enc   model.Encoding
	opts  api.DecodeOptions
	tree  *model.Tree
	err   error
}

func (f *fakeCodec) DecodeTree(data []byte, enc model.Encoding, opts api.DecodeOptions) (*model.Tree, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.got = append([]byte(nil), data...)
	f.enc = enc
	f.opts = opts
	if f.err != nil {
		return nil, f.err
	}
	if f.tree == nil {
		return model.NewTree(), nil
	}
	return f.tree, nil
}

func controllerWithServices(t *testing.T, svc api.Services) *Controller {
	t.Helper()
	withFakeRuntime(t, &fakeRuntime{svc: svc})
	c, err := New(DefaultConfig())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func leafNode(q model.QName, v model.Value, def *model.SchemaNode) *model.Node {
	n := model.NewLeaf(q, v)
	n.Def = def
	return n
}

func leafListNode(q model.QName, def *model.SchemaNode, vals ...model.Value) *model.Node {
	n := model.NewLeafList(q, vals...)
	n.Def = def
	return n
}

// snapshotTree builds a small data tree together with the schema defs that
// determine child ordering (including a choice/case flattened into the
// container's child order).
func snapshotTree() (*model.Schema, *model.Tree) {
	hostDef := &model.SchemaNode{QName: dq("example-system", "hostname"), Kind: model.SchemaLeaf, Type: &model.Type{Kind: model.TypeString}}
	ipv4Def := &model.SchemaNode{QName: dq("example-system", "ipv4-address"), Kind: model.SchemaLeaf, Type: &model.Type{Kind: model.TypeString}}
	caseDef := &model.SchemaNode{QName: dq("example-system", "ipv4"), Kind: model.SchemaCase, Children: []*model.SchemaNode{ipv4Def}}
	ipv4Def.Parent = caseDef
	choiceDef := &model.SchemaNode{QName: dq("example-system", "address-family"), Kind: model.SchemaChoice, Children: []*model.SchemaNode{caseDef}}
	caseDef.Parent = choiceDef
	dnsDef := &model.SchemaNode{QName: dq("example-system", "dns-server"), Kind: model.SchemaLeafList, Type: &model.Type{Kind: model.TypeString}}
	nameDef := &model.SchemaNode{QName: dq("example-system", "name"), Kind: model.SchemaLeaf, Type: &model.Type{Kind: model.TypeString}}
	mtuDef := &model.SchemaNode{QName: dq("example-system", "mtu"), Kind: model.SchemaLeaf, Type: &model.Type{Kind: model.TypeUint16}}
	anyDef := &model.SchemaNode{QName: dq("example-system", "opaque"), Kind: model.SchemaAnyData}

	ifaceDef := &model.SchemaNode{QName: dq("example-system", "interface"), Kind: model.SchemaList, Keys: []model.QName{dq("example-system", "name")}}
	sysDef := &model.SchemaNode{QName: dq("example-system", "system"), Kind: model.SchemaContainer}
	for _, k := range []*model.SchemaNode{hostDef, choiceDef, dnsDef, ifaceDef, anyDef} {
		k.Parent = sysDef
		sysDef.Children = append(sysDef.Children, k)
	}
	sysDef.ChildIndex = map[model.QName]*model.SchemaNode{
		hostDef.QName: hostDef, ipv4Def.QName: ipv4Def, dnsDef.QName: dnsDef,
		ifaceDef.QName: ifaceDef, anyDef.QName: anyDef,
	}
	for _, k := range []*model.SchemaNode{nameDef, mtuDef} {
		k.Parent = ifaceDef
		ifaceDef.Children = append(ifaceDef.Children, k)
	}
	ifaceDef.ChildIndex = map[model.QName]*model.SchemaNode{nameDef.QName: nameDef, mtuDef.QName: mtuDef}

	extraDef := &model.SchemaNode{QName: dq("example-augment", "qos-policy"), Kind: model.SchemaLeaf, Type: &model.Type{Kind: model.TypeString}}
	schema := &model.Schema{
		Modules:           []*model.Module{{Name: "example-system"}, {Name: "example-augment"}},
		ModuleIndex:       map[string]*model.Module{},
		Data:              []*model.SchemaNode{sysDef, extraDef},
		DataIndex:         map[model.QName]*model.SchemaNode{sysDef.QName: sysDef, extraDef.QName: extraDef},
		RPCIndex:          map[model.QName]*model.SchemaNode{},
		NotificationIndex: map[model.QName]*model.SchemaNode{},
		IdentityIndex:     map[model.QName]*model.Identity{},
	}

	tree := model.NewTree()
	sys := model.NewContainer(sysDef.QName)
	sys.Def = sysDef
	sys.Children[hostDef.QName] = leafNode(hostDef.QName, model.StringValue("router1"), hostDef)
	sys.Children[ipv4Def.QName] = leafNode(ipv4Def.QName, model.StringValue("192.0.2.1"), ipv4Def)
	sys.Children[dnsDef.QName] = leafListNode(dnsDef.QName, dnsDef, model.StringValue("8.8.8.8"), model.StringValue("1.1.1.1"))
	anyl := model.NewAnyData(anyDef.QName, []byte(`{"k":"v"}`), model.EncodingJSON)
	anyl.Def = anyDef
	sys.Children[anyDef.QName] = anyl

	list := model.NewList(ifaceDef.QName)
	list.Def = ifaceDef
	for i, name := range []string{"eth0", "eth1"} {
		e := model.NewListEntry(ifaceDef.QName)
		e.Def = ifaceDef
		e.Children[nameDef.QName] = leafNode(nameDef.QName, model.StringValue(name), nameDef)
		e.Children[mtuDef.QName] = leafNode(mtuDef.QName, model.IntValue(int64(1500+i)), mtuDef)
		list.Entries = append(list.Entries, e)
	}
	sys.Children[ifaceDef.QName] = list
	tree.Root.Children[sys.QName] = sys
	tree.Root.Children[extraDef.QName] = leafNode(extraDef.QName, model.StringValue("gold"), extraDef)
	return schema, tree
}

func TestDataStoreSnapshot(t *testing.T) {
	schema, tree := snapshotTree()
	origRaw := tree.Root.Children[dq("example-system", "system")].Children[dq("example-system", "opaque")].Raw
	store := &fakeStore{snap: tree}
	c := controllerWithServices(t, api.Services{Store: store, Codec: &fakeCodec{}, Schema: schema})
	ds := c.DataStore()
	if ds == nil {
		t.Fatal("DataStore() = nil")
	}

	pub, err := ds.Snapshot(DatastoreRunning)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if store.snapCalls != 1 || store.snapDS != model.Running {
		t.Fatalf("store snapshot calls=%d ds=%q", store.snapCalls, store.snapDS)
	}
	if pub == nil || pub.Root == nil || pub.Root.Kind != "container" || pub.Root.Name != "" {
		t.Fatalf("public root = %+v", pub)
	}
	// Top-level children not described by a parent def are sorted by QName.
	if len(pub.Root.Children) != 2 ||
		pub.Root.Children[0].Module != "example-augment" || pub.Root.Children[1].Module != "example-system" {
		t.Fatalf("top-level order = %s, %s", pub.Root.Children[0].Module, pub.Root.Children[1].Module)
	}
	if got := pub.Root.Child("example-augment", "qos-policy"); got == nil || got.Kind != "leaf" || got.Value != "gold" {
		t.Fatalf("extra leaf = %+v", got)
	}
	sys := pub.Root.Child("example-system", "system")
	if sys == nil || sys.Kind != "container" {
		t.Fatalf("system = %+v", sys)
	}
	// Children follow schema declaration order with choice/case flattened.
	wantOrder := []string{"hostname", "ipv4-address", "dns-server", "interface", "opaque"}
	if len(sys.Children) != len(wantOrder) {
		t.Fatalf("system children = %d, want %d", len(sys.Children), len(wantOrder))
	}
	for i, want := range wantOrder {
		if sys.Children[i].Name != want {
			t.Fatalf("system child[%d] = %q, want %q", i, sys.Children[i].Name, want)
		}
	}
	if got := sys.Child("example-system", "hostname"); got == nil || got.Value != "router1" {
		t.Fatalf("hostname = %+v", got)
	}
	if got := sys.Child("example-system", "dns-server"); got == nil || len(got.Values) != 2 || got.Values[0] != "8.8.8.8" || got.Values[1] != "1.1.1.1" {
		t.Fatalf("dns-server = %+v", got)
	}
	if got := sys.Child("example-system", "opaque"); got == nil || got.Kind != "anydata" || string(got.Raw) != `{"k":"v"}` {
		t.Fatalf("opaque = %+v", got)
	} else {
		// Raw is copied, not shared with the datastore snapshot.
		got.Raw[0] = 'X'
		if origRaw[0] == 'X' {
			t.Fatal("Raw shares snapshot bytes")
		}
	}
	ifaces := sys.Child("example-system", "interface")
	if ifaces == nil || ifaces.Kind != "list" || len(ifaces.Entries) != 2 {
		t.Fatalf("interface list = %+v", ifaces)
	}
	e0 := ifaces.Entries[0]
	if e0.Kind != "list-entry" || e0.Module != "example-system" || e0.Name != "interface" {
		t.Fatalf("entry0 = %+v", e0)
	}
	if len(e0.Children) != 2 || e0.Children[0].Name != "name" || e0.Children[1].Name != "mtu" {
		t.Fatalf("entry0 children = %+v", e0.Children)
	}
	if e0.Children[0].Value != "eth0" || e0.Children[1].Value != "1500" {
		t.Fatalf("entry0 values = %q/%q", e0.Children[0].Value, e0.Children[1].Value)
	}
	if ifaces.Entries[1].Children[0].Value != "eth1" || ifaces.Entries[1].Children[1].Value != "1501" {
		t.Fatalf("entry1 values = %q/%q", ifaces.Entries[1].Children[0].Value, ifaces.Entries[1].Children[1].Value)
	}
	if e0.Child("example-system", "missing") != nil {
		t.Fatal("Child returned a missing node")
	}

	// Errors from the datastore are propagated as *model.Error.
	wantErr := model.NewError(model.ErrorTypeApplication, model.TagDataMissing, "gone")
	store.snapErr = wantErr
	if _, err := ds.Snapshot(DatastoreCandidate); err != wantErr {
		t.Fatalf("Snapshot error = %v, want %v", err, wantErr)
	}
	// Unknown datastore names fail without touching the store.
	before := store.snapCalls
	if _, err := ds.Snapshot(Datastore("current")); err == nil || !strings.Contains(err.Error(), "unknown datastore") {
		t.Fatalf("unknown datastore error = %v", err)
	}
	if store.snapCalls != before {
		t.Fatal("store called for unknown datastore")
	}

	// A nil snapshot yields an empty public root.
	store.snapErr = nil
	store.snap = nil
	empty, err := ds.Snapshot(DatastoreStartup)
	if err != nil || empty == nil || empty.Root == nil || len(empty.Root.Children) != 0 {
		t.Fatalf("nil snapshot = %+v, %v", empty, err)
	}
}

func TestDataStoreUnavailable(t *testing.T) {
	c := controllerWithServices(t, api.Services{})
	ds := c.DataStore()
	if ds == nil {
		t.Fatal("DataStore() nil for controller without store")
	}
	if _, err := ds.Snapshot(DatastoreRunning); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("Snapshot error = %v", err)
	}
	if err := ds.Apply(context.Background(), DatastoreRunning, JSON, []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("Apply error = %v", err)
	}
	if err := ds.Replace(context.Background(), DatastoreRunning, JSON, []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("Replace error = %v", err)
	}
	if err := ds.Validate(context.Background(), DatastoreRunning); err == nil {
		t.Fatal("Validate succeeded without store")
	}
	if err := ds.Clear(context.Background(), DatastoreStartup); err == nil {
		t.Fatal("Clear succeeded without store")
	}
	if err := ds.Commit(context.Background()); err == nil {
		t.Fatal("Commit succeeded without store")
	}
	if err := ds.DiscardChanges(context.Background()); err == nil {
		t.Fatal("DiscardChanges succeeded without store")
	}

	var nilDS *DataStore
	if _, err := nilDS.Snapshot(DatastoreRunning); err == nil {
		t.Fatal("nil DataStore.Snapshot succeeded")
	}
	if nilDS.available() == nil {
		t.Fatal("nil DataStore reported available")
	}
	var nilNode *Node
	if nilNode.Child("m", "n") != nil {
		t.Fatal("nil Node.Child returned a node")
	}
}

func documentTree() (*model.Tree, *model.Node, *model.Node) {
	sys := model.NewContainer(dq("example-system", "system"))
	host := model.NewLeaf(dq("example-system", "hostname"), model.StringValue("router1"))
	sys.Children[host.QName] = host
	extra := model.NewLeaf(dq("example-augment", "qos-policy"), model.StringValue("gold"))
	t := model.NewTree()
	t.Root.Children[sys.QName] = sys
	t.Root.Children[extra.QName] = extra
	return t, sys, extra
}

func TestDataStoreApplyDocument(t *testing.T) {
	tree, sys, extra := documentTree()
	cdc := &fakeCodec{tree: tree}
	store := &fakeStore{}
	c := controllerWithServices(t, api.Services{Store: store, Codec: cdc})
	ds := c.DataStore()

	doc := []byte(`{"example-system:system":{"hostname":"router1"}}`)
	if err := ds.Apply(context.Background(), DatastoreCandidate, JSON, doc); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if cdc.calls != 1 || cdc.enc != model.EncodingJSON || cdc.opts.Wrapper || string(cdc.got) != string(doc) {
		t.Fatalf("codec call = calls:%d enc:%q wrapper:%v doc:%q", cdc.calls, cdc.enc, cdc.opts.Wrapper, cdc.got)
	}
	if store.editCalls != 1 || store.editSession != model.SystemSession || store.editDS != model.Candidate ||
		store.editOpts.TestOnly {
		t.Fatalf("store edit = calls:%d session:%q ds:%q opts:%+v",
			store.editCalls, store.editSession, store.editDS, store.editOpts)
	}
	if len(store.edits) != 2 {
		t.Fatalf("edits = %d, want 2", len(store.edits))
	}
	// Deterministic QName order: example-augment before example-system.
	e0, e1 := store.edits[0], store.edits[1]
	if e0.Op != model.OpMerge || len(e0.Path) != 1 || e0.Path[0].QName != extra.QName || e0.Node != extra {
		t.Fatalf("edit0 = %+v", e0)
	}
	if e1.Op != model.OpMerge || len(e1.Path) != 1 || e1.Path[0].QName != sys.QName || e1.Node != sys {
		t.Fatalf("edit1 = %+v", e1)
	}

	// XML documents use the envelope root (Wrapper=true).
	if err := ds.Apply(context.Background(), DatastoreRunning, XML, []byte("<config/>")); err != nil {
		t.Fatalf("Apply XML: %v", err)
	}
	if cdc.calls != 2 || cdc.enc != model.EncodingXML || !cdc.opts.Wrapper {
		t.Fatalf("xml codec call = calls:%d enc:%q wrapper:%v", cdc.calls, cdc.enc, cdc.opts.Wrapper)
	}
	if store.editDS != model.Running {
		t.Fatalf("apply ds = %q, want running", store.editDS)
	}

	// Empty decoded tree: Edit is still called with no edits.
	cdc.tree = model.NewTree()
	if err := ds.Apply(nil, DatastoreStartup, JSON, []byte(`{}`)); err != nil {
		t.Fatalf("Apply empty: %v", err)
	}
	if store.editDS != model.Startup || len(store.edits) != 0 {
		t.Fatalf("empty apply ds=%q edits=%d", store.editDS, len(store.edits))
	}

	// Decode error: store is not touched.
	cdc.tree = tree
	decodeErr := model.NewError(model.ErrorTypeProtocol, model.TagMalformedMessage, "bad json")
	cdc.err = decodeErr
	calls := store.editCalls
	if err := ds.Apply(context.Background(), DatastoreCandidate, JSON, []byte("{")); err != decodeErr {
		t.Fatalf("decode error = %v, want %v", err, decodeErr)
	}
	if store.editCalls != calls {
		t.Fatal("store edited after decode error")
	}

	// Store error is propagated.
	cdc.err = nil
	store.editErr = model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "range")
	if err := ds.Apply(context.Background(), DatastoreCandidate, JSON, doc); err != store.editErr {
		t.Fatalf("store error = %v, want %v", err, store.editErr)
	}

	// Unknown datastore and encoding fail before decoding.
	cc := cdc.calls
	if err := ds.Apply(context.Background(), Datastore("bogus"), JSON, doc); err == nil || !strings.Contains(err.Error(), "unknown datastore") {
		t.Fatalf("bad datastore error = %v", err)
	}
	if err := ds.Apply(context.Background(), DatastoreRunning, Encoding("yaml"), doc); err == nil || !strings.Contains(err.Error(), "unknown encoding") {
		t.Fatalf("bad encoding error = %v", err)
	}
	if cdc.calls != cc {
		t.Fatal("codec called for invalid arguments")
	}
}

func TestDataStoreReplaceValidateClearCommitDiscard(t *testing.T) {
	tree, _, _ := documentTree()
	cdc := &fakeCodec{tree: tree}
	store := &fakeStore{}
	c := controllerWithServices(t, api.Services{Store: store, Codec: cdc})
	ds := c.DataStore()

	doc := []byte(`{"example-system:system":{"hostname":"router1"}}`)
	if err := ds.Replace(context.Background(), DatastoreStartup, JSON, doc); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if store.replaceCalls != 1 || store.replaceSession != model.SystemSession ||
		store.replaceDS != model.Startup || store.replaceTree != tree {
		t.Fatalf("replace = calls:%d session:%q ds:%q tree:%p",
			store.replaceCalls, store.replaceSession, store.replaceDS, store.replaceTree)
	}
	if cdc.enc != model.EncodingJSON || cdc.opts.Wrapper {
		t.Fatalf("replace codec enc/wrapper = %q/%v", cdc.enc, cdc.opts.Wrapper)
	}
	if err := ds.Replace(context.Background(), DatastoreRunning, XML, []byte("<config/>")); err != nil {
		t.Fatalf("Replace XML: %v", err)
	}
	if cdc.enc != model.EncodingXML || !cdc.opts.Wrapper {
		t.Fatalf("replace XML codec enc/wrapper = %q/%v", cdc.enc, cdc.opts.Wrapper)
	}
	replaceErr := model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "no")
	store.replaceErr = replaceErr
	if err := ds.Replace(context.Background(), DatastoreRunning, JSON, doc); err != replaceErr {
		t.Fatalf("replace error = %v", err)
	}
	if err := ds.Replace(context.Background(), Datastore("bogus"), JSON, doc); err == nil {
		t.Fatal("Replace accepted unknown datastore")
	}
	if err := ds.Replace(context.Background(), DatastoreRunning, Encoding("yaml"), doc); err == nil {
		t.Fatal("Replace accepted unknown encoding")
	}

	if err := ds.Validate(context.Background(), DatastoreCandidate); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if store.validateCalls != 1 || store.validateDS != model.Candidate {
		t.Fatalf("validate calls=%d ds=%q", store.validateCalls, store.validateDS)
	}
	validateErr := model.NewError(model.ErrorTypeApplication, model.TagDataMissing, "missing")
	store.validateErr = validateErr
	if err := ds.Validate(context.Background(), DatastoreCandidate); err != validateErr {
		t.Fatalf("Validate error = %v", err)
	}
	if err := ds.Validate(context.Background(), Datastore("bogus")); err == nil {
		t.Fatal("Validate accepted unknown datastore")
	}

	if err := ds.Clear(context.Background(), DatastoreStartup); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if store.clearCalls != 1 || store.clearSession != model.SystemSession || store.clearDS != model.Startup {
		t.Fatalf("clear calls=%d session=%q ds=%q", store.clearCalls, store.clearSession, store.clearDS)
	}
	clearErr := model.NewError(model.ErrorTypeApplication, model.TagOperationNotSupported, "running")
	store.clearErr = clearErr
	if err := ds.Clear(context.Background(), DatastoreRunning); err != clearErr {
		t.Fatalf("Clear error = %v", err)
	}
	if err := ds.Clear(context.Background(), Datastore("bogus")); err == nil {
		t.Fatal("Clear accepted unknown datastore")
	}

	if err := ds.Commit(context.Background()); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if store.commitCalls != 1 || store.commitSession != model.SystemSession {
		t.Fatalf("commit calls=%d session=%q", store.commitCalls, store.commitSession)
	}
	commitErr := model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "candidate invalid")
	store.commitErr = commitErr
	if err := ds.Commit(context.Background()); err != commitErr {
		t.Fatalf("Commit error = %v", err)
	}

	if err := ds.DiscardChanges(context.Background()); err != nil {
		t.Fatalf("DiscardChanges: %v", err)
	}
	if store.discardCalls != 1 || store.discardSession != model.SystemSession {
		t.Fatalf("discard calls=%d session=%q", store.discardCalls, store.discardSession)
	}
	discardErr := errors.New("discard failed")
	store.discardErr = discardErr
	if err := ds.DiscardChanges(context.Background()); err != discardErr {
		t.Fatalf("DiscardChanges error = %v", err)
	}
}

func TestDatastoreNames(t *testing.T) {
	for _, tc := range []struct {
		in   Datastore
		want model.Datastore
	}{
		{DatastoreRunning, model.Running},
		{DatastoreCandidate, model.Candidate},
		{DatastoreStartup, model.Startup},
	} {
		got, err := tc.in.model()
		if err != nil || got != tc.want {
			t.Fatalf("%q.model() = %q, %v", tc.in, got, err)
		}
	}
	if _, err := Datastore("").model(); err == nil {
		t.Fatal("empty datastore accepted")
	}
	if got, err := JSON.model(); err != nil || got != model.EncodingJSON {
		t.Fatalf("JSON.model() = %q, %v", got, err)
	}
	if got, err := XML.model(); err != nil || got != model.EncodingXML {
		t.Fatalf("XML.model() = %q, %v", got, err)
	}
	if _, err := Encoding("").model(); err == nil {
		t.Fatal("empty encoding accepted")
	}
}
