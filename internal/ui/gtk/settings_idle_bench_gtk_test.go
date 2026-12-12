// Idle cost harness for the M6 checkpoint (plan T9 step 2). It runs the
// real UI on the fake "m6" scenario, drives it to a state (the chat page
// with the poll group open, the settings page, an active call), lets it
// settle for 11 s (past the caret blink timeout) and then measures the process CPU time over 5 s of
// idling, without any timer of its own running meanwhile, plus the
// resident memory. Skipped unless W4L_IDLE_BENCH is set:
//
//	W4L_IDLE_BENCH=1 GSK_RENDERER=cairo go test ./internal/ui/gtk/ -run TestSettingsIdleBench -v

//go:build !race

package gtkui

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// setIdleSettle is how long a state settles before the measurement:
// past GTK's 10 s cursor-blink timeout, so a focused entry's caret has
// stopped blinking as it does when the user walks away.
const setIdleSettle = 11

// setIdleRSS is the process's resident memory ("VmRSS" in /proc).
func setIdleRSS() string {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return "?"
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "VmRSS:"); ok {
			return strings.TrimSpace(v)
		}
	}
	return "?"
}

func TestSettingsIdleBench(t *testing.T) {
	if os.Getenv("W4L_IDLE_BENCH") == "" {
		t.Skip("W4L_IDLE_BENCH not set")
	}
	if _, ok := os.LookupEnv(benchRendererEnv); !ok {
		t.Setenv(benchRendererEnv, "cairo")
	}
	testUI(t)
	for _, state := range []string{"chat", "settings", "call-active"} {
		t.Run(state, func(t *testing.T) { setIdleBench(t, state) })
	}
}

func setIdleBench(t *testing.T, state string) {
	scenario := "m6"
	if state == "call-active" {
		scenario = "m6-call" // the action answers the ringing call
	}
	fb, err := fake.New(fake.Options{Scenario: scenario, Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()
	app := gtk.NewApplication(AppID+".idlebench", gio.ApplicationNonUnique)
	exit := 0
	var cpu time.Duration
	var frames int64
	var rss, failure string
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: "light", Page: PageMain, Width: 1280, Height: 800,
			SelectChat: fake.M6GroupID}, &exit)
		if err != nil {
			failure = err.Error()
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		measure := func() {
			coreglib.TimeoutSecondsAdd(setIdleSettle, func() bool {
				cpu0 := cpuTime()
				clock := gdk.BaseFrameClock(u.window.FrameClock())
				f0 := clock.FrameCounter()
				coreglib.TimeoutSecondsAdd(uint(benchDuration/time.Second), func() bool {
					cpu, rss = cpuTime()-cpu0, setIdleRSS()
					frames = clock.FrameCounter() - f0
					app.Quit()
					return false
				})
				return false
			})
		}
		deadline := time.Now().Add(30 * time.Second)
		coreglib.TimeoutAdd(50, func() bool {
			if time.Now().After(deadline) {
				failure = "chat never loaded"
				app.Quit()
				return false
			}
			if !u.chatView.Loaded() {
				return true
			}
			if state == "chat" {
				measure()
				return false
			}
			fn := extensions.shots[state]
			if fn == nil {
				failure = "no screenshot action " + state
				app.Quit()
				return false
			}
			fn(u.c.host(), func(err error) {
				if err != nil {
					failure = err.Error()
					app.Quit()
					return
				}
				measure()
			})
			return false
		})
	})
	if status := app.Run(nil); status != 0 || exit != 0 {
		t.Fatalf("app exit %d/%d", status, exit)
	}
	if failure != "" {
		t.Fatal(failure)
	}
	t.Logf("%s (%s): %v CPU over %v idle, %d frames, RSS %s", state, os.Getenv(benchRendererEnv), cpu.Round(time.Millisecond), benchDuration, frames, rss)
}
