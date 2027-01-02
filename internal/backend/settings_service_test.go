package backend

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
)

// m6sTestSettings points app_settings.json (and custom.css) at a temp dir
// and resets the settings package's caches afterwards.
func m6sTestSettings(t *testing.T) string {
	t.Helper()
	orig := misc.ConfigDir
	dir := t.TempDir()
	misc.ConfigDir = dir
	settings.LoadSettings()
	rrForgotten.Store(false) // a fresh settings file: no logout's override
	t.Cleanup(func() {
		rrForgotten.Store(false)
		_ = os.Remove(filepath.Join(dir, "app_settings.json"))
		settings.LoadSettings() // defaults: switch and previews on
		_ = settings.CloseSettings()
		misc.ConfigDir = orig
	})
	return filepath.Join(dir, "app_settings.json")
}

// m6sTestFile reads app_settings.json ("" when missing).
func m6sTestFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return raw
}

// m6sTestSettingsEvents returns the EventSettingsChanged payloads queued.
func m6sTestSettingsEvents(b *Backend) []model.Settings {
	var out []model.Settings
	for _, e := range ofType(drain(b), model.EventSettingsChanged) {
		out = append(out, *e.Settings)
	}
	return out
}

func TestLoadSettingsOfflineUsesFile(t *testing.T) {
	m6sTestSettings(t)
	a := m6sTestAutostart(t)
	want := m6sTestCustom()
	if err := settings.SaveSettings(settingsToMap(nil, want)); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	b, pw := m6sTestPrivacy(t)
	pw.fakeWA.setConnected(false)
	got, err := b.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want.MessageNotifications = false
	want.StartAtLogin = false // the entry does not exist, whatever the file says
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got %+v\nwant %+v", got, want)
	}
	if len(pw.fetches) != 0 {
		t.Fatal("fetched while offline")
	}
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.LoadSettings(context.Background()); !got.StartAtLogin {
		t.Fatal("autostart entry not reflected")
	}
	if len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("offline load published")
	}
}

func TestLoadSettingsSyncsServer(t *testing.T) {
	file := m6sTestSettings(t)
	m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	// Server agrees with the defaults: the read-receipt value is stored
	// (it was unknown: receipts fail closed until then), nothing published.
	if _, err := b.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok := settings.Snapshot()[keyReadReceipts].(bool); !ok || !v || len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("unknown read receipts not stored, or published")
	}
	if _, ok := settings.Snapshot()[keyBlockUnknown]; ok {
		t.Fatal("unchanged block-unknown persisted")
	}
	// Known and unchanged: nothing written.
	before := m6sTestFile(t, file)
	if _, err := b.LoadSettings(ctx); err != nil {
		t.Fatal(err)
	}
	if string(m6sTestFile(t, file)) != string(before) || len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("unchanged privacy persisted or published")
	}
	// Changed on the phone: persisted and published.
	pw.p.ReadReceipts, pw.p.Messages = types.PrivacySettingNone, types.PrivacySettingContacts
	got, err := b.LoadSettings(ctx)
	if err != nil || got.ReadReceipts || !got.BlockUnknown {
		t.Fatalf("load %+v %v", got, err)
	}
	if s := settingsFromMap(settings.Snapshot()); s.ReadReceipts || !s.BlockUnknown {
		t.Fatalf("not persisted: %+v", s)
	}
	evs := m6sTestSettingsEvents(b)
	if len(evs) != 1 || evs[0].ReadReceipts || !evs[0].BlockUnknown {
		t.Fatalf("events %+v", evs)
	}
	// Server errors: stored values, no error, no event.
	pw.fetchErr = errors.New("iq timeout")
	pw.p.ReadReceipts = types.PrivacySettingAll
	if got, err := b.LoadSettings(ctx); err != nil || got.ReadReceipts {
		t.Fatalf("fetch failure %+v %v", got, err)
	}
	if len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("published after a failed fetch")
	}
	// A category the server does not report keeps the stored value.
	pw.fetchErr = nil
	pw.p = types.PrivacySettings{ReadReceipts: types.PrivacySettingAll}
	if got, _ := b.LoadSettings(ctx); !got.ReadReceipts || !got.BlockUnknown {
		t.Fatalf("partial reply %+v", got)
	}
	// Persisting the server's values can fail: still returned and published.
	_ = settings.CloseSettings()
	pw.p.ReadReceipts = types.PrivacySettingNone
	if got, err := b.LoadSettings(ctx); err != nil || got.ReadReceipts {
		t.Fatalf("write failure %+v %v", got, err)
	}
}

