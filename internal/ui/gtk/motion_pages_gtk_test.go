// GTK display tests of page and panel motion: full pages, the chat info
// navigation, the login/main switch, the toast and the call overlay (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// setAnimations sets gtk-enable-animations and returns the old value.
func setAnimations(on bool) bool {
	old := animationsEnabled()
	gtk.SettingsGetDefault().SetObjectProperty("gtk-enable-animations", on)
	return old
}

// stackSetTo reports whether s is set to transition kind for ms.
func stackSetTo(s *gtk.Stack, kind gtk.StackTransitionType, ms uint) bool {
	return s.TransitionType() == kind && s.TransitionDuration() == ms
}

// inStack reports whether w is a child of s.
func inStack(s *gtk.Stack, w gtk.Widgetter) bool {
	p := gtk.BaseWidget(w).Parent()
	return p != nil && sameObject(p, s)
}

// paintedCenterRed reports whether w's center pixel in win's next
// painted frame is mostly red (false when w paints nothing at all).
func paintedCenterRed(t *testing.T, win *gtk.Window, w gtk.Widgetter) bool {
	t.Helper()
	r, g, b, _, painted := paintedCenter(t, win, w)
	return painted && r > 0xc000 && g < 0x4000 && b < 0x4000
}

// colorCSS paints .motion-test-red red and .motion-test-blue blue.
func colorCSS(t *testing.T, w gtk.Widgetter) {
	prov := gtk.NewCSSProvider()
	prov.LoadFromString(".motion-test-red { background: #ff0000; } .motion-test-blue { background: #0000ff; }")
	d := gtk.BaseWidget(w).Display()
	gtk.StyleContextAddProviderForDisplay(d, prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	t.Cleanup(func() { gtk.StyleContextRemoveProviderForDisplay(d, prov) })
}

func colorBox(class string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.AddCSSClass(class)
	b.SetHExpand(true)
	b.SetVExpand(true)
	return b
}

// TestInfoNavPopSlidesOut: a popped sub-page is still painted as the pop
// starts (it slides out over the info page) and removed once it has.
// The control shows what removing it right after the switch did: the
// stack had no old page left to draw, so it vanished at once.
func TestInfoNavPopSlidesOut(t *testing.T) {
	testUI(t)
	n := newInfoNavStack(colorBox("motion-test-blue"))
	win := showInWindow(t, n.stack)
	colorCSS(t, win)
	sub := colorBox("motion-test-red")
	n.Push("Sub", sub, nil)
	if !stackSetTo(n.stack, gtk.StackTransitionTypeOverLeft, motionPage) || !n.stack.TransitionRunning() {
		t.Fatalf("push: %v %d running %v", n.stack.TransitionType(), n.stack.TransitionDuration(), n.stack.TransitionRunning())
	}
	pumpUntil(t, "pushed", func() bool { return !n.stack.TransitionRunning() })
	page := n.pages[1].widget
	if !gtk.BaseWidget(page).HasCSSClass(drawerPageClass) {
		t.Fatal("the sub-page slides over the info page without a background")
	}
	n.Pop()
	if !stackSetTo(n.stack, gtk.StackTransitionTypeUnderRight, motionExit(motionPage)) || !n.stack.TransitionRunning() {
		t.Fatalf("pop: %v %d running %v", n.stack.TransitionType(), n.stack.TransitionDuration(), n.stack.TransitionRunning())
	}
	if !inStack(n.stack, page) || !paintedCenterRed(t, win, n.stack) {
		t.Fatal("the popped page is not painted as the pop starts")
	}
	pumpUntil(t, "popped page removed", func() bool { return !inStack(n.stack, page) })
	if n.stack.TransitionRunning() || n.stack.VisibleChildName() != "info" || len(n.leavers.widgets) != 0 {
		t.Fatalf("after the pop: running %v visible %q", n.stack.TransitionRunning(), n.stack.VisibleChildName())
	}

	// Control: the old Pop (SlideRight, Remove right after the switch).
	s := gtk.NewStack()
	s.AddNamed(colorBox("motion-test-blue"), "info")
	old := colorBox("motion-test-red")
	s.AddNamed(old, "sub")
	s.SetVisibleChildName("sub")
	ctl := showInWindow(t, s)
	colorCSS(t, ctl)
	s.SetTransitionType(gtk.StackTransitionTypeSlideRight)
	s.SetTransitionDuration(160)
	s.SetVisibleChildName("info")
	s.Remove(old)
	if !s.TransitionRunning() {
		t.Fatal("control: no transition")
	}
	if paintedCenterRed(t, ctl, s) {
		t.Fatal("control: a removed page still painted")
	}
}

// TestInfoNavRapidPushPop: pushes and pops faster than the slides leave
// only the shown pages in the stack once they settle, each onPop runs
// once, and popAll empties the stack.
func TestInfoNavRapidPushPop(t *testing.T) {
	testUI(t)
	n := newInfoNavStack(gtk.NewLabel("info"))
	showInWindow(t, n.stack)
	pops := map[string]int{}
	push := func(name string) { n.Push(name, gtk.NewLabel(name), func() { pops[name]++ }) }
	push("a")
	n.Pop() // during the push
	push("b")
	push("c")
	n.Pop()
	push("d")
	if n.depth() != 2 || n.title[1] != "d" || pops["a"] != 1 || pops["c"] != 1 {
		t.Fatalf("depth %d titles %v pops %v", n.depth(), n.title, pops)
	}
	pumpUntil(t, "settled", func() bool { return !n.stack.TransitionRunning() && len(n.leavers.widgets) == 0 })
	if got := stackChildren(n.stack); got != 3 {
		t.Fatalf("%d stack pages, want 3", got)
	}
	n.popAll()
	if n.depth() != 0 || pops["b"] != 1 || pops["d"] != 1 {
		t.Fatalf("popAll: depth %d pops %v", n.depth(), pops)
	}
	pumpUntil(t, "popAll settled", func() bool { return stackChildren(n.stack) == 1 })
	for name, c := range pops {
		if c != 1 {
			t.Fatalf("onPop of %s ran %d times", name, c)
		}
	}
}

// TestInfoNavPopWithoutAnimations: with animations off a pop has no
// transition and the page goes at once.
func TestInfoNavPopWithoutAnimations(t *testing.T) {
	testUI(t)
	withoutAnimations(t)
	n := newInfoNavStack(gtk.NewLabel("info"))
	showInWindow(t, n.stack)
	n.Push("Sub", gtk.NewLabel("sub"), nil)
	page := n.pages[1].widget
	n.Pop()
	if inStack(n.stack, page) || n.stack.TransitionRunning() || len(n.leavers.widgets) != 0 {
		t.Fatal("popped page kept without animations")
	}
}

func stackChildren(s *gtk.Stack) int {
	n := 0
	for c := s.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		n++
	}
	return n
}

