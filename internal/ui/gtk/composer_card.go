package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// composerCard wraps a card shown above the composer's input row (the
// reply bar, the attachment preview) in a revealer: the composer's height,
// and with it the message list above, moves with the card instead of
// jumping. The card's content fades in (css motion-in / motion-again)
// while the revealer slides. The revealer itself stays visible: a closed
// card is the revealer's hidden child, so the next show is mapped and
// animates.
type composerCard struct {
	rev      *gtk.Revealer
	card     *gtk.Widget
	replay   func()
	onHidden func() // the card finished leaving (or left at once)
}

func newComposerCard(card gtk.Widgetter) *composerCard {
	c := &composerCard{rev: gtk.NewRevealer(), card: gtk.BaseWidget(card), replay: entranceReplay(card)}
	c.rev.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	c.rev.SetTransitionDuration(motionBase)
	c.card.SetVisible(false)
	c.rev.SetChild(card)
	c.rev.NotifyProperty("child-revealed", c.revealed)
	return c
}

// open reports whether the card is shown or on its way in.
func (c *composerCard) open() bool { return c.rev.RevealChild() }

// show slides the card in over motionBase and fades its content in. A
// card already open only fades its new content in.
func (c *composerCard) show() {
	if c.open() && c.card.Visible() {
		c.replay()
		return
	}
	c.card.SetVisible(true)
	c.rev.SetTransitionDuration(motionBase)
	c.rev.SetRevealChild(true)
	c.replay()
}

// hide slides the card out over motionExit(motionBase), or removes it at
// once (!animate: a send, a chat switch), leaving nothing to wait for.
func (c *composerCard) hide(animate bool) {
	if !animate {
		c.rev.SetTransitionDuration(0)
		c.rev.SetRevealChild(false)
		c.gone()
		return
	}
	if !c.open() {
		return
	}
	c.rev.SetTransitionDuration(motionExit(motionBase))
	c.rev.SetRevealChild(false) // unmapped or reduced motion: revealed runs now
}

// revealed hides the card once the revealer closed (not when a show
// reversed the slide meanwhile).
func (c *composerCard) revealed() {
	if !c.rev.RevealChild() && !c.rev.ChildRevealed() {
		c.gone()
	}
}

func (c *composerCard) gone() {
	c.card.SetVisible(false)
	if c.onHidden != nil {
		c.onHidden()
	}
}
