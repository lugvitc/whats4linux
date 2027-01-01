// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// groupSheetBackend shows a picture of the size it is told for everybody.
type groupSheetBackend struct {
	callSheetBackend
	sizes *[][2]int // per person, by ID "0", "1"...
}

func (b groupSheetBackend) CallPersonVideo(id string) (model.VideoFrame, uint64) {
	var i int
	if _, err := fmt.Sscan(id, &i); err != nil || i >= len(*b.sizes) || (*b.sizes)[i][0] == 0 {
		return model.VideoFrame{}, 0
	}
	return callSheetFrame((*b.sizes)[i][0], (*b.sizes)[i][1]), uint64(i+1) + *b.seq
}

type groupSheetState struct {
	name  string
	call  model.Call
	cams  [][2]int // per person; {0, 0}: on without a picture, {-1, 0}: off
	noOwn bool     // ours is off
	cam   callCamera
	list  bool // the people list is open
	voice bool
}

func groupSheetStates() []groupSheetState {
	names := []string{"Dad", "Mummy", "Rohit Bhaiya", "Alexandra von Hohenstein-Zollern", "Priya", "Sam", "Noor", "Lee"}
	mk := func(state, dir string, video bool, states string) model.Call {
		g := &model.CallGroup{JID: fake.GroupChatID}
		for i, s := range states {
			p := model.CallPerson{ID: fmt.Sprint(i), JID: fmt.Sprintf("49170000%04d@s.whatsapp.net", i), Name: names[i]}
			p.State = map[rune]string{'j': model.CallPersonJoined, 'r': model.CallPersonRinging, 'l': model.CallPersonLeft}[s]
			g.People = append(g.People, p)
		}
		if dir == model.CallIncoming {
			g.Caller = names[0]
		}
		return model.Call{PeerJID: fake.GroupChatID, ChatJID: fake.GroupChatID, State: state, Direction: dir, Video: video, Group: g}
	}
	vc := func(c model.Call) model.Call { c.Group.VoiceChat = true; return c }
	deaf := func(c model.Call) model.Call { c.MicError = true; return c }
	in, out := model.CallIncoming, model.CallOutgoing
	ringing, calling, active := model.CallStateRinging, model.CallStateCalling, model.CallStateActive
	land, port, off := [2]int{640, 360}, [2]int{360, 640}, [2]int{-1, 0}
	return []groupSheetState{
		{name: "g01-ringing-voice", call: mk(ringing, in, false, "jrr"), voice: true},
		{name: "g02-ringing-video", call: mk(ringing, in, true, "jrrrrrrr")},
		{name: "g03-calling-video", call: mk(calling, out, true, "rrrrr"), cam: callCamera{auto: true}},
		{name: "g04-active-voice", call: mk(active, out, false, "jjrl"), voice: true},
		{name: "g05-active-voice-list", call: mk(active, out, false, "jjjrrlll"), list: true, voice: true},
		{name: "g06-one-landscape", call: mk(active, in, true, "jjj"), cams: [][2]int{land, off, off}},
		{name: "g07-one-portrait", call: mk(active, in, true, "jjj"), cams: [][2]int{off, port, off}},
		{name: "g08-two", call: mk(active, in, true, "jj"), cams: [][2]int{land, port}},
		{name: "g09-three", call: mk(active, in, true, "jjjj"), cams: [][2]int{port, port, {}, off}},
		{name: "g10-four", call: mk(active, in, true, "jjjjjr"), cams: [][2]int{port, land, port, port, off}},
		{name: "g11-four-list", call: mk(active, in, true, "jjjjjr"), cams: [][2]int{port, land, port, port, off}, list: true},
		{name: "g12-alone", call: mk(active, out, false, "lll"), voice: true},
		{name: "g13-ended", call: mk(model.CallStateEnded, in, true, "jj")},
		{name: "g14-invited", call: vc(mk(ringing, in, false, "jjl")), voice: true},
		{name: "g15-voice-chat", call: vc(mk(active, out, false, "jjl")), voice: true},
		{name: "g16-voice-chat-alone", call: vc(deaf(mk(active, out, false, "lll"))), voice: true},
		{name: "g17-no-mic-list", call: vc(deaf(mk(active, out, false, "jjjlllll"))), list: true, voice: true},
		{name: "g18-no-mic-four", call: deaf(mk(active, in, true, "jjjjjr")), cams: [][2]int{port, land, port, port, off}},
	}
}

