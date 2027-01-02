package gtkui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

func TestStartsAccent(t *testing.T) {
	for key, want := range map[uint]bool{
		gdk.KEY_dead_acute: true, gdk.KEY_dead_grave: true, gdk.KEY_dead_tilde: true,
		gdk.KEY_dead_greek: true, gdk.KEY_dead_A: true, gdk.KEY_dead_currency: true,
		gdk.KEY_dead_a: true, gdk.KEY_dead_longsolidusoverlay: true,
		gdk.KEY_Multi_key: true,
		gdk.KEY_acute:     false, gdk.KEY_asciitilde: false, gdk.KEY_a: false, gdk.KEY_ntilde: false,
		gdk.KEY_Return: false, gdk.KEY_Shift_L: false, gdk.KEY_ISO_Level3_Shift: false,
		gdk.KEY_MouseKeys_Enable: false, // numbered between the dead keys
		0:                        false, 0xffffffff: false,
	} {
		if got := startsAccent(key); got != want {
			t.Errorf("startsAccent(%#x %q) = %v", key, gdk.KeyvalName(key), got)
		}
	}
}

func inputModule(w gtk.Widgetter) any {
	return coreglib.InternObject(w).ObjectProperty("im-module")
}

// The box has GTK's simple input method for one character and its own one
// before and after.
func TestComposeIn(t *testing.T) {
	testUI(t)
	for name, box := range map[string]textInput{"text view": gtk.NewTextView(), "entry": gtk.NewText()} {
		t.Run(name, func(t *testing.T) {
			logs := captureGLibLog(t)
			preedit := func(s string) { coreglib.InternObject(box).Emit("preedit-changed", s) }
			during := ""
			press := func(shown string, taken bool) func() bool {
				return func() bool {
					during, _ = inputModule(box).(string)
					if shown != "" {
						preedit(shown)
					}
					return taken
				}
			}
			restored := func() bool { return inputModule(box) == "" }
			if !restored() {
				t.Fatalf("input method at the start: %v", inputModule(box))
			}

			if !composeIn(box, press("´", true)) || during != simpleInput {
				t.Fatalf("the key was not composed (input method %q)", during)
			}
			settleIdle(t)
			if inputModule(box) != simpleInput {
				t.Fatal("restored while the accent waits for its letter")
			}
			// The letter: the preedit ends before the character is typed, so
			// nothing may change until that is done.
			preedit("")
			if inputModule(box) != simpleInput {
				t.Fatal("restored before the character was typed")
			}
			// The next accent came first: it has the same input method still.
			preedit("`")
			settleIdle(t)
			if inputModule(box) != simpleInput {
				t.Fatal("restored in the middle of the second accent")
			}
			if composeIn(box, func() bool { t.Error("pressed again"); return true }) {
				t.Fatal("took a key the simple input method had refused")
			}
			preedit("")
			pumpUntil(t, "its own input method again", restored)

			// Two accents typed before the loop is idle end only once.
			composeIn(box, press("´", true))
			for _, s := range []string{"", "`", ""} {
				preedit(s)
			}
			settleIdle(t)
			pumpUntil(t, "restored after two quick accents", restored)

			if composeIn(box, press("", false)) {
				t.Fatal("a key nobody took counts as taken")
			}
			pumpUntil(t, "restored after a refused key", restored)
			if !composeIn(box, press("", true)) {
				t.Fatal("a key typed at once counts as refused")
			}
			pumpUntil(t, "restored after a key typed at once", restored)
			preedit("x") // nobody listens any more
			settleIdle(t)
			if !restored() {
				t.Fatal("a later preedit changed the input method")
			}
			if logs.since(0, "") != 0 {
				t.Fatalf("GTK complained: %q", logs.msgs)
			}
		})
	}
}

// settleIdle runs what is waiting for the main loop to be idle.
func settleIdle(t *testing.T) {
	t.Helper()
	done := false
	coreglib.IdleAddPriority(coreglib.PriorityLow, func() { done = true })
	pumpUntil(t, "idle", func() bool { return done })
}

