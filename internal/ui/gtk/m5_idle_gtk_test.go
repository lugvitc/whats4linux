// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"syscall"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// threadCPU is the calling thread's CPU time (the GTK main thread when
// called from a step).
func threadCPU() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(1 /* RUSAGE_THREAD */, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// stepSettle waits d without doing anything.
func stepSettle(name string, d time.Duration) uiStep {
	var end time.Time
	return uiStep{"settle " + name, func(*ui) bool {
		if end.IsZero() {
			end = time.Now().Add(d)
		}
		return time.Now().After(end)
	}}
}

// idleProbe follows what the window does while a test measures idle CPU:
// its frames (the frame clock's after-paint) and the compositor's
// configures (the toplevel's state or size changing).
//
// Two kinds of work in an "idle" window are not the app's (2026-12-13):
//   - GTK's overlay scrollbar indicator fades in when an adjustment
//     changes (the step before resized the chat) and, ~2 s later, fades
//     out: ~1 s of frames at the monitor's rate each time (~150 frames,
//     70 ms of main-thread CPU here, 3-4x that on a loaded machine). A
//     fixed settle shorter than that measured the fade.
//   - A tiling compositor (Hyprland) reconfigures the test window while
//     other windows open or close on the workspace (other test
//     processes): its toplevel state (focus, tiling) toggles a few times a
//     second, each followed by relayouts and repaints, 100+ in 3 s and
//     100-500 ms of CPU. The app's own relayouts never change that state.
//
// Both are transient; a real busy loop is not, so measuring again after
// either still fails it.
type idleProbe struct {
	clock     *gdk.FrameClock
	surf      *gdk.Surface
	handles   [5]coreglib.SignalHandle
	lastFrame time.Time
	frames    int // paints
	layouts   int // layout phases
	configs   int // toplevel state and size changes
}

func (p *idleProbe) attach(u *ui) {
	if p.clock != nil {
		return
	}
	p.lastFrame = time.Now()
	p.clock = gdk.BaseFrameClock(u.window.FrameClock())
	p.handles[0] = p.clock.ConnectAfterPaint(func() { p.lastFrame = time.Now(); p.frames++ })
	p.handles[4] = p.clock.ConnectLayout(func() { p.layouts++ })
	p.surf = gdk.BaseSurface(u.window.Surface())
	p.handles[1] = p.surf.NotifyProperty("width", func() { p.configs++ })
	p.handles[2] = p.surf.NotifyProperty("height", func() { p.configs++ })
	// GdkToplevel's state (the Go wrapper of the Wayland toplevel is a
	// plain *gdk.Surface: notify by name).
	p.handles[3] = p.surf.NotifyProperty("state", func() { p.configs++ })
}

func (p *idleProbe) detach() {
	if p.clock == nil {
		return
	}
	p.clock.HandlerDisconnect(p.handles[0])
	p.surf.HandlerDisconnect(p.handles[1])
	p.surf.HandlerDisconnect(p.handles[2])
	p.surf.HandlerDisconnect(p.handles[3])
	p.clock.HandlerDisconnect(p.handles[4])
	p.clock, p.surf = nil, nil
}

// stepDetachProbe disconnects p (before the window goes).
func stepDetachProbe(p *idleProbe) uiStep {
	return uiStep{"detach idle probe", func(*ui) bool { p.detach(); return true }}
}

// indicatorShown reports whether an overlay scrollbar indicator under w
// is shown (mapped and not faded out): its fade-out is still to come.
func indicatorShown(w *gtk.Widget) bool {
	if w == nil || !w.Mapped() {
		return false
	}
	if _, ok := w.Cast().(*gtk.Scrollbar); ok && w.HasCSSClass("overlay-indicator") && w.Opacity() > 0 {
		return true
	}
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if indicatorShown(gtk.BaseWidget(c)) {
			return true
		}
	}
	return false
}

const (
	quietFor = 300 * time.Millisecond // no frame for this long = quiet
	quietMax = 5 * time.Second        // then measure anyway (a busy UI must fail)
)

// quiet reports whether the window is quiet (no overlay indicator to
// fade, no frame for quietFor) or waited quietMax since since.
func (p *idleProbe) quiet(u *ui, since time.Time) bool {
	if time.Since(since) >= quietMax {
		return true
	}
	return time.Since(p.lastFrame) >= quietFor && !indicatorShown(&u.window.Widget)
}

// idleMaxFPS bounds the frames an idle window may draw when the
// compositor left it alone: a text cursor's blink draws a few a second; a
// tick callback, a looping relayout or an animation left running draws
// every frame (60-144 a second). Such a loop can stay under the CPU
// limit (~50 ms/s here), so frames are checked on their own.
const idleMaxFPS = 10

// idleAttempts is how many windows a measurement may take: a window over
// the limit is measured again only when the compositor configured the
// window during it (see idleProbe); otherwise, and on the last attempt,
// it fails (the message then names the configures: other display tests
// kept the compositor busy the whole time).
const idleAttempts = 5

