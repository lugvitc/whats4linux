package gtkui

import (
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestExtensionPanicContained(t *testing.T) {
	isolateExtensions(t)
	var ran []string
	registerEventHandler(model.EventReaction, "a-panics", func(*Host, model.Event) { panic("boom") })
	registerEventHandler(model.EventReaction, "b-runs", func(_ *Host, ev model.Event) { ran = append(ran, "b:"+ev.Emoji) })
	dispatchEvent(extensions, nil, model.Event{Type: model.EventReaction, Emoji: "👍"})
	if !slices.Equal(ran, []string{"b:👍"}) {
		t.Fatalf("ran %v", ran)
	}
	registerStartup("a", func(*Host) { panic("startup") })
	registerStartup("b", func(*Host) { ran = append(ran, "start") })
	runStartup(extensions, nil)
	if ran[len(ran)-1] != "start" {
		t.Fatal("startup hook after a panicking one did not run")
	}
	if safeCall("x", func() { panic(42) }) {
		t.Fatal("safeCall reported success after a panic")
	}
	if !safeCall("x", func() {}) {
		t.Fatal("safeCall reported a failure")
	}
}

func TestDispatchAllTypes(t *testing.T) {
	isolateExtensions(t)
	got := map[model.EventType]int{}
	last := model.EventSettingsChanged
	for typ := model.EventQR; typ <= last; typ++ {
		registerEventHandler(typ, "count", func(_ *Host, ev model.Event) { got[ev.Type]++ })
	}
	h := &Host{}
	for typ := model.EventQR; typ <= last; typ++ {
		dispatchEvent(extensions, h, model.Event{Type: typ})
	}
	for typ := model.EventQR; typ <= last; typ++ {
		if got[typ] != 1 {
			t.Fatalf("type %d dispatched %d times", typ, got[typ])
		}
	}
	// Types without handlers are fine.
	dispatchEvent(newExtensionRegistry(), h, model.Event{Type: model.EventCall})
}
