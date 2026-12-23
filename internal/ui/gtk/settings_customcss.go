package gtkui

// Custom CSS (React AdvancedScreen "Custom CSS"): the user's stylesheet is
// the "custom" CSS layer, above the app CSS, the font scale and the theme
// colours. It is user input:
//   - at most model.MaxCustomCSS bytes of UTF-8 without NUL;
//   - no @import and no url() other than data: (GTK would read any local
//     file or device synchronously on the main thread — /dev/zero, a FIFO,
//     a network mount — and an @import pulls in unreviewed sheets);
//   - a sheet with GTK parse errors is refused and the previous layer
//     kept; the editor shows the first error with its line and column;
//   - WHATS4LINUX_SAFE_CSS=1 starts without it, so a sheet that hides the
//     window can always be removed (Settings → Advanced, or the file).
// The editor previews 300 ms after the last keystroke; Save persists off
// the main thread; Revert and leaving without saving put back the sheet
// that was in effect.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// customCSSLayer is the SetCSSLayer name of the user's stylesheet.
const customCSSLayer = "custom"

// envSafeCSS set to "1" (or true/yes/on) skips the custom CSS at startup.
const envSafeCSS = "WHATS4LINUX_SAFE_CSS"

// Layer names of the theme colours (theme_selector.go).
const (
	themeSelLayer      = "theme-colors"
	themeSelDraftLayer = "theme-colors-draft"
)

// customCSSDebounceDelay is the editor's preview delay.
const customCSSDebounceDelay = 300 * time.Millisecond

// customCSSIOTimeout bounds a load or save of the stylesheet.
const customCSSIOTimeout = 10 * time.Second

// Texts of the editor and its toasts.
const (
	customCSSTitle         = "Custom CSS"
	customCSSPlaceholder   = "/* Enter custom CSS here */"
	customCSSSave          = "Save custom CSS"
	customCSSRevert        = "Revert"
	customCSSApplied       = "Applied"
	customCSSLoading       = "Loading…"
	customCSSSafeStatus    = "Safe mode: the saved custom CSS is not applied until you change or reload it"
	customCSSToastSaved    = "Custom CSS saved"
	customCSSToastSaveErr  = "Couldn't save custom CSS"
	customCSSToastLoadErr  = "Couldn't load custom CSS"
	customCSSToastFix      = "Fix the custom CSS errors before saving"
	customCSSToastStartErr = "Custom CSS has errors and wasn't applied"
	customCSSToastSafe     = "Safe mode: custom CSS is not applied"
	customCSSToastNoSvc    = "Custom CSS can't be saved"
	customCSSUnsaved       = "Unsaved changes: save or revert them first"
	customCSSPreviewOff    = "Preview off: the saved CSS is back in effect; your text is kept"
	customCSSReset         = "Reset"
	customCSSPasteTooLarge = "That text is too large to paste here"
)

// customCSSError is a refused stylesheet: Line/Col (1-based; 0 = no
// position) and a translated message.
type customCSSError struct {
	Line, Col int
	Msg       string
	More      int // further GTK parse errors
}

func (e *customCSSError) Error() string {
	if e.Line == 0 {
		return "custom CSS: " + e.Msg
	}
	return fmt.Sprintf("custom CSS %d:%d: %s", e.Line, e.Col, e.Msg)
}

// customCSSErrorText is the editor's status for err ("" for nil).
func customCSSErrorText(err error) string {
	if err == nil {
		return ""
	}
	var ce *customCSSError
	if !errors.As(err, &ce) {
		return err.Error()
	}
	s := ce.Msg
	if ce.Line > 0 {
		s = i18n.Tf("Line %d, column %d: %s", ce.Line, ce.Col, ce.Msg)
	}
	if ce.More > 0 {
		s += " " + fmt.Sprintf(i18n.N("(%d more error)", "(%d more errors)", ce.More), ce.More)
	}
	return s
}

// customCSSCheck validates css before GTK sees it: size, plain text, no
// @import, url() only with data:. nil or a *customCSSError.
func customCSSCheck(css string) error {
	if len(css) > model.MaxCustomCSS {
		return &customCSSError{Msg: i18n.Tf("Custom CSS is too large (%d KiB, at most %d KiB)", customCSSKiB(len(css)), model.MaxCustomCSS/1024)}
	}
	if !utf8.ValidString(css) || strings.ContainsRune(css, 0) {
		return &customCSSError{Msg: i18n.T("Custom CSS must be plain text (UTF-8 without NUL characters)")}
	}
	norm := customCSSNormalize(css)
	if e := customCSSScan(norm); e != nil {
		return e
	}
	if e := customCSSGuard(norm); e != nil {
		return e
	}
	return nil
}