func groupSheetShow(u *ui, b groupSheetBackend, st groupSheetState, id string) {
	*b.sizes = st.cams
	*b.seq += 100
	g := *st.call.Group
	g.People = append([]model.CallPerson(nil), g.People...)
	st.call.CameraOn = st.call.State == model.CallStateActive && st.call.Video && !st.noOwn
	for i, c := range st.cams {
		on := c[0] >= 0
		g.People[i].Video = on
		st.call.VideoActive = st.call.VideoActive || on
	}
	st.call.Group = &g
	ctl := callCtlOf(u.c.host())
	st.call.ID, st.cam.id = id, id
	ctl.apply(st.call)
	ctl.cam = st.cam
	ctl.render()
	p := ctl.overlay.people
	p.revealer.SetTransitionDuration(0) // not TransitionTypeNone: that one keeps the room of a shut list
	p.setOpen(st.list)
}

func newGroupSheetBackend(t *testing.T) groupSheetBackend {
	return groupSheetBackend{newCallSheetBackend(t), new([][2]int)}
}

// The group part never raises the window's minimum size over what the app
// promises, and a small window shows everything one needs in a call.
func TestGroupCallCardFits(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "701x498")
	b := newGroupSheetBackend(t)
	all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.GroupChatID))
	for _, pc := range []int{100, 80, 150} {
		all = append(all, sbStepScale(pc)...)
		for i, st := range groupSheetStates() {
			name := fmt.Sprintf("%s at %d%%", st.name, pc)
			all = append(all, camDo(name, func(u *ui) { groupSheetShow(u, b, st, fmt.Sprintf("f-%d-%d", pc, i)) }), sbStepPainted(2),
				camDo("look at "+name, func(u *ui) {
					o := callTestOverlay(u)
					w := minOf(u.sidebar.Root, gtk.OrientationHorizontal, -1)
					h := minOf(u.sidebar.Root, gtk.OrientationVertical, w)
					if limit := map[int]int{100: 300, 80: 300, 150: 393}[pc]; w > limit || pc <= 100 && h > 498 {
						way := gtk.OrientationVertical
						if w > limit {
							way = gtk.OrientationHorizontal
						}
						t.Errorf("%s: minimum %dx%d:\n  %s", name, w, h, strings.Join(minChain(o.root, way), "\n  "))
					}
					if pc > 100 {
						return // needs a higher window, as every call card does
					}
					for part, w := range map[string]gtk.Widgetter{"camera line": o.cameraLine.root, "mic line": o.micLine.root, "mute": o.mute.btn, "camera": o.camera.btn,
						"answer": o.answer, "reject": o.reject, "hang up": o.hangUp, "name": o.name, "status": o.status, "people": o.people.toggle, "list": o.people.list} {
						if part == "list" { // at least one person of it
							if view := gtk.BaseWidget(w).Parent(); st.list && gtk.BaseWidget(view).Height() < scaleSize(callPersonHeight, pc) {
								t.Errorf("%s: the list is %d high", name, gtk.BaseWidget(view).Height())
							}
							continue
						}
						if !gtk.BaseWidget(w).IsVisible() {
							continue
						}
						if r, ok := sbRectIn(w, u.window); !ok || r.x < 0 || r.y < 0 || r.right() > 701 || r.bottom() > 498 || r.w == 0 || r.h == 0 {
							t.Errorf("%s: %s at %+v is not all on screen", name, part, r)
						}
					}
				}))
		}
	}
	runUISteps(t, b, Options{}, append(all, sbStepScale(100)...)...)
}

