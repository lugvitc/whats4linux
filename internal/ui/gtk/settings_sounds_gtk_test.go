// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// prefTestRegister re-registers T8's UI extensions after isolateExtensions.
func prefTestRegister(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerEventHandler(model.EventMessageStatus, "outgoing-sound", outgoingSound)
	registerStartup("emoji-replace", installEmojiReplace)
}

// prefTestSent records sent GNotifications by ID.
func prefTestSent(t *testing.T) *[]string {
	t.Helper()
	var sent []string
	prev := notifyPrefSend
	t.Cleanup(func() { notifyPrefSend = prev })
	notifyPrefSend = func(_ *gtk.Application, id string, _ *gio.Notification) { sent = append(sent, id) }
	return &sent
}

func prefTestApply(u *ui, f func(*model.Settings)) {
	h := u.c.Host()
	s := h.Prefs()
	f(&s)
	h.ApplyPrefs(s)
}

func TestNotifyBannerGate(t *testing.T) {
	prefTestRegister(t)
	dnd := false
	played := notifyPrefTestSeams(t, &dnd)
	sent := prefTestSent(t)
	b := newExtBackend()
	note := func(chat string) model.Event {
		return model.Event{Type: model.EventNotify, ChatID: chat, Notification: &model.Notification{ChatID: chat, MessageID: "m", Title: "T", Body: "B"}}
	}
	var mark time.Time
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"switch off: sound only", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) {
				s.MessageNotifications, s.IncomingSounds = false, true
				s.IncomingMessageSound = model.SoundPresetSoft
			})
			b.events <- note("alice@s.whatsapp.net")
			mark = time.Now()
			return true
		}},
		uiStep{"sound played, no banner", func(u *ui) bool {
			if len(*played) == 0 || time.Since(mark) < 300*time.Millisecond {
				return false
			}
			if len(*sent) != 0 || !slices.Equal(*played, []soundKind{soundIncomingSoft}) {
				failf("switch off: sent %v played %v", *sent, *played)
			}
			return true
		}},
		uiStep{"switch on, sounds off", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.MessageNotifications, s.IncomingSounds = true, false })
			b.events <- note("bob@s.whatsapp.net")
			return true
		}},
		uiStep{"banner, no sound", func(u *ui) bool {
			if len(*sent) == 0 {
				return false
			}
			if !slices.Equal(*sent, []string{notificationID("bob@s.whatsapp.net")}) || len(*played) != 1 {
				failf("switch on: sent %v played %v", *sent, *played)
			}
			return true
		}},
		uiStep{"both on, do not disturb", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.MessageNotifications, s.IncomingSounds = true, true })
			dnd = true
			b.events <- note("alice@s.whatsapp.net")
			return true
		}},
		uiStep{"banner, no sound in DND", func(u *ui) bool {
			if len(*sent) < 2 {
				return false
			}
			if len(*played) != 1 {
				failf("DND played %v", *played)
			}
			dnd = false
			return true
		}},
		uiStep{"burst", func(u *ui) bool {
			// The seam clock advances 2 s per call: use the real throttle
			// with a frozen clock instead.
			now := time.Now()
			notifyPrefNow = func() time.Time { return now }
			for range 5 {
				b.events <- note("alice@s.whatsapp.net")
			}
			return true
		}},
		uiStep{"one sound per burst", func(u *ui) bool {
			if len(*sent) < 7 {
				return false
			}
			if len(*played) != 2 {
				failf("burst played %v", *played)
			}
			return true
		}},
		uiStep{"settings toggled mid-burst", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.MessageNotifications = false })
			b.events <- note("bob@s.whatsapp.net")
			mark = time.Now()
			return true
		}},
		uiStep{"no banner after the switch went off", func(u *ui) bool {
			if time.Since(mark) < 300*time.Millisecond {
				return false
			}
			if len(*sent) != 7 {
				failf("banner after switch off: %v", *sent)
			}
			return true
		}},
	)...)
}

func TestOutgoingSound(t *testing.T) {
	prefTestRegister(t)
	dnd := false
	played := notifyPrefTestSeams(t, &dnd)
	b := newExtBackend()
	sent := func(st model.MessageStatus) uiStep {
		return uiStep{"status", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventMessageStatus, ChatID: "alice@s.whatsapp.net", MessageIDs: []string{"s1"}, NewStatus: st}
			return true
		}}
	}
	var mark time.Time
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		sent(model.StatusDelivered),
		sent(model.StatusSent),
		uiStep{"sound after the server ack", func(u *ui) bool {
			if len(*played) == 0 {
				return false
			}
			if !slices.Equal(*played, []soundKind{soundOutgoing}) {
				failf("played %v", *played)
			}
			prefTestApply(u, func(s *model.Settings) { s.OutgoingSounds = false })
			mark = time.Now()
			return true
		}},
		sent(model.StatusSent),
		uiStep{"no sound when off", func(u *ui) bool {
			if time.Since(mark) < 300*time.Millisecond {
				return false
			}
			if len(*played) != 1 {
				failf("played with outgoing sounds off: %v", *played)
			}
			return true
		}},
	)...)
}

