package api

import "lighty-go/internal/model"

// Subscription is a consumer of runtime events.
type Subscription interface {
	// Events returns the channel of events delivered to this subscription.
	// The channel is closed when Close is called or the bus shuts down.
	Events() <-chan model.Event
	// Close unsubscribes and releases resources. It is safe to call twice.
	Close()
}

// Notifier publishes runtime events to subscribers and is implemented by
// internal/server.
//
// Publish MUST NOT block on slow consumers: when a subscriber's buffer is
// full, events are dropped for that subscriber (the server may expose a drop
// counter later). Publish is safe for concurrent use.
type Notifier interface {
	Publish(ev model.Event)
	// Subscribe creates a subscription with a buffer of buf events. If buf <= 0
	// a default buffer size (256) is used.
	Subscribe(buf int) Subscription
}
