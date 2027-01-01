// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"path/filepath"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ownTestBackend is the scripted backend that also films us.
type ownTestBackend struct {
	windowTestBackend
	own    *model.VideoFrame
	ownSeq *uint64 // 0: there is no picture
	last   *uint64
}

func (b ownTestBackend) CallOwnVideo() (model.VideoFrame, uint64) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	if *b.ownSeq == 0 {
		return model.VideoFrame{}, 0
	}
	return *b.own, *b.ownSeq
}

// film has our camera deliver f, or nothing any more without a picture in it.
func (b ownTestBackend) film(f model.VideoFrame) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	*b.own, *b.ownSeq = f, 0
	if f.Data != nil {
		*b.last++
		*b.ownSeq = *b.last
	}
}

func ownTestSetup(t *testing.T) (ownTestBackend, *callTestSeams) {
	b, s := windowTestSetup(t)
	return ownTestBackend{b, new(model.VideoFrame), new(uint64), new(uint64)}, s
}

// ownTestFrame is red on the left and blue on the right.
func ownTestFrame(w, h int) model.VideoFrame {
	f := model.VideoFrame{Data: make([]byte, w*h*4), Width: w, Height: h}
	for i := range w * h {
		c := 0
		if i%w >= w/2 {
			c = 2
		}
		f.Data[i*4+c], f.Data[i*4+3] = 255, 255
	}
	return f
}

// ownTestMirrored fails unless pic, painted, is blue on the left and red on the
// right.
func ownTestMirrored(t *testing.T, name string, of func(u *ui) *gtk.Picture) uiStep {
	return camDo(name+" is mirrored", func(u *ui) {
		img, box, err := renderAround(&of(u).Widget, filepath.Join(t.TempDir(), "own.png"))
		if err != nil {
			failf("%s: %v", name, err)
			return
		}
		y := box.Min.Y + box.Dy()/2
		r, _, b := pixel(img, box.Min.X+box.Dx()/5, y)
		r2, _, b2 := pixel(img, box.Max.X-box.Dx()/5, y)
		if b < 200 || r > 60 || r2 < 200 || b2 > 60 {
			failf("%s: red %d blue %d on the left, %d %d on the right", name, r, b, r2, b2)
		}
	})
}

func ownTestTexture(p *gtk.Picture) *gdk.Texture {
	if p.Paintable() == nil {
		return nil
	}
	return gdk.BaseTexture(p.Paintable().Cast().(gdk.Texturer))
}

// ownTestCall is a video call between two; mod changes what the cameras do.
func ownTestCall(mod func(*model.Call)) model.Call {
	return camCall(model.CallStateActive, func(c *model.Call) {
		c.Video, c.VideoActive, c.CameraOn = true, true, true
		if mod != nil {
			mod(c)
		}
	})
}

