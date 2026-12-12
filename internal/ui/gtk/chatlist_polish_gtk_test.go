// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// An ended timed mute loses its bell without any event: the sidebar's
// expiry timer rebinds the row.
func TestSidebarMuteExpiryGTK(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{Now: time.Now})
	win := gtk.NewWindow()
	win.SetChild(s.Root)
	win.SetDefaultSize(400, 600)
	win.Present()
	defer win.Destroy()

	until := time.Now().Add(150 * time.Millisecond)
	s.SetChats([]model.Chat{
		{ID: "a@s.whatsapp.net", Name: "Alice", LastAt: time.Now(), Muted: true, MutedUntil: until},
		{ID: "b@s.whatsapp.net", Name: "Bob", LastAt: time.Now().Add(-time.Minute), Muted: true},
	})
	if s.muteTimer == 0 || !s.muteAt.Equal(until) {
		t.Fatal("no expiry timer armed")
	}
	mc := glib.MainContextDefault()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, _ := s.list.chat("a@s.whatsapp.net")
		if !c.Muted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed mute never expired")
		}
		mc.Iteration(false)
		time.Sleep(time.Millisecond)
	}
	if b, _ := s.list.chat("b@s.whatsapp.net"); !b.Muted {
		t.Fatal("forever mute expired")
	}
	if s.muteTimer != 0 {
		t.Fatal("timer left armed without timed mutes")
	}
	for _, r := range s.rows {
		if r.id == "a@s.whatsapp.net" && r.muted.IsVisible() {
			t.Fatal("bell still shown")
		}
	}
	// A refresh after a mute ended (before the timer) clears it right away
	// and arms for the next end.
	now := time.Now()
	s.SetChats([]model.Chat{
		{ID: "d@s.whatsapp.net", Name: "D", Muted: true, MutedUntil: now.Add(-time.Millisecond)},
		{ID: "e@s.whatsapp.net", Name: "E", Muted: true, MutedUntil: now.Add(time.Hour)},
	})
	if d, _ := s.list.chat("d@s.whatsapp.net"); d.Muted {
		t.Fatal("ended mute kept by a refresh")
	}
	if !s.muteAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("timer armed for %v", s.muteAt)
	}
	// A new timed mute re-arms; Reset clears everything.
	s.SetChats([]model.Chat{{ID: "c@s.whatsapp.net", Name: "C", Muted: true, MutedUntil: time.Now().Add(time.Hour)}})
	if s.muteTimer == 0 {
		t.Fatal("not re-armed")
	}
	s.Reset()
	if s.muteTimer != 0 || s.ids.NItems() != 0 {
		t.Fatal("reset kept the timer or rows")
	}
}

// avatarBackend serves AvatarPath from a settable path/error.
type avatarBackend struct {
	sidebarBackend
	mu   sync.Mutex
	path string
	err  error
}

func (b *avatarBackend) AvatarPath(context.Context, string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.path, b.err
}

func (b *avatarBackend) set(path string, err error) {
	b.mu.Lock()
	b.path, b.err = path, err
	b.mu.Unlock()
}

// Reload (EventPictureUpdate) keeps the shown picture until the outcome:
// a new picture replaces it, a removed one falls back to the initials, a
// failed lookup keeps it.
func TestAvatarReloadKeepsImage(t *testing.T) {
	testUI(t)
	b := &avatarBackend{}
	b.set(writePNG(t, 8, 8, func(int, int) color.Color { return color.White }), nil)
	posted := make(chan func(), 8)
	c := &Context{Ctx: context.Background(), Backend: b, Post: func(f func()) { posted <- f }}
	run := func() {
		t.Helper()
		select {
		case f := <-posted:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("no posted callback")
		}
	}
	a := NewAvatar(c, "x@s.whatsapp.net", "X", 40)
	run()
	if a.image == nil || a.initials.IsVisible() {
		t.Fatal("picture not shown")
	}
	shown := a.image

	a.Reload()
	if a.image != shown || a.initials.IsVisible() {
		t.Fatal("reload flashed the initials")
	}
	run()
	if a.image != shown || a.initials.IsVisible() || a.image.Paintable() == nil {
		t.Fatal("new picture not shown in place")
	}

	b.set("", errors.New("offline"))
	a.Reload()
	select {
	case <-posted:
		t.Fatal("a failed lookup changed the avatar")
	case <-time.After(50 * time.Millisecond):
	}
	if a.image == nil {
		t.Fatal("failed lookup dropped the picture")
	}

	b.set("", nil) // picture removed
	a.Reload()
	if a.image == nil {
		t.Fatal("cleared before the outcome")
	}
	run()
	if a.image != nil || !a.initials.IsVisible() {
		t.Fatal("removed picture still shown")
	}

	// A reload overtaken by Update (another contact) is dropped.
	b.set("", nil)
	a.Reload()
	a.Update("y@s.whatsapp.net", "Y") // no picture: Update posts nothing
	run()                             // the reload's fallback, now stale
	if a.id != "y@s.whatsapp.net" || !a.initials.IsVisible() {
		t.Fatal("stale reload applied")
	}
}
