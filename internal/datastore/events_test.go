package datastore

import (
	"context"
	"sync"
	"testing"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func drainEvents(sub api.Subscription) []model.Event {
	var out []model.Event
	for {
		select {
		case ev, ok := <-sub.Events():
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

func waitEvent(t *testing.T, sub api.Subscription) model.Event {
	t.Helper()
	select {
	case ev := <-sub.Events():
		return ev
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
		return model.Event{}
	}
}

type captureNotifier struct {
	mu  sync.Mutex
	evs []model.Event
}

func (n *captureNotifier) Publish(ev model.Event) {
	n.mu.Lock()
	n.evs = append(n.evs, ev)
	n.mu.Unlock()
}

func (n *captureNotifier) Subscribe(buf int) api.Subscription { return nil }

func (n *captureNotifier) snapshot() []model.Event {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]model.Event(nil), n.evs...)
}

func TestEventsCreatedModifiedDeleted(t *testing.T) {
	f := newSchemaFixture()
	cap := &captureNotifier{}
	s := New(f.schema, cap)
	sub := s.Subscribe(64)
	defer sub.Close()

	// Creating system via merge emits a Created event for the whole subtree.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: f.leafLex(t, f.hostname, "router-1")})
	ev := waitEvent(t, sub)
	if ev.Kind != model.EventDataChange || ev.Datastore != model.Running || ev.Op != model.ChangeCreated {
		t.Fatalf("event = %+v", ev)
	}
	if got := ev.Path.String(); got != "/example-system:system" {
		t.Fatalf("created path = %q", got)
	}
	if ev.Old != nil || ev.New == nil || ev.New.Child(f.hostname.QName) == nil {
		t.Fatalf("created old/new = %v/%v", ev.Old, ev.New)
	}
	if cap.snapshot()[0].Path.String() != "/example-system:system" {
		t.Fatal("external notifier did not receive event")
	}

	// Modifying a leaf emits Modified with Old/New values.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "router-2")})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeModified || ev.Path.String() != "/example-system:system/example-system:hostname" {
		t.Fatalf("modified event = %+v path=%s", ev, ev.Path)
	}
	if ev.Old == nil || ev.New == nil || ev.Old.Value.Str != "router-1" || ev.New.Value.Str != "router-2" {
		t.Fatalf("modified old/new = %+v / %+v", ev.Old, ev.New)
	}

	// Creating a sibling leaf emits Created at its path only.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeCreated || ev.Path.String() != "/example-system:system/example-system:ratio" || ev.Old != nil {
		t.Fatalf("created leaf event = %+v path=%s", ev, ev.Path)
	}
	// Deleting it emits Deleted with Old.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpDelete})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeDeleted || ev.Path.String() != "/example-system:system/example-system:ratio" || ev.Old == nil || ev.New != nil {
		t.Fatalf("deleted leaf event = %+v path=%s", ev, ev.Path)
	}

	// Leaf-list creation emits Created; merging another value emits Modified
	// with the whole leaf-list node.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, f.pv(f.dns, "a"), f.pv(f.dns, "b"))})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeCreated || ev.Path.String() != "/example-system:system/example-system:dns-server" || ev.Old != nil {
		t.Fatalf("leaf-list created event = %+v path=%s", ev, ev.Path)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.dns.QName)), Op: model.OpMerge,
		Node: f.leaflist(f.dns, f.pv(f.dns, "c"))})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeModified || ev.Path.String() != "/example-system:system/example-system:dns-server" {
		t.Fatalf("leaf-list modified event = %+v path=%s", ev, ev.Path)
	}
	if len(ev.Old.Values) != 2 || len(ev.New.Values) != 3 {
		t.Fatalf("leaf-list old/new values = %v/%v", ev.Old.Values, ev.New.Values)
	}

	// Creating the list collection emits Created at the list path; adding a
	// second entry emits Created at the keyed entry path.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeCreated || ev.Path.String() != "/example-system:system/example-system:interface" {
		t.Fatalf("list created event = %+v path=%s", ev, ev.Path)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth1")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeCreated || ev.Path.String() != "/example-system:system/example-system:interface[example-system:name='eth1']" {
		t.Fatalf("entry created event = %+v path=%s", ev, ev.Path)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.mtu.QName)), Op: model.OpReplace,
		Node: f.leafLex(t, f.mtu, "2000")})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeModified || ev.Path.String() != "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu" {
		t.Fatalf("entry leaf modified event = %+v path=%s", ev, ev.Path)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpDelete})
	ev = waitEvent(t, sub)
	if ev.Op != model.ChangeDeleted || ev.Path.String() != "/example-system:system/example-system:interface[example-system:name='eth0']" || ev.Old == nil {
		t.Fatalf("entry deleted event = %+v path=%s", ev, ev.Path)
	}
	if len(drainEvents(sub)) != 0 {
		t.Fatal("unexpected extra events")
	}
}

