package gtkui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Reactions pill (React Reactions.tsx ReactionBubble, MessageItem.tsx
// placement): a white (dark: dark-tertiary) rounded pill under the bubble
// edge, right-aligned under our own bubbles and left-aligned under
// received ones, listing each emoji with its count when more than one
// person used it. Clicking it (or Enter) opens the reactor list
// (reactions_details.go); live EventReaction updates arrive through
// reactions_events.go and change the pill in place.
//
// GTK CSS has no negative margins (C3 report), so the pill sits in the
// overhang slot just under the bubble instead of overlapping its edge.

const (
	reactionsPartID = "reactions"
	// pillMaxKinds is the most emoji kinds the pill shows; beyond it the
	// first pillMaxKinds-1 show and "+N" counts the rest.
	pillMaxKinds = 4
	// maxReactionBytes bounds one reaction's emoji (the longest RGI
	// sequences are ~35 bytes); longer or invalid ones are not shown.
	maxReactionBytes = 64
	// pillInset is the pill's offset from the bubble's side (React
	// right-2 / left-2).
	pillInset = 8
)

func init() { registerReactionPills() }

// registerReactionPills registers the pill part, the live reaction
// handlers and the screenshot actions (init; tests call it after
// isolateExtensions).
func registerReactionPills() {
	registerBubblePart(BubblePartSpec{ID: reactionsPartID, Slot: SlotOverhang, New: newReactionsPart})
	registerReactionEvents()
	registerReactionShots()
}

// --- pure helpers ---

// validReactionEmoji reports whether s can be shown as a reaction.
func validReactionEmoji(s string) bool {
	return s != "" && len(s) <= maxReactionBytes && utf8.ValidString(s)
}

// reactionBase is s without emoji variation selectors, so "❤" and "❤️"
// are one reaction (skin tones stay distinct, as on WhatsApp).
func reactionBase(s string) string { return strings.ReplaceAll(s, "️", "") }

// pillGroups is view.GroupReactions of set with variation-selector
// variants merged (the first form seen is shown) and malformed emojis
// dropped, ordered by count (ties keep first appearance). nil when
// nothing is shown. set is never mutated.
func pillGroups(set *model.ReactionSet) []view.ReactionGroup {
	var out []view.ReactionGroup
	idx := map[string]int{}
	for _, g := range view.GroupReactions(set) {
		if !validReactionEmoji(g.Emoji) {
			continue
		}
		k := reactionBase(g.Emoji)
		if i, ok := idx[k]; ok {
			out[i].Senders = slices.Concat(out[i].Senders, g.Senders)
			out[i].Mine = out[i].Mine || g.Mine
			continue
		}
		idx[k] = len(out)
		out = append(out, view.ReactionGroup{Emoji: g.Emoji, Senders: slices.Clone(g.Senders), Mine: g.Mine})
	}
	slices.SortStableFunc(out, func(a, b view.ReactionGroup) int { return len(b.Senders) - len(a.Senders) })
	return out
}

// pillItems is the pill text per shown group (view.PillLabel) and how
// many more kinds hide behind "+N".
func pillItems(groups []view.ReactionGroup) (labels []string, more int) {
	if len(groups) > pillMaxKinds {
		return view.PillLabel(groups[:pillMaxKinds-1]), len(groups) - (pillMaxKinds - 1)
	}
	return view.PillLabel(groups), 0
}

// moreLabel is the overflow item ("" = none).
func moreLabel(more int) string {
	if more <= 0 {
		return ""
	}
	return "+" + strconv.Itoa(more)
}

// pillAccessibleLabel describes every group for screen readers:
// "3 reactions: 👍 2, ❤️ 1" ("" without reactions).
func pillAccessibleLabel(groups []view.ReactionGroup) string {
	if len(groups) == 0 {
		return ""
	}
	total := 0
	parts := make([]string, len(groups))
	for i, g := range groups {
		total += len(g.Senders)
		parts[i] = g.Emoji + " " + strconv.Itoa(len(g.Senders))
	}
	// One format per plural form, so a catalog can reorder the parts
	// (%[1]d, %[2]s).
	return fmt.Sprintf(i18n.N("%d reaction: %s", "%d reactions: %s", total), total, strings.Join(parts, ", "))
}

// pillMargins is the pill's horizontal placement under a bubble of m in
// chat: our bubbles end-aligned, received ones start-aligned past the
// group avatar gap (bubble.go geometry).
func pillMargins(chat model.Chat, m model.Message) (align gtk.Align, start, end int) {
	if m.FromMe {
		return gtk.AlignEnd, 0, bubbleMargin + pillInset
	}
	if chat.Kind == model.ChatGroup {
		return gtk.AlignStart, senderBubbleGap + pillInset, 0
	}
	return gtk.AlignStart, bubbleMargin + pillInset, 0
}

// pillCountStart is the byte offset of the count in a pill item ("👍 2"
// → 5), or -1 when the item is the emoji alone.
func pillCountStart(item string) int {
	i := strings.LastIndexByte(item, ' ')
	if i <= 0 || i == len(item)-1 {
		return -1
	}
	return i + 1
}

// pillCountAttrs styles an item's count like React's text-[11px]
// font-semibold muted count next to a text-sm emoji (nil: emoji only).
func pillCountAttrs(item string) *pango.AttrList {
	start := pillCountStart(item)
	if start < 0 {
		return nil
	}
	list := pango.NewAttrList()
	for _, a := range []*pango.Attribute{
		pango.NewAttrScale(11.0 / 14.0),
		pango.NewAttrWeight(pango.WeightSemibold),
		pango.NewAttrForegroundAlpha(alpha16(0.75)),
	} {
		a.SetStartIndex(uint(start))
		a.SetEndIndex(uint(len(item)))
		list.Insert(a)
	}
	return list
}

// --- the part ---

// reactionsPart is the pill of one (recycled) timeline row. Main thread
// only.
type reactionsPart struct {
	h      *Host
	btn    *gtk.Button
	box    *gtk.Box
	labels []*gtk.Label // one per shown group (reused)
	more   *gtk.Label
	shown  []string // texts shown now (value compare before relabelling)
	a11y   string
	b      BubbleBinding
	ok     bool
}

func newReactionsPart(h *Host) BubblePart {
	p := &reactionsPart{h: h}
	p.box = gtk.NewBox(gtk.OrientationHorizontal, 6)
	p.box.AddCSSClass("reaction-pill-items")
	p.more = gtk.NewLabel("")
	p.more.AddCSSClass("reaction-pill-count")
	p.more.SetVisible(false)
	p.box.Append(p.more)
	p.btn = gtk.NewButton()
	p.btn.AddCSSClass("reaction-pill")
	p.btn.SetChild(p.box)
	p.btn.SetHExpand(false)
	p.btn.ConnectClicked(p.activate)
	return p
}

func (p *reactionsPart) Root() gtk.Widgetter { return p.btn }

func (p *reactionsPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Chat.Kind == next.Chat.Kind &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.FromMe == next.Msg.FromMe &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Reactions != nil && prev.Msg.Reactions == next.Msg.Reactions
}

// Bind shows m's reactions; false (hidden) when there are none.
func (p *reactionsPart) Bind(b BubbleBinding) bool {
	groups := pillGroups(b.Msg.Reactions)
	p.b, p.ok = b, len(groups) > 0
	if !p.ok {
		return false
	}
	labels, more := pillItems(groups)
	p.show(labels, more)
	if a := pillAccessibleLabel(groups); a != p.a11y {
		p.a11y = a
		p.btn.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(a)})
	}
	align, start, end := pillMargins(b.Chat, b.Msg)
	p.btn.SetHAlign(align)
	p.btn.SetMarginStart(start)
	p.btn.SetMarginEnd(end)
	if d := openDetails(p.h); d != nil && d.anchoredTo(p.btn) && d.msgID == b.Msg.ID {
		d.refresh(b.Msg) // live change while the list is open
	}
	return true
}