func TestLoadSettingsBeforeLogin(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newFakeBackend(t, newFakeWA())
	got, err := b.LoadSettings(context.Background())
	if err != nil || !reflect.DeepEqual(got, model.DefaultSettings()) {
		t.Fatalf("before login %+v %v", got, err)
	}
	// An ended session still answers from the file.
	b.cur().end()
	if _, err := b.LoadSettings(context.Background()); err != nil {
		t.Fatalf("ended session: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.LoadSettings(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled %v", err)
	}
	markClosing(b)
	if _, err := b.LoadSettings(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed %v", err)
	}
}

func TestSaveSettingsValidates(t *testing.T) {
	file := m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	for _, mut := range []func(*model.Settings){
		func(s *model.Settings) { s.Theme = "blue" },
		func(s *model.Settings) { s.FontScale = 85 },
		func(s *model.Settings) { s.Language = "en US" },
		func(s *model.Settings) { s.Renderer = "metal" },
		func(s *model.Settings) { s.ThemeColors = model.ThemeColors{"g": {"a": "#12345"}} },
	} {
		s := model.DefaultSettings()
		mut(&s)
		if err := b.SaveSettings(context.Background(), s); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("%+v: %v", s, err)
		}
	}
	if len(m6sTestFile(t, file)) != 0 || len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("invalid settings persisted or published")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.SaveSettings(ctx, model.DefaultSettings()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled %v", err)
	}
	markClosing(b)
	if err := b.SaveSettings(context.Background(), model.DefaultSettings()); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed %v", err)
	}
}

func TestSaveSettingsPersists(t *testing.T) {
	file := m6sTestSettings(t)
	a := m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	if err := settings.Update(func(m map[string]any) { m["future"] = "kept" }); err != nil {
		t.Fatal(err)
	}
	s := m6sTestCustom()
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	got, err := b.LoadSettings(ctx)
	if err != nil || !reflect.DeepEqual(got, s) {
		t.Fatalf("\n got %+v\nwant %+v (%v)", got, s, err)
	}
	if !a.Enabled() || !slices.Equal(pw.setLog(), []string{"readreceipts=none", "messages=contacts"}) {
		t.Fatalf("effects: autostart %v sets %v", a.Enabled(), pw.setLog())
	}
	if settings.Snapshot()["future"] != "kept" || !bytes.Contains(m6sTestFile(t, file), []byte(`"future":"kept"`)) {
		t.Fatal("unknown key lost")
	}
	if settings.ShowPreviews() {
		t.Fatal("preview cache not refreshed")
	}
	// Clearing the palette removes the key; unchanged privacy sends nothing.
	s.ThemeColors = nil
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, ok := settings.Snapshot()[keyThemeColors]; ok || len(pw.setLog()) != 2 {
		t.Fatalf("palette kept or privacy resent: %v", pw.setLog())
	}
	// Turning autostart off removes the entry.
	s.StartAtLogin = false
	if err := b.SaveSettings(ctx, s); err != nil || a.Enabled() {
		t.Fatalf("autostart off: %v", err)
	}
	// Non-privacy changes work offline and on an ended session.
	pw.fakeWA.setConnected(false)
	s.Theme = "light"
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatalf("offline non-privacy save: %v", err)
	}
	b.cur().end()
	s.Theme = "dark"
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatalf("ended session non-privacy save: %v", err)
	}
	s.ReadReceipts = true
	if err := b.SaveSettings(ctx, s); !errors.Is(err, ErrNotReady) {
		t.Fatalf("ended session privacy save: %v", err)
	}
}

