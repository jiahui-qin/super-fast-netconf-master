package netconf

import (
	"testing"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
	"lighty-go/internal/value"
)

func buildIfaceNotification(t *testing.T, schema *model.Schema, name, adminState, eventTime string) *model.Node {
	t.Helper()
	def := schema.Notification(q(modEx, "interface-state-change"))
	if def == nil {
		t.Fatal("missing notification schema")
	}
	c := model.NewContainer(def.QName)
	c.Def = def
	for _, kv := range []struct{ local, val string }{
		{"name", name}, {"admin-state", adminState}, {"event-time", eventTime},
	} {
		leafDef := def.Child(q(modEx, kv.local))
		if leafDef == nil {
			t.Fatalf("missing notification leaf %s", kv.local)
		}
		v, err := value.Parse(schema, leafDef.Type, kv.val)
		if err != nil {
			t.Fatalf("parse %s=%q: %v", kv.local, kv.val, err)
		}
		leaf := model.NewLeaf(leafDef.QName, v)
		leaf.Def = leafDef
		c.Children[leafDef.QName] = leaf
	}
	return c
}

func readNotification(t *testing.T, c *testClient) *xmlNode {
	t.Helper()
	raw := c.readMessageT()
	root, err := parseXML(raw)
	if err != nil {
		t.Fatalf("parse notification: %v\n%s", err, raw)
	}
	if root.Local != "notification" || root.Space != xmlnsNotification {
		t.Fatalf("unexpected notification root <%s xmlns=%q>: %s", root.Local, root.Space, raw)
	}
	return root
}

func TestCreateSubscriptionAndNotifications(t *testing.T) {
	ts := startTestServer(t, nil)
	notifier := ts.svc.Events.(*fakeNotifier)
	fixed := time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)

	// c1: unfiltered chunked subscription receives YANG notifications.
	c1 := ts.newClient(t, true)
	c1.rpcExpectOK(`<create-subscription xmlns="` + xmlnsNotification + `"/>`)
	notif := buildIfaceNotification(t, ts.schema, "eth0", "up", "2026-12-25T00:00:00Z")
	notifier.Publish(model.Event{
		Kind:  model.EventNotification,
		Time:  fixed,
		QName: q(modEx, "interface-state-change"),
		Data:  notif,
	})
	n := readNotification(t, c1)
	if et := findChildLocal(n, "eventTime"); et == nil || et.Text != "2026-12-25T01:02:03Z" {
		t.Fatalf("eventTime = %+v", et)
	}
	payload := findChildNS(t, n, nsEx, "interface-state-change")
	if payload == nil {
		t.Fatalf("notification payload missing: %s", descXML(n))
	}
	if leaf := findChildNS(t, payload, nsEx, "name"); leaf == nil || leaf.Text != "eth0" {
		t.Fatalf("payload name = %+v", leaf)
	}
	if leaf := findChildNS(t, payload, nsEx, "admin-state"); leaf == nil || leaf.Text != "up" {
		t.Fatalf("payload admin-state = %+v", leaf)
	}
	// Second subscription on the same session is in-use.
	reply := c1.rpc(`<create-subscription xmlns="` + xmlnsNotification + `"/>`)
	if e := firstReplyError(t, reply); e.Tag != "in-use" || e.Type != "application" {
		t.Fatalf("second subscription error = %+v", e)
	}
	c1.closeSession()

	// c2: filtered subscription only sees matching notifications.
	c2 := ts.newClient(t, true)
	c2.rpcExpectOK(`<create-subscription xmlns="` + xmlnsNotification + `"><stream>NETCONF</stream><filter type="subtree"><interface-state-change xmlns="` + nsEx + `"><name>eth0</name></interface-state-change></filter></create-subscription>`)
	notifier.Publish(model.Event{
		Kind: model.EventNotification, Time: fixed, QName: q(modEx, "interface-state-change"),
		Data: buildIfaceNotification(t, ts.schema, "eth1", "down", "t1"),
	})
	notifier.Publish(model.Event{
		Kind: model.EventNotification, Time: fixed, QName: q(modEx, "interface-state-change"),
		Data: buildIfaceNotification(t, ts.schema, "eth0", "up", "t0"),
	})
	n = readNotification(t, c2)
	payload = findChildNS(t, n, nsEx, "interface-state-change")
	if payload == nil {
		t.Fatalf("filtered notification payload missing: %s", descXML(n))
	}
	if leaf := findChildNS(t, payload, nsEx, "name"); leaf == nil || leaf.Text != "eth0" {
		t.Fatalf("filtered notification name = %+v (eth1 was not filtered)", leaf)
	}
	c2.closeSession()

	// c3: data-change events are pushed as netconf-config-change (EOM client).
	c3 := ts.newClient(t, false)
	c3.rpcExpectOK(`<create-subscription xmlns="` + xmlnsNotification + `"><stream>NETCONF</stream></create-subscription>`)
	notifier.Publish(model.Event{
		Kind:      model.EventDataChange,
		Time:      fixed,
		Datastore: model.Running,
		Op:        model.ChangeCreated,
		Path:      model.Path{{QName: q(modEx, "system")}},
	})
	n = readNotification(t, c3)
	chg := findChildNS(t, n, xmlnsNetconfNotification, "netconf-config-change")
	if chg == nil {
		t.Fatalf("data-change notification missing: %s", descXML(n))
	}
	if ds := findChildNS(t, chg, xmlnsNetconfNotification, "datastore"); ds == nil || ds.Text != "running" {
		t.Fatalf("datastore = %+v", ds)
	}
	change := findChildNS(t, chg, xmlnsNetconfNotification, "change")
	if change == nil {
		t.Fatalf("change element missing: %s", descXML(chg))
	}
	if op := findChildNS(t, change, xmlnsNetconfNotification, "operation"); op == nil || op.Text != "create" {
		t.Fatalf("change operation = %+v", op)
	}
	if target := findChildNS(t, change, xmlnsNetconfNotification, "target"); target == nil || target.Text != "/example-system:system" {
		t.Fatalf("change target = %+v", target)
	}

	// Subscription is closed on close-session; after c3 closes every
	// subscription is gone from the notifier.
	c3.closeSession()
	waitFor(t, 2*time.Second, func() bool { return notifier.subCount() == 0 }, "all subscriptions closed")
	// Publishing after all sessions close must not block/panic.
	notifier.Publish(model.Event{Kind: model.EventNotification, QName: q(modEx, "interface-state-change")})
}

