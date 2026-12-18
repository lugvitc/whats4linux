// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// quoteTestPart is the quote part of row w (nil before it was made).
func quoteTestPart(w *timelineRow) *quotePart {
	if w == nil || w.parts == nil || w.parts.slots[SlotQuote] == nil {
		return nil
	}
	p, _ := w.parts.slots[SlotQuote].parts["quote"].(*quotePart)
	return p
}

func quoteTestShown(p *quotePart) bool {
	return p != nil && gtk.BaseWidget(p.Root()).Visible()
}

func quoteTestMsg(id string, q *model.Quote) model.Message {
	return model.Message{ID: id, ChatID: "grp@g.us", SenderID: "919800030101@s.whatsapp.net", Kind: model.KindText,
		Text: "reply " + id, At: extT0, Quote: q}
}

func TestStickerReplyLayout(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerQuoteExtensions()
	registerStickerPart()
	row := newTimelineRow(mediaContext(&stubBackend{}))
	defer row.release()
	q := &model.Quote{MessageID: "source", Kind: model.KindText, Text: strings.Repeat("long quote ", 18)}
	m := quoteTestMsg("sticker", q)
	m.Kind, m.Text, m.Media = model.KindSticker, "", &model.Media{State: model.MediaRemote}
	row.bind(msgRow(m), false)
	s := row.parts.slots[SlotContent].parts["media.sticker"].(*stickerPart)
	preview := quoteTestPart(row).view.snippet
	if !row.bubble.HasCSSClass("quoted") || !row.bubble.HasCSSClass("sticker") ||
		s.root.HAlign() != gtk.AlignCenter || preview.MaxWidthChars() != stickerQuoteMaxChars {
		t.Fatal("sticker reply must be centered under a compact quote")
	}
	m.ID, m.Quote = "plain", nil
	row.bind(msgRow(m), false)
	if row.bubble.HasCSSClass("quoted") || !row.bubble.HasCSSClass("sticker") {
		t.Fatal("standalone sticker retained the quoted background")
	}
	row.bind(msgRow(quoteTestMsg("reply", q)), false)
	if row.bubble.HasCSSClass("sticker") || preview.MaxWidthChars() != quoteMaxChars {
		t.Fatal("text reply retained sticker layout")
	}
}