func TestChangeLoginMode(t *testing.T) {
	m6sTestSettings(t)
	a := m6sTestAutostart(t)
	if a.Path() == "" {
		t.Skip("XDG autostart is Linux-only")
	}
	b, _ := m6sTestPrivacy(t)
	s := model.DefaultSettings()
	s.StartInTray = true
	if err := b.SaveSettings(context.Background(), s); err != nil || a.Enabled() {
		t.Fatalf("tray preference enabled autostart: %v", err)
	}
	s.StartAtLogin = true
	for _, inTray := range []bool{true, false, true} {
		s.StartInTray = inTray
		if err := b.SaveSettings(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		want := `Exec="/opt/Whats 4 Linux/whats4linux"`
		if inTray {
			want += " --start-in-tray"
		}
		data, err := os.ReadFile(a.Path())
		if err != nil || !strings.Contains(string(data), want+"\n") {
			t.Fatalf("want %q in %q: %v", want, data, err)
		}
	}
}

func TestSaveSettingsPrivacyOfflineKeepsFile(t *testing.T) {
	file := m6sTestSettings(t)
	a := m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	if err := b.SaveSettings(ctx, model.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	before := m6sTestFile(t, file)
	drain(b)
	pw.fakeWA.setConnected(false)
	s := model.DefaultSettings()
	s.ReadReceipts, s.Theme, s.StartAtLogin = false, "dark", true
	if err := b.SaveSettings(ctx, s); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline privacy change: %v", err)
	}
	if after := m6sTestFile(t, file); !bytes.Equal(before, after) {
		t.Fatalf("file changed:\n%s\n%s", before, after)
	}
	if a.Enabled() || len(m6sTestSettingsEvents(b)) != 0 || len(pw.setLog()) != 0 {
		t.Fatal("side effects after a refused save")
	}
	// The server refusing is the same.
	pw.fakeWA.setConnected(true)
	pw.setErr = func(types.PrivacySettingType, types.PrivacySetting, int) error { return errors.New("not-authorized") }
	if err := b.SaveSettings(ctx, s); err == nil {
		t.Fatal("server error ignored")
	}
	if after := m6sTestFile(t, file); !bytes.Equal(before, after) || a.Enabled() {
		t.Fatal("file or autostart changed after a server error")
	}
}

func TestSaveSettingsAutostartFailureRollsBackPrivacy(t *testing.T) {
	file := m6sTestSettings(t)
	a := m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	ctx := context.Background()
	setLocalReadReceipts(t, true) // known: rolled back to on (unknown: privacy_cas_test.go)
	before := m6sTestFile(t, file)
	// A symlink where the entry goes makes autostart fail.
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "x"), a.Path()); err != nil {
		t.Fatal(err)
	}
	s := model.DefaultSettings()
	s.ReadReceipts, s.BlockUnknown, s.StartAtLogin, s.Theme = false, true, true, "dark"
	if err := b.SaveSettings(ctx, s); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("err %v", err)
	}
	if pw.p.ReadReceipts != types.PrivacySettingAll || pw.p.Messages != types.PrivacySettingAll {
		t.Fatalf("privacy not rolled back: %+v %v", pw.p, pw.setLog())
	}
	if !bytes.Equal(m6sTestFile(t, file), before) || len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("persisted or published after the failure")
	}
}

