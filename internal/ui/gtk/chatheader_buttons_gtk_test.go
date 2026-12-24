// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// TestChatHeaderButtonsEqual: the action buttons of the chat header
// (voice call, search, menu) have one size, one icon size and one centre
// line, which is the avatar's. The menu button was 36x28 with a 20 px
// icon next to 46x30 buttons with 22 px icons. Checked at the 100 %,
// 150 % and 80 % UI scales.
func TestChatHeaderButtonsEqual(t *testing.T) {
	type shape struct {
		avatar         sbRect
		buttons, icons []sbRect
		tips           []string
	}
	got := map[int]shape{}
	var all []uiStep
	for _, pc := range []int{100, 150, 80} {
		all = append(all, sbStepScale(pc)...)
		all = append(all, sbStepPainted(3), uiStep{fmt.Sprintf("measure at %d%%", pc), func(u *ui) bool {
			bar := sbFirst(u.chatView.Root, sbWithClass("chat-header"))
			if bar == nil {
				return false
			}
			var s shape
			av := sbFirst(bar, sbWithClass("avatar"))
			if av == nil {
				return false
			}
			s.avatar, _ = sbRectIn(av, bar)
			for _, b := range sbWidgets(bar, sbWithClass("header-action")) {
				icon := sbFirst(b, sbWithClass("header-icon"))
				if icon == nil {
					continue // the community chip: a picture and a name
				}
				br, ok1 := sbRectIn(b, bar)
				ir, ok2 := sbRectIn(icon, bar)
				if !ok1 || !ok2 {
					return false
				}
				s.buttons, s.icons, s.tips = append(s.buttons, br), append(s.icons, ir), append(s.tips, b.TooltipText())
			}
			got[pc] = s
			return len(s.buttons) > 0
		}})
	}
	// A direct chat: the header shows all four actions.
	runUISteps(t, newM5WithCalls(t), Options{}, steps(patient(stepLoaded, 3), sbStepNoPointer, stepOpenSlow(fake.M5ContactID), all, sbStepScale(100))...)
	if t.Failed() {
		return
	}
	for pc, s := range got {
		if want := []string{"Voice call", "Video call", "Search messages", "Chat menu"}; !slices.Equal(s.tips, want) {
			t.Fatalf("%d%%: header actions %q, want %q", pc, s.tips, want)
		}
		for i := range s.buttons {
			b, ic, where := s.buttons[i], s.icons[i], fmt.Sprintf("%d%%, %q", pc, s.tips[i])
			if b.w != s.buttons[0].w || b.h != s.buttons[0].h {
				t.Errorf("%s: button %dx%d, %q is %dx%d", where, b.w, b.h, s.tips[0], s.buttons[0].w, s.buttons[0].h)
			}
			if ic.w != s.icons[0].w || ic.h != s.icons[0].h || ic.w != ic.h {
				t.Errorf("%s: icon %dx%d, %q has %dx%d", where, ic.w, ic.h, s.tips[0], s.icons[0].w, s.icons[0].h)
			}
			if 2*b.y+b.h != 2*s.buttons[0].y+s.buttons[0].h {
				t.Errorf("%s: centred on y=%.1f, %q on %.1f", where, float64(b.y)+float64(b.h)/2, s.tips[0], float64(s.buttons[0].y)+float64(s.buttons[0].h)/2)
			}
			if sbOff(2*b.y+b.h, 2*s.avatar.y+s.avatar.h, 1) {
				t.Errorf("%s: centred on y=%.1f, the avatar on %.1f", where, float64(b.y)+float64(b.h)/2, float64(s.avatar.y)+float64(s.avatar.h)/2)
			}
			if 2*ic.x+ic.w != 2*b.x+b.w || 2*ic.y+ic.h != 2*b.y+b.h {
				t.Errorf("%s: icon %+v not centred in its button %+v", where, ic, b)
			}
		}
	}
	if len(got) != 3 {
		t.Fatalf("measured at %d scales, want 3", len(got))
	}
}

// The four buttons fit the narrowest chat pane (contentMinWidth) with room
// for a name, and do not raise the window's minimum width at any UI scale.
func TestChatHeaderFitsNarrowPane(t *testing.T) {
	pane := map[int]int{}
	var all []uiStep
	for _, pc := range []int{100, 80, 150} {
		all = append(all, sbStepScale(pc)...)
		all = append(all, sbStepPainted(2), uiStep{fmt.Sprintf("measure at %d%%", pc), func(u *ui) bool {
			pane[pc] = minOf(u.chatView.Root, gtk.OrientationHorizontal, -1)
			// What the rest of the window needs anyway.
			if room := minOf(u.window, gtk.OrientationHorizontal, -1) - minOf(u.sidebar.Root, gtk.OrientationHorizontal, -1); pane[pc] >= room {
				t.Errorf("%d%%: the header needs %d px of the %d px pane of the smallest window", pc, pane[pc], room)
			}
			return true
		}})
	}
	runUISteps(t, newM5WithCalls(t), Options{Width: 975, Height: 700}, steps(patient(stepLoaded, 3), stepOpenSlow(fake.M5ContactID), all, sbStepScale(100))...)
	if name := contentMinWidth - pane[100]; name < 60 {
		t.Errorf("a %d px pane leaves %d px for the name", contentMinWidth, name)
	}
}
