package gtkui

// Settings → Advanced (React AdvancedScreen.tsx): the theme colour
// selector, the custom CSS editor, "Reload Customizations" and "Session
// Management" (re-initialize the WhatsApp connection; shown only when
// the backend is a model.Reconnector). React's custom JS and ease editor
// are dropped (spec non-goals). The startup hook "custom-css" installs
// the saved theme colours (and follows them) and the custom CSS unless
// WHATS4LINUX_SAFE_CSS is set.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// IDs of the registrations (plan Appendix A).
const (
	advancedScreenID   = "advanced"
	customCSSStartupID = "custom-css"
	advancedShotScreen = "settings-advanced"
	advancedShotColors = "settings-colors"
)

// Texts of the screen (React AdvancedScreen; "JS" dropped).
const (
	advancedReloadTitle  = "Reload Customizations"
	advancedReloadDesc   = "Reload custom CSS from disk. Useful if you edited the file externally."
	advancedReloadButton = "Reload CSS"
	advancedSessionTitle = "Session Management"
	advancedSessionDesc  = "Re-initialize the WhatsApp connection. Use this if you're experiencing sync issues."
	advancedReinitButton = "Re-initialize Connection"
	advancedReloaded     = "Custom CSS reloaded from disk"
	advancedReconnecting = "Reconnecting…"
	advancedReconnectErr = "Couldn't re-initialize the connection"
	advancedConfirmTitle = "Re-initialize connection?"
	advancedConfirmText  = "Whats4Linux disconnects from WhatsApp and connects again. Nothing is deleted: you stay logged in, and your chats, media and settings are kept."
	advancedConfirmNo    = "Cancel"
	advancedConfirmYes   = "Re-initialize"
	advancedConfirmYesIx = 1
)

// advancedScreen is the "advanced" settings screen (Order 80).
var advancedScreen = settingsScreenSpec{
	ID: advancedScreenID, Label: "Advanced", Description: "CSS editor, developer options",
	Icon: iconSettingsDots, Order: 80, New: newSettingsAdvanced, Rows: settingsAdvancedRows,
}

func init() {
	advancedRegisterScreen()
	advancedRegisterExtensions()
}

// advancedRegisterScreen registers the screen.
func advancedRegisterScreen() { registerSettingsScreen(advancedScreen) }

// advancedRegisterExtensions registers the startup hook and the
// screenshot actions.
func advancedRegisterExtensions() {
	registerStartup(customCSSStartupID, customCSSStartup)
	registerScreenshotAction(advancedShotScreen, func(h *Host, done func(error)) {
		p, e, err := advancedOpen(h)
		if err != nil {
			done(err)
			return
		}
		p.whenProfile(func() { e.whenLoaded(func() { done(nil) }) })
	})
	registerScreenshotAction(advancedShotColors, func(h *Host, done func(error)) {
		p, e, err := advancedOpen(h)
		if err != nil {
			done(err)
			return
		}
		s := openThemeSelector(h)
		label := "sent bubble bg"
		if themeSelIsDark(h) {
			label = "sent bubble dark bg"
		}
		if s == nil || !s.Select("Chat Bubble") || !s.SetDraft(label, "#ffd6a5") {
			done(errors.New("theme selector not shown"))
			return
		}
		p.whenProfile(func() { e.whenLoaded(func() { done(nil) }) })
	})
}

// advancedOpen opens Settings → Advanced.
func advancedOpen(h *Host) (*settingsPage, *customCSSEditor, error) {
	p := openSettings(h)
	if !p.Select(advancedScreenID) {
		return nil, nil, fmt.Errorf("settings screen %q not registered", advancedScreenID)
	}
	e := customCSSStateOf(h).editor
	if e == nil {
		return nil, nil, errors.New("custom CSS editor not shown")
	}
	return p, e, nil
}

// newSettingsAdvanced builds the screen.
func newSettingsAdvanced(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-advanced")
	col.SetSpacing(32)
	sc.build(col, settingsAdvancedRows(sc.Host))
	return col
}

func settingsAdvancedRows(host *Host) []settingsRow {
	rows := []settingsRow{
		{ID: "colors", Title: i18n.T(themeSelHeading), New: newThemeSelector},
		{ID: "custom-css", Title: i18n.T(customCSSTitle), New: func(sc *settingsCtx) gtk.Widgetter { return newCustomCSSEditor(sc).Widget() }},
		advancedSectionRow("reload", i18n.T(advancedReloadTitle), i18n.T(advancedReloadDesc), i18n.T(advancedReloadButton), "advanced-reload", advancedReload),
	}
	if rc, ok := host.Backend().(model.Reconnector); ok {
		rows = append(rows, advancedSectionRow("session", i18n.T(advancedSessionTitle), i18n.T(advancedSessionDesc), i18n.T(advancedReinitButton), "advanced-reconnect", func(h *Host, btn *gtk.Button) {
			advancedAskReconnect(h, func(yes bool) {
				if yes {
					advancedReconnect(h, rc, btn)
				}
			})
		}))
	}
	return rows
}

// advancedSectionRow is a titled section with a description and one button
// (React Section; texts translated); click gets the button.
func advancedSectionRow(id, title, desc, button, class string, click func(h *Host, btn *gtk.Button)) settingsRow {
	return settingsRow{ID: id, Title: title, Desc: desc, New: func(sc *settingsCtx) gtk.Widgetter {
		return advancedSection(title, desc, button, class, func(btn *gtk.Button) { click(sc.Host, btn) })
	}}
}

