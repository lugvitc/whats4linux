package model

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/shared/trayicon"
)

// ThemeColors overrides the built-in palette: group → label → colour, with
// the group and label names of the React THEME. Colours are "#rgb",
// "#rrggbb" or "#rrggbbaa".
type ThemeColors map[string]map[string]string // React THEME: group → label → "#rrggbb" or "#rrggbbaa"; treat as immutable

// Settings are the user preferences of the settings screens. The zero value
// is not meaningful; start from DefaultSettings. ThemeColors is shared
// between copies: replace the map instead of editing it.
type Settings struct {
	Theme       string      // "system" | "light" | "dark"
	ThemeColors ThemeColors // nil = built-in palette
	// Privacy
	ReadReceipts, BlockUnknown, DisableLinkPreviews bool
	// Notifications
	MessageNotifications, ShowPreviews, ShowReactionNotifications, StatusReactions bool
	CallNotifications, IncomingCallSounds, IncomingSounds, OutgoingSounds          bool
	// CallRingtones and MessageSounds have the names. The files are the user's own
	// sounds in <config>/sounds, with "/" on every system ("" = none); they stay
	// while another sound is chosen.
	IncomingCallRingtone, IncomingMessageSound      string
	IncomingCallSoundFile, IncomingMessageSoundFile string
	// General
	StartAtLogin, MinimizeToTray bool
	StartInTray                  bool
	TrayIcon                     string // one of TrayIcons
	Language                     string // BCP 47 tag or LanguageSystem
	FontScale                    int    // percent: one of FontScales (80 … 150)
	// Chats
	SpellCheck, ReplaceTextWithEmojis, EnterIsSend bool
	ReplyToSelection                               bool // Experimental: offer partial quotes for selected text and captions.
	// Renderer is the GSK renderer used from the next start: one of
	// Renderers ("auto" = the app's default). The GSK_RENDERER environment
	// variable overrides it.
	Renderer string
	// SecurityNotifications shows a notification when a contact's
	// security code changes (default off, as in React).
	SecurityNotifications bool
}

// The sounds to choose from, as they are in the settings file: a name there
// stays what it is.
const (
	SoundPresetClassic      = "classic"
	SoundPresetSoft         = "soft"
	SoundPresetSingleChime  = "single-chime"
	SoundPresetConfirmation = "confirmation"
	SoundPresetBong         = "bong"
	SoundPresetPhone        = "telephone"
	SoundPresetPhoneQuiet   = "telephone-quiet"
	SoundPresetPhoneLow     = "telephone-low"
	SoundPresetPhoneLoud    = "telephone-loud"
	SoundPresetPhoneBooth   = "telephone-booth"
	SoundPresetCustom       = "custom" // the user's own file
)

// CallRingtones and MessageSounds are the valid values of
// Settings.IncomingCallRingtone and IncomingMessageSound. Do not modify.
var (
	CallRingtones = []string{SoundPresetClassic, SoundPresetPhone, SoundPresetPhoneQuiet, SoundPresetPhoneLow, SoundPresetPhoneLoud, SoundPresetPhoneBooth, SoundPresetCustom}
	MessageSounds = []string{SoundPresetClassic, SoundPresetSoft, SoundPresetSingleChime, SoundPresetConfirmation, SoundPresetBong, SoundPresetCustom}
)

// Renderers are the valid Settings.Renderer values; "auto" (the default)
// lets the app pick. Do not modify.
var Renderers = []string{"auto", "cairo", "gl", "vulkan"}

// MaxCustomCSS is the size limit of the custom stylesheet.
const MaxCustomCSS = 1 << 20 // bytes

// FontScales are the valid Settings.FontScale values (percent), ascending.
// Do not modify.
var FontScales = []int{80, 90, 100, 110, 120, 130, 140, 150}

// TrayIconAuto is the Settings.TrayIcon that follows the light or dark mode.
const TrayIconAuto = "auto"

// TrayIcons are the valid Settings.TrayIcon values, the default first.
var TrayIcons = append([]string{TrayIconAuto}, trayicon.Styles...)

// TrayIconStyle is the look (one of trayicon.Styles) the tray shows for a
// Settings.TrayIcon: automatically white in the dark mode, and the app's own
// icon in the light one.
func TrayIconStyle(setting string, dark bool) string {
	switch {
	case setting != TrayIconAuto:
		return setting
	case dark:
		return trayicon.White
	}
	return trayicon.Color
}

// Validation limits of Settings.Validate.
const (
	maxLanguageLen  = 35 // bytes
	maxThemeGroups  = 64
	maxThemeLabels  = 64 // per group
	maxThemeKeyLen  = 64 // bytes of a group or label name
	defaultRenderer = "auto"
)

// LanguageSystem is the Settings.Language that follows the system's language;
// any other value is the tag of a language.
const LanguageSystem = "system"

// DefaultSettings returns the defaults: the React app's saved defaults,
// except Theme "system" (follow the desktop), EnterIsSend true (React saved
// false but always sent on Enter) and MinimizeToTray false (closing the
// window quits, as the old app did); Renderer "auto" and
// SecurityNotifications off are the Go app's additions.
func DefaultSettings() Settings {
	return Settings{
		Theme:                     "system",
		ReadReceipts:              true,
		MessageNotifications:      true,
		ShowPreviews:              true,
		ShowReactionNotifications: true,
		StatusReactions:           true,
		CallNotifications:         true,
		IncomingCallSounds:        true,
		IncomingSounds:            true,
		OutgoingSounds:            true,
		IncomingCallRingtone:      SoundPresetClassic,
		IncomingMessageSound:      SoundPresetClassic,
		TrayIcon:                  TrayIconAuto,
		Language:                  LanguageSystem,
		FontScale:                 100,
		SpellCheck:                true,
		ReplaceTextWithEmojis:     true,
		EnterIsSend:               true,
		Renderer:                  defaultRenderer,
	}
}