func TestEventsReplaceOrderAndDatastores(t *testing.T) {
	f, s := newTestStore(t)
	sub := s.Subscribe(128)
	defer sub.Close()

	// Replace running emits created events for new nodes.
	tr := f.seedTree(t, "router-1", 2)
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, tr))
	evs := drainEvents(sub)
	if len(evs) == 0 {
		t.Fatal("Replace emitted no events")
	}
	for _, ev := range evs {
		if ev.Datastore != model.Running || ev.Op != model.ChangeCreated {
			t.Fatalf("unexpected replace event: %+v", ev)
		}
	}

	// Reordering list entries emits a Modified event at the list path.
	eth1 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth1"), f.leafLex(t, f.mtu, "1500"))
	eth0 := f.entry(f.ifaceList, f.leafLex(t, f.ifaceName, "eth0"), f.leafLex(t, f.mtu, "1500"))
	reordered := f.list(f.ifaceList, eth1, eth0)
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.ifaceList.QName)), Op: model.OpReplace, Node: reordered})
	evs = drainEvents(sub)
	foundOrder := false
	for _, ev := range evs {
		if ev.Op == model.ChangeModified && ev.Path.String() == "/example-system:system/example-system:interface" {
			foundOrder = true
			if ev.Old == nil || ev.New == nil {
				t.Fatal("order event missing old/new list nodes")
			}
		}
	}
	if !foundOrder {
		t.Fatalf("no list order event in %v", evs)
	}

	// Candidate edits emit events with Datastore=Candidate.
	wantNoErr(t, s.CopyConfig(context.Background(), model.SystemSession, model.Running, model.Candidate))
	drainEvents(sub)
	wantNoErr(t, s.Edit(context.Background(), model.SystemSession, model.Candidate,
		[]model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "cand")}}, api.EditOptions{}))
	ev := waitEvent(t, sub)
	if ev.Datastore != model.Candidate || ev.Op != model.ChangeModified || ev.Path.String() != "/example-system:system/example-system:hostname" {
		t.Fatalf("candidate event = %+v path=%s", ev, ev.Path)
	}
	drainEvents(sub)

	// Commit emits Modified on running.
	wantNoErr(t, s.Commit(context.Background(), model.SessionID("1")))
	ev = waitEvent(t, sub)
	if ev.Datastore != model.Running || ev.Op != model.ChangeModified || ev.New.Value.Str != "cand" {
		t.Fatalf("commit event = %+v", ev)
	}
	drainEvents(sub)

	// Discard with a candidate change emits Candidate events reverting it.
	wantNoErr(t, s.Edit(context.Background(), model.SessionID("1"), model.Candidate,
		[]model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "discard-me")}}, api.EditOptions{}))
	drainEvents(sub)
	wantNoErr(t, s.DiscardChanges(context.Background(), model.SessionID("1")))
	evs = drainEvents(sub)
	if len(evs) != 1 || evs[0].Datastore != model.Candidate || evs[0].Op != model.ChangeModified || evs[0].New.Value.Str != "cand" {
		t.Fatalf("discard events = %+v", evs)
	}

	// Clear startup after copy emits Deleted events with Datastore=Startup.
	wantNoErr(t, s.CopyConfig(context.Background(), model.SystemSession, model.Running, model.Startup))
	drainEvents(sub)
	wantNoErr(t, s.Clear(context.Background(), model.SystemSession, model.Startup))
	evs = drainEvents(sub)
	if len(evs) == 0 {
		t.Fatal("Clear startup emitted no events")
	}
	for _, ev := range evs {
		if ev.Datastore != model.Startup || ev.Op != model.ChangeDeleted {
			t.Fatalf("clear startup event = %+v", ev)
		}
	}
}