// customCSSNormalize preprocesses css like CSS Syntax §3.3 and GTK's
// tokenizer: CRLF, CR and FF become LF, NUL becomes U+FFFD. The scanner
// and GTK must see the same text — GTK reads an @import target while it
// parses, before any error is reported — so only normalised text is
// scanned and installed.
func customCSSNormalize(css string) string {
	if !strings.ContainsAny(css, "\r\f\x00") {
		return css
	}
	return customCSSNormalizer.Replace(css)
}

var customCSSNormalizer = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\f", "\n", "\x00", "\uFFFD")

// customCSSGuard is the second line of defence, independent of the
// tokenizer. It drops every backslash+newline continuation (GTK continues
// a name across one: "@imp\\<LF>ort" is @import), decodes CSS escapes and
// lowercases; the result must not contain "@import" anywhere (comments
// and strings included) nor "url(" — not part of a longer identifier —
// whose argument does not start with "data:". It fails closed and runs
// in linear time (it checks every startup and preview).
func customCSSGuard(norm string) *customCSSError {
	rs := []rune(norm)
	kept, src := customCSSDropContinuations(rs)
	text := make([]rune, 0, len(kept))
	at := make([]int, 0, len(kept))
	for i := 0; i < len(kept); {
		r, n := kept[i], 1
		if r == '\\' {
			r, n = customCSSDecodeEscape(kept, i)
		}
		text, at = append(text, unicode.ToLower(r)), append(at, src[i])
		i += n
	}
	has := func(k int, w string) bool {
		for _, c := range w {
			if k >= len(text) || text[k] != c {
				return false
			}
			k++
		}
		return true
	}
	for k := 0; k < len(text); k++ {
		switch {
		case text[k] == '@' && has(k, "@import"):
			return customCSSGuardError(rs, at[k], i18n.T("@import is not allowed in custom CSS, not even in a comment or string"))
		case text[k] == 'u' && has(k, "url(") && (k == 0 || !customCSSIdentRune(text[k-1])):
			j := k + len("url(")
			for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n') {
				j++
			}
			if j < len(text) && (text[j] == '"' || text[j] == '\'') {
				j++
			}
			if !has(j, "data:") {
				return customCSSGuardError(rs, at[k], i18n.T("Only data: URLs are allowed in custom CSS, not even in a comment or string"))
			}
		}
	}
	return nil
}

// customCSSDropContinuations drops every backslash+LF that GTK reads as
// a continuation: the run of backslashes before the LF is odd (an even run
// is escaped backslashes, and the LF a real newline). Dropping one leaves
// an even run, so it never exposes another continuation. src maps each
// kept rune to its index in rs. Linear time.
func customCSSDropContinuations(rs []rune) (kept []rune, src []int) {
	kept = make([]rune, 0, len(rs))
	src = make([]int, 0, len(rs))
	run := 0 // backslashes at the end of kept
	for i, r := range rs {
		switch {
		case r == '\\':
			run++
		case r == '\n' && run%2 == 1:
			kept, src = kept[:len(kept)-1], src[:len(src)-1]
			run--
			continue
		default:
			run = 0
		}
		kept, src = append(kept, r), append(src, i)
	}
	return kept, src
}

// customCSSGuardError reports msg at rune offset off of rs (line and
// column computed only now).
func customCSSGuardError(rs []rune, off int, msg string) *customCSSError {
	line, col := 1, 1
	for _, r := range rs[:off] {
		if r == '\n' {
			line, col = line+1, 1
		} else {
			col++
		}
	}
	return &customCSSError{Line: line, Col: col, Msg: msg}
}

// customCSSKiB rounds n bytes up to KiB.
func customCSSKiB(n int) int { return int(math.Ceil(float64(n) / 1024)) }

// customCSSScanner walks CSS like GTK's tokenizer far enough to find
// at-rules and url() functions outside comments and strings.
type customCSSScanner struct {
	rs        []rune
	i         int
	line, col int
}

func (s *customCSSScanner) advance(n int) {
	for ; n > 0 && s.i < len(s.rs); n-- {
		if s.rs[s.i] == '\n' {
			s.line++
			s.col = 1
		} else {
			s.col++
		}
		s.i++
	}
}

