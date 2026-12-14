// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Real-account bug: after one popover failed to map (two app popovers
// open at once: "Tried to map a grabbing popup with a non-top most
// parent"), GTK left it visible but unmapped; the next relayout of its
// anchor presented its GDK surface without mapping the widget. That
// invisible surface held the compositor grab, so every later popover
// failed with the same warning until restart. These tests drive the
// real popups (no stubs) and fail on the warning.

// nonTopMost is the Gdk warning of a popup refused under another grab.
const nonTopMost = "non-top most parent"

// glibLog records GLib/GTK log messages (gotk4 routes them to slog).
type glibLog struct {
	mu   sync.Mutex
	msgs []string
}

func (l *glibLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *glibLog) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	l.msgs = append(l.msgs, r.Message)
	l.mu.Unlock()
	return nil
}
func (l *glibLog) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *glibLog) WithGroup(string) slog.Handler      { return l }

// mark is the position of the next message.
func (l *glibLog) mark() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.msgs)
}

// since counts the messages containing sub logged at or after mark.
func (l *glibLog) since(mark int, sub string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, m := range l.msgs[min(mark, len(l.msgs)):] {
		if strings.Contains(m, sub) {
			n++
		}
	}
	return n
}

// captureGLibLog records log messages for the test.
func captureGLibLog(t *testing.T) *glibLog {
	t.Helper()
	l := &glibLog{}
	prev := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return l
}

// popState describes p for failure messages.
func popState(p *gtk.Popover) string {
	if p == nil {
		return "nil"
	}
	s := fmt.Sprintf("visible=%v mapped=%v", p.IsVisible(), p.Mapped())
	if sf := p.Surface(); sf != nil {
		s += fmt.Sprintf(" surface.mapped=%v", gdk.BaseSurface(sf).Mapped())
	}
	return s
}

// checkNoGhosts fails when a popover's surface is mapped without the
// popover (the stale grab), or a popover is visible but not mapped.
func checkNoGhosts(what string, ps ...*gtk.Popover) bool {
	for i, p := range ps {
		if p == nil {
			continue
		}
		if popoverGhost(p) || (p.IsVisible() && !p.Mapped()) {
			failf("%s: popover %d lingers: %s", what, i, popState(p))
			return false
		}
	}
	return true
}

// popRows are two message rows on screen.
type popRows struct{ a, b *timelineRow }

func (r *popRows) find(u *ui) bool {
	r.a, r.b = nil, nil
	for _, w := range u.chatView.bound {
		if w.msg == nil || w.menu == nil || !w.root.Mapped() || !rowOnScreen(u.chatView, w) {
			continue
		}
		switch {
		case r.a == nil:
			r.a = w
		case r.b == nil:
			r.b = w
		}
	}
	return r.a != nil && r.b != nil
}

// waitMapped is a step polling until p() is mapped (3 s).
func waitMapped(name string, p func(u *ui) *gtk.Popover) []uiStep {
	var deadline time.Time
	return []uiStep{
		{"deadline " + name, func(*ui) bool { deadline = time.Now().Add(3 * time.Second); return true }},
		{name, func(u *ui) bool {
			pop := p(u)
			if pop != nil && pop.Mapped() {
				return true
			}
			if time.Now().After(deadline) {
				failf("%s: not mapped: %s", name, popState(pop))
				return true
			}
			return false
		}},
	}
}

// idleFrames waits n polls (lets layout and allocation run).
func idleFrames(name string, n int) uiStep {
	i := 0
	return uiStep{name, func(*ui) bool {
		i++
		if i > n {
			i = 0
			return true
		}
		return false
	}}
}

func pickerPop(u *ui) *gtk.Popover {
	if b := composerEmojiButton(u.c.Host()); b != nil {
		return b.pop
	}
	return nil
}

func openPicker(u *ui) bool {
	composerEmojiButton(u.c.Host()).btn.Emit("clicked")
	return true
}

