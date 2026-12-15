package gtkui

import (
	"context"
	"errors"
	"fmt"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The core message-menu entries (React MessageMenu.tsx; Delete and Message
// info follow WhatsApp Web): Copy, Message info and Delete. The other
// entries (Reply 10, React 30, Pin/Unpin 40) are registered by their own
// milestone files; the plan's order table keeps them apart.

// Message action IDs and orders (M3 plan "Message-action order").
const (
	actionCopy   = "copy"
	actionInfo   = "info"
	actionDelete = "delete"

	orderCopy   = 20
	orderInfo   = 50
	orderDelete = 60
)

// Admin status of group chats (D7): GroupDetails is asked at most every
// adminCacheTTL per chat, each call bounded by adminTimeout.
const (
	adminCacheTTL = 10 * time.Minute
	adminTimeout  = 5 * time.Second
	adminExtKey   = "m3.admin"
)

func init() { registerMessageMenuCore() }

// registerMessageMenuCore registers Copy, Message info and Delete, the
// message info event handlers and the screenshot actions (init; tests
// call it after isolateExtensions).
func registerMessageMenuCore() {
	registerMessageAction(MessageAction{ID: "message.retry", Label: "Send again", Icon: &iconMediaRetry, Order: 5, Visible: retryVisible, Activate: retryFailed})
	registerMessageAction(MessageAction{ID: actionCopy, Label: "Copy", Icon: &iconMsgCopy, Order: orderCopy,
		Visible: copyVisible, Activate: func(a MessageActionCtx) { copyMessage(a.Host, a.Msg) }})
	registerMessageAction(MessageAction{ID: actionInfo, Label: "Message info", Icon: &iconMsgInfo, Order: orderInfo,
		Visible: infoVisible, Activate: func(a MessageActionCtx) { openMessageInfo(a.Host, a.Chat, a.Msg) }})
	registerMessageAction(MessageAction{ID: actionDelete, Label: "Delete", Icon: &iconMsgDelete, Order: orderDelete,
		Danger: true, Visible: deleteVisible, Activate: func(a MessageActionCtx) { openDeleteDialog(a.Host, a.Chat, a.Msg) }})
	registerMessageInfoEvents()
	registerEventHandler(model.EventLoggedOut, "m3-admin", onAdminLoggedOut)
	registerMessageMenuShots()
}

// --- Visible adapters (view rules → MessageActionCtx) ---

// copyVisible: a message with text (or a caption) that is neither revoked
// nor a system notice.
func copyVisible(a MessageActionCtx) bool {
	m := a.Msg
	return m.Text != "" && !m.Deleted && m.Kind != model.KindDeleted && m.Kind != model.KindPinNotice
}

// infoVisible is view.CanInfo on a backend that can report delivery.
func infoVisible(a MessageActionCtx) bool {
	return messageActionsOf(a.Host) != nil && view.CanInfo(a.Msg)
}

// deleteVisible: anything but a notice or a message still being sent, on
// a backend that can delete.
func deleteVisible(a MessageActionCtx) bool {
	if messageActionsOf(a.Host) == nil {
		return false
	}
	_, forMe := deleteChoices(a.Msg, a.Chat, false, time.Time{})
	return forMe
}

// messageActionsOf is the backend's model.MessageActions (nil without).
func messageActionsOf(h *Host) model.MessageActions {
	ma, _ := h.Backend().(model.MessageActions)
	return ma
}

// hostNow is the UI clock of h.
func hostNow(h *Host) time.Time {
	if h != nil && h.c != nil && h.c.Now != nil {
		return h.c.Now()
	}
	return time.Now()
}

// --- copy ---

// copyText is the text Copy puts on the clipboard: the message text or
// caption as the bubble shows it (formatting markers removed, mentions
// rendered as "@Name" like WhatsApp Web), not the raw JIDs.
func copyText(h *Host, m model.Message) string {
	if m.Text == "" {
		return ""
	}
	text, _ := view.CaptionRichWithNames(m, h.Name)
	return text
}

// copyMessage puts the displayed message text on the display clipboard as
// plain text. It reports whether anything was copied.
func copyMessage(h *Host, m model.Message) bool {
	text := copyText(h, m)
	if text == "" {
		return false
	}
	disp := gdk.DisplayGetDefault()
	if disp == nil {
		return false
	}
	disp.Clipboard().SetText(text)
	return true
}

// --- admin status (D7) ---

// adminStale is how long a lookup may stay unanswered before a new
// request replaces it (its result never posted: shutdown, a dropped Post).
const adminStale = adminTimeout + 5*time.Second

type adminEntry struct {
	admin bool
	at    time.Time
}

// adminCall is a GroupDetails lookup in flight and who waits for it.
type adminCall struct {
	seq     int
	started time.Time
	waiters []func(bool)
}

// adminCache is the per-Host admin status of group chats (main thread).
type adminCache struct {
	entries map[string]adminEntry
	waiting map[string]*adminCall // chat → the lookup in flight
	calls   int                   // GroupDetails calls started (also the call sequence)
}

func adminCacheOf(h *Host) *adminCache {
	return hostExt(h, adminExtKey, func() *adminCache {
		return &adminCache{entries: map[string]adminEntry{}, waiting: map[string]*adminCall{}}
	})
}

// selfIsAdmin reports (through done, on the main thread) whether we are an
// admin of the group chat: false for other chats, when the backend has no
// model.GroupService, or when the lookup fails. GroupDetails runs off the
// main thread (adminTimeout); answers are cached per chat for
// adminCacheTTL and concurrent requests share one call. A lookup that
// never answered within adminStale is abandoned (its waiters get false)
// and a new one starts. done may run before selfIsAdmin returns (cached
// or not applicable).
func selfIsAdmin(h *Host, chat model.Chat, done func(bool)) {
	if done == nil {
		done = func(bool) {}
	}
	if h == nil || h.c == nil || chat.Kind != model.ChatGroup || chat.ID == "" {
		done(false)
		return
	}
	gs, ok := h.Backend().(model.GroupService)
	if !ok || h.c.Post == nil {
		done(false)
		return
	}
	cache := adminCacheOf(h)
	now := hostNow(h)
	if e, ok := cache.entries[chat.ID]; ok && !now.Before(e.at) && now.Sub(e.at) < adminCacheTTL {
		done(e.admin)
		return
	}
	if call, ok := cache.waiting[chat.ID]; ok {
		if !now.Before(call.started) && now.Sub(call.started) < adminStale {
			call.waiters = append(call.waiters, done)
			return
		}
		cache.drop(chat.ID) // never answered: its waiters get false
	}
	cache.calls++
	seq := cache.calls
	cache.waiting[chat.ID] = &adminCall{seq: seq, started: now, waiters: []func(bool){done}}
	id, post, parent := chat.ID, h.c.Post, ctxOf(h.c)
	go func() {
		ctx, cancel := context.WithTimeout(parent, adminTimeout)
		defer cancel()
		info, err := gs.GroupDetails(ctx, id)
		admin := err == nil && info.SelfIsAdmin
		post(func() { cache.finish(id, seq, admin, err == nil, hostNow(h)) })
	}()
}

// finish records lookup seq (only successful ones are cached) and runs
// its waiting callbacks; a lookup that was abandoned or reset has none.
func (c *adminCache) finish(chatID string, seq int, admin, ok bool, at time.Time) {
	if ok {
		c.entries[chatID] = adminEntry{admin: admin, at: at}
	}
	call := c.waiting[chatID]
	if call == nil || call.seq != seq {
		return
	}
	delete(c.waiting, chatID)
	for _, f := range call.waiters {
		safeCall("admin status", func() { f(admin) })
	}
}

// drop abandons the lookup of chatID: its waiters get false.
func (c *adminCache) drop(chatID string) {
	call := c.waiting[chatID]
	if call == nil {
		return
	}
	delete(c.waiting, chatID)
	for _, f := range call.waiters {
		safeCall("admin status", func() { f(false) })
	}
}

// reset abandons every lookup in flight (logout): nothing waits on a
// result that may never be posted.
func (c *adminCache) reset() {
	for id := range c.waiting {
		c.drop(id)
	}
}

// onAdminLoggedOut clears the admin lookups of the ending session.
func onAdminLoggedOut(h *Host, _ model.Event) {
	if c, ok := h.Ext(adminExtKey, nil).(*adminCache); ok {
		c.reset()
	}
}

// --- screenshot actions (--show) ---

// Screenshot targets: the "--fake m3" fixtures (fake.M3DirectID,
// M3GroupID, M3MsgOwnRecent, M3MsgReceipts, M3MsgReceiptsDirect; a test
// keeps them in step).
const (
	shotM3DirectID       = "919800030001@s.whatsapp.net"
	shotM3GroupID        = "120363025550030001@g.us"
	shotM3OwnRecent      = "m3-own-recent"
	shotM3Receipts       = "m3-receipts"
	shotM3ReceiptsDirect = "m3-receipts-direct"
)

func registerMessageMenuShots() {
	registerScreenshotAction("m3-menu", func(h *Host, done func(error)) {
		shotMessage(h, shotM3DirectID, shotM3OwnRecent, func(_ model.Chat, _ model.Message) (func() bool, error) {
			return func() bool {
				w := boundRowOf(h, shotM3OwnRecent)
				if w == nil || w.menu == nil {
					return false
				}
				if !w.menu.shown {
					w.menu.ensurePopover().SetAutohide(false) // no input serial for a grab
					// Right-aligned under the chevron, inside the window
					// (the menu is ~240 px wide and centred on the point).
					at := gdk.NewRectangle(max(w.bubble.Width()-shotMenuHalf, 0), 0, 1, 1)
					w.menu.open(&at)
				}
				return w.menu.shown
			}, nil
		}, done)
	})
	registerScreenshotAction("m3-delete", func(h *Host, done func(error)) {
		shotMessage(h, shotM3DirectID, shotM3OwnRecent, func(chat model.Chat, m model.Message) (func() bool, error) {
			if openDeleteDialog(h, chat, m) == nil {
				return nil, errors.New("no delete dialog")
			}
			return nil, nil
		}, done)
	})
	for name, target := range map[string][2]string{
		"m3-msginfo":        {shotM3GroupID, shotM3Receipts},
		"m3-msginfo-direct": {shotM3DirectID, shotM3ReceiptsDirect},
	} {
		registerScreenshotAction(name, func(h *Host, done func(error)) {
			shotMessage(h, target[0], target[1], func(chat model.Chat, m model.Message) (func() bool, error) {
				p := openMessageInfo(h, chat, m)
				if p == nil {
					return nil, errors.New("no message info")
				}
				return func() bool { return p.loaded && !p.loading }, nil
			}, done)
		})
	}
}

// boundRowOf is the on-screen timeline row of message id (nil = none).
func boundRowOf(h *Host, id string) *timelineRow {
	if h == nil || h.chat == nil {
		return nil
	}
	return h.chat.bound["m_"+id] // view.TimelineRows message key
}

// shotMenuHalf is half the message menu's width (screenshot placement).
const shotMenuHalf = 124

// shotWaitMenu bounds how long a message screenshot waits for its state.
const shotWaitMenu = 10 * time.Second

// shotMessage opens chatID, jumps to message id, runs then once with the
// loaded message and reports done when then's ready (nil = at once) holds.
func shotMessage(h *Host, chatID, id string, then func(model.Chat, model.Message) (func() bool, error), done func(error)) {
	if chat, ok := h.OpenChat(); !ok || chat.ID != chatID {
		h.SelectChat(chatID)
	}
	deadline := time.Now().Add(shotWaitMenu)
	jumped, found := false, false
	var ready func() bool
	thenDone := false
	coreglib.TimeoutAdd(50, func() bool {
		if time.Now().After(deadline) {
			done(fmt.Errorf("message %s of %s not ready", id, chatID))
			return false
		}
		chat, ok := h.OpenChat()
		if !ok || chat.ID != chatID || h.chat == nil || !h.chat.Loaded() {
			return true
		}
		if !jumped {
			jumped = true
			if boundRowOf(h, id) != nil { // on screen: no jump (and no highlight)
				found = true
				return true
			}
			h.JumpToMessage(chatID, id, func(ok bool) {
				if !ok {
					deadline = time.Time{} // fail on the next tick
					return
				}
				found = true
				h.chat.clearHighlight() // the capture shows the plain row
			})
			return true
		}
		if !found {
			return true
		}
		if !thenDone {
			m, ok := h.Message(chatID, id)
			if !ok {
				return true
			}
			r, err := then(chat, m)
			if err != nil {
				done(err)
				return false
			}
			ready, thenDone = r, true
		}
		if ready != nil && !ready() {
			return true
		}
		done(nil)
		return false
	})
}
