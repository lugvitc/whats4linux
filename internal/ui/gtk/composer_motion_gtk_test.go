// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The recording-source menu slides in over motionBase and out over its
// exit (75%), not the old 300 / 220 ms.
func TestVoiceMenuDurations(t *testing.T) {
	testUI(t)
	k := newComposer(testRowContext())
	r := k.micReveal
	if r == nil {
		t.Fatal("no recording-source revealer")
	}
	if r.TransitionDuration() != motionBase || r.TransitionType() != gtk.RevealerTransitionTypeSlideUp {
		t.Fatalf("opening: %d ms, type %v", r.TransitionDuration(), r.TransitionType())
	}
	voiceMenuClosing(r)
	if r.TransitionDuration() != motionExit(motionBase) || r.TransitionDuration() != 120 ||
		r.TransitionType() != gtk.RevealerTransitionTypeSlideDown {
		t.Fatalf("closing: %d ms, type %v", r.TransitionDuration(), r.TransitionType())
	}
	voiceMenuOpening(r)
	if r.TransitionDuration() != 160 || r.TransitionType() != gtk.RevealerTransitionTypeSlideUp {
		t.Fatalf("reopening: %d ms, type %v", r.TransitionDuration(), r.TransitionType())
	}
}
