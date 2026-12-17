package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

const replyDistance = 64 // logical pixels

// A row owns one gesture at a time. Only claim horizontal motion, after
// the movement threshold, so clicks, selection and vertical scrolling work.
type replySwipe struct {
	w               *timelineRow
	action          MessageAction
	arrow           *gtk.DrawingArea
	id              string
	dx, dy          float64
	scroll, claimed bool
}

func (w *timelineRow) installReplySwipe() {
	for _, action := range w.menu.actions {
		if action.ID == "reply" {
			w.swipe = &replySwipe{w: w, action: action}
			w.swipe.attach()
			return
		}
	}
}

func (s *replySwipe) attach() {
	w := s.w
	w.row.ConnectUnmap(s.reset)
	drag := gtk.NewGestureDrag()
	drag.SetButton(gdk.BUTTON_PRIMARY)
	drag.SetPropagationPhase(gtk.PhaseCapture)
	drag.ConnectDragBegin(func(x, y float64) {
		s.reset()
		if eventFromPopover(drag, w.row) || onButton(w.row, nil, x, y) {
			return
		}
		// A mouse drag starting on glyphs selects text. Touch selection
		// uses long press, so a horizontal swipe can start on text too.
		device := drag.CurrentEventDevice()
		if (device == nil || gdk.BaseDevice(device).Source() != gdk.SourceTouchscreen) && w.onText(x, y) {
			return
		}
		s.begin(x, y)
	})
	drag.ConnectDragUpdate(func(dx, dy float64) {
		if s.scroll || s.id == "" {
			return
		}
		was := s.claimed
		if s.move(dx, dy) && !was && !drag.SetState(gtk.EventSequenceClaimed) {
			s.reset()
		}
	})
	drag.ConnectCancel(func(*gdk.EventSequence) { s.reset() })
	drag.ConnectDragEnd(func(dx, dy float64) {
		if s.scroll {
			return
		}
		if s.claimed {
			s.move(dx, dy)
		}
		s.finish()
	})
	w.row.AddController(drag)

	// Two-finger touchpad scrolling supplies deltas, not drag coordinates.
	// Wheel ticks and vertical motion pass through to the timeline.
	scroll := gtk.NewEventControllerScroll(gtk.EventControllerScrollBothAxes)
	scroll.SetPropagationPhase(gtk.PhaseCapture)
	scroll.ConnectScrollBegin(func() {
		if s.id == "" && !eventFromPopover(scroll, w.row) {
			s.begin(-1, -1)
			s.scroll = s.id != ""
		}
	})
	scroll.ConnectScroll(func(dx, dy float64) bool {
		if !s.scroll || scroll.Unit() != gdk.ScrollUnitSurface {
			return false
		}
		return s.move(s.dx-dx, s.dy-dy)
	})
	scroll.ConnectScrollEnd(func() {
		if s.scroll {
			s.finish()
		}
	})
	w.row.AddController(scroll)
}

func (w *timelineRow) onText(x, y float64) bool {
	if !w.text.Visible() {
		return false
	}
	tx, ty, ok := pointIn(w.row, w.text, x, y)
	if !ok || !w.text.Contains(tx, ty) {
		return false
	}
	_, inside := labelIndexAt(w.text, tx, ty)
	return inside
}

func (s *replySwipe) begin(x, y float64) {
	w := s.w
	a, ok := w.actionCtx()
	if !ok || (w.menu.popover != nil && w.menu.popover.Visible()) {
		return
	}
	if x >= 0 {
		if bx, by, ok := pointIn(w.row, w.bubble, x, y); ok {
			if child := w.albumItemAt(bx, by); child != nil {
				a.Msg = *child
			}
		}
	}
	if actionVisible(s.action, w.menu.withAnchor(a)) {
		s.id = a.Msg.ID
	}
}

func (s *replySwipe) move(dx, dy float64) bool {
	if s.id == "" {
		return false
	}
	s.dx, s.dy = dx, dy
	dist := math.Abs(dx)
	if !s.claimed && max(dist, math.Abs(dy)) < dragReleasePx {
		return false
	}
	if dist < 1.5*math.Abs(dy) {
		s.reset()
		return false
	}
	s.claimed = true
	if s.arrow == nil {
		s.arrow = newIcon(iconQuoteReply, 20, "reply-swipe")
		s.w.row.Append(s.arrow)
	}
	s.arrow.SetVisible(true)
	s.arrow.SetOpacity(min(1, dist/replyDistance))
	setClass(&s.arrow.Widget, "ready", dist >= replyDistance)
	setRowSwipe(s.w.row, int(math.Copysign(min(dist, replyDistance+16), dx)))
	return true
}

func (s *replySwipe) finish() {
	defer s.reset()
	if !s.claimed || math.Abs(s.dx) < replyDistance {
		return
	}
	w := s.w
	a, ok := w.actionCtx()
	if !ok || (w.menu.popover != nil && w.menu.popover.Visible()) {
		return
	}
	// Resolve again on release. The album, permissions or message may
	// have changed while the gesture was in progress.
	if a.Msg.ID != s.id && w.parts.last != nil {
		for _, child := range w.parts.last.Album {
			if child.ID == s.id {
				a.Msg = child
				a.Selection = ""
				break
			}
		}
	}
	a = w.menu.withAnchor(a)
	if a.Msg.ID == s.id && actionVisible(s.action, a) {
		activateAction(s.action, a)
	}
}

func (s *replySwipe) reset() {
	if s == nil {
		return
	}
	if s.claimed {
		setRowSwipe(s.w.row, 0)
		s.arrow.SetVisible(false)
	}
	s.id, s.dx, s.dy, s.claimed, s.scroll = "", 0, 0, false, false
}
