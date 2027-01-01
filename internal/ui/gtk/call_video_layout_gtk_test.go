//go:build !race

package gtkui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// stepCallDevices opens or shuts the card's device lists and waits for it.
func stepCallDevices(open bool) []uiStep {
	return []uiStep{
		camDo("devices", func(u *ui) {
			o := callTestOverlay(u)
			o.revealer.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
			if open { // no waiting for the slide
				o.revealer.SetTransitionType(gtk.RevealerTransitionTypeNone)
			}
			o.setDevicesOpen(open)
		}),
		{"devices settled", func(u *ui) bool {
			o := callTestOverlay(u)
			return o.revealer.ChildRevealed() == open && (!open || o.devices.loaded)
		}},
	}
}

// withDevices picks the states measured with the device lists open too: a
// voice call and the fullest video cards.
func withDevices(st callSheetState) bool {
	return slices.Contains([]string{"05-connecting-video", "06-active-voice", "10-peer-upgraded", "11-both-landscape"}, st.name)
}

// TestCallCardMinimumSize: no state of a call makes the window's minimum
// size larger than a voice call always did, and one with video still fits
// a small tiled window (975×498).
func TestCallCardMinimumSize(t *testing.T) {
	// What a voice call needed before calls had video, per UI scale.
	voice := map[int]struct{ w, h int }{100: {300, 437}, 80: {300, 345}, 150: {393, 680}}
	b := newCallSheetBackend(t)
	all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID))
	var before int
	idle := func(u *ui) int { return minOf(u.sidebar.Root, gtk.OrientationVertical, 300) }
	all = append(all, sbStepScale(100)...) // m6 starts at 110 %
	all = append(all, camDo("no call yet", func(u *ui) { before = idle(u) }))
	for _, pc := range []int{100, 80, 150} {
		all = append(all, sbStepScale(pc)...)
		for i, st := range callSheetStates() {
			for _, devices := range []bool{false, true} {
				name := fmt.Sprintf("%d%%, %s, devices %v", pc, st.name, devices)
				if devices && !withDevices(st) {
					continue
				}
				all = append(all, camDo(name, func(u *ui) {
					callSheetShow(u, b, st, fmt.Sprintf("m-%d-%d", pc, i), uint64(i+1))
				}))
				if devices {
					all = append(all, stepCallDevices(true)...)
				}
				all = append(all, sbStepPainted(1), camDo("measure "+name, func(u *ui) {
					w := minOf(u.sidebar.Root, gtk.OrientationHorizontal, -1)
					h := minOf(u.sidebar.Root, gtk.OrientationVertical, w)
					limit := 498
					if !st.call.Video && st.cam == (callCamera{}) && !devices {
						limit = voice[pc].h
					}
					if w > voice[pc].w || pc <= 100 && h > limit {
						t.Errorf("%s: minimum %dx%d, want at most %dx%d:\n  %s", name, w, h, voice[pc].w, limit,
							strings.Join(minChain(callTestOverlay(u).root, gtk.OrientationVertical), "\n  "))
					}
				}))
				if devices {
					all = append(all, stepCallDevices(false)...)
				}
			}
		}
	}
	all = append(all, sbStepScale(100)...)
	all = append(all, camDo("no call any more", func(u *ui) { callCtlOf(u.c.host()).reset() }), sbStepPainted(3), camDo("as before", func(u *ui) {
		if got := idle(u); got != before {
			t.Errorf("the sidebar's minimum height is %d after the call, was %d", got, before)
		}
	}))
	runUISteps(t, b, Options{Width: 975, Height: 700}, all...)
}