func (s *customCSSScanner) at(k int) rune {
	if s.i+k < len(s.rs) {
		return s.rs[s.i+k]
	}
	return -1
}

// customCSSScan returns the first blocked construct.
func customCSSScan(css string) *customCSSError {
	s := &customCSSScanner{rs: []rune(css), line: 1, col: 1}
	for s.i < len(s.rs) {
		c := s.rs[s.i]
		switch {
		case c == '/' && s.at(1) == '*':
			s.advance(2)
			for s.i < len(s.rs) && !(s.rs[s.i] == '*' && s.at(1) == '/') {
				s.advance(1)
			}
			s.advance(2)
		case c == '"' || c == '\'':
			s.skipString(c)
		case c == '@':
			line, col := s.line, s.col
			s.advance(1)
			if strings.EqualFold(s.ident(), "import") {
				return &customCSSError{Line: line, Col: col, Msg: i18n.T("@import is not allowed in custom CSS")}
			}
		case customCSSIdentRune(c) || c == '\\' && s.at(1) != '\n' && s.at(1) != -1:
			line, col := s.line, s.col
			name := s.ident()
			if strings.EqualFold(name, "url") && s.at(0) == '(' {
				s.advance(1)
				if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.urlArg())), "data:") {
					return &customCSSError{Line: line, Col: col, Msg: i18n.T("Only data: URLs are allowed in custom CSS")}
				}
			}
		default:
			s.advance(1)
		}
	}
	return nil
}

// skipString skips a quoted string (escapes included; an unescaped newline
// ends it, as in CSS) and returns its raw content.
func (s *customCSSScanner) skipString(q rune) string {
	s.advance(1)
	start := s.i
	for s.i < len(s.rs) {
		switch s.rs[s.i] {
		case '\\':
			s.advance(2)
			continue
		case q:
			raw := string(s.rs[start:s.i])
			s.advance(1)
			return raw
		case '\n':
			return string(s.rs[start:s.i])
		}
		s.advance(1)
	}
	return string(s.rs[start:s.i])
}

// urlArg reads the argument of url( up to the closing parenthesis.
func (s *customCSSScanner) urlArg() string {
	for s.i < len(s.rs) && unicode.IsSpace(s.rs[s.i]) {
		s.advance(1)
	}
	if c := s.at(0); c == '"' || c == '\'' {
		return s.skipString(c)
	}
	start := s.i
	for s.i < len(s.rs) && s.rs[s.i] != ')' {
		s.advance(1)
	}
	return string(s.rs[start:s.i])
}

// ident reads an identifier, decoding escapes and, like GTK (not the
// CSS spec), skipping backslash+newline.
func (s *customCSSScanner) ident() string {
	var b strings.Builder
	for s.i < len(s.rs) {
		c := s.rs[s.i]
		switch {
		case customCSSIdentRune(c):
			b.WriteRune(c)
			s.advance(1)
		case c == '\\' && s.at(1) == '\n':
			s.advance(2) // GTK continues a name across backslash+newline
		case c == '\\' && s.at(1) != -1:
			r, n := customCSSDecodeEscape(s.rs, s.i)
			b.WriteRune(r)
			s.advance(n)
		default:
			return b.String()
		}
	}
	return b.String()
}

// customCSSIdentRune reports whether c continues a CSS identifier.
func customCSSIdentRune(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// customCSSDecodeEscape decodes the escape at rs[i] ('\\'): up to six hex
// digits and one optional whitespace, or the next character. It returns
// the rune (U+FFFD for 0, surrogates and values above U+10FFFF) and the
// runes consumed.
func customCSSDecodeEscape(rs []rune, i int) (rune, int) {
	if i+1 >= len(rs) {
		return utf8.RuneError, 1
	}
	j := i + 1
	v := 0
	for j < len(rs) && j < i+7 && customCSSHex(rs[j]) >= 0 {
		v = v*16 + customCSSHex(rs[j])
		j++
	}
	if j == i+1 {
		return rs[j], 2
	}
	if j < len(rs) && unicode.IsSpace(rs[j]) {
		j++
	}
	r := rune(v)
	if v == 0 || v > unicode.MaxRune || r >= 0xd800 && r <= 0xdfff {
		r = utf8.RuneError
	}
	return r, j - i
}

func customCSSHex(c rune) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// customCSSParseRe splits a cssManager.setLayer error into the first
// "line:col: message" and the rest.
var (
	customCSSParseRe = regexp.MustCompile(`(?s)^(\d+):(\d+): (.*?)((?:; \d+:\d+: .*)?)$`)
	customCSSMoreRe  = regexp.MustCompile(`; \d+:\d+: `)
)

// customCSSParseError turns a SetCSSLayer error ("css layer \"custom\":
// 3:5: msg; 4:1: msg") into a *customCSSError (nil for nil).
func customCSSParseError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if i := strings.Index(msg, `": `); i >= 0 {
		msg = msg[i+3:]
	}
	m := customCSSParseRe.FindStringSubmatch(msg)
	if m == nil {
		return &customCSSError{Msg: msg}
	}
	var line, col int
	fmt.Sscan(m[1], &line)
	fmt.Sscan(m[2], &col)
	return &customCSSError{Line: line, Col: col, Msg: m[3], More: len(customCSSMoreRe.FindAllString(m[4], -1))}
}