func TestQuotePartBind(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerQuoteExtensions()
	q := make(postQueue, 16)
	c := testRowContext()
	c.Post = q.post
	w := newTimelineRow(c)
	group := model.Chat{ID: "grp@g.us", Kind: model.ChatGroup}
	_ = group

	// Own message quoted: "You", self accent, styled snippet.
	own := &model.Quote{MessageID: "o1", FromMe: true, Kind: model.KindText, Text: "the *final* deck"}
	ownCopy := *own
	w.bind(msgRow(quoteTestMsg("r1", own)), true)
	p := quoteTestPart(w)
	if !quoteTestShown(p) || !w.parts.box(SlotQuote).Visible() {
		t.Fatal("quote part not shown")
	}
	if p.view.name.Text() != "You" || p.view.color != view.QuoteSelfColor || p.view.snippet.Text() != "the *final* deck" {
		t.Fatalf("own: %q %s %q", p.view.name.Text(), p.view.color, p.view.snippet.Text())
	}
	if p.view.snippet.Lines() != 2 || p.view.thumb.Visible() {
		t.Fatal("snippet lines / thumbnail")
	}
	if !reflect.DeepEqual(*own, ownCopy) {
		t.Fatal("shared quote mutated")
	}

	// Someone else: "+digits" (no names known), their profile colour.
	other := &model.Quote{MessageID: "x1", SenderID: "919800030199@s.whatsapp.net", Kind: model.KindText, Text: "hello"}
	w.bind(msgRow(quoteTestMsg("r2", other)), true)
	if quoteTestPart(w) != p {
		t.Fatal("part not reused")
	}
	if p.view.name.Text() != "+919800030199" || p.view.color != view.SenderTextColor(other.SenderID, false) || p.view.snippet.Text() != "hello" {
		t.Fatalf("other: %q %s %q", p.view.name.Text(), p.view.color, p.view.snippet.Text())
	}

	// Missing original: the stored reply context, else "Message".
	w.bind(msgRow(quoteTestMsg("r3", &model.Quote{MessageID: "gone", SenderID: "2371@lid", Kind: model.KindText, Text: "venue?", Missing: true})), true)
	if p.view.snippet.Text() != "venue?" || p.view.name.Text() != "~2371" {
		t.Fatalf("missing: %q %q", p.view.name.Text(), p.view.snippet.Text())
	}
	w.bind(msgRow(quoteTestMsg("r4", &model.Quote{MessageID: "gone", Missing: true})), true)
	if p.view.snippet.Text() != "Message" || p.view.name.Text() != "Unknown" || p.view.color != view.QuoteSelfColor {
		t.Fatalf("missing without context: %q %q", p.view.name.Text(), p.view.snippet.Text())
	}

	// Deleted original.
	w.bind(msgRow(quoteTestMsg("r5", &model.Quote{MessageID: "d", SenderID: other.SenderID, Kind: model.KindDeleted, Text: "secret"})), true)
	if p.view.snippet.Text() != "This message was deleted" {
		t.Fatalf("deleted: %q", p.view.snippet.Text())
	}

	// Quoted photo with a thumbnail: decoded off-thread, then shown.
	thumb := writePNG(t, 64, 64, func(x, y int) color.Color { return color.RGBA{200, 30, 30, 255} })
	w.bind(msgRow(quoteTestMsg("r6", &model.Quote{MessageID: "i", SenderID: other.SenderID, Kind: model.KindImage, ThumbPath: thumb})), true)
	if p.view.snippet.Text() != "Photo" || !p.view.media.Visible() || p.view.media.kind != model.KindImage || !p.view.thumb.Visible() {
		t.Fatalf("image: %q thumb %v", p.view.snippet.Text(), p.view.thumb.Visible())
	}
	q.runOne(t)
	if p.view.thumb.Paintable() == nil || !p.view.thumb.Visible() {
		t.Fatal("thumbnail not shown")
	}
	// A broken thumbnail hides.
	w.bind(msgRow(quoteTestMsg("r7", &model.Quote{MessageID: "v", SenderID: other.SenderID, Kind: model.KindVideo, ThumbPath: t.TempDir() + "/none.jpg"})), true)
	q.runOne(t)
	if p.view.thumb.Visible() || p.view.snippet.Text() != "Video" || p.view.media.kind != model.KindVideo {
		t.Fatal("broken thumbnail shown")
	}
	// Recycled to a message without a quote: hidden, thumbnail dropped.
	w.bind(msgRow(quoteTestMsg("r8", nil)), true)
	if quoteTestShown(p) || p.bound || p.view.thumbPath != "" || w.parts.box(SlotQuote).Visible() {
		t.Fatal("quote shown on a message without one")
	}
	// A deleted reply binds no parts.
	del := quoteTestMsg("r9", own)
	del.Deleted, del.Kind = true, model.KindDeleted
	w.bind(msgRow(del), true)
	if quoteTestShown(p) {
		t.Fatal("quote shown on a deleted message")
	}
	// Back on a quote, then a separator row.
	w.bind(msgRow(quoteTestMsg("r10", own)), true)
	if !quoteTestShown(p) || p.chatID != "grp@g.us" {
		t.Fatal("rebind after recycle")
	}
	w.bind(separatorRow(), true)
	if p.bound {
		t.Fatal("separator kept the quote bound")
	}
	// Dark theme binds the same.
	c.Dark = func() bool { return true }
	w.bind(msgRow(quoteTestMsg("r11", other)), true)
	if !quoteTestShown(p) || p.view.name.Text() != "+919800030199" {
		t.Fatal("dark bind")
	}
	// Activating an unbound part does nothing (no panic, no toast).
	p.Unbind()
	p.activate()
}

