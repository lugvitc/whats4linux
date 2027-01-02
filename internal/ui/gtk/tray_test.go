package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/shared/socket"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

// trayBackend is a stubBackend with the windowHost tray hooks.
type trayBackend struct {
	stubBackend
	err     error
	started chan struct{}
	env     []string
}

func (b *trayBackend) SetWindowVisible(bool) {}
func (b *trayBackend) SetTrayIcon(string)    {}

func (b *trayBackend) SetWindowHandler(func(model.WindowCommand)) {}
func (b *trayBackend) StartTray(env []string) error {
	b.env = env
	defer close(b.started)
	return b.err
}

func TestTrayRunningAfterStart(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{{nil, true}, {errors.New("no helper"), false}} {
		b := &trayBackend{err: c.err, started: make(chan struct{})}
		p, drain := queuePoster()
		ctx, cancel := context.WithCancel(context.Background())
		u := &ui{b: b, ctx: ctx, poster: p}
		if !u.startTray() {
			t.Fatal("tray startup not attempted with a capable backend")
		}
		if u.trayRunning {
			t.Fatal("tray marked running before StartTray returned")
		}
		<-b.started
		deadline := time.Now().Add(5 * time.Second)
		for c.want && !u.trayRunning && time.Now().Before(deadline) {
			drain()
			time.Sleep(time.Millisecond)
		}
		drain()
		if u.trayRunning != c.want {
			t.Fatalf("StartTray err %v: trayRunning = %v", c.err, u.trayRunning)
		}
		cancel()
	}
	// No tray capability: nothing starts.
	u := &ui{b: &stubBackend{}}
	if u.startTray() {
		t.Fatal("window could be hidden without a tray backend")
	}
	if u.trayRunning {
		t.Fatal("running without a tray")
	}
}

// Pre-existing bug (2026-12-13 review): the tray helper started on a
// goroutine before scrubEnv/scrubInitEnv ran, so it could inherit the
// GSK_RENDERER, GNOTIFICATION_BACKEND and GDK_DISABLE the app set only for
// its own GTK. startTray now hands the helper an explicit environment
// without them; the user's other variables stay.
func TestTrayHelperEnvironment(t *testing.T) {
	t.Setenv("GSK_RENDERER", "cairo")
	t.Setenv("GNOTIFICATION_BACKEND", "freedesktop")
	t.Setenv("GDK_DISABLE", "gl,vulkan")
	t.Setenv("W4L_USER_VAR", "kept")
	b := &trayBackend{started: make(chan struct{})}
	p, drain := queuePoster()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &ui{b: b, ctx: ctx, poster: p, opts: Options{
		TransientEnv: []string{"GSK_RENDERER", "GNOTIFICATION_BACKEND"}, InitEnv: []string{"GDK_DISABLE"}}}
	u.startTray()
	u.opts.TransientEnv = nil // scrubEnv ran meanwhile: the helper's env was fixed before
	<-b.started
	drain()
	for _, kv := range b.env {
		for _, k := range []string{"GSK_RENDERER=", "GNOTIFICATION_BACKEND=", "GDK_DISABLE="} {
			if strings.HasPrefix(kv, k) {
				t.Fatalf("helper inherits %s", kv)
			}
		}
	}
	if !slices.Contains(b.env, "W4L_USER_VAR=kept") {
		t.Fatalf("user variable dropped: %v", b.env)
	}
}

// The tray speaks the app's language, from the app's own catalogs.
func TestTrayMenuInTheAppsLanguage(t *testing.T) {
	useTestLanguage(t, "x-traytest", map[string]string{"Open": "Öffnen", "Hide": "Ausblenden", "Quit": "Beenden"})
	t.Setenv(socket.EnvMenu, "from the user's shell")
	b := &trayBackend{started: make(chan struct{})}
	p, _ := queuePoster()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	(&ui{b: b, ctx: ctx, poster: p}).startTray()
	<-b.started
	got, err := socket.HelperMenuTexts(func(k string) string { // as the helper sees it: the last one counts
		v := ""
		for _, kv := range b.env {
			if name, value, _ := strings.Cut(kv, "="); name == k {
				v = value
			}
		}
		return v
	})
	want := socket.MenuTexts{Open: "Öffnen", Hide: "Ausblenden", Notifications: "Notifications", Quit: "Beenden"}
	if err != nil || got != want {
		t.Fatalf("menu %q, %v; want %q", got, err, want)
	}
}

// useTestLanguage switches the app to a made-up language for one test.
func useTestLanguage(t *testing.T, tag string, catalog map[string]string) {
	t.Helper()
	if !slices.ContainsFunc(i18n.Languages(), func(l i18n.Language) bool { return l.Tag == tag }) { // -count
		i18n.Register(tag, tag, catalog)
	}
	prev := i18n.Current()
	if err := i18n.SetLanguage(tag); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
}

