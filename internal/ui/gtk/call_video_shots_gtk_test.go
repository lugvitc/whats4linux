// The call card in every state, for looking at: the real UI on the fake
// backend, one PNG of the window and one of the card per state, theme,
// window size and UI scale, written into $W4L_SHOTS_DIR.
//
//	W4L_SHOTS_DIR=/tmp/shots go test ./internal/ui/gtk/ -run TestCallVideoShots

//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callSheetBackend is the fake backend with a scripted video frame.
type callSheetBackend struct {
	*fake.Backend
	frame *model.VideoFrame
	seq   *uint64
}

func (b callSheetBackend) CallVideo() (model.VideoFrame, uint64) { return *b.frame, *b.seq }

// CallOwnVideo always has a picture: the call says whether our camera is on.
func (b callSheetBackend) CallOwnVideo() (model.VideoFrame, uint64) {
	return callSheetFrame(640, 480), 1
}

// callSheetFrame is a w×h picture with a frame line, a circle in the
// middle (an ellipse means it was stretched) and a mark at the top.
func callSheetFrame(w, h int) model.VideoFrame {
	data := make([]byte, w*h*4)
	r := min(w, h) * 2 / 5
	for y := range h {
		for x := range w {
			i := (y*w + x) * 4
			px := [3]byte{byte(60 + 80*x/w), byte(70 + 60*y/h), 110}
			dx, dy := x-w/2, y-h/2
			switch d := dx*dx + dy*dy; {
			case x < 4 || y < 4 || x >= w-4 || y >= h-4:
				px = [3]byte{255, 200, 0}
			case d < r*r && d > (r-8)*(r-8):
				px = [3]byte{255, 255, 255}
			case y < h/8 && dx > -w/20 && dx < w/20:
				px = [3]byte{255, 60, 60}
			}
			data[i], data[i+1], data[i+2], data[i+3] = px[0], px[1], px[2], 255
		}
	}
	return model.VideoFrame{Data: data, Width: w, Height: h}
}

type callSheetState struct {
	name  string
	call  model.Call
	frame [2]int     // peer frame size (0: none)
	cam   callCamera // what the card knows about our camera beyond the call
}

// callSheetStates are the card's states a user can meet.
func callSheetStates() []callSheetState {
	mk := func(st, dir string, mod func(*model.Call)) model.Call {
		c := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: st, Direction: dir}
		if mod != nil {
			mod(&c)
		}
		return c
	}
	in, out := model.CallIncoming, model.CallOutgoing
	ringing, calling, connecting, active := model.CallStateRinging, model.CallStateCalling, model.CallStateConnecting, model.CallStateActive
	video := func(c *model.Call) { c.Video = true }
	both := func(c *model.Call) { c.Video, c.VideoActive, c.CameraOn = true, true, true }
	theirs := func(c *model.Call) { c.Video, c.VideoActive = true, true }
	return []callSheetState{
		{name: "01-ringing-voice", call: mk(ringing, in, nil)},
		{name: "02-ringing-video", call: mk(ringing, in, theirs)},
		{name: "03-calling-voice", call: mk(calling, out, nil)},
		{name: "04-calling-video", call: mk(calling, out, theirs), cam: callCamera{auto: true}},
		{name: "05-connecting-video", call: mk(connecting, in, theirs), cam: callCamera{auto: true}},
		{name: "06-active-voice", call: mk(active, out, nil)},
		{name: "07-active-voice-muted", call: mk(active, out, func(c *model.Call) { c.Muted = true })},
		{name: "08-asking-for-video", call: mk(active, out, nil), cam: callCamera{run: 1}},
		{name: "09-switch-declined", call: mk(active, out, nil), cam: callCamera{why: cameraDeclined}},
		{name: "10-peer-upgraded", call: mk(active, in, theirs), frame: [2]int{640, 360}},
		{name: "11-both-landscape", call: mk(active, in, both), frame: [2]int{1280, 720}},
		{name: "12-both-portrait", call: mk(active, in, both), frame: [2]int{360, 640}},
		{name: "13-starting-video", call: mk(active, in, both)},
		{name: "14-video-error", call: mk(active, in, func(c *model.Call) { both(c); c.VideoError = true })},
		{name: "15-peer-camera-off", call: mk(active, in, func(c *model.Call) { c.Video, c.CameraOn = true, true })},
		{name: "16-camera-turning-off", call: mk(active, in, both), cam: callCamera{stopping: true}, frame: [2]int{640, 480}},
		{name: "17-camera-error", call: mk(active, in, func(c *model.Call) { theirs(c); c.CameraError = true }), frame: [2]int{640, 480}},
		{name: "18a-sharing", call: mk(active, in, func(c *model.Call) { theirs(c); c.Sharing = true }), frame: [2]int{1280, 720}},
		{name: "18b-both-share", call: mk(active, in, func(c *model.Call) { theirs(c); c.Sharing, c.PeerSharing = true, true }), frame: [2]int{1280, 720}},
		{name: "18-ended", call: mk(model.CallStateEnded, in, video)},
	}
}

