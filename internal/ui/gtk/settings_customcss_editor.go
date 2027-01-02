package gtkui

// The custom CSS editor of Settings → Advanced (React AdvancedScreen
// "Custom CSS"; see settings_customcss.go for the rules). Main thread
// only.

import (
	"context"
	"log"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// customCSSEditor is the "Custom CSS" section of Advanced.
type customCSSEditor struct {
	h  *Host
	st *customCSSState

	root        *gtk.Box
	view        *gtk.TextView
	buf         *gtk.TextBuffer
	placeholder *gtk.Label
	status      *gtk.Label
	size        *gtk.Label
	save        *gtk.Button
	revert      *gtk.Button
	reset       *gtk.Button

	debounce  customCSSDebouncer
	quiet     bool   // SetText in progress
	previewed bool   // the layer shows the editor's text, not st.committed
	live      string // the text the editor last put in effect
	announced string // the last error announced to assistive technology
	loading   bool
	saving    bool
	tooLarge  bool // custom.css cannot be shown (customCSSEditable)
	closed    bool
	onLoaded  []func()
}

// newCustomCSSEditor builds the editor and loads custom.css off the main
// thread. sc.OnLeave restores the committed sheet.
func newCustomCSSEditor(sc *settingsCtx) *customCSSEditor {
	e := &customCSSEditor{h: sc.Host, st: customCSSStateOf(sc.Host)}
	e.debounce = customCSSDebouncer{delay: customCSSDebounceDelay, after: customCSSGLibAfter}
	e.root = gtk.NewBox(gtk.OrientationVertical, 8)
	e.root.AddCSSClass("customcss")
	title := gtk.NewLabel(i18n.T(customCSSTitle))
	title.AddCSSClass("settings-heading")
	title.SetXAlign(0)
	e.root.Append(title)

	e.buf = gtk.NewTextBuffer(nil)
	e.view = gtk.NewTextViewWithBuffer(e.buf)
	e.view.AddCSSClass("customcss-text")
	e.view.SetMonospace(true)
	e.view.SetWrapMode(gtk.WrapWordChar)
	e.view.SetAcceptsTab(true)
	e.view.SetTopMargin(12)
	e.view.SetBottomMargin(12)
	e.view.SetLeftMargin(12)
	e.view.SetRightMargin(12)
	settingsA11yLabelledBy(e.view, title)
	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("customcss-scroll")
	scroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyAutomatic)
	scroll.SetSizeRequest(-1, 160) // React h-40
	scroll.SetChild(e.view)
	e.placeholder = gtk.NewLabel(i18n.T(customCSSPlaceholder))
	e.placeholder.AddCSSClass("customcss-placeholder")
	e.placeholder.SetWrap(true)
	e.placeholder.SetHAlign(gtk.AlignStart)
	e.placeholder.SetVAlign(gtk.AlignStart)
	e.placeholder.SetCanTarget(false)
	over := gtk.NewOverlay()
	over.SetChild(scroll)
	over.AddOverlay(e.placeholder)
	e.root.Append(over)

	e.status = gtk.NewLabel("")
	e.status.AddCSSClass("customcss-status")
	e.status.SetXAlign(0)
	e.status.SetWrap(true)
	mouseSelectable(e.status) // copyable, but no Tab stop (label_select.go)
	e.size = gtk.NewLabel("")
	e.size.AddCSSClass("customcss-size")
	e.size.SetVisible(false)
	info := gtk.NewBox(gtk.OrientationHorizontal, 12)
	e.status.SetHExpand(true)
	info.Append(e.status)
	info.Append(e.size)
	e.root.Append(info)

	btns := gtk.NewBox(gtk.OrientationHorizontal, 8)
	e.save = gtk.NewButtonWithLabel(i18n.T(customCSSSave))
	// At large text scales the action row can be wider than the settings pane.
	if label, ok := e.save.Child().(*gtk.Label); ok {
		label.SetWrap(true)
		label.SetJustify(gtk.JustifyCenter)
	}
	e.save.AddCSSClass("customcss-save")
	e.save.ConnectClicked(e.Save)
	e.revert = gtk.NewButtonWithLabel(i18n.T(customCSSRevert))
	e.revert.AddCSSClass("customcss-revert")
	e.revert.ConnectClicked(e.Revert)
	e.reset = gtk.NewButtonWithLabel(i18n.T(customCSSReset))
	e.reset.AddCSSClass("customcss-revert")
	e.reset.ConnectClicked(e.Reset)
	e.reset.SetVisible(false)
	btns.Append(e.save)
	btns.Append(e.revert)
	btns.Append(e.reset)
	e.root.Append(btns)

	watchEmpty(e.view, e.placeholder.SetVisible)
	e.buf.ConnectChanged(e.changed)
	e.buf.ConnectInsertText(func(at *gtk.TextIter, text string, _ int) { e.inserting(at, text) })
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		return keyval == gdk.KEY_Escape && e.escape()
	})
	e.view.AddController(keys)
	e.st.editor = e
	sc.OnLeave(e.leave)
	e.load()
	return e
}