// The rest of the window counts on the sidebar's usual minimum height (a
// full page has none of its own): it is lower only beside a call card.
func TestSidebarMinimumHeightWithoutCall(t *testing.T) {
	runUISteps(t, newCallSheetBackend(t), Options{}, steps(patient(stepLoaded, 3), uiStep{"measure", func(u *ui) bool {
		p := u.sidebar.inbox
		if list, note := minOf(p.body, gtk.OrientationVertical, -1), minOf(p.empty, gtk.OrientationVertical, -1); list < note || note == 0 {
			failf("the list may be %d px high, its empty note needs %d", list, note)
		}
		return true
	}})...)
}

// TestCallCardOnScreen: in a small window the whole card is on screen in
// every state, also with the device lists open: above all what it says
// about our camera, and the buttons.
func TestCallCardOnScreen(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "701x498")
	b := newCallSheetBackend(t)
	all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID))
	for _, pc := range []int{100, 80} {
		all = append(all, sbStepScale(pc)...)
		for i, st := range callSheetStates() {
			for _, devices := range []bool{false, true} {
				name := fmt.Sprintf("%d%%, %s, devices %v", pc, st.name, devices)
				if devices && !withDevices(st) {
					continue
				}
				all = append(all, camDo(name, func(u *ui) {
					callSheetShow(u, b, st, fmt.Sprintf("s-%d-%d", pc, i), uint64(i+1))
				}))
				if devices {
					all = append(all, stepCallDevices(true)...)
				}
				all = append(all, sbStepPainted(1), camDo("look at "+name, func(u *ui) {
					o := callTestOverlay(u)
					parts := map[string]gtk.Widgetter{"camera line": o.cameraLine.root, "mute": o.mute.btn, "camera": o.camera.btn,
						"answer": o.answer, "reject": o.reject, "hang up": o.hangUp, "name": o.name, "status": o.status}
					for part, w := range parts {
						if !gtk.BaseWidget(w).IsVisible() {
							continue
						}
						r, ok := sbRectIn(w, u.window)
						if !ok || r.x < 0 || r.y < 0 || r.right() > 701 || r.bottom() > 498 || r.w == 0 || r.h == 0 {
							t.Errorf("%s: %s at %+v is not all on screen", name, part, r)
						}
					}
					if h := o.videoPic.Height(); o.videoPic.Mapped() && h < callVideoMinHeight {
						t.Errorf("%s: a picture %d px high", name, h)
					}
					if v := o.ctl.cameraView(); v.live() && !o.cameraLine.root.Mapped() {
						t.Errorf("%s: nothing says %q", name, v.text())
					}
				}))
				if devices {
					all = append(all, stepCallDevices(false)...)
				}
			}
		}
	}
	runUISteps(t, b, Options{}, append(all, sbStepScale(100)...)...)
}

// TestCallVideoShape: the picture has the frame's shape at every size, with
// no bars around it, landscape as wide as the card and portrait as high as
// allowed.
func TestCallVideoShape(t *testing.T) {
	b := newCallSheetBackend(t)
	all := steps(patient(stepLoaded, 3))
	both := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: model.CallStateActive,
		Direction: model.CallOutgoing, Video: true, VideoActive: true}
	seq := uint64(0)
	for _, pc := range []int{100, 150} {
		all = append(all, sbStepScale(pc)...)
		for _, f := range [][2]int{{1280, 720}, {640, 480}, {720, 1280}, {360, 640}, {160, 120}, {400, 400}} {
			seq++
			n := seq
			name := fmt.Sprintf("%dx%d at %d%%", f[0], f[1], pc)
			all = append(all, camDo(name, func(u *ui) {
				callSheetShow(u, b, callSheetState{call: both, frame: f}, fmt.Sprint("shape", n), n)
			}), uiStep{"shown " + name, func(u *ui) bool { return callTestOverlay(u).hasFrame }}, sbStepPainted(4),
				camDo("measure "+name, func(u *ui) {
					o := callTestOverlay(u)
					w, h, room := o.videoPic.Width(), o.videoPic.Height(), o.videoBox.Width()
					limit := scaleSize(callVideoMaxHeight, pc)
					if h == 0 || math.Abs(float64(w)/float64(h)*float64(f[1])/float64(f[0])-1) > 0.02 {
						failf("%s: shown at %dx%d", name, w, h)
					}
					// 150 % in a window 1080 px high leaves the picture less than the
					// most, by a part of the row of actions.
					if w > room || h > limit || w < room-1 && h < limit-1-o.extras.actions.Height() {
						failf("%s: shown at %dx%d in a card %d wide, limit %d", name, w, h, room, limit)
					}
					if o.videoBox.Height() > h+1 {
						failf("%s: area %d high around a picture %d high", name, o.videoBox.Height(), h)
					}
					if tex := callTestTexture(o); tex.Width() < min(w, f[0])*9/10 && tex.Width() < f[0] || tex.Width() > f[0] {
						failf("%s: texture %dx%d shown at %dx%d", name, tex.Width(), tex.Height(), w, h)
					}
				}))
		}
	}
	runUISteps(t, b, Options{Width: 1280, Height: 1000}, append(all, sbStepScale(100)...)...)
}

