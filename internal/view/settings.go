package view

// Pure helpers of the settings page (React SettingsScreen.tsx and
// settingscreens/*): search, font scale steps, labels of the choices and
// the key caps of the keyboard shortcuts screen.

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/shared/trayicon"
)

// SettingsItem is an entry of the settings list. Label and Description
// are already translated.
type SettingsItem struct {
	ID, Label, Description string
	Danger                 bool
}

// SettingsEntry is one searchable row of a settings screen. The texts are
// already translated; Keywords are further texts to find it by (the choices
// of a dropdown).
type SettingsEntry struct {
	Screen, ID  string // the screen, and the row's ID on it
	Label, Desc string
	Keywords    []string
}

// Key names the entry among all entries and screens (whose IDs have no ":").
func (e SettingsEntry) Key() string { return e.Screen + ":" + e.ID }

// FilterSettingsEntries keeps the entries matching query, ignoring case:
// the query is contained in the label, the description or a keyword.
// A blank query matches nothing (the caller shows the screen list instead).
// The result is a new slice.
func FilterSettingsEntries(entries []SettingsEntry, query string) []SettingsEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	out := make([]SettingsEntry, 0, len(entries))
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), q) }
	for _, e := range entries {
		if has(e.Label) || has(e.Desc) || slices.ContainsFunc(e.Keywords, has) {
			out = append(out, e)
		}
	}
	return out
}

// FilterSettingsItems keeps the items whose label contains query, ignoring
// case (React: label.toLowerCase().includes(term.toLowerCase())). A blank
// query keeps everything. The result is a new slice.
func FilterSettingsItems(items []SettingsItem, query string) []SettingsItem {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]SettingsItem, 0, len(items))
	for _, it := range items {
		if q == "" || strings.Contains(strings.ToLower(it.Label), q) {
			out = append(out, it)
		}
	}
	return out
}

// defaultFontScale is the font scale of model.DefaultSettings.
const defaultFontScale = 100

// NextFontScale steps through model.FontScales: dir > 0 picks the next
// larger scale, dir < 0 the next smaller one, both clamped at the ends;
// dir == 0 resets to 100. A cur that is not a valid scale steps from
// where it lies (the nearest scale in the direction of dir).
func NextFontScale(cur, dir int) int {
	scales := model.FontScales
	switch {
	case dir > 0:
		for _, s := range scales {
			if s > cur {
				return s
			}
		}
		return scales[len(scales)-1]
	case dir < 0:
		for i := len(scales) - 1; i >= 0; i-- {
			if scales[i] < cur {
				return scales[i]
			}
		}
		return scales[0]
	}
	return defaultFontScale
}

// FontScaleLabel is the dropdown label of a font scale: "100% (Default)"
// for 100, else "<p>%".
func FontScaleLabel(p int) string {
	if p == defaultFontScale {
		return i18n.T("100% (Default)")
	}
	return fmt.Sprintf("%d%%", p)
}

// ThemeModes are the choices of the Theme dropdown, in order.
var ThemeModes = []string{"system", "light", "dark"}

// ThemeModeLabel is the translated label of a theme mode (an unknown mode
// reads as the system default, which is what the app shows for it).
func ThemeModeLabel(mode string) string {
	switch mode {
	case "light":
		return i18n.T("Light")
	case "dark":
		return i18n.T("Dark")
	}
	return i18n.T("System default")
}

// TrayIconLabel is the translated label of a Settings.TrayIcon
// (model.TrayIcons); an unknown one reads as the default, as it is loaded.
func TrayIconLabel(icon string) string {
	switch icon {
	case trayicon.Color:
		return i18n.T("Colour")
	case trayicon.White:
		return i18n.T("White")
	case trayicon.Black:
		return i18n.T("Black")
	}
	return i18n.T("Automatic")
}

// Renderers are the choices of the Renderer dropdown (model.Renderers).
var Renderers = slices.Clone(model.Renderers)

// RendererLabel is the translated label of a renderer choice; an unknown
// value reads as "auto" (the settings loader maps it there).
func RendererLabel(id string) string {
	switch id {
	case "cairo":
		return i18n.T("Cairo (lowest memory)")
	case "gl":
		return i18n.T("OpenGL")
	case "vulkan":
		return i18n.T("Vulkan")
	}
	return i18n.T("Automatic (Cairo on small screens, OpenGL on HiDPI)")
}