// callSheetShow puts st into the card as call id.
func callSheetShow(u *ui, b callSheetBackend, st callSheetState, id string, seq uint64) {
	*b.frame, *b.seq = model.VideoFrame{}, 0
	if st.frame[0] > 0 {
		*b.frame, *b.seq = callSheetFrame(st.frame[0], st.frame[1]), seq
	}
	ctl := callCtlOf(u.c.host())
	st.call.ID, st.cam.id = id, id
	ctl.apply(st.call)
	ctl.cam = st.cam
	ctl.render()
}

func newCallSheetBackend(t *testing.T) callSheetBackend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return callSheetBackend{Backend: fb, frame: new(model.VideoFrame), seq: new(uint64)}
}

// cropPNG writes the part r of the PNG src to dst.
func cropPNG(src, dst string, r image.Rectangle) error {
	img, err := readPNG(src)
	if err != nil {
		return err
	}
	r = r.Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	return errors.Join(png.Encode(f, out), f.Close())
}

func TestCallVideoShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct {
			w, h  int
			scale []int
		}{{1280, 800, []int{100}}, {701, 498, []int{100, 80}}, {900, 800, []int{150}}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newCallSheetBackend(t)
			all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID), sbStepNoPointer)
			for _, pc := range sz.scale {
				all = append(all, sbStepScale(pc)...)
				save := func(name string) uiStep {
					name = fmt.Sprintf("%s-%s-%dx%d-%d", name, theme, sz.w, sz.h, pc)
					return uiStep{"save " + name, func(u *ui) bool {
						win := filepath.Join(dir, "win-"+name+".png")
						if saveWidgetPNG(u.window, sz.w, sz.h, win) != nil {
							return false // between two paints
						}
						box, ok := callTestOverlay(u).root.ComputeBounds(u.window)
						if !ok {
							failf("the card has no place in the window")
							return true
						}
						if err := cropPNG(win, filepath.Join(dir, "card-"+name+".png"), image.Rect(int(box.X())-8, int(box.Y())-8,
							int(box.X()+box.Width())+8, int(box.Y()+box.Height())+8)); err != nil {
							failf("%v", err)
						}
						return true
					}}
				}
				var live callSheetState
				for i, st := range callSheetStates() {
					id := fmt.Sprintf("sheet-%d-%d", pc, i)
					if st.name == "11-both-landscape" {
						live = st
					}
					all = append(all, uiStep{st.name, func(u *ui) bool {
						callSheetShow(u, b, st, id, uint64(i+1))
						return true
					}}, sbStepPainted(4), save(st.name))
				}
				all = append(all, camDo("live again", func(u *ui) { callSheetShow(u, b, live, fmt.Sprint("live", pc), 99) }))
				all = append(all, stepCallDevices(true)...)
				all = append(all, sbStepPainted(4), save("19-device-lists"))
				all = append(all, stepCallDevices(false)...)
				all = append(all, camDo("settings", func(u *ui) { openSettings(u.c.host()) }), sbStepPainted(40), save("20-settings-over-it"),
					camDo("back", func(u *ui) { u.fullPages.close("") }), sbStepPainted(40))
			}
			all = append(all, sbStepScale(100)...)
			runUISteps(t, b, Options{Theme: theme}, all...)
		}
	}
}