// quoteBackend is extBackend with model.MessageActions: SendTextWith
// records its options and fails while fail is set.
type quoteBackend struct {
	*extBackend
	qmu   sync.Mutex
	opts  []model.SendOptions
	fail  bool
	block chan struct{} // non-nil: SendTextWith waits on it
}

func (b *quoteBackend) SendTextWith(_ context.Context, chatID, text string, o model.SendOptions) (model.Message, error) {
	b.qmu.Lock()
	b.opts = append(b.opts, o)
	fail, block := b.fail, b.block
	b.qmu.Unlock()
	if block != nil {
		<-block
	}
	if fail {
		return model.Message{}, errors.New("offline")
	}
	return model.Message{ID: fmt.Sprintf("s%d", time.Now().UnixNano()), ChatID: chatID, FromMe: true, Text: text,
		At: time.Now(), Status: model.StatusPending, ReplyToID: o.QuotedID}, nil
}
func (b *quoteBackend) React(context.Context, string, string, string) error    { return nil }
func (b *quoteBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (b *quoteBackend) ListPinned(context.Context, string) ([]model.PinnedMessage, error) {
	return nil, nil
}
func (b *quoteBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *quoteBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *quoteBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, model.ErrNotAllowed
}

func (b *quoteBackend) sent() []model.SendOptions {
	b.qmu.Lock()
	defer b.qmu.Unlock()
	return slices.Clone(b.opts)
}

func (b *quoteBackend) setFail(f bool) {
	b.qmu.Lock()
	b.fail = f
	b.qmu.Unlock()
}

const quoteAlice = "alice@s.whatsapp.net"

// newQuoteBackend has 26 pages of alice; her newest messages are replies:
// to the oldest (beyond the 20-page jump limit), to one 3 pages back, to
// one never stored, and to one on screen.
func newQuoteBackend() (*quoteBackend, []model.Message) {
	b := &quoteBackend{extBackend: newExtBackend()}
	all := mkMsgs(quoteAlice, 26*chatPageSize, extT0, "al")
	n := len(all)
	quote := func(m model.Message) *model.Quote {
		return &model.Quote{MessageID: m.ID, SenderID: m.SenderID, Kind: model.KindText, Text: m.Text}
	}
	all[n-1].Quote = quote(all[0])
	all[n-2].Quote = quote(all[n-3*chatPageSize])
	all[n-3].Quote = &model.Quote{MessageID: "never-stored", SenderID: quoteAlice, Kind: model.KindText, Text: "lost", Missing: true}
	all[n-4].Quote = quote(all[n-6])
	b.msgs[quoteAlice] = all
	return b, all
}

// quoteRow is the bound row of message id in u's chat view.
func quoteRow(u *ui, id string) *timelineRow { return u.chatView.bound["m_"+id] }

// clickQuote activates the quote part of message id; false while the row
// is not bound.
func clickQuote(u *ui, id string) bool {
	p := quoteTestPart(quoteRow(u, id))
	if !quoteTestShown(p) {
		return false
	}
	u.toastLabel.SetText("")
	p.root.Emit("clicked")
	return true
}

func TestQuoteClickJumps(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	b, all := newQuoteBackend()
	n := len(all)
	var fetches int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(quoteAlice),
		uiStep{"click on-screen quote", func(u *ui) bool { return clickQuote(u, all[n-4].ID) }},
		uiStep{"highlighted", func(u *ui) bool {
			if u.chatView.Highlighted() != "m_"+all[n-6].ID {
				failf("highlight %q", u.chatView.Highlighted())
			}
			return true
		}},
		uiStep{"click older quote", func(u *ui) bool { return clickQuote(u, all[n-2].ID) }},
		uiStep{"found 3 pages back", func(u *ui) bool { return u.chatView.Highlighted() == "m_"+all[n-3*chatPageSize].ID }},
		uiStep{"no toast", func(u *ui) bool {
			if u.toastLabel.Text() != "" {
				failf("toast %q", u.toastLabel.Text())
			}
			return true
		}},
		// A quote of a message never stored toasts at once, without paging.
		uiStep{"bottom again", func(u *ui) bool {
			u.c.Host().JumpToMessage(quoteAlice, all[n-3].ID, nil)
			return quoteRow(u, all[n-3].ID) != nil
		}},
		uiStep{"click missing quote", func(u *ui) bool {
			b.mu.Lock()
			fetches = b.fetches
			b.mu.Unlock()
			return clickQuote(u, all[n-3].ID)
		}},
		uiStep{"missing toast", func(u *ui) bool {
			b.mu.Lock()
			f := b.fetches
			b.mu.Unlock()
			if u.toastLabel.Text() != "Message not available" || f != fetches {
				failf("missing: toast %q, fetches %d → %d", u.toastLabel.Text(), fetches, f)
			}
			return true
		}},
		// A Missing quote whose message is loaded now jumps.
		uiStep{"missing but loaded", func(u *ui) bool {
			u.toastLabel.SetText("")
			jumpToQuote(u.c.Host(), quoteAlice, model.Quote{MessageID: all[n-5].ID, Missing: true})
			if u.chatView.Highlighted() != "m_"+all[n-5].ID || u.toastLabel.Text() != "" {
				failf("loaded missing: %q %q", u.chatView.Highlighted(), u.toastLabel.Text())
			}
			// No message ID / chat: toast.
			jumpToQuote(u.c.Host(), quoteAlice, model.Quote{})
			if u.toastLabel.Text() != "Message not available" {
				failf("empty quote ID: %q", u.toastLabel.Text())
			}
			u.toastLabel.SetText("")
			jumpToQuote(u.c.Host(), "", model.Quote{MessageID: "x"})
			jumpToQuote(nil, quoteAlice, model.Quote{MessageID: "x"})
			if u.toastLabel.Text() != "Message not available" {
				failf("empty chat: %q", u.toastLabel.Text())
			}
			return true
		}},
	)...)
}

