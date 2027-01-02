package gtkui

// Registrations of the settings page: the built-in screens, the ⋮ menu
// item, the shortcuts (Alt+S / Ctrl+, and the zoom keys), the startup
// hook that loads the saved settings and applies the font scale, the
// EventSettingsChanged handler and the screenshot actions.

import (
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func init() {
	settingsRegisterScreens()
	settingsRegisterExtensions()
}

// settingsBuiltinScreens are the screens T6 provides (Advanced is T7's).
var settingsBuiltinScreens = []settingsScreenSpec{
	{ID: "general", Label: "General", Description: "Startup and close", Icon: iconSettingsGear, Order: 10, New: newSettingsGeneral, Rows: settingsGeneralRows},
	{ID: "account", Label: "Account", Description: "Security notifications, account info", Icon: iconSettingsAccount, Order: 20, New: newSettingsAccount, Rows: settingsAccountRows},
	{ID: "privacy", Label: "Privacy", Description: "Read receipts, unknown accounts, link previews", Icon: iconSettingsLock, Order: 30, New: newSettingsPrivacy, Rows: settingsPrivacyRows},
	{ID: "chats", Label: "Chats", Description: "Theme, chat settings", Icon: iconSettingsChat, Order: 40, New: newSettingsChats, Rows: settingsChatsRows},
	{ID: "notifications", Label: "Notifications", Description: "Messages, groups, sounds", Icon: iconSettingsBell, Order: 50, New: newSettingsNotifications, Rows: settingsNotificationsRows},
	{ID: "shortcuts", Label: "Keyboard shortcuts", Description: "Quick actions", Icon: iconSettingsKeyboard, Order: 60, New: newSettingsShortcuts},
	{ID: "help", Label: "Help and feedback", Description: "Help centre, contact us, privacy policy", Icon: iconSettingsHelp, Order: 70, New: newSettingsHelp, Rows: settingsHelpRows},
	{ID: "logout", Label: "Log out", Icon: iconSettingsLogout, Order: 90, Danger: true, New: newSettingsLogout},
}

// settingsRegisterScreens registers the built-in screens.
func settingsRegisterScreens() {
	for _, s := range settingsBuiltinScreens {
		registerSettingsScreen(s)
	}
}

// IDs of the registrations (plan Appendix A).
const (
	settingsMenuID       = "settings"
	settingsStartupID    = "settings-prefs"
	settingsShortcutOpen = "open-settings"
	settingsZoomIn       = "zoom-in"
	settingsZoomOut      = "zoom-out"
	settingsZoomReset    = "zoom-reset"
	settingsMenuOrder    = 90
	settingsMaxZoomSteps = 8
)

// settingsRegisterExtensions registers the menu item, shortcuts, startup
// hook, event handler and screenshot actions.
func settingsRegisterExtensions() {
	registerSidebarMenuItem(SidebarMenuItem{ID: settingsMenuID, Label: "Settings", Order: settingsMenuOrder,
		Activate: func(h *Host) { openSettings(h) }})
	registerShortcut(Shortcut{ID: settingsShortcutOpen, Trigger: "<Alt>s|<Control>comma", Activate: settingsOpenShortcut})
	registerShortcut(Shortcut{ID: settingsZoomIn, Trigger: "<Control>plus|<Control>equal|<Control>KP_Add",
		Activate: func(h *Host) bool { return settingsZoom(h, 1) }})
	registerShortcut(Shortcut{ID: settingsZoomOut, Trigger: "<Control>minus|<Control>KP_Subtract",
		Activate: func(h *Host) bool { return settingsZoom(h, -1) }})
	registerShortcut(Shortcut{ID: settingsZoomReset, Trigger: "<Control>0|<Control>KP_0",
		Activate: func(h *Host) bool { return settingsZoom(h, 0) }})
	registerStartup(settingsStartupID, settingsStartup)
	registerEventHandler(model.EventSettingsChanged, settingsStartupID, func(h *Host, ev model.Event) {
		if ev.Settings != nil {
			settingsPrefsOf(h).external(*ev.Settings)
		}
	})

	registerScreenshotAction("profile", func(h *Host, done func(error)) {
		p := openSettings(h)
		p.editProfile()
		p.whenProfile(func() { done(nil) })
	})
	registerScreenshotAction("settings", func(h *Host, done func(error)) {
		p := openSettings(h)
		p.whenProfile(func() { done(nil) })
	})
	for _, s := range settingsBuiltinScreens {
		id := s.ID
		registerScreenshotAction("settings-"+id, func(h *Host, done func(error)) {
			p := openSettings(h)
			if !p.Select(id) {
				done(fmt.Errorf("settings screen %q not registered", id))
				return
			}
			p.whenProfile(func() { done(nil) })
		})
	}
	registerScreenshotAction("settings-security", func(h *Host, done func(error)) {
		p := openSettings(h)
		p.Select("account")
		p.push(settingsSecurityTitle(), newSettingsSecurity(p.ctx()))
		p.whenProfile(func() { done(nil) })
	})
	registerScreenshotAction("settings-search", func(h *Host, done func(error)) {
		p := openSettings(h)
		p.search.SetText("notification")
		p.open("notifications:call-notifications")
		if p.hit == nil {
			done(errors.New("no settings row revealed"))
			return
		}
		p.whenProfile(func() { done(nil) })
	})
	registerScreenshotAction("settings-zoom-130", func(h *Host, done func(error)) {
		for i := 0; i < settingsMaxZoomSteps && h.Prefs().FontScale < 130; i++ {
			settingsZoom(h, 1)
		}
		if got := h.Prefs().FontScale; got != 130 {
			done(fmt.Errorf("font scale %d after zooming in", got))
			return
		}
		done(nil)
	})
}

// settingsOpenShortcut opens the settings page from the chats page (Alt+S,
// Ctrl+,); it is not handled on the login page or when already open.
func settingsOpenShortcut(h *Host) bool {
	if h == nil || openSettingsPage(h) != nil {
		return false
	}
	if h.u != nil && (h.u.pages == nil || h.u.pages.VisibleChildName() != PageMain) {
		return false
	}
	openSettings(h)
	return true
}

// settingsZoom steps the font scale (dir +1/-1; 0 resets) and saves it.
func settingsZoom(h *Host, dir int) bool {
	if h == nil {
		return false
	}
	settingsPrefsOf(h).Update(func(s model.Settings) model.Settings {
		s.FontScale = view.NextFontScale(s.FontScale, dir)
		return s
	}, nil)
	return true
}

// settingsStartup applies the font scale now and on every change, then
// loads the saved settings off the main thread.
func settingsStartup(h *Host) {
	p := settingsPrefsOf(h)
	last := h.Prefs().FontScale
	applyFontScale(h, last)
	// The monitor's real DPI is only known once the window exists: look
	// again when it is mapped and when the scale factor changes (another
	// monitor), and reapply if the platform scale makes the UI scale another
	// one. Where the toolkit applies the display scale itself (Linux, macOS)
	// it never does: the installed layer, the chat-list split and the
	// Go-sized widgets are then left alone.
	if w := h.Window(); w != nil {
		follow := func() {
			if combineUIScale(last, systemUIScalePercent(h)) != uiScalePercent {
				applyFontScale(h, last)
			}
		}
		w.ConnectMap(follow)
		onScaleFactor(w, follow)
	}
	h.OnPrefsChanged(func(s model.Settings) {
		if s.FontScale != last {
			last = s.FontScale
			applyFontScale(h, last)
		}
	})
	settingsHookThemeToggle(h)
	p.settingsLoad()
}

// settingsHookThemeToggle routes Ctrl+Shift+D through the preferences, so
// the theme is saved and the Theme dropdown follows. When --theme forced
// light or dark, the saved theme does not apply: the keys change the forced
// one.
func settingsHookThemeToggle(h *Host) {
	if h == nil || h.u == nil || h.u.theme == nil {
		return
	}
	h.u.theme.onToggled = func(mode string) {
		if o := h.u.opts.Theme; o == "light" || o == "dark" {
			h.u.opts.Theme = mode
			return
		}
		settingsPrefsOf(h).Update(func(s model.Settings) model.Settings {
			s.Theme = mode
			return s
		}, nil)
	}
}
