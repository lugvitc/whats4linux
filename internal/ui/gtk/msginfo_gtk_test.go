// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// infoPanelOf is the open message info panel of u (nil = none).
func infoPanelOf(u *ui) *msgInfoPanel { return menuStateOf(u.c.Host()).info }

// openInfoStep opens the info panel of message id in the open chat and
// waits for its first load.
func openInfoStep(id string) []uiStep {
	return []uiStep{
		{"open info " + id, func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, ok := h.Message(chat.ID, id)
			if !ok {
				return false
			}
			if openMessageInfo(h, chat, m) == nil {
				failf("no info panel for %s", id)
			}
			return true
		}},
		{"info loaded " + id, func(u *ui) bool {
			p := infoPanelOf(u)
			return p != nil && p.msgID == id && !p.loading && u.c.Host().SidePanelID() == msgInfoPanelID
		}},
	}
}

// recipientStatus is the reported status of jid in the open panel.
func recipientStatus(p *msgInfoPanel, jid string) model.MessageStatus {
	if p == nil || p.info == nil {
		return -1
	}
	for _, r := range p.info.Recipients {
		if r.JID == jid {
			return r.Status
		}
	}
	return -1
}

func TestMessageInfoPanel(t *testing.T) {
	setupMenu(t)
	fb := newM3(t)
	const hiroshi = "919800030105@s.whatsapp.net" // ps[5] of the m3 fixtures: Sent
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3GroupID),
		openInfoStep(fake.M3MsgReceipts),
		uiStep{"group sections", func(u *ui) bool {
			p := infoPanelOf(u)
			if !p.loaded || p.stack.VisibleChildName() != "info" || p.empty.Visible() {
				failf("group not shown")
			}
			got := labels(p.sections)
			for _, want := range []string{"Read by", "Played by", "Delivered to", "Sent to",
				"Kavya Iyer", "Marco Rossi", "Lucía Fernández", "Owen Brooks", "Fatima Zahra", "Hiroshi Tanaka", "~237128834596345"} {
				if !slices.Contains(got, want) {
					failf("group panel lacks %q: %v", want, got)
				}
			}
			if !hasLabel(p.root, "Final build is up for testing, please try it before 6 pm") {
				failf("no bubble preview")
			}
			if p.status != model.StatusSent {
				failf("preview status %v", p.status)
			}
			if recipientStatus(p, hiroshi) != model.StatusSent {
				failf("hiroshi %v", recipientStatus(p, hiroshi))
			}
			return true
		}},
		// A receipt from a member refreshes the panel (debounced).
		uiStep{"receipt", func(u *ui) bool {
			go fb.SimulateReceipt(fake.M3GroupID, fake.M3MsgReceipts, hiroshi, model.StatusRead)
			return true
		}},
		uiStep{"refreshed", func(u *ui) bool {
			p := infoPanelOf(u)
			return recipientStatus(p, hiroshi) == model.StatusRead && p.refresh == 0
		}},
		// Unrelated events change nothing; a status event raises the ticks.
		uiStep{"status event", func(u *ui) bool {
			h := u.c.Host()
			p := infoPanelOf(u)
			onMessageMenuEvent(h, model.Event{Type: model.EventReceipt, ChatID: fake.M3GroupID, MessageIDs: []string{"other"}})
			if p.refresh != 0 {
				failf("unrelated receipt scheduled a refresh")
			}
			onMessageMenuEvent(h, model.Event{Type: model.EventMessageStatus, ChatID: fake.M3GroupID,
				MessageIDs: []string{fake.M3MsgReceipts}, NewStatus: model.StatusRead})
			if p.status != model.StatusRead || !p.ticks.HasCSSClass("read") || p.refresh == 0 {
				failf("status event: %v", p.status)
			}
			p.scheduleRefresh() // coalesced
			return true
		}},
		uiStep{"status refreshed", func(u *ui) bool { p := infoPanelOf(u); return p.refresh == 0 && !p.loading }},
		// Deleting the message for me closes the panel.
		uiStep{"delete", func(u *ui) bool {
			go fb.DeleteForMe(context.Background(), fake.M3GroupID, []string{fake.M3MsgReceipts})
			return true
		}},
		uiStep{"closed on removal", func(u *ui) bool {
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// Direct chat: "Read" and "Delivered" rows with times, no avatars.
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgReceiptsDirect),
		uiStep{"direct rows", func(u *ui) bool {
			p := infoPanelOf(u)
			got := labels(p.sections)
			if !slices.Contains(got, "Read") || !slices.Contains(got, "Delivered") || slices.Contains(got, "Read by") {
				failf("direct sections %v", got)
			}
			if len(got) != 4 { // two titles, two times
				failf("direct labels %v", got)
			}
			if len(p.info.Recipients) != 1 {
				failf("direct recipients %d", len(p.info.Recipients))
			}
			return true
		}},
		// Revoked elsewhere: the panel closes too.
		uiStep{"revoke closes", func(u *ui) bool {
			onMessageMenuEvent(u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: fake.M3DirectID,
				MessageIDs: []string{fake.M3MsgReceiptsDirect}})
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// A chat switch closes it.
		openInfoStep(fake.M3MsgReceiptsDirect),
		stepOpen(fake.M3GroupID),
		uiStep{"chat switch closes", func(u *ui) bool {
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// Not our message: the backend refuses; the error page offers a
		// retry.
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgQuoteTarget),
		uiStep{"error page", func(u *ui) bool {
			p := infoPanelOf(u)
			if p.loaded || p.stack.VisibleChildName() != "error" {
				failf("error page not shown: %s", p.stack.VisibleChildName())
			}
			if !hasLabel(p.root, "Couldn't load message info") {
				failf("no error text")
			}
			p.load(false) // retry
			return true
		}},
		uiStep{"retry fails again", func(u *ui) bool {
			p := infoPanelOf(u)
			return !p.loading && p.stack.VisibleChildName() == "error"
		}},
		// Replacing the panel closes the old one; a late result is dropped.
		uiStep{"replace", func(u *ui) bool {
			old := infoPanelOf(u)
			gen := old.gen
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgReceiptsDirect)
			p := openMessageInfo(h, chat, m)
			if !old.closed || infoPanelOf(u) != p {
				failf("old panel not closed")
			}
			old.loadResult(gen, model.MessageInfo{}, nil)
			old.load(false)
			old.scheduleRefresh()
			if old.info != nil || old.refresh != 0 {
				failf("closed panel changed")
			}
			return true
		}},
		uiStep{"replacement loaded", func(u *ui) bool { p := infoPanelOf(u); return p.loaded && !p.loading }},
		uiStep{"close", func(u *ui) bool {
			u.c.Host().CloseSidePanel(msgInfoPanelID)
			return infoPanelOf(u) == nil
		}},
	)...)
}

// TestMessageInfoEmpty: a message nobody has a receipt for (a group
// without a known roster) shows the empty note.
func TestMessageInfoEmpty(t *testing.T) {
	setupMenu(t)
	runUISteps(t, newM3(t), Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgReceiptsDirect),
		uiStep{"empty", func(u *ui) bool {
			p := infoPanelOf(u)
			p.loadResult(p.gen, model.MessageInfo{ChatID: "x@g.us", Status: model.StatusRead}, nil)
			if !p.empty.Visible() || len(labels(p.sections)) != 0 || p.status != model.StatusRead {
				failf("empty note")
			}
			// An error after a load keeps the shown report.
			p.loadResult(p.gen, model.MessageInfo{}, model.ErrNotFound)
			if p.stack.VisibleChildName() != "info" {
				failf("error replaced the report")
			}
			// A cancelled load after close is ignored.
			p.loadResult(p.gen, model.MessageInfo{}, context.Canceled)
			return true
		}},
	)...)
}
