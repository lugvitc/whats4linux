//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestVideoAccessibleName(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "Video", -time.Second: "Video", 19 * time.Second: "Video, 0:19", 61 * time.Minute: "Video, 1:01:00",
	} {
		if got := videoAccessibleName(d); got != want {
			t.Errorf("videoAccessibleName(%v) = %q, want %q", d, got, want)
		}
	}
}

// Screen readers need a button with an action: the picture is presentation,
// a transparent focusable button above it activates the part.
func TestImagePartActivatorForAT(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	c := mediaContext(&stubBackend{})
	p := newImagePart(c.host()).(*mediaPart)
	if p.act == nil || p.act.AccessibleRole() != gtk.AccessibleRoleButton || !p.act.Focusable() || p.act.CanTarget() {
		t.Fatal("activator is not a focusable, pointer-transparent button")
	}
	if p.pic.Focusable() || p.pic.AccessibleRole() != gtk.AccessibleRolePresentation {
		t.Fatal("picture still exposed to AT/keyboard")
	}
	activated := 0
	p.onActivateReady = func() bool { activated++; return true }
	p.Bind(BubbleBinding{Host: c.host(), Msg: readyImage("a", absTestdata(t, "still.webp"), 100, 100)})
	showInWindow(t, p.Root())
	p.act.Emit("clicked") // where a screen reader's click action ends
	if activated != 1 {
		t.Fatalf("activation count %d", activated)
	}
	// An expired media has nothing to activate.
	exp := readyImage("e", "", 100, 100)
	exp.Media.State = model.MediaExpired
	p.Bind(BubbleBinding{Host: c.host(), Msg: exp})
	if p.act.IsSensitive() {
		t.Fatal("activator sensitive for expired media")
	}
	if c := cursorName(p.pic); c != "" { // a click does nothing
		t.Fatalf("expired picture cursor %q", c)
	}
	p.Bind(BubbleBinding{Host: c.host(), Msg: readyImage("a", absTestdata(t, "still.webp"), 100, 100)})
	if !p.act.IsSensitive() {
		t.Fatal("activator insensitive again after a rebind to ready media")
	}
	if c := cursorName(p.pic); c != "pointer" {
		t.Fatalf("ready picture cursor %q", c)
	}
	// Unbound: nothing to open.
	p.Unbind()
	p.act.Emit("clicked")
	if activated != 1 {
		t.Fatal("activated while unbound")
	}
}

func TestVideoPartActivatorForAT(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	v := newVideoPart(mediaContext(&stubBackend{}).host()).(*videoPart)
	if v.act == nil || v.act.AccessibleRole() != gtk.AccessibleRoleButton || !v.act.Focusable() || v.act.CanTarget() ||
		v.pic.Focusable() {
		t.Fatal("video activator wrong")
	}
	// An expired video has nothing to open: no hand over it.
	h := mediaContext(&stubBackend{}).host()
	msg := func(state model.MediaState) model.Message {
		return model.Message{ID: "v", ChatID: "c@s.whatsapp.net", Kind: model.KindVideo,
			Media: &model.Media{State: state, Width: 100, Height: 100}}
	}
	v.Bind(BubbleBinding{Host: h, Msg: msg(model.MediaExpired)})
	if c := cursorName(v.pic); c != "" {
		t.Fatalf("expired video cursor %q", c)
	}
	v.Bind(BubbleBinding{Host: h, Msg: msg(model.MediaRemote)})
	if c := cursorName(v.pic); c != "pointer" {
		t.Fatalf("remote video cursor %q", c)
	}
	v.Unbind()
}

// The emoji button keeps the "button" role with a short explicit name (set
// through setAccessibleLabel; GTK offers no public getter to read it back)
// and its lazily built popover still opens.
func TestEmojiButtonRoleAndPopover(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerEmojiComposer()
	h := mediaContext(&stubBackend{}).host()
	b := newEmojiButton(h).(*emojiButton)
	if b.btn.AccessibleRole() != gtk.AccessibleRoleButton {
		t.Fatal("emoji button is not a button")
	}
	b.ensure()
	if b.pop == nil || b.tray == nil {
		t.Fatal("popover not built")
	}
}