func TestJumpNotFound(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	b, all := newQuoteBackend()
	n := len(all)
	var before int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(quoteAlice),
		uiStep{"click far quote", func(u *ui) bool {
			b.mu.Lock()
			before = b.fetches
			b.mu.Unlock()
			return clickQuote(u, all[n-1].ID)
		}},
		uiStep{"toast after the page limit", func(u *ui) bool { return u.toastLabel.Text() == "Message not available" }},
		uiStep{"no spinner, no pending jump", func(u *ui) bool {
			b.mu.Lock()
			pages := b.fetches - before
			b.mu.Unlock()
			k := u.chatView.ctl
			if k.jumping != nil || k.loadingOlder || u.chatView.spinner.Visible() || u.chatView.Highlighted() != "" {
				failf("left behind: jumping %v older %v spinner %v", k.jumping != nil, k.loadingOlder, u.chatView.spinner.Visible())
			}
			if pages != maxJumpPages {
				failf("paged %d times, want %d", pages, maxJumpPages)
			}
			return true
		}},
		// Leaving the chat mid-jump: no toast for the abandoned jump.
		uiStep{"far quote again", func(u *ui) bool {
			u.c.Host().JumpToMessage(quoteAlice, all[n-1].ID, nil)
			return quoteRow(u, all[n-1].ID) != nil
		}},
		uiStep{"click and leave", func(u *ui) bool {
			if !clickQuote(u, all[n-1].ID) {
				return false
			}
			u.sidebar.Select("bob@s.whatsapp.net")
			return true
		}},
		uiStep{"bob open", func(u *ui) bool { return u.chatView.ChatID() == "bob@s.whatsapp.net" && u.chatView.Loaded() }},
		uiStep{"no toast after leaving", func(u *ui) bool {
			if u.toastLabel.Text() != "" {
				failf("toast after leaving: %q", u.toastLabel.Text())
			}
			return true
		}},
	)...)
}

// stepReply starts a reply to message id of the open chat.
func stepReply(id string) uiStep {
	return uiStep{"reply to " + id, func(u *ui) bool {
		h := u.c.Host()
		chat, ok := h.OpenChat()
		m, loaded := h.Message(chat.ID, id)
		if !ok || !loaded {
			return false
		}
		if !startReply(h, chat, m) {
			failf("startReply(%s) failed", id)
		}
		return true
	}}
}