// TestStackLeavers: removal waits for the transition, goes at once on an
// unmapped stack, and a reclaimed widget is removed and targetable again.
func TestStackLeavers(t *testing.T) {
	testUI(t)
	// Unmapped: no transition, removed at once.
	s := gtk.NewStack()
	settles := 0
	l := newStackLeavers(s, func() { settles++ })
	a, b := gtk.NewLabel("a"), gtk.NewLabel("b")
	s.AddNamed(a, "a")
	s.AddNamed(b, "b")
	s.SetTransitionType(gtk.StackTransitionTypeUnderRight)
	s.SetVisibleChildName("a")
	l.leave(b)
	if inStack(s, b) || settles != 1 || !b.CanTarget() {
		t.Fatalf("unmapped: in stack %v settles %d", inStack(s, b), settles)
	}

	// Mapped: removed when the transition ends; not targetable meanwhile.
	s2 := gtk.NewStack()
	l2 := newStackLeavers(s2, nil)
	c, d := gtk.NewLabel("c"), gtk.NewLabel("d")
	s2.AddNamed(c, "c")
	s2.AddNamed(d, "d")
	s2.SetVisibleChildName("d")
	showInWindow(t, s2)
	s2.SetTransitionType(gtk.StackTransitionTypeUnderRight)
	s2.SetTransitionDuration(motionPage)
	s2.SetVisibleChildName("c")
	l2.leave(d)
	if !inStack(s2, d) || d.CanTarget() {
		t.Fatal("removed during the transition")
	}
	// Shown again before it went: removed now, targetable.
	l2.reclaim(d)
	if inStack(s2, d) || !d.CanTarget() || len(l2.widgets) != 0 {
		t.Fatal("reclaim")
	}
	l2.reclaim(d) // not leaving: nothing
	// Removed by someone else meanwhile: no error.
	e := gtk.NewLabel("e")
	s2.AddNamed(e, "e")
	s2.SetVisibleChildName("e")
	s2.SetVisibleChildName("c")
	l2.leave(e)
	s2.Remove(e)
	pumpUntil(t, "settled", func() bool { return len(l2.widgets) == 0 })
}

