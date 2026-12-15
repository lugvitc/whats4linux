// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupMenu isolates the registries and registers the menu core.
func setupMenu(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerMessageMenuCore()
}

// newM3 is the fake m3 scenario.
func newM3(t *testing.T) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m3", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// dialogOf is the open delete dialog of u (nil = none).
func dialogOf(u *ui) *deleteDialog { return menuStateOf(u.c.Host()).dialog }

// openDialogStep opens the delete dialog of message id in the open chat.
func openDialogStep(id string) uiStep {
	return uiStep{"delete dialog " + id, func(u *ui) bool {
		h := u.c.Host()
		chat, _ := h.OpenChat()
		m, ok := h.Message(chat.ID, id)
		if !ok {
			return false
		}
		if openDeleteDialog(h, chat, m) == nil {
			failf("no dialog for %s", id)
		}
		return true
	}}
}

// visibleButtons lists the visible delete dialog buttons.
func visibleButtons(d *deleteDialog) []string {
	var out []string
	for _, b := range []*gtk.Button{d.everyone, d.forMe, d.cancel} {
		if b.Visible() {
			out = append(out, b.Label())
		}
	}
	return out
}

func TestMenuEntriesOrder(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	nop := func(MessageActionCtx) {}
	// The other M3 tasks' entries (stubs with their IDs and orders).
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Order: 10, DoubleClick: true, Activate: nop})
	registerMessageAction(MessageAction{ID: "react", Label: "React", Order: 30, Activate: nop})
	registerMessageAction(MessageAction{ID: "pin", Label: "Pin", Order: 40, Activate: nop})
	registerMessageMenuCore()

	c := &Context{Ctx: context.Background(), Backend: menuActionsBackend{}, Now: func() time.Time { return menuT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
	w := newTimelineRow(c)
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.SetDefaultSize(600, 200)
	win.Present()
	defer win.Destroy()
	prev := popupPopover
	popupPopover = func(*gtk.Popover) {}
	defer func() { popupPopover = prev }()

	cases := []struct {
		name string
		m    model.Message
		want []string
	}{
		{"own", model.Message{ID: "1", ChatID: "c", FromMe: true, Kind: model.KindText, Text: "hi", Status: model.StatusRead, At: menuT0},
			[]string{"Reply", "Copy", "React", "Pin", "Message info", "Delete"}},
		{"incoming", model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "yo", Status: model.StatusRead, At: menuT0},
			[]string{"Reply", "React", "Pin", "Copy", "Delete"}},
		{"photo", model.Message{ID: "3", ChatID: "c", Kind: model.KindImage, Status: model.StatusRead, At: menuT0},
			[]string{"Reply", "React", "Pin", "Delete"}},
		{"pending", model.Message{ID: "4", ChatID: "c", FromMe: true, Kind: model.KindText, Text: "…", Status: model.StatusPending, At: menuT0},
			[]string{"Reply", "Copy", "React", "Pin"}},
	}
	for _, tc := range cases {
		w.bind(msgRow(tc.m), false)
		if !w.menu.open(nil) {
			t.Fatalf("%s: menu did not open", tc.name)
		}
		got := popoverLabels(w.menu.popover)
		slices.Sort(got)
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: entries %v, want %v", tc.name, popoverLabels(w.menu.popover), tc.want)
		}
		w.menu.close()
	}
	// Order: reply, copy, react, pin, info, delete (the plan's table).
	w.bind(msgRow(cases[0].m), false)
	w.menu.open(nil)
	if got := popoverLabels(w.menu.popover); !slices.Equal(got, cases[0].want) {
		t.Fatalf("order %v", got)
	}
	box := w.menu.popover.Child().(*gtk.Box)
	if !gtk.BaseWidget(box.LastChild()).HasCSSClass("danger") {
		t.Fatal("delete is not danger")
	}
	w.menu.close()
}

// readClipboard reads the display clipboard's text.
func readClipboard(t *testing.T) string {
	t.Helper()
	clip := gdk.DisplayGetDefault().Clipboard()
	var text string
	done := false
	clip.ReadTextAsync(context.Background(), func(res gio.AsyncResulter) {
		s, err := clip.ReadTextFinish(res)
		if err != nil {
			t.Errorf("read clipboard: %v", err)
		}
		text, done = s, true
	})
	deadline := time.Now().Add(5 * time.Second)
	for !done && time.Now().Before(deadline) {
		glib.MainContextDefault().Iteration(false)
	}
	if !done {
		t.Fatal("clipboard read timed out")
	}
	return text
}

