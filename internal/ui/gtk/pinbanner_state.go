package gtkui

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pinned messages state (React ChatDetail.tsx loadPinned / pinnedIds):
// the active pins of each chat, read with MessageActions.ListPinned off
// the main thread when a chat opens and on EventPinsChanged, cached per
// Host (Host.Ext "m3.pins", dropped on logout).

const (
	pinsExtKey     = "m3.pins"
	pinLoadTimeout = 15 * time.Second
	// pinCacheChats bounds the cached chats; the open chat is kept.
	pinCacheChats = 64
	// pinTextMax bounds the banner text (bytes; the label ellipsizes).
	pinTextMax = 1024
)

// pinState is the pin cache of one Host. Main thread only.
type pinState struct {
	pins map[string][]model.PinnedMessage // chat → active pins, oldest first
	seq  map[string]uint64                // chat → newest load request
	next uint64
}

// pinStateOf is h's pin cache (created on first use).
func pinStateOf(h *Host) *pinState {
	return hostExt(h, pinsExtKey, func() *pinState {
		return &pinState{pins: map[string][]model.PinnedMessage{}, seq: map[string]uint64{}}
	})
}

// pinsOf returns the cached pins of chatID that have not expired by h's
// clock (ok false: never loaded). An expired pin stays cached until the
// next load; it is only hidden.
func pinsOf(h *Host, chatID string) ([]model.PinnedMessage, bool) {
	p, ok := pinStateOf(h).pins[chatID]
	return activePins(p, pinClock(h)), ok
}

// pinClock is h's clock (Context.Now, else the system clock).
func pinClock(h *Host) time.Time {
	if c := h.Context(); c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// activePins is pins without those expired at now (ExpiresAt zero: never
// expires); pins itself when none expired.
func activePins(pins []model.PinnedMessage, now time.Time) []model.PinnedMessage {
	expired := func(p model.PinnedMessage) bool { return !p.ExpiresAt.IsZero() && !now.Before(p.ExpiresAt) }
	if !slices.ContainsFunc(pins, expired) {
		return pins
	}
	out := make([]model.PinnedMessage, 0, len(pins))
	for _, p := range pins {
		if !expired(p) {
			out = append(out, p)
		}
	}
	return out
}

// pinnedIDs is the set of pinned message IDs of chatID (empty until the
// pins were loaded). The pin/unpin menu entries read it.
func pinnedIDs(h *Host, chatID string) map[string]bool {
	out := map[string]bool{}
	if chatID == "" {
		return out
	}
	pins, _ := pinsOf(h, chatID)
	for _, p := range pins {
		out[p.MessageID] = true
	}
	return out
}

// loadPins reads chatID's pins off the main thread; the newest request
// per chat wins, then every pin banner of h showing chatID re-renders. A
// backend without MessageActions has no pins. Results arriving after a
// logout are dropped.
func loadPins(h *Host, chatID string) {
	if h == nil || chatID == "" {
		return
	}
	ma, ok := h.Backend().(model.MessageActions)
	if !ok {
		return
	}
	st := pinStateOf(h)
	st.next++
	seq := st.next
	st.seq[chatID] = seq
	ctx := context.Background()
	if c := h.Context(); c != nil && c.Ctx != nil {
		ctx = c.Ctx
	}
	post := hostPost(h)
	go func() {
		cctx, cancel := context.WithTimeout(ctx, pinLoadTimeout)
		defer cancel()
		pins, err := ma.ListPinned(cctx, chatID)
		post(func() {
			if h.Ext(pinsExtKey, nil) != st || st.seq[chatID] != seq {
				return // logged out, or a newer load is on its way
			}
			if err != nil {
				log.Printf("pinned messages of %s: %v", chatID, err)
				return
			}
			st.store(h, chatID, pins)
			pinBannersRender(h, chatID)
		})
	}()
}

// store caches pins of chatID (a copy), evicting other chats past the cap.
func (st *pinState) store(h *Host, chatID string, pins []model.PinnedMessage) {
	if len(st.pins) >= pinCacheChats {
		open, _ := h.OpenChat()
		for id := range st.pins {
			if id != chatID && id != open.ID {
				delete(st.pins, id)
			}
		}
	}
	st.pins[chatID] = append([]model.PinnedMessage(nil), pins...)
}

// pinsChanged (EventPinsChanged) reloads the open chat's pins; another
// chat's cache entry is dropped, so opening it loads fresh pins.
func pinsChanged(h *Host, ev model.Event) {
	if ev.ChatID == "" {
		return
	}
	if open, ok := h.OpenChat(); ok && open.ID == ev.ChatID {
		loadPins(h, ev.ChatID)
		return
	}
	delete(pinStateOf(h).pins, ev.ChatID)
}

// pinCycle returns the pin a banner click at cycle position step jumps
// to and the next position: newest first, wrapping (React pinnedCycleRef).
// No pins → zero value, 0.
func pinCycle(pins []model.PinnedMessage, step int) (model.PinnedMessage, int) {
	n := len(pins)
	if n == 0 {
		return model.PinnedMessage{}, 0
	}
	idx := step % n
	if idx < 0 {
		idx = 0
	}
	return pins[n-1-idx], idx + 1
}

// pinBannerText is the one-line banner text of p: the message text with
// mentions named (name may be nil), or view.PinnedPreview's placeholder
// for media and empty texts.
func pinBannerText(p model.PinnedMessage, name view.NameFunc) string {
	s := view.PinnedPreview(p)
	if s == p.Text {
		s, _ = view.RichTextWithNames(p.Text, p.Entities, name)
	} else {
		s = snippetText(s)
	}
	return oneLine(s, pinTextMax)
}

// oneLine collapses all whitespace runs (newlines included) of s to one
// space and cuts it to at most max bytes on a rune boundary ("…" added).
func oneLine(s string, max int) string {
	if len(s) > 4*max { // do not split megabytes of text
		s = s[:4*max]
	}
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "�")), " ")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut]) + "…"
}

