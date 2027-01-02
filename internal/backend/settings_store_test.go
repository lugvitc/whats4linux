package backend

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

// m6sTestCustom is a non-default Settings touching every field.
func m6sTestCustom() model.Settings {
	s := model.DefaultSettings()
	s.Theme, s.Language, s.FontScale, s.Renderer = "dark", "pt-BR", 130, "vulkan"
	s.ThemeColors = model.ThemeColors{"Chat Bubble": {"sent": "#ffd6a5", "received": "#FFF"}, "App_x-1": {"bg": "#11223344"}}
	s.ReadReceipts, s.BlockUnknown, s.DisableLinkPreviews = false, true, true
	s.ShowPreviews, s.ShowReactionNotifications, s.StatusReactions = false, false, false
	s.CallNotifications, s.IncomingCallSounds, s.IncomingSounds, s.OutgoingSounds = false, false, false, false
	s.IncomingCallRingtone, s.IncomingMessageSound = model.SoundPresetPhone, model.SoundPresetSoft
	s.IncomingCallSoundFile, s.IncomingMessageSoundFile = "call-custom.ogg", "message-custom.wav"
	s.StartAtLogin, s.MinimizeToTray, s.TrayIcon = true, true, trayicon.Black
	s.SpellCheck, s.ReplaceTextWithEmojis, s.EnterIsSend = false, false, false
	s.ReplyToSelection = true
	s.AskDownloadLocation = true
	s.SecurityNotifications = true
	return s
}