// shortcutModifiers maps GtkShortcutTrigger modifier names to key caps;
// modifierOrder is the order caps are shown in (WhatsApp's: Ctrl, Alt,
// Shift).
var (
	shortcutModifiers = map[string]string{
		"control": "Ctrl", "ctrl": "Ctrl", "primary": "Ctrl",
		"alt": "Alt", "mod1": "Alt",
		"shift": "Shift",
		"super": "Super", "meta": "Meta", "hyper": "Hyper",
	}
	modifierOrder = []string{"Ctrl", "Alt", "Shift", "Super", "Meta", "Hyper"}

	shortcutKeyNames = map[string]string{
		"plus": "+", "minus": "-", "equal": "=", "comma": ",", "period": ".",
		"slash": "/", "backslash": "\\", "semicolon": ";", "apostrophe": "'",
		"bracketleft": "[", "bracketright": "]", "grave": "`", "asterisk": "*",
		"return": "Enter", "kp_enter": "Enter", "escape": "Esc", "space": "Space",
		"tab": "Tab", "backspace": "Backspace", "delete": "Del", "insert": "Ins",
		"home": "Home", "end": "End", "page_up": "PgUp", "page_down": "PgDn",
		"up": "↑", "down": "↓", "left": "←", "right": "→",
		"kp_add": "+", "kp_subtract": "-", "kp_multiply": "*", "kp_divide": "/",
		"kp_decimal": ".",
	}
)

// ShortcutKeys splits a GtkShortcutTrigger string into key caps, one list
// per alternative ("|"): "<Control><Shift>m|<Alt>s" → [[Ctrl Shift M]
// [Alt S]]. Modifiers come in Ctrl, Alt, Shift order; letters are upper
// case; keypad keys read as their main-keyboard caps and alternatives that
// read the same are listed once. Blank alternatives are skipped; an
// unknown key name is shown as written.
func ShortcutKeys(trigger string) [][]string {
	var out [][]string
	for _, alt := range strings.Split(trigger, "|") {
		caps := shortcutCaps(strings.TrimSpace(alt))
		if len(caps) == 0 || slices.ContainsFunc(out, func(o []string) bool { return slices.Equal(o, caps) }) {
			continue
		}
		out = append(out, caps)
	}
	return out
}

// shortcutCaps is ShortcutKeys for one alternative.
func shortcutCaps(s string) []string {
	mods := map[string]bool{}
	var unknown []string
	for strings.HasPrefix(s, "<") {
		end := strings.IndexByte(s, '>')
		if end < 0 {
			break // unterminated: the rest is the key
		}
		name := s[1:end]
		s = s[end+1:]
		if m, ok := shortcutModifiers[strings.ToLower(name)]; ok {
			mods[m] = true
		} else if name != "" {
			unknown = append(unknown, name)
		}
	}
	var caps []string
	for _, m := range modifierOrder {
		if mods[m] {
			caps = append(caps, m)
		}
	}
	caps = append(caps, unknown...)
	if key := shortcutKeyCap(s); key != "" {
		caps = append(caps, key)
	}
	return caps
}

// shortcutKeyCap is the cap of one GDK key name ("" for none).
func shortcutKeyCap(name string) string {
	if name == "" {
		return ""
	}
	if c, ok := shortcutKeyNames[strings.ToLower(name)]; ok {
		return c
	}
	lower := strings.ToLower(name)
	if d, ok := strings.CutPrefix(lower, "kp_"); ok && len(d) == 1 && d[0] >= '0' && d[0] <= '9' {
		return d
	}
	if utf8.RuneCountInString(name) == 1 {
		return strings.ToUpper(name)
	}
	return name
}

// HumanizeID turns an ID into a label: "zoom-in" → "Zoom in" (dashes and
// underscores become spaces, the first letter is upper case).
func HumanizeID(id string) string {
	words := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || unicode.IsSpace(r) })
	if len(words) == 0 {
		return ""
	}
	s := strings.ToLower(strings.Join(words, " "))
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// PhoneLabel is "+<digits>" for a phone-number JID ("<digits>[:device]@
// s.whatsapp.net"); "" for anything else (LIDs, groups, invalid input).
func PhoneLabel(jid string) string {
	user, server, ok := strings.Cut(jid, "@")
	if !ok || server != "s.whatsapp.net" {
		return ""
	}
	user, _, _ = strings.Cut(user, ":")
	user, _, _ = strings.Cut(user, ".")
	if user == "" || len(user) > 20 {
		return ""
	}
	for i := 0; i < len(user); i++ {
		if user[i] < '0' || user[i] > '9' {
			return ""
		}
	}
	return "+" + user
}
