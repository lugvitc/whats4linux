package gtkui

import (
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The user's own scrolling of the timeline, and what must give way to it.
//
// Two things used to work against the user's hand:
//
//   - Following the bottom. Within atBottomPx of the end the view counts
//     as following, so anything changing the layout there (the typing
//     indicator sliding in, a row growing, a message arriving) put it back
//     at the end, also while the user was scrolling up through those very
//     pixels: each scroll event was undone on the next frame.
//
//   - GtkScrolledWindow's kinetic deceleration (after a touchpad swipe).
//     While it runs, the scrolled window writes the position of its own
//     model to the adjustment every frame and ignores what anyone else
//     wrote (gtkscrolledwindow.c: adjustment_value_changed returns early
//     while decelerating). When a page of older history is prepended,
//     GtkListView keeps the reader's place by raising the value by the
//     page's height; the next deceleration frame put the old value back.
//     The view landed on the top of the new page, which is within
//     loadOlderPx of the top again, so the next page loaded, and so on to
//     the start of the chat.

const (
	// coastGap: a move this long after the last scroll event was not made
	// by that event: the scrolled window is decelerating.
	coastGap = 20 * time.Millisecond
	// coastWindow: such moves no older than this give the deceleration's
	// velocity, when they span at least coastSpan (the list rounds the
	// value at each layout: a second, tiny move a millisecond after the
	// frame's own says nothing about the speed).
	coastWindow = 60 * time.Millisecond
	coastSpan   = 5 * time.Millisecond
	// carryFriction is GTK's DECELERATION_FRICTION: the velocity falls as
	// e^(-carryFriction·t), as the scrolled window's own deceleration.
	carryFriction = 4.0
	// carryMin: below this speed (px/s) a carried fling has ended.
	carryMin = 10.0
	// olderSettleCooldown: keep olderSettling active briefly after upper
	// first changes so GtkListView finishes measuring newly prepended rows
	// before another loadOlder fires.
	olderSettleCooldown = 180 * time.Millisecond
)

// userScroll is the state of the user's scrolling.
type userScroll struct {
	fingers  bool      // two fingers are on the touchpad (scroll-begin to scroll-end)
	dragging bool      // a touch or scrollbar drag is in progress
	inputAt  time.Time // the last scroll event or scrolling key

	// leaving: the user scrolls up, away from the bottom. Until the view
	// has been still for leaveIdle it does not follow the bottom, not even
	// within atBottomPx of it.
	leaving bool
	leftAt  time.Time // the last move of that scroll

	moves [8]scrollMove // the last moves of the adjustment, oldest first

	carryTick uint    // continues a fling the view had to take from GTK
	carryVel  float64 // its velocity, px/s (negative = up)
	carryRem  float64 // distance not applied yet (the list keeps whole pixels)

	// The fling that reached the paging threshold: when it runs into the
	// top of the loaded history before the page arrives, it goes on from
	// there once the page is in (edgeFling).
	loadVel float64
	loadAt  time.Time

	// settling: a page of older history was added above and the list has
	// not finished laying it out yet.
	settling      bool
	settlingUpper float64
	settlingUntil time.Time
}

// scrollMove is one change of the adjustment's value.
type scrollMove struct {
	at       time.Time
	value    float64
	coasting bool // not made by an input event or by the view itself
}

func (v *ChatView) fingersDown() {
	v.userScroll.fingers = true
	v.stopCarry()
}

func (v *ChatView) fingersUp() { v.userScroll.fingers = false }

// userScrollBy is a scroll event or scrolling key of the user (dy < 0 =
// up): it ends a carried fling, starts or ends leaving the bottom, and
// releases held paging (userScrolled).
func (v *ChatView) userScrollBy(dy float64) {
	u := &v.userScroll
	u.inputAt = time.Now()
	v.stopCarry()
	switch {
	case dy < 0:
		u.leaving, u.leftAt = true, u.inputAt
		v.stick = false
		if v.pinning > 0 {
			v.stopPin()
		}
	case dy > 0:
		u.leaving = false
	}
	v.userScrolled()
}

// isLeaving reports whether the user is scrolling up, away from the
// bottom. When that scroll has been still for leaveIdle it is over, and
// the view follows again if it came to rest near the end.
func (v *ChatView) isLeaving() bool {
	u := &v.userScroll
	if u.leaving && time.Since(u.leftAt) > leaveIdle {
		u.leaving = false
		v.stick = !v.detached && v.followAt(v.seen)
	}
	return u.leaving
}

// stillLeaving is keepBottom while the user scrolls up: the view is theirs
// (nothing puts it back at the end), and each move keeps the scroll alive,
// so the deceleration after a swipe counts as part of it.
func (v *ChatView) stillLeaving(prev, g viewGeom) {
	if g.value != prev.value {
		v.userScroll.leftAt = time.Now()
	}
	v.stick = false
}

// follows reports whether the view follows the bottom at g: it sticks to
// the end or is near enough, and the user is not scrolling away from it.
func (v *ChatView) follows(g viewGeom) bool {
	return !v.isLeaving() && (v.stick || v.followAt(g))
}

// noteMotion records a move of the adjustment (scrolled). A move with no
// scroll event behind it, while no pin, jump or carry runs, is the
// scrolled window decelerating.
func (v *ChatView) noteMotion() {
	u := &v.userScroll
	val := v.adj.Value()
	n := len(u.moves)
	if val == u.moves[n-1].value {
		return
	}
	now := time.Now()
	coasting := !u.fingers && !u.dragging && now.Sub(u.inputAt) > coastGap &&
		u.carryTick == 0 && v.pinning == 0 && v.revealTick == 0
	copy(u.moves[:], u.moves[1:])
	u.moves[n-1] = scrollMove{at: now, value: val, coasting: coasting}
}

// momentum is the velocity (px/s, negative = up) of the scrolled window's
// deceleration, or 0 when it does not decelerate.
func (v *ChatView) momentum() float64 {
	return coastVelocity(v.userScroll.moves[:], time.Now())
}

// coastVelocity is the velocity the latest run of coasting moves in m
// (oldest first) shows at now: from the oldest of them within coastWindow
// to the newest. It is 0 when the newest move is not coasting or is stale,
// or when the run spans less than coastSpan.
func coastVelocity(m []scrollMove, now time.Time) float64 {
	last := len(m) - 1
	if last < 1 || !m[last].coasting || now.Sub(m[last].at) > coastWindow {
		return 0
	}
	first := last
	for first > 0 && m[first-1].coasting && !m[first-1].at.IsZero() && now.Sub(m[first-1].at) <= coastWindow {
		first--
	}
	dt := m[last].at.Sub(m[first].at)
	if dt < coastSpan {
		return 0
	}
	return (m[last].value - m[first].value) / dt.Seconds()
}

// holdPlace runs before a page of older history is added above the view.
// The list keeps the reader's place by moving the adjustment down by the
// page's height at its next layout. Paging waits for that layout
// (olderSettling), and a deceleration of the scrolled window, which would
// write its own position over it, is ended: its fling goes on as a carry.
func (v *ChatView) holdPlace() {
	u := &v.userScroll
	u.settling, u.settlingUpper, u.settlingUntil = true, v.adj.Upper(), time.Time{}
	if u.fingers || u.carryTick != 0 {
		return // GTK follows the fingers from wherever the value is; a carry adds to it
	}
	vel := v.momentum()
	if vel == 0 {
		vel = v.edgeFling()
	}
	u.moves = [len(u.moves)]scrollMove{} // the re-anchoring to come is not a fling
	v.stopMomentum()
	// Only a fling up meets a page added above.
	if vel <= -carryMin && animationsEnabled() {
		v.carry(vel)
	}
}

// flingStarted records the fling (if any) under way as a page of older
// history is requested.
func (v *ChatView) flingStarted() {
	u := &v.userScroll
	u.loadVel, u.loadAt = u.carryVel, time.Now()
	if u.carryTick == 0 {
		u.loadVel = v.momentum()
	}
}

// edgeFling is what is left of the fling that requested the page being
// added, when the top of the loaded history stopped it meanwhile (the
// value sits at 0 and the user did nothing since): the velocity it would
// have now, had there been rows to scroll through.
func (v *ChatView) edgeFling() float64 {
	u := &v.userScroll
	vel, at := u.loadVel, u.loadAt
	u.loadVel = 0
	if vel >= 0 || u.fingers || u.dragging || u.inputAt.After(at) || v.adj.Value() > 1 {
		return 0
	}
	_, left := carryStep(vel, time.Since(at).Seconds())
	return left
}

// olderSettling reports whether a prepended page is still settling: wait for
// upper to change AND for a short cooldown so GtkListView finishes measuring
// newly prepended rows before paging fires again.
func (v *ChatView) olderSettling() bool {
	u := &v.userScroll
	if !u.settling {
		return false
	}
	if u.settlingUntil.IsZero() && v.adj.Upper() != u.settlingUpper {
		u.settlingUntil = time.Now().Add(olderSettleCooldown)
	}
	if !u.settlingUntil.IsZero() && time.Now().After(u.settlingUntil) {
		u.settling = false
		u.settlingUntil = time.Time{}
		return false
	}
	return true
}

// carry continues a fling of vel px/s with GTK's own friction, adding each
// frame's distance to wherever the adjustment is: unlike the scrolled
// window's deceleration it keeps what the list (re-anchoring) wrote. Any
// scroll of the user, a jump or a pin ends it.
func (v *ChatView) carry(vel float64) {
	v.stopCarry()
	u := &v.userScroll
	u.carryVel = vel
	var last int64
	u.carryTick = v.list.AddTickCallback(func(_ gtk.Widgetter, fc gdk.FrameClocker) bool {
		now := gdk.BaseFrameClock(fc).FrameTime()
		if last == 0 {
			last = now
			return true
		}
		dt := min(float64(now-last)/1e6, 0.1) // frame times are µs; a stalled frame does not leap
		last = now
		dist, left := carryStep(u.carryVel, dt)
		u.carryVel = left
		// Whole pixels only: the list rounds the value at its next
		// layout, which would drop a slow fling's fractions for good.
		u.carryRem += dist
		step := math.Trunc(u.carryRem)
		u.carryRem -= step
		g := v.geom()
		target := max(0, min(g.value+step, g.upper-g.page))
		if target != g.value {
			v.adj.SetValue(target)
		}
		if math.Abs(left) < carryMin || target <= 0 || target >= g.upper-g.page {
			u.carryTick = 0
			return false
		}
		return true
	})
}

// carryStep is the distance a fling of vel px/s covers in dt seconds and
// the velocity it has left: v(t) = vel·e^(-carryFriction·t).
func carryStep(vel, dt float64) (dist, left float64) {
	decay := math.Exp(-carryFriction * dt)
	return vel / carryFriction * (1 - decay), vel * decay
}

// stopCarry ends a carried fling.
func (v *ChatView) stopCarry() {
	u := &v.userScroll
	if u.carryTick != 0 {
		v.list.RemoveTickCallback(u.carryTick)
		u.carryTick = 0
	}
	u.carryVel, u.carryRem = 0, 0
}

// resetUserScroll forgets the user's scrolling (another timeline is shown).
func (v *ChatView) resetUserScroll() {
	v.stopCarry()
	fingers := v.userScroll.fingers
	v.userScroll = userScroll{fingers: fingers}
}
