// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// The interactive states of the app's controls, checked on what they
// paint (css/base-focus.css): each control is rendered at rest, hovered,
// pressed, with the keyboard focus and disabled, in the real UI, in the
// dark and the light theme.
//
//	W4L_STATE_SHEETS=dir  also writes every render to dir (one PNG per
//	                      control and state) for a contact sheet
//	W4L_CSS_DEV=dir       runs against the CSS files in dir instead of
//	                      the embedded stylesheet (no rebuild per edit)

// States in render order.
const (
	stRest = iota
	stHover
	stPressed
	stShortcut // GTK still reports :focus-visible after Ctrl+A
	stFocus
	stDisabled
	stOpen // a menu button while its menu is open (:checked)
	stCount
)

var stateNames = [stCount]string{"rest", "hover", "pressed", "shortcut", "focus", "disabled", "open"}

// Where a control shows the keyboard focus.
const (
	ringNone   = ""       // not checked
	ringInside = "inside" // a ring just inside the control's edge
	ringAround = "around" // a ring outside the control, across a gap (accent-filled controls)
	ringFill   = "fill"   // a highlighted row without a ring
)

// stateTarget is one control and what its states must show.
type stateTarget struct {
	name  string
	find  func(u *ui) gtk.Widgetter
	ring  string // how the focus shows
	round bool   // the ring is round: nothing of it in the corners of the control's box
	hover bool   // hovering changes the look
	press bool   // pressing changes the hovered look
	dim   bool   // disabling dims the control
	open  bool   // a menu button: it keeps the hovered look while its menu is open
	kept  bool   // a selected control: pressing leaves its selected fill
}

// stateShot holds a control's renders: the control's box grown by
// stateMargin on each side, clipped to the rendered ancestor.
type stateShot struct {
	img [stCount]*image.NRGBA
	box image.Rectangle // the control's box in the renders
}

const stateMargin = 8

// nthMapped is the n-th shown widget under the window's surface that
// matches key, in tree order (nil = none). key is a CSS class, a node
// name, or "name.class" for both.
func nthMapped(key string, n int) func(u *ui) gtk.Widgetter {
	node, class, both := strings.Cut(key, ".")
	match := func(w *gtk.Widget) bool {
		if both {
			return w.CSSName() == node && w.HasCSSClass(class)
		}
		return w.HasCSSClass(key) || w.CSSName() == key
	}
	return func(u *ui) gtk.Widgetter {
		var out gtk.Widgetter
		seen := 0
		var walk func(w gtk.Widgetter) bool
		walk = func(w gtk.Widgetter) bool {
			for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				cw := gtk.BaseWidget(c)
				if !cw.Mapped() {
					continue
				}
				if match(cw) {
					if seen == n {
						out = c
						return true
					}
					seen++
				}
				if walk(c) {
					return true
				}
			}
			return false
		}
		walk(u.surface)
		return out
	}
}

// buttonIn is the button node inside the menu button or drop-down that
// find returns (the node the CSS states apply to).
func buttonIn(find func(u *ui) gtk.Widgetter) func(u *ui) gtk.Widgetter {
	return func(u *ui) gtk.Widgetter {
		w := find(u)
		if w == nil {
			return nil
		}
		if b := findCSS(w, "button"); b != nil {
			return b
		}
		return w
	}
}

// listRow is the n-th row of the first shown list with CSS class list.
func listRow(list string, n int) func(u *ui) gtk.Widgetter {
	return func(u *ui) gtk.Widgetter {
		l := nthMapped(list, 0)(u)
		if l == nil {
			return nil
		}
		c := gtk.BaseWidget(l).FirstChild()
		for i := 0; i < n && c != nil; i++ {
			c = gtk.BaseWidget(c).NextSibling()
		}
		return c
	}
}

// insensitiveOwner is w or its nearest ancestor that was made
// insensitive itself (nil = all sensitive): the widget whose flag makes
// w disabled.
func insensitiveOwner(w *gtk.Widget) *gtk.Widget {
	for c := w; c != nil; {
		if !c.Sensitive() {
			return c
		}
		p := c.Parent()
		if p == nil {
			return nil
		}
		c = gtk.BaseWidget(p)
	}
	return nil
}

