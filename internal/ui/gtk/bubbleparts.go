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
	SlotBelowText                   // after the text and time (business card)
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
	Album        []model.Message
	tileW, tileH int
	mediaW       int // width its pictures fill (an announcement); 0: their own
	Host         *Host
	Chat         model.Chat
	Msg          model.Message
	First        bool // first bubble of a sender run
	Dark         bool
	// Names is the names generation: it changes when looked-up display
	// names arrive (Host.Name). Only parts registered with UsesNames rebind
	// for it; the others keep their binding.
	Names uint64
}

// BubblePart is one part instance in one (recycled) timeline row.
type BubblePart interface {
	Root() gtk.Widgetter
	Bind(b BubbleBinding) bool // false hides the part (SlotContent: falls back to the placeholder text)
	Unbind()                   // row recycled or message changed; drop references
}

// sameBindingPart is an optional interface for parts that only depend on a
// subset of BubbleBinding fields. When a row rebinds (e.g. an edit, reaction,
// receipt, or star change), bound parts reporting true skip Unbind/Bind so
// their widgets, Pango attributes, and media tickets stay intact.
type sameBindingPart interface {
	sameBinding(prev, next BubbleBinding) bool
}

// BubblePartSpec registers a bubble part (registerBubblePart).
type BubblePartSpec struct {
	ID          string
	Slot        BubbleSlot
	Order       int
	Kinds       []model.MessageKind      // SlotContent: required; others: nil = every kind
	Caption     CaptionMode              // SlotContent only
	BubbleClass string                   // CSS class added to the bubble while bound (e.g. "sticker" = transparent)
	UsesNames   bool                     // shows display names (Host.Name): rebound when a name resolves (BubbleBinding.Names)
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
	box    *gtk.Box
	specs  []BubblePartSpec
	parts  map[string]BubblePart // created on first need
	bound  map[string]bool       // bound (and visible) now
	failed map[string]bool       // New panicked or returned nil: not retried
}

// rowParts holds a timeline row's bubble parts. A row without registered
// parts has none of this (the M2 widget tree).
type rowParts struct {
	host    *Host
	slots   [SlotSide + 1]*partSlot
	classes []string // BubbleClass values on the bubble now

	// The binding the parts show now: a rebind with an equal message (and
	// the same chat, run position, theme and names) changes nothing.
	last    *BubbleBinding
	content *BubblePartSpec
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
		rp.slots[slot] = &partSlot{box: box, specs: specs, parts: map[string]BubblePart{}, bound: map[string]bool{}, failed: map[string]bool{}}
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
			p := ps.parts[id]
			safeCall("bubble part "+id+" Unbind", p.Unbind)
			gtk.BaseWidget(p.Root()).SetVisible(false)
		}
		clear(ps.bound)
		ps.box.SetVisible(false)
	}
	rp.setClasses(bubble, nil)
	rp.last, rp.content = nil, nil
}

// picturePart is a part that shows people's pictures.
type picturePart interface{ pictureChanged(jid string) }

// pictureChanged loads jid's picture again in the parts that show it (unbound
// ones too: see timelineRow.pictureChanged).
func (rp *rowParts) pictureChanged(jid string) {
	if rp == nil {
		return
	}
	for _, ps := range rp.slots {
		if ps == nil {
			continue
		}
		for _, p := range ps.parts {
			if p, ok := p.(picturePart); ok {
				p.pictureChanged(jid)
			}
		}
	}
}

// sameBinding reports whether a and b render the same parts.
func sameBinding(a, b BubbleBinding) bool {
	return a.Host == b.Host && a.Chat.ID == b.Chat.ID && a.Chat.Name == b.Chat.Name && a.Chat.Kind == b.Chat.Kind &&
		a.First == b.First && a.Dark == b.Dark && a.mediaW == b.mediaW &&
		timelineMsgEqual(a.Msg, b.Msg) && slices.EqualFunc(a.Album, b.Album, timelineMsgEqual)
}