// m6sTestJSON round-trips m through JSON, as the file does.
func m6sTestJSON(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSettingsMapRoundTrip(t *testing.T) {
	for _, s := range []model.Settings{model.DefaultSettings(), m6sTestCustom()} {
		// MessageNotifications is not stored here.
		s.MessageNotifications = model.DefaultSettings().MessageNotifications
		m := settingsToMap(nil, s)
		if got := settingsFromMap(m); !reflect.DeepEqual(got, s) {
			t.Fatalf("in memory:\n got %+v\nwant %+v", got, s)
		}
		if got := settingsFromMap(m6sTestJSON(t, m)); !reflect.DeepEqual(got, s) {
			t.Fatalf("through JSON:\n got %+v\nwant %+v", got, s)
		}
	}
	// Every key constant is written; none is the switch's.
	m := settingsToMap(nil, m6sTestCustom())
	want := 0
	for _, k := range []string{keyTheme, keyThemeColors, keyReadReceipts, keyBlockUnknown, keyDisableLinkPreviews,
		keyShowPreviews, keyShowReactionNotifications, keyStatusReactions, keyCallNotifications, keyIncomingCallSounds, keyAskDownloadLocation,
		keyIncomingCallRingtone, keyIncomingCallSoundFile, keyIncomingSounds, keyIncomingMessageSound, keyIncomingMessageSoundFile, keyOutgoingSounds, keyStartAtLogin, keyMinimizeToTray, keyTrayIcon, keyLanguage, keyFontScale,
		keySpellCheck, keyReplaceTextWithEmojis, keyEnterIsSend, keyReplyToSelection, keyRenderer, keySecurityNotifications} {
		if _, ok := m[k]; !ok {
			t.Errorf("key %s not written", k)
		}
		want++
	}
	if len(m) != want {
		t.Errorf("%d keys written", len(m))
	}
	// MessageNotifications off is not read back from the map.
	s := m6sTestCustom()
	s.MessageNotifications = false
	if !settingsFromMap(settingsToMap(nil, s)).MessageNotifications {
		t.Error("MessageNotifications read from the map")
	}
}

func TestSettingsFromMapFallbacks(t *testing.T) {
	d := model.DefaultSettings()
	english := func(s *model.Settings) { s.Language = "en" }
	if got := settingsFromMap(nil); !reflect.DeepEqual(got, d) {
		t.Fatalf("nil map %+v", got)
	}
	if got := settingsFromMap(map[string]any{}); !reflect.DeepEqual(got, d) {
		t.Fatalf("missing keys %+v", got)
	}
	groups65 := map[string]any{}
	for i := range 65 {
		groups65[fmt.Sprintf("g%d", i)] = map[string]any{"a": "#fff"}
	}
	labels65 := map[string]any{}
	for i := range 65 {
		labels65[fmt.Sprintf("l%d", i)] = "#fff"
	}
	for _, c := range []struct {
		name string
		m    map[string]any
		want func(*model.Settings) // the expected change from the defaults
	}{
		{"wrong bool types", map[string]any{keyReadReceipts: "no", keyShowPreviews: 0, keyEnterIsSend: nil}, nil},
		{"fontScale 85", map[string]any{keyFontScale: 85.0}, nil},
		{"fontScale fractional", map[string]any{keyFontScale: 110.5}, nil},
		{"fontScale string", map[string]any{keyFontScale: "110"}, nil},
		{"fontScale huge", map[string]any{keyFontScale: 1e300}, nil},
		{"fontScale int64 huge", map[string]any{keyFontScale: int64(1) << 40}, nil},
		{"fontScale bad json.Number", map[string]any{keyFontScale: json.Number("1.5")}, nil},
		{"fontScale json.Number", map[string]any{keyFontScale: json.Number("120")}, func(s *model.Settings) { s.FontScale = 120 }},
		{"fontScale int64", map[string]any{keyFontScale: int64(90)}, func(s *model.Settings) { s.FontScale = 90 }},
		// A file saved before the range went up to 150 still loads; the new
		// sizes load; a size between or beyond the list does not.
		{"fontScale 80", map[string]any{keyFontScale: 80.0}, func(s *model.Settings) { s.FontScale = 80 }},
		{"fontScale 130", map[string]any{keyFontScale: 130.0}, func(s *model.Settings) { s.FontScale = 130 }},
		{"fontScale 140", map[string]any{keyFontScale: 140.0}, func(s *model.Settings) { s.FontScale = 140 }},
		{"fontScale 150", map[string]any{keyFontScale: 150.0}, func(s *model.Settings) { s.FontScale = 150 }},
		{"fontScale 145", map[string]any{keyFontScale: 145.0}, nil},
		{"fontScale 160", map[string]any{keyFontScale: 160.0}, nil},
		{"fontScale 70", map[string]any{keyFontScale: 70.0}, nil},
		{"fontScale negative", map[string]any{keyFontScale: -150.0}, nil},
		{"theme blue", map[string]any{keyTheme: "blue"}, nil},
		{"theme number", map[string]any{keyTheme: 1}, nil},
		{"tray icon", map[string]any{keyTrayIcon: "white"}, func(s *model.Settings) { s.TrayIcon = trayicon.White }},
		{"tray icon automatic", map[string]any{keyTrayIcon: "auto"}, func(s *model.Settings) { s.TrayIcon = model.TrayIconAuto }},
		{"tray icon unknown", map[string]any{keyTrayIcon: "symbolic"}, nil},
		{"tray icon wrong type", map[string]any{keyTrayIcon: true}, nil},
		{"call ringtone unknown", map[string]any{keyIncomingCallRingtone: "unknown"}, nil},
		{"call ringtone wrong type", map[string]any{keyIncomingCallRingtone: 1}, nil},
		{"call ringtone", map[string]any{keyIncomingCallRingtone: model.SoundPresetPhone}, func(s *model.Settings) { s.IncomingCallRingtone = model.SoundPresetPhone }},
		{"call ringtone of messages", map[string]any{keyIncomingCallRingtone: model.SoundPresetSoft}, nil},
		{"call ringtone custom without file", map[string]any{keyIncomingCallRingtone: model.SoundPresetCustom}, nil},
		{"call ringtone custom with file", map[string]any{keyIncomingCallRingtone: model.SoundPresetCustom, keyIncomingCallSoundFile: "call.ogg"}, func(s *model.Settings) {
			s.IncomingCallRingtone, s.IncomingCallSoundFile = model.SoundPresetCustom, "call.ogg"
		}},
		{"call sound path too long", map[string]any{keyIncomingCallSoundFile: strings.Repeat("a", 4097)}, nil},
		{"call sound path wrong type", map[string]any{keyIncomingCallSoundFile: 1}, nil},
		{"message sound unknown", map[string]any{keyIncomingMessageSound: "unknown"}, nil},
		{"message sound wrong type", map[string]any{keyIncomingMessageSound: 1}, nil},
		{"message sound soft", map[string]any{keyIncomingMessageSound: model.SoundPresetSoft}, func(s *model.Settings) { s.IncomingMessageSound = model.SoundPresetSoft }},
		{"message sound custom without file", map[string]any{keyIncomingMessageSound: model.SoundPresetCustom}, nil},
		{"message sound custom with file", map[string]any{keyIncomingMessageSound: model.SoundPresetCustom, keyIncomingMessageSoundFile: "message.wav"}, func(s *model.Settings) {
			s.IncomingMessageSound, s.IncomingMessageSoundFile = model.SoundPresetCustom, "message.wav"
		}},
		{"message sound path NUL", map[string]any{keyIncomingMessageSoundFile: "bad\x00path"}, nil},
		{"language with space", map[string]any{keyLanguage: "en US"}, nil},
		{"language empty", map[string]any{keyLanguage: ""}, nil},
		{"language too long", map[string]any{keyLanguage: strings.Repeat("a", 36)}, nil},
		{"language system", map[string]any{keyLanguage: "system"}, nil},
		{"language ok", map[string]any{keyLanguage: "de"}, func(s *model.Settings) { s.Language = "de" }},
		// The old React app saved display names: they load as codes.
		{"language display name", map[string]any{keyLanguage: "English"}, english},
		{"language name any case", map[string]any{keyLanguage: "eNGLISH"}, english},
		{"language code any case", map[string]any{keyLanguage: "EN"}, english},
		{"language padded code", map[string]any{keyLanguage: " en "}, english},
		{"language legacy name", map[string]any{keyLanguage: "Spanish"}, func(s *model.Settings) { s.Language = "es" }},
		{"language unknown tag kept", map[string]any{keyLanguage: "xx-YY"}, func(s *model.Settings) { s.Language = "xx-YY" }},
		{"language blank", map[string]any{keyLanguage: "   "}, nil},
		{"renderer metal", map[string]any{keyRenderer: "metal"}, nil},
		{"renderer empty", map[string]any{keyRenderer: ""}, nil},
		{"renderer ngl", map[string]any{keyRenderer: "ngl"}, nil},
		{"renderer gl", map[string]any{keyRenderer: "gl"}, func(s *model.Settings) { s.Renderer = "gl" }},
		{"colours not an object", map[string]any{keyThemeColors: "red"}, nil},
		{"colour #12345", map[string]any{keyThemeColors: map[string]any{"g": map[string]any{"a": "#12345"}}}, nil},
		{"colour not a string", map[string]any{keyThemeColors: map[string]any{"g": map[string]any{"a": 1}}}, nil},
		{"group not an object", map[string]any{keyThemeColors: map[string]any{"g": "x"}}, nil},
		{"bad group name", map[string]any{keyThemeColors: map[string]any{"g{}": map[string]any{"a": "#fff"}}}, nil},
		{"bad label name", map[string]any{keyThemeColors: map[string]any{"g": map[string]any{"a;": "#fff"}}}, nil},
		{"65 groups", map[string]any{keyThemeColors: groups65}, nil},
		{"65 labels", map[string]any{keyThemeColors: map[string]any{"g": labels65}}, nil},
		{"one bad colour among good ones", map[string]any{keyThemeColors: map[string]any{
			"g": map[string]any{"a": "#fff", "b": "nope"}, "h": map[string]any{"c": "#12345"}}},
			func(s *model.Settings) { s.ThemeColors = model.ThemeColors{"g": {"a": "#fff"}} }},
		{"typed palette", map[string]any{keyThemeColors: model.ThemeColors{"g": {"a": "#abc"}}},
			func(s *model.Settings) { s.ThemeColors = model.ThemeColors{"g": {"a": "#abc"}} }},
		{"typed nested map", map[string]any{keyThemeColors: map[string]map[string]string{"g": {"a": "#abc"}}},
			func(s *model.Settings) { s.ThemeColors = model.ThemeColors{"g": {"a": "#abc"}} }},
		{"string-map group", map[string]any{keyThemeColors: map[string]any{"g": map[string]string{"a": "#abc"}}},
			func(s *model.Settings) { s.ThemeColors = model.ThemeColors{"g": {"a": "#abc"}} }},
		{"good fields survive bad neighbours", map[string]any{keyTheme: "dark", keyFontScale: 85.0, keyLanguage: 3, keyBlockUnknown: true},
			func(s *model.Settings) { s.Theme, s.BlockUnknown = "dark", true }},
		{"switch key ignored", map[string]any{"notifications_enabled": false}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			want := model.DefaultSettings()
			if c.want != nil {
				c.want(&want)
			}
			got := settingsFromMap(c.m)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("\n got %+v\nwant %+v", got, want)
			}
			if err := got.Validate(); err != nil {
				t.Fatalf("result invalid: %v", err)
			}
		})
	}
}