func TestCopyToClipboard(t *testing.T) {
	testUI(t)
	setupMenu(t)
	c := &Context{Ctx: context.Background(), Backend: menuActionsBackend{}, Now: func() time.Time { return menuT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
	w := newTimelineRow(c)
	win := gtk.NewWindow()
	win.SetChild(w.root)
	win.Present()
	defer win.Destroy()
	prev := popupPopover
	popupPopover = func(*gtk.Popover) {}
	defer func() { popupPopover = prev }()

	// The menu entry copies the plain text (formatting markers and
	// mention digits as sent, like React's innerText).
	text := "*bold* and _it_ 😀 @919800030101 https://example.com"
	w.bind(msgRow(model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: text, Status: model.StatusRead, At: menuT0}), false)
	w.menu.open(nil)
	box := w.menu.popover.Child().(*gtk.Box)
	box.FirstChild().(*gtk.Button).Emit("clicked") // Copy (first visible)
	if got := readClipboard(t); got != text {
		t.Fatalf("clipboard %q", got)
	}
	// A caption is copied too; 1 MiB of text survives.
	big := make([]byte, 1<<20)
	for i := range big {
		big[i] = 'a' + byte(i%26)
	}
	if !copyMessage(c.Host(), model.Message{Kind: model.KindImage, Text: string(big)}) || readClipboard(t) != string(big) {
		t.Fatal("big caption not copied")
	}
}

func TestDeleteDialogButtons(t *testing.T) {
	setupMenu(t)
	fb := newM3(t)
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3DirectID),
		// Own recent message: everyone, for me, cancel; no body; Cancel
		// focused.
		openDialogStep(fake.M3MsgOwnRecent),
		uiStep{"own recent", func(u *ui) bool {
			d := dialogOf(u)
			if got := visibleButtons(d); !slices.Equal(got, []string{"Delete for everyone", "Delete for me", "Cancel"}) {
				failf("own recent buttons %v", got)
			}
			if d.body.Visible() || d.title.Text() != "Delete message?" || u.fullPages.top() != deletePageID {
				failf("own recent dialog")
			}
			if !gtk.BaseWidget(d.cancel).IsFocus() {
				failf("cancel not focused")
			}
			d.cancel.Emit("clicked")
			if dialogOf(u) != nil || u.fullPages.top() != "" || !d.finished {
				failf("cancel did not close")
			}
			return true
		}},
		// Own old message: only for me.
		openDialogStep(fake.M3MsgOwnOld),
		uiStep{"own old", func(u *ui) bool {
			d := dialogOf(u)
			if got := visibleButtons(d); !slices.Equal(got, []string{"Delete for me", "Cancel"}) {
				failf("own old buttons %v", got)
			}
			// A stale "everyone" (window passed meanwhile) toasts the error.
			d.run(true)
			return true
		}},
		uiStep{"expired toast", func(u *ui) bool {
			return toast(u) == "You can no longer delete this message for everyone" && dialogOf(u) == nil
		}},
		// Delete for me removes the row through the backend's event.
		openDialogStep(fake.M3MsgOwnRecent),
		uiStep{"delete for me", func(u *ui) bool {
			dialogOf(u).forMe.Emit("clicked")
			return true
		}},
		uiStep{"removed", func(u *ui) bool {
			_, ok := u.c.Host().Message(fake.M3DirectID, fake.M3MsgOwnRecent)
			return !ok && dialogOf(u) == nil
		}},
		// Others' message in a group we administer: the body names the
		// sender; "everyone" appears once the admin status answers.
		stepOpen(fake.M3GroupID),
		openDialogStep(fake.M3MsgOwnOtherGroup),
		uiStep{"admin on others'", func(u *ui) bool {
			d := dialogOf(u)
			if d.body.Text() != "Delete message from Hiroshi Tanaka?" || !d.body.Visible() {
				failf("others body %q", d.body.Text())
			}
			return slices.Equal(visibleButtons(d), []string{"Delete for everyone", "Delete for me", "Cancel"})
		}},
		uiStep{"revoke", func(u *ui) bool {
			dialogOf(u).everyone.Emit("clicked")
			return true
		}},
		uiStep{"revoked", func(u *ui) bool {
			m, ok := u.c.Host().Message(fake.M3GroupID, fake.M3MsgOwnOtherGroup)
			return ok && m.Deleted
		}},
		// A notice offers no dialog.
		uiStep{"notice", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			if openDeleteDialog(h, chat, model.Message{ID: "n", ChatID: chat.ID, Kind: model.KindPinNotice}) != nil {
				failf("dialog for a notice")
			}
			return true
		}},
	)...)
}

