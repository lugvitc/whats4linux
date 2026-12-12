// Scrolling cost harness for the renderer comparison in the README. It runs
// the real UI on the fake "huge" chat, scrolls the timeline up by a fixed
// step every frame for 5 s (older pages load on the way) and logs the CPU
// time of the process and the frames drawn. Skipped unless
// W4L_SCROLL_BENCH is set; GSK_RENDERER picks the renderer (cairo when
// unset, like the app):
//
//	W4L_SCROLL_BENCH=1 GSK_RENDERER=vulkan go test ./internal/ui/gtk/ -run TestScrollBench -v

//go:build !race

package gtkui

import (
	"os"
	"syscall"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

const (
	benchRendererEnv = "GSK_RENDERER"
	benchScrollStep  = 20 // px per frame
	benchDuration    = 5 * time.Second
)

func cpuTime() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

func TestScrollBench(t *testing.T) {
	if os.Getenv("W4L_SCROLL_BENCH") == "" {
		t.Skip("W4L_SCROLL_BENCH not set")
	}
	if _, ok := os.LookupEnv(benchRendererEnv); !ok {
		t.Setenv(benchRendererEnv, "cairo") // the app's default
	}
	testUI(t)
	fb, err := fake.New(fake.Options{Scenario: "huge", Seed: 1, AvatarDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer fb.Close()

	app := gtk.NewApplication(AppID+".bench", gio.ApplicationNonUnique)
	exit := 0
	var cpu time.Duration
	var frames int64
	var failure string
	app.ConnectActivate(func() {
		u, err := newUI(app, fb, Options{Theme: "light", Page: PageMain, Width: 1280, Height: 800,
			SelectChat: fake.HugeChatID}, &exit)
		if err != nil {
			failure = err.Error()
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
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
			v := u.chatView
			var start time.Time
			var cpu0 time.Duration
			var f0 int64
			v.list.AddTickCallback(func(_ gtk.Widgetter, fc gdk.FrameClocker) bool {
				clock, _ := fc.(*gdk.FrameClock)
				if start.IsZero() {
					start, cpu0 = time.Now(), cpuTime()
					if clock != nil {
						f0 = clock.FrameCounter()
					}
				}
				if time.Since(start) >= benchDuration {
					cpu = cpuTime() - cpu0
					if clock != nil {
						frames = clock.FrameCounter() - f0
					}
					app.Quit()
					return false
				}
				v.adj.SetValue(max(v.adj.Value()-benchScrollStep, 0))
				return true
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
	t.Logf("renderer %s: %v CPU over %v of scrolling, %d frames", os.Getenv(benchRendererEnv), cpu.Round(time.Millisecond), benchDuration, frames)
}
