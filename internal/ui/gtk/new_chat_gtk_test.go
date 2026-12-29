// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

type phoneSidebarBackend struct{ *sidebarBackend }

func (b phoneSidebarBackend) LookupPhone(_ context.Context, q string) (model.Contact, error) {
	if q != "+14155550123" {
		return model.Contact{}, model.ErrInvalid
	}
	return model.Contact{JID: "14155550123@s.whatsapp.net", Phone: q}, nil
}

func TestUnsavedNumberDrawer(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	s, q := newTestSidebar(t, phoneSidebarBackend{newSidebarBackend()})
	win := gtk.NewWindow()
	win.SetChild(s.Root)
	defer win.Destroy()
	var opened model.Chat
	s.OnSelect = func(c model.Chat) { opened = c }
	s.search.SetText("+14155550123")
	if !s.numberAction.Visible() {
		t.Fatal("phone shortcut hidden")
	}
	s.numberAction.Emit("clicked")
	if s.compose == nil || s.compose.root.VisibleChildName() != "number" {
		t.Fatal("phone drawer missing")
	}
	s.escape()
	if s.compose.root.VisibleChildName() != "contacts" {
		t.Fatal("back to contacts")
	}
	s.compose.phone(s.search.Text())
	entry := findCSS(s.compose.root.VisibleChild(), "entry").(*gtk.Entry)
	entry.Emit("activate")
	for opened.ID == "" {
		q.runOne(t)
	}
	if opened.ID != "14155550123@s.whatsapp.net" || s.compose != nil || opened.Kind != model.ChatDirect {
		t.Fatalf("opened %+v", opened)
	}
}
