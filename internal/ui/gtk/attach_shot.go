package gtkui

import (
	"context"
	"errors"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Screenshot actions of the attachment flow (--show), on the "--fake m4"
// fixtures unless --select opened another chat:
//
//	attach-menu      the attach menu open
//	attach-image     M4MsgImage's PNG staged, composer text "Look at this"
//	attach-document  M4MsgDoc's PDF staged as a document
//	attach-drop      the drop highlight on the chat area

// Fixture IDs (fake.M4ChatID, M4MsgImage, M4MsgDoc; the UI does not
// import the fake).
const (
	attachShotChatID = "919800040001@s.whatsapp.net"
	attachShotImage  = "m4-image"
	attachShotDoc    = "m4-doc"
)

func registerAttachShots() {
	registerScreenshotAction("attach-menu", func(h *Host, done func(error)) {
		attachShot(h, func(c *attachCtl) (func() (bool, error), error) {
			k := h.chat.input
			if k.attach == nil || !k.attach.Visible() {
				return nil, errors.New("attach-menu: no attach button")
			}
			// No input serial for a grab; a grabbing popover leaves the
			// window capture empty. (--screenshot captures the window only;
			// the shots test composites the popover onto it.)
			k.attach.Popover().SetAutohide(false)
			k.attach.Popup()
			var mapped time.Time
			return func() (bool, error) {
				if !k.attach.Popover().Mapped() {
					return false, nil
				}
				if mapped.IsZero() {
					mapped = time.Now()
				}
				return time.Since(mapped) > 500*time.Millisecond, nil
			}, nil
		}, done)
	})
	registerScreenshotAction("attach-image", func(h *Host, done func(error)) {
		attachShotStage(h, attachShotImage, false, "Look at this", done)
	})
	registerScreenshotAction("attach-document", func(h *Host, done func(error)) {
		attachShotStage(h, attachShotDoc, true, "", done)
	})
	registerScreenshotAction("attach-drop", func(h *Host, done func(error)) {
		attachShot(h, func(c *attachCtl) (func() (bool, error), error) {
			setDropActive(h, true)
			return func() (bool, error) { return true, nil }, nil
		}, done)
	})
}

// attachShot opens the shot chat (or keeps the open one), runs then once
// the composer follows it and reports done when ready returns true or an
// error (10 s max).
func attachShot(h *Host, then func(c *attachCtl) (ready func() (bool, error), err error), done func(error)) {
	c := attachCtlOf(h)
	if c == nil || h.chat == nil {
		done(errors.New("attach: no composer"))
		return
	}
	chatID := attachShotChatID
	if chat, ok := h.OpenChat(); ok {
		chatID = chat.ID
	} else {
		h.SelectChat(chatID)
	}
	deadline := time.Now().Add(shotWait)
	var ready func() (bool, error)
	coreglib.TimeoutAdd(50, func() bool {
		if time.Now().After(deadline) {
			done(errors.New("attach: timed out"))
			return false
		}
		if ready == nil {
			if c.Open() != chatID || !h.chat.Loaded() {
				return true
			}
			r, err := then(c)
			if err != nil {
				done(err)
				return false
			}
			ready = r
		}
		ok, err := ready()
		if err == nil && !ok {
			return true
		}
		done(err)
		return false
	})
}

// attachShotStage stages message msgID's file (fetched through the media
// service off the main thread) and types text.
func attachShotStage(h *Host, msgID string, document bool, text string, done func(error)) {
	svc, ok := h.Backend().(model.MediaService)
	if !ok {
		done(errors.New("attach: the backend sends no media"))
		return
	}
	attachShot(h, func(c *attachCtl) (func() (bool, error), error) {
		chatID := c.Open()
		var staged bool
		var ferr error
		go func() {
			md, err := svc.FetchMedia(context.Background(), chatID, msgID)
			var cand attachCandidate
			if err == nil {
				cand, err = pickFirstAttachable([]string{md.LocalPath})
			}
			hostPost(h)(func() {
				if err != nil {
					ferr = err
					return
				}
				staged = c.Stage(chatID, fileItem(cand, document))
				if !staged {
					ferr = errors.New("attach: not staged")
				} else if text != "" {
					h.ComposerInsert(text)
				}
			})
		}()
		return func() (bool, error) {
			if ferr != nil || !staged {
				return false, ferr
			}
			p := c.preview
			it, _, _, _ := c.Staged(chatID)
			return p == nil || !pictureKind(it.Att.Kind) || p.thumbOK, nil
		}, nil
	}, done)
}