// Validate checks s and wraps ErrInvalid: Theme is "system", "light" or
// "dark"; FontScale is one of FontScales; Language is 1..35 bytes of
// [A-Za-z0-9-]; Renderer is one of Renderers; TrayIcon is one of TrayIcons; ThemeColors has at most 64 groups of at most 64 labels,
// group and label names are 1..64 bytes of [A-Za-z0-9 _-], and each colour
// is "#rgb", "#rrggbb" or "#rrggbbaa" (hex digits).
func (s Settings) Validate() error {
	switch s.Theme {
	case "system", "light", "dark":
	default:
		return fmt.Errorf("%w: theme %q", ErrInvalid, s.Theme)
	}
	if !slices.Contains(FontScales, s.FontScale) {
		return fmt.Errorf("%w: font scale %d", ErrInvalid, s.FontScale)
	}
	if !validLanguage(s.Language) {
		return fmt.Errorf("%w: language %q", ErrInvalid, s.Language)
	}
	if !slices.Contains(Renderers, s.Renderer) {
		return fmt.Errorf("%w: renderer %q", ErrInvalid, s.Renderer)
	}
	if !slices.Contains(TrayIcons, s.TrayIcon) {
		return fmt.Errorf("%w: tray icon %q", ErrInvalid, s.TrayIcon)
	}
	if !slices.Contains(CallRingtones, s.IncomingCallRingtone) {
		return fmt.Errorf("%w: incoming call ringtone %q", ErrInvalid, s.IncomingCallRingtone)
	}
	if !slices.Contains(MessageSounds, s.IncomingMessageSound) {
		return fmt.Errorf("%w: incoming message sound %q", ErrInvalid, s.IncomingMessageSound)
	}
	if !validSoundFilePath(s.IncomingCallSoundFile) {
		return fmt.Errorf("%w: incoming call sound file", ErrInvalid)
	}
	if !validSoundFilePath(s.IncomingMessageSoundFile) {
		return fmt.Errorf("%w: incoming message sound file", ErrInvalid)
	}
	if s.IncomingCallRingtone == SoundPresetCustom && s.IncomingCallSoundFile == "" {
		return fmt.Errorf("%w: missing custom call ringtone", ErrInvalid)
	}
	if s.IncomingMessageSound == SoundPresetCustom && s.IncomingMessageSoundFile == "" {
		return fmt.Errorf("%w: missing custom message sound", ErrInvalid)
	}
	return s.ThemeColors.validate()
}

const maxSoundFilePathLen = 4096

func validSoundFilePath(path string) bool {
	return path == "" || len(path) <= maxSoundFilePathLen && !strings.Contains(path, "\x00") && filepath.IsLocal(filepath.FromSlash(path))
}

func (tc ThemeColors) validate() error {
	if len(tc) > maxThemeGroups {
		return fmt.Errorf("%w: %d theme colour groups (max %d)", ErrInvalid, len(tc), maxThemeGroups)
	}
	for g, labels := range tc {
		if !validThemeKey(g) {
			return fmt.Errorf("%w: theme colour group name %q", ErrInvalid, g)
		}
		if len(labels) > maxThemeLabels {
			return fmt.Errorf("%w: %d labels in theme colour group %q (max %d)", ErrInvalid, len(labels), g, maxThemeLabels)
		}
		for l, c := range labels {
			if !validThemeKey(l) {
				return fmt.Errorf("%w: theme colour label name %q in group %q", ErrInvalid, l, g)
			}
			if !validColour(c) {
				return fmt.Errorf("%w: theme colour %s/%s = %q", ErrInvalid, g, l, c)
			}
		}
	}
	return nil
}

// validThemeKey accepts 1..64 bytes of [A-Za-z0-9 _-]: group and label
// names end up in generated CSS, so nothing that could break out of an
// identifier or comment is allowed.
func validThemeKey(k string) bool {
	if k == "" || len(k) > maxThemeKeyLen {
		return false
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func validLanguage(tag string) bool {
	if tag == "" || len(tag) > maxLanguageLen {
		return false
	}
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// validColour accepts "#rgb", "#rrggbb" and "#rrggbbaa".
func validColour(c string) bool {
	if n := len(c); n != 4 && n != 7 && n != 9 || c[0] != '#' {
		return false
	}
	for i := 1; i < len(c); i++ {
		h := c[i]
		if !(h >= '0' && h <= '9' || h >= 'a' && h <= 'f' || h >= 'A' && h <= 'F') {
			return false
		}
	}
	return true
}

// SettingsBaseSaver is implemented by settings services that save relative
// to the settings the caller edited. SaveSettingsFrom is SaveSettings with
// compare-and-set for the server-side privacy switches (read receipts,
// block unknown): such a field is applied only when s changes it from base
// AND base still holds the stored value; otherwise the stored value is
// kept. It returns the settings in effect afterwards (what EventSettingsChanged
// carries), so the caller can merge the fields it was refused. Disk and
// network I/O; never call on the GTK main thread.
type SettingsBaseSaver interface {
	SaveSettingsFrom(ctx context.Context, base, s Settings) (Settings, error)
}

// SettingsService loads and saves the settings and the custom stylesheet.
// Disk I/O; never call on the GTK main thread.
type SettingsService interface {
	LoadSettings(ctx context.Context) (Settings, error)
	SaveSettings(ctx context.Context, s Settings) error // validates, persists, applies effects; EventSettingsChanged follows
	CustomCSS(ctx context.Context) (string, error)
	SetCustomCSS(ctx context.Context, css string) error // ErrInvalid when > MaxCustomCSS
}
