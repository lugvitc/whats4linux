package gtkui

// Font size (React GeneralSettingsScreen "Font Size", Ctrl + / - / 0):
// the app CSS sets sizes in px, so scaling means re-emitting every
// font-size declaration of the app CSS, scaled, as a user CSS layer with
// the same selectors. The layer sits above the app CSS, so each scaled
// rule wins over its original while the rules keep their relative
// specificity and order.

import (
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// fontScaleLayer is the SetCSSLayer name of the scaled font sizes.
const fontScaleLayer = "font-scale"

// fontScaleCSS scales every "font-size: Npx" declaration of appCSS by
// percent (rounded to 0.5 px), keeping each rule's selector; other
// font-size values are repeated unchanged so they keep their place in the
// cascade. A root rule "window { font-size: <percent>%; }" scales the
// text of windows without app CSS (dialogs). Comments, strings and
// at-rules are skipped. percent 100 (or ≤ 0) → "". Pure.
func fontScaleCSS(appCSS string, percent int) string {
	if percent == 100 || percent <= 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "window { font-size: %d%%; }\n", percent)
	for _, r := range cssRules(stripCSSComments(appCSS)) {
		var decls []string
		for _, d := range splitCSSTop(r.body, ';') {
			name, value, ok := strings.Cut(d, ":")
			if !ok || !strings.EqualFold(strings.TrimSpace(name), "font-size") {
				continue
			}
			value = strings.TrimSpace(value)
			if v, ok := scalePx(value, percent); ok {
				value = v
			}
			decls = append(decls, "font-size: "+value+";")
		}
		if len(decls) > 0 {
			fmt.Fprintf(&b, "%s { %s }\n", r.selector, strings.Join(decls, " "))
		}
	}
	return b.String()
}

// scalePx scales "<number>px" (optionally "!important") by percent.
func scalePx(value string, percent int) (string, bool) {
	v, important := strings.CutSuffix(value, "!important")
	v = strings.TrimSpace(v)
	num, ok := strings.CutSuffix(strings.ToLower(v), "px")
	if !ok {
		return "", false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return "", false
	}
	f = math.Round(f*float64(percent)/100*2) / 2
	out := strconv.FormatFloat(f, 'f', -1, 64) + "px"
	if important {
		out += " !important"
	}
	return out, true
}

// cssRule is one top-level "selector { body }" rule.
type cssRule struct{ selector, body string }

// cssRules splits comment-free CSS into its top-level style rules;
// statements ("@define-color …;") and at-rule blocks are skipped.
func cssRules(css string) []cssRule {
	var out []cssRule
	start := 0
	for i := 0; i < len(css); i++ {
		switch c := css[i]; c {
		case '"', '\'':
			i = skipCSSString(css, i)
		case ';':
			start = i + 1 // a statement at top level
		case '{':
			end := matchCSSBrace(css, i)
			body := css[i+1:] // unterminated: the rest
			if end >= 0 {
				body = css[i+1 : end]
			}
			sel := strings.TrimSpace(css[start:i])
			if sel != "" && !strings.HasPrefix(sel, "@") {
				out = append(out, cssRule{selector: sel, body: body})
			}
			if end < 0 {
				return out // unterminated block: stop
			}
			i = end
			start = end + 1
		case '}':
			start = i + 1 // stray brace
		}
	}
	return out
}

// matchCSSBrace returns the index of the '}' closing the '{' at open, or
// -1.
func matchCSSBrace(css string, open int) int {
	depth := 0
	for i := open; i < len(css); i++ {
		switch css[i] {
		case '"', '\'':
			i = skipCSSString(css, i)
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// skipCSSString returns the index of the quote closing the string that
// starts at i (len-1 when unterminated).
func skipCSSString(css string, i int) int {
	q := css[i]
	for j := i + 1; j < len(css); j++ {
		switch css[j] {
		case '\\':
			j++
		case q:
			return j
		}
	}
	return len(css) - 1
}

// splitCSSTop splits s at sep outside strings and parentheses.
func splitCSSTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			i = skipCSSString(s, i)
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// stripCSSComments removes /* … */ comments outside strings.
func stripCSSComments(css string) string {
	var b strings.Builder
	b.Grow(len(css))
	for i := 0; i < len(css); i++ {
		c := css[i]
		switch {
		case c == '"' || c == '\'':
			j := skipCSSString(css, i)
			b.WriteString(css[i : j+1])
			i = j
		case c == '/' && i+1 < len(css) && css[i+1] == '*':
			end := strings.Index(css[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			b.WriteByte(' ')
			i += end + 3
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// fontScaleCache holds the scaled sheet per percent (the embedded CSS
// never changes while running). Main thread only.
var fontScaleCache = map[int]string{}

// fontScaleSheet returns the scaled stylesheet for percent (cached).
func fontScaleSheet(percent int) string {
	if css, ok := fontScaleCache[percent]; ok {
		return css
	}
	app, err := embeddedCSS("")
	if err != nil {
		log.Printf("font scale: %v", err)
		return ""
	}
	css := fontScaleCSS(app, percent)
	fontScaleCache[percent] = css
	return css
}

// fontScaleIdle is the layer's sheet at 100 %: the layer stays installed
// (empty) so it keeps its place below the user's custom CSS.
const fontScaleIdle = "/* font-scale: 100% */\n"

// applyFontScale installs the font-scale layer for percent and keeps it
// the lowest user layer, so custom CSS (T7) always wins over it. Main
// thread.
func applyFontScale(h *Host, percent int) {
	css := fontScaleSheet(percent)
	if css == "" {
		css = fontScaleIdle
	}
	if err := h.SetCSSLayer(fontScaleLayer, css); err != nil {
		log.Printf("font scale %d%%: %v", percent, err)
	}
	if h != nil && h.u != nil && h.u.css != nil {
		h.u.css.settingsLayerFirst(fontScaleLayer)
	}
}

// settingsLayerFirst moves layer name below every other user layer (GTK
// orders providers of one priority by insertion: all layers are removed
// and added back in the new order).
func (m *cssManager) settingsLayerFirst(name string) {
	idx := slices.Index(m.layerOrder, name)
	if idx <= 0 {
		return
	}
	for _, n := range m.layerOrder {
		gtk.StyleContextRemoveProviderForDisplay(m.display, m.layers[n])
	}
	m.layerOrder = append([]string{name}, slices.Delete(slices.Clone(m.layerOrder), idx, idx+1)...)
	for _, n := range m.layerOrder {
		gtk.StyleContextAddProviderForDisplay(m.display, m.layers[n], gtk.STYLE_PROVIDER_PRIORITY_USER)
	}
}