// TestFullPageOnRemoved: a closed page's OnRemoved runs once its body has
// left the layer (after OnClose, after the fade), at once when nothing
// animates (animations off, the layer unmapped), and never for a body
// shown again before it left.
func TestFullPageOnRemoved(t *testing.T) {
	testUI(t)
	var log []string
	page := func(id string, body gtk.Widgetter) FullPage {
		return FullPage{ID: id, Body: body, Fade: true,
			OnClose:   func() { log = append(log, "close "+id) },
			OnRemoved: func() { log = append(log, "removed "+id) }}
	}
	want := func(what string, entries ...string) {
		t.Helper()
		if !slices.Equal(log, entries) {
			t.Fatalf("%s: %q, want %q", what, log, entries)
		}
		log = nil
	}

	// Unmapped layer: no transition, removed at once.
	h := newPageHost()
	body := gtk.NewLabel("a")
	h.show(page("a", body))
	h.close("a")
	want("unmapped", "close a", "removed a")
	if inStack(h.layer, body) {
		t.Fatal("unmapped: body kept")
	}

	// Mapped: removed after the fade; OnRemoved runs then, once.
	h = newPageHost()
	h.layer.SetVisible(true) // as show does; hidden layers do not map
	showInWindow(t, h.layer)
	b := gtk.NewLabel("b")
	h.show(page("b", b))
	pumpUntil(t, "b shown", func() bool { return !h.layer.TransitionRunning() })
	h.close("b")
	want("closing", "close b")
	if animationsEnabled() && (!inStack(h.layer, b) || !h.layer.TransitionRunning()) {
		t.Fatal("b not fading out")
	}
	pumpUntil(t, "b removed", func() bool { return !inStack(h.layer, b) })
	want("faded", "removed b")
	pumpFor(50 * time.Millisecond)
	want("once")

	// Shown again while fading out: reclaimed, OnRemoved dropped; closing
	// it again runs only the new page's.
	h.layer.SetVisible(true)
	h.show(page("c", b))
	pumpUntil(t, "c shown", func() bool { return !h.layer.TransitionRunning() })
	h.close("c")
	h.show(page("c", b))
	if !inStack(h.layer, b) {
		t.Fatal("reclaimed body not shown")
	}
	pumpUntil(t, "c settled", func() bool { return !h.layer.TransitionRunning() && len(h.leavers.widgets) == 0 })
	want("reclaimed", "close c")
	h.close("c")
	pumpUntil(t, "c removed", func() bool { return !inStack(h.layer, b) })
	want("closed again", "close c", "removed c")

	// Animations off: removed at once.
	old := setAnimations(false)
	defer setAnimations(old)
	h.show(page("d", gtk.NewLabel("d")))
	h.close("d")
	want("no animations", "close d", "removed d")

	// A page without OnRemoved closes as before.
	h.show(FullPage{ID: "e", Body: gtk.NewLabel("e")})
	h.close("e")
	if len(h.leavers.widgets) != 0 {
		t.Fatal("e kept")
	}
}

// layerReplays reports whether the page layer carries an entrance
// animation class (the old CSS slide replayed on every map).
func layerReplays(u *ui) bool {
	return u.fullPages.layer.HasCSSClass("motion-in") || u.fullPages.layer.HasCSSClass("motion-again")
}

