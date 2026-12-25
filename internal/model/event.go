package model

import "time"

// EventKind classifies a runtime event published on the event bus.
type EventKind uint8

const (
	// EventDataChange is emitted after a committed edit/replace/clear of a datastore.
	EventDataChange EventKind = iota + 1
	// EventNotification is a YANG notification instance.
	EventNotification
	// EventSession is a NETCONF session lifecycle event (P1).
	EventSession
)

// String returns a short name for k.
func (k EventKind) String() string {
	switch k {
	case EventDataChange:
		return "data-change"
	case EventNotification:
		return "notification"
	case EventSession:
		return "session"
	default:
		return "unknown"
	}
}

// ChangeOp describes what a data-change event did to the affected path.
type ChangeOp uint8

const (
	ChangeCreated ChangeOp = iota
	ChangeModified
	ChangeDeleted
)

// String returns a short name for op.
func (op ChangeOp) String() string {
	switch op {
	case ChangeCreated:
		return "created"
	case ChangeModified:
		return "modified"
	case ChangeDeleted:
		return "deleted"
	default:
		return "unknown"
	}
}

// Event is one item on the runtime event bus (P1 notifications/subscriptions).
//
// For EventDataChange: Datastore, Op, Path and New (or Old for deletes) are set.
// For EventNotification: QName is the notification name and Data is a container
// node with Def = the notification schema node, Children = payload.
// For EventSession: Session is set.
type Event struct {
	Kind EventKind
	Time time.Time

	// Data-change fields.
	Datastore Datastore
	Op        ChangeOp
	Path      Path
	Old       *Node
	New       *Node

	// Notification fields.
	QName QName
	Data  *Node

	// Session fields.
	Session SessionID
}
