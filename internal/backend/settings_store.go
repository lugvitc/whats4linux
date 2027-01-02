package backend

import (
	"encoding/json"
	"maps"
	"math"
	"slices"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// app_settings.json keys of model.Settings (React's names where React had
// the setting). MessageNotifications is stored under the backend-owned
// notifications_enabled switch (internal/settings), not here.
const (
	keyTheme                     = "theme"
	keyThemeColors               = "themeColors"
	keyReadReceipts              = "readReceipts"
	keyBlockUnknown              = "blockUnknown"
	keyDisableLinkPreviews       = "disableLinkPreviews"
	keyShowPreviews              = "showPreviews"
	keyShowReactionNotifications = "showReactionNotifications"
	keyStatusReactions           = "statusReactions"
	keyCallNotifications         = "callNotifications"
	keyIncomingCallSounds        = "incomingCallSounds"
	keyIncomingCallRingtone      = "incomingCallRingtone"
	keyIncomingCallSoundFile     = "incomingCallSoundFile"
	keyIncomingSounds            = "incomingSounds"
	keyIncomingMessageSound      = "incomingMessageSound"
	keyIncomingMessageSoundFile  = "incomingMessageSoundFile"
	keyOutgoingSounds            = "outgoingSounds"
	keyAskDownloadLocation       = "askDownloadLocation"
	keyStartAtLogin              = "startAtLogin"
	keyMinimizeToTray            = "minimizeToTray"
	keyTrayIcon                  = "trayIcon"
	keyLanguage                  = "language"
	keyFontScale                 = "fontScale"
	keySpellCheck                = "spellCheck"
	keyReplaceTextWithEmojis     = "replaceTextWithEmojis"
	keyEnterIsSend               = "enterIsSend"
	keyReplyToSelection          = "replyToSelection"
	keyRenderer                  = "renderer"
	keySecurityNotifications     = "securityNotifications"
)

// settingsSvcBools maps the boolean keys to their Settings fields.
func settingsSvcBools(s *model.Settings) map[string]*bool {
	return map[string]*bool{
		keyReadReceipts:              &s.ReadReceipts,
		keyBlockUnknown:              &s.BlockUnknown,
		keyDisableLinkPreviews:       &s.DisableLinkPreviews,
		keyShowPreviews:              &s.ShowPreviews,
		keyShowReactionNotifications: &s.ShowReactionNotifications,
		keyStatusReactions:           &s.StatusReactions,
		keyCallNotifications:         &s.CallNotifications,
		keyIncomingCallSounds:        &s.IncomingCallSounds,
		keyIncomingSounds:            &s.IncomingSounds,
		keyOutgoingSounds:            &s.OutgoingSounds,
		keyAskDownloadLocation:       &s.AskDownloadLocation,
		keyStartAtLogin:              &s.StartAtLogin,
		keyMinimizeToTray:            &s.MinimizeToTray,
		keySpellCheck:                &s.SpellCheck,
		keyReplaceTextWithEmojis:     &s.ReplaceTextWithEmojis,
		keyEnterIsSend:               &s.EnterIsSend,
		keyReplyToSelection:          &s.ReplyToSelection,
		keySecurityNotifications:     &s.SecurityNotifications,
	}
}

// settingsFromMap decodes with per-field fallback to model.DefaultSettings():
// wrong JSON types, out-of-range values and invalid colours fall back field by
// field (a hand-edited file never fails a load). MessageNotifications is NOT
// read here (the notifications_enabled switch owns it). Language is
// normalised to a code (display names, any case). Renderer "" or an
// unknown name is "auto". Theme colours keep every valid group/label/colour
// and drop the rest; a palette over the model's size limits is dropped whole.
// The result always passes Validate.
func settingsFromMap(m map[string]any) model.Settings {
	s := model.DefaultSettings()
	for k, p := range settingsSvcBools(&s) {
		if v, ok := m[k].(bool); ok {
			*p = v
		}
	}
	// Each string field is checked alone, with the model's own rules: a
	// default Settings with just that field set must validate.
	valid := func(set func(*model.Settings)) bool {
		t := model.DefaultSettings()
		set(&t)
		return t.Validate() == nil
	}
	if v, ok := m[keyTheme].(string); ok && valid(func(t *model.Settings) { t.Theme = v }) {
		s.Theme = v
	}
	// The old React app saved a display name ("English"): it loads as its
	// code (i18n.Normalize), so the next save migrates the file.
	if v, ok := m[keyLanguage].(string); ok {
		if v = i18n.Normalize(v); valid(func(t *model.Settings) { t.Language = v }) {
			s.Language = v
		}
	}
	if v, ok := m[keyRenderer].(string); ok && slices.Contains(model.Renderers, v) {
		s.Renderer = v
	}
	if v, ok := m[keyTrayIcon].(string); ok && slices.Contains(model.TrayIcons, v) {
		s.TrayIcon = v
	}
	if v, ok := m[keyIncomingCallSoundFile].(string); ok {
		t := model.DefaultSettings()
		t.IncomingCallSoundFile = v
		if t.Validate() == nil {
			s.IncomingCallSoundFile = v
		}
	}
	if v, ok := m[keyIncomingMessageSoundFile].(string); ok {
		t := model.DefaultSettings()
		t.IncomingMessageSoundFile = v
		if t.Validate() == nil {
			s.IncomingMessageSoundFile = v
		}
	}
	if v, ok := m[keyIncomingCallRingtone].(string); ok && slices.Contains(model.CallRingtones, v) {
		t := s
		t.IncomingCallRingtone = v
		if t.Validate() == nil {
			s.IncomingCallRingtone = v
		}
	}
	if v, ok := m[keyIncomingMessageSound].(string); ok && slices.Contains(model.MessageSounds, v) {
		t := s
		t.IncomingMessageSound = v
		if t.Validate() == nil {
			s.IncomingMessageSound = v
		}
	}
	if v, ok := settingsSvcInt(m[keyFontScale]); ok && slices.Contains(model.FontScales, v) {
		s.FontScale = v
	}
	s.ThemeColors = settingsSvcThemeColors(m[keyThemeColors])
	return s
}

// settingsSvcInt reads an integral JSON number (float64 after decoding,
// int when written by settingsToMap, json.Number from a UseNumber decode).
func settingsSvcInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), n >= math.MinInt32 && n <= math.MaxInt32
	case float64:
		if n != math.Trunc(n) || n < math.MinInt32 || n > math.MaxInt32 {
			return 0, false
		}
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return settingsSvcInt(i)
	}
	return 0, false
}

