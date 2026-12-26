package gtkui

// Theme colours (React theme.config.ts THEME and ComponentColorSelector):
// the groups and labels the user can recolour, their defaults, and the
// CSS that applies saved or draft colours. Pure (no GTK calls).
//
// Every label maps to one (selector, property) of the app's own CSS. GTK
// gives a provider of higher priority precedence over any selector of a
// lower one, so the generated rules (a USER layer) are written to never
// match a state the app styles differently: "closed" is :not(:checked),
// "bg" is :not(:hover) where a hover colour exists, and a light label
// that has a dark counterpart only matches outside ".dark".

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// themeSelHex is React's isHex: "#rgb", "#rrggbb" or "#rrggbbaa".
var themeSelHex = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

// themeSelScope says in which theme a label's rule applies.
type themeSelScope int

const (
	themeSelScopeBoth  themeSelScope = iota // no dark counterpart: both themes
	themeSelScopeLight                      // light only (window:not(.dark))
	themeSelScopeDark                       // dark only (.dark)
)

// themeSelRule is what one label recolours. Label is the msgid shown
// for it (React's label text).
type themeSelRule struct {
	Group, Label       string
	Selector, Property string // Selector may list several, comma-separated
	Scope              themeSelScope
	Default            string // our CSS's value (React's where we style nothing)
}

// Selectors of the recoloured elements (settings.css, chat.css).
const (
	themeSelDDButton   = "dropdown.settings-dropdown-button > button"
	themeSelDDIdle     = themeSelDDButton + ":not(:hover)"
	themeSelDDHover    = themeSelDDButton + ":hover"
	themeSelDDRow      = "dropdown.settings-dropdown-button > popover listview > row"
	themeSelDDRowIdle  = themeSelDDRow + ":not(:hover)"
	themeSelDDRowHover = themeSelDDRow + ":hover"
	themeSelDDPopup    = "dropdown.settings-dropdown-button > popover > contents, dropdown.settings-dropdown-button > popover > arrow"
	themeSelSwitchOn   = "switch.settings-switch:checked"
	themeSelSwitchOff  = "switch.settings-switch:not(:checked)"
	themeSelKnob       = "switch.settings-switch > slider"
	themeSelKeycap     = ".shortcut-key"
	themeSelSent       = ".bubble.out"
	themeSelReceived   = ".bubble.in"
)

// The selector defaults match the built-in controls and chat bubbles.
var themeSelRules = []themeSelRule{
	{"DropDown", "dropdown text", themeSelDDButton, "color", themeSelScopeLight, "#111b21"},
	{"DropDown", "dropdown dark text", themeSelDDButton, "color", themeSelScopeDark, "#e9edef"},
	{"DropDown", "dropdown bg", themeSelDDIdle, "background-color", themeSelScopeLight, "#f0f2f5"},
	{"DropDown", "dropdown dark bg", themeSelDDIdle, "background-color", themeSelScopeDark, "#2e2f2f"},
	{"DropDown", "dropdown hover bg", themeSelDDHover, "background-color", themeSelScopeLight, "#e6eaea"},
	{"DropDown", "dropdown dark hover bg", themeSelDDHover, "background-color", themeSelScopeDark, "#393b3b"},
	{"DropDown", "dropdown element text", themeSelDDRow, "color", themeSelScopeLight, "#111b21"},
	{"DropDown", "dropdown element dark text", themeSelDDRow, "color", themeSelScopeDark, "#e9edef"},
	{"DropDown", "dropdown element bg", themeSelDDPopup + ", " + themeSelDDRowIdle, "background-color", themeSelScopeLight, "#ffffff"},
	{"DropDown", "dropdown element dark bg", themeSelDDPopup + ", " + themeSelDDRowIdle, "background-color", themeSelScopeDark, "#242525"},
	{"DropDown", "dropdown element hover bg", themeSelDDRowHover, "background-color", themeSelScopeLight, "#f3f5f5"},
	{"DropDown", "dropdown element dark hover bg", themeSelDDRowHover, "background-color", themeSelScopeDark, "#343535"},
	{"DropDown", "dropdown border", themeSelDDButton, "border-color", themeSelScopeLight, "#00000000"},
	{"DropDown", "dropdown dark border", themeSelDDButton, "border-color", themeSelScopeDark, "#00000000"},

	{"Button", "toggle bg", themeSelSwitchOn, "background-color", themeSelScopeLight, "#1daa61"},
	{"Button", "toggle dark bg", themeSelSwitchOn, "background-color", themeSelScopeDark, "#21c063"},
	{"Button", "toggle closed", themeSelSwitchOff, "background-color", themeSelScopeLight, "#4a5565"},
	{"Button", "toggle dark closed", themeSelSwitchOff, "background-color", themeSelScopeDark, "#494b4b"},
	{"Button", "toggle circle", themeSelKnob, "background-color", themeSelScopeLight, "#ffffff"},
	{"Button", "toggle dark circle", themeSelKnob, "background-color", themeSelScopeDark, "#ffffff"},

	{"Keyboard Shortcut", "shortcut bg", themeSelKeycap, "background-color", themeSelScopeLight, "#ffffff"},
	{"Keyboard Shortcut", "shortcut dark bg", themeSelKeycap, "background-color", themeSelScopeDark, "#323232"},
	{"Keyboard Shortcut", "shortcut border", themeSelKeycap, "border-color", themeSelScopeBoth, "#585a5c"},
	{"Keyboard Shortcut", "shortcut text", themeSelKeycap, "color", themeSelScopeLight, "#000000"},
	{"Keyboard Shortcut", "shortcut dark text", themeSelKeycap, "color", themeSelScopeDark, "#ffffff"},

	{"Chat Bubble", "sent bubble bg", themeSelSent, "background-color", themeSelScopeLight, "#d9fdd3"},
	{"Chat Bubble", "sent bubble dark bg", themeSelSent, "background-color", themeSelScopeDark, "#144d37"},
	{"Chat Bubble", "sent bubble text", themeSelSent, "color", themeSelScopeLight, "#111b21"},
	{"Chat Bubble", "sent bubble dark text", themeSelSent, "color", themeSelScopeDark, "#f1f4f3"},
	{"Chat Bubble", "received bubble bg", themeSelReceived, "background-color", themeSelScopeLight, "#ffffff"},
	{"Chat Bubble", "received bubble dark bg", themeSelReceived, "background-color", themeSelScopeDark, "#242626"},
	{"Chat Bubble", "received bubble text", themeSelReceived, "color", themeSelScopeLight, "#111b21"},
	{"Chat Bubble", "received bubble dark text", themeSelReceived, "color", themeSelScopeDark, "#f1f4f3"},
}

