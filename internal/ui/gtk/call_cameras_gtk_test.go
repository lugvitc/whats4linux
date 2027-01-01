//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// camerasTestBackend is the scripted backend with cameras to choose from.
type camerasTestBackend struct {
	*callTestBackend
	list   []model.Camera
	chosen string
}

func (b *camerasTestBackend) ListCameras(context.Context) ([]model.Camera, error) {
	if err := b.op("cameras"); err != nil {
		return nil, err
	}
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return slices.Clone(b.list), nil
}

func (b *camerasTestBackend) CallCamera() string {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.chosen
}

func (b *camerasTestBackend) SetCallCameraDevice(id string) error {
	err := b.op("use:" + id)
	if err == nil {
		b.cmu.Lock()
		b.chosen = id
		b.cmu.Unlock()
	}
	return err
}

func (b *camerasTestBackend) set(list ...model.Camera) {
	b.cmu.Lock()
	b.list = list
	b.cmu.Unlock()
}

// camerasShown is the list in the panel: "[One] Two", "" when it is hidden;
// "(…)" while it cannot be clicked.
func camerasShown(u *ui) string {
	p := callTestOverlay(u).devices.cameras
	if !p.list.root.Visible() {
		return ""
	}
	var out []string
	for i, r := range p.list.rows {
		s := r.Label
		if r.Active {
			s = "[" + s + "]"
		}
		if !p.list.btns[i].Sensitive() {
			s = "(" + s + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func camerasWait(name, want string) uiStep {
	return uiStep{name, func(u *ui) bool { return camerasShown(u) == want }}
}

func TestCallCameraRows(t *testing.T) {
	list := []model.Camera{{ID: "a", Name: " One \n x"}, {ID: "b"}, {ID: "a", Name: "again"}}
	for selected, want := range map[string]int{"": 0, "a": 0, "b": 1, "gone": 0} {
		rows := callCameraRows(list, selected)
		if len(rows) != 2 || rows[0].Label != "One x" || rows[1].Label != "Unknown device" {
			t.Fatalf("%+v", rows)
		}
		for i, r := range rows {
			if r.Active != (i == want) {
				t.Errorf("%q: %+v", selected, rows)
			}
		}
	}
	if rows := callCameraRows(nil, "a"); len(rows) != 0 {
		t.Fatalf("%+v", rows)
	}
}

// The panel offers the cameras when there are two or more and the call can
// have video, and switches to the one that is clicked.
func TestCallCameraPicker(t *testing.T) {
	cb, _, _, _ := camSetup(t)
	b := &camerasTestBackend{callTestBackend: cb, chosen: "two"}
	one, two, three := model.Camera{ID: "one", Name: "One"}, model.Camera{ID: "two", Name: "Two"}, model.Camera{ID: "three", Name: "Three"}
	b.set(one, two, three)
	gate := make(chan struct{})
	click := func(i int) func(*ui) {
		return func(u *ui) { callTestOverlay(u).devices.cameras.list.btns[i].Emit("clicked") }
	}
	reopen := func(what string) []uiStep {
		n := 0
		return steps(stepCallDevices(false), camDo("now", func(*ui) { n = b.count("cameras") }), stepCallDevices(true),
			uiStep{what, func(*ui) bool { return b.count("cameras") > n }}, sbStepPainted(2))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		camDo("shut", func(u *ui) {
			if n := b.count("cameras"); n != 0 {
				failf("asked for the cameras %d times before anybody looked", n)
			}
		}),
		stepCallDevices(true),
		camerasWait("the saved one is chosen", "One [Two] Three"),
		camDo("slow", func(u *ui) { b.setGate("use:three", gate) }),
		camDo("click", click(2)),
		camerasWait("switching", "(One) (Two) ([Three])"),
		camDo("again", click(0)), // not while it switches
		camDo("done", func(u *ui) { close(gate) }),
		camerasWait("switched", "One Two [Three]"),
		camDo("the same", click(2)),
		camDo("broken", func(u *ui) { b.setErr("use:one", errors.New("no")) }),
		camDo("click one", click(0)),
		uiStep{"the toast", func(u *ui) bool { return callTestToast(u) == "Couldn't switch the camera" }},
		camerasWait("back", "One Two [Three]"),
		camDo("clicks", func(u *ui) {
			var got []string
			for _, o := range b.opList() {
				if strings.HasPrefix(o, "use:") {
					got = append(got, o)
				}
				if strings.HasPrefix(o, "camera:") {
					failf("our camera was touched: %s", o)
				}
			}
			if want := []string{"use:three", "use:one"}; !slices.Equal(got, want) {
				failf("%v, want %v", got, want)
			}
			b.set(one)
		}),
		reopen("one camera is no choice"), camerasWait("one camera", ""),
		camDo("two", func(u *ui) { b.set(one, two) }),
		reopen("the chosen one is gone"), camerasWait("two cameras", "[One] Two"),
		camDo("no list", func(u *ui) { b.setErr("cameras", errors.New("no")) }),
		reopen("no list"), camerasWait("no list", ""),
		camDo("a list again", func(u *ui) { b.setErr("cameras", nil) }),
		reopen("again"), camerasWait("again", "[One] Two"),
		stepCallDevices(false),
		camDo("a group voice call", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.ID, c.Group = "group", &model.CallGroup{} }))
		}),
		uiStep{"group", func(u *ui) bool { return callTestOverlay(u).call.Group != nil }},
		stepCallDevices(true), sbStepPainted(2), camerasWait("no video there", ""),
		camDo("logged out", func(u *ui) {
			p := callTestOverlay(u).devices.cameras
			p.cams, p.sel = []model.Camera{one, two}, "two"
			p.reset()
			if p.cams != nil || p.sel != "" || camerasShown(u) != "" {
				failf("not forgotten")
			}
		}),
	)...)
}

// A backend without the choice has no list.
func TestCallCameraPickerWithoutService(t *testing.T) {
	b, _, _, _ := camSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		stepCallDevices(true),
		camDo("none", func(u *ui) {
			if got := camerasShown(u); got != "" {
				failf("%q", got)
			}
			callTestOverlay(u).devices.cameras.pick("x") // nothing to ask
		}),
	)...)
}