// renderAround renders w with stateMargin of its surroundings: an
// ancestor that has that much room around w is rendered and cropped (a
// ring outside the control is part of the picture). The ancestor has no
// padding or border of its own: saveWidgetPNG fits a widget's whole box
// into its content size, which would scale and shift the picture.
func renderAround(w *gtk.Widget, path string) (*image.NRGBA, image.Rectangle, error) {
	plain := func(r *gtk.Widget) bool {
		b, ok := r.ComputeBounds(r)
		return ok && b.X() == 0 && b.Y() == 0 && int(b.Width()) == r.Width() && int(b.Height()) == r.Height()
	}
	roomy := func(r *gtk.Widget) bool {
		b, ok := w.ComputeBounds(r)
		return ok && b.X() >= stateMargin && b.Y() >= stateMargin &&
			float32(r.Width())-b.X()-b.Width() >= stateMargin && float32(r.Height())-b.Y()-b.Height() >= stateMargin
	}
	root := w
	var fallback *gtk.Widget // a plain ancestor without the room
	for i := 0; i < 24; i++ {
		if n := root.Native(); n != nil && sameObject(n, root) {
			break // a popover (or the window): its parent is in another surface
		}
		p := root.Parent()
		if p == nil {
			break
		}
		root = gtk.BaseWidget(p)
		if plain(root) {
			fallback = root
			if roomy(root) {
				break
			}
		}
	}
	if !plain(root) && fallback != nil {
		root = fallback
	}
	b, ok := w.ComputeBounds(root)
	rb, ok2 := root.ComputeBounds(root)
	if !ok || !ok2 || rb.Width() <= 0 || rb.Height() <= 0 {
		return nil, image.Rectangle{}, fmt.Errorf("no bounds")
	}
	if err := saveWidgetPNG(root, root.Width(), root.Height(), path); err != nil {
		return nil, image.Rectangle{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, image.Rectangle{}, err
	}
	// The picture shows root's whole box (rb) in root's content size: a
	// root with padding (a popover) is shifted and slightly scaled.
	sx, sy := float32(root.Width())/rb.Width(), float32(root.Height())/rb.Height()
	box := image.Rect(int((b.X()-rb.X())*sx), int((b.Y()-rb.Y())*sy),
		int((b.X()-rb.X()+b.Width())*sx+0.5), int((b.Y()-rb.Y()+b.Height())*sy+0.5))
	crop := box.Inset(-stateMargin).Intersect(src.Bounds())
	out := image.NewNRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(out, out.Bounds(), src, crop.Min, draw.Src)
	return out, box.Sub(crop.Min), nil
}

// wanted reports whether state st of tg is rendered: the states its
// checks compare.
func (tg stateTarget) wanted(st int) bool {
	switch st {
	case stHover:
		return tg.hover || tg.press
	case stPressed:
		return tg.press || tg.kept
	case stShortcut:
		return tg.ring == ringInside || tg.ring == ringAround
	case stFocus:
		return tg.ring != ringNone
	case stDisabled:
		return tg.dim
	case stOpen:
		return tg.open
	}
	return true
}

// stepsStateShots renders every target in the states it is checked in
// into shots (by target name), one step per target. A target that is
// not on screen fails the test.
func stepsStateShots(t *testing.T, label string, targets []stateTarget, shots map[string]*stateShot) []uiStep {
	dir := t.TempDir()
	sheets := os.Getenv("W4L_STATE_SHEETS")
	flags := func(state int) gtk.StateFlags {
		switch state {
		case stHover:
			return gtk.StateFlagPrelight
		case stPressed:
			return gtk.StateFlagPrelight | gtk.StateFlagActive
		case stShortcut, stFocus:
			return gtk.StateFlagFocused | gtk.StateFlagFocusVisible | gtk.StateFlagFocusWithin
		case stOpen:
			return gtk.StateFlagChecked
		}
		return 0
	}
	var out []uiStep
	var note func(uint)
	for _, tg := range targets {
		si := 0
		applied := false
		frames, at := 0, 0
		hooked := false
		var enabledFor *gtk.Widget // made sensitive while the target is rendered
		out = append(out, uiStep{"render " + label + " " + tg.name, func(u *ui) bool {
			fc := gdk.BaseFrameClock(u.window.FrameClock())
			if !hooked {
				hooked = true
				fc.ConnectAfterPaint(func() { frames++ })
			}
			fc.RequestPhase(gdk.FrameClockPhaseAfterPaint)
			for si < stCount && !tg.wanted(si) {
				si++
			}
			found := tg.find(u)
			if found == nil {
				failf("%s: control %q is not on screen", label, tg.name)
				return true
			}
			w := gtk.BaseWidget(found)
			if si == stCount {
				if enabledFor != nil {
					enabledFor.SetSensitive(false)
					enabledFor = nil
				}
				return true
			}
			if !applied {
				if si == stRest {
					// A control the fake backend leaves disabled is rendered
					// enabled first.
					if enabledFor = insensitiveOwner(w); enabledFor != nil {
						enabledFor.SetSensitive(true)
					}
				}
				// Same GTK flags for both. Only the kind of input changes.
				if note == nil {
					note = focusInputFor(&u.window.Window)
				}
				switch si {
				case stShortcut:
					note(gdk.KEY_a)
				case stFocus:
					note(gdk.KEY_Down)
				}
				if si == stDisabled {
					w.SetSensitive(false)
				} else if fl := flags(si); fl != 0 {
					w.SetStateFlags(fl, false)
				}
				applied, at = true, frames
				return false
			}
			if frames < at+2 {
				return false // the restyle is painted with the next frames
			}
			img, box, err := renderAround(w, filepath.Join(dir, "s.png"))
			if err != nil {
				failf("%s: render %s %s: %v", label, tg.name, stateNames[si], err)
				return true
			}
			shot := shots[tg.name]
			if shot == nil {
				shot = &stateShot{}
				shots[tg.name] = shot
			}
			shot.img[si], shot.box = img, box
			if sheets != "" {
				savePNG(filepath.Join(sheets, fmt.Sprintf("%s__%s__%d-%s.png", label, tg.name, si, stateNames[si])), img)
			}
			if si == stDisabled {
				w.SetSensitive(true)
			} else if fl := flags(si); fl != 0 {
				w.UnsetStateFlags(fl)
			}
			applied = false
			si++
			return false
		}})
	}
	return out
}

// savePNG writes img to path (for the contact sheets; errors only lose
// the sheet).
func savePNG(path string, img image.Image) {
	if f, err := os.Create(path); err == nil {
		_ = png.Encode(f, img)
		f.Close()
	}
}

// --- what the pixels say -------------------------------------------------

// pixel is the colour at (x, y) over a mid-grey ground: a render of a
// widget without a background of its own is transparent around it.
func pixel(img *image.NRGBA, x, y int) (r, g, b int) {
	c := img.NRGBAAt(x, y)
	over := func(v uint8) int { return (int(v)*int(c.A) + 128*(255-int(c.A))) / 255 }
	return over(c.R), over(c.G), over(c.B)
}

// isAccent reports whether a colour is the accent green, pure or blended
// into a neutral background: green clearly above red and blue.
func isAccent(r, g, b int) bool { return g-r >= 18 && g-b >= 10 }

// isStockBlue reports whether a colour is the theme's selection and
// focus blue (#15539e, #3584e4), pure or blended into a background: blue
// far above red and well above green (the app's slate greys are not).
func isStockBlue(r, g, b int) bool { return b-r >= 45 && b-g >= 22 }

// changed is the pixels that differ visibly between two renders of the
// same size.
func changed(a, b *image.NRGBA) []image.Point {
	var out []image.Point
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return nil
	}
	for y := 0; y < a.Bounds().Dy(); y++ {
		for x := 0; x < a.Bounds().Dx(); x++ {
			r1, g1, b1 := pixel(a, x, y)
			r2, g2, b2 := pixel(b, x, y)
			if abs(r1-r2)+abs(g1-g2)+abs(b1-b2) > 18 {
				out = append(out, image.Pt(x, y))
			}
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// contrast is how far the pixels of the control's box go from the box's
// most common colour (its own background), as the largest channel
// difference: how much the control's icon or text stands out.
func contrast(img *image.NRGBA, box image.Rectangle) int {
	box = box.Intersect(img.Bounds())
	count := map[[3]int]int{}
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			r, g, b := pixel(img, x, y)
			count[[3]int{r / 4, g / 4, b / 4}]++
		}
	}
	var ground [3]int
	most := 0
	for c, n := range count {
		if n > most {
			most, ground = n, [3]int{c[0]*4 + 2, c[1]*4 + 2, c[2]*4 + 2}
		}
	}
	far := 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			r, g, b := pixel(img, x, y)
			far = max(far, abs(r-ground[0]), abs(g-ground[1]), abs(b-ground[2]))
		}
	}
	return far
}