func TestReplyBarLifecycle(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	b, all := newQuoteBackend()
	n := len(all)
	target := all[n-6]
	var rb *replyBar
	submit := func(u *ui, text string) {
		u.chatView.input.buf.SetText(text)
		u.chatView.input.submit()
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(quoteAlice),
		uiStep{"bar hidden", func(u *ui) bool {
			rb = replyBarOf(u.c.Host())
			if rb == nil || rb.root.Visible() || rb.card.open() || rb.active() {
				failf("reply bar %v", rb)
			}
			return true
		}},
		stepReply(target.ID),
		uiStep{"bar shown", func(u *ui) bool {
			h := u.c.Host()
			if !rb.root.Visible() || !rb.card.open() || rb.view.snippet.Text() != target.Text || rb.view.name.Text() != "Alice" {
				failf("bar: %q %q", rb.view.name.Text(), rb.view.snippet.Text())
			}
			if h.SendOptions(quoteAlice).QuotedID != target.ID || !h.SendOptions("bob@s.whatsapp.net").IsZero() {
				failf("options %+v", h.SendOptions(quoteAlice))
			}
			if rb.close.TooltipText() != "Cancel reply" || !u.chatView.input.view.IsFocus() {
				failf("tooltip %q / composer focus", rb.close.TooltipText())
			}
			// Only the open chat's messages.
			if startReply(h, model.Chat{ID: "bob@s.whatsapp.net"}, model.Message{ID: "bo0001"}) ||
				startReply(h, model.Chat{ID: quoteAlice}, model.Message{ID: "x", ChatID: "bob@s.whatsapp.net"}) ||
				startReply(h, model.Chat{ID: quoteAlice}, model.Message{}) || startReply(nil, model.Chat{ID: quoteAlice}, target) {
				failf("startReply accepted a foreign message")
			}
			b.setFail(true)
			k := u.chatView.input
			k.buf.SetText("nope")
			k.send.Emit("clicked")
			if rb.active() || rb.root.Visible() || rb.card.open() || !h.SendOptions(quoteAlice).IsZero() || k.held || k.text() != "" {
				failf("Send left the reply in the composer")
			}
			return true
		}},
		uiStep{"failure restores only text", func(u *ui) bool { return u.chatView.input.text() == "nope" && len(b.sent()) == 1 }},
		uiStep{"after failure", func(u *ui) bool {
			if rb.active() || rb.root.Visible() || b.sent()[0].QuotedID != target.ID {
				failf("failure: active %v sent %+v text %q", rb.active(), b.sent(), u.chatView.input.text())
			}
			b.setFail(false)
			return true
		}},
		stepReply(target.ID),
		uiStep{"send another reply", func(u *ui) bool {
			submit(u, "yes")
			if rb.active() || rb.root.Visible() || u.chatView.input.text() != "" {
				failf("reply still visible after submit")
			}
			return true
		}},
		uiStep{"reply in timeline", func(u *ui) bool {
			msgs := u.chatView.ctl.msgs
			last := msgs[len(msgs)-1]
			return last.Text == "yes" && last.ReplyToID == target.ID
		}},
		uiStep{"after success", func(u *ui) bool {
			if rb.active() || rb.root.Visible() || rb.card.open() || b.sent()[1].QuotedID != target.ID {
				failf("success: active %v sent %+v", rb.active(), b.sent())
			}
			// Plain send afterwards: no options.
			submit(u, "plain")
			return true
		}},
		uiStep{"plain send", func(u *ui) bool {
			// SendText (no options) does not reach SendTextWith.
			if len(b.sent()) != 2 {
				failf("plain send used options: %+v", b.sent())
			}
			return true
		}},
		// Escape clears; a second Escape is not consumed by the reply.
		stepReply(target.ID),
		uiStep{"escape", func(u *ui) bool {
			if !pressShortcut(u.window, "Escape") || rb.active() {
				failf("escape did not clear the reply")
			}
			if cancelReply(u.c.Host()) || pressShortcut(u.window, "Escape") {
				failf("escape consumed without a reply")
			}
			return true
		}},
		// The close button clears.
		stepReply(target.ID),
		uiStep{"close button", func(u *ui) bool {
			rb.close.Emit("clicked")
			if rb.active() {
				failf("close button kept the reply")
			}
			return true
		}},
		// Deleting the message (for me or for everyone) clears.
		stepReply(target.ID),
		uiStep{"removed elsewhere", func(u *ui) bool {
			h := u.c.Host()
			dropRepliedMessage(h, model.Event{Type: model.EventMessageRemoved, ChatID: "bob@s.whatsapp.net", MessageIDs: []string{target.ID}})
			dropRepliedMessage(h, model.Event{Type: model.EventMessageRemoved, ChatID: quoteAlice, MessageIDs: []string{"other"}})
			if !rb.active() {
				failf("unrelated removal cleared the reply")
			}
			b.events <- model.Event{Type: model.EventMessageDeleted, ChatID: quoteAlice, MessageIDs: []string{target.ID}}
			return true
		}},
		uiStep{"revoked clears", func(u *ui) bool { return !rb.active() }},
		// Double-click beside a bubble starts a reply (the reply action).
		uiStep{"double click", func(u *ui) bool {
			w := quoteRow(u, all[n-7].ID) // target was revoked above
			if w == nil || w.menu == nil {
				return false
			}
			bb, ok := w.bubble.ComputeBounds(w.row)
			if !ok || bb.Width() == 0 {
				return false
			}
			if w.menu.doubleClick(float64(bb.X()+2), float64(bb.Y()+2)) {
				failf("double click inside the bubble ran an action")
			}
			if !w.menu.doubleClick(float64(bb.X()+bb.Width()+5), float64(bb.Y()+2)) {
				a, _ := w.actionCtx()
				failf("double click did not run an action: bounds %v,%v %vx%v visible %v msg %s", bb.X(), bb.Y(), bb.Width(), bb.Height(), replyVisible(a), a.Msg.ID)
			}
			if !rb.active() || rb.quote.MessageID != all[n-7].ID {
				failf("double click did not start the reply")
			}
			return true
		}},
		// A chat switch clears it.
		uiStep{"switch chat", func(u *ui) bool { u.sidebar.Select("bob@s.whatsapp.net"); return true }},
		uiStep{"switched", func(u *ui) bool { return u.chatView.ChatID() == "bob@s.whatsapp.net" }},
		uiStep{"cleared by switch", func(u *ui) bool {
			if rb.active() || rb.root.Visible() || rb.card.open() {
				failf("chat switch kept the reply")
			}
			return true
		}},
		// Logout clears it.
		stepReply("bo0001"),
		uiStep{"logout", func(u *ui) bool {
			u.loggedOut()
			if rb.active() {
				failf("logout kept the reply")
			}
			return true
		}},
	)...)
}

