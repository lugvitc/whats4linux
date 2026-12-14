// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"
)

// TestPopoverAfterEmojiPicker reproduces the real-account report "after
// opening and closing the emoji picker no popover opens any more"
// (gdkpopup-wayland.c: "Tried to map a grabbing popup with a non-top most
// parent"): the composer picker is opened with real popups and closed by
// its button, by a pick and by Escape; after each, a message menu must
// map. Programmatic popups have no input serial to grab with; where the
// compositor never maps them, the test skips.
func TestPopoverAfterEmojiPicker(t *testing.T) {
	memoryEmojiState(t)
	var menuRow *timelineRow
	var deadline time.Time
	skipped := ""
	menuMaps := func(what string) []uiStep {
		return []uiStep{
			{"open the menu " + what, func(u *ui) bool {
				if composerEmojiButton(u.c.Host()).isOpen() {
					return false
				}
				if !menuRow.menu.open(nil) {
					failf("menu did not open %s", what)
					return true
				}
				deadline = time.Now().Add(3 * time.Second)
				return true
			}},
			{"menu maps " + what, func(u *ui) bool {
				if menuRow.menu.popover.Mapped() {
					menuRow.menu.close()
					return true
				}
				if time.Now().After(deadline) {
					failf("message menu did not map %s", what)
					return true
				}
				return false
			}},
		}
	}
	closers := []struct {
		name  string
		close func(b *emojiButton)
	}{
		{"button", func(b *emojiButton) { b.btn.Emit("clicked") }},
		{"pick", func(b *emojiButton) { b.tray.pick("😂") }},
		{"escape", func(b *emojiButton) { b.tray.onEscape() }},
	}
	all := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find a message row", func(u *ui) bool {
			for _, w := range u.chatView.bound {
				if w.msg != nil && w.root.Mapped() {
					menuRow = w
					return true
				}
			}
			return false
		}},
		uiStep{"menu maps at all", func(u *ui) bool {
			if !menuRow.menu.open(nil) {
				failf("menu did not open")
				return true
			}
			deadline = time.Now().Add(3 * time.Second)
			return true
		}},
		uiStep{"menu mapped", func(u *ui) bool {
			if menuRow.menu.popover.Mapped() {
				menuRow.menu.close()
				return true
			}
			if time.Now().After(deadline) {
				skipped = "a programmatic popup never maps on this compositor"
				u.app.Quit()
			}
			return false
		}},
	)
	for _, c := range closers {
		all = append(all,
			uiStep{"open the picker (" + c.name + ")", func(u *ui) bool {
				if menuRow.menu.popover.Mapped() {
					return false
				}
				composerEmojiButton(u.c.Host()).btn.Emit("clicked")
				deadline = time.Now().Add(3 * time.Second)
				return true
			}},
			uiStep{"picker mapped, close by " + c.name, func(u *ui) bool {
				b := composerEmojiButton(u.c.Host())
				if !b.pop.Mapped() {
					if time.Now().After(deadline) {
						failf("emoji picker never mapped")
						return true
					}
					return false
				}
				c.close(b)
				return true
			}},
		)
		all = append(all, menuMaps("after closing the picker by "+c.name)...)
	}
	runUISteps(t, newExtBackend(), Options{}, all...)
	if skipped != "" {
		t.Skip(skipped)
	}
}
