package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestTrayIconStyle(t *testing.T) {
	if TrayIcons[0] != TrayIconAuto {
		t.Fatalf("the default is not first: %q", TrayIcons)
	}
	for _, setting := range TrayIcons {
		light, dark := setting, setting // a chosen look stays in both modes
		if setting == TrayIconAuto {
			light, dark = "color", "white"
		}
		if got := TrayIconStyle(setting, false); got != light {
			t.Errorf("%s in the light mode: %q, want %q", setting, got, light)
		}
		if got := TrayIconStyle(setting, true); got != dark {
			t.Errorf("%s in the dark mode: %q, want %q", setting, got, dark)
		}
		s := DefaultSettings()
		s.TrayIcon = setting
		if err := s.Validate(); err != nil {
			t.Errorf("%s: %v", setting, err)
		}
	}
}

func TestSettingsDefaults(t *testing.T) {
	d := DefaultSettings()
	if d.Theme != "system" || d.ThemeColors != nil || d.Language != "system" || d.FontScale != 100 || d.Renderer != "auto" || d.TrayIcon != "auto" {
		t.Fatalf("defaults: %+v", d)
	}
	if d.IncomingCallRingtone != SoundPresetClassic || d.IncomingMessageSound != SoundPresetClassic {
		t.Fatalf("sound defaults: ringtone %q, message %q", d.IncomingCallRingtone, d.IncomingMessageSound)
	}
	// React defaults, except EnterIsSend (true) and MinimizeToTray (false).
	on := map[string]bool{
		"ReadReceipts": d.ReadReceipts, "MessageNotifications": d.MessageNotifications,
		"ShowPreviews": d.ShowPreviews, "ShowReactionNotifications": d.ShowReactionNotifications,
		"StatusReactions": d.StatusReactions, "CallNotifications": d.CallNotifications,
		"IncomingCallSounds": d.IncomingCallSounds, "IncomingSounds": d.IncomingSounds,
		"OutgoingSounds": d.OutgoingSounds, "SpellCheck": d.SpellCheck,
		"ReplaceTextWithEmojis": d.ReplaceTextWithEmojis, "EnterIsSend": d.EnterIsSend,
	}
	for k, v := range on {
		if !v {
			t.Errorf("%s default off", k)
		}
	}
	off := map[string]bool{
		"BlockUnknown": d.BlockUnknown, "DisableLinkPreviews": d.DisableLinkPreviews,
		"AskDownloadLocation": d.AskDownloadLocation,
		"StartAtLogin":        d.StartAtLogin, "MinimizeToTray": d.MinimizeToTray,
		"SecurityNotifications": d.SecurityNotifications,
		"ReplyToSelection":      d.ReplyToSelection,
	}
	for k, v := range off {
		if v {
			t.Errorf("%s default on", k)
		}
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	if len(Renderers) != 4 || Renderers[0] != "auto" {
		t.Fatalf("Renderers %v", Renderers)
	}
	if len(FontScales) != 8 || FontScales[0] != 80 || FontScales[7] != 150 || MaxCustomCSS != 1<<20 {
		t.Fatalf("FontScales %v MaxCustomCSS %d", FontScales, MaxCustomCSS)
	}
}

func colors(groups, labels int, val string) ThemeColors {
	tc := ThemeColors{}
	for g := range groups {
		m := map[string]string{}
		for l := range labels {
			m[fmt.Sprintf("label %d", l)] = val
		}
		tc[fmt.Sprintf("group %d", g)] = m
	}
	return tc
}

func TestSettingsValidate(t *testing.T) {
	with := func(f func(s *Settings)) Settings {
		s := DefaultSettings()
		f(&s)
		return s
	}
	bad := map[string]Settings{
		"theme empty":                 with(func(s *Settings) { s.Theme = "" }),
		"theme unknown":               with(func(s *Settings) { s.Theme = "blue" }),
		"theme case":                  with(func(s *Settings) { s.Theme = "Dark" }),
		"tray icon empty":             with(func(s *Settings) { s.TrayIcon = "" }),
		"tray icon unknown":           with(func(s *Settings) { s.TrayIcon = "symbolic" }),
		"font 85":                     with(func(s *Settings) { s.FontScale = 85 }),
		"font 0":                      with(func(s *Settings) { s.FontScale = 0 }),
		"font 160":                    with(func(s *Settings) { s.FontScale = 160 }),
		"font negative":               with(func(s *Settings) { s.FontScale = -100 }),
		"language empty":              with(func(s *Settings) { s.Language = "" }),
		"language 36":                 with(func(s *Settings) { s.Language = strings.Repeat("a", 36) }),
		"language space":              with(func(s *Settings) { s.Language = "en US" }),
		"language under":              with(func(s *Settings) { s.Language = "en_US" }),
		"language unicode":            with(func(s *Settings) { s.Language = "fré" }),
		"language newline":            with(func(s *Settings) { s.Language = "en\n" }),
		"renderer empty":              with(func(s *Settings) { s.Renderer = "" }),
		"renderer unknown":            with(func(s *Settings) { s.Renderer = "metal" }),
		"renderer case":               with(func(s *Settings) { s.Renderer = "GL" }),
		"renderer ngl":                with(func(s *Settings) { s.Renderer = "ngl" }),
		"renderer space":              with(func(s *Settings) { s.Renderer = "gl " }),
		"call tone bad":               with(func(s *Settings) { s.IncomingCallRingtone = "unknown" }),
		"message tone bad":            with(func(s *Settings) { s.IncomingMessageSound = "unknown" }),
		"custom call without file":    with(func(s *Settings) { s.IncomingCallRingtone = SoundPresetCustom }),
		"custom message without file": with(func(s *Settings) { s.IncomingMessageSound = SoundPresetCustom }),
		"call sound path too long":    with(func(s *Settings) { s.IncomingCallSoundFile = strings.Repeat("a", maxSoundFilePathLen+1) }),
		"call tone of messages":       with(func(s *Settings) { s.IncomingCallRingtone = SoundPresetBong }),
		"message tone of calls":       with(func(s *Settings) { s.IncomingMessageSound = SoundPresetPhone }),
		"call sound absolute":         with(func(s *Settings) { s.IncomingCallSoundFile = "/etc/a.ogg" }),
		"message sound elsewhere":     with(func(s *Settings) { s.IncomingMessageSoundFile = "../a.ogg" }),
		"message sound path NUL":      with(func(s *Settings) { s.IncomingMessageSoundFile = "bad\x00path" }),
		"colour 5 digits":             with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "#12345"}} }),
		"colour no hash":              with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "123456"}} }),
		"colour non hex":              with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "#12345g"}} }),
		"colour empty":                with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": ""}} }),
		"colour 9 digits":             with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "#123456789"}} }),
		"colour css name":             with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "red"}} }),
		"colour injection":            with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l": "#fff; }"}} }),
		"65 groups":                   with(func(s *Settings) { s.ThemeColors = colors(65, 1, "#fff") }),
		"65 labels":                   with(func(s *Settings) { s.ThemeColors = colors(1, 65, "#fff") }),
		"huge map":                    with(func(s *Settings) { s.ThemeColors = colors(1000, 1000, "#fff") }),
		"group with brace":            with(func(s *Settings) { s.ThemeColors = ThemeColors{"G}": {"l": "#fff"}} }),
		"group injection":             with(func(s *Settings) { s.ThemeColors = ThemeColors{"a{color:red}/*": {"l": "#fff"}} }),
		"group empty":                 with(func(s *Settings) { s.ThemeColors = ThemeColors{"": {"l": "#fff"}} }),
		"group 65 bytes":              with(func(s *Settings) { s.ThemeColors = ThemeColors{strings.Repeat("g", 65): {"l": "#fff"}} }),
		"group unicode":               with(func(s *Settings) { s.ThemeColors = ThemeColors{"grüße": {"l": "#fff"}} }),
		"group newline":               with(func(s *Settings) { s.ThemeColors = ThemeColors{"g\n": {"l": "#fff"}} }),
		"label semicolon":             with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"l;x": "#fff"}} }),
		"label empty":                 with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"": "#fff"}} }),
		"label 65 bytes":              with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {strings.Repeat("l", 65): "#fff"}} }),
		"label quote":                 with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {`l"`: "#fff"}} }),
		"bad colour in many": with(func(s *Settings) {
			tc := colors(64, 64, "#fff")
			tc["group 63"]["label 63"] = "#ff"
			s.ThemeColors = tc
		}),
	}
	for name, s := range bad {
		if err := s.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Validate = %v, want ErrInvalid", name, err)
		}
	}
	good := map[string]Settings{
		"light":          with(func(s *Settings) { s.Theme = "light" }),
		"dark":           with(func(s *Settings) { s.Theme = "dark" }),
		"font 80":        with(func(s *Settings) { s.FontScale = 80 }),
		"font 130":       with(func(s *Settings) { s.FontScale = 130 }),
		"font 150":       with(func(s *Settings) { s.FontScale = 150 }),
		"language 35":    with(func(s *Settings) { s.Language = strings.Repeat("a", 35) }),
		"language tag":   with(func(s *Settings) { s.Language = "zh-Hant-TW" }),
		"language num":   with(func(s *Settings) { s.Language = "es-419" }),
		"renderer cairo": with(func(s *Settings) { s.Renderer = "cairo" }),
		"renderer gl":    with(func(s *Settings) { s.Renderer = "gl" }),
		"renderer vk":    with(func(s *Settings) { s.Renderer = "vulkan" }),
		"telephone call": with(func(s *Settings) { s.IncomingCallRingtone = SoundPresetPhone }),
		"soft message":   with(func(s *Settings) { s.IncomingMessageSound = SoundPresetSoft }),
		"custom call": with(func(s *Settings) {
			s.IncomingCallRingtone, s.IncomingCallSoundFile = SoundPresetCustom, "call.ogg"
		}),
		"custom message": with(func(s *Settings) {
			s.IncomingMessageSound, s.IncomingMessageSoundFile = SoundPresetCustom, "message.wav"
		}),
		"security on": with(func(s *Settings) { s.SecurityNotifications = true }),
		"colours":     with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": {"a": "#abc", "b": "#AABBCC", "c": "#aabbcc80"}} }),
		"64x64":       with(func(s *Settings) { s.ThemeColors = colors(64, 64, "#000000") }),
		"empty group": with(func(s *Settings) { s.ThemeColors = ThemeColors{"G": nil} }),
		"empty map":   with(func(s *Settings) { s.ThemeColors = ThemeColors{} }),
		"react names": with(func(s *Settings) {
			s.ThemeColors = ThemeColors{"Button": {"toggle circle": "#ffffff", "bg_hover-2": "#000"}}
		}),
		"64-byte keys": with(func(s *Settings) {
			s.ThemeColors = ThemeColors{strings.Repeat("G", 64): {strings.Repeat("l", 64): "#fff"}}
		}),
	}
	for name, s := range good {
		if err := s.Validate(); err != nil {
			t.Errorf("%s: Validate = %v", name, err)
		}
	}
}
