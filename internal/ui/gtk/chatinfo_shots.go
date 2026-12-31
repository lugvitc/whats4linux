package gtkui

import (
	"errors"
	"fmt"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
)

// Screenshot actions of the chat info panel (--show). They target the
// "--fake m5" fixtures (the IDs are fake.M5GroupID, M5ContactID,
// M5BlockedID and the first of M5ChannelIDs; a test keeps them in step)
// unless --select opened a chat of the right kind.
const (
	shotGroupID   = "120363025550050001@g.us"
	shotContactID = "919800050100@s.whatsapp.net"
	shotBlockedID = "919800050200@s.whatsapp.net"
	shotChannelID = "120363400000000001@newsletter"
)

// shotWait bounds how long an action waits for its state.
const shotWait = 10 * time.Second

func registerChatInfoShots() {
	registerScreenshotAction("m5-info-contact", func(h *Host, done func(error)) {
		shotInfo(h, shotContactID, infoContact, nil, done)
	})
	registerScreenshotAction("m5-info-group", func(h *Host, done func(error)) {
		shotInfo(h, shotGroupID, infoGroup, nil, done)
	})
	registerScreenshotAction("m5-info-channel", func(h *Host, done func(error)) {
		shotInfo(h, shotChannelID, infoChannel, nil, done)
	})
	registerScreenshotAction("m5-info-members", func(h *Host, done func(error)) {
		shotInfo(h, shotGroupID, infoGroup, func(p *chatInfoPanel) error {
			if p.members == nil {
				return errors.New("no members section")
			}
			p.members.openPage(true)
			if p.members.page == nil {
				return errors.New("members page did not open")
			}
			p.members.page.entry.SetText("a")
			// SetText fires the debounced filter; apply it now so the
			// screenshot does not capture the pre-search list.
			p.members.page.filterNow()
			return nil
		}, done)
	})
	registerScreenshotAction("m5-info-blocked", func(h *Host, done func(error)) {
		shotInfo(h, shotBlockedID, infoContact, func(p *chatInfoPanel) error {
			return shotUntil(func() bool {
				for _, b := range hubOf(h).banners {
					if b.chat.ID == p.chat.ID && b.root.Visible() {
						return true
					}
				}
				return false
			})
		}, done)
	})
	registerScreenshotAction("m5-info-exit-dialog", func(h *Host, done func(error)) {
		shotInfo(h, shotGroupID, infoGroup, func(p *chatInfoPanel) error {
			if p.actions == nil || !p.actions.exit.Visible() {
				return errors.New("no exit action")
			}
			p.actions.onExit()
			return nil
		}, done)
	})
	registerScreenshotAction("m5-info-report-dialog", func(h *Host, done func(error)) {
		shotInfo(h, shotContactID, infoContact, func(p *chatInfoPanel) error {
			if p.actions == nil || !p.actions.report.Visible() {
				return errors.New("no report action")
			}
			p.actions.onReport()
			return nil
		}, done)
	})
}

// errShotPending makes shotUntil's caller wait (internal).
var errShotPending = errors.New("pending")

// shotUntil is a one-shot readiness probe for shotInfo's then: nil when
// ready, errShotPending otherwise.
func shotUntil(ready func() bool) error {
	if ready() {
		return nil
	}
	return errShotPending
}

// shotInfo opens chatID (or the open chat of the right kind), its info
// panel, waits for the chat's first page, the panel's first load and the
// end of the panel's slide-in (a panel with nothing to load, a channel's,
// is otherwise captured while the chat beside it is still being laid out
// at its old width), runs then (polled while it returns errShotPending)
// and reports done.
func shotInfo(h *Host, chatID string, kind infoKind, then func(p *chatInfoPanel) error, done func(error)) {
	if chat, ok := h.OpenChat(); ok {
		if k, ok := infoKindOf(chat); ok && k == kind {
			chatID = chat.ID
		}
	}
	if chat, ok := h.OpenChat(); !ok || chat.ID != chatID {
		h.SelectChat(chatID)
	}
	deadline := time.Now().Add(shotWait)
	var p *chatInfoPanel
	thenDone := then == nil
	coreglib.TimeoutAdd(50, func() bool {
		if time.Now().After(deadline) {
			done(fmt.Errorf("chat info of %s not ready", chatID))
			return false
		}
		chat, ok := h.OpenChat()
		if !ok || chat.ID != chatID {
			return true
		}
		if p == nil {
			if p = openChatInfo(h, chat); p == nil {
				done(fmt.Errorf("%s has no chat info", chatID))
				return false
			}
		}
		if !p.loaded || p.loading || !shotSettled(h) {
			return true
		}
		if !thenDone {
			switch err := then(p); {
			case errors.Is(err, errShotPending):
				return true
			case err != nil:
				done(err)
				return false
			}
			thenDone = true
		}
		done(nil)
		return false
	})
}

// shotSettled reports whether the open chat has its first page and the
// side panel has finished sliding in (true for what h does not have).
func shotSettled(h *Host) bool {
	if h.chat != nil && h.chat.ctl.isOpen && !h.chat.Loaded() {
		return false
	}
	if h.u == nil || h.u.panel == nil || h.u.panel.cur == nil {
		return true
	}
	return h.u.panel.revealer.ChildRevealed()
}
