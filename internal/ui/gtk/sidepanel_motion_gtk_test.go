// GTK display tests of the side panel's motion (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// panelMotionProbe records, frame by frame while the side panel slides,
// the chat's width and how long the frame took from update to paint.
type panelMotionProbe struct {
	widths  []int
	frames  []time.Duration
	start   time.Time
	stop    func()
	stopped bool
}

func probePanelMotion(u *ui) *panelMotionProbe {
	pr := &panelMotionProbe{}
	fc := gdk.BaseFrameClock(u.window.FrameClock())
	h1 := fc.ConnectUpdate(func() { pr.start = time.Now() })
	h2 := fc.ConnectAfterPaint(func() {
		if !pr.start.IsZero() {
			pr.frames = append(pr.frames, time.Since(pr.start))
		}
		w := u.chatView.scroll.Width()
		if !u.chatView.scroll.Mapped() {
			w = 0
		}
		if n := len(pr.widths); n == 0 || pr.widths[n-1] != w {
			pr.widths = append(pr.widths, w)
		}
	})
	tick := u.window.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool { return true })
	pr.stop = func() {
		if pr.stopped {
			return
		}
		pr.stopped = true
		fc.HandlerDisconnect(h1)
		fc.HandlerDisconnect(h2)
		u.window.RemoveTickCallback(tick)
	}
	return pr
}

func (pr *panelMotionProbe) report(t *testing.T, what string) {
	t.Helper()
	var sum, peak time.Duration
	for _, d := range pr.frames {
		sum += d
		peak = max(peak, d)
	}
	avg := time.Duration(0)
	if len(pr.frames) > 0 {
		avg = sum / time.Duration(len(pr.frames))
	}
	t.Logf("%s: %d frames, avg %v, peak %v; chat widths %v", what, len(pr.frames), avg, peak, pr.widths)
}

// TestSidePanelSlidesOverChat: the panel slides over the chat and the
// chat's width changes once, when the panel has fully opened, and once
// when it starts to close (it used to change on every frame of the slide,
// re-wrapping every visible message).
func TestSidePanelSlidesOverChat(t *testing.T) {
	setupChatInfo(t)
	// A fixed window wide enough for the panel beside the chat (a tiling
	// WM may otherwise resize it mid-test).
	t.Setenv("W4L_TEST_WINDOW", "1400x800")
	var pr *panelMotionProbe
	var full int
	runUISteps(t, newM5(t), Options{Width: 1300, Height: 750}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		patient(uiStep{"chat laid out", func(u *ui) bool { return u.chatView.scroll.Width() > 0 }}, 3),
		uiStep{"open", func(u *ui) bool {
			full = u.chatView.scroll.Width()
			pr = probePanelMotion(u)
			u.c.Host().OpenSidePanel(SidePanel{ID: "probe", Title: "Probe", Body: gtk.NewLabel("panel")})
			if u.panel.revealer.TransitionDuration() != motionPage {
				failf("open duration %d", u.panel.revealer.TransitionDuration())
			}
			return true
		}},
		patient(uiStep{"opened", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }}, 3),
		uiStep{"one width change on open", func(u *ui) bool {
			pr.stop()
			pr.report(t, "open")
			if len(pr.widths) > 2 || pr.widths[0] != full {
				failf("chat widths during the open: %v (full %d)", pr.widths, full)
			}
			// Beside the chat it makes room; over a narrow chat it hides it.
			if u.panel.overlaid() {
				if u.content.ChildVisible() {
					failf("covered chat still shown")
				}
			} else if got := u.chatView.scroll.Width(); got >= full {
				failf("chat did not make room: %d of %d", got, full)
			}
			pr = probePanelMotion(u)
			u.c.Host().CloseSidePanel("probe")
			if u.panel.revealer.TransitionDuration() != motionExit(motionPage) {
				failf("close duration %d", u.panel.revealer.TransitionDuration())
			}
			return true
		}},
		patient(uiStep{"closed", func(u *ui) bool { return !u.panel.root.Visible() }}, 3),
		uiStep{"one width change on close", func(u *ui) bool {
			pr.stop()
			pr.report(t, "close")
			if n := len(pr.widths); n > 2 || pr.widths[n-1] != full {
				failf("chat widths during the close: %v (full %d)", pr.widths, full)
			}
			return true
		}},
	)...)
}