// stepIdleCPU waits until the window is quiet, then measures main-thread
// CPU over window (the step runner's 20 ms poll included) and fails when
// it exceeds the baseline *base (measured the same way before; nil = 0)
// by more than limit: earlier display tests of the same process may leave
// their own windows' work running, which is not this test's. It also
// fails when the window drew more than idleMaxFPS frames a second without
// a compositor configure. Each attempt is its own step (the runner gives
// a step 10 s).
func stepIdleCPU(p *idleProbe, name string, window, limit time.Duration, base, got *time.Duration) []uiStep {
	done := false
	var out []uiStep
	for attempt := 1; attempt <= idleAttempts; attempt++ {
		var waitStart, start time.Time
		var cpu0 time.Duration
		var frames0, layouts0, configs0 int
		out = append(out, uiStep{fmt.Sprintf("idle %s (%d)", name, attempt), func(u *ui) bool {
			if done {
				return true
			}
			p.attach(u)
			if waitStart.IsZero() {
				waitStart = time.Now()
			}
			if start.IsZero() {
				if !p.quiet(u, waitStart) {
					return false
				}
				start, cpu0 = time.Now(), threadCPU()
				frames0, layouts0, configs0 = p.frames, p.layouts, p.configs
				return false
			}
			if time.Since(start) < window {
				return false
			}
			*got = threadCPU() - cpu0
			b := time.Duration(0)
			if base != nil {
				b = *base
			}
			configs, frames := p.configs-configs0, p.frames-frames0
			seen := fmt.Sprintf("%d frames, %d layouts, %d compositor configures", frames, p.layouts-layouts0, configs)
			if configs == 0 && float64(frames) > idleMaxFPS*window.Seconds() {
				failf("idle %s drew %s over %v (at most %d frames a second when idle)", name, seen, window, idleMaxFPS)
				return true
			}
			if *got-b <= limit {
				fmt.Printf("idle CPU %s: %v over %v (%s)\n", name, *got, window, seen)
				done = true
				return true
			}
			if attempt < idleAttempts && configs > 0 {
				fmt.Printf("idle CPU %s: %v over %v (%s), measuring again\n", name, *got, window, seen)
				return true
			}
			failf("idle CPU %s: %v over %v (baseline %v, limit %v above it; %s)", name, *got, window, b, limit, seen)
			return true
		}})
	}
	return out
}

// M5 integration: the main thread idles (< 0.3 s per 5 s) with a group's
// info panel open, after closing it, and on the Status tab.
func TestM5IdleCPU(t *testing.T) {
	setupChatInfo(t)
	registerGallery()
	registerStatus()
	registerCommunities()
	registerChannels()
	fb := newM5(t)
	const window = 3 * time.Second
	const limit = 3 * 300 * time.Millisecond / 5
	const baselineLimit = window / 2
	var base, open, closed, status time.Duration
	probe := &idleProbe{}
	var blink any
	runUISteps(t, fb, Options{}, steps(
		// Closing a side panel gives the composer the focus back, and GTK
		// fades a focused entry's caret by redrawing every frame for up to
		// gtk-cursor-blink-timeout seconds. That is GTK's own animation, not
		// the app's idle work, so the measurement runs without caret blink.
		uiStep{"no caret blink", func(u *ui) bool {
			st := gtk.SettingsGetDefault()
			blink = st.ObjectProperty("gtk-cursor-blink")
			st.SetObjectProperty("gtk-cursor-blink", false)
			return true
		}},
		patient(stepLoaded, 3),
		stepSettle("loaded", 1500*time.Millisecond),
		// The baseline itself must be sane too (generous: half the window),
		// or a busy process would hide a regression in the deltas.
		stepIdleCPU(probe, "baseline", window, baselineLimit, nil, &base),
		stepInfo(fake.M5GroupID),
		stepSettle("panel", 1500*time.Millisecond),
		stepIdleCPU(probe, "info panel open", window, limit, &base, &open),
		uiStep{"close panel", func(u *ui) bool { u.c.Host().CloseSidePanel(""); return u.c.Host().SidePanelID() == "" }},
		stepSettle("closed", time.Second),
		stepIdleCPU(probe, "info panel closed", window, limit, &base, &closed),
		uiStep{"status tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab := statusTabIn(u)
			return tab != nil && tab.loaded && !tab.loading
		}},
		stepSettle("status", 1500*time.Millisecond),
		stepIdleCPU(probe, "status tab", window, limit, &base, &status),
		stepDetachProbe(probe),
		uiStep{"caret blink back", func(u *ui) bool {
			if b, ok := blink.(bool); ok {
				gtk.SettingsGetDefault().SetObjectProperty("gtk-cursor-blink", b)
			}
			return true
		}},
	)...)
	t.Logf("main-thread CPU over %v: baseline %v, info open %v, closed %v, status tab %v (limit %v above the baseline; baseline limit %v)",
		window, base, open, closed, status, limit, baselineLimit)
}
