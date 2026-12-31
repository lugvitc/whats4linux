package gtkui

// UI scale (React GeneralSettingsScreen "Font Size", Ctrl + / - / 0):
// the app CSS sets type and layout in px, so scaling means re-emitting the
// scalable declarations of the app CSS (font sizes plus spacing and box
// metrics, see uiScaleProps), scaled, as a user CSS layer with the same
// selectors. The layer sits above the app CSS, so each scaled rule wins
// over its original while the rules keep their relative specificity and
// order.

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
)

// fontScaleLayer is the SetCSSLayer name of the scaled font sizes.
const fontScaleLayer = "font-scale"

// uiScaleProps are the CSS properties whose px lengths follow the UI scale:
// type, spacing and box metrics grow together with the text. Properties left
// out keep their exact geometry on purpose: border/outline widths stay
// hairlines, shadows keep their depth, and transforms/transitions keep their
// motion. A shorthand is listed with all its longhands: the layer has to
// repeat every declaration that can override a scaled one (fontScaleCSS).
var uiScaleProps = map[string]bool{
	"font-size": true, "line-height": true, "letter-spacing": true,
	"padding": true, "padding-top": true, "padding-right": true,
	"padding-bottom": true, "padding-left": true,
	"margin": true, "margin-top": true, "margin-right": true,
	"margin-bottom": true, "margin-left": true,
	"gap": true, "row-gap": true, "column-gap": true, "border-spacing": true,
	"min-width": true, "min-height": true, "max-width": true, "max-height": true,
	"width": true, "height": true,
	"border-radius": true, "border-top-left-radius": true, "border-top-right-radius": true,
	"border-bottom-right-radius": true, "border-bottom-left-radius": true,
	"outline-offset": true, "-gtk-icon-size": true,
}

// uiScaleFineProps are the scalable properties whose px lengths scale to
// half pixels: type metrics, which reach Pango as they are, and corner
// radii, which only bend a corner. Every other scalable property places or
// sizes a box and scales to whole pixels (wholePx): GTK lays a widget out
// with the whole pixels of a fractional padding but paints its background
// and border with the fraction, half a pixel off the grid, where a 1 px
// border is two half-strength rows.
var uiScaleFineProps = map[string]bool{
	"font-size": true, "line-height": true, "letter-spacing": true,
	"border-radius": true, "border-top-left-radius": true, "border-top-right-radius": true,
	"border-bottom-right-radius": true, "border-bottom-left-radius": true,
}

// pxRounding is how a scaled px length (already rounded to half a pixel)
// becomes the length the layer states.
type pxRounding int

const (
	// pxHalf keeps the half pixel (uiScaleFineProps).
	pxHalf pxRounding = iota
	// pxFloor is what GTK's layout makes of a padding or margin: the
	// fraction is dropped (6.5 → 6, -4.5 → -4) and a positive length under
	// 1 px is 1 px.
	pxFloor
	// pxCeil is what it makes of a minimum size: rounded up (38.5 → 39).
	pxCeil
	// pxTrunc is what it makes of a spacing or an icon size: the fraction
	// is dropped (6.5 → 6, 0.5 → 0).
	pxTrunc
)

// uiScaleRounding is the rounding of the px lengths of scalable property
// prop: the one GTK's layout applies to a fractional length of that
// property itself (TestWholePxMatchesGTK measures it), so that stating the
// whole pixels changes no widget's size or place (TestUIScaleLayerKeepsLayout)
// and only moves what the widget paints onto those pixels. An outline
// offset is not laid out; it is cut like a padding.
func uiScaleRounding(prop string) pxRounding {
	switch {
	case uiScaleFineProps[prop]:
		return pxHalf
	case prop == "min-width" || prop == "min-height" || prop == "width" || prop == "height" ||
		prop == "max-width" || prop == "max-height":
		return pxCeil
	case prop == "border-spacing" || prop == "-gtk-icon-size" || prop == "gap" ||
		prop == "row-gap" || prop == "column-gap":
		return pxTrunc
	}
	return pxFloor
}