// Widget is the section.
func (e *customCSSEditor) Widget() gtk.Widgetter { return e.root }

// Text is the editor's text.
func (e *customCSSEditor) Text() string {
	start, end := e.buf.Bounds()
	return e.buf.Text(start, end, false)
}

// SetText replaces the text without previewing it. Text the editor
// cannot show (customCSSEditable) is not put in the buffer: the editor
// says so and offers Reset.
func (e *customCSSEditor) SetText(s string) {
	e.debounce.Stop()
	e.tooLarge = !customCSSEditable(s)
	shown := s
	if e.tooLarge {
		shown = ""
	}
	e.quiet = true
	e.buf.SetText(customCSSDisplay(shown))
	e.quiet = false
	e.placeholder.SetVisible(e.buf.CharCount() == 0 && !e.tooLarge) // a text too large to show is not an empty one
	e.view.SetEditable(!e.tooLarge && !e.loading)
	e.save.SetSensitive(!e.tooLarge && !e.saving)
	e.reset.SetVisible(e.tooLarge)
	e.showSize(len(shown))
	if e.tooLarge {
		e.setStatus(i18n.Tf("Custom CSS is too large to edit here (%d KiB, longest line %d KiB). Reset starts an empty sheet; saving it replaces the file.",
			customCSSKiB(len(s)), customCSSKiB(customCSSLongestLine(s))), true)
	}
}

// Reset empties an editor that could not show custom.css (nothing is
// saved until Save).
func (e *customCSSEditor) Reset() {
	if e.closed || !e.tooLarge {
		return
	}
	e.SetText("")
	e.setStatus("", false)
	e.view.GrabFocus()
}

// inserting refuses an insertion that would make the text too large to
// edit (insert-text, before the default handler): over
// model.MaxCustomCSS, or a line over customCSSMaxEditLine once joined
// with the text around the caret. Bytes, like customCSSEditable.
func (e *customCSSEditor) inserting(at *gtk.TextIter, text string) {
	if e.quiet || e.closed {
		return
	}
	before, after := e.lineAround(at)
	if !customCSSPasteFits(e.sizeFor(len(text)), before, text, after) {
		e.buf.StopEmission("insert-text")
		e.setStatus(i18n.T(customCSSPasteTooLarge), true)
	}
}

// sizeFor is the buffer's size in bytes for an insertion of n bytes:
// while even 4 bytes per character leave room, the character count
// stands in (no copy of the text on every keystroke).
func (e *customCSSEditor) sizeFor(n int) int {
	if chars := e.buf.CharCount(); 4*chars+n <= model.MaxCustomCSS {
		return chars
	}
	return len(e.Text())
}