// pinNoticeText is the translated text of a pin notice row: "You pinned
// a message", "<name> pinned a message" or "Someone pinned a message".
func pinNoticeText(m model.Message, self bool, name string) string {
	en := view.PinNoticeText(m, self, name)
	switch en {
	case "You pinned a message":
		return i18n.T("You pinned a message")
	case "Someone pinned a message":
		return i18n.T("Someone pinned a message")
	}
	n, _ := strings.CutSuffix(en, " pinned a message") // "<name> pinned a message"
	return i18n.Tf("%s pinned a message", n)
}

// snippetText translates a view placeholder (view.PinnedPreview /
// view.QuoteSnippet); composed ones ("📄 <name>", "📊 <question>") stay
// as they are.
func snippetText(s string) string {
	switch s {
	case "Pinned message":
		return i18n.T("Pinned message")
	case "📷 Photo":
		return i18n.T("📷 Photo")
	case "🎥 Video":
		return i18n.T("🎥 Video")
	case "🎵 Audio":
		return i18n.T("🎵 Audio")
	case "📄 Document":
		return i18n.T("📄 Document")
	case "Sticker":
		return i18n.T("Sticker")
	case "📊 Poll":
		return i18n.T("📊 Poll")
	case "👤 Contact":
		return i18n.T("👤 Contact")
	case "📍 Location":
		return i18n.T("📍 Location")
	case "This message was deleted":
		return i18n.T("This message was deleted")
	case "Message":
		return i18n.T("Message")
	}
	return s
}

// pinNoticeName is the display name of a notice's pinner: the cached
// name, the sender name the message carries, else "+<digits>" /
// "~<lid digits>" ("" when the sender is unknown).
func pinNoticeName(m model.Message, name view.NameFunc) string {
	if m.SenderID == "" {
		return strings.TrimSpace(m.SenderName)
	}
	if name != nil {
		if n, ok := name(m.SenderID); ok && strings.TrimSpace(n) != "" {
			return n
		}
	}
	if n := strings.TrimSpace(m.SenderName); n != "" {
		return n
	}
	label, _ := view.QuoteSender(model.Quote{SenderID: m.SenderID}, nil)
	return label
}