func TestReplyAction(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerQuoteExtensions()
	if len(extensions.msgActions) != 1 {
		t.Fatalf("actions %+v", extensions.msgActions)
	}
	act := extensions.msgActions[0]
	if act.ID != "reply" || act.Label != "Reply" || act.Order != 10 || !act.DoubleClick || act.Icon == nil || act.Danger {
		t.Fatalf("reply action %+v", act)
	}
	direct := model.Chat{ID: quoteAlice}
	m := model.Message{ID: "m1", ChatID: quoteAlice, Kind: model.KindText, Text: "hi", Status: model.StatusRead}

	// Incoming messages carry no status (the zero value): still offered.
	incoming := m
	incoming.Status = model.StatusPending
	// Without MessageActions: hidden.
	c := testRowContext()
	ctx := MessageActionCtx{Host: c.host(), Chat: direct, Msg: m}
	if replyVisible(ctx) {
		t.Fatal("reply offered without MessageActions")
	}
	qb, _ := newQuoteBackend()
	c.Backend = qb
	if !replyVisible(ctx) {
		t.Fatal("reply hidden on a normal message")
	}
	if in := (MessageActionCtx{Host: ctx.Host, Chat: direct, Msg: incoming}); !replyVisible(in) {
		t.Fatal("reply hidden on an incoming message without status")
	}
	for name, mut := range map[string]func(*MessageActionCtx){
		"deleted":     func(a *MessageActionCtx) { a.Msg.Deleted = true },
		"own pending": func(a *MessageActionCtx) { a.Msg.FromMe, a.Msg.Status = true, model.StatusPending },
		"own failed":  func(a *MessageActionCtx) { a.Msg.FromMe, a.Msg.Status = true, model.StatusFailed },
		"channel":     func(a *MessageActionCtx) { a.Chat.Kind = model.ChatNewsletter },
		"notice":      func(a *MessageActionCtx) { a.Msg.Kind = model.KindPinNotice },
	} {
		a := ctx
		mut(&a)
		if replyVisible(a) {
			t.Errorf("%s: reply offered", name)
		}
	}
	// Activating without a composer does nothing (lone Host).
	act.Activate(ctx)
	if startReply(c.host(), direct, m) || cancelReply(c.host()) {
		t.Fatal("reply without a composer")
	}
	dropRepliedMessage(c.host(), model.Event{ChatID: quoteAlice, MessageIDs: []string{"m1"}})
	dropRepliedMessage(nil, model.Event{})

	// Registered extensions.
	if len(extensions.shortcuts) != 1 || extensions.shortcuts[0].Trigger != "Escape" {
		t.Fatalf("shortcuts %+v", extensions.shortcuts)
	}
	if len(extensions.events[model.EventMessageRemoved]) != 1 || len(extensions.events[model.EventMessageDeleted]) != 1 {
		t.Fatal("event handlers")
	}
	if !ValidShow("m3-reply") || !ValidShow("m3-jump") {
		t.Fatalf("screenshot actions %v", ScreenshotActions())
	}
}

