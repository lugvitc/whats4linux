package gtkui

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestPortalScheme(t *testing.T) {
	for v, want := range map[uint32]int{
		portalNoPreference: schemeDefault,
		portalPreferDark:   schemeDark,
		portalPreferLight:  schemeLight,
		3:                  schemeDefault,
		1 << 31:            schemeDefault,
	} {
		if got := portalScheme(v); got != want {
			t.Errorf("portalScheme(%d) = %d, want %d", v, got, want)
		}
	}
	// End to end with resolveDark: only "prefer dark" is dark in system mode.
	if !resolveDark("system", portalScheme(portalPreferDark)) || resolveDark("system", portalScheme(portalPreferLight)) ||
		resolveDark("system", portalScheme(portalNoPreference)) {
		t.Fatal("portal scheme does not drive system mode")
	}
}

func TestPortalValue(t *testing.T) {
	for _, c := range []struct {
		in   any
		want uint32
		ok   bool
	}{
		{uint32(1), 1, true},
		{dbus.MakeVariant(uint32(2)), 2, true},
		{dbus.MakeVariant(dbus.MakeVariant(uint32(1))), 1, true}, // Settings.Read
		{int32(1), 1, true},
		{int32(-1), 0, false},
		{"dark", 0, false},
		{nil, 0, false},
		{dbus.MakeVariant(dbus.MakeVariant(dbus.MakeVariant(dbus.MakeVariant(dbus.MakeVariant(uint32(1)))))), 0, false},
	} {
		got, err := portalValue(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("portalValue(%v) = %d, %v; want %d ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
}

func TestSettingChanged(t *testing.T) {
	sig := func(name string, body ...any) *dbus.Signal { return &dbus.Signal{Name: name, Body: body} }
	const member = portalSettings + ".SettingChanged"
	if v, ok := settingChanged(sig(member, portalNamespace, portalKey, dbus.MakeVariant(uint32(1)))); !ok || v != 1 {
		t.Fatalf("color-scheme change = %d %v", v, ok)
	}
	for _, s := range []*dbus.Signal{
		nil,
		sig("org.example.Other", portalNamespace, portalKey, dbus.MakeVariant(uint32(1))),
		sig(member, "org.gnome.desktop.interface", portalKey, dbus.MakeVariant(uint32(1))),
		sig(member, portalNamespace, "accent-color", dbus.MakeVariant(uint32(1))),
		sig(member, portalNamespace, portalKey),
		sig(member, portalNamespace, portalKey, dbus.MakeVariant("x")),
	} {
		if _, ok := settingChanged(s); ok {
			t.Errorf("settingChanged(%+v) accepted", s)
		}
	}
}

// fakePortal is a colorSchemeSource driven by the test.
type fakePortal struct {
	mu       sync.Mutex
	value    uint32
	readErr  error
	watchErr error
	fn       func(uint32)
	closed   int
}

func (p *fakePortal) read() (uint32, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.value, p.readErr
}

func (p *fakePortal) watch(fn func(uint32)) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.watchErr != nil {
		return p.watchErr
	}
	p.fn = fn
	return nil
}

func (p *fakePortal) close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed++
	p.fn = nil
	return nil
}

func (p *fakePortal) change(v uint32) {
	p.mu.Lock()
	fn := p.fn
	p.mu.Unlock()
	if fn != nil {
		fn(v)
	}
}

func (p *fakePortal) closes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *fakePortal) watching() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fn != nil
}

// mainQueue stands in for the GTK main loop: post queues, the test runs.
type mainQueue chan func()

func (q mainQueue) post(f func()) { q <- f }

func (q mainQueue) next(t *testing.T) {
	t.Helper()
	select {
	case f := <-q:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("nothing posted to the main loop")
	}
}