// TestFullPageMotion: every page opens sliding in from the right over
// what is below and closes sliding back out; the last page's close
// animates too and the layer hides only afterwards; a closed page's widget
// stays until it has slid out, and OnClose runs once, at the close.
func TestFullPageMotion(t *testing.T) {
	isolateExtensions(t)
	closes := map[string]int{}
	bodies := map[string]*gtk.Button{}
	page := func(id string) FullPage {
		if bodies[id] == nil {
			bodies[id] = gtk.NewButtonWithLabel(id)
		}
		return FullPage{ID: id, Body: bodies[id], OnClose: func() { closes[id]++ }}
	}
	layer := func(u *ui) *gtk.Stack { return u.fullPages.layer }
	settled := func(u *ui) bool { return !layer(u).TransitionRunning() && len(u.fullPages.leavers.widgets) == 0 }
	opening := func(u *ui, what string) {
		if !layer(u).Visible() || !layer(u).CanTarget() || !layer(u).TransitionRunning() ||
			!stackSetTo(layer(u), gtk.StackTransitionTypeOverLeft, motionPage) {
			failf("%s: visible %v target %v running %v %v %d", what, layer(u).Visible(), layer(u).CanTarget(),
				layer(u).TransitionRunning(), layer(u).TransitionType(), layer(u).TransitionDuration())
		}
	}
	closing := func(u *ui, what string) {
		if !layer(u).Visible() || !layer(u).TransitionRunning() ||
			!stackSetTo(layer(u), gtk.StackTransitionTypeUnderRight, motionExit(motionPage)) {
			failf("%s: visible %v running %v %v %d", what, layer(u).Visible(), layer(u).TransitionRunning(),
				layer(u).TransitionType(), layer(u).TransitionDuration())
		}
	}
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"first page slides in", func(u *ui) bool {
			if layer(u).Visible() || layer(u).VisibleChildName() != pageBase {
				failf("layer shown with no page")
			}
			u.c.Host().ShowPage(page("a"))
			opening(u, "first page")
			if layerReplays(u) {
				failf("CSS entrance on the layer")
			}
			return true
		}},
		patient(uiStep{"a open", settled}, 3),
		uiStep{"second page slides in; closed during its open", func(u *ui) bool {
			u.c.Host().ShowPage(page("b"))
			opening(u, "second page")
			u.c.Host().ClosePage("b")
			closing(u, "close b")
			if closes["b"] != 1 || u.fullPages.top() != "a" || !inStack(layer(u), bodies["b"]) || bodies["b"].CanTarget() {
				failf("close b: %v top %q", closes, u.fullPages.top())
			}
			return true
		}},
		patient(uiStep{"b removed after its slide", func(u *ui) bool { return settled(u) && !inStack(layer(u), bodies["b"]) }}, 3),
		uiStep{"last page slides out", func(u *ui) bool {
			bodies["a"].GrabFocus()
			u.c.Host().ClosePage("a")
			closing(u, "close a")
			if closes["a"] != 1 || layer(u).CanTarget() || !inStack(layer(u), bodies["a"]) {
				failf("close a: %v target %v", closes, layer(u).CanTarget())
			}
			// Keys no longer reach the closed page.
			if f := u.window.Focus(); f != nil && (sameObject(f, bodies["a"]) || gtk.BaseWidget(f).IsAncestor(bodies["a"])) {
				failf("focus left on the closed page")
			}
			return true
		}},
		patient(uiStep{"layer hidden after the slide", func(u *ui) bool { return !layer(u).Visible() }}, 3),
		uiStep{"a removed", func(u *ui) bool {
			if inStack(layer(u), bodies["a"]) || layer(u).VisibleChildName() != pageBase || len(u.fullPages.leavers.widgets) != 0 {
				failf("after the last close: visible %q", layer(u).VisibleChildName())
			}
			// Opening while the last page slides out keeps the layer up.
			u.c.Host().ShowPage(page("c"))
			return true
		}},
		patient(uiStep{"c open", settled}, 3),
		uiStep{"open while the last closes", func(u *ui) bool {
			u.c.Host().ClosePage("c")
			u.c.Host().ShowPage(page("d"))
			opening(u, "d over closing c")
			return true
		}},
		patient(uiStep{"d settled", settled}, 3),
		uiStep{"layer kept for d; same page again while it slides out", func(u *ui) bool {
			if !layer(u).Visible() || u.fullPages.top() != "d" || inStack(layer(u), bodies["c"]) {
				failf("d: visible %v top %q", layer(u).Visible(), u.fullPages.top())
			}
			u.c.Host().ClosePage("d")
			u.c.Host().ShowPage(page("d")) // its body is still sliding out
			if closes["d"] != 1 || u.fullPages.top() != "d" || !inStack(layer(u), bodies["d"]) || !bodies["d"].CanTarget() {
				failf("d again: %v", closes)
			}
			return true
		}},
		patient(uiStep{"d again settled", settled}, 3),
		uiStep{"d shown; no entrance on remap", func(u *ui) bool {
			if !inStack(layer(u), bodies["d"]) || layer(u).VisibleChildName() == pageBase {
				failf("re-shown page removed")
			}
			layer(u).SetVisible(false)
			layer(u).SetVisible(true)
			if layerReplays(u) || layer(u).TransitionRunning() {
				failf("the remap replayed an entrance")
			}
			u.fullPages.closeAll()
			return true
		}},
		patient(uiStep{"closeAll hides the layer", func(u *ui) bool { return !layer(u).Visible() && settled(u) }}, 3),
		uiStep{"animations off: no slide, removed at once", func(u *ui) bool {
			old := setAnimations(false)
			defer setAnimations(old)
			u.c.Host().ShowPage(page("e"))
			if layer(u).TransitionRunning() || !layer(u).Visible() || u.fullPages.top() != "e" {
				failf("open without animations")
			}
			u.c.Host().ClosePage("e")
			if layer(u).Visible() || inStack(layer(u), bodies["e"]) || closes["e"] != 1 {
				failf("close without animations: visible %v", layer(u).Visible())
			}
			return true
		}},
		uiStep{"OnClose once each", func(u *ui) bool {
			want := map[string]int{"a": 1, "b": 1, "c": 1, "d": 2, "e": 1}
			for id, n := range want {
				if closes[id] != n {
					failf("OnClose of %s ran %d times, want %d", id, closes[id], n)
				}
			}
			return true
		}},
	)...)
}

