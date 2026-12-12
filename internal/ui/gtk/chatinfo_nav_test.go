package gtkui

import (
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// isolateInfoSections swaps in an empty info section registry for the
// test (restored in t.Cleanup).
func isolateInfoSections(t testing.TB) {
	t.Helper()
	prev := infoSections
	infoSections = nil
	t.Cleanup(func() { infoSections = prev })
}

func nopSection(*Host, model.Chat, infoNav) infoSection { return nil }

func TestRegisterInfoSectionPanics(t *testing.T) {
	isolateExtensions(t)
	isolateInfoSections(t)
	mustPanic := func(name, want string, f func()) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), want) {
				t.Errorf("%s: panic %v, want %q", name, r, want)
			}
		}()
		f()
	}
	mustPanic("empty", "empty ID", func() { registerInfoSection(infoSectionSpec{ID: " ", New: nopSection}) })
	mustPanic("nil", "nil New", func() { registerInfoSection(infoSectionSpec{ID: "x"}) })
	registerInfoSection(infoSectionSpec{ID: "x", New: nopSection})
	mustPanic("dup", "duplicate", func() { registerInfoSection(infoSectionSpec{ID: "x", New: nopSection}) })
	freezeExtensions()
	mustPanic("frozen", "after the UI started", func() { registerInfoSection(infoSectionSpec{ID: "y", New: nopSection}) })
}

func TestInfoSectionOrder(t *testing.T) {
	isolateExtensions(t)
	isolateInfoSections(t)
	registerInfoSection(infoSectionSpec{ID: "z-late", Order: 60, New: nopSection})
	registerInfoSection(infoSectionSpec{ID: infoSecMedia, Order: 20, New: nopSection})
	registerInfoSection(infoSectionSpec{ID: "a-early", Order: -1, New: nopSection})
	registerInfoSection(infoSectionSpec{ID: "b-tie", Order: 30, New: nopSection})
	builtins := []infoSectionSpec{
		{ID: infoSecActions, Order: 50}, {ID: infoSecProfile, Order: 0}, {ID: infoSecAbout, Order: 10},
		{ID: infoSecMedia, Order: 20}, {ID: infoSecMute, Order: 30}, {ID: infoSecMembers, Order: 40},
	}
	var ids []string
	merged := mergeInfoSections(builtins, infoSections)
	for _, s := range merged {
		ids = append(ids, s.ID)
	}
	want := []string{"a-early", "profile", "about", "media", "b-tie", "mute", "members", "actions", "z-late"}
	if !slices.Equal(ids, want) {
		t.Fatalf("order %v, want %v", ids, want)
	}
	// The registered media section replaced the built-in one.
	for _, s := range merged {
		if s.ID == infoSecMedia && s.New == nil {
			t.Fatal("built-in media kept")
		}
	}
	if got := mergeInfoSections(nil, nil); len(got) != 0 {
		t.Fatalf("empty: %v", got)
	}
}