func TestSettingsToMapKeepsUnknown(t *testing.T) {
	base := map[string]any{"future": []any{1.0}, "notifications_enabled": false, keyThemeColors: map[string]any{"old": "x"}, keyTheme: "light"}
	s := m6sTestCustom()
	s.ThemeColors = nil
	m := settingsToMap(base, s)
	if m["future"] == nil || m["notifications_enabled"] != false || m[keyTheme] != "dark" {
		t.Fatalf("map %v", m)
	}
	if _, ok := m[keyThemeColors]; ok {
		t.Fatal("nil palette kept the old key")
	}
	if base[keyTheme] != "light" || base[keyThemeColors] == nil {
		t.Fatal("base mutated")
	}
	// The written palette never aliases s's maps.
	s = m6sTestCustom()
	m = settingsToMap(nil, s)
	m[keyThemeColors].(map[string]any)["Chat Bubble"].(map[string]any)["sent"] = "#000"
	if s.ThemeColors["Chat Bubble"]["sent"] != "#ffd6a5" {
		t.Fatal("palette aliased")
	}
}

func TestSettingsSvcClone(t *testing.T) {
	s := m6sTestCustom()
	c := settingsSvcClone(s)
	c.ThemeColors["Chat Bubble"]["sent"] = "#000"
	c.ThemeColors["new"] = map[string]string{}
	if s.ThemeColors["Chat Bubble"]["sent"] != "#ffd6a5" || s.ThemeColors["new"] != nil {
		t.Fatal("clone shares the palette")
	}
	if settingsSvcClone(model.DefaultSettings()).ThemeColors != nil {
		t.Fatal("nil palette")
	}
}
