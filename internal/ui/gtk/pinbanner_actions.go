package gtkui

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pin registrations (M3 Task 11): the "pins" chat banner, the "pin" and
// "unpin" message actions (Order 40, complementary Visible: a registered
// label is static), the KindPinNotice system row, the EventPinsChanged
// handler and the "m3-pins" screenshot action.

// Fixture IDs of the --fake m3 scenario the screenshot actions use
// (fake.M3GroupID, fake.M3DirectID; the UI does not import the fake).
const (
	m3ShotGroupID  = "120363025550030001@g.us"
	m3ShotDirectID = "919800030001@s.whatsapp.net"
)

const (
	pinActionTimeout = 30 * time.Second
	m3ShotTimeout    = 5 * time.Second
)

func init() { registerPinExtensions() }

// registerPinExtensions registers every pin extension (init; tests call
// it after isolateExtensions).
func registerPinExtensions() {
	registerChatBanner(ChatBannerSpec{ID: "pins", Order: 10, New: newPinBanner})
	registerMessageAction(MessageAction{
		ID: "pin", Label: "Pin", Icon: &iconPin, Order: 40,
		Visible:  func(a MessageActionCtx) bool { return pinActionVisible(a, true) },
		Activate: func(a MessageActionCtx) { setPinned(a, true) },
	})
	registerMessageAction(MessageAction{
		ID: "unpin", Label: "Unpin", Icon: &iconPin, Order: 40,
		Visible:  func(a MessageActionCtx) bool { return pinActionVisible(a, false) },
		Activate: func(a MessageActionCtx) { setPinned(a, false) },
	})
	registerSystemRow(model.KindPinNotice, newPinNoticeRow)
	registerEventHandler(model.EventPinsChanged, "pins", pinsChanged)
	registerScreenshotAction("m3-pins", m3ShotPins)
	registerStartup("pins", func(h *Host) {
		if w := h.Window(); w != nil {
			w.ConnectUnrealize(func() { delete(pinBanners, h) }) // window closed
		}
	})
}

// pinActionVisible: "Pin" (pin true) shows on pinnable messages that are
// not pinned, "Unpin" on pinned ones; neither without MessageActions nor
// while the chat is send-locked (view.CanPin).
func pinActionVisible(a MessageActionCtx, pin bool) bool {
	if _, ok := a.Host.Backend().(model.MessageActions); !ok {
		return false
	}
	chat := a.Chat
	if chat.ID == "" {
		chat.ID = a.Msg.ChatID
	}
	if !view.CanPin(a.Msg, chat, sendLocked(a.Host, chat.ID)) {
		return false
	}
	return pinnedIDs(a.Host, chat.ID)[a.Msg.ID] != pin
}

// setPinned pins or unpins a.Msg off the main thread; EventPinsChanged
// refreshes the banner. A failure shows a toast, unless the account
// changed (logout) meanwhile.
func setPinned(a MessageActionCtx, pin bool) {
	h := a.Host
	ma, ok := h.Backend().(model.MessageActions)
	if !ok {
		return
	}
	chatID, id := a.Chat.ID, a.Msg.ID
	if chatID == "" {
		chatID = a.Msg.ChatID
	}
	ctx := context.Background()
	if c := h.Context(); c != nil && c.Ctx != nil {
		ctx = c.Ctx
	}
	post := hostPost(h)
	session := pinStateOf(h) // dropped on logout
	go func() {
		cctx, cancel := context.WithTimeout(ctx, pinActionTimeout)
		defer cancel()
		err := ma.PinMessage(cctx, chatID, id, pin)
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		log.Printf("pin %s/%s (%v): %v", chatID, id, pin, err)
		post(func() {
			if h.Ext(pinsExtKey, nil) != session {
				return // another session
			}
			switch {
			case errors.Is(err, model.ErrOffline):
				h.Toast(i18n.T(settingsErrOffline))
			case pin:
				h.Toast(i18n.T("Couldn't pin message"))
			default:
				h.Toast(i18n.T("Couldn't unpin message"))
			}
		})
	}()
}

// newPinNoticeRow renders a KindPinNotice as the centred pill's content:
// a button jumping to the pinned message, or a plain label when the
// notice does not name it.
func newPinNoticeRow(h *Host, m model.Message) gtk.Widgetter {
	self := m.FromMe || (m.SenderID != "" && m.SenderID == h.SelfJID())
	name := ""
	if !self {
		name = pinNoticeName(m, h.Name)
	}
	text := pinNoticeText(m, self, name)
	label := gtk.NewLabel(text)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetJustify(gtk.JustifyCenter)
	if m.ReplyToID == "" {
		label.AddCSSClass("pin-notice")
		return label
	}
	btn := gtk.NewButton()
	btn.AddCSSClass("pin-notice")
	btn.SetChild(label)
	btn.SetTooltipText(i18n.T("Go to pinned message"))
	chatID, target := m.ChatID, m.ReplyToID
	btn.ConnectClicked(func() {
		if chatID == "" {
			if open, ok := h.OpenChat(); ok {
				chatID = open.ID
			}
		}
		jumpToPinned(h, chatID, target)
	})
	return btn
}

// m3ShotPins (--show m3-pins) opens the m3 group and waits until its pin
// banner shows.
func m3ShotPins(h *Host, done func(error)) {
	h.SelectChat(m3ShotGroupID)
	waitShot(h, m3ShotTimeout, func() bool {
		pins, _ := pinsOf(h, m3ShotGroupID)
		return len(pins) > 0
	}, "m3-pins: no pins loaded", done)
}

// waitShot polls ready every 50 ms (two consecutive true polls) and calls
// done(nil), or done(error msg) after timeout.
func waitShot(h *Host, timeout time.Duration, ready func() bool, msg string, done func(error)) {
	deadline := time.Now().Add(timeout)
	streak := 0
	glib.TimeoutAdd(50, func() bool {
		if ready() {
			if streak++; streak >= 2 {
				done(nil)
				return false
			}
			return true
		}
		streak = 0
		if time.Now().After(deadline) {
			done(errors.New(msg))
			return false
		}
		return true
	})
}
