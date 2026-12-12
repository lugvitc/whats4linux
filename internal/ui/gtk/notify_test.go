package gtkui

import (
	"os"
	"path/filepath"
	"slices"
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