func TestDeleteDialogEscape(t *testing.T) {
	setupMenu(t)
	fb := newM3(t)
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3DirectID),
		openDialogStep(fake.M3MsgOwnRecent),
		uiStep{"escape", func(u *ui) bool {
			d := dialogOf(u)
			if !pressShortcut(u.window, "Escape") && !u.fullPages.close("") {
				failf("escape not handled")
			}
			if dialogOf(u) != nil || !d.finished || u.fullPages.top() != "" {
				failf("escape did not close")
			}
			// A late button press does nothing.
			d.run(false)
			d.dismiss()
			return true
		}},
		uiStep{"kept", func(u *ui) bool {
			_, ok := u.c.Host().Message(fake.M3DirectID, fake.M3MsgOwnRecent)
			return ok
		}},
		// Card controls must keep their own click sequences. Only a click
		// that both starts and ends on the backdrop should cancel.
		openDialogStep(fake.M3MsgOwnRecent),
		uiStep{"backdrop", func(u *ui) bool {
			d := dialogOf(u)
			if !d.cancel.Mapped() || d.cancel.Width() == 0 {
				return false
			}
			clickOn := func(box *gtk.Box) *gtk.GestureClick {
				ctrls := box.ObserveControllers()
				for i := uint(0); i < ctrls.NItems(); i++ {
					if g, ok := ctrls.Item(i).Cast().(*gtk.GestureClick); ok {
						return g
					}
				}
				return nil
			}
			if clickOn(d.card) != nil {
				failf("card intercepts child button clicks")
				return true
			}
			g := clickOn(d.root)
			if g == nil {
				failf("missing backdrop gesture")
				return true
			}
			for _, b := range []*gtk.Button{d.cancel, d.forMe, d.everyone} {
				x, y, ok := pointIn(b, d.root, float64(b.Width())/2, float64(b.Height())/2)
				if !ok || !b.Visible() {
					failf("missing button %q", b.Label())
					return true
				}
				g.Emit("pressed", 1, x, y)
				g.Emit("released", 1, x, y)
				g.Emit("pressed", 1, x, y)
				g.Emit("released", 1, 2.0, 2.0)
				g.Emit("pressed", 1, 2.0, 2.0)
				g.Emit("released", 1, x, y)
				if d.finished {
					failf("backdrop intercepted %q", b.Label())
					return true
				}
			}
			g.Emit("pressed", 1, 2.0, 2.0)
			g.Emit("released", 1, 2.0, 2.0)
			return dialogOf(u) == nil && u.fullPages.top() == ""
		}},
		// The message deleted from another device closes the dialog; a
		// revoke hides "everyone".
		openDialogStep(fake.M3MsgOwnRecent),
		uiStep{"revoked elsewhere", func(u *ui) bool {
			onDialogEvent(u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: fake.M3DirectID,
				MessageIDs: []string{fake.M3MsgOwnRecent}})
			d := dialogOf(u)
			if d == nil || d.everyone.Visible() || !d.forMe.Visible() {
				failf("revoke did not hide everyone")
			}
			onDialogEvent(u.c.Host(), model.Event{Type: model.EventMessageRemoved, ChatID: fake.M3DirectID,
				MessageIDs: []string{"other"}})
			if dialogOf(u) == nil {
				failf("unrelated removal closed the dialog")
			}
			go fb.DeleteForMe(context.Background(), fake.M3DirectID, []string{fake.M3MsgOwnRecent})
			return true
		}},
		uiStep{"closed by removal", func(u *ui) bool { return dialogOf(u) == nil && u.fullPages.top() == "" }},
	)...)
}

// TestDeleteDialogWithoutCapabilities: no MessageActions, no dialog; no
// window, no dialog.
func TestDeleteDialogWithoutCapabilities(t *testing.T) {
	setupMenu(t)
	runUISteps(t, bareBackend{newM3(t)}, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3DirectID),
		uiStep{"bare", func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, ok := h.Message(chat.ID, fake.M3MsgOwnRecent)
			if !ok {
				return false
			}
			if openDeleteDialog(h, chat, m) != nil || openMessageInfo(h, chat, m) != nil {
				failf("opened without MessageActions")
			}
			return true
		}},
	)...)
	c := &Context{Backend: menuActionsBackend{}}
	if openDeleteDialog(c.Host(), menuDirect, model.Message{ID: "1", FromMe: true, Status: model.StatusRead}) != nil {
		t.Fatal("dialog without a window")
	}
}

// TestCopyDisplayedText: Copy puts the text as the bubble shows it, with
// mentions as "@Name" (WhatsApp Web), not the raw JID digits.
func TestCopyDisplayedText(t *testing.T) {
	setupMenu(t)
	const mentionMsg = "m3-g-05" // Lucía: "@<Kavya's digits> can you share the test accounts?"
	const want = "@Kavya Iyer can you share the test accounts?"
	var copied string
	runUISteps(t, newM3(t), Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3GroupID),
		uiStep{"name known", func(u *ui) bool {
			m, ok := u.c.Host().Message(fake.M3GroupID, mentionMsg)
			return ok && copyText(u.c.Host(), m) == want
		}},
		uiStep{"copy", func(u *ui) bool {
			m, _ := u.c.Host().Message(fake.M3GroupID, mentionMsg)
			if m.Text == want {
				failf("fixture text already has the name")
			}
			if !copyMessage(u.c.Host(), m) {
				failf("nothing copied")
			}
			copied = readClipboard(t)
			return true
		}},
	)...)
	if copied != want {
		t.Fatalf("clipboard %q, want %q", copied, want)
	}
}