func TestQuoteScreenshotActions(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	fb := newM3(t)
	if quoteShotChatID != fake.M3DirectID || quoteShotTarget != fake.M3MsgQuoteTarget || quoteShotReply != fake.M3MsgReply {
		t.Fatal("screenshot fixture IDs drifted from the fake")
	}
	var replyErr, jumpErr, failErr error
	var replyDone, jumpDone, failDone bool
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		uiStep{"m3-reply", func(u *ui) bool {
			quoteShotReplyBar(u.c.Host(), func(err error) { replyErr, replyDone = err, true })
			return true
		}},
		uiStep{"reply done", func(u *ui) bool { return replyDone }},
		uiStep{"reply shown", func(u *ui) bool {
			rb := replyBarOf(u.c.Host())
			if replyErr != nil || rb == nil || !rb.active() || rb.quote.MessageID != fake.M3MsgQuoteTarget {
				failf("m3-reply: %v", replyErr)
			}
			// The fake's own reply shows its quote; the missing one its snippet.
			for id, snippet := range map[string]string{fake.M3MsgReply: "Can you send me the final slides from Tuesday's meeting?",
				fake.M3MsgReplyMissing: "Let's book the venue for the 20th before it fills up"} {
				if p := quoteTestPart(quoteRow(u, id)); !quoteTestShown(p) || p.view.snippet.Text() != snippet {
					failf("%s quote not shown", id)
				}
			}
			quoteShotJump(u.c.Host(), func(err error) { jumpErr, jumpDone = err, true })
			return true
		}},
		uiStep{"jump done", func(u *ui) bool { return jumpDone }},
		uiStep{"jump highlighted", func(u *ui) bool {
			if jumpErr != nil || u.chatView.Highlighted() != "m_"+fake.M3MsgQuoteTarget {
				failf("m3-jump: %v %q", jumpErr, u.chatView.Highlighted())
			}
			// A message that never loads times out with an error.
			quoteShotWhenLoaded(u.c.Host(), "no-such-message", func(err error) { failErr, failDone = err, true },
				func(model.Chat, model.Message) error { return nil })
			return true
		}},
		uiStep{"timeout", func(u *ui) bool { return failDone }},
		uiStep{"timeout error", func(u *ui) bool {
			if failErr == nil {
				failf("no timeout error")
			}
			return true
		}},
	)...)
}