// lineAround is the text of at's line before and after at.
func (e *customCSSEditor) lineAround(at *gtk.TextIter) (before, after string) {
	start, end := at.Copy(), at.Copy()
	start.SetLineOffset(0)
	if !end.EndsLine() {
		end.ForwardToLineEnd()
	}
	return e.buf.Text(start, at, true), e.buf.Text(at, end, true)
}

// load fills the editor from custom.css (React GetCustomCSS on mount).
func (e *customCSSEditor) load() {
	e.loading = true
	e.view.SetEditable(false)
	e.setStatus(i18n.T(customCSSLoading), false)
	customCSSLoad(e.h, func(css string, err error) {
		if e.closed {
			return
		}
		defer e.loaded()
		e.loading = false
		if err != nil {
			log.Printf("custom css: load: %v", err)
			e.SetText(e.st.saved)
			e.setStatus(i18n.T(customCSSToastLoadErr), true)
			return
		}
		e.st.saved = css
		e.SetText(css)
		if !e.tooLarge {
			e.showIdle(css)
		}
	})
}

// loaded runs the callbacks waiting for the first load.
func (e *customCSSEditor) loaded() {
	fs := e.onLoaded
	e.onLoaded = nil
	for _, f := range fs {
		f()
	}
}

// whenLoaded runs f once the editor shows custom.css (screenshots).
func (e *customCSSEditor) whenLoaded(f func()) {
	if !e.loading {
		f()
		return
	}
	e.onLoaded = append(e.onLoaded, f)
}

// idleStatus is the status for the committed sheet css.
func (e *customCSSEditor) idleStatus(css string) string {
	switch {
	case e.st.safe && css != "" && css != e.st.committed:
		return i18n.T(customCSSSafeStatus)
	case strings.TrimSpace(css) == "":
		return ""
	case css != e.st.committed:
		if e.st.err != nil && css == e.st.saved {
			return customCSSErrorText(e.st.err)
		}
		if err := customCSSCheck(css); err != nil {
			return customCSSErrorText(err)
		}
		return i18n.T(customCSSToastStartErr)
	}
	return i18n.T(customCSSApplied)
}

// changed debounces the live preview.
func (e *customCSSEditor) changed() {
	if e.quiet || e.closed {
		return
	}
	e.debounce.Trigger(e.preview)
}

// preview applies the editor's text now.
func (e *customCSSEditor) preview() {
	if e.closed {
		return
	}
	text := e.Text()
	e.showSize(len(text))
	if err := customCSSApply(e.h, text); err != nil {
		e.setStatus(customCSSErrorText(err), true)
		return
	}
	e.applied(text)
}

// applied records that text is in effect (not necessarily saved).
func (e *customCSSEditor) applied(text string) {
	e.live = text
	e.previewed = text != e.st.committed
	if strings.TrimSpace(text) == "" {
		e.setStatus("", false)
	} else {
		e.setStatus(i18n.T(customCSSApplied), false)
	}
}

// Save persists the text (React handleSaveCSS) once it applies cleanly.
func (e *customCSSEditor) Save() {
	if e.closed || e.saving || e.loading || e.tooLarge {
		return
	}
	e.debounce.Stop()
	text := e.Text()
	e.showSize(len(text))
	if err := customCSSApply(e.h, text); err != nil {
		e.setStatus(customCSSErrorText(err), true)
		e.h.Toast(i18n.T(customCSSToastFix))
		return
	}
	e.applied(text)
	svc := customCSSService(e.h)
	if svc == nil {
		e.h.Toast(i18n.T(customCSSToastNoSvc))
		return
	}
	e.saving = true
	e.save.SetSensitive(false)
	customCSSGo(e.h, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, svc.SetCustomCSS(ctx, text)
	}, func(_ struct{}, err error) {
		e.saving = false
		e.save.SetSensitive(!e.tooLarge)
		if err != nil {
			log.Printf("custom css: save: %v", err)
			e.h.Toast(i18n.T(customCSSToastSaveErr))
			return
		}
		e.st.saved, e.st.committed, e.st.safe = text, text, false
		if e.closed {
			// Left while saving: the saved sheet is the one in effect.
			if err := customCSSApply(e.h, text); err != nil {
				log.Printf("custom css: %v", err)
			}
		} else {
			// Typing during the save may have put a newer, unsaved
			// sheet in effect: that one is still a preview.
			e.previewed = e.live != e.st.committed
		}
		e.h.Toast(i18n.T(customCSSToastSaved))
	})
}

