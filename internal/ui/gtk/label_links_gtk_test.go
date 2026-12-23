// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// enterKey is the Enter key on the focused widget w: a real key through
// Hyprland (realTabKeys), else the key-pressed signal of w's key
// controllers.
func enterKey(t *testing.T, u *ui, w gtk.Widgetter) {
	if realTabKeys() {
		hyprKey(t.Context(), u.app.ApplicationID(), "Return")
		return
	}
	ctrls := gtk.BaseWidget(w).ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		if k, ok := ctrls.Item(i).Cast().(*gtk.EventControllerKey); ok {
			k.Emit("key-pressed", uint(gdk.KEY_Return), uint(0), gdk.ModifierType(0))
		}
	}
}

// A link in a group's description is reachable from the keyboard: Tab
// stops on the description (it is selectable text otherwise kept out of
// the Tab ring), selects nothing, and Enter opens the link. Without a
// link the description is no Tab stop.
func TestGroupDescriptionLinkByKeyboard(t *testing.T) {
	const link = "https://example.org/house-rules"
	var opened []string
	prev := openLinkFn
	openLinkFn = func(l string) { opened = append(opened, l) }
	t.Cleanup(func() { openLinkFn = prev })

	var topic *gtk.Label
	setTopic := func(text string) uiStep {
		return uiStep{"description " + text, func(u *ui) bool {
			p := panelOf(u)
			if p == nil || p.group == nil {
				return false
			}
			g := *p.group
			g.Topic = text
			p.applyGroup(g)
			if w := findClass(u.surface, "info-topic"); w != nil {
				topic, _ = gtk.BaseWidget(w).Cast().(*gtk.Label)
			}
			return topic != nil && topic.Mapped()
		}}
	}
	plain, linked := &focusWalk{}, &focusWalk{}
	presses := 0
	var at time.Time
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),

		setTopic("Be kind, no spam."),
		plain.step(t, "description without a link"),
		uiStep{"no stop on plain text", func(u *ui) bool {
			if plain.reached(topic) {
				failf("the description without a link is a Tab stop:%s", plain.names())
			}
			return true
		}},

		setTopic("House rules: "+link),
		linked.step(t, "description with a link"),
		uiStep{"the description is a stop", func(u *ui) bool {
			if !linked.reached(topic) || linked.stuck != "" || linked.loop != 0 {
				failf("Tab never reached the description with a link (stuck %q, loop %d):%s", linked.stuck, linked.loop, linked.names())
			}
			return true
		}},
		uiStep{"Tab to the description", func(u *ui) bool {
			if isFocus(&u.window.Window, topic) {
				return time.Since(at) > 200*time.Millisecond // the select-all is undone by then
			}
			if time.Since(at) < 150*time.Millisecond {
				return false
			}
			if presses++; presses > 60 {
				failf("60 Tab presses did not reach the description")
				return true
			}
			tabKey(t, u, false)
			at = time.Now()
			return false
		}},
		uiStep{"nothing selected, Enter", func(u *ui) bool {
			if s, e, ok := topic.SelectionBounds(); ok && s != e {
				failf("Tab onto the description selected its text (%d-%d)", s, e)
			}
			enterKey(t, u, topic)
			at = time.Now()
			return true
		}},
		uiStep{"the link opened", func(u *ui) bool {
			if len(opened) == 1 && opened[0] == link {
				return true
			}
			if time.Since(at) > 3*time.Second {
				failf("Enter on the description opened %v, want [%s]", opened, link)
			}
			return false
		}},
	)...)
}