// TestPopoverOverlapLeavesNoGhostGrab reproduces the stale grab: a
// message menu opened while the emoji picker is open, the picker
// closed, the menu's bubble laid out again; the next menu must map
// without the warning.
func TestPopoverOverlapLeavesNoGhostGrab(t *testing.T) {
	memoryEmojiState(t)
	log := captureGLibLog(t)
	var r popRows
	var mark int
	var problems []string // the run goes on to show the ghost's effect
	problem := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	var deadline time.Time
	mapsSoft := func(name string, p func() *gtk.Popover) []uiStep {
		return []uiStep{
			{"deadline " + name, func(*ui) bool { deadline = time.Now().Add(3 * time.Second); return true }},
			{name, func(*ui) bool {
				if p().Mapped() {
					return true
				}
				if time.Now().After(deadline) {
					problem("%s: not mapped: %s", name, popState(p()))
					return true
				}
				return false
			}},
		}
	}
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open the picker", openPicker},
		waitMapped("picker mapped", pickerPop),
		uiStep{"open A's menu while the picker is open", func(u *ui) bool { return r.a.menu.open(nil) }},
		mapsSoft("A's menu maps over the picker", func() *gtk.Popover { return r.a.menu.popover }),
		uiStep{"close the picker, relayout A", func(u *ui) bool {
			// A's menu, if refused, never showed: nothing closes it.
			if b := composerEmojiButton(u.c.Host()); b.isOpen() {
				b.btn.Emit("clicked")
			}
			r.a.bubble.QueueResize()
			return true
		}},
		idleFrames("relayout", 10),
		uiStep{"open B", func(u *ui) bool {
			for i, p := range []*gtk.Popover{r.a.menu.popover, pickerPop(u)} {
				if popoverGhost(p) {
					problem("ghost grab: popover %d %s", i, popState(p))
				}
			}
			mark = log.mark()
			return r.b.menu.open(nil)
		}},
		mapsSoft("B's menu maps", func() *gtk.Popover { return r.b.menu.popover }),
		uiStep{"close B", func(u *ui) bool {
			if n := log.since(mark, nonTopMost); n > 0 {
				problem("%d %q warnings after the overlap", n, nonTopMost)
			}
			r.b.menu.close()
			return true
		}},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
	if n := log.since(0, nonTopMost); n > 0 {
		problem("%d %q warnings in all", n, nonTopMost)
	}
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

// TestPopoverFailedPresentDoesNotLinger: a popover whose present is
// refused (raw Popup under another grab, as AT-SPI or GTK itself can
// do) is hidden at once, so no later relayout can map it as a ghost.
func TestPopoverFailedPresentDoesNotLinger(t *testing.T) {
	memoryEmojiState(t)
	log := captureGLibLog(t)
	var r popRows
	var mark int
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open the picker", openPicker},
		waitMapped("picker mapped", pickerPop),
		uiStep{"raw popup of A's menu under the picker", func(u *ui) bool {
			pop := r.a.menu.ensurePopover()
			pop.SetChild(gtk.NewLabel("x"))
			pop.Popup() // bypasses the single-popover policy
			if pop.IsVisible() && !pop.Mapped() {
				failf("refused popover stays visible: %s", popState(pop))
			}
			return true
		}},
		uiStep{"close the picker, relayout A", func(u *ui) bool {
			if b := composerEmojiButton(u.c.Host()); b.isOpen() {
				b.btn.Emit("clicked")
			}
			r.a.bubble.QueueResize()
			return true
		}},
		idleFrames("relayout", 10),
		uiStep{"no ghost, open B", func(u *ui) bool {
			checkNoGhosts("after the refused popup", r.a.menu.popover, pickerPop(u))
			mark = log.mark()
			return r.b.menu.open(nil)
		}},
		waitMapped("B's menu maps", func(*ui) *gtk.Popover { return r.b.menu.popover }),
		uiStep{"no warning after", func(u *ui) bool {
			if n := log.since(mark, nonTopMost); n > 0 {
				failf("%d %q warnings after the refused popup", n, nonTopMost)
			}
			r.b.menu.close()
			return true
		}},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
}

// TestPopoverClosesWhenAnchorUnmapped: an open popover whose anchor is
// unmapped (row scrolled out, window hidden) closes instead of staying
// visible-but-unmapped (where a relayout would map a ghost).
func TestPopoverClosesWhenAnchorUnmapped(t *testing.T) {
	memoryEmojiState(t)
	log := captureGLibLog(t)
	var r popRows
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open A's menu", func(u *ui) bool { return r.a.menu.open(nil) }},
		waitMapped("A's menu mapped", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		uiStep{"hide A's row", func(u *ui) bool {
			r.a.root.SetChildVisible(false)
			if r.a.menu.popover.IsVisible() {
				failf("menu still open on an unmapped row: %s", popState(r.a.menu.popover))
			}
			return true
		}},
		uiStep{"show A's row", func(u *ui) bool {
			r.a.root.SetChildVisible(true)
			r.a.bubble.QueueResize()
			return true
		}},
		idleFrames("relayout", 10),
		uiStep{"A stays closed, open B", func(u *ui) bool {
			if r.a.menu.popover.IsVisible() {
				failf("menu came back with its row: %s", popState(r.a.menu.popover))
			}
			checkNoGhosts("after the row came back", r.a.menu.popover)
			return r.b.menu.open(nil)
		}},
		waitMapped("B's menu maps", func(*ui) *gtk.Popover { return r.b.menu.popover }),
		uiStep{"open the picker", func(u *ui) bool { return openPicker(u) }},
		waitMapped("picker mapped", pickerPop),
		uiStep{"hide the window", func(u *ui) bool {
			u.window.SetVisible(false)
			if pickerPop(u).IsVisible() {
				failf("picker open in a hidden window: %s", popState(pickerPop(u)))
			}
			return true
		}},
		idleFrames("hidden", 5),
		uiStep{"show the window", func(u *ui) bool { u.window.SetVisible(true); return true }},
		uiStep{"window back", func(u *ui) bool { return u.window.Mapped() }},
		idleFrames("relayout", 10),
		uiStep{"picker stays closed, open A", func(u *ui) bool {
			if pickerPop(u).IsVisible() {
				failf("picker came back with the window: %s", popState(pickerPop(u)))
			}
			checkNoGhosts("after the window came back", pickerPop(u), r.a.menu.popover, r.b.menu.popover)
			return r.a.menu.open(nil)
		}},
		waitMapped("A's menu maps after the window came back", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		uiStep{"close", func(u *ui) bool { r.a.menu.close(); return true }},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
	if n := log.since(0, nonTopMost); n > 0 {
		t.Fatalf("%d %q warnings", n, nonTopMost)
	}
}

// popSeqBackend adds the chat list's actions (its context menu).
type popSeqBackend struct{ *reactUIBackend }

func (popSeqBackend) ToggleChatPin(context.Context, string, bool) error     { return nil }
func (popSeqBackend) ToggleChatArchive(context.Context, string, bool) error { return nil }
func (popSeqBackend) ToggleChatMute(context.Context, string, bool) error    { return nil }

// TestPopoverSequences drives the real-use sequences one after another
// (each opens while another is open): picker pick, menu → React,
// chevron then right click, the sidebar's menu button and chat menu,
// the picker again. Each must map, the previous one must close, and no
// warning may be logged.
func TestPopoverSequences(t *testing.T) {
	memoryEmojiState(t)
	log := captureGLibLog(t)
	var r popRows
	reactPop := func(u *ui) *gtk.Popover { return reactionPickerOf(u.c.Host()).pop }
	headerPop := func(u *ui) *gtk.Popover { return u.sidebar.headerMenu.Popover() }
	chatMenuPop := func(u *ui) *gtk.Popover { return &u.sidebar.menu.popover.Popover }
	closed := func(name string, p func(u *ui) *gtk.Popover) uiStep {
		return uiStep{name + " closed", func(u *ui) bool {
			if pop := p(u); pop != nil && pop.IsVisible() {
				failf("%s still open: %s", name, popState(pop))
			}
			return true
		}}
	}
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		// Picker: open, pick (closes it).
		uiStep{"open the picker", openPicker},
		waitMapped("picker mapped", pickerPop),
		uiStep{"pick", func(u *ui) bool { composerEmojiButton(u.c.Host()).tray.pick("😂"); return true }},
		closed("picker", pickerPop),
		// Menu → React: the reaction picker replaces the menu.
		uiStep{"open A's menu", func(u *ui) bool { return r.a.menu.open(nil) }},
		waitMapped("A's menu", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		uiStep{"React", func(u *ui) bool { r.a.menu.run(reactActionID); return true }},
		waitMapped("reaction picker", reactPop),
		closed("A's menu", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		// Chevron menu over the reaction picker, then right click on B.
		uiStep{"chevron on A", func(u *ui) bool { r.a.menu.chevron.Emit("clicked"); return true }},
		waitMapped("A's menu by chevron", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		closed("reaction picker", reactPop),
		uiStep{"right click on B", func(u *ui) bool { r.b.menu.right.Emit("pressed", 1, 4.0, 4.0); return true }},
		waitMapped("B's menu by right click", func(*ui) *gtk.Popover { return r.b.menu.popover }),
		closed("A's menu", func(*ui) *gtk.Popover { return r.a.menu.popover }),
		// The sidebar's ⋮ menu button, then the chat list's context menu.
		uiStep{"header menu", func(u *ui) bool { u.sidebar.headerMenu.Popup(); return true }},
		waitMapped("header menu", headerPop),
		closed("B's menu", func(*ui) *gtk.Popover { return r.b.menu.popover }),
		uiStep{"chat menu", func(u *ui) bool {
			return u.sidebar.menu.open("bob@s.whatsapp.net", gdk.NewRectangle(4, 4, 1, 1))
		}},
		waitMapped("chat menu", chatMenuPop),
		closed("header menu", headerPop),
		// The picker over the chat menu.
		uiStep{"open the picker again", openPicker},
		waitMapped("picker again", pickerPop),
		closed("chat menu", chatMenuPop),
		uiStep{"close and check", func(u *ui) bool {
			composerEmojiButton(u.c.Host()).close()
			checkNoGhosts("end", pickerPop(u), r.a.menu.popover, r.b.menu.popover, reactPop(u), headerPop(u), chatMenuPop(u))
			return true
		}},
	)
	runUISteps(t, popSeqBackend{&reactUIBackend{extBackend: newExtBackend()}}, Options{}, run...)
	if n := log.since(0, nonTopMost); n > 0 {
		t.Fatalf("%d %q warnings", n, nonTopMost)
	}
}

// rawPopover is an unguarded popover on parent, like the ones GTK makes
// itself (label and entry context menus, drop-downs).
func rawPopover(parent gtk.Widgetter) *gtk.Popover {
	p := gtk.NewPopover()
	p.SetChild(gtk.NewLabel("raw"))
	p.SetParent(parent)
	return p
}

// TestPopoverGuardClearsUnguardedGhost: an unguarded popover becomes the
// ghost grab (refused under the picker, then presented by a relayout of
// its parent). Opening a guarded menu is refused once; the refusal
// destroys the ghost's surface and the menu opens on the retry.
func TestPopoverGuardClearsUnguardedGhost(t *testing.T) {
	memoryEmojiState(t)
	captureGLibLog(t)
	var r popRows
	var raw *gtk.Popover
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open the picker", openPicker},
		waitMapped("picker mapped", pickerPop),
		uiStep{"raw popover refused under the picker", func(u *ui) bool {
			raw = rawPopover(r.a.bubble)
			raw.Popup()
			if raw.Mapped() || !raw.IsVisible() {
				failf("setup: raw popover not left visible but unmapped: %s", popState(raw))
			}
			composerEmojiButton(u.c.Host()).close()
			r.a.bubble.QueueResize()
			return true
		}},
		idleFrames("relayout", 10),
		uiStep{"raw is a ghost; open B's menu", func(u *ui) bool {
			if !popoverGhost(raw) {
				failf("setup: no ghost: %s", popState(raw))
				return true
			}
			return r.b.menu.open(nil)
		}},
		waitMapped("B's menu maps on the retry", func(*ui) *gtk.Popover { return r.b.menu.popover }),
		uiStep{"ghost cleared", func(u *ui) bool {
			if popoverGhost(raw) || raw.IsVisible() || raw.Realized() {
				failf("ghost kept: %s realized=%v", popState(raw), raw.Realized())
			}
			r.b.menu.close()
			raw.Unparent()
			return true
		}},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
}

// TestPopoverGuardPopsDownUnguardedMenu: an open unguarded popover (a GTK
// context menu) refuses a guarded menu button's popover; the refusal pops
// it down and the button's popover opens on the retry, with the button
// active.
func TestPopoverGuardPopsDownUnguardedMenu(t *testing.T) {
	memoryEmojiState(t)
	captureGLibLog(t)
	var r popRows
	var raw *gtk.Popover
	headerPop := func(u *ui) *gtk.Popover { return u.sidebar.headerMenu.Popover() }
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open a raw popover", func(u *ui) bool {
			raw = rawPopover(r.a.bubble)
			raw.Popup()
			return true
		}},
		waitMapped("raw mapped", func(*ui) *gtk.Popover { return raw }),
		uiStep{"header menu over it", func(u *ui) bool { u.sidebar.headerMenu.Popup(); return true }},
		waitMapped("header menu maps on the retry", headerPop),
		uiStep{"raw closed, button active", func(u *ui) bool {
			if raw.IsVisible() || popoverGhost(raw) {
				failf("raw popover kept: %s", popState(raw))
			}
			if !u.sidebar.headerMenu.Active() {
				failf("menu button not active with its popover open")
			}
			u.sidebar.headerMenu.Popdown()
			raw.Unparent()
			return true
		}},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
}

// TestPopoverRetryDroppedOnRebind: a message menu refused (a ghost held
// the grab) is retried on idle; when its row is rebound to another
// message before that, the retry is dropped, so the old message's
// entries never show over (and act on) the new one.
func TestPopoverRetryDroppedOnRebind(t *testing.T) {
	memoryEmojiState(t)
	captureGLibLog(t)
	var r popRows
	var raw *gtk.Popover
	var bKey string
	run := steps(stepLoaded, stepOpen("alice@s.whatsapp.net"),
		uiStep{"find rows", r.find},
		uiStep{"open the picker", openPicker},
		waitMapped("picker mapped", pickerPop),
		uiStep{"raw popover refused under the picker", func(u *ui) bool {
			raw = rawPopover(r.a.bubble)
			raw.Popup()
			composerEmojiButton(u.c.Host()).close()
			r.a.bubble.QueueResize()
			return true
		}},
		idleFrames("relayout", 10),
		uiStep{"B's menu refused, row rebound before the retry", func(u *ui) bool {
			if !popoverGhost(raw) {
				failf("setup: no ghost: %s", popState(raw))
				return true
			}
			bKey = r.b.key
			r.b.menu.open(nil)
			if r.b.menu.popover.Mapped() {
				failf("setup: B's menu was not refused")
				return true
			}
			r.b.bind(u.chatView.byKey[r.a.key], false) // the list rebinds the row
			return true
		}},
		idleFrames("idle retry", 10),
		uiStep{"no stale menu", func(u *ui) bool {
			if r.b.menu.popover.IsVisible() {
				failf("menu of the previous message shown after the rebind: %s", popState(r.b.menu.popover))
			}
			if popoverGhost(raw) {
				failf("ghost kept: %s", popState(raw))
			}
			r.b.bind(u.chatView.byKey[bKey], false)
			raw.Unparent()
			return true
		}},
	)
	runUISteps(t, newExtBackend(), Options{}, run...)
}