func TestCreateSubscriptionErrors(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	cases := []struct {
		xml string
		typ model.ErrorType
		tag model.ErrorTag
	}{
		{`<create-subscription xmlns="` + xmlnsNotification + `"><startTime>2020-01-01T00:00:00Z</startTime></create-subscription>`, model.ErrorTypeProtocol, model.TagOperationNotSupported},
		{`<create-subscription xmlns="` + xmlnsNotification + `"><stopTime>2020-01-01T00:00:00Z</stopTime></create-subscription>`, model.ErrorTypeProtocol, model.TagOperationNotSupported},
		{`<create-subscription xmlns="` + xmlnsNotification + `"><stream>OTHER</stream></create-subscription>`, model.ErrorTypeProtocol, model.TagInvalidValue},
		{`<create-subscription xmlns="` + xmlnsNotification + `"><filter type="xpath" select="/x"/></create-subscription>`, model.ErrorTypeProtocol, model.TagOperationNotSupported},
		{`<create-subscription xmlns="` + xmlnsNotification + `"><extra/></create-subscription>`, model.ErrorTypeApplication, model.TagUnknownElement},
	}
	for _, tc := range cases {
		reply := c.rpc(tc.xml)
		e := firstReplyError(t, reply)
		if e.Type != tc.typ || e.Tag != tc.tag {
			t.Errorf("%s: error = %s/%s, want %s/%s", tc.xml, e.Type, e.Tag, tc.typ, tc.tag)
		}
	}
	// None of the errors created a subscription; a valid request still works.
	c.rpcExpectOK(`<create-subscription xmlns="` + xmlnsNotification + `"><stream>NETCONF</stream></create-subscription>`)
	c.closeSession()

	// Events service nil -> operation-not-supported.
	ts2 := startTestServer(t, func(svc *api.Services) { svc.Events = nil })
	c2 := ts2.newClient(t, false)
	reply := c2.rpc(`<create-subscription xmlns="` + xmlnsNotification + `"/>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" {
		t.Fatalf("nil events error = %+v", e)
	}
	c2.closeSession()
}