// fontScaleCSS scales the type and layout declarations of appCSS by percent
// (px values rounded to 0.5 px, those of box metrics then to the whole
// pixels of uiScaleRounding), keeping each rule's selector. Every
// declaration of a scalable property is repeated, also when its value does
// not scale (0, 1px, em, %, keywords): the layer sits above the app CSS, so
// a scaled rule beats every app rule whatever its specificity, and a rule
// that resets a length ("padding: 0" on a more specific selector) keeps its
// place in the cascade only if the layer carries it too. A root rule
// "window { font-size: <percent>%; }" scales the text of windows without app
// CSS (dialogs). Comments, strings and at-rules are skipped. percent 100
// (or ≤ 0) → "". Pure.
func fontScaleCSS(appCSS string, percent int) string {
	return scaleLayerCSS(appCSS, percent, scaleDeclValue)
}

// scaleLayerCSS is fontScaleCSS with scale as the value of each scalable
// declaration (scaleDeclValue in the app; tests build the half-pixel layer
// with it to compare layouts).
func scaleLayerCSS(appCSS string, percent int, scale func(prop, value string, percent int) string) string {
	if percent == 100 || percent <= 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "window { font-size: %d%%; }\n", percent)
	for _, r := range cssRules(stripCSSComments(appCSS)) {
		var decls []string
		for _, d := range splitCSSTop(r.body, ';') {
			name, value, ok := strings.Cut(d, ":")
			if !ok {
				continue
			}
			prop := strings.ToLower(strings.TrimSpace(name))
			if !uiScaleProps[prop] {
				continue
			}
			decls = append(decls, prop+": "+scale(prop, strings.TrimSpace(value), percent)+";")
		}
		if len(decls) > 0 {
			fmt.Fprintf(&b, "%s { %s }\n", r.selector, strings.Join(decls, " "))
		}
	}
	return b.String()
}

// scaleDeclValue is the value of a scalable declaration at percent: a font
// size scales whole, a layout value scales each of its px lengths above 1 px
// (rounded as uiScaleRounding says for prop); a value without such lengths
// comes back unchanged. Pure.
func scaleDeclValue(prop, value string, percent int) string {
	if prop != "font-size" {
		return scalePxList(value, percent, uiScaleRounding(prop))
	}
	if v, ok := scalePx(value, percent); ok {
		return v
	}
	return value
}

// scalePxList scales every px length token in a CSS value ("8px 12px",
// "0 1px solid") by percent, rounded to half pixels and then as round says,
// preserving the rest of the text exactly. Tokens of at most 1 px keep their
// size so separator hairlines stay crisp, and a number glued to a preceding
// identifier is never treated as a length (scientific notation like 1e400px
// stays intact). Pure.
func scalePxList(value string, percent int, round pxRounding) string {
	var b strings.Builder
	for i := 0; i < len(value); {
		c := value[i]
		if !startsCSSNumber(value, i) {
			b.WriteByte(c)
			i++
			continue
		}
		j := i
		if value[j] == '-' || value[j] == '+' {
			j++
		}
		for j < len(value) && (value[j] >= '0' && value[j] <= '9' || value[j] == '.') {
			j++
		}
		if j+2 <= len(value) && strings.EqualFold(value[j:j+2], "px") {
			tok := value[i : j+2]
			if num, err := strconv.ParseFloat(strings.TrimSuffix(strings.ToLower(tok), "px"), 64); err == nil && math.Abs(num) > 1 {
				if v, ok := scalePxTo(tok, percent, round); ok {
					tok = v
				}
			}
			b.WriteString(tok)
			i = j + 2
			continue
		}
		b.WriteString(value[i:j])
		i = j
	}
	return b.String()
}

// startsCSSNumber reports whether i begins a CSS number: a digit, or a sign
// or dot followed by a digit, not glued to a preceding identifier. Pure.
func startsCSSNumber(s string, i int) bool {
	if i > 0 {
		p := s[i-1]
		if p >= '0' && p <= '9' || p == '.' || p >= 'a' && p <= 'z' || p >= 'A' && p <= 'Z' {
			return false
		}
	}
	c := s[i]
	if c >= '0' && c <= '9' {
		return true
	}
	if (c == '-' || c == '+' || c == '.') && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
		return true
	}
	return false
}

// scalePx scales "<number>px" (optionally "!important") by percent, rounded
// to half a pixel.
func scalePx(value string, percent int) (string, bool) {
	return scalePxTo(value, percent, pxHalf)
}