// checkStates compares a target's renders with what it must show and
// returns the problems.
func checkStates(tg stateTarget, s *stateShot) []string {
	var bad []string
	fail := func(format string, args ...any) { bad = append(bad, tg.name+": "+fmt.Sprintf(format, args...)) }
	if s == nil || s.img[stRest] == nil {
		return []string{tg.name + ": not rendered"}
	}
	rest := s.img[stRest]

	// No state paints the theme's blue.
	for st := stRest; st < stCount; st++ {
		if s.img[st] == nil {
			continue
		}
		blue := 0
		for _, p := range changed(rest, s.img[st]) {
			// Turned blue: an avatar's own blue shifts with the row behind it.
			if isStockBlue(pixel(s.img[st], p.X, p.Y)) && !isStockBlue(pixel(rest, p.X, p.Y)) {
				blue++
			}
		}
		if blue > 3 {
			fail("%s paints %d pixels in the theme's blue", stateNames[st], blue)
		}
	}

	if img := s.img[stShortcut]; img != nil {
		green := 0
		for _, p := range changed(rest, img) {
			if isAccent(pixel(img, p.X, p.Y)) && !isAccent(pixel(rest, p.X, p.Y)) {
				green++
			}
		}
		if green >= 24 {
			fail("Ctrl+A paints %d new accent pixels", green)
		}
	}
	if tg.ring != ringNone {
		diff := changed(rest, s.img[stFocus])
		var ring []image.Point
		for _, p := range diff {
			if isAccent(pixel(s.img[stFocus], p.X, p.Y)) {
				ring = append(ring, p)
			}
		}
		switch tg.ring {
		case ringFill:
			if len(diff) < 60 {
				fail("the keyboard focus changes %d pixels: no highlight", len(diff))
			}
			if len(ring)*10 > len(diff) {
				fail("the keyboard focus paints %d accent pixels of %d changed: a ring on a highlighted row", len(ring), len(diff))
			}
		default:
			if len(ring) < 24 {
				fail("the keyboard focus paints %d accent pixels (%d changed): no accent ring", len(ring), len(diff))
				break
			}
			bb := image.Rectangle{Min: ring[0], Max: ring[0].Add(image.Pt(1, 1))}
			for _, p := range ring {
				bb = bb.Union(image.Rectangle{Min: p, Max: p.Add(image.Pt(1, 1))})
			}
			in := 3 // an inside ring starts at most this far inside the box
			if tg.ring == ringAround {
				// Outside the box on every side, by the same amount: a ring
				// clipped on one side would not be.
				l, tp := s.box.Min.X-bb.Min.X, s.box.Min.Y-bb.Min.Y
				r, bt := bb.Max.X-s.box.Max.X, bb.Max.Y-s.box.Max.Y
				if l < 2 || tp < 2 || r < 2 || bt < 2 || abs(l-r) > 1 || abs(tp-bt) > 1 {
					fail("the ring is not around the control on every side: %d left, %d top, %d right, %d bottom px outside its box", l, tp, r, bt)
				}
			} else if bb.Min.X > s.box.Min.X+in || bb.Min.Y > s.box.Min.Y+in || bb.Max.X < s.box.Max.X-in || bb.Max.Y < s.box.Max.Y-in {
				fail("the ring %v does not follow the control's edge %v (clipped or not the control's shape)", bb, s.box)
			} else if !bb.In(s.box.Inset(-1)) {
				fail("the ring %v goes outside the control %v", bb, s.box)
			}
			if tg.round {
				corners := 0
				for _, p := range ring {
					dx := min(p.X-bb.Min.X, bb.Max.X-1-p.X)
					dy := min(p.Y-bb.Min.Y, bb.Max.Y-1-p.Y)
					if dx+dy <= 4 { // within the corner of the ring's own box
						corners++
					}
				}
				if corners > 0 {
					fail("the ring has %d pixels in the corners of its box: not round", corners)
				}
			}
		}
	}
	if tg.hover {
		if n := len(changed(rest, s.img[stHover])); n < 40 {
			fail("hovering changes %d pixels: no hover feedback", n)
		}
	}
	if tg.press {
		if n := len(changed(s.img[stHover], s.img[stPressed])); n < 40 {
			fail("pressing changes %d pixels of the hovered look: no pressed feedback", n)
		}
	}
	if tg.kept {
		if n := len(changed(rest, s.img[stPressed])); n >= 40 {
			fail("pressing changes %d pixels of a selected control: it loses its selected fill", n)
		}
	}
	if tg.open {
		if n := len(changed(rest, s.img[stOpen])); n < 40 {
			fail("with its menu open it changes %d pixels: no feedback", n)
		}
	}
	if tg.dim {
		on, off := contrast(rest, s.box), contrast(s.img[stDisabled], s.box)
		if on < 30 || off*10 > on*7 {
			fail("disabled its content stands out by %d against %d enabled: not dimmed", off, on)
		}
	}
	return bad
}

