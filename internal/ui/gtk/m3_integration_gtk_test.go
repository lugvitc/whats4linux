// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// M3 integration (T12): display tests.

const lateJID = "4477001@s.whatsapp.net"

// A name that resolves after the rows were bound reaches the quote part
// and the pin notice pill (names generation in BubbleBinding / system rows).
func TestLateNamesReachQuoteAndNotice(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	registerPinExtensions()
	b := newExtBackend()
	b.names[lateJID] = "Late Larry"
	const g = "grp@g.us"
	msgs := mkMsgs(g, 4, extT0.Add(-3*time.Hour), "gq")
	msgs = append(msgs,
		model.Message{ID: "notice", ChatID: g, Kind: model.KindPinNotice, SenderID: lateJID,
			ReplyToID: "gq0001", At: extT0.Add(-2 * time.Hour), Status: model.StatusRead},
		model.Message{ID: "reply", ChatID: g, Kind: model.KindText, Text: "agreed", FromMe: true, SenderID: "me@s.whatsapp.net",
			ReplyToID: "gone", At: extT0.Add(-time.Hour), Status: model.StatusRead,
			Quote: &model.Quote{MessageID: "gone", SenderID: lateJID, Kind: model.KindText, Text: "old words"}},
	)
	b.msgs[g] = msgs
	noticeText := func(u *ui) string {
		w := u.chatView.bound["m_notice"]
		if w == nil || w.system == nil {
			return ""
		}
		switch c := w.system.FirstChild().(type) {
		case *gtk.Button:
			if l, ok := c.Child().(*gtk.Label); ok {
				return l.Text()
			}
		case *gtk.Label:
			return c.Text()
		}
		return ""
	}
	quoteName := func(u *ui) string {
		w := u.chatView.bound["m_reply"]
		if w == nil || w.parts == nil || w.parts.slots[SlotQuote] == nil {
			return ""
		}
		p, ok := w.parts.slots[SlotQuote].parts["quote"].(*quotePart)
		if !ok {
			return ""
		}
		return p.view.name.Text()
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(g),
		uiStep{"names resolved", func(u *ui) bool {
			return noticeText(u) == "Late Larry pinned a message" && quoteName(u) == "Late Larry"
		}},
	)...)
}