func TestNoEventsOnFailureOrTestOnly(t *testing.T) {
	f := newSchemaFixture()
	cap := &captureNotifier{}
	s := New(f.schema, cap)
	sub := s.Subscribe(64)
	defer sub.Close()
	wantNoErr(t, s.Replace(context.Background(), model.SystemSession, model.Running, f.seedTree(t, "router-1", 1)))
	wantNoErr(t, s.CopyConfig(context.Background(), model.SystemSession, model.Running, model.Candidate))
	drainEvents(sub)
	cap.mu.Lock()
	cap.evs = nil
	cap.mu.Unlock()

	// Edit failure: validation, delete missing.
	wantTag(t, editRunning(t, s,
		model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafRaw(f.hostname, model.StringValue("bad name!"))}), model.TagInvalidValue)
	wantTag(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpDelete}), model.TagDataMissing)
	// TestOnly edit does not emit events.
	wantNoErr(t, s.Edit(context.Background(), model.SystemSession, model.Running,
		[]model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "test")}}, api.EditOptions{TestOnly: true}))
	// Remove missing target is a successful no-op with no events.
	wantNoErr(t, editRunning(t, s, model.Edit{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpRemove}))
	// CopyConfig src==dst no events; Commit with no candidate change no events;
	// Discard with candidate==running no events; Clear startup when already
	// empty no events (uses the same empty snapshot pointer).
	wantNoErr(t, s.CopyConfig(context.Background(), model.SystemSession, model.Running, model.Running))
	wantNoErr(t, s.DiscardChanges(context.Background(), model.SystemSession))
	wantNoErr(t, s.Commit(context.Background(), model.SystemSession))
	wantNoErr(t, s.Clear(context.Background(), model.SystemSession, model.Startup))

	if got := drainEvents(sub); len(got) != 0 {
		t.Fatalf("internal subscription got events: %+v", got)
	}
	if got := cap.snapshot(); len(got) != 0 {
		t.Fatalf("external notifier got events: %+v", got)
	}
}

