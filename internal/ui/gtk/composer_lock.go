package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Send lock (M3 integration; WhatsApp parity): while the open chat cannot
// take messages a notice replaces the composer's input row and
// says why — a contact we blocked, a group we are no longer in, or an
// announcement group where only admins send. For a blocked contact M5's
// bar (chatinfo_banner.go) replaces the whole composer when registered. The state comes from
// model.Blocker.IsBlocked (direct chats) and model.GroupService
// .GroupDetails (groups), read off the main thread when a chat opens, and
// follows EventBlockChanged and EventGroupUpdate. A failed or missing
// lookup leaves the composer enabled (the server still refuses); one that
// failed is retried when the connection comes back. A group the server no
// longer knows (model.ErrNotFound: whatsmeow's ErrGroupNotFound) counts as
// left.

const (
	sendLockID      = "send-lock"
	sendLockExtKey  = "m3.sendlock"
	sendLockTimeout = 15 * time.Second
)

// sendLockReason is why the open chat cannot take messages (view.SendLock,
// which the message actions read).
type sendLockReason = view.SendLock

const (
	lockNone       = view.SendLockNone
	lockBlocked    = view.SendLockBlocked    // a direct chat with a contact we blocked
	lockLeft       = view.SendLockLeft       // a group we are no longer a member of
	lockAdminsOnly = view.SendLockAdminsOnly // an announcement group and we are not an admin
)

// groupLockReason is the send lock of a group with metadata info. Only
// admins sending is checked first: a community's announcement group may
// list no participants to its members, so missing membership there never
// means "left".
func groupLockReason(info model.GroupInfo) sendLockReason {
	switch {
	case info.Announce && !info.SelfIsAdmin:
		return lockAdminsOnly
	case !info.SelfIsMember && !info.IsDefaultSub:
		return lockLeft
	}
	return lockNone
}

// groupSendLock looks up the send lock of group id. Off the main thread.
func groupSendLock(ctx context.Context, gs model.GroupService, id string) (sendLockReason, error) {
	info, err := gs.GroupDetails(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return lockLeft, nil // the group is gone for us
	}
	return groupLockReason(info), err
}

// sendLockTextFor is sendLockText for chat: in a community's announcement
// group only community admins post.
func sendLockTextFor(r sendLockReason, chat model.Chat) string {
	if r == lockAdminsOnly && chat.IsDefaultSub {
		return i18n.T("Only community admins can send messages.")
	}
	return sendLockText(r)
}

// sendLockText is the explanation shown above the disabled composer.
func sendLockText(r sendLockReason) string {
	switch r {
	case lockBlocked:
		return i18n.T("You blocked this contact. Unblock them to send a message.")
	case lockLeft:
		return i18n.T("You can't send messages to this group because you're no longer a member.")
	case lockAdminsOnly:
		return i18n.T("Only admins can send messages.")
	}
	return ""
}

func init() { registerSendLock() }

func registerSendLock() {
	registerComposerAccessory(ComposerAccessorySpec{ID: sendLockID, Slot: ComposerAbove, Order: -100, New: newSendLock})
	registerEventHandler(model.EventBlockChanged, sendLockID, func(h *Host, ev model.Event) {
		if l := sendLockOf(h); l != nil && ev.JID != "" && ev.JID == l.chat.ID && l.chat.Kind != model.ChatGroup {
			l.seq++ // a lookup still running is older than this
			r := lockNone
			if ev.Enabled {
				r = lockBlocked
			}
			l.apply(r)
		}
	})
	registerEventHandler(model.EventStatus, sendLockID, func(h *Host, ev model.Event) {
		if l := sendLockOf(h); l != nil && l.failed && ev.Status == model.LoginConnected && l.chat.ID != "" {
			l.check() // the lookup failed (offline): ask again now
		}
	})
	registerEventHandler(model.EventGroupUpdate, sendLockID, func(h *Host, ev model.Event) {
		l := sendLockOf(h)
		if l == nil || ev.ChatID == "" || ev.ChatID != l.chat.ID {
			return
		}
		if ev.Group != nil {
			l.seq++
			l.apply(groupLockReason(*ev.Group))
			return
		}
		l.check() // membership changed without metadata: ask again
	})
}

// sendLock is the accessory: the explanation line above the input row.
type sendLock struct {
	h      *Host
	label  *gtk.Label
	chat   model.Chat
	shown  sendLockReason
	seq    int  // lookups started; a result applies only if still the newest
	failed bool // the last lookup failed: retried on reconnect
}

func newSendLock(h *Host) ComposerAccessory {
	l := &sendLock{h: h, label: gtk.NewLabel("")}
	l.label.AddCSSClass("send-lock")
	l.label.SetWrap(true)
	l.label.SetJustify(gtk.JustifyCenter)
	l.label.SetHAlign(gtk.AlignFill)
	l.label.SetVisible(false)
	h.Ext(sendLockExtKey, func() any { return l })
	return l
}