// The card shows us in the corner of the other side's picture, or beside the note
// that says why there is none, exactly while our camera has something to show.
func TestCallOwnPictureCard(t *testing.T) {
	b, s := ownTestSetup(t)
	shown := func(name string, own, theirs bool) uiStep {
		return uiStep{name, func(u *ui) bool {
			s.every(callVideoPoll)
			o := callTestOverlay(u)
			p := o.own.pic
			return p.Visible() == own && (ownTestTexture(p) != nil) == own && o.videoPic.Visible() == theirs &&
				(!own || p.Mapped() && p.Width() > 0)
		}}
	}
	inside := func(u *ui) (o *callOverlay, x, y float64) {
		o = callTestOverlay(u)
		r, ok := o.own.pic.ComputeBounds(o.own.root)
		if !ok {
			failf("the picture is nowhere")
			return o, 0, 0
		}
		return o, float64(r.X()), float64(r.Y())
	}
	emit := func(name string, mod func(*model.Call)) uiStep {
		return camDo(name, func(u *ui) { b.emit(ownTestCall(mod)) })
	}
	var pic *gtk.Picture
	var tex *gdk.Texture
	runUISteps(t, b, Options{Width: 1280, Height: 1000}, steps(
		stepLoaded,
		camDo("both cameras", func(u *ui) {
			pic = callTestOverlay(u).own.pic
			b.setFrame(callSheetFrame(640, 360))
			b.emit(ownTestCall(nil))
		}),
		shown("ours takes a moment", false, true),
		camDo("a picture", func(u *ui) { b.film(ownTestFrame(640, 480)) }),
		shown("both", true, true), sbStepPainted(3),
		camDo("in the corner", func(u *ui) {
			o, x, y := inside(u)
			w, h := pic.Width(), pic.Height()
			r, _ := o.videoPic.ComputeBounds(o.own.root)
			if w != 96 || h != 72 || int(x)+w != int(r.X()+r.Width())-callOwnInset || int(y)+h != int(r.Y()+r.Height())-callOwnInset {
				failf("%dx%d at %v,%v on a picture %vx%v at %v,%v", w, h, x, y, r.Width(), r.Height(), r.X(), r.Y())
			}
			if pic.CanTarget() {
				failf("our picture takes clicks")
			}
			tex = ownTestTexture(pic)
			s.every(callVideoPoll)
			if !sameObjectPtr(tex, ownTestTexture(pic)) {
				failf("the same picture became a new texture")
			}
			bad := ownTestFrame(8, 8)
			bad.Data = bad.Data[:9]
			b.film(bad)
			s.every(callVideoPoll)
			if !sameObjectPtr(tex, ownTestTexture(pic)) {
				failf("a picture without its data was shown")
			}
		}),
		ownTestMirrored(t, "card", func(u *ui) *gtk.Picture { return pic }),
		camDo("the next one", func(u *ui) { b.film(ownTestFrame(640, 480)) }),
		uiStep{"another texture", func(u *ui) bool {
			s.every(callVideoPoll)
			return !sameObjectPtr(tex, ownTestTexture(pic))
		}},
		sbStepPainted(2),
		camDo("no larger than shown", func(u *ui) {
			if w := ownTestTexture(pic).Width(); w > 200 {
				failf("a texture %d px wide for a picture %d px wide", w, pic.Width())
			}
		}),

		emit("their camera off", func(c *model.Call) { c.VideoActive = false }),
		shown("ours alone", true, false), sbStepPainted(3),
		camDo("beside the note", func(u *ui) {
			o, x, y := inside(u)
			if o.videoHint.Text() != "Their camera is off" || !o.videoHint.Visible() {
				failf("note %q", o.videoHint.Text())
			}
			if pic.Height() != callOwnHeight || y != 0 || int(x)+pic.Width() != o.own.root.Width() || o.own.root.Height() != callOwnHeight {
				failf("%dx%d at %v,%v in %dx%d", pic.Width(), pic.Height(), x, y, o.own.root.Width(), o.own.root.Height())
			}
			if end := o.videoHint.Width(); end > int(x) {
				failf("the note is %d px wide, our picture begins at %v", end, x)
			}
			b.setFrame(callSheetFrame(640, 360)) // one that was on its way
		}),
		shown("theirs stays away", true, false),
		emit("their camera again", nil),
		shown("both again", true, true),

		camDo("another camera opens", func(u *ui) { b.film(model.VideoFrame{}) }),
		shown("no old picture", false, true),
		camDo("it films", func(u *ui) { b.film(ownTestFrame(480, 640)) }),
		shown("upright", true, true), sbStepPainted(3),
		camDo("its shape", func(u *ui) {
			if w, h := pic.Width(), pic.Height(); w != 54 || h != 72 {
				failf("%dx%d", w, h)
			}
		}),

		emit("their camera off once more", func(c *model.Call) { c.VideoActive = false }),
		shown("ours alone again", true, false),
		sbStepScale(150),
		uiStep{"larger with the text", func(u *ui) bool {
			s.every(callVideoPoll)
			o := callTestOverlay(u)
			return pic.Height() == callOwnHeight*3/2 && o.own.root.Height() == pic.Height() && o.videoHint.MarginEnd() == 81+8
		}},
		sbStepScale(100),
		shown("as before", true, false),
		camDo("our camera off", func(u *ui) {
			b.emit(ownTestCall(func(c *model.Call) { c.CameraOn = false }))
			b.setFrame(callSheetFrame(640, 360))
		}),
		shown("only theirs", false, true),
		emit("both off", func(c *model.Call) { c.CameraOn, c.VideoActive = false, false }),
		shown("none", false, false),
		camDo("nothing to ask for", func(u *ui) {
			if callTestOverlay(u).videoTick != nil {
				failf("polling without a camera")
			}
			if n := callTestOverlay(u).videoHint.MarginEnd(); n != 0 {
				failf("the note keeps %d px free", n)
			}
		}),
		emit("ours only", func(c *model.Call) { c.VideoActive = false }),
		shown("ours only", true, false),
		camDo("the call ends", func(u *ui) { b.emit(camCall(model.CallStateEnded, nil)) }),
		uiStep{"ended", func(u *ui) bool {
			o := callTestOverlay(u)
			return !pic.Visible() && pic.Paintable() == nil && !o.videoBox.Visible() && o.videoTick == nil
		}},
	)...)
}