func TestEmojiReplaceUndo(t *testing.T) {
	prefTestRegister(t)
	b := newExtBackend()
	var buf *gtk.TextBuffer
	// typeText inserts text one character at a time like the text view
	// does for keystrokes (one user action each).
	typeText := func(s string) {
		for _, r := range s {
			buf.BeginUserAction()
			buf.InsertInteractiveAtCursor(string(r), true)
			buf.EndUserAction()
		}
	}
	text := func() string { start, end := buf.Bounds(); return buf.Text(start, end, true) }
	expect := func(name, want string) uiStep {
		return uiStep{name, func(u *ui) bool { return text() == want }}
	}
	settle := func(name, want string) []uiStep {
		var at time.Time
		return []uiStep{
			{name + " (start)", func(u *ui) bool { at = time.Now(); return true }},
			{name, func(u *ui) bool {
				if time.Since(at) < 150*time.Millisecond {
					return false
				}
				if got := text(); got != want {
					failf("%s: %q, want %q", name, got, want)
				}
				return true
			}},
		}
	}
	act := func(name string, f func(u *ui)) uiStep {
		return uiStep{name, func(u *ui) bool { f(u); return true }}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		act("type", func(u *ui) {
			buf = u.chatView.input.buf
			typeText("hi :)")
			if text() != "hi :)" {
				failf("no separator yet: %q", text())
			}
			typeText(" ")
		}),
		expect("replaced", "hi 🙂 "),
		act("undo", func(u *ui) { buf.Undo() }),
		settle("undo restores the smiley", "hi :) "),
		act("fast typing", func(u *ui) {
			buf.SetText("")
			typeText("<3 and more") // no idle between keystrokes
		}),
		expect("replaced despite later typing", "❤️ and more"),
		act("in code", func(u *ui) { buf.SetText(""); typeText("`x :) ") }),
		settle("code untouched", "`x :) "),
		act("paste", func(u *ui) { buf.SetText(""); buf.InsertAtCursor(":) ") }),
		settle("paste untouched", ":) "),
		act("off", func(u *ui) {
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = false })
			buf.SetText("")
			typeText(":D ")
		}),
		settle("off: untouched", ":D "),
		act("switched off before the idle", func(u *ui) {
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = true })
			buf.SetText("")
			typeText(":D ")
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = false })
		}),
		settle("late off: untouched", ":D "),
		act("deleted before the idle", func(u *ui) {
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = true })
			buf.SetText("")
			typeText(":P ")
			buf.SetText("")
		}),
		settle("deleted: nothing", ""),
		act("newline", func(u *ui) { buf.SetText("a"); buf.PlaceCursor(buf.EndIter()); typeText("\n(y)\n") }),
		expect("after newline", "a\n👍\n"),
	)...)
}

// The GNOME do-not-disturb lookup is done once and never fails where the
// schema is missing (its answer is the desktop's, so only the caching is
// checked).
func TestNotifyPrefDesktopDND(t *testing.T) {
	prevS, prevL := notifyPrefGNOME, notifyPrefGNOMELooked
	t.Cleanup(func() { notifyPrefGNOME, notifyPrefGNOMELooked = prevS, prevL })
	notifyPrefGNOME, notifyPrefGNOMELooked = nil, false
	first := notifyPrefDesktopDND()
	if !notifyPrefGNOMELooked {
		t.Fatal("lookup not cached")
	}
	held := notifyPrefGNOME
	if second := notifyPrefDesktopDND(); second != first || notifyPrefGNOME != held {
		t.Fatalf("second lookup differs: %v vs %v", first, second)
	}
}

