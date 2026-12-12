package gtkui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func filesOf(paths ...string) func(string) bool {
	set := map[string]bool{}
	for _, p := range paths {
		set[p] = true
	}
	return func(p string) bool { return set[p] }
}

func TestDesktopFileInstalled(t *testing.T) {
	const id = "net.example.App"
	for _, c := range []struct {
		name  string
		env   map[string]string
		files []string
		want  bool
	}{
		{"none", map[string]string{"HOME": "/home/u"}, nil, false},
		{"user dir from HOME", map[string]string{"HOME": "/home/u"},
			[]string{"/home/u/.local/share/applications/" + id + ".desktop"}, true},
		{"XDG_DATA_HOME", map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/d"},
			[]string{"/d/applications/" + id + ".desktop"}, true},
		{"XDG_DATA_HOME replaces HOME", map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/d"},
			[]string{"/home/u/.local/share/applications/" + id + ".desktop"}, false},
		{"relative XDG_DATA_HOME falls back to HOME", map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "rel"},
			[]string{"/home/u/.local/share/applications/" + id + ".desktop"}, true},
		{"relative HOME ignored", map[string]string{"HOME": "rel"},
			[]string{"rel/.local/share/applications/" + id + ".desktop"}, false},
		{"default system dirs", nil, []string{"/usr/share/applications/" + id + ".desktop"}, true},
		{"default local dir", nil, []string{"/usr/local/share/applications/" + id + ".desktop"}, true},
		{"XDG_DATA_DIRS", map[string]string{"XDG_DATA_DIRS": "/a:rel:/b"},
			[]string{"/b/applications/" + id + ".desktop"}, true},
		{"XDG_DATA_DIRS replaces defaults", map[string]string{"XDG_DATA_DIRS": "/a"},
			[]string{"/usr/share/applications/" + id + ".desktop"}, false},
		{"relative data dir ignored", map[string]string{"XDG_DATA_DIRS": "rel"},
			[]string{"rel/applications/" + id + ".desktop"}, false},
		{"other app only", nil, []string{"/usr/share/applications/whats4linux.desktop"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := desktopFileInstalled(envOf(c.env), filesOf(c.files...), id); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestNotificationBackend(t *testing.T) {
	installed := "/usr/share/applications/" + AppID + ".desktop"
	for _, c := range []struct {
		name  string
		env   map[string]string
		files []string
		want  string
	}{
		{"no desktop file", nil, nil, notifyFallbackBackend},
		{"desktop file installed", nil, []string{installed}, ""},
		{"user choice wins", map[string]string{envNotifyBackend: "portal"}, nil, ""},
		{"flatpak keeps the portal", nil, []string{flatpakInfo}, ""},
		{"snap keeps the portal", map[string]string{"SNAP": "/snap/whats4linux/12"}, nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := notificationBackend(envOf(c.env), filesOf(c.files...), AppID); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestSetupNotificationBackend(t *testing.T) {
	// No desktop file anywhere: the freedesktop backend is forced.
	t.Setenv(envNotifyBackend, "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	if fileExists(flatpakInfo) {
		t.Skip("running inside Flatpak")
	}
	if !setupNotificationBackend() {
		t.Fatal("setup reported nothing set")
	}
	if got := os.Getenv(envNotifyBackend); got != notifyFallbackBackend {
		t.Fatalf("%s = %q", envNotifyBackend, got)
	}
	// An explicit choice is left alone.
	t.Setenv(envNotifyBackend, "gtk")
	if setupNotificationBackend() {
		t.Fatal("user choice reported as set")
	}
	if got := os.Getenv(envNotifyBackend); got != "gtk" {
		t.Fatalf("%s = %q", envNotifyBackend, got)
	}
	// An installed desktop file keeps GLib's choice.
	t.Setenv(envNotifyBackend, "")
	data := t.TempDir()
	t.Setenv("XDG_DATA_DIRS", data)
	if err := os.MkdirAll(filepath.Join(data, "applications"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "applications", AppID+".desktop"), []byte("[Desktop Entry]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if setupNotificationBackend() {
		t.Fatal("installed desktop file: backend forced")
	}
	if got := os.Getenv(envNotifyBackend); got != "" {
		t.Fatalf("%s = %q", envNotifyBackend, got)
	}
}

func TestNotificationID(t *testing.T) {
	if notificationID("1@s.whatsapp.net") != "chat:1@s.whatsapp.net" || notificationID("a") == notificationID("b") {
		t.Fatal("notification IDs")
	}
}

func TestNotificationsToWithdraw(t *testing.T) {
	shown := map[string]string{"a": "m1", "b": "m2", "c": "m3"}
	chat := func(id string, unread int) *model.Chat { return &model.Chat{ID: id, Unread: unread} }
	for _, c := range []struct {
		name  string
		shown map[string]string
		ev    model.Event
		open  string
		want  []string
	}{
		{"nothing shown", nil, model.Event{Type: model.EventLoggedOut}, "", nil},
		{"logout withdraws all", shown, model.Event{Type: model.EventLoggedOut}, "", []string{"a", "b", "c"}},
		{"revoke of the notified message", shown,
			model.Event{Type: model.EventMessageDeleted, ChatID: "b", MessageIDs: []string{"x", "m2"}}, "", []string{"b"}},
		{"revoke of another message", shown,
			model.Event{Type: model.EventMessageDeleted, ChatID: "b", MessageIDs: []string{"m1"}}, "", nil},
		{"revoke in an un-notified chat", shown,
			model.Event{Type: model.EventMessageDeleted, ChatID: "z", MessageIDs: []string{"m1"}}, "", nil},
		{"read elsewhere", shown, model.Event{Type: model.EventChatUpdate, ChatID: "c", Chat: chat("c", 0)}, "", []string{"c"}},
		{"still unread", shown, model.Event{Type: model.EventChatUpdate, ChatID: "c", Chat: chat("c", 2)}, "", nil},
		// I4/L1: the open chat's count reaches zero only when its receipts
		// flush (read here): its notification goes too.
		{"open chat read here", shown,
			model.Event{Type: model.EventChatUpdate, ChatID: "c", Chat: chat("c", 0)}, "c", []string{"c"}},
		{"update without chat", shown, model.Event{Type: model.EventChatUpdate, ChatID: "c"}, "", nil},
		{"update of an un-notified chat", shown, model.Event{Type: model.EventChatUpdate, Chat: chat("z", 0)}, "", nil},
		{"unrelated event", shown, model.Event{Type: model.EventNewMessage, ChatID: "a"}, "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := notificationsToWithdraw(c.shown, c.ev); !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestNotifyPrefText(t *testing.T) {
	long := strings.Repeat("ab", 100)
	for _, c := range []struct {
		name                string
		title, body         string
		markup              bool
		wantTitle, wantBody string
	}{
		{"plain", "Five", "hello", false, "Five", "hello"},
		{"bidi override in name", "Ev\u202eil\u202c", "x", false, "Evil", "x"},
		{"zero-width and BOM", "A\u200bB\ufeffC\u2060D", "x", false, "ABCD", "x"},
		{"tag characters", "N\U000E0041\U000E007F", "x", false, "N", "x"},
		{"ZWJ family kept", "👨\u200d👩\u200d👧", "❤️", false, "👨\u200d👩\u200d👧", "❤️"},
		{"newlines in title", "Line1\nLine2\r\nLine3", "a\n\nb", false, "Line1 Line2 Line3", "a b"},
		{"control chars", "A\x00B\x07C\x1b[31m", "\x7f", false, "ABC[31m", ""},
		{"whitespace runs", "  a \t b  ", " ", false, "a b", ""},
		{"invalid UTF-8", "a\xffb", "\xfe", false, "a�b", "�"},
		{"markup escaped in body", "<b>Tom & Jerry</b>", "<a href='x'>click</a> & <i>", true,
			"<b>Tom & Jerry</b>", "&lt;a href='x'&gt;click&lt;/a&gt; &amp; &lt;i&gt;"},
		{"markup kept as text without markup", "T", "<b>x</b>", false, "T", "<b>x</b>"},
		{"long title capped", long, long, false, long[:64] + "…", long[:120] + "…"},
		{"cap counts runes", strings.Repeat("é", 70), "", false, strings.Repeat("é", 64) + "…", ""},
		{"cap trims a cut space", strings.Repeat("a", 63) + " bcd", "", false, strings.Repeat("a", 63) + "…", ""},
		{"exact cap", strings.Repeat("a", 64), strings.Repeat("b", 120), false, strings.Repeat("a", 64), strings.Repeat("b", 120)},
		{"escape after cap", "T", strings.Repeat("&", 121), true, "T", strings.Repeat("&amp;", 120) + "…"},
		// Tag characters survive only inside an emoji tag sequence (the
		// subdivision flags: black flag, tags, cancel tag).
		{"subdivision flag kept", "Go 🏴󠁧󠁢󠁳󠁣󠁴󠁿!", "x", false,
			"Go 🏴󠁧󠁢󠁳󠁣󠁴󠁿!", "x"},
		{"tags after a non-flag dropped", "A󠁧󠁿 🏴", "x", false, "A 🏴", "x"},
		{"lone cancel tag dropped", "🏴󠁿", "x", false, "🏴", "x"},
		{"tag sequence capped", "🏴" + strings.Repeat("󠁡", 40) + "󠁿", "x", false,
			"🏴" + strings.Repeat("󠁡", notifyPrefMaxTags), "x"},
		// The caps never split a grapheme cluster: they back off to its
		// start.
		{"cap keeps a ZWJ family whole", strings.Repeat("a", 62) + "👨‍👩‍👧", "", false, strings.Repeat("a", 62) + "…", ""},
		{"cap keeps a flag whole", strings.Repeat("a", 63) + "🇮🇳", "", false, strings.Repeat("a", 63) + "…", ""},
		{"cap pairs regional indicators", strings.Repeat("a", 61) + "🇮🇳🇮🇳", "", false, strings.Repeat("a", 61) + "🇮🇳…", ""},
		{"cap after whole flags", strings.Repeat("a", 60) + "🇮🇳🇮🇳bb", "", false, strings.Repeat("a", 60) + "🇮🇳🇮🇳…", ""},
		{"cap keeps a skin tone", strings.Repeat("a", 63) + "👍🏽", "", false, strings.Repeat("a", 63) + "…", ""},
		{"cap keeps a combining mark", strings.Repeat("a", 63) + "éx", "", false, strings.Repeat("a", 63) + "…", ""},
		{"cap keeps a variation selector", strings.Repeat("a", 63) + "❤️", "", false, strings.Repeat("a", 63) + "…", ""},
		{"cap keeps a keycap", strings.Repeat("a", 62) + "1️⃣", "", false, strings.Repeat("a", 62) + "…", ""},
		{"cap keeps a tag sequence", strings.Repeat("a", 60) + "🏴󠁧󠁢󠁳󠁣󠁴󠁿", "", false, strings.Repeat("a", 60) + "…", ""},
		{"cap keeps a hangul syllable", strings.Repeat("a", 63) + "각", "", false, strings.Repeat("a", 63) + "…", ""},
		{"one huge cluster is cut by runes", "a" + strings.Repeat("́", 100), "", false, "a" + strings.Repeat("́", 63) + "…", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			title, body := notifyPrefText(c.title, c.body, c.markup)
			if title != c.wantTitle || body != c.wantBody {
				t.Fatalf("got (%q, %q), want (%q, %q)", title, body, c.wantTitle, c.wantBody)
			}
		})
	}
}

func TestNotifyPrefBodyMarkup(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	none := func(string) bool { return false }
	owned := func(v bool, err error) func() (bool, error) { return func() (bool, error) { return v, err } }
	for _, c := range []struct {
		name   string
		forced bool
		env    map[string]string
		exists func(string) bool
		owner  func() (bool, error)
		want   bool
	}{
		{"forced by us", true, nil, none, owned(true, nil), true},
		{"user chose freedesktop", false, map[string]string{envNotifyBackend: "freedesktop"}, none, owned(true, nil), true},
		{"user chose gtk", false, map[string]string{envNotifyBackend: "gtk"}, none, owned(false, nil), false},
		{"user chose portal", false, map[string]string{envNotifyBackend: "portal"}, none, owned(false, nil), false},
		{"flatpak", false, nil, func(p string) bool { return p == flatpakInfo }, owned(false, nil), false},
		{"snap", false, map[string]string{"SNAP": "/snap/x"}, none, owned(false, nil), false},
		{"GNOME Shell owns gtk notifications", false, nil, none, owned(true, nil), false},
		{"no gtk owner", false, nil, none, owned(false, nil), true},
		{"bus error: escape", false, nil, none, owned(false, errors.New("no bus")), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := notifyPrefBodyMarkup(c.forced, env(c.env), c.exists, c.owner); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}