// stateCase is one UI state and the controls checked in it.
type stateCase struct {
	show    string           // screenshot state ("" = as is)
	prepare func(u *ui) bool // polled until true, after show
	after   func(u *ui)      // tidies up what prepare opened
	targets []stateTarget
}

// menuOpen opens the menu of the shown menu button matching button (see
// nthMapped) and reports whether a widget matching item is on screen.
// Its popover does not grab the input (no key or click opened it).
func menuOpen(button, item string) func(u *ui) bool {
	return func(u *ui) bool {
		if nthMapped(item, 0)(u) != nil {
			return true
		}
		w := nthMapped(button, 0)(u)
		if w == nil {
			return false
		}
		if mb, ok := gtk.BaseWidget(w).Cast().(*gtk.MenuButton); ok && !mb.Active() {
			if pop := mb.Popover(); pop != nil {
				pop.SetAutohide(false)
			}
			mb.Popup()
		}
		return false
	}
}

// menuClose closes the menu menuOpen opened.
func menuClose(button string) func(u *ui) {
	return func(u *ui) {
		if w := nthMapped(button, 0)(u); w != nil {
			if mb, ok := gtk.BaseWidget(w).Cast().(*gtk.MenuButton); ok {
				mb.Popdown()
			}
		}
	}
}