// In the call's window it is larger, and the card has none meanwhile.
func TestCallOwnPictureWindow(t *testing.T) {
	b, s := ownTestSetup(t)
	shown := func(name string, want bool) uiStep {
		return uiStep{name, func(u *ui) bool {
			s.every(callVideoPoll)
			p := windowTestOf(u).us.pic
			return p.Visible() == want && (p.Paintable() != nil) == want
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("both cameras", func(u *ui) {
			b.film(ownTestFrame(640, 480))
			b.setFrame(callSheetFrame(640, 480))
			b.emit(ownTestCall(nil))
		}),
		uiStep{"on the card", func(u *ui) bool { s.every(callVideoPoll); return callTestOverlay(u).own.pic.Visible() }},
		windowTestOpen(),
		camDo("not on the card", func(u *ui) {
			if o := callTestOverlay(u); o.own.pic.Visible() || o.own.pic.Paintable() != nil {
				failf("the card still shows us")
			}
		}),
		shown("in the window", true), sbStepPainted(3),
		camDo("above the name", func(u *ui) {
			w := windowTestOf(u)
			r, _ := w.us.pic.ComputeBounds(w.win)
			n, _ := w.tiles[0].under.ComputeBounds(w.win)
			p, _ := w.tiles[0].root.ComputeBounds(w.win)
			if h := w.us.pic.Height(); h != callWindowOwnHeight || r.Y()+float32(h) > n.Y() || r.Y()+float32(h)+callOwnInset != p.Y()+p.Height() || r.X()+r.Width() > float32(w.win.Width()) {
				failf("ours %v %v %vx%v, the name at %v", r.X(), r.Y(), r.Width(), r.Height(), n.Y())
			}
			if len(w.tiles) != 1 {
				failf("%d tiles", len(w.tiles))
			}
		}),
		ownTestMirrored(t, "window", func(u *ui) *gtk.Picture { return windowTestOf(u).us.pic }),
		camDo("their camera off", func(u *ui) { b.emit(ownTestCall(func(c *model.Call) { c.VideoActive = false })) }),
		shown("ours stays", true),
		camDo("still asked for", func(u *ui) {
			if windowTestOf(u).videoTick == nil {
				failf("our camera is not polled")
			}
		}),
		camDo("our camera off", func(u *ui) {
			b.emit(ownTestCall(func(c *model.Call) { c.VideoActive, c.CameraOn = false, false }))
		}),
		shown("gone", false),
		camDo("nothing to ask for", func(u *ui) {
			if windowTestOf(u).videoTick != nil {
				failf("polling without a camera")
			}
			b.emit(ownTestCall(nil))
		}),
		shown("back", true),
		camDo("shut", func(u *ui) {
			p := windowTestOf(u).us.pic
			callCtlOf(u.c.host()).closeWindow()
			if p.Paintable() != nil {
				failf("the shut window keeps our last picture")
			}
		}),
		uiStep{"on the card again", func(u *ui) bool { s.every(callVideoPoll); return callTestOverlay(u).own.pic.Visible() }},
	)...)
}

// In a group call we are one of the tiles, on the card and in the window.
func TestCallOwnPictureGroup(t *testing.T) {
	b, s := ownTestSetup(t)
	with := func(mod func(*model.Call), people ...string) model.Call {
		c := windowTestCall(people...)
		c.CameraOn = true
		if mod != nil {
			mod(&c)
		}
		return c
	}
	card := func(name, want string) uiStep {
		return uiStep{name, func(u *ui) bool {
			s.every(callVideoPoll)
			got := ""
			for _, t := range callTestOverlay(u).people.tiles {
				if got += t.name.Text(); t.pic.Visible() {
					got += "+"
				}
				got += " "
			}
			return got == want
		}}
	}
	self := func(u *ui) *callTile {
		for _, t := range callTestOverlay(u).people.tiles {
			if t.id == callSelfID {
				return t
			}
		}
		failf("we have no tile")
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("only our camera", func(u *ui) { b.emit(with(nil, "a-")) }),
		card("no picture yet", "You "),
		camDo("a picture", func(u *ui) { b.film(ownTestFrame(640, 480)) }),
		card("us", "You+ "), sbStepPainted(3),
		camDo("small when alone", func(u *ui) {
			tile := self(u)
			if w, h := tile.root.Width(), tile.root.Height(); w != 96 || h != callOwnHeight {
				failf("%dx%d", w, h)
			}
			if tile.hand.Visible() || tile.voice.icon.Visible() {
				failf("a raised hand or a muted microphone")
			}
		}),
		ownTestMirrored(t, "tile", func(u *ui) *gtk.Picture { return self(u).pic }),
		camDo("others", func(u *ui) {
			for _, id := range []string{"a", "b"} {
				b.show(id, ownTestFrame(64, 48))
			}
			b.emit(with(func(c *model.Call) { c.Muted, c.HandRaised = true, true }, "a", "b"))
		}),
		card("we stay where we are", "You+ Person a+ Person b+ "), sbStepPainted(3),
		camDo("like the others", func(u *ui) {
			tiles := callTestOverlay(u).people.tiles
			if a, b := tiles[0].root.Width(), tiles[1].root.Width(); a != b {
				failf("our tile is %d wide, the next %d", a, b)
			}
			if !tiles[0].hand.Visible() || !tiles[0].voice.icon.Visible() {
				failf("our hand and microphone are not shown")
			}
			b.film(model.VideoFrame{})
		}),
		card("another camera opens", "You Person a+ Person b+ "),
		camDo("it films", func(u *ui) { b.film(ownTestFrame(640, 480)) }),
		card("and shows", "You+ Person a+ Person b+ "),
		windowTestOpen(),
		windowTestWait(s, "in the window", "[Person a] [Person b] [You]"),
		camDo("no corner", func(u *ui) {
			w := windowTestOf(u)
			if w.us.pic.Visible() || len(callTestOverlay(u).people.tiles) != 0 {
				failf("we are shown twice")
			}
			b.film(model.VideoFrame{})
		}),
		windowTestWait(s, "the camera changes", "[Person a] [Person b] (You · Starting video…)"),
		camDo("nothing comes", func(u *ui) { s.now = s.now.Add(callVideoLate) }),
		windowTestWait(s, "no picture", "[Person a] [Person b] (You · Can't show your video)"),
		camDo("it does after all", func(u *ui) { b.film(ownTestFrame(640, 480)) }),
		windowTestWait(s, "after all", "[Person a] [Person b] [You]"),
		ownTestMirrored(t, "window tile", func(u *ui) *gtk.Picture { return windowTestOf(u).tiles[2].pic }),
		camDo("off", func(u *ui) { b.emit(with(func(c *model.Call) { c.CameraOn = false }, "a", "b")) }),
		windowTestWait(s, "without us", "[Person a] [Person b]"),
		camDo("shut", func(u *ui) { callCtlOf(u.c.host()).closeWindow() }),
		card("the card without us", "Person a+ Person b+ "),
	)...)
}

// A backend that cannot show our camera changes nothing.
func TestCallOwnPictureNeedsService(t *testing.T) {
	b, s := windowTestSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("only our camera", func(u *ui) { b.emit(ownTestCall(func(c *model.Call) { c.VideoActive = false })) }),
		uiStep{"the note", func(u *ui) bool { return callTestOverlay(u).videoHint.Visible() }},
		camDo("nothing else", func(u *ui) {
			s.every(callVideoPoll)
			o := callTestOverlay(u)
			if o.own.pic.Visible() || o.videoTick != nil || callSelf(u.c.host(), o.call) != nil {
				failf("our picture without a backend that has it")
			}
			if f, seq := callPicture(u.c.host(), callSelfID); seq != 0 || f.Data != nil {
				failf("picture %d from nowhere", seq)
			}
		}),
	)...)
}