// wholePx is f px (a multiple of half a pixel) rounded as round says. Pure.
func wholePx(f float64, round pxRounding) float64 {
	switch round {
	case pxHalf:
		return f
	case pxCeil:
		f = math.Ceil(f)
	case pxFloor:
		if f > 0 && f < 1 {
			return 1
		}
		f = math.Trunc(f)
	default:
		f = math.Trunc(f)
	}
	if f == 0 {
		return 0 // never -0
	}
	return f
}

// scalePxTo scales "<number>px" (optionally "!important") by percent,
// rounded to half a pixel and then as round says.
func scalePxTo(value string, percent int, round pxRounding) (string, bool) {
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
	f = wholePx(math.Round(f*float64(percent)/100*2)/2, round)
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

// fontScaleRank is the font-scale layer's rank (Host.SetCSSLayerAt):
// below every other user layer, so custom CSS (T7) always wins over it.
const fontScaleRank = -100

// uiScalePercent is the effective UI scale of the installed layer (the Font
// size setting × the platform scale GDK did not apply). Main thread only;
// Go-drawn widgets (icons, sidebar) read it so they follow the CSS layer.
var uiScalePercent = 100

// scaleSize returns n scaled by percent (rounded), at least 1 for a positive
// n. Pure.
func scaleSize(n, percent int) int {
	if n <= 0 || percent <= 0 || percent == 100 {
		return n
	}
	v := (n*percent + 50) / 100
	if v < 1 {
		v = 1
	}
	return v
}

// combineUIScale multiplies the app's font scale by the platform scale GDK
// did not apply, rounded to the nearest percent. Pure.
func combineUIScale(percent, system int) int {
	if percent <= 0 || system <= 100 {
		return percent
	}
	return (percent*system + 50) / 100
}

// fontScaleBuilding is the set of percents a worker is already computing:
// applyFontScale must not spawn a second worker for a percent already in
// flight (a rapid zoom burst otherwise piles up unbounded goroutines).
// Main thread only.
var fontScaleBuilding = map[int]bool{}

// applyFontScale installs the UI-scale layer for percent (the Font size
// setting, multiplied by the platform scale GDK did not apply) as the lowest
// user layer. Uncached sheets are computed off the main thread and installed
// when ready. Main thread.
func applyFontScale(h *Host, percent int) {
	percent = combineUIScale(percent, systemUIScalePercent(h))
	uiScalePercent = percent
	rescaleWidgets(percent)
	if h != nil && h.u != nil && h.u.chatRelayout != nil {
		h.u.chatRelayout()
	}
	if percent == 100 || percent <= 0 {
		if err := h.SetCSSLayerAt(fontScaleLayer, fontScaleIdle, fontScaleRank); err != nil {
			log.Printf("font scale %d%%: %v", percent, err)
		}
		return
	}
	if css, ok := fontScaleCache[percent]; ok {
		if css == "" {
			css = fontScaleIdle
		}
		if err := h.SetCSSLayerAt(fontScaleLayer, css, fontScaleRank); err != nil {
			log.Printf("font scale %d%%: %v", percent, err)
		}
		return
	}
	if h != nil && h.u != nil && h.u.css != nil {
		if _, exists := h.u.css.layers[fontScaleLayer]; !exists {
			if err := h.SetCSSLayerAt(fontScaleLayer, fontScaleIdle, fontScaleRank); err != nil {
				log.Printf("font scale %d%%: %v", percent, err)
			}
		}
	}
	if fontScaleBuilding[percent] {
		// A worker for this percent is already running; its result
		// installs itself if this percent is still current when it
		// lands, and caches the sheet either way.
		return
	}
	fontScaleBuilding[percent] = true
	post := hostPost(h)
	go func() {
		app, err := embeddedCSS("")
		if err != nil {
			log.Printf("font scale: %v", err)
			post(func() { delete(fontScaleBuilding, percent) })
			return
		}
		css := fontScaleCSS(app, percent)
		post(func() {
			delete(fontScaleBuilding, percent)
			fontScaleCache[percent] = css
			// Install by current scale, not by generation: a result for
			// a superseded percent must not win, but one for the
			// percent the user returned to must install even when a
			// later applyFontScale bumped the generation.
			if percent != uiScalePercent {
				return
			}
			layer := css
			if layer == "" {
				layer = fontScaleIdle
			}
			if err := h.SetCSSLayerAt(fontScaleLayer, layer, fontScaleRank); err != nil {
				log.Printf("font scale %d%%: %v", percent, err)
			}
		})
	}()
}