// runStateCases renders and checks the cases of one fake scenario in one
// theme.
func runStateCases(t *testing.T, scenario, theme string, cases []stateCase) {
	testUI(t)
	noAnimations(t) // a state is rendered as it settles, not mid-transition
	var parts []any
	var checks []func() []string
	parts = append(parts, patient(stepLoaded, 3))
	for i, c := range cases {
		label := fmt.Sprintf("%s-%s-%d", scenario, theme, i)
		if c.show != "" {
			parts = append(parts, stepShow(c.show))
			label = fmt.Sprintf("%s-%s-%s", scenario, theme, c.show)
		}
		if c.prepare != nil {
			parts = append(parts, uiStep{"prepare " + label, c.prepare})
		}
		shots := map[string]*stateShot{}
		parts = append(parts, stepsStateShots(t, label, c.targets, shots),
			uiStep{"tidy up " + label, func(u *ui) bool {
				if c.after != nil {
					c.after(u)
				}
				u.fullPages.closeAll()
				u.c.host().CloseSidePanel("")
				return true
			}})
		checks = append(checks, func() []string {
			var bad []string
			for _, tg := range c.targets {
				for _, b := range checkStates(tg, shots[tg.name]) {
					bad = append(bad, label+" "+b)
				}
			}
			return bad
		})
	}
	opts := Options{Theme: theme, CSSDevDir: os.Getenv("W4L_CSS_DEV")}
	if scenario == "m5" {
		opts.Width, opts.Height = 1100, 1024 // Keep the Block row in the contact panel's viewport.
	}
	runUISteps(t, newFakeScenario(t, scenario), opts, steps(parts...)...)
	var bad []string
	for _, c := range checks {
		bad = append(bad, c()...)
	}
	if len(bad) > 0 {
		t.Errorf("%d problems:\n  %s", len(bad), strings.Join(bad, "\n  "))
	}
}

