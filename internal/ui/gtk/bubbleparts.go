package gtkui

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Bubble parts: widgets milestones add to message bubbles (React
// MessageItem.tsx: QuotedMessage above the content, MediaContent /
// poll / contact card as the body, LinkPreview after the text,
// Reactions under the bubble edge, the hover quick-react button beside
// it).

// BubbleSlot is where a bubble part sits.
type BubbleSlot int

const (
	SlotQuote     BubbleSlot = iota // inside the bubble, after sender/forwarded lines
	SlotContent                     // kind-specific body, above the text (media, poll, contact card)
	SlotBelowText                   // after the text and time (link preview)
	SlotOverhang                    // under the bubble edge (reactions pill)
	SlotSide                        // beside the bubble, visible on row hover (quick react)
)

// CaptionMode says how the text label shows a message whose SlotContent
// part is bound.
type CaptionMode int

const (
	CaptionBelow  CaptionMode = iota // text shows m.Text without the kind placeholder
	CaptionHidden                    // text label hidden (poll, contact card)
)

// BubbleBinding is what a part is bound to.
type BubbleBinding struct {
	Host  *Host
	Chat  model.Chat
	Msg   model.Message
	First bool // first bubble of a sender run
	Dark  bool
}

// BubblePart is one part instance in one (recycled) timeline row.
type BubblePart interface {
	Root() gtk.Widgetter
	Bind(b BubbleBinding) bool // false hides the part (SlotContent: falls back to the placeholder text)
	Unbind()                   // row recycled or message changed; drop references
}

// BubblePartSpec registers a bubble part (registerBubblePart).
type BubblePartSpec struct {
	ID          string
	Slot        BubbleSlot
	Order       int
	Kinds       []model.MessageKind      // SlotContent: required; others: nil = every kind
	Caption     CaptionMode              // SlotContent only
	BubbleClass string                   // CSS class added to the bubble while bound (e.g. "sticker" = transparent)
	New         func(h *Host) BubblePart // created lazily per recycled row
}

// appliesTo reports whether the part is bound for m. A deleted message
// binds no parts.
func (s BubblePartSpec) appliesTo(m model.Message) bool {
	if m.Deleted || m.Kind == model.KindDeleted {
		return false
	}
	return len(s.Kinds) == 0 || slices.Contains(s.Kinds, m.Kind)
}

// partSlot is one slot container of a row and the parts living in it.
type partSlot struct {
	box   *gtk.Box
	specs []BubblePartSpec
	parts map[string]BubblePart // created on first need
	bound map[string]bool       // bound (and visible) now
}

// rowParts holds a timeline row's bubble parts. A row without registered
// parts has none of this (the M2 widget tree).
type rowParts struct {
	host    *Host
	slots   [SlotSide + 1]*partSlot
	classes []string // BubbleClass values on the bubble now
}

// newRowParts creates the slot containers that have registered parts;
// it returns nil when no part is registered.
func newRowParts(h *Host, reg *extensionRegistry) *rowParts {
	if len(reg.bubbleParts) == 0 {
		return nil
	}
	rp := &rowParts{host: h}
	for slot := SlotQuote; slot <= SlotSide; slot++ {
		specs := reg.bubblePartsFor(slot)
		if len(specs) == 0 {
			continue
		}
		orient := gtk.OrientationVertical
		if slot == SlotSide {
			orient = gtk.OrientationHorizontal
		}
		box := gtk.NewBox(orient, 0)
		box.AddCSSClass(slotClass[slot])
		box.SetVisible(false)
		rp.slots[slot] = &partSlot{box: box, specs: specs, parts: map[string]BubblePart{}, bound: map[string]bool{}}
	}
	return rp
}

var slotClass = [...]string{
	SlotQuote:     "bubble-slot-quote",
	SlotContent:   "bubble-slot-content",
	SlotBelowText: "bubble-slot-below",
	SlotOverhang:  "bubble-slot-overhang",
	SlotSide:      "bubble-slot-side",
}

// box returns the container of slot, or nil.
func (rp *rowParts) box(slot BubbleSlot) *gtk.Box {
	if rp == nil || rp.slots[slot] == nil {
		return nil
	}
	return rp.slots[slot].box
}

// unbindAll unbinds and hides every bound part (separator rows, deleted
// messages, teardown) and drops the bubble classes.
func (rp *rowParts) unbindAll(bubble *gtk.Box) {
	if rp == nil {
		return
	}
	for _, ps := range rp.slots {
		if ps == nil {
			continue
		}
		for id := range ps.bound {
			ps.parts[id].Unbind()
			gtk.BaseWidget(ps.parts[id].Root()).SetVisible(false)
		}
		clear(ps.bound)
		ps.box.SetVisible(false)
	}
	rp.setClasses(bubble, nil)
}

// bind binds the parts that apply to b.Msg and hides the others. It
// returns the bound SlotContent spec, if any.
func (rp *rowParts) bind(bubble *gtk.Box, b BubbleBinding) (content *BubblePartSpec) {
	if rp == nil {
		return nil
	}
	var classes []string
	for slot, ps := range rp.slots {
		if ps == nil {
			continue
		}
		any := false
		for i, spec := range ps.specs {
			if ps.bound[spec.ID] {
				ps.parts[spec.ID].Unbind() // message changed or row recycled
				delete(ps.bound, spec.ID)
			}
			if !spec.appliesTo(b.Msg) || (BubbleSlot(slot) == SlotContent && content != nil) {
				if p := ps.parts[spec.ID]; p != nil {
					gtk.BaseWidget(p.Root()).SetVisible(false)
				}
				continue
			}
			p := rp.part(ps, i)
			ok := p.Bind(b)
			gtk.BaseWidget(p.Root()).SetVisible(ok)
			if !ok {
				continue
			}
			ps.bound[spec.ID] = true
			any = true
			if spec.BubbleClass != "" {
				classes = append(classes, spec.BubbleClass)
			}
			if BubbleSlot(slot) == SlotContent {
				content = &ps.specs[i]
			}
		}
		ps.box.SetVisible(any)
	}
	rp.setClasses(bubble, classes)
	return content
}

// part returns the part of specs[i], creating it (in order) on first need.
func (rp *rowParts) part(ps *partSlot, i int) BubblePart {
	spec := ps.specs[i]
	if p := ps.parts[spec.ID]; p != nil {
		return p
	}
	p := spec.New(rp.host)
	ps.parts[spec.ID] = p
	// Keep registration order: insert after the nearest earlier part.
	var prev gtk.Widgetter
	for j := i - 1; j >= 0; j-- {
		if q := ps.parts[ps.specs[j].ID]; q != nil {
			prev = q.Root()
			break
		}
	}
	ps.box.InsertChildAfter(p.Root(), prev)
	return p
}

// setClasses replaces the BubbleClass values on bubble.
func (rp *rowParts) setClasses(bubble *gtk.Box, classes []string) {
	for _, c := range rp.classes {
		if !slices.Contains(classes, c) {
			bubble.RemoveCSSClass(c)
		}
	}
	for _, c := range classes {
		bubble.AddCSSClass(c)
	}
	rp.classes = classes
}