// sendLockOf is the Host's send lock (nil without one). The composer owns
// it (one accessory per composer, built once with the chat view), so it
// is found there first: Host.Ext is dropped at logout and would lose it
// for the next account. A lone lock (no chat view, as in component
// tests) is found through Ext.
func sendLockOf(h *Host) *sendLock {
	if h == nil {
		return nil
	}
	if h.chat != nil && h.chat.input != nil {
		for _, acc := range h.chat.input.acc.all {
			if l, ok := acc.(*sendLock); ok {
				return l
			}
		}
	}
	l, _ := h.Ext(sendLockExtKey, nil).(*sendLock)
	return l
}

// sendLocked reports whether chatID is the open chat and cannot take
// messages (any lock reason). Unknown while its lookup runs: false.
func sendLocked(h *Host, chatID string) bool { return sendLockFor(h, chatID) != lockNone }

// sendLockFor is the send lock of chatID when it is the open chat, else
// (and while its lookup runs) lockNone.
func sendLockFor(h *Host, chatID string) sendLockReason {
	if h == nil || chatID == "" {
		return lockNone
	}
	if l := sendLockOf(h); l != nil && l.chat.ID == chatID {
		return l.shown
	}
	return lockNone
}

func (l *sendLock) Root() gtk.Widgetter { return l.label }

// SetChat resets the lock for the newly opened chat and starts its lookup.
func (l *sendLock) SetChat(chat model.Chat) {
	l.chat, l.failed = chat, false
	l.seq++
	l.apply(lockNone)
	if chat.ID != "" {
		l.check()
	}
}

// apply shows reason (lockNone: the composer works again). A blocked
// contact with M5's blocked bar registered (blockedBarOwned) gets no line
// here: the bar ("You blocked this contact." + Unblock) supplies the notice.
func (l *sendLock) apply(r sendLockReason) {
	l.shown = r
	text := sendLockTextFor(r, l.chat)
	if r == lockBlocked && blockedBarOwned() {
		text = ""
	}
	l.label.SetText(text)
	l.label.SetVisible(text != "")
	l.h.setComposerLocked(r != lockNone)
	l.h.setComposerRowShown(r == lockNone)
	for _, f := range extensions.lockListeners {
		safeCall("send lock listener "+f.id, func() { f.fn(l.h) })
	}
}

// registerSendLockListener runs fn on the main thread after the open
// chat's send lock was applied (sendLocked may have changed), in ID
// order. It is part of the extension registry (isolateExtensions resets
// it; duplicate IDs panic).
func registerSendLockListener(id string, fn func(h *Host)) {
	r := extensions
	r.claim("send lock listener", id, fn != nil)
	r.lockListeners = insertOrdered(r.lockListeners, startupHook{id, fn}, func(s startupHook) (int, string) { return 0, s.id })
}

// blockedBarOwned reports whether M5's blocked-contact bar is registered
// (chatinfo_banner.go): it then owns the blocked case.
func blockedBarOwned() bool {
	return slices.ContainsFunc(extensions.composerFor(ComposerAbove), func(s ComposerAccessorySpec) bool {
		return s.ID == infoBlockedBarID
	})
}

// setComposerRowShown keeps the draft intact while a notice replaces the row.
func (h *Host) setComposerRowShown(on bool) {
	if h != nil && h.chat != nil && h.chat.input != nil && h.chat.input.row != nil {
		h.chat.input.row.SetVisible(on)
	}
}

// check reads the open chat's state off the main thread.
func (l *sendLock) check() {
	chat := l.chat
	var lookup func(ctx context.Context) (sendLockReason, error)
	switch chat.Kind {
	case model.ChatGroup:
		gs, ok := l.h.Backend().(model.GroupService)
		if !ok || chat.IsParent {
			return // a community's parent group is never written to directly
		}
		lookup = func(ctx context.Context) (sendLockReason, error) {
			return groupSendLock(ctx, gs, chat.ID)
		}
	case model.ChatDirect:
		bl, ok := l.h.Backend().(model.Blocker)
		if !ok {
			return
		}
		lookup = func(ctx context.Context) (sendLockReason, error) {
			blocked, err := bl.IsBlocked(ctx, chat.ID)
			if blocked {
				return lockBlocked, err
			}
			return lockNone, err
		}
	default:
		return
	}
	l.seq++
	seq, post, parent := l.seq, hostPost(l.h), ctxOf(l.h.Context())
	go func() {
		ctx, cancel := context.WithTimeout(parent, sendLockTimeout)
		defer cancel()
		r, err := lookup(ctx)
		post(func() {
			if seq != l.seq || chat.ID != l.chat.ID {
				return // another chat opened, or a newer state arrived
			}
			if err != nil {
				log.Printf("send lock of %s: %v", chat.ID, err)
				l.failed = true
				return
			}
			l.failed = false
			l.apply(r)
		})
	}()
}
