// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func testRowContext() *Context {
	return &Context{Ctx: context.Background(), Backend: &stubBackend{}, Now: func() time.Time { return extT0 },
		Dark: func() bool { return false }, Post: func(func()) {}}
}

func msgRow(m model.Message) view.Row {
	return view.Row{Kind: view.RowMessage, Key: "m_" + m.ID, Msg: &m, FirstInGroup: true}
}

// partsOf records every probe part a spec created.
type partsOf struct{ made []*probePart }

func (p *partsOf) spec(id string, slot BubbleSlot, kinds []model.MessageKind, bind func(BubbleBinding) bool) BubblePartSpec {
	return BubblePartSpec{ID: id, Slot: slot, Kinds: kinds, New: func(h *Host) BubblePart {
		pp := &probePart{bind: bind}
		p.made = append(p.made, pp)
		return pp
	}}
}

func TestBubblePartsRecycle(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var media, quote, reactions partsOf
	ms := media.spec("media", SlotContent, []model.MessageKind{model.KindImage, model.KindSticker}, nil)
	ms.BubbleClass = "media-bubble"
	registerBubblePart(ms)
	registerBubblePart(quote.spec("quote", SlotQuote, nil, func(b BubbleBinding) bool { return b.Msg.Quote != nil }))
	registerBubblePart(reactions.spec("reactions", SlotOverhang, nil, func(b BubbleBinding) bool { return b.Msg.Reactions != nil }))

	c := testRowContext()
	w := newTimelineRow(c)
	if len(media.made)+len(quote.made)+len(reactions.made) != 0 {
		t.Fatal("parts created before first need")
	}
	img := model.Message{ID: "1", ChatID: "c", Kind: model.KindImage, Text: "caption",
		ReplyToID: "0", Quote: &model.Quote{}, Reactions: &model.ReactionSet{}}
	w.bind(msgRow(img), false)
	if len(media.made) != 1 || len(quote.made) != 1 || len(reactions.made) != 1 {
		t.Fatalf("parts made %d %d %d", len(media.made), len(quote.made), len(reactions.made))
	}
	mp, qp, rp := media.made[0], quote.made[0], reactions.made[0]
	for _, p := range []*probePart{mp, qp, rp} {
		if p.binds != 1 || !p.root.Visible() || p.last.Msg.ID != "1" || !p.last.First || p.last.Host != c.host() {
			t.Fatalf("part not bound: %+v", p)
		}
	}
	if !w.bubble.HasCSSClass("media-bubble") {
		t.Fatal("bubble class missing")
	}
	for _, slot := range []BubbleSlot{SlotQuote, SlotContent, SlotOverhang} {
		if !w.parts.box(slot).Visible() {
			t.Fatalf("slot %d hidden", slot)
		}
	}

	// Recycled for a plain text message: parts unbound and hidden, class
	// removed; the reactions part is rebound (it applies to every kind).
	txt := model.Message{ID: "2", ChatID: "c", Kind: model.KindText, Text: "hello"}
	w.bind(msgRow(txt), false)
	if mp.unbinds != 1 || mp.root.Visible() || w.parts.box(SlotContent).Visible() {
		t.Fatalf("media part still shown (unbinds %d)", mp.unbinds)
	}
	if qp.unbinds != 1 || qp.binds != 2 || qp.root.Visible() {
		t.Fatalf("quote part: binds %d unbinds %d", qp.binds, qp.unbinds)
	}
	if rp.unbinds != 1 || w.parts.box(SlotOverhang).Visible() {
		t.Fatal("reactions shown for a message without them")
	}
	if w.bubble.HasCSSClass("media-bubble") {
		t.Fatal("bubble class kept")
	}
	if len(media.made) != 1 {
		t.Fatal("part created again")
	}

	// Back to an image: the same part instance is reused.
	w.bind(msgRow(img), false)
	if len(media.made) != 1 || mp.binds != 2 || !mp.root.Visible() {
		t.Fatal("part not reused")
	}

	// Deleted messages bind nothing.
	del := img
	del.Deleted = true
	w.bind(msgRow(del), false)
	if mp.root.Visible() || qp.root.Visible() || rp.root.Visible() || w.bubble.HasCSSClass("media-bubble") {
		t.Fatal("parts shown for a deleted message")
	}

	// A separator row unbinds everything.
	w.bind(msgRow(img), false)
	n := mp.unbinds
	w.bind(view.Row{Kind: view.RowSeparator, Key: "d_1", Label: "Today"}, false)
	if mp.unbinds != n+1 || w.bubble.HasCSSClass("media-bubble") || w.parts.box(SlotContent).Visible() {
		t.Fatal("separator kept parts bound")
	}
}

