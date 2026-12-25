// Package server owns runtime assembly and lifecycle. It also provides the
// concrete runtime services shared by the protocol packages:
//   - EventBus (api.Notifier): in-process event fan-out (P1 notifications);
//   - RPCRegistry (api.RPCService): RPC/action registration and invocation,
//     plus built-in example-system handlers;
//   - StateProvider (api.StateProvider): synthesized state data derived from
//     the schema (M4 wiring);
//   - the static password Authenticator and the final wiring of all packages.
//
// Status: foundation. EventBus, RPCRegistry and built-in example handlers are
// implemented and tested here; Runtime.New/Start/Close wiring is a stub until
// the component modules land (docs/ARCH.md §2.3).
package server

import (
	"sync"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

// DefaultSubscriberBuffer is the default per-subscription event buffer.
const DefaultSubscriberBuffer = 256

// EventBus is the in-process implementation of api.Notifier.
//
// Publish is non-blocking: if a subscriber's buffer is full the event is
// dropped for that subscriber. Publish holds the read lock while sending, and
// subscription.Close holds the write lock while closing the channel, so a send
// on a closed channel cannot race. Close closes every subscription channel and
// is idempotent; Subscribe after Close returns an already-closed subscription.
type EventBus struct {
	mu     sync.RWMutex
	subs   map[*subscription]struct{}
	closed bool
}

// NewEventBus returns an empty EventBus.
func NewEventBus() *EventBus {
	return &EventBus{subs: make(map[*subscription]struct{})}
}

var _ api.Notifier = (*EventBus)(nil)

// Publish delivers ev to every subscriber without blocking.
func (b *EventBus) Publish(ev model.Event) {
	if b == nil {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for sub := range b.subs {
		select {
		case sub.ch <- ev:
		default:
			// Slow consumer: drop this event for this subscriber only.
		}
	}
}

// Subscribe creates a subscription with a buffer of buf events (<=0 means
// DefaultSubscriberBuffer).
func (b *EventBus) Subscribe(buf int) api.Subscription {
	if buf <= 0 {
		buf = DefaultSubscriberBuffer
	}
	sub := &subscription{bus: b, ch: make(chan model.Event, buf)}
	b.mu.Lock()
	if b.closed {
		close(sub.ch)
		b.mu.Unlock()
		return sub
	}
	b.subs[sub] = struct{}{}
	b.mu.Unlock()
	return sub
}

// Close closes all subscription channels and rejects future subscriptions.
func (b *EventBus) Close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for sub := range b.subs {
		close(sub.ch)
		delete(b.subs, sub)
	}
}

type subscription struct {
	bus *EventBus
	ch  chan model.Event
}

var _ api.Subscription = (*subscription)(nil)

func (s *subscription) Events() <-chan model.Event { return s.ch }

// Close unsubscribes and closes the event channel. Safe to call twice.
func (s *subscription) Close() {
	if s == nil || s.bus == nil {
		return
	}
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if _, ok := s.bus.subs[s]; ok {
		delete(s.bus.subs, s)
		close(s.ch)
	}
}
