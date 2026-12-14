// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// An archived chat found by a search of the main list shows an "Archived"
// tag, which screen readers hear too; rebinding without it hides it.
func TestChatRowArchivedTag(t *testing.T) {
	testUI(t)
	c := &Context{Now: func() time.Time { return chatT0 }}
	r := newChatRow(c)
	chat := model.Chat{ID: "a@s.whatsapp.net", Name: "Alice", Archived: true, LastAt: chatT0}
	r.bind(chat, false, true, chatT0)
	if !r.archTag.Visible() || r.archTag.Text() != "Archived" || !strings.HasSuffix(r.a11y, ", Archived") {
		t.Fatalf("tag visible %v text %q a11y %q", r.archTag.Visible(), r.archTag.Text(), r.a11y)
	}
	r.bind(chat, false, false, chatT0)
	if r.archTag.Visible() || strings.Contains(r.a11y, "Archived") {
		t.Fatalf("tag kept: visible %v a11y %q", r.archTag.Visible(), r.a11y)
	}
}