// Enter replaces a smiley that ends the text before the composer sends
// it; not when the caret is elsewhere, the setting is off, a composition
// runs or the smiley is in a pre block.
func TestEmojiReplaceOnEnter(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	var r *emojiReplacer
	set := func(u *ui, text string, caretEnd bool) {
		buf := u.chatView.input.buf
		buf.SetText(text)
		if caretEnd {
			buf.PlaceCursor(buf.EndIter())
		} else {
			buf.PlaceCursor(buf.StartIter())
		}
	}
	text := func(u *ui) string { return u.chatView.input.text() }
	check := func(name, in string, caretEnd bool, want string) uiStep {
		return uiStep{name, func(u *ui) bool {
			set(u, in, caretEnd)
			r.trailing()
			if got := text(u); got != want {
				failf("%s: %q, want %q", name, got, want)
			}
			return true
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"attach", func(u *ui) bool {
			if r = attachEmojiReplace(u.c.Host()); r == nil {
				failf("no replacer")
			}
			return true
		}},
		check("trailing smiley", "line one\nok :)", true, "line one\nok 🙂"),
		uiStep{"undo", func(u *ui) bool {
			u.chatView.input.buf.Undo()
			if got := text(u); got != "line one\nok :)" {
				failf("undo: %q", got)
			}
			return true
		}},
		uiStep{"capture order", func(u *ui) bool {
			// GTK runs capture handlers from the window down: the
			// replacer's controller sits on an ancestor of the text view,
			// whose own Enter handler (the composer's) is in the capture
			// phase on the view itself, so the replacer always runs first.
			view := u.c.Host().ComposerView()
			owner := r.keys.Widget()
			if r.keys.PropagationPhase() != gtk.PhaseCapture || owner == nil || !gtk.BaseWidget(view).IsAncestor(owner) {
				failf("replacer not in the capture phase on an ancestor of the text view")
			}
			// enterKey (the controller's handler) never consumes the key,
			// so the composer still sends. (gotk4 v0.3.1 cannot emit
			// key-pressed: its boolean return is not marshalled.)
			set(u, "ok :)", true)
			if r.enterKey(gdk.KEY_Return, 0) {
				failf("replacer consumed Enter")
			}
			if got := text(u); got != "ok 🙂" {
				failf("emitted Enter: %q", got)
			}
			return true
		}},
		uiStep{"modifiers follow the send rule", func(u *ui) bool {
			k := u.chatView.input
			var list func() // editing the text hides a suggestion list
			try := func(name string, key uint, state gdk.ModifierType, want string) {
				set(u, "ok :)", true)
				if list != nil {
					list()
				}
				r.enterKey(key, state)
				k.hideSuggestions()
				if got := text(u); got != want {
					failf("%s: %q, want %q", name, got, want)
				}
			}
			try("shift+enter inserts a newline", gdk.KEY_Return, gdk.ShiftMask, "ok :)")
			try("other key", gdk.KEY_a, 0, "ok :)")
			try("keypad enter sends", gdk.KEY_KP_Enter, 0, "ok 🙂")
			list = func() { k.popup.show([]view.Member{{JID: "1@s.whatsapp.net"}}, k.caretRect(0)) }
			try("mention list takes enter", gdk.KEY_Return, 0, "ok :)")
			list = func() { k.emojiPop.show([]emojiSuggestion{{"X", "x"}}, k.caretRect(0)) }
			try("emoji list takes enter", gdk.KEY_Return, 0, "ok :)")
			list = nil
			prefTestApply(u, func(s *model.Settings) { s.EnterIsSend = false })
			try("enter inserts a newline", gdk.KEY_Return, 0, "ok :)")
			try("ctrl+enter sends", gdk.KEY_Return, gdk.ControlMask, "ok 🙂")
			prefTestApply(u, func(s *model.Settings) { s.EnterIsSend = true })
			return true
		}},
		check("caret not at the end", "ok :)", false, "ok :)"),
		check("in a pre block", "```\nok :)", true, "```\nok :)"),
		check("in a URL", "https://x.y/:)", true, "https://x.y/:)"),
		uiStep{"setting off", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = false })
			return true
		}},
		check("off", "ok :)", true, "ok :)"),
		uiStep{"setting on, composing", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.ReplaceTextWithEmojis = true })
			u.chatView.input.preedit = true
			return true
		}},
		check("preedit", "ok :)", true, "ok :)"),
		uiStep{"composition ends", func(u *ui) bool { u.chatView.input.preedit = false; return true }},
		uiStep{"typed separator on a later line of a pre block", func(u *ui) bool {
			set(u, "```\nx", true)
			buf := u.chatView.input.buf
			for _, ch := range []string{"\n", ":", ")", " "} {
				buf.BeginUserAction()
				buf.InsertInteractiveAtCursor(ch, true)
				buf.EndUserAction()
			}
			return true
		}},
		uiStep{"pre untouched", func(u *ui) bool {
			if got := text(u); got != "```\nx\n:) " {
				failf("pre: %q", got)
			}
			return true
		}},
	)...)
}