func advancedSection(title, desc, button, class string, click func(btn *gtk.Button)) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.AddCSSClass("advanced-section")
	h := gtk.NewLabel(title)
	h.AddCSSClass("settings-heading")
	h.SetXAlign(0)
	box.Append(h)
	d := newSettingsParagraph(desc)
	d.AddCSSClass("settings-row-desc")
	box.Append(d)
	b := gtk.NewButtonWithLabel(button)
	b.AddCSSClass(class)
	b.SetHAlign(gtk.AlignStart)
	b.ConnectClicked(func() { safeCall("advanced "+class, func() { click(b) }) })
	box.Append(b)
	return box
}

// errCustomCSSNoService: the backend cannot load or save custom.css.
var errCustomCSSNoService = errors.New("no settings service")

// advancedReload reads custom.css again and applies it (React
// handleReloadCustom). btn is inert meanwhile.
func advancedReload(h *Host, btn *gtk.Button) {
	btn.SetSensitive(false)
	customCSSLoad(h, func(css string, err error) {
		btn.SetSensitive(true)
		st := customCSSStateOf(h)
		if err != nil {
			log.Printf("custom css: reload: %v", err)
			h.Toast(i18n.T(customCSSToastLoadErr))
			return
		}
		st.saved = css
		if e := st.editor; e != nil {
			e.debounce.Stop()
		}
		aerr := customCSSApply(h, css)
		if aerr == nil {
			st.committed, st.err, st.safe = css, nil, false
			h.Toast(i18n.T(advancedReloaded))
		} else {
			st.err = aerr
			h.Toast(i18n.Tf("Custom CSS has errors and wasn't applied: %s", customCSSErrorText(aerr)))
		}
		if e := st.editor; e != nil {
			e.Reloaded(css, aerr)
		}
	})
}

// advancedAskReconnect confirms the re-initialization (tests replace it).
var advancedAskReconnect = func(h *Host, done func(yes bool)) {
	w := h.Window()
	if w == nil {
		done(false)
		return
	}
	d := newAlertDialog(i18n.T(advancedConfirmTitle))
	d.SetDetail(i18n.T(advancedConfirmText))
	d.SetButtons([]string{i18n.T(advancedConfirmNo), i18n.T(advancedConfirmYes)})
	d.SetCancelButton(0)
	d.SetDefaultButton(0) // Enter does not reconnect by accident
	d.SetModal(true)
	ctx := context.Background()
	if c := h.Context(); c != nil && c.Ctx != nil {
		ctx = c.Ctx
	}
	d.Choose(ctx, w, func(res gio.AsyncResulter) {
		i, err := d.ChooseFinish(res)
		done(err == nil && i == advancedConfirmYesIx)
	})
}

// advancedReconnect re-initializes the connection off the main thread
// (React handleReinitialize); btn is inert until it returns.
func advancedReconnect(h *Host, rc model.Reconnector, btn *gtk.Button) {
	btn.SetSensitive(false)
	h.Toast(i18n.T(advancedReconnecting))
	customCSSGo(h, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, rc.Reconnect(ctx)
	}, func(_ struct{}, err error) {
		btn.SetSensitive(true)
		if err != nil {
			log.Printf("reconnect: %v", err)
			h.Toast(i18n.T(advancedReconnectErr))
		}
	})
}

// customCSSLookupEnv reads the environment (tests replace it).
var customCSSLookupEnv = os.LookupEnv

// customCSSStartup installs the saved theme colours (and follows them),
// then loads and applies custom.css unless safe mode is on.
func customCSSStartup(h *Host) {
	st := customCSSStateOf(h)
	customCSSForget(h)
	themeSelApplySaved(h, h.Prefs().ThemeColors)
	h.OnPrefsChanged(func(s model.Settings) { themeSelApplySaved(h, s.ThemeColors) })
	if customCSSSafe(customCSSLookupEnv) {
		st.safe = true
		log.Printf("custom css: %s set, not applied", envSafeCSS)
		customCSSToastOnMain(h, i18n.T(customCSSToastSafe))
		return
	}
	customCSSLoad(h, func(css string, err error) {
		if err != nil {
			if !errors.Is(err, errCustomCSSNoService) {
				log.Printf("custom css: load: %v", err)
				customCSSToastOnMain(h, i18n.T(customCSSToastLoadErr))
			}
			return
		}
		st.saved = css
		if aerr := customCSSApply(h, css); aerr != nil {
			st.err = aerr
			log.Printf("custom css: not applied: %v", aerr)
			customCSSToastOnMain(h, i18n.T(customCSSToastStartErr))
			return
		}
		st.committed, st.err = css, nil
	})
}

// customCSSToastOnMain shows a startup toast once the chats page is up:
// toasts are dropped while the login page shows (chatToast), and the
// stylesheet is often read before the login completes.
func customCSSToastOnMain(h *Host, text string) {
	if h == nil || h.u == nil || h.u.pages == nil || h.u.pages.VisibleChildName() == PageMain {
		h.Toast(text)
		return
	}
	pages := h.u.pages
	var id coreglib.SignalHandle
	id = pages.NotifyProperty("visible-child-name", func() {
		if pages.VisibleChildName() != PageMain {
			return
		}
		pages.HandlerDisconnect(id)
		h.Toast(text)
	})
}