// Why there is no picture: said at once when the backend knows, after a
// while when nothing ever comes; it goes with the first picture.
func TestCallVideoNotes(t *testing.T) {
	b, s, _, _ := camSetup(t)
	video := func(mod func(*model.Call)) model.Call {
		return camCall(model.CallStateActive, func(c *model.Call) {
			c.Video, c.VideoActive = true, true
			if mod != nil {
				mod(c)
			}
		})
	}
	note := func(want string) uiStep {
		return uiStep{"note " + want, func(u *ui) bool {
			o := callTestOverlay(u)
			return o.videoBox.Visible() && o.videoHint.Visible() == (want != "") && o.videoHint.Text() == want &&
				o.videoPic.Visible() == (want == "") && (callTestTexture(o) != nil) == (want == "")
		}}
	}
	frame := camDo("a frame", func(u *ui) {
		b.setFrame(callSheetFrame(32, 18))
		if s.every(callVideoPoll) != 1 {
			failf("the video is not polled")
		}
	})
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("their camera on", func(u *ui) { b.emit(video(nil)) }),
		note("Starting video…"),
		camDo("backend says it cannot be shown", func(u *ui) {
			b.emit(video(func(c *model.Call) { c.VideoError = true }))
		}),
		note("Can't show their video"),
		camDo("no second opinion", func(u *ui) {
			if s.pending(callVideoLate) != 0 {
				failf("still waiting for a picture")
			}
		}),
		frame, note(""),
		camDo("their camera off", func(u *ui) { b.emit(video(func(c *model.Call) { c.VideoActive = false })) }),
		note("Their camera is off"),
		camDo("on again", func(u *ui) {
			if s.every(callVideoPoll) != 0 {
				failf("polling a camera that is off")
			}
			b.emit(video(nil))
		}),
		note("Starting video…"),
		camDo("the old picture stays away", func(u *ui) {
			s.every(callVideoPoll)
			if callTestOverlay(u).hasFrame {
				failf("the last picture came back as if it were live")
			}
			if s.fire(callVideoLate) != 1 {
				failf("no wait for the first picture")
			}
		}),
		note("Can't show their video"),
		camDo("a state in between", func(u *ui) { b.emit(video(func(c *model.Call) { c.Muted = true })) }),
		uiStep{"muted", func(u *ui) bool { return callTestOverlay(u).call.Muted }},
		note("Can't show their video"),
		frame, note(""),
		camDo("same frame", func(u *ui) {
			o := callTestOverlay(u)
			before := callTestTexture(o)
			s.every(callVideoPoll)
			if !sameObjectPtr(before, callTestTexture(o)) {
				failf("the same frame became a new texture")
			}
			b.setFrame(model.VideoFrame{Data: make([]byte, 7), Width: 32, Height: 18})
			s.every(callVideoPoll)
			if !sameObjectPtr(before, callTestTexture(o)) {
				failf("a frame without its data was shown")
			}
			b.emit(camCall(model.CallStateEnded, nil))
		}),
		uiStep{"ended", func(u *ui) bool {
			o := callTestOverlay(u)
			return !o.videoBox.Visible() && callTestTexture(o) == nil && s.pending(callVideoLate) == 0 && s.tickers == 0
		}},
	)...)
}

