package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func TestPageMotion(t *testing.T) {
	cases := []struct {
		fade, opening bool
		kind          gtk.StackTransitionType
		ms            uint
	}{
		{false, true, gtk.StackTransitionTypeOverLeft, motionPage},
		{false, false, gtk.StackTransitionTypeUnderRight, motionExit(motionPage)},
		{true, true, gtk.StackTransitionTypeCrossfade, motionBase},
		{true, false, gtk.StackTransitionTypeCrossfade, motionExit(motionBase)},
	}
	for _, c := range cases {
		kind, ms := pageMotion(c.fade, c.opening)
		if kind != c.kind || ms != c.ms {
			t.Errorf("pageMotion(fade %v, opening %v) = %v %d, want %v %d", c.fade, c.opening, kind, ms, c.kind, c.ms)
		}
		if !c.opening {
			if _, in := pageMotion(c.fade, true); ms > in {
				t.Errorf("fade %v: closing %d slower than opening %d", c.fade, ms, in)
			}
		}
	}
}
