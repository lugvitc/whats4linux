package gtkui

// Reactions above the call card: each stands there for a moment with the name of
// who sent it, over the end of the chat list, for the card has nothing to spare.
// Few at a time, however many arrive, so that they neither fill the window nor
// keep the main thread busy.

import (
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

const (
	callFloatMax   = 3 // at a time
	callFloatTime  = 4 * time.Second
	callFloatLeast = time.Second     // seen at least this long before a newer one takes its place
	callFloatSay   = 3 * time.Second // between two announcements
	callFloatNames = 3               // reactions read out one by one in an announcement
	callFloatEdge  = 8               // px beside them: the card's own margin
)

// callFloatAnnounce reads msg out when the screen reader has nothing else to
// say (tests record it).
var callFloatAnnounce = announceC

// callFloats is the layer around one card. Main thread only.
type callFloats struct {
	root  *gtk.Overlay
	box   *gtk.Box
	shown []*callFloat // oldest first

	waiting []string // to be announced, callFloatNames at most
	more    int      // all that wait
	quiet   func()   // cancels the pause after an announcement (nil: none)
}

// callFloat is one emoji of one person; sent again meanwhile, it is counted.
type callFloat struct {
	who, emoji string
	since      time.Time
	n          int
	root       *gtk.Box
	count      *gtk.Label
	stop       func()
}

func newCallFloats(card gtk.Widgetter) *callFloats {
	f := &callFloats{root: gtk.NewOverlay(), box: gtk.NewBox(gtk.OrientationVertical, 4)}
	f.box.AddCSSClass("call-floats")
	f.box.SetCanTarget(false) // the chats under it still take the clicks
	f.box.SetVisible(false)
	f.root.SetChild(card)
	f.root.AddOverlay(f.box)
	f.root.ConnectGetChildPosition(func(gtk.Widgetter) (*gdk.Rectangle, bool) { return f.place(), true })
	f.root.ConnectUnmap(f.clear)
	return f
}

// place is the room of the floats: above the card, at its end, the newest
// beside it.
func (f *callFloats) place() *gdk.Rectangle {
	room := f.root.Width() - 2*callFloatEdge
	least, w, _, _ := f.box.Measure(gtk.OrientationHorizontal, -1)
	w = max(min(w, room), least)
	_, h, _, _ := f.box.Measure(gtk.OrientationVertical, w)
	r := gdk.NewRectangle(callFloatEdge+room-w, -h, w, h)
	return &r
}

// react shows and announces emoji from who (any key for a person), called name.
func (f *callFloats) react(who, name, emoji string) {
	if f.add(who, name, emoji) {
		f.say(i18n.Tf("%s reacted with %s", name, emoji))
	}
}

// add shows emoji and text, and reports whether that is new: who did the same a
// moment ago is only counted, and too many are left out.
func (f *callFloats) add(who, text, emoji string) bool {
	if !f.root.Mapped() {
		return false // nobody looks
	}
	now := callNow()
	for _, x := range f.shown {
		if x.who == who && x.emoji == emoji {
			x.n++
			x.count.SetText(fmt.Sprintf("×%d", x.n))
			x.count.SetVisible(true)
			f.keep(x)
			return false
		}
	}
	if len(f.shown) == callFloatMax {
		if now.Sub(f.shown[0].since) < callFloatLeast {
			return false
		}
		f.remove(f.shown[0])
	}
	x := &callFloat{who: who, emoji: emoji, since: now, n: 1, root: gtk.NewBox(gtk.OrientationHorizontal, 6), count: gtk.NewLabel("")}
	x.root.AddCSSClass("call-float")
	x.root.SetHAlign(gtk.AlignEnd)
	setClass(&x.root.Widget, "motion-in", animationsEnabled())
	glyph := gtk.NewLabel(emoji)
	glyph.AddCSSClass("call-float-emoji")
	label := gtk.NewLabel(text)
	label.SetXAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetLines(2)
	label.SetEllipsize(pango.EllipsizeEnd)
	label.SetMaxWidthChars(30)
	x.count.SetVisible(false)
	x.root.Append(glyph)
	x.root.Append(label)
	x.root.Append(x.count)
	f.shown = append(f.shown, x)
	f.box.Append(x.root)
	f.box.SetVisible(true)
	f.keep(x)
	return true
}

// keep has x stand for callFloatTime from now.
func (f *callFloats) keep(x *callFloat) {
	if x.stop != nil {
		x.stop()
	}
	x.root.RemoveCSSClass("leaving")
	x.stop = callAfter(callFloatTime, func() {
		if !animationsEnabled() {
			f.remove(x)
			return
		}
		x.root.AddCSSClass("leaving")
		x.stop = callAfter(motionBase*time.Millisecond, func() { f.remove(x) })
	})
}

func (f *callFloats) remove(x *callFloat) {
	x.stop()
	keep := f.shown[:0:0]
	for _, y := range f.shown {
		if y != x {
			keep = append(keep, y)
		}
	}
	f.shown = keep
	f.box.Remove(x.root)
	f.box.SetVisible(len(keep) > 0)
}

// clear takes everything away, unsaid.
func (f *callFloats) clear() {
	for len(f.shown) > 0 {
		f.remove(f.shown[0])
	}
	if f.quiet != nil {
		f.quiet()
	}
	f.waiting, f.more, f.quiet = nil, 0, nil
}

// say announces text now, or together with what else comes during the pause.
func (f *callFloats) say(text string) {
	f.more++
	if f.waiting = append(f.waiting, text); len(f.waiting) > callFloatNames {
		f.waiting = f.waiting[:callFloatNames]
	}
	if f.quiet == nil {
		f.sayWaiting()
	}
}

func (f *callFloats) sayWaiting() {
	f.quiet = nil
	if f.more == 0 {
		return
	}
	text := strings.Join(f.waiting, ", ")
	if f.more > callFloatNames {
		text = fmt.Sprintf(i18n.N("%d reaction", "%d reactions", f.more), f.more)
	}
	f.waiting, f.more = nil, 0
	callFloatAnnounce(f.root, text)
	f.quiet = callAfter(callFloatSay, f.sayWaiting)
}
