package netconf

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

const (
	modEx  = "example-system"
	nsEx   = "urn:example:yang:example-system"
	modMon = "ietf-netconf-monitoring"
	nsMon  = "urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring"
)

func q(mod, name string) model.QName { return model.QName{Module: mod, Name: name} }

func strType() *model.Type { return &model.Type{Kind: model.TypeString} }
func uint16Type() *model.Type {
	return &model.Type{Kind: model.TypeUint16, Ranges: []model.Range{{Min: "1", Max: "9216"}}}
}
func boolType() *model.Type { return &model.Type{Kind: model.TypeBoolean} }
func enumType() *model.Type {
	return &model.Type{Kind: model.TypeEnumeration, Enums: []model.Enum{{Name: "up"}, {Name: "down"}, {Name: "testing"}}}
}

func mustValue(t *testing.T, schema *model.Schema, typ *model.Type, lex string) model.Value {
	t.Helper()
	v, err := value.Parse(schema, typ, lex)
	if err != nil {
		t.Fatalf("value.Parse(%q): %v", lex, err)
	}
	return v
}

// testSchema builds a compact schema covering containers, lists with keys,
// leaf-lists, RPCs, actions, notifications, a monitoring module for get-schema
// and a config-false state container.
func testSchema() *model.Schema {
	hostname := &model.SchemaNode{QName: q(modEx, "hostname"), Kind: model.SchemaLeaf, Config: true, Mandatory: true, Type: strType()}
	mtu := &model.SchemaNode{QName: q(modEx, "mtu"), Kind: model.SchemaLeaf, Config: true, Type: uint16Type()}
	dns := &model.SchemaNode{QName: q(modEx, "dns-server"), Kind: model.SchemaLeafList, Config: true, Type: strType(), OrderedBy: model.OrderedByUser}
	name := &model.SchemaNode{QName: q(modEx, "name"), Kind: model.SchemaLeaf, Config: true, Mandatory: true, Type: strType()}
	ifaceMtu := &model.SchemaNode{QName: q(modEx, "mtu"), Kind: model.SchemaLeaf, Config: true, Type: uint16Type()}
	admin := &model.SchemaNode{QName: q(modEx, "admin-state"), Kind: model.SchemaLeaf, Config: true, Type: enumType()}
	enabled := &model.SchemaNode{QName: q(modEx, "enabled"), Kind: model.SchemaLeaf, Config: true, Type: boolType()}
	tag := &model.SchemaNode{QName: q(modEx, "tag"), Kind: model.SchemaLeafList, Config: true, Type: strType()}

	pingOutLeaf := &model.SchemaNode{QName: q(modEx, "result"), Kind: model.SchemaLeaf, Config: true, Type: strType()}
	pingOut := &model.SchemaNode{
		QName: q(modEx, "output"), Kind: model.SchemaOutput,
		Children:   []*model.SchemaNode{pingOutLeaf},
		ChildIndex: map[model.QName]*model.SchemaNode{pingOutLeaf.QName: pingOutLeaf},
	}
	ping := &model.SchemaNode{
		QName: q(modEx, "ping"), Kind: model.SchemaAction,
		Children:   []*model.SchemaNode{pingOut},
		ChildIndex: map[model.QName]*model.SchemaNode{},
	}
	pingOut.Parent = ping

	iface := &model.SchemaNode{
		QName: q(modEx, "interface"), Kind: model.SchemaList, Config: true,
		Keys:       []model.QName{name.QName},
		Children:   []*model.SchemaNode{name, ifaceMtu, admin, enabled, tag},
		ChildIndex: map[model.QName]*model.SchemaNode{name.QName: name, ifaceMtu.QName: ifaceMtu, admin.QName: admin, enabled.QName: enabled, tag.QName: tag},
		Actions:    []*model.SchemaNode{ping},
	}
	name.Parent, ifaceMtu.Parent, admin.Parent, enabled.Parent, tag.Parent = iface, iface, iface, iface, iface
	ping.Parent = iface

	system := &model.SchemaNode{
		QName: q(modEx, "system"), Kind: model.SchemaContainer, Config: true, Presence: true,
		Children:   []*model.SchemaNode{hostname, mtu, dns, iface},
		ChildIndex: map[model.QName]*model.SchemaNode{hostname.QName: hostname, mtu.QName: mtu, dns.QName: dns, iface.QName: iface},
	}
	hostname.Parent, mtu.Parent, dns.Parent, iface.Parent = system, system, system, system

	stateLeaf := &model.SchemaNode{QName: q(modMon, "module-set-id"), Kind: model.SchemaLeaf, Config: false, Type: strType()}
	netconfState := &model.SchemaNode{
		QName: q(modMon, "netconf-state"), Kind: model.SchemaContainer, Config: false,
		Children:   []*model.SchemaNode{stateLeaf},
		ChildIndex: map[model.QName]*model.SchemaNode{stateLeaf.QName: stateLeaf},
	}
	stateLeaf.Parent = netconfState

	resetInLeaf := &model.SchemaNode{QName: q(modEx, "name"), Kind: model.SchemaLeaf, Config: true, Mandatory: true, Type: strType()}
	resetIn := &model.SchemaNode{
		QName: q(modEx, "input"), Kind: model.SchemaInput,
		Children:   []*model.SchemaNode{resetInLeaf},
		ChildIndex: map[model.QName]*model.SchemaNode{resetInLeaf.QName: resetInLeaf},
	}
	resetOutLeaf := &model.SchemaNode{QName: q(modEx, "result"), Kind: model.SchemaLeaf, Config: true, Type: strType()}
	resetOut := &model.SchemaNode{
		QName: q(modEx, "output"), Kind: model.SchemaOutput,
		Children:   []*model.SchemaNode{resetOutLeaf},
		ChildIndex: map[model.QName]*model.SchemaNode{resetOutLeaf.QName: resetOutLeaf},
	}
	reset := &model.SchemaNode{
		QName: q(modEx, "reset-interface"), Kind: model.SchemaRPC,
		Children:   []*model.SchemaNode{resetIn, resetOut},
		ChildIndex: resetIn.ChildIndex,
	}
	resetIn.Parent, resetOut.Parent, resetInLeaf.Parent, resetOutLeaf.Parent = reset, reset, resetIn, resetOut

	notifName := &model.SchemaNode{QName: q(modEx, "name"), Kind: model.SchemaLeaf, Config: false, Type: strType()}
	notifAdmin := &model.SchemaNode{QName: q(modEx, "admin-state"), Kind: model.SchemaLeaf, Config: false, Type: enumType()}
	notifTime := &model.SchemaNode{QName: q(modEx, "event-time"), Kind: model.SchemaLeaf, Config: false, Type: strType()}
	notif := &model.SchemaNode{
		QName: q(modEx, "interface-state-change"), Kind: model.SchemaNotification,
		Children: []*model.SchemaNode{notifName, notifAdmin, notifTime},
		ChildIndex: map[model.QName]*model.SchemaNode{
			notifName.QName: notifName, notifAdmin.QName: notifAdmin, notifTime.QName: notifTime,
		},
	}
	notifName.Parent, notifAdmin.Parent, notifTime.Parent = notif, notif, notif

	mod1 := &model.Module{
		Name: modEx, Revision: "2026-12-25", Namespace: nsEx, Prefix: "exsys", YangVersion: "1.1",
		Source: "module example-system {\n  namespace \"urn:example:yang:example-system\";\n}\n",
	}
	mod2 := &model.Module{
		Name: modMon, Revision: "2010-10-04", Namespace: nsMon, Prefix: "ncm", YangVersion: "1.0",
		Source: "module ietf-netconf-monitoring {\n  namespace \"urn:ietf:params:xml:ns:yang:ietf-netconf-monitoring\";\n}\n",
	}
	return &model.Schema{
		Modules:           []*model.Module{mod1, mod2},
		ModuleIndex:       map[string]*model.Module{modEx: mod1, modMon: mod2},
		Data:              []*model.SchemaNode{system, netconfState},
		DataIndex:         map[model.QName]*model.SchemaNode{system.QName: system, netconfState.QName: netconfState},
		RPCs:              []*model.SchemaNode{reset},
		RPCIndex:          map[model.QName]*model.SchemaNode{reset.QName: reset},
		Notifications:     []*model.SchemaNode{notif},
		NotificationIndex: map[model.QName]*model.SchemaNode{notif.QName: notif},
	}
}

