package gtkui

import (
	"maps"
	"math"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

type messageDrag struct {
	start, last string
	base        map[string]bool
	add         bool
	y, speed    float64
	timer       glib.SourceHandle
}

func setSelected(m map[string]bool, id string, on bool) {
	if on {
		m[id] = true
	} else {
		delete(m, id)
	}
}

// Recompute from the selection at pointer-down. Reversing direction restores
// pre-existing checks on rows the pointer has left.
func messageRange(rows []view.Row, base map[string]bool, start, end string, add bool) map[string]bool {
	a, b := -1, -1
	for i, r := range rows {
		selectionIDs(r, func(id string) {
			if id == start {
				a = i
			}
			if id == end {
				b = i
			}
		})
		if a >= 0 && b >= 0 {
			break
		}
	}
	if b < 0 {
		return nil
	}
	if a < 0 {
		a = b
	}
	out := maps.Clone(base)
	if out == nil {
		out = map[string]bool{}
	}
	for _, r := range rows[min(a, b) : max(a, b)+1] {
		selectionIDs(r, func(id string) { setSelected(out, id, add) })
	}
	return out
}

func (v *ChatView) messageAt(x, y float64) *timelineRow {
	for picked := v.scroll.Pick(x, y, gtk.PickDefault); picked != nil; picked = gtk.BaseWidget(picked).Parent() {
		widget := gtk.BaseWidget(picked)
		if widget.HasCSSClass("timeline-row") {
			for _, w := range v.bound {
				if w.root.Object.Native() == widget.Object.Native() && w.msg != nil && selectableMessage(*w.msg) && uploadOf(v.c.host(), w.msg.ID) == nil {
					return w
				}
			}
			return nil
		}
		if widget.Object.Native() == v.scroll.Object.Native() {
			break
		}
	}
	return nil
}

func (v *ChatView) beginSelectionDrag(x, y float64) {
	v.beginSelectionDragAt(x, y, v.timelineDrag.CurrentEventState())
}

func (v *ChatView) beginSelectionDragAt(x, y float64, mod gdk.ModifierType) {
	v.endSelectionDrag()
	g := v.timelineDrag
	if !selectableChat(v.ctl.chat) || eventFromPopover(g, v.scroll) {
		return
	}
	w := v.messageAt(x, y)
	if w == nil {
		return
	}
	shortcut := mod&(gdk.ShiftMask|gdk.ControlMask|gdk.MetaMask) != 0
	if d := g.CurrentEventDevice(); d != nil && gdk.BaseDevice(d).Source() == gdk.SourceTouchscreen {
		// Touch uses the checkbuttons directly and keeps kinetic scrolling.
		return
	}
	if v.selection == nil && !shortcut {
		// Only a vertical mouse drag in empty row space may start a range.
		// Keep normal text selection, links, media, touch scrolling and swipe.
		bx, by, ok := pointIn(v.scroll, w.bubble, x, y)
		if !ok || w.bubble.Contains(bx, by) || onButton(v.scroll, nil, x, y) {
			return
		}
	}
	d := &messageDrag{start: w.msg.ID, y: y}
	v.selectionDrag = d
	if v.selection != nil || shortcut {
		if g.CurrentEvent() != nil && !g.SetState(gtk.EventSequenceClaimed) {
			v.endSelectionDrag()
			return
		}
		v.startRange(d, w.key, mod&gdk.ShiftMask != 0)
	}
}

func (v *ChatView) startRange(d *messageDrag, key string, shift bool) {
	v.selectMessages(true)
	s := v.selection
	if s == nil {
		return
	}
	d.base = maps.Clone(s.selected)
	_, checked := rowSelection(v.byKey[key], d.base)
	d.add = !checked
	id := d.start
	if shift && s.anchor != "" {
		d.start = s.anchor
	} else {
		s.anchor = id
	}
	v.extendRange(d, id)
}

func (v *ChatView) extendRange(d *messageDrag, id string) {
	if d.last == id || v.selection == nil {
		return
	}
	if next := messageRange(v.rows, d.base, d.start, id, d.add); next != nil {
		d.last = id
		v.selection.selected = next
		v.selectionChanged()
	}
}

func (v *ChatView) updateSelectionDrag(dx, dy float64) bool {
	d := v.selectionDrag
	if d == nil {
		return false
	}
	if d.base == nil {
		if math.Abs(dx) > 8 && math.Abs(dx) > math.Abs(dy) {
			v.endSelectionDrag()
			return false
		}
		if math.Abs(dy) < 8 {
			return false
		}
		if !v.timelineDrag.SetState(gtk.EventSequenceClaimed) {
			v.endSelectionDrag()
			return false
		}
		v.startRange(d, "", false)
	}
	d.speed = 0
	if math.Abs(dy) < 4 && d.last == d.start {
		return true
	}
	y := d.y + dy
	h := float64(v.scroll.Height())
	if h < 1 {
		return true
	}
	if y < 30 {
		d.speed = -min(24, (30-y)*0.5)
	} else if y > h-30 {
		d.speed = min(24, (y-h+30)*0.5)
	}
	v.dragToY(d, y)
	if d.speed != 0 && d.timer == 0 {
		d.timer = glib.TimeoutAdd(24, func() bool {
			if v.selectionDrag != d || d.speed == 0 || v.selection == nil {
				d.timer = 0
				return false
			}
			v.stopCarry()
			v.userScrolled()
			v.adj.SetValue(v.adj.Value() + d.speed)
			y := float64(2)
			if d.speed > 0 {
				y = float64(v.scroll.Height() - 2)
			}
			v.dragToY(d, y)
			return true
		})
	}
	return true
}

func (v *ChatView) dragToY(d *messageDrag, y float64) {
	y = max(1, min(y, float64(v.scroll.Height()-2)))
	if w := v.messageAt(32, y); w != nil {
		v.extendRange(d, w.msg.ID)
	}
}

func (v *ChatView) endSelectionDrag() {
	if d := v.selectionDrag; d != nil && d.timer != 0 {
		glib.SourceRemove(d.timer)
	}
	v.selectionDrag = nil
}