// Every control shows the keyboard focus as the accent ring in its own
// shape (never the theme's blue, round on round buttons, around
// accent-filled ones, a background on menu and archive rows), gives hover and
// pressed feedback like its siblings, and is dimmed when disabled.
func TestInteractiveStates(t *testing.T) {
	m5 := []stateCase{
		{prepare: func(u *ui) bool {
			if u.chatView.ChatID() != fake.M5GroupID || !u.chatView.Loaded() {
				u.sidebar.Select(fake.M5GroupID)
				return false
			}
			return true
		}, targets: []stateTarget{
			{name: "rail tab", find: nthMapped("sidebar-tab", 1), ring: ringInside, round: true, hover: true, press: true},
			{name: "rail tab (open, badge)", find: nthMapped("sidebar-tab", 0), ring: ringInside, round: true, kept: true},
			{name: "sidebar menu button", find: buttonIn(nthMapped("header-button", 0)), ring: ringInside, round: true, hover: true, press: true, dim: true, open: true},
			{name: "new chat button", find: func(u *ui) gtk.Widgetter { return u.sidebar.newChat }, ring: ringAround, round: true, hover: true, press: true, dim: true},
			{name: "filter chip", find: nthMapped("folder-chip", 1), ring: ringInside, hover: true, press: true},
			{name: "filter chip (active)", find: nthMapped("folder-chip", 0), ring: ringInside, kept: true},
			{name: "more filters button", find: buttonIn(nthMapped("folder-more", 0)), ring: ringInside, hover: true, press: true},
			{name: "Archived row", find: nthMapped("archived-entry", 0), ring: ringFill, hover: true, press: true},
			{name: "chat row", find: listRow("chat-list", 1), ring: ringInside, hover: true, press: true},
			{name: "chat header button", find: nthMapped("header-action", 0), ring: ringInside, hover: true, press: true, dim: true},
			{name: "attach button", find: buttonIn(nthMapped("composer-attach", 0)), ring: ringInside, round: true, hover: true, press: true, dim: true, open: true},
			{name: "emoji button", find: nthMapped("composer-emoji", 0), ring: ringInside, round: true, hover: true, press: true, dim: true},
			{name: "mic button", find: nthMapped("composer-action", 0), ring: ringInside, round: true, hover: true, press: true, dim: true},
			{name: "message list", find: nthMapped("chat-scroll", 0), ring: ringInside},
		}},
		{prepare: func(u *ui) bool {
			u.sidebar.ShowArchived(true)
			return u.sidebar.archivedHeader.Mapped()
		}, after: func(u *ui) { u.sidebar.ShowArchived(false) }, targets: []stateTarget{
			{name: "Archived back row", find: nthMapped("archived-header", 0), ring: ringFill, hover: true, press: true},
		}},
		{show: "m5-info-contact", targets: []stateTarget{
			{name: "panel close button", find: nthMapped("button.header-button", 0), ring: ringInside, round: true, hover: true, press: true, dim: true},
			{name: "info row", find: nthMapped("info-row-button", 0), ring: ringInside, hover: true, press: true},
			{name: "mute switch", find: nthMapped("switch", 0), ring: ringAround},
			{name: "block row", find: nthMapped("info-block-contact", 0), ring: ringInside, hover: true, press: true},
		}},
		{show: "m5-info-exit-dialog", targets: []stateTarget{
			{name: "dialog Cancel", find: nthMapped("info-dialog-cancel", 0), ring: ringInside, hover: true, press: true, dim: true},
			{name: "dialog Exit group", find: nthMapped("info-dialog-confirm", 0), ring: ringAround, hover: true, press: true, dim: true},
		}},
		{show: "settings-general", targets: []stateTarget{
			{name: "Settings back", find: nthMapped("settings-back", 0), ring: ringInside, hover: true, press: true},
			{name: "Settings row", find: listRow("settings-list", 1), ring: ringInside, hover: true, press: true},
			{name: "Settings switch", find: nthMapped("switch", 0), ring: ringAround},
			{name: "Settings drop-down", find: buttonIn(nthMapped("settings-dropdown-button", 0)), ring: ringInside, hover: true, press: true, dim: true},
		}},
		{show: "settings-help", targets: []stateTarget{
			{name: "Settings link", find: nthMapped("button.settings-link", 0), ring: ringInside, hover: true, press: true},
		}},
		{prepare: menuOpen("menubutton.folder-more", "button.folder-option"), after: menuClose("menubutton.folder-more"), targets: []stateTarget{
			{name: "folder menu item", find: nthMapped("button.folder-option", 1), ring: ringFill, hover: true, press: true},
			{name: "folder menu item (active)", find: nthMapped("button.folder-option", 0), kept: true},
		}},
		{prepare: func(u *ui) bool {
			if nthMapped("modelbutton", 0)(u) != nil {
				return true
			}
			if !u.sidebar.menu.popover.IsVisible() {
				u.sidebar.menu.popover.SetAutohide(false) // no input serial for a grab
				u.sidebar.OpenMenu(fake.M5GroupID)
			}
			return false
		}, after: func(u *ui) { u.sidebar.menu.popover.Popdown() }, targets: []stateTarget{
			{name: "chat menu item", find: nthMapped("modelbutton", 0), ring: ringFill, hover: true, press: true},
		}},
		{show: "m5-status-text", targets: []stateTarget{
			{name: "status viewer close", find: nthMapped("button.story-close", 0), ring: ringInside, hover: true},
		}},
		{prepare: func(u *ui) bool {
			u.sidebar.ShowTab(callsTabID)
			return u.sidebar.CurrentTab() == callsTabID && nthMapped("calls-action-button", 2)(u) != nil
		}, targets: []stateTarget{
			{name: "Calls menu button", find: buttonIn(nthMapped("header-button", 0)), ring: ringInside, round: true, hover: true, press: true, dim: true},
			{name: "New call button", find: nthMapped("calls-green", 0), ring: ringAround, round: true, hover: true, press: true, dim: true},
			{name: "Start call", find: nthMapped("calls-action-button", 0), ring: ringAround, hover: true, press: true, dim: true},
			{name: "New call link", find: nthMapped("calls-action-button", 1), ring: ringInside, hover: true, press: true, dim: true},
			{name: "Call a number", find: nthMapped("calls-action-button", 2), ring: ringInside, hover: true, press: true, dim: true},
		}},
	}
	m3 := []stateCase{
		{show: "m3-delete", targets: []stateTarget{
			{name: "Delete for everyone", find: nthMapped("msg-delete-button", 0), ring: ringInside, hover: true, press: true, dim: true},
			{name: "delete Cancel", find: nthMapped("msg-delete-button", 2), ring: ringInside, hover: true, press: true, dim: true},
		}},
		{show: "m3-menu", targets: []stateTarget{
			{name: "message menu item", find: nthMapped("button.msg-action", 0), ring: ringFill, hover: true, press: true},
		}},
	}
	m4 := []stateCase{
		{show: "lightbox", targets: []stateTarget{
			{name: "lightbox close", find: nthMapped("button.lightbox-close", 0), ring: ringAround, round: true},
		}},
		{show: "attach-menu", targets: []stateTarget{
			{name: "attach menu item", find: nthMapped("button.msg-action", 0), ring: ringFill, hover: true, press: true},
		}},
	}
	m6 := []stateCase{
		{show: "poll-dialog", targets: []stateTarget{
			{name: "poll emoji button", find: nthMapped("poll-dialog-emoji", 0), ring: ringInside, round: true},
			{name: "poll check box", find: nthMapped("checkbutton", 0), ring: ringInside},
			{name: "poll Cancel", find: nthMapped("poll-dialog-cancel", 0), ring: ringInside, hover: true, press: true, dim: true},
			{name: "poll Send", find: nthMapped("poll-dialog-send", 0), ring: ringAround, hover: true, press: true, dim: true},
		}},
	}
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme+"/m5", func(t *testing.T) { runStateCases(t, "m5", theme, m5) })
		t.Run(theme+"/m3", func(t *testing.T) { runStateCases(t, "m3", theme, m3) })
		t.Run(theme+"/m4", func(t *testing.T) { runStateCases(t, "m4", theme, m4) })
		t.Run(theme+"/m6", func(t *testing.T) { runStateCases(t, "m6", theme, m6) })
	}
}
