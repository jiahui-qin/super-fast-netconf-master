package server

import (
	"testing"
	"time"

	"lighty-go/internal/model"
)

func TestEventBusFanoutAndDrop(t *testing.T) {
	bus := NewEventBus()
	slow := bus.Subscribe(1)
	fast := bus.Subscribe(4)

	bus.Publish(model.Event{Kind: model.EventNotification, QName: model.QName{Module: "m", Name: "n1"}, Time: time.Now()})
	bus.Publish(model.Event{Kind: model.EventNotification, QName: model.QName{Module: "m", Name: "n2"}, Time: time.Now()})
	bus.Publish(model.Event{Kind: model.EventNotification, QName: model.QName{Module: "m", Name: "n3"}, Time: time.Now()})

	// The slow subscriber's buffer is 1, so only the first event is kept and
	// Publish must not block.
	if got := len(slow.Events()); got != 1 {
		t.Fatalf("slow buffer len = %d, want 1 (drops expected)", got)
	}
	if got := len(fast.Events()); got != 3 {
		t.Fatalf("fast buffer len = %d, want 3", got)
	}
	ev := <-fast.Events()
	if ev.QName.Name != "n1" {
		t.Fatalf("first event = %+v", ev)
	}

	slow.Close()
	slow.Close() // idempotent
	if len(slow.Events()) != 1 {
		t.Fatalf("slow buffered events after Close = %d, want 1", len(slow.Events()))
	}
	<-slow.Events() // drain buffered event
	if _, ok := <-slow.Events(); ok {
		t.Fatal("closed subscription channel still open")
	}

	bus.Close()
	bus.Close() // idempotent
	if len(fast.Events()) != 2 {
		t.Fatalf("fast buffered events after Close = %d, want 2", len(fast.Events()))
	}
	for i := 0; i < 2; i++ {
		<-fast.Events()
	}
	if _, ok := <-fast.Events(); ok {
		t.Fatal("bus.Close did not close subscriber channel")
	}
	// Publish after Close must not panic.
	bus.Publish(model.Event{Kind: model.EventNotification})
	// Subscribe after Close returns an already-closed subscription.
	late := bus.Subscribe(0)
	if _, ok := <-late.Events(); ok {
		t.Fatal("late subscription channel is open")
	}
	late.Close()
}