func TestBubblePartsOrderAndSide(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var a, b, side partsOf
	sa := a.spec("a", SlotBelowText, nil, func(bb BubbleBinding) bool { return bb.Msg.Text == "both" })
	sa.Order = 1
	sb := b.spec("b", SlotBelowText, nil, nil)
	sb.Order = 2
	registerBubblePart(sb)
	registerBubblePart(sa)
	registerBubblePart(side.spec("react", SlotSide, nil, nil))

	w := newTimelineRow(testRowContext())
	// b is created first (a does not apply), then a: a must still come
	// first in the slot.
	w.bind(msgRow(model.Message{ID: "1", Text: "only b"}), false)
	w.bind(msgRow(model.Message{ID: "2", Text: "both"}), false)
	box := w.parts.box(SlotBelowText)
	if first := box.FirstChild(); first == nil || !sameWidget(first, a.made[0].root) {
		t.Fatal("registration order not kept")
	}
	// Side slot: right of incoming bubbles, left of outgoing ones.
	sideBox := w.parts.box(SlotSide)
	w.bind(msgRow(model.Message{ID: "3", Text: "in"}), false)
	if !sameWidget(w.bubbleSide.LastChild(), sideBox) {
		t.Fatal("side slot not after an incoming bubble")
	}
	w.bind(msgRow(model.Message{ID: "4", Text: "out", FromMe: true}), false)
	if !sameWidget(w.bubbleSide.FirstChild(), sideBox) {
		t.Fatal("side slot not before an outgoing bubble")
	}
	w.bind(msgRow(model.Message{ID: "5", Text: "out", FromMe: true}), false)
	if !sameWidget(w.bubbleSide.FirstChild(), sideBox) {
		t.Fatal("side slot moved for a second outgoing bubble")
	}
}

func TestCaptionModes(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	bindOK := true
	media := BubblePartSpec{ID: "media", Slot: SlotContent, Kinds: []model.MessageKind{model.KindImage}, Caption: CaptionBelow,
		New: func(*Host) BubblePart { return &probePart{bind: func(BubbleBinding) bool { return bindOK }} }}
	poll := BubblePartSpec{ID: "poll", Slot: SlotContent, Kinds: []model.MessageKind{model.KindPoll}, Caption: CaptionHidden,
		New: func(*Host) BubblePart { return &probePart{} }}
	registerBubblePart(media)
	registerBubblePart(poll)
	w := newTimelineRow(testRowContext())

	w.bind(msgRow(model.Message{ID: "1", Kind: model.KindImage, Text: "nice view"}), false)
	if !w.text.Visible() || w.text.Text() != "nice view" {
		t.Fatalf("caption %q visible=%v", w.text.Text(), w.text.Visible())
	}
	w.bind(msgRow(model.Message{ID: "2", Kind: model.KindImage}), false)
	if w.text.Visible() {
		t.Fatalf("empty caption shown: %q", w.text.Text())
	}
	w.bind(msgRow(model.Message{ID: "3", Kind: model.KindPoll, Text: "Lunch?"}), false)
	if w.text.Visible() {
		t.Fatal("CaptionHidden text shown")
	}
	// Bind false falls back to the placeholder text.
	bindOK = false
	w.bind(msgRow(model.Message{ID: "4", Kind: model.KindImage}), false)
	if !w.text.Visible() || w.text.Text() == "" {
		t.Fatalf("placeholder missing: %q", w.text.Text())
	}
	// Plain text is unaffected.
	w.bind(msgRow(model.Message{ID: "5", Kind: model.KindText, Text: "plain"}), false)
	if !w.text.Visible() || w.text.Text() != "plain" {
		t.Fatal("plain text")
	}
}

func TestSystemRows(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	made := 0
	registerSystemRow(model.KindUnsupported, func(h *Host, m model.Message) gtk.Widgetter {
		made++
		return gtk.NewLabel(m.SenderName + " pinned a message")
	})
	w := newTimelineRow(testRowContext())
	notice := model.Message{ID: "n1", Kind: model.KindUnsupported, SenderName: "Alice"}
	w.bind(msgRow(notice), false)
	if w.system == nil || !w.system.Visible() || w.row.Visible() || w.sep.Visible() {
		t.Fatal("system row not shown instead of the bubble")
	}
	pill, ok := w.system.FirstChild().(*gtk.Label)
	if !ok || pill.Text() != "Alice pinned a message" || !pill.HasCSSClass("system-pill") {
		t.Fatalf("pill %v", w.system.FirstChild())
	}
	// The same message rebinds without rebuilding.
	w.bind(msgRow(notice), false)
	if made != 1 {
		t.Fatalf("rebuilt %d times", made)
	}
	// A changed message rebuilds.
	notice.SenderName = "Bob"
	w.bind(msgRow(notice), false)
	if made != 2 || w.system.FirstChild().(*gtk.Label).Text() != "Bob pinned a message" {
		t.Fatal("not rebuilt")
	}
	// Recycled for a normal message: the bubble returns.
	w.bind(msgRow(model.Message{ID: "x", Kind: model.KindText, Text: "hi"}), false)
	if w.system.Visible() || !w.row.Visible() {
		t.Fatal("bubble not restored")
	}
	w.bind(view.Row{Kind: view.RowSeparator, Key: "d", Label: "Today"}, false)
	if w.system.Visible() || !w.sep.Visible() {
		t.Fatal("separator not restored")
	}
	// A factory returning nil or panicking leaves an empty pill.
	isolateExtensions(t)
	registerSystemRow(model.KindLocation, func(*Host, model.Message) gtk.Widgetter { panic("x") })
	w2 := newTimelineRow(testRowContext())
	w2.bind(msgRow(model.Message{ID: "p", Kind: model.KindLocation}), false)
	if w2.system == nil || w2.system.FirstChild() != nil {
		t.Fatal("panicking factory")
	}
}