// --- fake datastore ---

type editCall struct {
	session model.SessionID
	ds      model.Datastore
	edits   []model.Edit
	opts    api.EditOptions
}

type lockCall struct {
	session model.SessionID
	ds      model.Datastore
}

type copyCall struct {
	session  model.SessionID
	src, dst model.Datastore
}

type replaceCall struct {
	session model.SessionID
	ds      model.Datastore
	tree    *model.Tree
}

type fakeStore struct {
	mu sync.Mutex

	snapshots map[model.Datastore]*model.Tree
	locks     map[model.Datastore]model.SessionID

	snapshotErr error
	editErr     error
	replaceErr  error
	clearErr    error
	copyErr     error
	commitErr   error
	discardErr  error
	validateErr error
	lockErr     error
	unlockErr   error

	edits     []editCall
	replaces  []replaceCall
	clears    []model.Datastore
	copies    []copyCall
	commits   []model.SessionID
	discards  []model.SessionID
	validates []model.Datastore
	lockCalls []lockCall
	unlocks   []lockCall
	releases  []model.SessionID

	// onEdit optionally applies edits to the target snapshot after recording.
	onEdit func(session model.SessionID, ds model.Datastore, edits []model.Edit)
	// editHook, when set, is called for each Edit call (after recording) and
	// can fail individual calls (continue-on-error tests).
	editHook func(call editCall, callIndex int) error
}