func (q mainQueue) idle(t *testing.T) {
	t.Helper()
	select {
	case <-q:
		t.Fatal("unexpected main-loop post")
	case <-time.After(20 * time.Millisecond):
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// I6: the initial value and every change reach set on the main loop.
func TestFollowPortalReadsAndFollows(t *testing.T) {
	src := &fakePortal{value: portalPreferDark}
	q := make(mainQueue, 8)
	var got []int
	stop := followPortal(func() (colorSchemeSource, error) { return src, nil }, q.post,
		func(s int) { got = append(got, s) })
	q.next(t)
	if len(got) != 1 || got[0] != schemeDark {
		t.Fatalf("initial = %v", got)
	}
	src.change(portalPreferLight)
	q.next(t)
	src.change(portalNoPreference)
	q.next(t)
	if len(got) != 3 || got[1] != schemeLight || got[2] != schemeDefault {
		t.Fatalf("changes = %v", got)
	}
	stop()
	stop() // idempotent
	if src.closes() != 1 {
		t.Fatalf("closed %d times", src.closes())
	}
	src.change(portalPreferDark) // after stop: unsubscribed
	q.idle(t)
}

// I6: no portal (or a failing read) leaves the fallback alone.
func TestFollowPortalUnavailable(t *testing.T) {
	q := make(mainQueue, 8)
	set := func(int) { t.Error("set called without a portal") }
	opened := make(chan struct{})
	stop := followPortal(func() (colorSchemeSource, error) {
		defer close(opened)
		return nil, errors.New("no session bus")
	}, q.post, set)
	<-opened
	q.idle(t)
	stop()

	src := &fakePortal{readErr: errors.New("no such interface")}
	stop = followPortal(func() (colorSchemeSource, error) { return src, nil }, q.post, set)
	waitUntil(t, "close after failed read", func() bool { return src.closes() == 1 })
	q.idle(t)
	stop() // already closed: not closed twice
	if src.closes() != 1 {
		t.Fatalf("closed %d times", src.closes())
	}

	// A failing subscription still applies the current value.
	src = &fakePortal{value: portalPreferDark, watchErr: errors.New("match rule refused")}
	var got []int
	stop = followPortal(func() (colorSchemeSource, error) { return src, nil }, q.post, func(s int) { got = append(got, s) })
	q.next(t)
	if len(got) != 1 || got[0] != schemeDark || src.watching() {
		t.Fatalf("got %v watching %v", got, src.watching())
	}
	stop()
}

// I6: stopping before the connection is up closes it once it arrives.
func TestFollowPortalStopBeforeOpen(t *testing.T) {
	src := &fakePortal{value: portalPreferDark}
	release := make(chan struct{})
	q := make(mainQueue, 8)
	stop := followPortal(func() (colorSchemeSource, error) {
		<-release
		return src, nil
	}, q.post, func(int) { t.Error("set after stop") })
	stop()
	close(release)
	waitUntil(t, "late connection closed", func() bool { return src.closes() == 1 })
	q.idle(t)
	if src.watching() {
		t.Fatal("subscribed after stop")
	}
}

// The real D-Bus source against the session bus, when there is one: a read
// either answers or fails (no portal) without hanging, and close is
// idempotent.
func TestDBusPortalSmoke(t *testing.T) {
	src, err := dialPortal()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	if err := src.watch(func(uint32) {}); err != nil {
		t.Fatalf("watch: %v", err)
	}
	v, err := src.read()
	t.Logf("portal color-scheme = %d (err %v)", v, err)
	if err := src.close(); err != nil {
		t.Fatal(err)
	}
	if err := src.close(); err != nil {
		t.Fatal("second close failed")
	}
}

// classRecorder records the dark class like the window would carry it.
type classRecorder struct{ dark bool }

func (c *classRecorder) AddCSSClass(name string) {
	if name == darkClass {
		c.dark = true
	}
}

func (c *classRecorder) RemoveCSSClass(name string) {
	if name == darkClass {
		c.dark = false
	}
}

// I6: on GTK < 4.20 the portal's scheme drives system mode; explicit modes
// and GTK >= 4.20 (which follows the portal itself) ignore it.
func TestThemeFollowsPortalScheme(t *testing.T) {
	win := &classRecorder{}
	changes := 0
	th := &theme{mode: "system", window: win, onChange: func() { changes++ }}
	th.apply()
	if th.isDark() || win.dark {
		t.Fatal("dark before any portal value")
	}
	th.setSystemScheme(schemeDark)
	if !th.isDark() || !win.dark || changes != 1 {
		t.Fatalf("prefer-dark: dark=%v class=%v changes=%d", th.isDark(), win.dark, changes)
	}
	th.setSystemScheme(schemeDark) // unchanged: no re-apply
	if changes != 1 {
		t.Fatalf("re-applied an unchanged scheme: %d", changes)
	}
	th.setSystemScheme(schemeDefault)
	if th.isDark() || win.dark || changes != 2 {
		t.Fatalf("no preference: dark=%v class=%v", th.isDark(), win.dark)
	}
	// An explicit choice is not overridden, but the scheme is remembered.
	th.toggle() // -> dark
	th.setSystemScheme(schemeLight)
	if !th.isDark() || th.fallbackScheme != schemeLight {
		t.Fatalf("explicit dark overridden: dark=%v fallback=%d", th.isDark(), th.fallbackScheme)
	}
	// GTK >= 4.20 reads the scheme itself.
	th2 := &theme{mode: "system", window: &classRecorder{}, hasScheme: true}
	th2.setSystemScheme(schemeDark)
	if th2.fallbackScheme != schemeUnsupported {
		t.Fatal("portal scheme stored with gtk-interface-color-scheme available")
	}
	// stop is safe without a portal and ends one that runs.
	th2.stop()
	stopped := 0
	th.stopPortal = func() { stopped++ }
	th.stop()
	th.stop()
	if stopped != 1 {
		t.Fatalf("stopPortal called %d times", stopped)
	}
}