// TestSidePanelCloseNowMidSlide: a chat switch closes the panel at once
// even while it slides in or out (OnClose once, panel hidden, the chat
// back at full width), and a panel opened meanwhile is unaffected.
func TestSidePanelCloseNowMidSlide(t *testing.T) {
	setupChatInfo(t)
	t.Setenv("W4L_TEST_WINDOW", "1400x800")
	closes := map[string]int{}
	panel := func(id string) SidePanel {
		return SidePanel{ID: id, Title: id, Body: gtk.NewLabel(id), OnClose: func() { closes[id]++ }}
	}
	full := 0
	fullAgain := func(u *ui) bool {
		return !u.panel.root.Visible() && u.content.ChildVisible() && u.chatView.scroll.Width() == full
	}
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		patient(uiStep{"chat laid out", func(u *ui) bool { return u.chatView.scroll.Width() > 0 }}, 3),
		uiStep{"closeNow while opening", func(u *ui) bool {
			full = u.chatView.scroll.Width()
			u.c.Host().OpenSidePanel(panel("a"))
			if u.panel.revealer.ChildRevealed() {
				failf("opened without a slide")
			}
			u.panel.closeNow()
			if closes["a"] != 1 || u.panel.id() != "" || u.panel.root.Visible() || u.panel.revealer.RevealChild() {
				failf("closeNow mid-open: %v", closes)
			}
			return true
		}},
		patient(uiStep{"chat full width", fullAgain}, 3),
		uiStep{"open b", func(u *ui) bool { u.c.Host().OpenSidePanel(panel("b")); return true }},
		patient(uiStep{"b opened", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }}, 3),
		uiStep{"closeNow while closing", func(u *ui) bool {
			u.c.Host().CloseSidePanel("b")
			if closes["b"] != 0 || !u.panel.root.Visible() {
				failf("close finished before the slide: %v", closes)
			}
			u.panel.closeNow()
			if closes["b"] != 1 || u.panel.root.Visible() {
				failf("closeNow mid-close: %v", closes)
			}
			return true
		}},
		patient(uiStep{"chat full width again", fullAgain}, 3),
		uiStep{"no late close", func(u *ui) bool {
			u.c.Host().OpenSidePanel(panel("c"))
			return true
		}},
		patient(uiStep{"c opened", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }}, 3),
		uiStep{"counts", func(u *ui) bool {
			if closes["a"] != 1 || closes["b"] != 1 || closes["c"] != 0 || u.panel.id() != "c" {
				failf("closes %v, open %q", closes, u.panel.id())
			}
			return true
		}},
	)...)
}

// TestSidePanelUnmappedReplace: replacing or closing a panel that is not
// on screen (window hidden to the tray) finishes at once and runs each
// OnClose once (hiding the unmapped revealer re-entered finishClose and
// crashed on the cleared panel).
func TestSidePanelUnmappedReplace(t *testing.T) {
	testUI(t)
	closes := map[string]int{}
	panel := func(id string) SidePanel {
		return SidePanel{ID: id, Title: id, Body: gtk.NewLabel(id), OnClose: func() { closes[id]++ }}
	}
	p := newSidePanelHost()
	p.open(panel("a"))
	p.open(panel("b"))
	if closes["a"] != 1 || p.id() != "b" {
		t.Fatalf("replace: %v open %q", closes, p.id())
	}
	p.close("")
	if closes["b"] != 1 || p.id() != "" || p.root.Visible() {
		t.Fatalf("close: %v", closes)
	}
	p.open(panel("c"))
	p.closeNow()
	p.closeNow()
	if closes["c"] != 1 || p.closing != nil {
		t.Fatalf("closeNow: %v", closes)
	}
}