// TestFullPageFadeMotion: an overlay page crossfades in and out, and a
// page pushed over it still slides; closing each uses its own motion.
func TestFullPageFadeMotion(t *testing.T) {
	isolateExtensions(t)
	// Widgets are made in the steps: GTK is up only once runUISteps runs
	// (without a display it skips, and nothing may call GTK before that).
	var dialog, page *gtk.Button
	layer := func(u *ui) *gtk.Stack { return u.fullPages.layer }
	settled := func(u *ui) bool { return !layer(u).TransitionRunning() && len(u.fullPages.leavers.widgets) == 0 }
	want := func(u *ui, what string, kind gtk.StackTransitionType, ms uint) {
		if !stackSetTo(layer(u), kind, ms) {
			failf("%s: %v %d, want %v %d", what, layer(u).TransitionType(), layer(u).TransitionDuration(), kind, ms)
		}
	}
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"overlay fades in", func(u *ui) bool {
			dialog, page = gtk.NewButtonWithLabel("dialog"), gtk.NewButtonWithLabel("page")
			u.c.Host().ShowPage(FullPage{ID: "dlg", Body: dialog, Fade: true})
			want(u, "open overlay", gtk.StackTransitionTypeCrossfade, motionBase)
			return true
		}},
		patient(uiStep{"overlay open", settled}, 3),
		uiStep{"page over it slides", func(u *ui) bool {
			u.c.Host().ShowPage(FullPage{ID: "pg", Body: page})
			want(u, "open page", gtk.StackTransitionTypeOverLeft, motionPage)
			return true
		}},
		patient(uiStep{"page open", settled}, 3),
		uiStep{"page slides out", func(u *ui) bool {
			u.c.Host().ClosePage("pg")
			want(u, "close page", gtk.StackTransitionTypeUnderRight, motionExit(motionPage))
			return true
		}},
		patient(uiStep{"page gone", settled}, 3),
		uiStep{"overlay fades out", func(u *ui) bool {
			u.c.Host().ClosePage("dlg")
			want(u, "close overlay", gtk.StackTransitionTypeCrossfade, motionExit(motionBase))
			return true
		}},
		patient(uiStep{"layer hidden", func(u *ui) bool { return settled(u) && !layer(u).Visible() }}, 3),
	)...)
}