// settingsSvcThemeColors decodes the palette: nested JSON objects (or the
// typed maps settingsToMap might leave in memory). Invalid groups, labels
// and colours are skipped; nil when nothing valid remains or the palette
// exceeds the model's limits.
func settingsSvcThemeColors(v any) model.ThemeColors {
	groups := map[string]map[string]any{}
	switch g := v.(type) {
	case map[string]any:
		for name, labels := range g {
			switch l := labels.(type) {
			case map[string]any:
				groups[name] = l
			case map[string]string:
				groups[name] = settingsSvcAnyMap(l)
			}
		}
	case model.ThemeColors:
		for name, l := range g {
			groups[name] = settingsSvcAnyMap(l)
		}
	case map[string]map[string]string:
		for name, l := range g {
			groups[name] = settingsSvcAnyMap(l)
		}
	default:
		return nil
	}
	out := model.ThemeColors{}
	for name, labels := range groups {
		kept := map[string]string{}
		for label, c := range labels {
			cs, ok := c.(string)
			if !ok {
				continue
			}
			one := model.DefaultSettings()
			one.ThemeColors = model.ThemeColors{name: {label: cs}}
			if one.Validate() == nil {
				kept[label] = cs
			}
		}
		if len(kept) > 0 {
			out[name] = kept
		}
	}
	all := model.DefaultSettings()
	all.ThemeColors = out
	if len(out) == 0 || all.Validate() != nil {
		return nil
	}
	return out
}

func settingsSvcAnyMap(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// settingsToMap returns a copy of base with s's fields written (unknown keys
// kept; notifications_enabled untouched). ThemeColors nil → key deleted.
// The palette is written as fresh nested maps, never sharing s's.
func settingsToMap(base map[string]any, s model.Settings) map[string]any {
	m := make(map[string]any, len(base)+24)
	maps.Copy(m, base)
	for k, p := range settingsSvcBools(&s) {
		m[k] = *p
	}
	m[keyTheme] = s.Theme
	m[keyLanguage] = s.Language
	m[keyRenderer] = s.Renderer
	m[keyTrayIcon] = s.TrayIcon
	m[keyIncomingCallRingtone] = s.IncomingCallRingtone
	m[keyIncomingCallSoundFile] = s.IncomingCallSoundFile
	m[keyIncomingMessageSound] = s.IncomingMessageSound
	m[keyIncomingMessageSoundFile] = s.IncomingMessageSoundFile
	m[keyFontScale] = s.FontScale
	if s.ThemeColors == nil {
		delete(m, keyThemeColors)
	} else {
		tc := make(map[string]any, len(s.ThemeColors))
		for g, labels := range s.ThemeColors {
			tc[g] = settingsSvcAnyMap(labels)
		}
		m[keyThemeColors] = tc
	}
	return m
}

// settingsSvcClone deep-copies s (ThemeColors included).
func settingsSvcClone(s model.Settings) model.Settings {
	if s.ThemeColors != nil {
		tc := make(model.ThemeColors, len(s.ThemeColors))
		for g, labels := range s.ThemeColors {
			tc[g] = maps.Clone(labels)
		}
		s.ThemeColors = tc
	}
	return s
}