// show relabels the pill only when its texts changed (by value).
func (p *reactionsPart) show(labels []string, more int) {
	texts := append(slices.Clone(labels), moreLabel(more))
	if slices.Equal(texts, p.shown) {
		return
	}
	p.shown = texts
	for len(p.labels) < len(labels) {
		l := gtk.NewLabel("")
		l.AddCSSClass("reaction-pill-item")
		var prev gtk.Widgetter
		if n := len(p.labels); n > 0 {
			prev = p.labels[n-1]
		}
		p.box.InsertChildAfter(l, prev)
		p.labels = append(p.labels, l)
	}
	for i, l := range p.labels {
		l.SetVisible(i < len(labels))
		if i < len(labels) {
			l.SetText(labels[i])
			l.SetAttributes(pillCountAttrs(labels[i]))
		}
	}
	p.more.SetText(moreLabel(more))
	p.more.SetVisible(more > 0)
}

// Unbind forgets the message. An open reactor list anchored here closes
// unless the row is rebound to the same message at once (a live update
// unbinds and rebinds in one pass).
func (p *reactionsPart) Unbind() {
	p.b, p.ok = BubbleBinding{}, false
	d := openDetails(p.h)
	if d == nil || !d.anchoredTo(p.btn) {
		return
	}
	coreglib.IdleAdd(func() {
		if openDetails(p.h) == d && d.anchoredTo(p.btn) && (!p.ok || p.b.Msg.ID != d.msgID || p.b.Chat.ID != d.chatID) {
			d.close()
		}
	})
}

// activate toggles the reactor list for the bound message.
func (p *reactionsPart) activate() {
	if !p.ok {
		return
	}
	if d := openDetails(p.h); d != nil && d.anchoredTo(p.btn) {
		d.close()
		return
	}
	m := p.b.Msg
	if cur, ok := p.h.Message(p.b.Chat.ID, m.ID); ok {
		m = cur
	}
	openReactionDetails(p.h, p.btn, p.b.Chat, m)
}