// trayWindowBackend records the window states and icons reported for the tray.
type trayWindowBackend struct {
	*extBackend
	visible chan bool
	icon    chan string
}

func (b *trayWindowBackend) SetWindowHandler(func(model.WindowCommand)) {}
func (b *trayWindowBackend) StartTray([]string) error                   { return nil }
func (b *trayWindowBackend) SetWindowVisible(v bool)                    { b.visible <- v }
func (b *trayWindowBackend) SetTrayIcon(style string)                   { b.icon <- style }

// The tray menu offers Open or Hide by the window's real state, so every way
// of showing and hiding the window is reported, once per change.
func TestWindowVisibilityReported(t *testing.T) {
	isolateExtensions(t)
	b := &trayWindowBackend{newExtBackend(), make(chan bool, 16), make(chan string, 16)}
	expect := func(what string, want bool) {
		select {
		case got := <-b.visible:
			if got != want {
				failf("%s: reported visible = %v", what, got)
			}
		case <-time.After(5 * time.Second):
			failf("%s: not reported", what)
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"visibility", func(u *ui) bool {
			expect("window opened", true)
			u.trayRunning, u.closeToTray = true, true
			if !u.closeRequested() {
				failf("close-to-tray did not hide")
			}
			expect("closed to the tray", false)
			u.windowCommand(model.WindowHide) // already hidden: no report
			u.windowCommand(model.WindowShow)
			expect("opened from the tray", true)
			u.windowCommand(model.WindowHide)
			expect("hidden from the tray", false)
			u.window.Present() // a second start or a clicked notification
			expect("presented", true)
			if n := len(b.visible); n != 0 {
				failf("%d extra reports", n)
			}
			u.closeToTray = false
			return true
		}},
	)...)
}

func TestHelperEnv(t *testing.T) {
	env := []string{"A=1", "GSK_RENDERER=gl", "B=2", "NOEQUALS", "GSK_RENDERER_X=y", "GDK_DISABLE="}
	got := helperEnv(env, []string{"GSK_RENDERER", "GDK_DISABLE", ""})
	if want := []string{"A=1", "B=2", "NOEQUALS", "GSK_RENDERER_X=y"}; !slices.Equal(got, want) {
		t.Fatalf("helperEnv %v, want %v", got, want)
	}
	if env[1] != "GSK_RENDERER=gl" {
		t.Fatal("input modified")
	}
	if got := helperEnv(env, nil); !slices.Equal(got, env) {
		t.Fatalf("no keys: %v", got)
	}
	if got := helperEnv(nil, []string{"A"}); got == nil || len(got) != 0 {
		t.Fatalf("empty env must stay explicit (non-nil): %#v", got)
	}
}

// A tray the app draws itself follows the setting and the light or dark mode at
// once.
func TestNativeTrayIcon(t *testing.T) {
	var got string
	u := &ui{theme: &theme{mode: "light", window: &classRecorder{}}, nativeTray: &nativeTray{setIcon: func(style string) { got = style }}}
	s := model.DefaultSettings()
	for _, s.Theme = range []string{"light", "dark"} {
		for _, s.TrayIcon = range model.TrayIcons {
			u.applyPrefs(s)
			if want := model.TrayIconStyle(s.TrayIcon, s.Theme == "dark"); got != want {
				t.Errorf("%s, %s: shown %q, want %q", s.Theme, s.TrayIcon, got, want)
			}
		}
	}
	(&ui{theme: u.theme}).applyPrefs(s) // no tray
}

// The tray helper is told too, at the start and whenever the mode changes.
func TestTrayIconReported(t *testing.T) {
	isolateExtensions(t)
	b := &trayWindowBackend{newExtBackend(), make(chan bool, 16), make(chan string, 16)}
	expect := func(what, want string) {
		select {
		case got := <-b.icon:
			if got != want {
				failf("%s: reported %q, want %q", what, got, want)
			}
		case <-time.After(5 * time.Second):
			failf("%s: not reported", what)
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"icon", func(u *ui) bool {
			s := u.c.host().Prefs()
			expect("start", model.TrayIconStyle(s.TrayIcon, u.theme.isDark()))
			for range 2 { // both ways, as with Ctrl+Shift+D
				u.theme.toggle()
				expect("mode switched", model.TrayIconStyle(model.TrayIconAuto, u.theme.isDark()))
			}
			s.Theme, s.TrayIcon = u.theme.mode, trayicon.Black
			u.applyPrefs(s)
			expect("black chosen", trayicon.Black)
			return true
		}},
	)...)
}
