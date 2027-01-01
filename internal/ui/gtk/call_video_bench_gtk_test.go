//go:build !race

package gtkui

import (
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestCallVideoBench is what a video call costs the interface: 30 frames of
// 1280x720 a second for 8 s, the CPU time, the frames the interface keeps
// from being freed, and the resident memory. Skipped unless W4L_IDLE_BENCH
// is set (see settings_idle_bench_gtk_test.go):
//
//	W4L_IDLE_BENCH=1 GSK_RENDERER=cairo go test ./internal/ui/gtk/ -run TestCallVideoBench -v
func TestCallVideoBench(t *testing.T) {
	if os.Getenv("W4L_IDLE_BENCH") == "" {
		t.Skip("W4L_IDLE_BENCH not set")
	}
	b, _, _, _ := camSetup(t)
	src := callSheetFrame(1280, 720)
	var held atomic.Int64
	push := func() {
		f := model.VideoFrame{Data: append([]byte(nil), src.Data...), Width: src.Width, Height: src.Height}
		held.Add(1)
		runtime.AddCleanup(&f.Data[0], func(int) { held.Add(-1) }, 0)
		b.setFrame(f)
	}
	n, peak := 0, int64(0)
	var cpu time.Duration
	var start time.Time
	runUISteps(t, b, Options{Width: 1280, Height: 800}, steps(
		stepLoaded,
		camDo("video call", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true }))
		}),
		uiStep{"polled", func(u *ui) bool { return callTestOverlay(u).videoTick != nil }},
		camDo("start", func(u *ui) { cpu, start = cpuTime(), time.Now() }),
		uiStep{"stream", func(u *ui) bool {
			if want := int(time.Since(start) / (time.Second / 30)); n < want {
				n++
				push()
				callTestOverlay(u).pollVideo()
			}
			peak = max(peak, held.Load())
			return time.Since(start) >= 8*time.Second
		}},
		camDo("measured", func(u *ui) {
			t.Logf("%s: %d frames in 8 s, %v CPU, at most %d frames held, RSS %s", os.Getenv(benchRendererEnv), n,
				(cpuTime() - cpu).Round(time.Millisecond), peak, setIdleRSS())
		}),
	)...)
}

// TestCallWindowBench is what the call's window costs the interface with nine
// people: 640x480 pictures, 15 a second from each, for 8 s.
//
//	W4L_IDLE_BENCH=1 GSK_RENDERER=cairo go test ./internal/ui/gtk/ -run TestCallWindowBench -v
func TestCallWindowBench(t *testing.T) {
	if os.Getenv("W4L_IDLE_BENCH") == "" {
		t.Skip("W4L_IDLE_BENCH not set")
	}
	b, _ := windowTestSetup(t)
	src := callSheetFrame(640, 480)
	people := strings.Split("abcdefghi", "")
	var held atomic.Int64
	n, polls, peak := 0, 0, int64(0)
	var cpu, spent, worst time.Duration
	var start time.Time
	runUISteps(t, b, Options{Width: 1000, Height: 800}, steps(
		stepLoaded,
		camDo("nine cameras", func(u *ui) { b.emit(windowTestCall(people...)) }),
		windowTestOpen(),
		camDo("size", func(u *ui) { callWindowPin(windowTestOf(u), 1280, 800) }), callWindowShown(5),
		camDo("start", func(u *ui) { cpu, start = cpuTime(), time.Now() }),
		uiStep{"stream", func(u *ui) bool {
			if want := int(time.Since(start) / (time.Second / 15)); n < want {
				n++
				for _, id := range people {
					f := model.VideoFrame{Data: append([]byte(nil), src.Data...), Width: src.Width, Height: src.Height}
					held.Add(1)
					runtime.AddCleanup(&f.Data[0], func(int) { held.Add(-1) }, 0)
					b.show(id, f)
				}
				before := time.Now()
				windowTestOf(u).poll()
				d := time.Since(before)
				spent, worst, polls = spent+d, max(worst, d), polls+1
			}
			peak = max(peak, held.Load())
			return time.Since(start) >= 8*time.Second
		}},
		camDo("measured", func(u *ui) {
			t.Logf("%s: 9 x %d frames in 8 s, %v CPU, %v a poll (at most %v), at most %d frames held, RSS %s", os.Getenv(benchRendererEnv), n,
				(cpuTime() - cpu).Round(time.Millisecond), (spent / time.Duration(max(polls, 1))).Round(time.Microsecond), worst.Round(time.Microsecond), peak, setIdleRSS())
		}),
	)...)
}