func TestSaveSettingsWriteFailureRollsBack(t *testing.T) {
	m6sTestSettings(t)
	a := m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	setLocalReadReceipts(t, true) // known: rolled back to on
	_ = settings.CloseSettings()  // every write now fails
	s := model.DefaultSettings()
	s.ReadReceipts, s.StartAtLogin = false, true
	if err := b.SaveSettings(context.Background(), s); err == nil {
		t.Fatal("write failure ignored")
	}
	if a.Enabled() || pw.p.ReadReceipts != types.PrivacySettingAll {
		t.Fatalf("not rolled back: autostart %v privacy %+v", a.Enabled(), pw.p)
	}
	// The autostart rollback itself failing is only logged.
	a2 := m6sTestAutostart(t)
	if err := a2.Set(true); err != nil {
		t.Fatal(err)
	}
	s.ReadReceipts, s.StartAtLogin = true, false
	if err := os.Chmod(a2.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(a2.dir, 0o755)
	if os.Getuid() != 0 {
		if err := b.SaveSettings(context.Background(), s); err == nil {
			t.Fatal("autostart removal in a read-only dir succeeded")
		}
	}
	_ = os.Chmod(a2.dir, 0o755)
	_ = os.Remove(a2.Path())
	if err := b.SaveSettings(context.Background(), s); err == nil {
		t.Fatal("write failure ignored")
	}
}

func TestSaveSettingsNotificationSwitch(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	tray := &fakeTray{}
	b.tray = tray
	s := model.DefaultSettings()
	s.MessageNotifications = false
	if err := b.SaveSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if settings.GetNotificationsEnabled() {
		t.Fatal("switch not turned off")
	}
	evs := drain(b)
	tog := ofType(evs, model.EventNotificationsToggled)
	set := ofType(evs, model.EventSettingsChanged)
	if len(tog) != 1 || tog[0].Enabled || len(set) != 1 || set[0].Settings.MessageNotifications {
		t.Fatalf("events %+v", evs)
	}
	tray.mu.Lock()
	sent := slices.Clone(tray.sent)
	tray.mu.Unlock()
	if !slices.Equal(sent, []string{trayNotifStateOff}) {
		t.Fatalf("tray %v", sent)
	}
	// Saving again without a change does not toggle.
	if err := b.SaveSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if len(ofType(drain(b), model.EventNotificationsToggled)) != 0 {
		t.Fatal("toggled without a change")
	}
	// Another field's save keeps the switch.
	s.Theme = "dark"
	if err := b.SaveSettings(context.Background(), s); err != nil || settings.GetNotificationsEnabled() {
		t.Fatalf("switch lost: %v", err)
	}
	if got, _ := b.LoadSettings(context.Background()); got.MessageNotifications {
		t.Fatal("load turned it on")
	}
}

func TestSaveSettingsEventCopy(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	s := model.DefaultSettings()
	s.ThemeColors = model.ThemeColors{"Chat Bubble": {"sent": "#ffd6a5"}}
	if err := b.SaveSettings(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	evs := m6sTestSettingsEvents(b)
	if len(evs) != 1 {
		t.Fatalf("events %d", len(evs))
	}
	evs[0].ThemeColors["Chat Bubble"]["sent"] = "#000000"
	s.ThemeColors["Chat Bubble"]["sent"] = "#111111"
	got, _ := b.LoadSettings(context.Background())
	if got.ThemeColors["Chat Bubble"]["sent"] != "#ffd6a5" {
		t.Fatalf("stored palette aliased: %v", got.ThemeColors)
	}
	// publishSettings copies too.
	b.publishSettings(got)
	ev := m6sTestSettingsEvents(b)[0]
	ev.ThemeColors["Chat Bubble"]["sent"] = "#222222"
	if got.ThemeColors["Chat Bubble"]["sent"] != "#ffd6a5" {
		t.Fatal("publishSettings aliased")
	}
}

func TestSaveSettingsCancelled(t *testing.T) {
	file := m6sTestSettings(t)
	a := m6sTestAutostart(t)
	b, pw := m6sTestPrivacy(t)
	setLocalReadReceipts(t, true) // known: rolled back to on
	before := m6sTestFile(t, file)
	ctx, cancel := context.WithCancel(context.Background())
	// The caller gives up after the server accepted the change but before
	// the file is written: the change is undone, nothing persisted.
	pw.setErr = func(_ types.PrivacySettingType, _ types.PrivacySetting, try int) error {
		if try == 1 {
			cancel()
		}
		return nil
	}
	s := model.DefaultSettings()
	s.ReadReceipts, s.StartAtLogin = false, true
	if err := b.SaveSettings(ctx, s); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if pw.p.ReadReceipts != types.PrivacySettingAll || a.Enabled() {
		t.Fatalf("not undone: %+v autostart %v", pw.p, a.Enabled())
	}
	if !bytes.Equal(m6sTestFile(t, file), before) || len(m6sTestSettingsEvents(b)) != 0 {
		t.Fatal("persisted after cancel")
	}
}

func TestCustomCSSLimit(t *testing.T) {
	m6sTestSettings(t)
	b, _ := newPairedFake(t)
	ctx := context.Background()
	if css, err := b.CustomCSS(ctx); err != nil || css != "" {
		t.Fatalf("none: %q %v", css, err)
	}
	max := strings.Repeat("a", model.MaxCustomCSS)
	if err := b.SetCustomCSS(ctx, max); err != nil {
		t.Fatalf("at limit: %v", err)
	}
	if css, err := b.CustomCSS(ctx); err != nil || len(css) != model.MaxCustomCSS {
		t.Fatalf("read at limit: %d %v", len(css), err)
	}
	for name, css := range map[string]string{"over": max + "a", "bad UTF-8": "a\xffb", "NUL": "a\x00b"} {
		if err := b.SetCustomCSS(ctx, css); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if css, _ := b.CustomCSS(ctx); len(css) != model.MaxCustomCSS {
		t.Fatal("refused write changed the file")
	}
	path := filepath.Join(misc.ConfigDir, "custom.css")
	if err := os.WriteFile(path, []byte(max+"a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CustomCSS(ctx); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("over-limit file: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("a", settings.MaxCustomCSSFile+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CustomCSS(ctx); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("huge file: %v", err)
	}
	_ = os.Remove(path)
	if err := os.Symlink(filepath.Join(t.TempDir(), "x.css"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CustomCSS(ctx); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("symlink read: %v", err)
	}
	if err := b.SetCustomCSS(ctx, "x"); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("symlink write: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.CustomCSS(cctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := b.SetCustomCSS(cctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	markClosing(b)
	if _, err := b.CustomCSS(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SetCustomCSS(ctx, ""); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestNotificationPreviewPrivacy(t *testing.T) {
	m6sTestSettings(t)
	m := model.Message{ID: "id", ChatID: "chat", SenderName: "Bob", Text: "the secret plan"}
	g := model.Chat{Name: "Team", Kind: model.ChatGroup}
	if n := notificationFor(m, g); n.Body != "Bob: the secret plan" {
		t.Fatalf("previews on: %+v", n)
	}
	if err := settings.Update(func(mm map[string]any) { mm[keyShowPreviews] = false }); err != nil {
		t.Fatal(err)
	}
	for _, c := range []model.Chat{g, {Name: "Alice"}, {}} {
		n := notificationFor(m, c)
		if n.Body != "New message" || strings.Contains(n.Title+n.Body, "secret") || n.ChatID != "chat" || n.MessageID != "id" {
			t.Fatalf("previews off: %+v", n)
		}
	}
	if n := notificationFor(m, g); n.Title != "Team" {
		t.Fatalf("title changed: %+v", n)
	}
}

func TestTrayTogglePublishesSettings(t *testing.T) {
	m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	if !b.trayCommandHandler(trayCmdToggleNotifications) {
		t.Fatal("toggle not handled")
	}
	evs := drain(b)
	tog := ofType(evs, model.EventNotificationsToggled)
	set := ofType(evs, model.EventSettingsChanged)
	if len(tog) != 1 || tog[0].Enabled || len(set) != 1 || set[0].Settings.MessageNotifications {
		t.Fatalf("events %+v", evs)
	}
	// A failed write publishes nothing.
	_ = settings.CloseSettings()
	if err := b.SetNotificationsEnabled(true); err == nil {
		t.Fatal("write failure ignored")
	}
	if len(drain(b)) != 0 {
		t.Fatal("published after a failed toggle")
	}
}

// TestSettingsLanguageMigrates: a display name saved by the old app loads
// as its code and the next save stores the code; a save given a name
// stores the code too.
func TestSettingsLanguageMigrates(t *testing.T) {
	file := m6sTestSettings(t)
	m6sTestAutostart(t)
	b, _ := newPairedFake(t)
	ctx := context.Background()
	if err := settings.Update(func(m map[string]any) { m[keyLanguage] = "English" }); err != nil {
		t.Fatal(err)
	}
	s, err := b.LoadSettings(ctx)
	if err != nil || s.Language != "en" {
		t.Fatalf("loaded %q %v", s.Language, err)
	}
	if err := b.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if got := settings.Snapshot()[keyLanguage]; got != "en" || !bytes.Contains(m6sTestFile(t, file), []byte(`"language":"en"`)) {
		t.Fatalf("stored %v", got)
	}
	s.Language = "ENGLISH"
	got, err := b.SaveSettingsFrom(ctx, s, s)
	if err != nil || got.Language != "en" || settings.Snapshot()[keyLanguage] != "en" {
		t.Fatalf("saved name: %q %v (stored %v)", got.Language, err, settings.Snapshot()[keyLanguage])
	}
	if evs := m6sTestSettingsEvents(b); len(evs) == 0 || evs[len(evs)-1].Language != "en" {
		t.Fatalf("event %+v", evs)
	}
}