// User CSS layer ranks (Host.SetCSSLayerAt), lowest first: the font
// scale (settings_fontscale.go) below every other layer, then layers
// without a rank (0), the theme colours, their draft and the custom CSS
// on top.
const (
	customCSSRankThemeColors = 100
	customCSSRankThemeDraft  = 101
	customCSSRankCustom      = 102
)

// customCSSRank is the rank of a settings layer (0 for others).
func customCSSRank(name string) int {
	switch name {
	case fontScaleLayer:
		return fontScaleRank
	case themeSelLayer:
		return customCSSRankThemeColors
	case themeSelDraftLayer:
		return customCSSRankThemeDraft
	case customCSSLayer:
		return customCSSRankCustom
	}
	return 0
}

// customCSSSetLayer installs a settings layer at its rank (tests replace
// it: no display needed).
var customCSSSetLayer = func(h *Host, name, css string) error {
	return h.SetCSSLayerAt(name, css, customCSSRank(name))
}

// customCSSApply checks css and installs it as the custom layer; blank
// css removes the layer. On error the previous layer stays. Main thread.
func customCSSApply(h *Host, css string) error {
	if strings.TrimSpace(css) == "" {
		return customCSSSetLayer(h, customCSSLayer, "")
	}
	if err := customCSSCheck(css); err != nil {
		return err
	}
	// GTK gets exactly the text that was checked.
	if err := customCSSSetLayer(h, customCSSLayer, customCSSNormalize(css)); err != nil {
		return customCSSParseError(err)
	}
	return nil
}

// customCSSSafe reports whether envSafeCSS asks to skip the custom CSS.
func customCSSSafe(lookup func(string) (string, bool)) bool {
	if lookup == nil {
		return false
	}
	v, _ := lookup(envSafeCSS)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// customCSSSizeText is the editor's size counter: "" up to 90 % of
// model.MaxCustomCSS, else "<n> KiB of <max> KiB".
func customCSSSizeText(n int) string {
	if n <= model.MaxCustomCSS*9/10 {
		return ""
	}
	return i18n.Tf("%d KiB of %d KiB", customCSSKiB(n), model.MaxCustomCSS/1024)
}

// customCSSMaxEditLine is the longest line the editor shows, in bytes
// (like model.MaxCustomCSS and every editor limit): GtkTextView lays a
// paragraph out in one piece, and a single 1 MiB line takes Pango tens of
// seconds on the main thread.
const customCSSMaxEditLine = 16 << 10 // bytes

// customCSSLineBreaks end a line for the editor's limits.
const customCSSLineBreaks = "\n\r\f"

// customCSSLongestLine is the length in bytes of s's longest line.
func customCSSLongestLine(s string) int {
	longest := 0
	for len(s) > 0 {
		i := strings.IndexAny(s, customCSSLineBreaks)
		if i < 0 {
			i = len(s)
		}
		longest = max(longest, i)
		if i == len(s) {
			break
		}
		s = s[i+1:]
	}
	return longest
}

// customCSSPasteFits reports whether inserting text keeps the editor's
// text within the limits of customCSSEditable, in bytes as there: total
// is the buffer's size, before and after are the buffer's text on the
// caret's line before and after it (each may hold line breaks; only the
// part next to the caret counts).
func customCSSPasteFits(total int, before, text, after string) bool {
	if total+len(text) > model.MaxCustomCSS {
		return false
	}
	if i := strings.LastIndexAny(before, customCSSLineBreaks); i >= 0 {
		before = before[i+1:]
	}
	if i := strings.IndexAny(after, customCSSLineBreaks); i >= 0 {
		after = after[:i]
	}
	if len(before)+len(text)+len(after) <= customCSSMaxEditLine {
		return true // fast path: the joined line is short enough anyway
	}
	return customCSSLongestLine(before+text+after) <= customCSSMaxEditLine
}

// customCSSEditable reports whether s can be shown in the editor: at
// most model.MaxCustomCSS bytes and no line over customCSSMaxEditLine.
func customCSSEditable(s string) bool {
	return len(s) <= model.MaxCustomCSS && customCSSLongestLine(s) <= customCSSMaxEditLine
}

// customCSSDisplay makes a stylesheet read from disk safe for a
// GtkTextBuffer (valid UTF-8, no NUL); the check still reports it.
func customCSSDisplay(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "�")
}