// The keys are taken around the text box with the focus, in an open popover
// too: its keys never come to the window.
func TestComposeDeadKeysFollowsFocus(t *testing.T) {
	testUI(t)
	if gdk.DisplayGetDefault().Type().Name() != waylandDisplay {
		t.Skip("only on Wayland")
	}
	logs := captureGLibLog(t)
	win := gtk.NewWindow()
	t.Cleanup(win.Destroy)
	column := gtk.NewBox(gtk.OrientationVertical, 0)
	scroll := gtk.NewScrolledWindow()
	view, entry, button := gtk.NewTextView(), gtk.NewEntry(), gtk.NewButtonWithLabel("b")
	scroll.SetChild(view)
	column.Append(scroll)
	column.Append(entry)
	column.Append(button)
	pop, search := gtk.NewPopover(), gtk.NewSearchEntry()
	pop.SetChild(search)
	pop.SetParent(button)
	t.Cleanup(pop.Unparent)
	win.SetChild(column)
	around := []gtk.Widgetter{scroll, entry, search, button, column}
	count := func(w gtk.Widgetter) (n int) {
		list := gtk.BaseWidget(w).ObserveControllers()
		for i := range list.NItems() {
			if _, ok := list.Item(i).Cast().(*gtk.EventControllerKey); ok {
				n++
			}
		}
		return n
	}
	before := map[gtk.Widgetter]int{}
	for _, w := range around {
		before[w] = count(w)
	}
	view.GrabFocus() // before, as well as after
	composeDeadKeys(win)
	win.Present()
	pumpUntil(t, "mapped", win.Mapped)
	pumpFrames(t, win, 2) // a popover over a window without a frame blocks GDK
	want := func(when string, at gtk.Widgetter) {
		t.Helper()
		for i, w := range around {
			n := before[w]
			if w == at {
				n++
			}
			if got := count(w); got != n {
				t.Errorf("%s: %d key handlers on widget %d, want %d", when, got, i, n)
			}
		}
	}
	want("text view", scroll)
	entry.GrabFocus()
	want("entry", entry)
	button.GrabFocus()
	want("button", nil)
	pop.Popup()
	pumpUntil(t, "popover open", pop.Mapped)
	search.GrabFocus()
	want("entry in a popover", search)
	pop.Popdown()
	pumpUntil(t, "popover closed", func() bool { return !pop.Mapped() })
	entry.GrabFocus()
	want("entry again", entry)
	column.Remove(entry) // the box goes away with the focus
	view.GrabFocus()
	want("after a removed entry", scroll)
	if logs.since(0, "") != 0 {
		t.Fatalf("GTK complained: %q", logs.msgs)
	}
}

// Real dead keys (W4L_REAL_KEYS=1, a compositor of our own with a Spanish
// keyboard and no input method) in the two kinds of text boxes.
func TestDeadKeysRealKeys(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" || os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("set W4L_REAL_KEYS=1 on Hyprland with the es layout to send real keys")
	}
	for opt, want := range map[string]string{"kb_layout": "es", "kb_options": "compose:ralt"} {
		out, _ := exec.CommandContext(t.Context(), "hyprctl", "getoption", "input:"+opt).Output()
		if !strings.Contains(string(out), "str: "+want) {
			t.Skipf("needs input:%s = %s", opt, want)
		}
	}
	b, err := fake.New(fake.Options{Scenario: "default", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// Codes, not names: a dead key has no name of its own in a layout.
	const acute, grave, a, e, o, u, n, z, space = "code:48", "code:34", "code:38", "code:26", "code:32", "code:30", "code:57", "code:52", "code:65"
	const compose, quote = "code:108", "code:20"
	keys := func(keys ...string) uiStep {
		return uiStep{"keys", func(u *ui) bool {
			for _, key := range keys {
				mods := ""
				if m, k, ok := strings.Cut(key, "+"); ok {
					mods, key = m, k
				}
				cmd := fmt.Sprintf("hl.dsp.send_shortcut({ mods = '%s', key = '%s', window = 'class:%s' })", mods, key, u.app.ApplicationID())
				if out, err := exec.CommandContext(t.Context(), "hyprctl", "dispatch", cmd).CombinedOutput(); err != nil {
					failf("hyprctl: %v: %s", err, out)
				}
			}
			return true
		}}
	}
	want := func(text string) uiStep {
		return uiStep{"text " + text, func(u *ui) bool { return u.chatView.input.displayText() == text }}
	}
	hint := func(shown bool) uiStep {
		return uiStep{fmt.Sprintf("hint %v", shown), func(u *ui) bool { return u.chatView.input.placeholder.Visible() == shown }}
	}
	own := uiStep{"its own input method again", func(u *ui) bool { return inputModule(u.window.Focus()) == "" }}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.AliceChatID),
		uiStep{"window active", func(u *ui) bool { u.chatView.input.focus(); return u.window.IsActive() }},
		hint(true),
		// Compose first: its sequences must be there already.
		keys(compose, quote, a), want("á"), own, keys("BackSpace"), want(""), hint(true),
		keys(acute), hint(false), want(""),
		keys(a), want("á"), own,
		keys(acute, e, "SHIFT+"+acute, u, grave, o, n), want("áéüòn"), own,
		keys("SHIFT+"+acute, "SHIFT+"+u, acute, "SHIFT+"+a), want("áéüònÜÁ"), own,
		keys(acute, space), want("áéüònÜÁ'"), own,
		// Given up: the accent leaves nothing behind.
		keys(acute, "Escape"), want("áéüònÜÁ'"), own,
		keys("BackSpace", acute, "BackSpace", z), want("áéüònÜÁz"), own,
		uiStep{"into the chat search", func(u *ui) bool { return u.sidebar.search.GrabFocus() }},
		keys(acute, a, "SHIFT+"+acute, u),
		uiStep{"search text", func(u *ui) bool { return u.sidebar.search.Text() == "áü" }}, own,
	)...)
}