// A shown frame is a copy: the backend's data is free as soon as it hands
// out the next one.
func TestCallVideoFrameNotKept(t *testing.T) {
	b, s, _, _ := camSetup(t)
	var freed atomic.Bool
	push := func() {
		f := callSheetFrame(320, 180)
		runtime.AddCleanup(&f.Data[0], func(int) { freed.Store(true) }, 0)
		b.setFrame(f)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("video", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true }))
		}),
		uiStep{"polled", func(u *ui) bool { return callTestOverlay(u).videoTick != nil }},
		camDo("frame", func(u *ui) { push(); s.every(callVideoPoll) }),
		sbStepPainted(3),
		camDo("shown, forgotten by the backend", func(u *ui) {
			if !callTestOverlay(u).hasFrame {
				failf("no picture")
			}
			b.cmu.Lock()
			b.frame = model.VideoFrame{}
			b.cmu.Unlock()
		}),
		uiStep{"its data is free while it shows", func(u *ui) bool {
			runtime.GC()
			return freed.Load()
		}},
	)...)
}

func TestCallVideoAverages(t *testing.T) {
	testUI(t)
	// 5x4 pixels, 2 become 1: the odd column is left out.
	f := model.VideoFrame{Width: 5, Height: 4, Data: make([]byte, 5*4*4)}
	for y := range 4 {
		for x := range 5 {
			i := (y*5 + x) * 4
			f.Data[i], f.Data[i+1], f.Data[i+2], f.Data[i+3] = byte(10*x), byte(20*y), 200, 0 // alpha is ignored
		}
	}
	img, err := callVideoPixels(f, 2)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 2 || b.Dy() != 2 {
		t.Fatalf("size %v", b)
	}
	for y := range 2 {
		for x := range 2 {
			r, g, bl, a := img.At(x, y).RGBA()
			if got, want := [4]uint32{r >> 8, g >> 8, bl >> 8, a >> 8}, [4]uint32{uint32(20*x + 5), uint32(40*y + 10), 200, 255}; got != want {
				t.Errorf("pixel %d,%d: %v, want %v", x, y, got, want)
			}
		}
	}
	// The largest sums do not overflow.
	white := model.VideoFrame{Width: 16, Height: 16, Data: bytes.Repeat([]byte{255}, 16*16*4)}
	if img, err = callVideoPixels(white, 16); err != nil {
		t.Fatal(err)
	}
	if r, g, bl, _ := img.At(0, 0).RGBA(); img.Bounds().Dx() != 1 || r>>8 != 255 || g>>8 != 255 || bl>>8 != 255 {
		t.Errorf("white became %d,%d,%d", r>>8, g>>8, bl>>8)
	}
	if _, err := callVideoPixels(model.VideoFrame{Width: 5, Height: 4}, 1); !errors.Is(err, errBadFrame) {
		t.Errorf("frame without data: %v", err)
	}
}

var errBadFrame = errors.New("no picture in the frame")

// callVideoPixels shows f in a picture with n×n pixels averaged into one
// and reads the texture back.
func callVideoPixels(f model.VideoFrame, n int) (image.Image, error) {
	if !callFrameValid(f) {
		return nil, errBadFrame
	}
	pic := gtk.NewPicture()
	setCallTexture(pic, f, n, false)
	return png.Decode(bytes.NewReader(gdk.BaseTexture(pic.Paintable().Cast().(gdk.Texturer)).SaveToPNGBytes().Data()))
}

func sameObjectPtr(a, b *gdk.Texture) bool {
	return a != nil && b != nil && coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}
