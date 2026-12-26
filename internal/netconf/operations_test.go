package netconf

import (
	"testing"

	"lighty-go/internal/model"
)

func TestEditConfigMergeReplaceAndNone(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)

	// default merge.
	c.rpcExpectOK(`<edit-config><target><running/></target><config><system xmlns="` + nsEx + `"><hostname>r1</hostname></system></config></edit-config>`)
	calls := ts.store.editCalls()
	if len(calls) != 1 {
		t.Fatalf("merge edit calls = %d", len(calls))
	}
	call := calls[0]
	if call.ds != model.Running || call.session != model.SessionID(c.sessionID) || call.opts.TestOnly {
		t.Fatalf("merge call = %+v", call)
	}
	if len(call.edits) != 1 || call.edits[0].Op != model.OpMerge {
		t.Fatalf("merge edits = %+v", call.edits)
	}
	sys := call.edits[0].Node
	if sys == nil || sys.QName != q(modEx, "system") || sys.Children[q(modEx, "hostname")] == nil ||
		sys.Children[q(modEx, "hostname")].Value.Str != "r1" {
		t.Fatalf("merge payload = %+v", sys)
	}

	// default replace.
	c.rpcExpectOK(`<edit-config><target><candidate/></target><default-operation>replace</default-operation><config><system xmlns="` + nsEx + `"><hostname>r2</hostname></system></config></edit-config>`)
	calls = ts.store.editCalls()
	call = calls[len(calls)-1]
	if call.ds != model.Candidate || len(call.edits) != 1 || call.edits[0].Op != model.OpReplace {
		t.Fatalf("replace call = %+v", call)
	}

	// default-operation none: only explicit nc:operation nodes take effect.
	c.rpcExpectOK(`<edit-config><target><running/></target><default-operation>none</default-operation><config><system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `"><hostname nc:operation="replace">r3</hostname><mtu>1500</mtu></system></config></edit-config>`)
	calls = ts.store.editCalls()
	call = calls[len(calls)-1]
	if len(call.edits) != 1 {
		t.Fatalf("none edits = %+v", call.edits)
	}
	wantPath := model.Path{{QName: q(modEx, "system")}, {QName: q(modEx, "hostname")}}
	if !call.edits[0].Path.Equal(wantPath) || call.edits[0].Op != model.OpReplace || call.edits[0].Node.Value.Str != "r3" {
		t.Fatalf("none edit = path %s op %s val %q", call.edits[0].Path, call.edits[0].Op, call.edits[0].Node.Value.Str)
	}

	// Explicit create/delete/remove attributes survive into the payload (merge).
	c.rpcExpectOK(`<edit-config><target><running/></target><config><system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `"><hostname nc:operation="create">new</hostname><mtu nc:operation="remove">1</mtu></system></config></edit-config>`)
	calls = ts.store.editCalls()
	call = calls[len(calls)-1]
	sys = call.edits[0].Node
	if got := sys.Children[q(modEx, "hostname")].Op; got != model.OpCreate {
		t.Fatalf("hostname op = %s, want create", got)
	}
	if got := sys.Children[q(modEx, "mtu")].Op; got != model.OpRemove {
		t.Fatalf("mtu op = %s, want remove", got)
	}

	// Leaf-list per-value nc:operation aggregates into Values + ValueOps under none.
	c.rpcExpectOK(`<edit-config><target><running/></target><default-operation>none</default-operation><config><system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `"><dns-server nc:operation="delete">old</dns-server><dns-server>new</dns-server></system></config></edit-config>`)
	calls = ts.store.editCalls()
	call = calls[len(calls)-1]
	if len(call.edits) != 1 {
		t.Fatalf("leaf-list none edits = %+v", call.edits)
	}
	ed := call.edits[0]
	wantLLPath := model.Path{{QName: q(modEx, "system")}, {QName: q(modEx, "dns-server")}}
	if !ed.Path.Equal(wantLLPath) || ed.Op != model.OpMerge {
		t.Fatalf("leaf-list edit = path %s op %s", ed.Path, ed.Op)
	}
	ll := ed.Node
	if ll.Kind != model.NodeLeafList || len(ll.Values) != 2 || ll.Values[0].Str != "old" || ll.Values[1].Str != "new" {
		t.Fatalf("leaf-list payload = %+v", ll)
	}
	if len(ll.ValueOps) != 2 || ll.ValueOps[0] != model.OpDelete || ll.ValueOps[1] != model.OpNone || ll.Op != model.OpNone {
		t.Fatalf("leaf-list ValueOps = %v op=%s", ll.ValueOps, ll.Op)
	}

	c.closeSession()
}

func TestEditConfigTestOptionAndErrorOption(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)

	// test-only passes TestOnly through.
	c.rpcExpectOK(`<edit-config><target><running/></target><test-option>test-only</test-option><config><system xmlns="` + nsEx + `"><hostname>r1</hostname></system></config></edit-config>`)
	calls := ts.store.editCalls()
	if len(calls) != 1 || !calls[0].opts.TestOnly {
		t.Fatalf("test-only call = %+v", calls)
	}
	// default test-then-set does not set TestOnly.
	c.rpcExpectOK(`<edit-config><target><running/></target><test-option>test-then-set</test-option><config><system xmlns="` + nsEx + `"><hostname>r1</hostname></system></config></edit-config>`)
	calls = ts.store.editCalls()
	if calls[len(calls)-1].opts.TestOnly {
		t.Fatal("test-then-set set TestOnly")
	}

	// test-option=set is rejected (MVP).
	before := len(ts.store.editCalls())
	reply := c.rpc(`<edit-config><target><running/></target><test-option>set</test-option><config><system xmlns="` + nsEx + `"><hostname>r1</hostname></system></config></edit-config>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" || e.Type != "protocol" {
		t.Fatalf("test-option=set error = %+v", e)
	}
	if len(ts.store.editCalls()) != before {
		t.Fatal("test-option=set reached datastore")
	}

	// rollback-on-error: single atomic Edit call; store error propagated.
	ts.store.editErr = model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "transaction failed")
	reply = c.rpc(`<edit-config><target><running/></target><error-option>rollback-on-error</error-option><config><system xmlns="` + nsEx + `"><hostname>r1</hostname></system></config></edit-config>`)
	if e := firstReplyError(t, reply); e.Tag != "invalid-value" || e.Message != "transaction failed" || e.Type != "application" {
		t.Fatalf("rollback error = %+v", e)
	}
	calls = ts.store.editCalls()
	if len(calls)-before != 1 {
		t.Fatalf("rollback-on-error called Edit %d times, want 1", len(calls)-before)
	}
	ts.store.editErr = nil

	// continue-on-error: sequential per-edit calls; first fails, second applies; one rpc-error returned.
	before = len(ts.store.editCalls())
	ts.store.editHook = func(call editCall, idx int) error {
		if idx == before {
			return model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "first edit failed")
		}
		return nil
	}
	reply = c.rpc(`<edit-config><target><running/></target><default-operation>none</default-operation><error-option>continue-on-error</error-option><config><system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `"><hostname nc:operation="replace">a</hostname><mtu nc:operation="delete">1</mtu></system></config></edit-config>`)
	errs := replyErrors(reply)
	if len(errs) != 1 || errs[0].Tag != "invalid-value" || errs[0].Message != "first edit failed" {
		t.Fatalf("continue-on-error errors = %+v", errs)
	}
	calls = ts.store.editCalls()
	if len(calls)-before != 2 {
		t.Fatalf("continue-on-error calls = %d, want 2", len(calls)-before)
	}
	if calls[before].edits[0].Node.QName != q(modEx, "hostname") || calls[before+1].edits[0].Node.QName != q(modEx, "mtu") {
		t.Fatalf("continue-on-error edit order = %q, %q",
			calls[before].edits[0].Node.QName, calls[before+1].edits[0].Node.QName)
	}
	ts.store.editHook = nil

	// Invalid options.
	for _, op := range []struct {
		xml string
		tag model.ErrorTag
	}{
		{`<edit-config><target><running/></target><default-operation>bogus</default-operation><config/></edit-config>`, "invalid-value"},
		{`<edit-config><target><running/></target><test-option>bogus</test-option><config/></edit-config>`, "invalid-value"},
		{`<edit-config><target><running/></target><error-option>bogus</error-option><config/></edit-config>`, "invalid-value"},
		{`<edit-config><target><running/></target></edit-config>`, "missing-element"},
		{`<edit-config><target><running/></target><url>file:///tmp/x</url></edit-config>`, "operation-not-supported"},
		{`<edit-config><config/></edit-config>`, "missing-element"},
		{`<edit-config><target><bogus/></target><config/></edit-config>`, "invalid-value"},
		{`<edit-config><target><running/></target><config><system xmlns="` + nsEx + `"><nope/></system></config></edit-config>`, "unknown-element"},
	} {
		reply := c.rpc(op.xml)
		if e := firstReplyError(t, reply); e.Tag != op.tag {
			t.Errorf("edit-config %s: error = %+v, want tag %s", op.xml, e, op.tag)
		}
	}
	c.closeSession()
}

func TestCopyConfigDeleteConfig(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)

	// copy-config inline <config> -> Replace.
	c.rpcExpectOK(`<copy-config><target><startup/></target><source><config><system xmlns="` + nsEx + `"><hostname>s1</hostname></system></config></source></copy-config>`)
	reps := ts.store.replaceCalls()
	if len(reps) != 1 || reps[0].ds != model.Startup || reps[0].session != model.SessionID(c.sessionID) {
		t.Fatalf("replace calls = %+v", reps)
	}
	sys := reps[0].tree.Root.Children[q(modEx, "system")]
	if sys == nil || sys.Children[q(modEx, "hostname")].Value.Str != "s1" {
		t.Fatalf("replace tree = %+v", reps[0].tree)
	}

	// copy-config running -> candidate uses CopyConfig.
	c.rpcExpectOK(`<copy-config><target><candidate/></target><source><running/></source></copy-config>`)
	copies := ts.store.copyCalls()
	if len(copies) != 1 || copies[0].src != model.Running || copies[0].dst != model.Candidate {
		t.Fatalf("copy calls = %+v", copies)
	}

	// Inline config with nc:operation is rejected (EditAttrs=false).
	reply := c.rpc(`<copy-config><target><startup/></target><source><config><system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `"><hostname nc:operation="merge">x</hostname></system></config></source></copy-config>`)
	if e := firstReplyError(t, reply); e.Tag != "unknown-attribute" {
		t.Fatalf("nc:operation in copy-config error = %+v", e)
	}

	// Error paths.
	for _, tc := range []struct {
		xml string
		tag model.ErrorTag
	}{
		{`<copy-config><target><startup/></target><source><url>file:///x</url></source></copy-config>`, "operation-not-supported"},
		{`<copy-config><target><url>file:///x</url></target><source><running/></source></copy-config>`, "operation-not-supported"},
		{`<copy-config><target><startup/></target></copy-config>`, "missing-element"},
		{`<copy-config><source><running/></source></copy-config>`, "missing-element"},
		{`<copy-config><target><startup/></target><source><bogus/></source></copy-config>`, "invalid-value"},
	} {
		reply := c.rpc(tc.xml)
		if e := firstReplyError(t, reply); e.Tag != tc.tag {
			t.Errorf("copy-config %s: error = %+v, want %s", tc.xml, e, tc.tag)
		}
	}

	// delete-config only supports startup.
	c.rpcExpectOK(`<delete-config><target><startup/></target></delete-config>`)
	clears := ts.store.clearCalls()
	if len(clears) != 1 || clears[0] != model.Startup {
		t.Fatalf("clear calls = %+v", clears)
	}
	for _, tc := range []struct {
		xml string
		tag model.ErrorTag
	}{
		{`<delete-config><target><running/></target></delete-config>`, "operation-not-supported"},
		{`<delete-config><target><candidate/></target></delete-config>`, "operation-not-supported"},
		{`<delete-config><target><bogus/></target></delete-config>`, "invalid-value"},
		{`<delete-config></delete-config>`, "missing-element"},
	} {
		reply := c.rpc(tc.xml)
		if e := firstReplyError(t, reply); e.Tag != tc.tag {
			t.Errorf("delete-config %s: error = %+v, want %s", tc.xml, e, tc.tag)
		}
	}
	if len(ts.store.clearCalls()) != 1 {
		t.Fatal("delete-config reached Clear on rejected target")
	}
	c.closeSession()
}

func TestValidateCommitDiscardChanges(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)

	c.rpcExpectOK(`<validate><source><candidate/></source></validate>`)
	vals := ts.store.validateCalls()
	if len(vals) != 1 || vals[0] != model.Candidate {
		t.Fatalf("validate calls = %+v", vals)
	}
	c.rpcExpectOK(`<validate><source><startup/></source></validate>`)
	if vals := ts.store.validateCalls(); len(vals) != 2 || vals[1] != model.Startup {
		t.Fatalf("validate calls = %+v", vals)
	}
	// validate error with error-path/app-tag/message is rendered fully.
	ts.store.validateErr = model.NewError(model.ErrorTypeApplication, model.TagInvalidValue, "range violation").
		WithPath("/example-system:system/example-system:mtu").WithAppTag("range-error")
	reply := c.rpc(`<validate><source><running/></source></validate>`)
	e := firstReplyError(t, reply)
	if e.Type != "application" || e.Tag != "invalid-value" || e.Severity != "error" || e.Message != "range violation" ||
		e.AppTag != "range-error" || e.Path != "/example-system:system/example-system:mtu" {
		t.Fatalf("validate error = %+v", e)
	}
	ts.store.validateErr = nil
	// missing source.
	reply = c.rpc(`<validate></validate>`)
	if e := firstReplyError(t, reply); e.Tag != "missing-element" {
		t.Fatalf("validate missing source = %+v", e)
	}

	// commit success.
	c.rpcExpectOK(`<commit/>`)
	if commits := ts.store.commitCalls(); len(commits) != 1 || commits[0] != model.SessionID(c.sessionID) {
		t.Fatalf("commit calls = %+v", commits)
	}
	// confirmed-commit attributes are P1 -> operation-not-supported.
	for _, attr := range []string{`confirmed="true"`, `confirm-timeout="60"`, `persist="p"`, `persist-id="x"`} {
		reply = c.rpc(`<commit ` + attr + `/>`)
		if e := firstReplyError(t, reply); e.Tag != "operation-not-supported" {
			t.Fatalf("commit %s error = %+v", attr, e)
		}
	}
	if len(ts.store.commitCalls()) != 1 {
		t.Fatal("rejected commit reached store")
	}
	// commit store error.
	ts.store.commitErr = model.NewError(model.ErrorTypeApplication, model.TagOperationFailed, "commit boom")
	reply = c.rpc(`<commit/>`)
	if e := firstReplyError(t, reply); e.Tag != "operation-failed" || e.Message != "commit boom" {
		t.Fatalf("commit error = %+v", e)
	}
	ts.store.commitErr = nil

	// discard-changes.
	c.rpcExpectOK(`<discard-changes/>`)
	if ds := ts.store.discardCalls(); len(ds) != 1 || ds[0] != model.SessionID(c.sessionID) {
		t.Fatalf("discard calls = %+v", ds)
	}
	c.closeSession()
}

