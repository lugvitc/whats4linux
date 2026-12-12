package gtkui

import (
	"context"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The chat notice banner under the header (a React gap, as on WhatsApp
// Web): "You blocked this contact." with Unblock, or "You can't send
// messages to this group because you're no longer a participant.".

// Banner texts.
const (
	bannerBlocked = "You blocked this contact."
	bannerLeft    = "You can't send messages to this group because you're no longer a participant."
)

// bannerCheckTimeout bounds the block / membership check on chat open.
const bannerCheckTimeout = 15 * time.Second

// infoBanner is the notice banner of one chat view. Main thread only.
type infoBanner struct {
	h       *Host
	root    *gtk.Box
	label   *gtk.Label
	unblock *gtk.Button
	chat    model.Chat
	gen     int // bumps per chat; stale checks are dropped
	cancel  context.CancelFunc
}

func newInfoBanner(h *Host) ChatBanner {
	b := &infoBanner{h: h}
	b.label = gtk.NewLabel("")
	b.label.AddCSSClass("info-banner-text")
	b.label.SetWrap(true)
	b.label.SetHExpand(true)
	b.label.SetXAlign(0.5)
	b.unblock = gtk.NewButtonWithLabel(i18n.T("Unblock"))
	b.unblock.AddCSSClass("info-banner-unblock")
	b.unblock.SetVAlign(gtk.AlignCenter)
	b.unblock.ConnectClicked(b.onUnblock)
	b.root = gtk.NewBox(gtk.OrientationHorizontal, 12)
	b.root.AddCSSClass("info-banner")
	b.root.Append(b.label)
	b.root.Append(b.unblock)
	b.root.SetVisible(false)
	if h != nil {
		hub := hubOf(h)
		hub.banners = append(hub.banners, b)
	}
	return b
}

func (b *infoBanner) Root() gtk.Widgetter { return b.root }

// SetChat shows chat's notice from the known state and checks it again
// off the main thread (chat.ID "" hides the banner).
func (b *infoBanner) SetChat(chat model.Chat) {
	same := chat.ID == b.chat.ID
	b.chat = chat
	if !same {
		b.stop()
	}
	b.render()
	if !same && chat.ID != "" {
		b.check()
	}
}

// stop cancels a running check.
func (b *infoBanner) stop() {
	b.gen++
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
}

// render shows the notice the shared state implies.
func (b *infoBanner) render() {
	text, unblock := b.notice()
	b.label.SetText(text)
	b.unblock.SetVisible(unblock)
	b.root.SetVisible(text != "")
}

// notice returns the banner text and whether Unblock applies.
func (b *infoBanner) notice() (string, bool) {
	kind, ok := infoKindOf(b.chat)
	if !ok || b.h == nil {
		return "", false
	}
	st := infoStateOf(b.h)
	switch {
	case kind == infoContact && st.blocked[b.chat.ID]:
		_, can := b.h.Backend().(model.Blocker)
		return i18n.T(bannerBlocked), can
	case kind == infoGroup && st.left[b.chat.ID]:
		return i18n.T(bannerLeft), false
	}
	return "", false
}

// check asks the backend whether the contact is blocked, or whether we
// are still in the group (cached by the backend), and updates the state.
func (b *infoBanner) check() {
	kind, ok := infoKindOf(b.chat)
	if !ok || b.h == nil || b.h.c == nil || b.h.c.Post == nil {
		return
	}
	id := b.chat.ID
	var call func(ctx context.Context) (bool, error) // → the notice applies
	switch be := b.h.Backend(); {
	case kind == infoContact:
		bl, ok := be.(model.Blocker)
		if !ok {
			return
		}
		call = func(ctx context.Context) (bool, error) { return bl.IsBlocked(ctx, id) }
	default:
		gs, ok := be.(model.GroupService)
		if !ok {
			return
		}
		call = func(ctx context.Context) (bool, error) {
			g, err := gs.GroupDetails(ctx, id)
			return !g.SelfIsMember, err
		}
	}
	b.stop()
	gen, h := b.gen, b.h
	ctx, cancel := context.WithTimeout(ctxOf(h.c), bannerCheckTimeout)
	b.cancel = cancel
	go func() {
		defer cancel()
		on, err := call(ctx)
		h.c.Post(func() {
			if gen != b.gen {
				return
			}
			b.cancel = nil
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("chat banner %s: %v", id, err)
				}
				return
			}
			st := infoStateOf(h)
			changed := false
			if kind == infoContact {
				changed = st.setBlocked(id, on)
			} else {
				changed = st.setLeft(id, on)
			}
			infoStateChanged(h, id, changed)
		})
	}()
}

func (b *infoBanner) onUnblock() {
	if b.chat.ID == "" {
		return
	}
	id, name := b.chat.ID, b.chat.Name
	if name == "" {
		name = contactPhone(model.ContactInfo{}, id)
	}
	showConfirm(b.h, blockConfirm(name, true), func(ok, _ bool) {
		if ok {
			setChatBlocked(b.h, id, name, false)
		}
	})
}

// refreshBanners re-renders the banners showing id.
func refreshBanners(h *Host, id string) {
	for _, b := range hubOf(h).banners {
		if b.chat.ID == id {
			b.render()
		}
	}
}

// recheckBanners checks the banners showing id again (the group changed
// without details).
func recheckBanners(h *Host, id string) {
	for _, b := range hubOf(h).banners {
		if id != "" && b.chat.ID == id {
			b.check()
		}
	}
}