// Revert puts the saved text back and the committed sheet in effect.
func (e *customCSSEditor) Revert() {
	if e.closed || e.loading || e.saving {
		return // while saving, the outcome decides what is in effect
	}
	e.debounce.Stop()
	e.SetText(e.st.saved)
	e.restore()
	if !e.tooLarge {
		e.showIdle(e.st.saved)
	}
}

// restore re-installs the committed sheet after a preview.
func (e *customCSSEditor) restore() {
	if !e.previewed {
		return
	}
	e.previewed = false
	e.live = e.st.committed
	if err := customCSSApply(e.h, e.st.committed); err != nil {
		log.Printf("custom css: restore: %v", err) // it applied before
	}
}

// Reloaded shows css read from disk (Reload Customizations).
func (e *customCSSEditor) Reloaded(css string, err error) {
	if e.closed {
		return
	}
	e.SetText(css)
	if err != nil {
		e.restore() // the refused sheet left a preview in place
		if !e.tooLarge {
			e.setStatus(customCSSErrorText(err), true)
		}
		return
	}
	e.previewed = false
	if !e.tooLarge {
		e.showIdle(css)
	}
}

// showIdle shows the status of the shown text css when nothing is being
// previewed (an error when it is not the sheet in effect).
func (e *customCSSEditor) showIdle(css string) {
	text := e.idleStatus(css)
	e.setStatus(text, text != "" && text != i18n.T(customCSSApplied) && text != i18n.T(customCSSSafeStatus))
}

// escape handles Escape in the editor; it reports whether it did. A
// preview in effect (or pending) is turned off first, so a sheet that
// hides the window can be undone blind; then, while the text differs
// from custom.css, Escape does not close the page (and drop the edits).
func (e *customCSSEditor) escape() bool {
	if e.closed || e.loading {
		return false
	}
	if e.saving {
		return true // keep the page while the save runs; change nothing
	}
	if e.previewed || e.debounce.Pending() {
		e.debounce.Stop()
		e.restore()
		e.setStatus(i18n.T(customCSSPreviewOff), false)
		return true
	}
	if e.Text() == e.st.saved {
		return false
	}
	e.setStatus(i18n.T(customCSSUnsaved), true)
	return true
}

// leave drops the preview (the screen or the page is left).
func (e *customCSSEditor) leave() {
	if e.closed {
		return
	}
	e.debounce.Stop()
	e.restore()
	e.closed = true
	if e.st.editor == e {
		e.st.editor = nil
	}
}

// showSize shows the size counter near the limit.
func (e *customCSSEditor) showSize(n int) {
	s := customCSSSizeText(n)
	e.size.SetText(s)
	e.size.SetVisible(s != "")
	if n > model.MaxCustomCSS {
		e.size.AddCSSClass("error")
	} else {
		e.size.RemoveCSSClass("error")
	}
}

// setStatus shows the status line (error styled when bad).
// An error is also announced to assistive technology (once per text).
func (e *customCSSEditor) setStatus(s string, bad bool) {
	e.status.SetText(s)
	e.status.SetVisible(s != "")
	if !bad {
		e.status.RemoveCSSClass("error")
		e.announced = ""
		return
	}
	e.status.AddCSSClass("error")
	if s != e.announced {
		e.announced = s
		customCSSAnnounce(e.status, s)
	}
}

// customCSSAnnounce reads msg out (gtk_accessible_announce, GTK 4.14;
// tests replace it).
var customCSSAnnounce = func(l *gtk.Label, msg string) {
	l.Announce(msg, gtk.AccessibleAnnouncementPriorityMedium)
}