func TestQuotePreviewLineBudget(t *testing.T) {
	testUI(t)
	ctx := testRowContext()
	part := newQuotePart(ctx.host()).(*quotePart)
	bar := newReplyBar(ctx.host()).(*replyBar)
	for _, text := range []string{"First\nSecond\nThird\nFourth", "A first line that has to wrap more than once in a small width\nSecond\nThird"} {
		q := model.Quote{MessageID: "original", Kind: model.KindText, FromMe: true, Text: text}
		part.Bind(BubbleBinding{Msg: quoteTestMsg("reply", &q)})
		bar.set("grp@g.us", q)
		for _, v := range []*quoteView{part.view, bar.view} {
			layout := v.snippet.Layout()
			layout.SetWidth(94 * pango.SCALE)
			if got := layout.LineCount(); got != 2 {
				t.Errorf("preview of %q rendered %d lines", text, got)
			}
		}
		if bar.quote.Text != text || part.q.Text != text || bar.SendOptions("grp@g.us").QuotedID != "original" {
			t.Fatal("preview altered the reply source")
		}
	}
}

func TestReplyToSelectionMenu(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	b, all := newQuoteBackend()
	target := &all[len(all)-6]
	target.Text = "🐧 here is a café 🌿 and more"
	target.Entities = nil
	orig := popupPopover
	popupPopover = func(*gtk.Popover) {}
	defer func() { popupPopover = orig }()
	runUISteps(t, b, Options{}, steps(stepLoaded, stepOpen(quoteAlice),
		uiStep{"selection leaves ordinary replies unchanged by default", func(u *ui) bool {
			w := quoteRow(u, target.ID)
			if w == nil || w.text.Text() != target.Text {
				return false
			}
			w.text.SelectRegion(12, 18)
			if !w.menu.open(nil) || !slices.Contains(popoverLabels(w.menu.popover), "Reply") {
				failf("missing ordinary reply action")
				return true
			}
			w.menu.popover.Child().(*gtk.Box).FirstChild().(*gtk.Button).Emit("clicked")
			rb := replyBarOf(u.c.Host())
			if !rb.active() || rb.quote.Partial || rb.quote.Text != target.Text {
				failf("expected full quote, got %+v", rb.quote)
			}
			cancelReply(u.c.Host())
			return true
		}},
		uiStep{"enable and reply to selection", func(u *ui) bool {
			prefTestApply(u, func(s *model.Settings) { s.ReplyToSelection = true })
			w := quoteRow(u, target.ID)
			w.text.SelectRegion(12, 18)
			if !w.menu.open(nil) || !slices.Contains(popoverLabels(w.menu.popover), "Reply to selection") {
				failf("missing reply action for %q", w.text.Text())
			}
			// A popover can take focus and clear the GTK selection.
			w.text.SelectRegion(0, 0)
			w.menu.popover.Child().(*gtk.Box).FirstChild().(*gtk.Button).Emit("clicked")
			rb := replyBarOf(u.c.Host())
			if !rb.active() || rb.view.snippet.Text() != "café 🌿" {
				failf("reply preview %q", rb.view.snippet.Text())
			}
			u.chatView.input.buf.SetText("yes")
			u.chatView.input.submit()
			if rb.active() {
				failf("reply bar remained open")
			}
			return true
		}},
		uiStep{"sent selection", func(u *ui) bool {
			sent := b.sent()
			if len(sent) == 0 {
				return false
			}
			if sent[0].QuotedID != target.ID || sent[0].QuoteSelection != "café 🌿" {
				failf("options %+v", sent[0])
			}
			prefTestApply(u, func(s *model.Settings) { s.ReplyToSelection = false })
			w := quoteRow(u, target.ID)
			w.text.SelectRegion(12, 18)
			if !w.menu.open(nil) || !slices.Contains(popoverLabels(w.menu.popover), "Reply") {
				failf("ordinary reply action did not return after disabling")
			}
			return true
		}},
	)...)
}