// themeSelGroupLabels are the msgids of the group names (React's keys).
var themeSelGroupLabels = []struct{ ID, Label string }{
	{"DropDown", "Drop-down"},
	{"Button", "Button"},
	{"Keyboard Shortcut", "Keyboard shortcut"},
	{"Chat Bubble", "Chat bubble"},
}

// themeSelGroups lists the groups in React order.
func themeSelGroups() []string {
	out := make([]string, len(themeSelGroupLabels))
	for i, g := range themeSelGroupLabels {
		out[i] = g.ID
	}
	return out
}

// themeSelRuleOf returns the rule of group/label.
func themeSelRuleOf(group, label string) (themeSelRule, bool) {
	i := slices.IndexFunc(themeSelRules, func(r themeSelRule) bool { return r.Group == group && r.Label == label })
	if i < 0 {
		return themeSelRule{}, false
	}
	return themeSelRules[i], true
}

// themeSelDefaults is React's THEME with our CSS's values (see
// themeSelRules); a fresh deep copy each call.
func themeSelDefaults() model.ThemeColors {
	out := model.ThemeColors{}
	for _, r := range themeSelRules {
		if out[r.Group] == nil {
			out[r.Group] = map[string]string{}
		}
		out[r.Group][r.Label] = r.Default
	}
	return out
}

// themeSelLabels lists group's labels shown in one theme (React: the dark
// theme edits the labels containing "dark", the light one the others),
// sorted. nil for an unknown group.
func themeSelLabels(group string, dark bool) []string {
	var out []string
	for _, r := range themeSelRules {
		if r.Group == group && strings.Contains(r.Label, "dark") == dark {
			out = append(out, r.Label)
		}
	}
	slices.Sort(out)
	return out
}

// Older clients saved every default, making an untouched palette look
// like eight custom overrides. Recognize only the complete original set.
var legacyBubbleColors = map[string]string{
	"sent bubble bg": "#d9fdd3", "received bubble bg": "#ffffff",
	"sent bubble dark bg": "#005c4b", "received bubble dark bg": "#202c33",
	"sent bubble text": "#101828", "received bubble text": "#101828",
	"sent bubble dark text": "#ffffff", "received bubble dark text": "#ffffff",
}

// The same for the switches of older clients.
var legacySwitchColors = map[string]string{
	"toggle bg": "#21c063", "toggle dark bg": "#21c063",
	"toggle circle": "#ffffff", "toggle dark circle": "#ffffff",
	"toggle closed": "#4a5565", "toggle dark closed": "#4a5565",
}