func TestPathFilteredSubscriptions(t *testing.T) {
	f, s := newTestStore(t)
	all := s.Subscribe(64)
	ifaceSub := s.SubscribePath(f.sysPath(step(f.ifaceList.QName)), 64)
	eth0Path := f.sysPath(f.ifaceStep("eth0"))
	eth0Sub := s.SubscribePath(eth0Path, 64)
	hostSub := s.SubscribePath(f.sysPath(step(f.hostname.QName)), 64)
	defer all.Close()
	defer ifaceSub.Close()
	defer eth0Sub.Close()
	defer hostSub.Close()

	// Create system+hostname: event path /system is an ancestor of every
	// subscription, so all of them observe the change.
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: f.leafLex(t, f.hostname, "router-1")})
	if len(drainEvents(all)) != 1 || len(drainEvents(hostSub)) != 1 || len(drainEvents(ifaceSub)) != 1 || len(drainEvents(eth0Sub)) != 1 {
		t.Fatal("ancestor system creation event did not reach every subscription")
	}

	// Hostname change matches all + hostSub only (not interface subs).
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "router-2")})
	if len(drainEvents(all)) != 1 {
		t.Fatal("all missed hostname event")
	}
	if len(drainEvents(hostSub)) != 1 {
		t.Fatal("hostSub missed hostname event")
	}
	if len(drainEvents(ifaceSub)) != 0 || len(drainEvents(eth0Sub)) != 0 {
		t.Fatal("interface subscriptions received unrelated hostname event")
	}

	// Creating the list itself with eth0 emits Created at the collection path,
	// observed by both interface subscriptions.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))})
	if got := drainEvents(ifaceSub); len(got) != 1 || got[0].Path.String() != "/example-system:system/example-system:interface" {
		t.Fatalf("ifaceSub list creation events = %+v", got)
	}
	if got := drainEvents(eth0Sub); len(got) != 1 || got[0].Path.String() != "/example-system:system/example-system:interface" {
		t.Fatalf("eth0Sub list creation events = %+v", got)
	}
	drainEvents(all)

	// Create eth1 -> ifaceSub only; eth0Sub keys do not match eth1.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth1")), Op: model.OpMerge,
		Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))})
	if got := drainEvents(ifaceSub); len(got) != 1 || got[0].Path.String() != "/example-system:system/example-system:interface[example-system:name='eth1']" {
		t.Fatalf("ifaceSub eth1 create events = %+v", got)
	}
	if got := drainEvents(eth0Sub); len(got) != 0 {
		t.Fatalf("eth0Sub received eth1 event: %+v", got)
	}
	if got := drainEvents(hostSub); len(got) != 0 {
		t.Fatalf("hostSub got interface event: %+v", got)
	}
	drainEvents(all)

	// Modify eth1 mtu -> ifaceSub only.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth1"), step(f.mtu.QName)), Op: model.OpReplace, Node: f.leafLex(t, f.mtu, "9000")})
	if got := drainEvents(ifaceSub); len(got) != 1 || !containsPath(got, "/example-system:system/example-system:interface[example-system:name='eth1']/example-system:mtu") {
		t.Fatalf("ifaceSub eth1 mtu events = %+v", got)
	}
	if got := drainEvents(eth0Sub); len(got) != 0 {
		t.Fatalf("eth0Sub got eth1 event: %+v", got)
	}
	drainEvents(all)

	// Modify eth0 mtu -> eth0Sub + ifaceSub.
	mustEdit(t, s, model.Edit{Path: f.sysPath(f.ifaceStep("eth0"), step(f.mtu.QName)), Op: model.OpReplace, Node: f.leafLex(t, f.mtu, "9000")})
	if got := drainEvents(eth0Sub); len(got) != 1 || !containsPath(got, "/example-system:system/example-system:interface[example-system:name='eth0']/example-system:mtu") {
		t.Fatalf("eth0Sub eth0 mtu events = %+v", got)
	}
	drainEvents(ifaceSub)
	drainEvents(all)
}

func containsPath(evs []model.Event, want string) bool {
	for _, ev := range evs {
		if ev.Path.String() == want {
			return true
		}
	}
	return false
}

func TestSubscriptionSlowConsumerNeverBlocksWriter(t *testing.T) {
	f, s := newTestStore(t)
	// Buffer 1 and never read until after many writes.
	sub := s.Subscribe(1)
	defer sub.Close()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 500; i++ {
			name := "router-1"
			if i%2 == 0 {
				name = "router-2"
			}
			if err := s.Edit(context.Background(), model.SystemSession, model.Running,
				[]model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, name)}}, api.EditOptions{}); err != nil {
				t.Errorf("Edit %d: %v", i, err)
				break
			}
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("writes blocked on slow subscriber")
	}
	// At most buffer capacity events are queued for the slow consumer.
	got := drainEvents(sub)
	if len(got) > 1 {
		t.Fatalf("slow subscription buffered %d events, want <= 1", len(got))
	}
	// Close is idempotent; no events are delivered after close.
	sub.Close()
	sub.Close()
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "after-close")})
	if ev, ok := <-sub.Events(); ok {
		t.Fatalf("received event after Close: %+v", ev)
	}
}

func TestEventNewIsImmutableSnapshot(t *testing.T) {
	f, s := newTestStore(t)
	sub := s.Subscribe(16)
	defer sub.Close()
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Node: f.leafLex(t, f.hostname, "router-1")})
	ev := waitEvent(t, sub)
	sys := ev.New
	if sys == nil || sys.Child(f.hostname.QName).Value.Str != "router-1" {
		t.Fatalf("event snapshot = %+v", sys)
	}
	mustEdit(t, s, model.Edit{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "router-2")})
	if got := sys.Child(f.hostname.QName).Value.Str; got != "router-1" {
		t.Fatalf("old event snapshot mutated: %q", got)
	}
}