// TestAppMotion: login and the main page crossfade; each new toast
// replays its rise; the call overlay's device list uses the page pace.
func TestAppMotion(t *testing.T) {
	isolateExtensions(t)
	dir := t.TempDir()
	label := func(u *ui) gtk.Widgetter { return u.toastLabel }
	var rose, replayed bool
	var first bool
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"motion", func(u *ui) bool {
			if !stackSetTo(u.pages, gtk.StackTransitionTypeCrossfade, motionPage) {
				failf("login/main: %v %d", u.pages.TransitionType(), u.pages.TransitionDuration())
			}
			if u.toastBox.TransitionType() != gtk.RevealerTransitionTypeCrossfade || u.toastBox.TransitionDuration() != motionBase {
				failf("toast revealer %v %d", u.toastBox.TransitionType(), u.toastBox.TransitionDuration())
			}
			if u.toastLabel.HasCSSClass("motion-in") || u.toastLabel.HasCSSClass("motion-again") {
				failf("toast animated before any toast")
			}
			u.toast("one")
			first = u.toastLabel.HasCSSClass("motion-in")
			if first == u.toastLabel.HasCSSClass("motion-again") {
				failf("first toast: no single entrance class")
			}
			newCallOverlay(u.c.host())
			if o := callCtlOf(u.c.host()).overlay; o == nil || o.revealer.TransitionDuration() != motionPage {
				failf("call overlay devices duration")
			}
			return true
		}},
		uiStep{"toast shown", func(u *ui) bool { return u.toastLabel.Mapped() }},
		stepSettle("first rise", 300*time.Millisecond),
		uiStep{"second toast", func(u *ui) bool {
			u.toast("two")
			if u.toastLabel.HasCSSClass("motion-in") == first || !u.toastBox.RevealChild() {
				failf("second toast did not replay its rise")
			}
			return true
		}},
		// The control for the remap check below: the replayed rise paints.
		fadeWatch("second rise", label, 150*time.Millisecond, dir, &rose),
		uiStep{"second rise painted", func(*ui) bool {
			if !rose {
				failf("the second toast's rise did not paint a fade")
			}
			return true
		}},
		stepSettle("second rise", 300*time.Millisecond),
		// Remapping the toast (its label hidden and shown, the revealer
		// closed and opened again) does not replay the rise: only a new
		// toast does. The classes stay, and GTK does not restart their CSS
		// animation either.
		uiStep{"remap the label", func(u *ui) bool {
			u.toastLabel.SetVisible(false)
			u.toastLabel.SetVisible(true)
			u.toastBox.SetRevealChild(false)
			return true
		}},
		uiStep{"toast hidden", func(u *ui) bool { return !u.toastLabel.Mapped() }},
		uiStep{"reveal again", func(u *ui) bool {
			u.toastBox.SetRevealChild(true)
			return true
		}},
		uiStep{"toast remapped", func(u *ui) bool { return u.toastLabel.Mapped() }},
		fadeWatch("after the remap", label, 150*time.Millisecond, dir, &replayed),
		uiStep{"remap kept still", func(u *ui) bool {
			if u.toastLabel.HasCSSClass("motion-in") == first || replayed {
				failf("a remap replayed the toast (painted fade %v)", replayed)
			}
			return true
		}},
	)...)
}

// fadeWatch is a step sampling w's last painted center alpha on each
// call (each 20ms step) for d; it sets *faded when one was translucent:
// an entrance fading w in from opacity 0 was running.
func fadeWatch(name string, w func(u *ui) gtk.Widgetter, d time.Duration, dir string, faded *bool) uiStep {
	var start time.Time
	return uiStep{"watch " + name, func(u *ui) bool {
		if start.IsZero() {
			start = time.Now()
		}
		_, _, _, a, _, err := centerPixel(w(u), filepath.Join(dir, "w.png"))
		if err != nil {
			failf("%s: %v", name, err)
			return true
		}
		if a < 0xffff {
			*faded = true
		}
		return time.Since(start) >= d
	}}
}
