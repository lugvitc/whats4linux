package gtkui

import (
	"context"
	"errors"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Sending interactive replies from a business card (plan task 10): a
// reply button asks the backend (model.BusinessReplier) to answer the
// card with that action, naming only the message, the action's index and
// its reply ID; the backend re-reads the stored card. One reply per card
// is in flight at a time (the card's reply buttons are insensitive
// meanwhile, and the backend refuses a concurrent one too). The card's
// status line shows "Working…", then "Sent: <label>" or why it failed,
// and the result is announced to assistive technologies.
//
// Reply buttons are insensitive on our own cards, when the chat cannot
// take messages (sendLocked, refreshed when the lock changes) and when the
// backend cannot send replies.

const (
	businessExtKey        = "biz.cards"
	businessSendLockID    = "business-card"
	businessReplyTimeout  = 30 * time.Second
	businessReplyPriority = gtk.AccessibleAnnouncementPriorityMedium
)

// businessReplyAnnounce reads msg out from l (gtk_accessible_announce;
// tests replace it).
var businessReplyAnnounce = func(l *gtk.Label, msg string, urgent bool) {
	prio := businessReplyPriority
	if urgent {
		prio = gtk.AccessibleAnnouncementPriorityHigh
	}
	l.Announce(msg, prio)
}

// businessState is the per-account card UI state (Host.Ext): replies in
// flight and the last status per card, so a rebind or a recycled row
// never shows stale state. Main thread only.
type businessState struct {
	inflight map[string]bool            // businessKey → a reply is being sent
	status   map[string]businessStatus  // businessKey → status line
	parts    map[*businessCardPart]bool // bound cards
}

// businessStatus is a card's status line.
type businessStatus struct {
	text string
	err  bool
}

func businessStateOf(h *Host) *businessState {
	return hostExt(h, businessExtKey, func() *businessState {
		return &businessState{inflight: map[string]bool{}, status: map[string]businessStatus{}, parts: map[*businessCardPart]bool{}}
	})
}

func businessKey(chatID, msgID string) string { return chatID + "\x00" + msgID }

// registerBusinessReplyExtensions refreshes the cards when the open
// chat's send lock changes.
func registerBusinessReplyExtensions() {
	registerSendLockListener(businessSendLockID, refreshBusinessCards)
}

// refreshBusinessCards re-renders every bound card (the lock changed).
func refreshBusinessCards(h *Host) {
	for p := range businessStateOf(h).parts {
		p.render()
	}
}

// refreshBusinessParts re-renders the bound cards of key.
func refreshBusinessParts(st *businessState, key string) {
	for p := range st.parts {
		if p.bound && businessKey(p.msg.ChatID, p.msg.ID) == key {
			p.render()
		}
	}
}

// replyEnabled reports whether reply action a of the bound card may be
// sent now (a reply in flight aside): a usable reply on someone else's
// card, a backend that sends replies, a direct chat or group (never a
// channel, status, broadcast list or community parent:
// view.InteractiveChat; nor a chat the backend refuses replies in, such
// as a bot chat: model.BusinessReplyChat of the message's chat, where the
// reply goes) that takes messages.
func (p *businessCardPart) replyEnabled(a model.CardAction) bool {
	if !a.Replyable() || p.msg.FromMe || p.h == nil || !view.InteractiveChat(p.chat) ||
		model.BusinessReplyChat(p.msg.ChatID) != nil {
		return false
	}
	if _, ok := p.h.Backend().(model.BusinessReplier); !ok {
		return false
	}
	return !sendLocked(p.h, p.chat.ID)
}

// reply sends row r's reply off the main thread; ignored while a reply to
// this card is in flight or when replying is not possible.
func (p *businessCardPart) reply(r *businessCardRow) {
	st := businessStateOf(p.h)
	key := businessKey(p.msg.ChatID, p.msg.ID)
	if st.inflight[key] || !p.replyEnabled(r.action) {
		return
	}
	br := p.h.Backend().(model.BusinessReplier) // checked by replyEnabled
	chatID, msgID, index, actionID := p.msg.ChatID, p.msg.ID, r.index, r.action.ID
	label := businessActionText(r.action)
	st.inflight[key] = true
	st.status[key] = businessStatus{text: i18n.T("Working…")}
	refreshBusinessParts(st, key)

	h, post, parent := p.h, hostPost(p.h), ctxOf(p.h.Context())
	go func() {
		ctx, cancel := context.WithTimeout(parent, businessReplyTimeout)
		defer cancel()
		_, err := br.SendBusinessReply(ctx, chatID, msgID, index, actionID)
		post(func() { businessReplyDone(h, st, chatID, msgID, label, err) })
	}()
}

// businessReplyDone ends a reply in flight: the status line says what
// happened and is announced (from a bound card of the message, else an
// error is toasted). A result after a logout is dropped.
func businessReplyDone(h *Host, st *businessState, chatID, msgID, label string, err error) {
	if businessStateOf(h) != st {
		return // logged out meanwhile (fresh state)
	}
	key := businessKey(chatID, msgID)
	delete(st.inflight, key)
	s := businessStatus{text: i18n.Tf("Sent: %s", label)}
	if err != nil {
		s = businessStatus{text: businessReplyError(err), err: true}
	}
	st.status[key] = s
	refreshBusinessParts(st, key)
	for p := range st.parts {
		if p.bound && businessKey(p.msg.ChatID, p.msg.ID) == key {
			businessReplyAnnounce(p.status, s.text, s.err)
			return
		}
	}
	if s.err {
		h.Toast(s.text)
	}
}

// businessReplyError is the status line of a failed reply (no content of
// the card or the error: the error may name IDs).
func businessReplyError(err error) string {
	switch {
	case isOffline(err):
		return i18n.T("You're offline")
	case errors.Is(err, model.ErrNotFound):
		return i18n.T("This message is no longer available")
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("You can't reply to this message")
	case errors.Is(err, model.ErrInvalid):
		return i18n.T("This button can't be used")
	}
	return i18n.T("Couldn't send your reply")
}