var _ api.DataStore = (*fakeStore)(nil)

func newFakeStore() *fakeStore {
	return &fakeStore{
		snapshots: map[model.Datastore]*model.Tree{
			model.Running:   model.NewTree(),
			model.Candidate: model.NewTree(),
			model.Startup:   model.NewTree(),
		},
		locks: make(map[model.Datastore]model.SessionID),
	}
}

func (s *fakeStore) lockDenied(ds model.Datastore, owner model.SessionID) error {
	return model.NewError(model.ErrorTypeApplication, model.TagLockDenied,
		fmt.Sprintf("datastore %s is locked by session %s", ds, owner)).
		WithInfo(model.InfoSessionID, string(owner))
}

func (s *fakeStore) checkLockLocked(session model.SessionID, ds model.Datastore) error {
	if session == model.SystemSession {
		return nil
	}
	if owner, ok := s.locks[ds]; ok && owner != session {
		return s.lockDenied(ds, owner)
	}
	return nil
}

func (s *fakeStore) Snapshot(ds model.Datastore) (*model.Tree, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.snapshotErr != nil {
		return nil, s.snapshotErr
	}
	if !ds.Valid() {
		return nil, model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "invalid datastore")
	}
	t := s.snapshots[ds]
	if t == nil {
		return model.NewTree(), nil
	}
	return t, nil
}

func (s *fakeStore) Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts api.EditOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, ds); err != nil {
		return err
	}
	call := editCall{session: session, ds: ds, edits: edits, opts: opts}
	s.edits = append(s.edits, call)
	if s.editHook != nil {
		if err := s.editHook(call, len(s.edits)-1); err != nil {
			return err
		}
	}
	if s.editErr != nil {
		return s.editErr
	}
	if s.onEdit != nil {
		s.onEdit(session, ds, edits)
	}
	return nil
}

func (s *fakeStore) Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, ds); err != nil {
		return err
	}
	s.replaces = append(s.replaces, replaceCall{session: session, ds: ds, tree: tree})
	return s.replaceErr
}

func (s *fakeStore) Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, ds); err != nil {
		return err
	}
	s.clears = append(s.clears, ds)
	return s.clearErr
}

func (s *fakeStore) CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, dst); err != nil {
		return err
	}
	s.copies = append(s.copies, copyCall{session: session, src: src, dst: dst})
	return s.copyErr
}

func (s *fakeStore) Commit(ctx context.Context, session model.SessionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, model.Candidate); err != nil {
		return err
	}
	if err := s.checkLockLocked(session, model.Running); err != nil {
		return err
	}
	s.commits = append(s.commits, session)
	return s.commitErr
}

func (s *fakeStore) DiscardChanges(ctx context.Context, session model.SessionID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkLockLocked(session, model.Candidate); err != nil {
		return err
	}
	s.discards = append(s.discards, session)
	return s.discardErr
}

func (s *fakeStore) Validate(ctx context.Context, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.validates = append(s.validates, ds)
	return s.validateErr
}

func (s *fakeStore) Lock(session model.SessionID, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lockCalls = append(s.lockCalls, lockCall{session: session, ds: ds})
	if s.lockErr != nil {
		return s.lockErr
	}
	if session == model.SystemSession {
		return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "system session cannot lock")
	}
	if owner, ok := s.locks[ds]; ok {
		if owner == session {
			return nil
		}
		return s.lockDenied(ds, owner)
	}
	s.locks[ds] = session
	return nil
}

func (s *fakeStore) Unlock(session model.SessionID, ds model.Datastore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unlocks = append(s.unlocks, lockCall{session: session, ds: ds})
	if s.unlockErr != nil {
		return s.unlockErr
	}
	owner, ok := s.locks[ds]
	if !ok || owner != session {
		return model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported, "datastore is not locked by this session")
	}
	delete(s.locks, ds)
	return nil
}

func (s *fakeStore) ReleaseSession(session model.SessionID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases = append(s.releases, session)
	for ds, owner := range s.locks {
		if owner == session {
			delete(s.locks, ds)
		}
	}
}

func (s *fakeStore) lockOwner(ds model.Datastore) (model.SessionID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	owner, ok := s.locks[ds]
	return owner, ok
}

func (s *fakeStore) editCalls() []editCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]editCall(nil), s.edits...)
}