func TestEditConfigXMLEmptyDeleteAndLeafListReplace(t *testing.T) {
	ts := startTestServer(t, nil)
	c := ts.newClient(t, true)
	xmlCfg := `<system xmlns="` + nsEx + `" xmlns:nc="` + xmlnsBase10 + `">` +
		`<interface nc:operation="delete"/>` +
		`<mtu nc:operation="delete"/>` +
		`<dns-server nc:operation="replace">a</dns-server>` +
		`<dns-server>b</dns-server>` +
		`</system>`
	c.rpcExpectOK(`<edit-config><target><running/></target><config>` + xmlCfg + `</config></edit-config>`)
	calls := ts.store.editCalls()
	if len(calls) != 1 || len(calls[0].edits) != 1 {
		t.Fatalf("edit calls = %+v", calls)
	}
	sys := calls[0].edits[0].Node
	if sys == nil {
		t.Fatal("edit payload is nil")
	}
	iface := sys.Children[q(modEx, "interface")]
	if iface == nil || iface.Kind != model.NodeList || iface.Op != model.OpDelete || len(iface.Entries) != 0 {
		t.Fatalf("empty list delete payload = %+v", iface)
	}
	mtu := sys.Children[q(modEx, "mtu")]
	if mtu == nil || mtu.Kind != model.NodeLeaf || mtu.Op != model.OpDelete {
		t.Fatalf("empty leaf delete payload = %+v", mtu)
	}
	dns := sys.Children[q(modEx, "dns-server")]
	if dns == nil || dns.Kind != model.NodeLeafList || dns.Op != model.OpReplace || len(dns.Values) != 2 {
		t.Fatalf("leaf-list replace payload = %+v", dns)
	}

	// default-operation=none emits collection-path edits without requiring a
	// list key for an empty list delete.
	before := len(ts.store.editCalls())
	c.rpcExpectOK(`<edit-config><target><running/></target><default-operation>none</default-operation><config>` + xmlCfg + `</config></edit-config>`)
	calls = ts.store.editCalls()
	if len(calls)-before != 1 {
		t.Fatalf("none edit calls = %d, want 1", len(calls)-before)
	}
	edits := calls[len(calls)-1].edits
	if len(edits) != 3 {
		t.Fatalf("none edits = %+v", edits)
	}
	for _, ed := range edits {
		if ed.Op != model.OpDelete && ed.Op != model.OpReplace {
			t.Fatalf("none edit op = %s, want delete/replace", ed.Op)
		}
	}
	c.closeSession()
}
