package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func ev(id string) model.Event { return model.Event{ChatID: id} }

func TestCoalesceEventsDrainsReady(t *testing.T) {
	ch := make(chan model.Event, 8)
	ch <- ev("2")
	ch <- ev("3")
	ch <- ev("4")

	batch, open := coalesceEvents(ch, []model.Event{ev("1")})
	if !open {
		t.Fatal("channel should still be open")
	}
	got := make([]string, len(batch))
	for i, e := range batch {
		got[i] = e.ChatID
	}
	want := []string{"1", "2", "3", "4"}
	if len(got) != len(want) {
		t.Fatalf("batch = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
	// Nothing left to drain: a second call returns immediately with no append.
	batch2, open2 := coalesceEvents(ch, nil)
	if !open2 || len(batch2) != 0 {
		t.Fatalf("empty drain = %v open=%v", batch2, open2)
	}
}

func TestCoalesceEventsEmptyChannel(t *testing.T) {
	ch := make(chan model.Event)
	batch, open := coalesceEvents(ch, []model.Event{ev("only")})
	if !open || len(batch) != 1 || batch[0].ChatID != "only" {
		t.Fatalf("batch=%v open=%v", batch, open)
	}
}

func TestCoalesceEventsClosed(t *testing.T) {
	ch := make(chan model.Event, 4)
	ch <- ev("2")
	ch <- ev("3")
	close(ch)

	batch, open := coalesceEvents(ch, []model.Event{ev("1")})
	if open {
		t.Fatal("closed channel must report open=false")
	}
	if len(batch) != 3 || batch[2].ChatID != "3" {
		t.Fatalf("batch = %+v, want 1,2,3 before close", batch)
	}

	// A fully closed, empty channel with no seed event.
	empty := make(chan model.Event)
	close(empty)
	out, open := coalesceEvents(empty, nil)
	if open || len(out) != 0 {
		t.Fatalf("closed empty: out=%v open=%v", out, open)
	}
}
