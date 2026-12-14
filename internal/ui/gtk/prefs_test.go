package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestPrefsListeners(t *testing.T) {
	p := newPrefsState()
	if p.get().Theme != "system" || !p.get().EnterIsSend {
		t.Fatalf("defaults %+v", p.get())
	}
	var calls []string
	stopA := p.listen(func(s model.Settings) { calls = append(calls, "a:"+s.Theme) })
	var stopB func()
	stopB = p.listen(func(s model.Settings) {
		calls = append(calls, "b:"+s.Theme)
		stopB() // stopping itself during the notification
	})
	p.listen(func(model.Settings) { panic("listener") })
	p.listen(func(s model.Settings) { calls = append(calls, "c:"+s.Theme) })
	if stop := p.listen(nil); stop == nil {
		t.Fatal("nil listener stop")
	} else {
		stop()
	}

	s := model.DefaultSettings()
	s.Theme = "dark"
	p.set(s)
	if want := []string{"a:dark", "b:dark", "c:dark"}; !slices.Equal(calls, want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
	if p.get().Theme != "dark" {
		t.Fatal("not stored")
	}
	calls = nil
	stopA()
	stopA() // idempotent
	s.Theme = "light"
	p.set(s)
	if want := []string{"c:light"}; !slices.Equal(calls, want) {
		t.Fatalf("after stop: %v", calls)
	}
}

func TestPrefsHostWithoutUI(t *testing.T) {
	var nilHost *Host
	if nilHost.Prefs().Theme != "system" {
		t.Fatal("nil host prefs")
	}
	nilHost.ApplyPrefs(model.Settings{})
	nilHost.OnPrefsChanged(func(model.Settings) {})()

	c := &Context{}
	h := c.Host()
	if h != c.Host() || h.Context() != c {
		t.Fatal("one host per context")
	}
	var got model.Settings
	stop := h.OnPrefsChanged(func(s model.Settings) { got = s })
	s := model.DefaultSettings()
	s.EnterIsSend = false
	h.ApplyPrefs(s)
	if got.EnterIsSend || h.Prefs().EnterIsSend {
		t.Fatal("prefs not applied")
	}
	stop()
}

func TestEnterIsSendPref(t *testing.T) {
	cases := []struct {
		state       gdk.ModifierType
		preedit     bool
		enterIsSend bool
		want        bool
	}{
		{0, false, true, true},
		{gdk.ShiftMask, false, true, false},
		{gdk.ControlMask, false, true, true},
		{0, true, true, false},
		{0, false, false, false},
		{gdk.ShiftMask, false, false, false},
		{gdk.ControlMask, false, false, true},
		{gdk.ControlMask | gdk.ShiftMask, false, false, true},
		{gdk.ControlMask, true, false, false},
	}
	for _, c := range cases {
		if got := enterSends(c.state, c.preedit, c.enterIsSend); got != c.want {
			t.Errorf("enterSends(%v, %v, %v) = %v", c.state, c.preedit, c.enterIsSend, got)
		}
	}
	// The composer reads the preference (default: Enter sends).
	k := &composer{}
	if !k.enterIsSend() {
		t.Fatal("nil context default")
	}
	k.c = &Context{}
	s := model.DefaultSettings()
	s.EnterIsSend = false
	k.c.Host().ApplyPrefs(s)
	if k.enterIsSend() {
		t.Fatal("preference ignored")
	}
}

func TestEffectiveTheme(t *testing.T) {
	for _, c := range []struct{ opt, saved, want string }{
		{"dark", "light", "dark"},
		{"light", "dark", "light"},
		{"system", "dark", "dark"},
		{"", "light", "light"},
		{"system", "", "system"},
		{"system", "bogus", "system"},
		{"", "system", "system"},
	} {
		if got := effectiveTheme(c.opt, c.saved); got != c.want {
			t.Errorf("effectiveTheme(%q, %q) = %q, want %q", c.opt, c.saved, got, c.want)
		}
	}
}