func themeSelOverrides(saved model.ThemeColors) model.ThemeColors {
	for group, legacy := range map[string]map[string]string{"Chat Bubble": legacyBubbleColors, "Button": legacySwitchColors} {
		if maps.Equal(saved[group], legacy) {
			saved = maps.Clone(saved)
			delete(saved, group)
		}
	}
	return saved
}

// themeSelGroupValues is every label of group with its saved value, or
// the default (a fresh map; nil for an unknown group).
func themeSelGroupValues(saved model.ThemeColors, group string) map[string]string {
	saved = themeSelOverrides(saved)
	var out map[string]string
	for _, r := range themeSelRules {
		if r.Group != group {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[r.Label] = r.Default
		if v, ok := saved[group][r.Label]; ok && themeSelHex.MatchString(v) {
			out[r.Label] = v
		}
	}
	return out
}

// themeSelMerge returns a copy of saved with group's labels taken from
// draft: invalid values and unknown labels are dropped (React saves only
// isHex values), a value equal to the default is not stored, and an
// emptied group is removed (nil when nothing is left). saved is not
// modified; unknown saved groups and labels are kept.
func themeSelMerge(saved model.ThemeColors, group string, draft map[string]string) model.ThemeColors {
	out := model.ThemeColors{}
	for g, labels := range saved {
		out[g] = maps.Clone(labels)
	}
	for _, r := range themeSelRules {
		if r.Group != group {
			continue
		}
		v, ok := draft[r.Label]
		if !ok || !themeSelHex.MatchString(v) {
			continue
		}
		if themeSelSame(v, r.Default) {
			delete(out[group], r.Label)
			continue
		}
		if out[group] == nil {
			out[group] = map[string]string{}
		}
		out[group][r.Label] = v
	}
	for g, labels := range out {
		if len(labels) == 0 {
			delete(out, g)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (r themeSelRule) writeCSS(b *strings.Builder, v string) {
	selector, color := themeSelScoped(r.Selector, r.Scope), themeSelGTKColor(v)
	fmt.Fprintf(b, "%s { %s: %s; }\n", selector, r.Property, color)
	if (r.Selector == themeSelSent || r.Selector == themeSelReceived) && r.Property == "background-color" {
		// Keep the hover gradient and tail in sync with the bubble surface.
		fmt.Fprintf(b, "%s + .bubble-chevron { color: %s; }\n", selector, color)
		fmt.Fprintf(b, "%s ~ .bubble-tail { color: %s; }\n", selector, color)
	}
}

// themeSelCSS emits rules for each label whose value is valid and differs
// from the default, groups in React order and labels in table order. ""
// when nothing differs.
func themeSelCSS(tc model.ThemeColors) string {
	tc = themeSelOverrides(tc)
	var b strings.Builder
	for _, r := range themeSelRules {
		v, ok := tc[r.Group][r.Label]
		if !ok || !themeSelHex.MatchString(v) || themeSelSame(v, r.Default) {
			continue
		}
		r.writeCSS(&b, v)
	}
	return b.String()
}

// themeSelDraftCSS is the draft layer of group: a rule for each valid
// draft value that differs from the default or whose saved value does
// (the draft layer sits above the saved one, so a value reset to the
// default must be written out). Other groups are left to the saved layer.
func themeSelDraftCSS(saved model.ThemeColors, group string, draft map[string]string) string {
	saved = themeSelOverrides(saved)
	var b strings.Builder
	for _, r := range themeSelRules {
		if r.Group != group {
			continue
		}
		v, ok := draft[r.Label]
		if !ok || !themeSelHex.MatchString(v) {
			continue
		}
		sv, has := saved[group][r.Label]
		savedDiffers := has && themeSelHex.MatchString(sv) && !themeSelSame(sv, r.Default)
		if themeSelSame(v, r.Default) && !savedDiffers {
			continue
		}
		r.writeCSS(&b, v)
	}
	return b.String()
}

// themeSelScoped prefixes each selector of a comma-separated list with
// the scope.
func themeSelScoped(sel string, scope themeSelScope) string {
	prefix := ""
	switch scope {
	case themeSelScopeLight:
		prefix = "window:not(.dark) "
	case themeSelScopeDark:
		prefix = ".dark "
	}
	parts := strings.Split(sel, ",")
	for i, p := range parts {
		parts[i] = prefix + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// themeSelParseHex parses "#rgb", "#rrggbb" or "#rrggbbaa" (alpha 255
// when absent).
func themeSelParseHex(hex string) (r, g, b, a uint8, ok bool) {
	if !themeSelHex.MatchString(hex) {
		return 0, 0, 0, 0, false
	}
	h := hex[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	if len(h) == 6 {
		h += "ff"
	}
	v, _ := strconv.ParseUint(h, 16, 32) // validated above
	return uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v), true
}

// themeSelFormatHex formats a colour as "#rrggbb", or "#rrggbbaa" when
// not opaque.
func themeSelFormatHex(r, g, b, a uint8) string {
	if a == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

// themeSelFloatHex formats a GdkRGBA (components 0..1, clamped; NaN = 0).
func themeSelFloatHex(r, g, b, a float32) string {
	c := func(v float32) uint8 {
		f := float64(v)
		if math.IsNaN(f) || f < 0 {
			return 0
		}
		return uint8(math.Round(min(f, 1) * 255))
	}
	return themeSelFormatHex(c(r), c(g), c(b), c(a))
}

// themeSelSame reports whether two valid hex colours are the same colour.
func themeSelSame(x, y string) bool {
	r1, g1, b1, a1, ok1 := themeSelParseHex(x)
	r2, g2, b2, a2, ok2 := themeSelParseHex(y)
	return ok1 && ok2 && r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

// themeSelGTKColor converts a hex colour to GTK 4.14 CSS ("#rrggbb", or
// "rgba(r,g,b,a)" since 4.14 lacks 8-digit hex); "" when invalid.
func themeSelGTKColor(hex string) string {
	r, g, b, a, ok := themeSelParseHex(hex)
	if !ok {
		return ""
	}
	if a == 0xff {
		return themeSelFormatHex(r, g, b, a)
	}
	alpha := math.Round(float64(a)/255*1000) / 1000
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", r, g, b, strconv.FormatFloat(alpha, 'f', -1, 64))
}

// themeSelPairs are the text/background labels judged for contrast.
var themeSelPairs = [][2]string{
	{"dropdown text", "dropdown bg"},
	{"dropdown dark text", "dropdown dark bg"},
	{"dropdown element text", "dropdown element bg"},
	{"dropdown element dark text", "dropdown element dark bg"},
	{"shortcut text", "shortcut bg"},
	{"shortcut dark text", "shortcut dark bg"},
	{"sent bubble text", "sent bubble bg"},
	{"sent bubble dark text", "sent bubble dark bg"},
	{"received bubble text", "received bubble bg"},
	{"received bubble dark text", "received bubble dark bg"},
}

// themeSelMinContrast is WCAG 2.2 AA for normal text (1.4.3).
const themeSelMinContrast = 4.5

// themeSelWarning is a text colour too close to its background.
type themeSelWarning struct {
	FG, BG      string // labels
	Ratio, Need float64
}

// themeSelContrastWarnings judges the text pairs of one theme among
// values (label → colour; invalid colours are not judged).
func themeSelContrastWarnings(values map[string]string, dark bool) []themeSelWarning {
	var out []themeSelWarning
	for _, p := range themeSelPairs {
		if strings.Contains(p[0], "dark") != dark {
			continue
		}
		fg, okF := values[p[0]]
		bg, okB := values[p[1]]
		if !okF || !okB {
			continue
		}
		if c := themeSelContrast(fg, bg, dark); c > 0 && c < themeSelMinContrast {
			out = append(out, themeSelWarning{FG: p[0], BG: p[1], Ratio: c, Need: themeSelMinContrast})
		}
	}
	return out
}

// themeSelContrast is the WCAG contrast ratio of fg drawn on bg, bg
// itself drawn on the page (white, black when dark); 0 when a colour is
// invalid.
func themeSelContrast(fg, bg string, dark bool) float64 {
	fr, fgG, fb, fa, ok1 := themeSelParseHex(fg)
	br, bgG, bb, ba, ok2 := themeSelParseHex(bg)
	if !ok1 || !ok2 {
		return 0
	}
	page := 1.0
	if dark {
		page = 0
	}
	over := func(c, a uint8, under float64) float64 {
		al := float64(a) / 255
		return float64(c)/255*al + under*(1-al)
	}
	bR, bG, bB := over(br, ba, page), over(bgG, ba, page), over(bb, ba, page)
	fR, fG, fB := over(fr, fa, bR), over(fgG, fa, bG), over(fb, fa, bB)
	l1, l2 := themeSelLuminance(fR, fG, fB), themeSelLuminance(bR, bG, bB)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// themeSelLuminance is the WCAG relative luminance of sRGB components
// (0..1).
func themeSelLuminance(r, g, b float64) float64 {
	lin := func(c float64) float64 {
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