// One picture keeps its shape; more are equal tiles in two columns, or three from
// five on, that together are no higher than one picture may be. Ours is the last.
func TestGroupCallTiles(t *testing.T) {
	b := newGroupSheetBackend(t)
	all := steps(patient(stepLoaded, 3))
	for _, pc := range []int{100, 150} {
		all = append(all, sbStepScale(pc)...)
		for i, st := range slices.Concat(groupSheetStates(), groupSheetStates()) {
			if len(st.cams) == 0 {
				continue
			}
			st.noOwn = i < len(groupSheetStates())
			want := 1
			if st.noOwn {
				want = 0
			}
			for _, c := range st.cams {
				if c[0] >= 0 {
					want++
				}
			}
			name := fmt.Sprintf("%s at %d%%, ours off: %v", st.name, pc, st.noOwn)
			all = append(all, camDo(name, func(u *ui) { groupSheetShow(u, b, st, fmt.Sprintf("t-%d-%d", pc, i)) }), sbStepPainted(4),
				camDo("measure "+name, func(u *ui) {
					p := callTestOverlay(u).people
					room, limit := p.tileBox.Width(), scaleSize(callVideoMaxHeight, pc)
					if p.tileBox.Height() > limit {
						failf("%s: %d high, limit %d", name, p.tileBox.Height(), limit)
					}
					if len(p.tiles) != want {
						failf("%s: %d tiles, want %d", name, len(p.tiles), want)
					}
					var rects []sbRect
					for _, tl := range p.tiles {
						r, ok := sbRectIn(tl.root, p.tileBox)
						if !ok || !tl.root.Mapped() || r.x < 0 || r.y < 0 || r.right() > room || r.bottom() > p.tileBox.Height() {
							failf("%s: tile %+v outside %dx%d", name, r, room, p.tileBox.Height())
						}
						for _, other := range rects {
							if r.x < other.right() && other.x < r.right() && r.y < other.bottom() && other.y < r.bottom() {
								failf("%s: %+v over %+v", name, r, other)
							}
							if r.w != other.w || r.h != other.h {
								failf("%s: %+v is not as large as %+v", name, r, other)
							}
						}
						rects = append(rects, r)
					}
					if len(rects) == 1 {
						want := 640.0 / 360
						if st.name == "g07-one-portrait" {
							want = 1 / want
						}
						if got := float64(rects[0].w) / float64(rects[0].h); got < want*0.97 || got > want*1.03 {
							failf("%s: shape %v, want %v", name, got, want)
						}
					}
					if len(rects) == 3 && (rects[2].x < rects[0].x+4 || rects[2].right() > rects[1].right()-4) {
						failf("%s: the odd tile %+v is not in the middle", name, rects[2])
					}
					if n := len(rects); n == 5 && (rects[2].y != rects[0].y || rects[3].y == rects[0].y || rects[3].x < rects[0].x+4 || rects[4].right() > rects[2].right()-4) {
						failf("%s: not three and two: %+v", name, rects)
					}
				}))
		}
	}
	runUISteps(t, b, Options{Width: 1280, Height: 1000}, append(all, sbStepScale(100)...)...)
}

func TestCallCover(t *testing.T) {
	for _, tc := range [][6]int{{640, 360, 100, 100, 178, 100}, {360, 640, 100, 100, 100, 178}, {100, 100, 50, 50, 50, 50}, {640, 360, 0, 9, 0, 0}} {
		if w, h := callCover(tc[0], tc[1], tc[2], tc[3]); w != tc[4] || h != tc[5] {
			t.Errorf("%v: %dx%d", tc, w, h)
		}
	}
}

func TestGroupCallShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, size := range [][2]int{{1280, 800}, {701, 498}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", size[0], size[1]))
			b := newGroupSheetBackend(t)
			save := func(name string, part func(u *ui) gtk.Widgetter) uiStep {
				name = fmt.Sprintf("%s-%s-%d", name, theme, size[0])
				return uiStep{"save " + name, func(u *ui) bool {
					win := filepath.Join(dir, "win-"+name+".png")
					if saveWidgetPNG(u.window, size[0], size[1], win) != nil {
						return false // between two paints
					}
					if r, ok := sbRectIn(part(u), u.window); ok {
						if err := cropPNG(win, filepath.Join(dir, "part-"+name+".png"), image.Rect(int(r.x)-8, int(r.y)-8, int(r.right())+8, int(r.bottom())+8)); err != nil {
							failf("%v", err)
						}
					}
					return true
				}}
			}
			card := func(u *ui) gtk.Widgetter { return callTestOverlay(u).root }
			all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.GroupChatID), sbStepNoPointer, sbStepScale(100))
			for i, st := range groupSheetStates() {
				all = append(all, camDo(st.name, func(u *ui) { groupSheetShow(u, b, st, fmt.Sprint("s", i)) }), sbStepPainted(6), save(st.name, card))
			}
			dialog := func(u *ui) gtk.Widgetter { return groupTestDialog(u).modal.card }
			all = append(all, camDo("over", func(u *ui) { callCtlOf(u.c.host()).reset() }), sbStepPainted(6),
				save("h1-header", func(u *ui) gtk.Widgetter { return groupTestHeader(u, headerVoiceChat) }),
				camDo("too large", func(u *ui) { u.c.host().Toast(callEndReason(model.CallEndGroupTooLarge)) }), sbStepPainted(20),
				save("h2-toast", func(u *ui) gtk.Widgetter { return u.toastLabel }))
			all = append(all, groupTestOpen(headerVideoCall)...)
			all = append(all, sbStepPainted(20), save("d1-picker", dialog),
				camDo("one", func(u *ui) { d := groupTestDialog(u); d.toggleEverybody(); d.toggle(1) }), sbStepPainted(6), save("d2-one-picked", dialog),
				camDo("done", func(u *ui) { groupTestDialog(u).close() }))
			runUISteps(t, b, Options{Theme: theme}, all...)
		}
	}
}