// customCSSDebouncer runs the latest triggered function once delay has
// passed without another trigger. after schedules a one-shot callback
// and returns its cancel (nil: run at once). Main thread.
type customCSSDebouncer struct {
	delay  time.Duration
	after  func(time.Duration, func()) (cancel func())
	cancel func()
}

// Trigger (re)starts the wait for f.
func (d *customCSSDebouncer) Trigger(f func()) {
	d.Stop()
	if f == nil {
		return
	}
	if d.after == nil {
		f()
		return
	}
	d.cancel = d.after(d.delay, func() {
		d.cancel = nil
		f()
	})
}

// Stop cancels a pending run.
func (d *customCSSDebouncer) Stop() {
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

// Pending reports whether a run waits.
func (d *customCSSDebouncer) Pending() bool { return d.cancel != nil }

// customCSSGLibAfter is the GTK timer source of the debouncer.
func customCSSGLibAfter(d time.Duration, f func()) func() {
	id := glib.TimeoutAdd(uint(d/time.Millisecond), func() bool {
		f()
		return false
	})
	return func() { glib.SourceRemove(id) }
}

// customCSSState is the custom CSS of one Host. It lives outside Host.Ext,
// which a logout resets, because the stylesheet layer outlives a logout
// (custom.css is a device setting, not account data). Main thread only.
type customCSSState struct {
	committed string // the sheet in the custom layer after startup, reload or save
	saved     string // custom.css as last read or written
	safe      bool   // started with envSafeCSS: nothing applied yet
	themeCSS  string // the theme-colors layer's sheet
	err       error  // why the saved sheet was refused at startup or reload
	editor    *customCSSEditor
}

// customCSSStates holds the state per Host (one per window); an entry is
// dropped when its window goes away (customCSSForget).
var customCSSStates = map[*Host]*customCSSState{}

// customCSSStateOf returns h's state (a throwaway one for nil).
func customCSSStateOf(h *Host) *customCSSState {
	if h == nil {
		return &customCSSState{}
	}
	st := customCSSStates[h]
	if st == nil {
		st = &customCSSState{}
		customCSSStates[h] = st
	}
	return st
}

// customCSSForget drops h's state when its window is unrealized or
// destroyed (the UI destroys it on shutdown). Only the window's own
// signals are used, so nothing outlives it to be disconnected.
func customCSSForget(h *Host) {
	w := h.Window()
	if w == nil {
		return
	}
	forget := func() { delete(customCSSStates, h) }
	w.ConnectUnrealize(forget)
	w.ConnectDestroy(forget)
}

// customCSSService is h's settings service (nil = none).
func customCSSService(h *Host) model.SettingsService {
	svc, _ := h.Backend().(model.SettingsService)
	return svc
}

// customCSSGo runs f off the main thread with a bounded context and
// posts done(result) back; without a main loop (tests without Post) the
// result is dropped.
func customCSSGo[T any](h *Host, f func(ctx context.Context) (T, error), done func(T, error)) {
	c := h.Context()
	parent := context.Background()
	post := func(func()) {}
	if c != nil {
		if c.Ctx != nil {
			parent = c.Ctx
		}
		if c.Post != nil {
			post = c.Post
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, customCSSIOTimeout)
		v, err := f(ctx)
		cancel()
		post(func() { done(v, err) })
	}()
}

// customCSSLoad reads custom.css off the main thread; done runs on it.
func customCSSLoad(h *Host, done func(css string, err error)) {
	svc := customCSSService(h)
	if svc == nil {
		done("", errCustomCSSNoService)
		return
	}
	customCSSGo(h, svc.CustomCSS, done)
}