// bind binds the parts that apply to b.Msg and hides the others. It
// returns the bound SlotContent spec, if any.
func (rp *rowParts) bind(bubble *gtk.Box, b BubbleBinding) (content *BubblePartSpec) {
	if rp == nil {
		return nil
	}
	if rp.last != nil && sameBinding(*rp.last, b) {
		if rp.last.Names != b.Names {
			rp.rebindNames(b)
		}
		return rp.content // nothing changed: no Unbind/Bind churn
	}
	var classes []string
	for slot, ps := range rp.slots {
		if ps == nil {
			continue
		}
		any := false
		target := b.Msg
		if BubbleSlot(slot) == SlotContent && len(b.Album) > 1 {
			target.Kind = kindAlbum
		}
		for i, spec := range ps.specs {
			if ps.bound[spec.ID] {
				if rp.last != nil {
					if sp, ok := ps.parts[spec.ID].(sameBindingPart); ok && sp.sameBinding(*rp.last, b) {
						any = true
						if spec.BubbleClass != "" {
							classes = append(classes, spec.BubbleClass)
						}
						if BubbleSlot(slot) == SlotContent {
							content = &ps.specs[i]
						}
						continue
					}
					if a, ok := ps.parts[spec.ID].(*albumPart); ok && a.update(*rp.last, b) {
						content, any = &ps.specs[i], true
						if spec.BubbleClass != "" {
							classes = append(classes, spec.BubbleClass)
						}
						continue
					}
				}
				safeCall("bubble part "+spec.ID+" Unbind", ps.parts[spec.ID].Unbind) // message changed or row recycled
				delete(ps.bound, spec.ID)
			}
			if !spec.appliesTo(target) || (BubbleSlot(slot) == SlotContent && content != nil) {
				if p := ps.parts[spec.ID]; p != nil {
					gtk.BaseWidget(p.Root()).SetVisible(false)
				}
				continue
			}
			p := rp.part(ps, i)
			if p == nil {
				continue // New panicked or returned nil
			}
			ok := false
			safeCall("bubble part "+spec.ID+" Bind", func() { ok = p.Bind(b) })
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
	bb := b
	rp.last, rp.content = &bb, content
	return content
}

// namesPart is a part that shows new names while it stays bound: a player
// must not be interrupted for them.
type namesPart interface{ namesChanged() }

// rebindNames rebinds only the bound parts that show names (UsesNames)
// after the names generation changed; images, posters and the rest keep
// their binding.
func (rp *rowParts) rebindNames(b BubbleBinding) {
	if rp == nil {
		return
	}
	for _, ps := range rp.slots {
		if ps == nil {
			continue
		}
		for _, spec := range ps.specs {
			if !spec.UsesNames || !ps.bound[spec.ID] {
				continue
			}
			p := ps.parts[spec.ID]
			if n, ok := p.(namesPart); ok {
				safeCall("bubble part "+spec.ID+" names", n.namesChanged)
				continue
			}
			safeCall("bubble part "+spec.ID+" Unbind", p.Unbind)
			ok := false
			safeCall("bubble part "+spec.ID+" Bind", func() { ok = p.Bind(b) })
			gtk.BaseWidget(p.Root()).SetVisible(ok)
			if !ok {
				delete(ps.bound, spec.ID)
			}
		}
	}
	bb := b
	rp.last = &bb
}

// part returns the part of specs[i], creating it (in order) on first need.
func (rp *rowParts) part(ps *partSlot, i int) BubblePart {
	spec := ps.specs[i]
	if p := ps.parts[spec.ID]; p != nil {
		return p
	}
	if ps.failed[spec.ID] {
		return nil
	}
	var p BubblePart
	safeCall("bubble part "+spec.ID+" New", func() { p = spec.New(rp.host) })
	if p == nil || p.Root() == nil {
		ps.failed[spec.ID] = true
		return nil
	}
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