func (s *fakeStore) releaseCalls() []model.SessionID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.SessionID(nil), s.releases...)
}

func (s *fakeStore) replaceCalls() []replaceCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]replaceCall(nil), s.replaces...)
}

func (s *fakeStore) copyCalls() []copyCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]copyCall(nil), s.copies...)
}

func (s *fakeStore) clearCalls() []model.Datastore {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.Datastore(nil), s.clears...)
}

func (s *fakeStore) commitCalls() []model.SessionID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.SessionID(nil), s.commits...)
}

func (s *fakeStore) discardCalls() []model.SessionID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.SessionID(nil), s.discards...)
}

func (s *fakeStore) validateCalls() []model.Datastore {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.Datastore(nil), s.validates...)
}

func (s *fakeStore) unlockCalls() []lockCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]lockCall(nil), s.unlocks...)
}

// --- fake state provider / auth / notifier ---

type fakeState struct{ tree *model.Tree }

func (f fakeState) State() *model.Tree { return f.tree }

type fakeAuth struct {
	user, pass string
}

func (a fakeAuth) Authenticate(user, pass string) bool { return user == a.user && pass == a.pass }

type fakeNotifier struct {
	mu   sync.RWMutex
	subs map[*fakeSub]struct{}
}

func newFakeNotifier() *fakeNotifier { return &fakeNotifier{subs: make(map[*fakeSub]struct{})} }

func (n *fakeNotifier) Publish(ev model.Event) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	for sub := range n.subs {
		select {
		case sub.ch <- ev:
		default:
		}
	}
}

func (n *fakeNotifier) subCount() int {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return len(n.subs)
}

func (n *fakeNotifier) Subscribe(buf int) api.Subscription {
	if buf <= 0 {
		buf = 256
	}
	sub := &fakeSub{ch: make(chan model.Event, buf), bus: n}
	n.mu.Lock()
	n.subs[sub] = struct{}{}
	n.mu.Unlock()
	return sub
}

type fakeSub struct {
	ch   chan model.Event
	bus  *fakeNotifier
	once sync.Once
}

func (s *fakeSub) Events() <-chan model.Event { return s.ch }

func (s *fakeSub) Close() {
	s.once.Do(func() {
		s.bus.mu.Lock()
		delete(s.bus.subs, s)
		close(s.ch)
		s.bus.mu.Unlock()
	})
}

type fakeRPC struct {
	mu      sync.Mutex
	rpcs    map[model.QName]api.RPCHandler
	actions map[model.QName]api.RPCHandler
	calls   []string
}

func newFakeRPC() *fakeRPC {
	return &fakeRPC{rpcs: map[model.QName]api.RPCHandler{}, actions: map[model.QName]api.RPCHandler{}}
}

func (r *fakeRPC) RegisterRPC(q model.QName, h api.RPCHandler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rpcs[q] != nil {
		return fmt.Errorf("duplicate rpc %s", q)
	}
	r.rpcs[q] = h
	return nil
}
func (r *fakeRPC) overrideRPC(q model.QName, h api.RPCHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rpcs[q] = h
}

func (r *fakeRPC) overrideAction(q model.QName, h api.RPCHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.actions[q] = h
}

func (r *fakeRPC) RegisterAction(q model.QName, h api.RPCHandler) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.actions[q] != nil {
		return fmt.Errorf("duplicate action %s", q)
	}
	r.actions[q] = h
	return nil
}
func (r *fakeRPC) InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.Lock()
	h := r.rpcs[q]
	r.calls = append(r.calls, "rpc:"+q.String())
	r.mu.Unlock()
	if h == nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported, "unregistered rpc "+q.String())
	}
	return h(ctx, nil, input)
}
func (r *fakeRPC) InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error) {
	r.mu.Lock()
	h := r.actions[q]
	r.calls = append(r.calls, "action:"+q.String()+":"+target.String())
	r.mu.Unlock()
	if h == nil {
		return nil, model.NewError(model.ErrorTypeProtocol, model.TagOperationNotSupported, "unregistered action "+q.String())
	}
	return h(ctx, target, input)
}

func stateTree(t *testing.T, schema *model.Schema) *model.Tree {
	t.Helper()
	def := schema.RootData(q(modMon, "netconf-state"))
	if def == nil {
		t.Fatal("missing netconf-state schema")
	}
	leafDef := def.Child(q(modMon, "module-set-id"))
	leaf := model.NewLeaf(leafDef.QName, model.StringValue("ms-1"))
	leaf.Def = leafDef
	cont := model.NewContainer(def.QName)
	cont.Def = def
	cont.Children[leaf.QName] = leaf
	tree := model.NewTree()
	tree.Root.Children[cont.QName] = cont
	return tree
}
