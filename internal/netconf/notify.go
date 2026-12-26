package netconf

import (
	"fmt"
	"time"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// handleCreateSubscription implements the RFC 5277 create-subscription
// operation for the default NETCONF stream (best effort; notifications are not
// advertised in the MVP capability list per docs/ARCH.md §9.1). Replaying
// (startTime/stopTime) is P1 and rejected with operation-not-supported.
func (s *session) handleCreateSubscription(op *xmlNode) ([]*model.Error, bool) {
	if e := checkNoAttrs(op); e != nil {
		return []*model.Error{e}, false
	}
	if e := checkChildren(op, "stream", "filter", "startTime", "stopTime"); e != nil {
		return []*model.Error{e}, false
	}
	if protoChild(op, "startTime") != nil || protoChild(op, "stopTime") != nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "notification replay is not supported")}, false
	}
	stream := "NETCONF"
	if n := protoChild(op, "stream"); n != nil {
		val, e := parseControlText(n, "stream")
		if e != nil {
			return []*model.Error{e}, false
		}
		if val != "" {
			stream = val
		}
	}
	if stream != "NETCONF" {
		return []*model.Error{errProtocol(model.TagInvalidValue, fmt.Sprintf("unknown notification stream %q", stream))}, false
	}
	var filter *model.SubtreeFilter
	if f := protoChild(op, "filter"); f != nil {
		sf, e := parseFilterNode(f)
		if e != nil {
			return []*model.Error{e}, false
		}
		filter = sf
	}
	if s.svc.Events == nil {
		return []*model.Error{errProtocol(model.TagOperationNotSupported, "notifications are not enabled")}, false
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return []*model.Error{errApp(model.TagOperationFailed, "session is closed")}, false
	}
	if s.subscribed {
		s.mu.Unlock()
		return []*model.Error{errApp(model.TagInUse, "session already has a subscription")}, false
	}
	sub := s.svc.Events.Subscribe(256)
	s.sub = sub
	s.subscribed = true
	s.pendingPump = true
	s.pendingSub = sub
	s.pendingFilter = filter
	s.mu.Unlock()
	s.out.appendString("<ok/>")
	return nil, false
}

func (s *session) pumpNotifications(sub api.Subscription, filter *model.SubtreeFilter) {
	ch := sub.Events()
	for {
		select {
		case <-s.ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if !s.notificationMatches(filter, ev) {
				continue
			}
			o := acquireOutBuf()
			err := s.appendNotification(o, ev)
			if err != nil || o.payloadLen() > s.srv.maxMessageBytes() {
				releaseOutBuf(o)
				continue
			}
			err = s.sendOut(o)
			releaseOutBuf(o)
			if err != nil {
				return
			}
		}
	}
}

func (s *session) appendNotification(o *outBuf, ev model.Event) error {
	if ev.Kind != model.EventNotification && ev.Kind != model.EventDataChange {
		return errApp(model.TagOperationFailed, "unsupported event kind")
	}
	t := ev.Time
	if t.IsZero() {
		t = time.Now()
	}
	o.appendString(`<notification xmlns="` + xmlnsNotification + `"><eventTime>`)
	o.appendEscapedText(t.UTC().Format(time.RFC3339Nano))
	o.appendString("</eventTime>")
	switch ev.Kind {
	case model.EventNotification:
		if ev.Data != nil {
			b, err := s.svc.Codec.AppendNode(o.b, ev.Data, model.EncodingXML, api.EncodeOptions{})
			if err != nil {
				return err
			}
			o.b = b
		} else if !ev.QName.IsZero() {
			ns := s.srv.moduleToNS[ev.QName.Module]
			o.appendByte('<')
			o.appendString(ev.QName.Name)
			if ns != "" {
				o.appendString(` xmlns="`)
				o.appendEscapedAttr(ns)
				o.appendByte('"')
			}
			o.appendString("/>")
		}
	case model.EventDataChange:
		opName := "modify"
		switch ev.Op {
		case model.ChangeCreated:
			opName = "create"
		case model.ChangeDeleted:
			opName = "delete"
		}
		o.appendString(`<netconf-config-change xmlns="` + xmlnsNetconfNotification + `">`)
		if ev.Datastore != "" {
			o.appendString("<datastore>")
			o.appendEscapedText(ev.Datastore.String())
			o.appendString("</datastore>")
		}
		o.appendString("<change><operation>")
		o.appendEscapedText(opName)
		o.appendString("</operation><target>")
		o.appendEscapedText(ev.Path.String())
		o.appendString("</target></change></netconf-config-change>")
	}
	o.appendString("</notification>")
	return nil
}

func (s *session) notificationMatches(filter *model.SubtreeFilter, ev model.Event) bool {
	if filter == nil || len(filter.Children) == 0 {
		return ev.Kind == model.EventNotification || ev.Kind == model.EventDataChange
	}
	var node *model.Node
	switch ev.Kind {
	case model.EventNotification:
		node = ev.Data
	case model.EventDataChange:
		node = ev.New
		if node == nil {
			node = ev.Old
		}
	default:
		return false
	}
	if node == nil {
		return false
	}
	root := model.NewContainer(model.QName{})
	root.Children[node.QName] = node
	vt := applySubtreeFilter(s.svc.Schema, s.srv.nsToModule, &model.Tree{Root: root}, filter)
	return vt != nil && vt.Root != nil && len(vt.Root.Children) > 0
}