func TestNoPartsKeepsM2Row(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := newTimelineRow(testRowContext())
	if w.parts != nil || w.menu != nil || w.bubbleWrap != nil || w.bubbleSide != nil {
		t.Fatal("extension widgets without registrations")
	}
	// The bubble sits directly in the content box (M2 tree).
	if p := w.bubble.Parent(); p == nil || !sameWidget(p, w.content) {
		t.Fatal("bubble not a direct child of the content box")
	}
	w.bind(msgRow(model.Message{ID: "1", Kind: model.KindImage, Text: "cap"}), false)
	if !w.text.Visible() {
		t.Fatal("text hidden without parts")
	}
}

// samePart is a probePart that skips Unbind/Bind when same returns true.
type samePart struct {
	probePart
	same func(prev, next BubbleBinding) bool
}

func (p *samePart) sameBinding(prev, next BubbleBinding) bool { return p.same(prev, next) }

// An edit or reaction rebinds only the part whose fields changed; other
// parts keep their binding (no Unbind/Bind churn).
func TestBubblePartsSameBindingSkipsUnchanged(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var quote, reactions *samePart
	registerBubblePart(BubblePartSpec{ID: "quote", Slot: SlotQuote, New: func(*Host) BubblePart {
		quote = &samePart{same: func(prev, next BubbleBinding) bool {
			return prev.Msg.Quote != nil && prev.Msg.Quote == next.Msg.Quote
		}}
		return quote
	}})
	registerBubblePart(BubblePartSpec{ID: "reactions", Slot: SlotOverhang, New: func(*Host) BubblePart {
		reactions = &samePart{same: func(prev, next BubbleBinding) bool {
			return prev.Msg.Reactions != nil && prev.Msg.Reactions == next.Msg.Reactions
		}}
		return reactions
	}})

	w := newTimelineRow(testRowContext())
	q := &model.Quote{Text: "q1"}
	r1 := &model.ReactionSet{}
	r2 := &model.ReactionSet{}
	msg := model.Message{ID: "1", ChatID: "c", Kind: model.KindText, Text: "hi", Quote: q, Reactions: r1}
	w.bind(msgRow(msg), false)
	if quote.binds != 1 || quote.unbinds != 0 || reactions.binds != 1 || reactions.unbinds != 0 {
		t.Fatalf("initial: quote %d/%d reactions %d/%d", quote.binds, quote.unbinds, reactions.binds, reactions.unbinds)
	}

	// Reaction changes: only reactions rebinds; quote stays bound.
	msg.Reactions = r2
	w.bind(msgRow(msg), false)
	if quote.binds != 1 || quote.unbinds != 0 || reactions.binds != 2 || reactions.unbinds != 1 {
		t.Fatalf("reaction: quote %d/%d reactions %d/%d", quote.binds, quote.unbinds, reactions.binds, reactions.unbinds)
	}

	// Text edit: neither quote nor reactions rebinds.
	msg.Text = "edited"
	msg.Edited = true
	w.bind(msgRow(msg), false)
	if quote.binds != 1 || quote.unbinds != 0 || reactions.binds != 2 || reactions.unbinds != 1 {
		t.Fatalf("edit: quote %d/%d reactions %d/%d", quote.binds, quote.unbinds, reactions.binds, reactions.unbinds)
	}

	// Quote changes: only quote rebinds; reactions stays bound.
	msg.Quote = &model.Quote{Text: "q2"}
	w.bind(msgRow(msg), false)
	if quote.binds != 2 || quote.unbinds != 1 || reactions.binds != 2 || reactions.unbinds != 1 {
		t.Fatalf("quote: quote %d/%d reactions %d/%d", quote.binds, quote.unbinds, reactions.binds, reactions.unbinds)
	}
}

// sameWidget compares the GObjects behind two widget wrappers.
func sameWidget(a, b gtk.Widgetter) bool {
	if a == nil || b == nil {
		return a == b
	}
	return coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}
