package gtkui

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/desktop"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
	"github.com/lugvitc/whats4linux/internal/updater"
	"github.com/lugvitc/whats4linux/internal/view"
	"github.com/lugvitc/whats4linux/shared/socket"
)

// The separate AppIndicator process and XDG login entry are Linux integrations.
const linuxDesktop = runtime.GOOS == "linux"

// nativeTray is a tray icon drawn by the app itself. Main thread only.
type nativeTray struct {
	setIcon func(style string) // one of trayicon.Styles
	stop    func()
}

// Windows registers its native desktop integrations at startup.
var startNativeTray func(*ui) *nativeTray
var setNativeTitleBarTheme func(*gtk.ApplicationWindow, bool)

// AppID is the GApplication identifier (single instance per session).
const AppID = desktop.AppID

// appName is the product name used by the window, sidebar and notifications.
const appName = "Whats4Linux"

// Page names of the top-level stack and the content stack.
const (
	PageLogin = "login"
	PageMain  = "main"

	contentEmpty = "empty"
	contentChat  = "chat"
)

// Sidebar widths include the navigation rail.
const (
	sidebarWidth    = 400
	sidebarMinWidth = 300
	contentMinWidth = 400
)

// Options configures Run.
type Options struct {
	StartInTray   bool   // Linux login launch; show the window if the tray fails
	Version       string // version stamped into the binary at build time
	Theme         string // "system" | "light" | "dark"
	CSSDevDir     string // "" = embedded CSS; else load dir/*.css and live-reload
	Screenshot    string // "" = interactive; else write PNG and exit
	Width, Height int    // default 1280x800
	SelectChat    string // open this chat ID after chats load
	Page          string // "" (auto) | "login" | "main"
	// Unique makes the app single-instance: a second launch presents the
	// running window and exits. Screenshot runs are never unique.
	Unique bool
	// TransientEnv names variables the launcher set only to configure GTK
	// in this process (cmd's default GSK_RENDERER). They are unset once the
	// first window is realized, so apps launched from ours do not inherit
	// them.
	TransientEnv []string
	// AutoRenderer picks GSK_RENDERER from the screens before the first
	// window (renderer.go): Cairo on scale-1 screens of normal size, GL
	// otherwise. cmd sets it when the user did not set GSK_RENDERER.
	AutoRenderer bool
	// InitEnv names variables the launcher set only for GTK's
	// initialization (GDK_DISABLE, glinit.go). They are unset as soon as
	// GTK has initialized (application startup), before anything is
	// launched.
	InitEnv []string
	// GLDisabled: the launcher turned GL (and Vulkan) off for this run
	// (GDK_DISABLE, WillUseCairo), so the automatic pick stays on Cairo.
	GLDisabled bool
	// RendererHint is the file remembering the automatic renderer pick for
	// the next start's guess (WillUseCairo; "" = none: fake and test runs).
	RendererHint string
	// Show names a registered screenshot action (registerScreenshotAction)
	// run before the screenshot is taken ("" = none; needs Screenshot).
	Show string

	// Updates looks for newer versions (nil: a build that is never told to
	// update, such as a local one, and tests).
	Updates *updater.Manager
	// AutoUpdateCheck lets Updates check once a day, if the user's setting
	// allows it. Without it only the button in the settings checks.
	AutoUpdateCheck bool

	// prefs are the saved settings loaded by RunOpen (nil = defaults).
	prefs *model.Settings
}

// settingsLoadTimeout bounds loading the saved settings at startup.
const settingsLoadTimeout = 3 * time.Second

// loadSavedSettings reads the saved settings when the backend has a
// settings service (nil otherwise or on error) and switches the UI
// language to the saved one before any widget is built (a language change
// applies at the next start). The returned Language is a registered tag or
// model.LanguageSystem.
func loadSavedSettings(b model.Backend) *model.Settings {
	ss, ok := b.(model.SettingsService)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsLoadTimeout)
	defer cancel()
	s, err := ss.LoadSettings(ctx)
	if err != nil {
		log.Printf("gtkui: load settings: %v", err)
		return nil
	}
	var tag string
	if s.Language == model.LanguageSystem {
		tag = i18n.Match(glib.GetLanguageNames())
	} else {
		// A code or a display name (the old app saved "English"); a language
		// without a catalog keeps the default with one warning.
		tag, ok = i18n.Resolve(s.Language)
		if !ok {
			log.Printf("gtkui: language %.40q is not available, using %s", s.Language, tag)
		}
		s.Language = tag
	}
	if err := s.Validate(); err != nil {
		log.Printf("gtkui: saved settings: %v", err)
		return nil
	}
	if tag != i18n.Current() {
		_ = i18n.SetLanguage(tag) // cannot fail: the tag is registered
	}
	return &s
}

// ValidShowFor reports why show is not accepted with screenshot ("" or
// nil = fine): it must name a registered screenshot action and needs a
// screenshot path.
func ValidShowFor(show, screenshot string) error {
	if show == "" {
		return nil
	}
	if screenshot == "" {
		return fmt.Errorf("--show %q needs --screenshot", show)
	}
	if !ValidShow(show) {
		names := ScreenshotActions()
		if len(names) == 0 {
			return fmt.Errorf("unknown --show %q (no screenshot actions are registered)", show)
		}
		return fmt.Errorf("unknown --show %q (registered: %s)", show, strings.Join(names, ", "))
	}
	return nil
}

// ValidPage reports whether s is an accepted Options.Page value.
func ValidPage(s string) bool {
	return s == "" || s == PageLogin || s == PageMain
}

func (o Options) withDefaults() Options {
	if o.Theme == "" {
		o.Theme = "system"
	}
	if o.Width <= 0 {
		o.Width = 1280
	}
	if o.Height <= 0 {
		o.Height = 800
	}
	return o
}

// pageAfterStatus picks the top-level page after a login status change.
// A forced page (Options.Page) never changes.
func pageAfterStatus(forced, current string, s model.LoginStatus) string {
	if forced != "" {
		return forced
	}
	switch s {
	case model.LoginLoggedIn:
		return PageMain
	case model.LoginLoggedOut, model.LoginQR, model.LoginError:
		// LoginError on the main page means the session could not be
		// reopened (Logout reset failure): the login page offers a retry.
		return PageLogin
	}
	return current
}

// eventChatID is the chat an event refers to ("" if none).
func eventChatID(ev model.Event) string {
	if ev.Message != nil {
		return ev.Message.ChatID
	}
	return ev.ChatID
}

// Run shows the UI for b until the window closes (or, in screenshot mode, the
// PNG is written) and returns the process exit code.
func Run(b model.Backend, opts Options) int {
	if b == nil {
		log.Printf("gtkui: nil backend")
		return 2
	}
	return RunOpen(func() (model.Backend, error) { return b, nil }, opts)
}

// RunOpen is Run with the backend opened by open, which is called only in
// the primary instance: with Options.Unique, a second launch hands over to
// the running window without opening anything (open's caller-owned data,
// such as databases, stays untouched). open runs before the main loop
// starts, so its I/O does not stall a visible window.
func RunOpen(open func() (model.Backend, error), opts Options) int {
	opts = opts.withDefaults()
	if !ValidTheme(opts.Theme) {
		log.Printf("gtkui: invalid theme %q", opts.Theme)
		return 2
	}
	if !ValidPage(opts.Page) {
		log.Printf("gtkui: invalid page %q", opts.Page)
		return 2
	}
	if open == nil {
		log.Printf("gtkui: nil backend")
		return 2
	}
	if err := ValidShowFor(opts.Show, opts.Screenshot); err != nil {
		log.Printf("gtkui: %v", err)
		return 2
	}

	if setupNotificationBackend() {
		opts.TransientEnv = append(opts.TransientEnv, envNotifyBackend)
	}
	app := gtk.NewApplication(AppID, appFlags(opts))
	scrubInitEnvOnStartup(app, opts.InitEnv) // before Register, which starts it up
	args := []string{os.Args[0]}
	if appFlags(opts) != gio.ApplicationNonUnique {
		if err := app.Register(context.Background()); err != nil {
			log.Printf("gtkui: register application: %v", err)
			return 1
		}
		if app.IsRemote() {
			if linuxDesktop && opts.StartInTray {
				return 0
			}
			// Another instance owns the window: Run forwards "activate"
			// (which presents it there) and returns.
			log.Printf("gtkui: already running; presenting the existing window")
			return app.Run(args)
		}
	}
	b, err := open()
	if err != nil {
		log.Printf("gtkui: %v", err)
		return 1
	}
	if b == nil {
		log.Printf("gtkui: nil backend")
		return 2
	}
	opts.prefs = loadSavedSettings(b)

	exit := 0
	var u *ui
	app.ConnectActivate(func() {
		if u != nil { // re-activation (second launch): raise the window
			u.window.Present()
			return
		}
		var err error
		u, err = newUI(app, b, opts, &exit)
		if err != nil {
			log.Printf("gtkui: %v", err)
			exit = 1
			app.Quit()
		}
	})
	app.ConnectShutdown(func() {
		if u != nil {
			u.shutdown()
		}
	})
	if status := app.Run(args); status != 0 {
		return status
	}
	return exit
}

// appFlags: unique unless asked otherwise or taking a screenshot.
func appFlags(opts Options) gio.ApplicationFlags {
	if opts.Unique && opts.Screenshot == "" {
		return gio.ApplicationDefaultFlags
	}
	return gio.ApplicationNonUnique
}

// ui is the application window and its routing state. Main-thread only.
type ui struct {
	app    *gtk.Application
	b      model.Backend
	opts   Options
	exit   *int
	ctx    context.Context
	cancel context.CancelFunc
	poster *poster
	c      *Context
	theme  *theme
	css    *cssManager

	window   *gtk.ApplicationWindow
	pages    *gtk.Stack
	content  *gtk.Stack
	sidebar  *Sidebar
	chatView *ChatView
	login    *LoginView
	banner   *ConnBanner
	surface  *gtk.Overlay // window child: pages, full pages, toast

	chatRelayout func() // re-applies the chat-list split (UI scale changes)

	// Extension surfaces (sidepanel.go, pages.go).
	panel       *sidePanelHost
	fullPages   *pageHost
	contentPage *contentHost
	closeToTray bool   // Settings.MinimizeToTray: closing hides to the tray
	trayIcon    string // Settings.TrayIcon
	trayRunning bool   // a tray is available to restore the window
	nativeTray  *nativeTray

	// Screenshot action (Options.Show): started once the UI is ready.
	showStarted, showDone bool
	showErr               error

	logoutAction *gio.SimpleAction
	loggingOut   logoutGuard
	askLogout    func(done func(ok bool)) // logout confirmation (nil = dialog; tests replace it)

	toastLabel *gtk.Label
	toastBox   *gtk.Revealer
	toastRise  func() // replays the toast's rise (css/base.css)
	toastTimer coreglib.SourceHandle
	toastBtn   *actionToast      // toast_action.go; nil until the first
	focus      latest            // SetWindowFocused calls
	visible    latest            // SetWindowVisible calls
	trayLook   latest            // SetTrayIcon calls
	notified   map[string]string // chat ID -> message ID of the notification shown
	logouts    int               // EventLoggedOut count: notifications prepared before one are dropped

	toasts       notify.Toaster // native notifications (Windows); nil: GNotification
	toastSession string         // names this run and account in a toast

	loadSeq     int  // ListChats generation; stale results are dropped
	chatsLoaded bool // first ListChats finished (ok or error)
	gotQR       bool
	selected    bool // Options.SelectChat already applied
}

func newUI(app *gtk.Application, b model.Backend, opts Options, exit *int) (*ui, error) {
	ctx, cancel := context.WithCancel(context.Background())
	freezeExtensions() // registrations must come from init() or before Run
	tuneHeap()
	u := &ui{app: app, b: b, opts: opts, exit: exit, ctx: ctx, cancel: cancel, poster: newMainLoopPoster(), toasts: newToaster()}
	u.c = &Context{
		Ctx:     ctx,
		Backend: b,
		Now:     time.Now,
		Dark:    func() bool { return u.theme != nil && u.theme.isDark() },
		Post:    u.poster.post,
		Toast:   func(text string) { u.chatToast(text) },
	}
	u.c.host().u = u
	prefs := model.DefaultSettings()
	if opts.prefs != nil {
		prefs = *opts.prefs
	}
	u.c.prefsState().cur = prefs
	u.closeToTray, u.trayIcon = prefs.MinimizeToTray, prefs.TrayIcon

	assets, err := prepareAssets()
	if err != nil {
		cancel()
		return nil, err
	}

	u.opts.applyAutoRenderer(displayMonitors, os.Setenv) // before the first window is realized
	if display := gdk.DisplayGetDefault(); display != nil {
		u.opts.configureRedraw(display.Type().Name(), os.LookupEnv, os.Setenv)
	}
	installPointerCursors() // hand cursor on clickable widgets (cursor.go)
	u.window = gtk.NewApplicationWindow(app)
	noTooltipUnderOpeningPopovers() // popover_tooltip.go
	u.window.SetTitle(appName)
	if linuxDesktop {
		u.window.SetIconName(AppID)
	}
	u.window.AddCSSClass("main-window")
	if opts.Screenshot == "" { // screenshots are exactly Width×Height
		u.window.SetDefaultSize(fitToMonitors(opts.Width, opts.Height, displayMonitors()))
	} else {
		u.window.SetDefaultSize(opts.Width, opts.Height)
	}
	if runtime.GOOS == "windows" {
		keepMaximizedSize(&u.window.Window)
	}

	u.css = newCSSManager(gdk.DisplayGetDefault(), assets, opts.CSSDevDir)
	if err := u.css.start(); err != nil {
		cancel()
		return nil, fmt.Errorf("css: %w", err)
	}
	u.theme = newTheme(effectiveTheme(opts.Theme, prefs.Theme), u.window, u.poster.post)
	syncTitleBar := func() {
		if setNativeTitleBarTheme != nil && u.window.Realized() && u.window.Decorated() {
			setNativeTitleBarTheme(u.window, u.theme.isDark())
		}
	}
	if setNativeTitleBarTheme != nil {
		// The native window handle first exists at realize, before the first paint.
		u.window.ConnectRealize(syncTitleBar)
	}

	u.build()
	u.theme.onChange = func() {
		syncTitleBar()
		u.showTrayIcon()
		u.chatView.restyle() // link colors follow the theme
	}
	u.installShortcuts()
	u.installActions(app)
	u.installNotificationActions(app)
	u.trackFocus()
	u.trackVisible()
	u.window.ConnectCloseRequest(u.closeRequested)

	if opts.Screenshot != "" {
		// A fixed-size, undecorated window: tiling compositors float it and
		// the capture is exactly Width×Height.
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(opts.Width, opts.Height)
		u.startScreenshot()
	}

	u.startEvents()
	startHidden := false
	if opts.Screenshot == "" {
		if linuxDesktop {
			startHidden = u.startTray() && opts.StartInTray
		} else if startNativeTray != nil {
			u.nativeTray = startNativeTray(u)
		}
		u.showTrayIcon()
	}
	runStartup(extensions, u.c.host())
	if !startHidden {
		u.window.Present()
	}
	u.scrubEnv()
	return u, nil
}

// closeRequested hides the window to the tray instead of quitting when
// Settings.MinimizeToTray is on and the tray runs (closing quits by
// default, ruling R6).
func (u *ui) closeRequested() bool {
	if u.closeToTray && u.trayRunning {
		u.window.SetVisible(false)
		return true
	}
	return false
}

// applyPrefs applies the window-level effects of s (Host.ApplyPrefs):
// the theme (unless --theme forced light/dark), close-to-tray and the tray
// icon. Enter to send is read by the composer; the language applies at the
// next start.
func (u *ui) applyPrefs(s model.Settings) {
	u.closeToTray, u.trayIcon = s.MinimizeToTray, s.TrayIcon
	if u.theme != nil {
		u.theme.setMode(effectiveTheme(u.opts.Theme, s.Theme))
		u.showTrayIcon()
	}
}

// showTrayIcon gives the tray, whoever draws it, the icon for the setting and
// the light or dark mode now shown. Main thread.
func (u *ui) showTrayIcon() {
	style := model.TrayIconStyle(u.trayIcon, u.theme.isDark())
	if u.nativeTray != nil {
		u.nativeTray.setIcon(style)
	}
	if h, ok := u.b.(windowHost); ok {
		u.trayLook.run(func() { h.SetTrayIcon(style) })
	}
}

// windowHost is the optional backend side of the system tray
// (*backend.Backend implements it).
type windowHost interface {
	SetWindowHandler(func(model.WindowCommand))
	StartTray(env []string) error // env: the helper's environment (nil = ours)
	SetWindowVisible(visible bool)
	SetTrayIcon(style string) // one of trayicon.Styles
}

// trayMenu is the text of the tray menu, on every system.
func trayMenu() socket.MenuTexts {
	return socket.MenuTexts{Open: i18n.T("Open"), Hide: i18n.T("Hide"), Notifications: i18n.T("Notifications"), Quit: i18n.T("Quit")}
}

// startTray routes the tray's show/hide/quit to the window and starts the
// tray helper off the main thread. The helper gets an explicit environment:
// the texts of its menu, and none of the variables set only for this
// process's GTK (TransientEnv, InitEnv), which it would otherwise inherit
// whenever it starts before scrubEnv/scrubInitEnv unset them.
// It reports whether startup was scheduled. If the helper fails, a
// background launch must present the window on the main thread.
func (u *ui) startTray() bool {
	h, ok := u.b.(windowHost)
	if !ok {
		return false
	}
	h.SetWindowHandler(func(cmd model.WindowCommand) {
		u.poster.post(func() { u.windowCommand(cmd) })
	})
	env := helperEnv(os.Environ(), append(slices.Clone(u.opts.TransientEnv), u.opts.InitEnv...))
	env = append(env, trayMenu().Env())
	go func() {
		err := h.StartTray(env)
		if err != nil {
			if u.ctx.Err() == nil {
				log.Printf("tray: %v", err)
				if u.opts.StartInTray {
					u.poster.post(func() {
						if u.ctx.Err() == nil {
							u.window.Present()
						}
					})
				}
			}
			return
		}
		// Close-to-tray only hides the window once a tray can bring it back.
		u.poster.post(func() { u.trayRunning = true })
	}()
	return true
}

// helperEnv is env without the variables named in keys (a new, non-nil
// slice; env is not modified).
func helperEnv(env, keys []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k != "" && slices.Contains(keys, k) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// windowCommand applies a tray command. Main thread.
func (u *ui) windowCommand(cmd model.WindowCommand) {
	switch cmd {
	case model.WindowShow:
		u.window.SetVisible(true)
		if runtime.GOOS == "windows" {
			u.window.Unminimize()
		}
		u.window.Present()
	case model.WindowHide:
		// The hidden window stays registered, so the application keeps
		// running (in the tray) until Quit.
		u.window.SetVisible(false)
	case model.WindowQuit:
		u.app.Quit()
	}
}

// focusReporter is the optional backend hook for notification gating.
type focusReporter interface{ SetWindowFocused(bool) }

// trackFocus reports window focus changes to the backend, off the main
// thread (newest wins).
func (u *ui) trackFocus() {
	f, ok := u.b.(focusReporter)
	if !ok {
		return
	}
	u.window.NotifyProperty("is-active", func() {
		active := u.window.IsActive()
		u.focus.run(func() { f.SetWindowFocused(active) })
		u.focusChanged(active)
	})
}

// trackVisible reports to the tray whether the window is shown, off the main
// thread (newest wins): its menu offers Open or Hide.
func (u *ui) trackVisible() {
	h, ok := u.b.(windowHost)
	if !ok {
		return
	}
	u.window.NotifyProperty("visible", func() {
		visible := u.window.Visible()
		u.visible.run(func() { h.SetWindowVisible(visible) })
	})
}

// toast shows text in a small overlay at the bottom of the window for a few
// seconds (a newer toast replaces it). Main thread.
func (u *ui) toast(text string) {
	if u.toastLabel == nil {
		return
	}
	u.toastBtn.hide()
	u.toastLabel.SetText(text)
	u.toastRise()
	u.toastBox.SetRevealChild(true)
	if u.toastTimer != 0 {
		coreglib.SourceRemove(u.toastTimer)
	}
	u.toastTimer = coreglib.TimeoutSecondsAdd(toastSeconds, func() {
		u.toastTimer = 0
		u.toastBox.SetRevealChild(false)
	})
}

// toastSeconds is how long a toast stays up.
const toastSeconds = 4

func (u *ui) build() {
	u.login = NewLoginView(u.c)
	u.login.OnRetry = u.startLogin
	u.banner = NewConnBanner()
	u.sidebar = NewSidebar(u.c)
	u.chatView = NewChatView(u.c)
	u.sidebar.OnSelect = func(chat model.Chat) {
		chat.Unread = u.sidebar.selectedUnread // the chat view acknowledges these
		u.withdrawNotification(chat.ID)
		callsSeen(u.c.host(), chat.ID)
		if chat.ID != u.chatView.ChatID() {
			u.panel.closeNow() // panels belong to the chat they were opened for
		}
		u.contentPage.close("")
		u.chatView.Open(chat)
		u.content.SetVisibleChildName(contentChat)
	}
	u.sidebar.OnRename = u.chatView.Rename

	u.content = gtk.NewStack()
	u.content.AddCSSClass("content-pane")
	u.content.SetSizeRequest(contentMinWidth, -1)
	u.content.AddNamed(vScrollable(newWelcome()), contentEmpty)
	u.content.AddNamed(u.chatView.Root, contentChat)
	u.content.SetVisibleChildName(contentEmpty)
	u.content.SetHExpand(true)
	u.contentPage = &contentHost{stack: u.content, fallback: func() string {
		if u.chatView.ChatID() != "" {
			return contentChat
		}
		return contentEmpty
	}}

	// The side panel sits right of the chat view inside the content pane,
	// or over its right edge when both do not fit (sidepanel_layout.go).
	u.panel = newSidePanelHost()
	u.panel.refocus = u.chatView.focusAfterPanel
	contentArea := newSidePanelArea(u.content, u.panel)

	gtk.BaseWidget(u.sidebar.Root).SetSizeRequest(sidebarMinWidth, -1)
	paned := gtk.NewPaned(gtk.OrientationHorizontal)
	paned.AddCSSClass("main-paned")
	paned.SetStartChild(u.sidebar.Root)
	paned.SetResizeStartChild(false)
	paned.SetShrinkStartChild(false)
	paned.SetEndChild(contentArea)
	paned.SetResizeEndChild(true)
	paned.SetShrinkEndChild(false)
	u.chatRelayout = sizeChatList(paned, u.opts.Width)

	// Sized by the shown page only: the login card must not set the main
	// page's minimum (a 552 px minimum height clipped the composer in a
	// 498 px tiled window).
	u.pages = gtk.NewStack()
	// Login and the main page are not siblings in a sequence: crossfade.
	u.pages.SetTransitionType(gtk.StackTransitionTypeCrossfade)
	u.pages.SetTransitionDuration(motionPage)
	u.pages.SetHhomogeneous(false)
	u.pages.SetVhomogeneous(false)
	u.pages.AddNamed(u.login.Root, PageLogin)
	paned.SetVExpand(true)
	mainPage := gtk.NewBox(gtk.OrientationVertical, 0)
	mainPage.Append(u.banner.Root)
	mainPage.Append(paned)
	u.pages.AddNamed(mainPage, PageMain)
	start := u.opts.Page
	if start == "" {
		start = PageLogin
	}
	u.pages.SetVisibleChildName(start)

	u.toastLabel = gtk.NewLabel("")
	u.toastLabel.AddCSSClass("toast")
	u.toastLabel.SetWrap(true)
	u.toastBox = gtk.NewRevealer()
	u.toastBox.SetTransitionType(gtk.RevealerTransitionTypeCrossfade)
	u.toastBox.SetTransitionDuration(motionBase)
	u.toastRise = entranceReplay(u.toastLabel)
	u.toastBox.SetHAlign(gtk.AlignCenter)
	u.toastBox.SetVAlign(gtk.AlignEnd)
	u.toastBox.SetCanTarget(false)
	u.toastBox.SetChild(u.toastLabel)
	u.fullPages = newPageHost()
	u.fullPages.refocus = u.chatView.focusAfterPanel
	ov := gtk.NewOverlay()
	ov.SetChild(u.pages)
	ov.AddOverlay(u.fullPages.layer)
	ov.AddOverlay(u.toastBox)
	u.surface = ov
	u.window.SetChild(ov)
}

// sizeChatList follows the allocated window width, including after tiling or
// maximizing. A manually moved divider keeps the chosen pixel width whenever
// the two panes fit. GTK still enforces both minimums in a narrow window.
// The returned func re-applies the split outside a resize (UI scale changes).
func sizeChatList(paned *gtk.Paned, initialWidth int) func() {
	paned.SetPosition(clampSidebarWidth(initialWidth))
	// width is the paned width of the last pass (0: none yet) and manual the
	// position the user dragged the divider to (0: none). settled is where
	// this code or GTK's allocation last left the divider.
	var width, manual, settled int
	pending := false
	paned.NotifyProperty("position", func() {
		// A resize can also move the divider when GTK clamps either pane.
		if !pending && width > 0 && width == paned.Width() {
			manual = paned.Position()
		}
	})
	apply := func() {
		width = paned.Width()
		span := width
		if span == 0 {
			span = initialWidth // not allocated yet: the width the window asks for
		}
		target := manual
		if target == 0 {
			target = clampSidebarWidth(span)
		}
		if limit, ok := paned.ObjectProperty("max-position").(int); ok {
			target = min(target, limit)
		}
		paned.SetPosition(target)
		settled = paned.Position()
	}
	// GtkPaned's maximum position changes during allocation. Apply the new
	// split on the following frame, outside GTK's layout pass.
	paned.NotifyProperty("max-position", func() {
		// The same allocation may have clamped the divider to keep a pane's
		// minimum (a tiling compositor made the window narrow). That move
		// is GTK's, never a drag: the split comes back with the room.
		settled = paned.Position()
		if pending {
			return
		}
		pending = true
		paned.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
			// A drag can land between the allocation and this pass: the
			// user's position wins over the split about to be restored.
			if pos := paned.Position(); pos != settled {
				manual = pos
			}
			apply()
			pending = false
			return false
		})
	})
	return func() {
		// Guard the position handler: this move is ours, not the user's. A
		// pass that is still to run stays pending.
		was := pending
		pending = true
		apply()
		pending = was
	}
}

// clampSidebarWidth is the chat-list width for a window width: a third of it,
// at least the sidebar's default. The default follows the UI scale; the split
// is not capped, so the sidebar keeps growing with the window.
func clampSidebarWidth(width int) int {
	return max(scaleSize(sidebarWidth, uiScalePercent), width/3)
}

// newWelcome copies ChatScreen.tsx WelcomeScreen.
func newWelcome() gtk.Widgetter {
	icon := gtk.NewDrawingArea()
	icon.AddCSSClass("welcome-icon")
	icon.SetContentWidth(120)
	icon.SetContentHeight(120)
	icon.SetHAlign(gtk.AlignCenter)
	icon.SetDrawFunc(drawChatBubbleIcon)

	title := gtk.NewLabel(appName)
	title.AddCSSClass("welcome-title")

	text := gtk.NewLabel(i18n.T("Select a chat or start a new conversation."))
	text.AddCSSClass("welcome-text")
	text.SetJustify(gtk.JustifyCenter)
	text.SetWrap(true)

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.SetVAlign(gtk.AlignCenter)
	inner.SetHAlign(gtk.AlignCenter)
	inner.SetVExpand(true)
	inner.Append(icon)
	inner.Append(title)
	inner.Append(text)

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("welcome")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.Append(inner)
	return outer
}

// drawChatBubbleIcon renders the EmptyStateIcon SVG path
// "M20 2H4c-1.1 0-2 .9-2 2v18l4-4h14c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2z"
// (24×24 viewBox) in the widget's CSS color.
func drawChatBubbleIcon(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	s := math.Min(float64(w), float64(h)) / 24
	fg := da.Color()
	cr.SetSourceRGBA(float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha()))
	cr.Scale(s, s)
	cr.MoveTo(20, 2)
	cr.LineTo(4, 2)
	cr.CurveTo(2.9, 2, 2, 2.9, 2, 4)
	cr.LineTo(2, 22)
	cr.LineTo(6, 18)
	cr.LineTo(20, 18)
	cr.CurveTo(21.1, 18, 22, 17.1, 22, 16)
	cr.LineTo(22, 4)
	cr.CurveTo(22, 2.9, 21.1, 2, 20, 2)
	cr.ClosePath()
	cr.Fill()
}

func (u *ui) installShortcuts() {
	// Capture Tab before GTK moves focus, including in a popover.
	keys := tabStopsFor(&u.window.Window).keys
	keys.SetPropagationLimit(gtk.LimitNone)
	keys.ConnectKeyPressed(u.handleTab)

	ctrl := gtk.NewShortcutController()
	ctrl.SetScope(gtk.ShortcutScopeManaged)
	// Escape closes the top full page, else the side panel (a widget with
	// focus inside them handles it first).
	ctrl.AddShortcut(gtk.NewShortcut(
		gtk.NewShortcutTriggerParseString("Escape"),
		gtk.NewCallbackAction(func(gtk.Widgetter, *glib.Variant) bool { return u.escape() }),
	))
	addExtensionShortcuts(ctrl, extensions, u.c.host())
	// Last of all: Escape leaves a chat opened from a community home back
	// to it (Host.RegisterChatBack, chatback.go).
	ctrl.AddShortcut(gtk.NewShortcut(
		gtk.NewShortcutTriggerParseString("Escape"),
		gtk.NewCallbackAction(func(gtk.Widgetter, *glib.Variant) bool { return u.c.host().runChatBack() }),
	))
	u.window.AddController(ctrl)
	u.takeThemeKeys(&u.window.Window)
}

// takeThemeKeys switches the theme with Ctrl+Shift+D in w. Every GTK window
// has these keys for its inspector and looks at them before a shortcut added
// to it, so they arrive as its enable-debugging signal (toggle = true). GTK
// opens the inspector whatever a handler returns, unless the signal is
// stopped. The inspector's other keys, Ctrl+Shift+I (false), stay with GTK.
func (u *ui) takeThemeKeys(w *gtk.Window) {
	w.ConnectEnableDebugging(func(toggle bool) bool {
		if toggle {
			w.StopEmission("enable-debugging")
			u.theme.toggle()
		}
		return toggle
	})
}

// Keep focus in place for Tab, Shift+Tab and Ctrl+Tab. The composer
// can still accept suggestions and the CSS editor can indent text.
func (u *ui) handleTab(keyval, _ uint, state gdk.ModifierType) bool {
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_KP_Tab, gdk.KEY_ISO_Left_Tab:
	default:
		return false
	}
	if state&(gdk.AltMask|gdk.SuperMask|gdk.MetaMask|gdk.HyperMask) != 0 {
		return false
	}
	if state&gdk.ControlMask != 0 {
		return true
	}
	if k := u.chatView.input; k.view.IsFocus() {
		k.key(keyval, state)
		return true
	}
	if f := u.window.Focus(); f != nil {
		if v, ok := gtk.BaseWidget(f).Cast().(*gtk.TextView); ok && v.Editable() && v.AcceptsTab() {
			return false
		}
	}
	return true
}

// escape dismisses a page, side panel or active message selection.
func (u *ui) escape() bool {
	if u.fullPages.close("") {
		return true
	}
	if u.panel.close("") {
		return true
	}
	if v := u.chatView; v != nil && v.selection != nil {
		v.selectMessages(false)
		return true
	}
	return false
}

// startEvents pumps backend events onto the main loop and starts login.
func (u *ui) startEvents() {
	events := u.b.Events()
	go func() {
		for {
			select {
			case <-u.ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				u.poster.post(func() { u.handle(ev) })
			}
		}
	}()
	u.startLogin()
}

// startLogin calls Backend.Login off the main thread. A failure the backend
// did not report as an event (ErrNotReady) still ends in the error state
// with a retry, never in a dead "Logged out" screen.
func (u *ui) startLogin() {
	go func() {
		if err := u.b.Login(u.ctx); err != nil && u.ctx.Err() == nil {
			log.Printf("login: %v", err)
			u.poster.post(func() { u.login.SetStatus(model.LoginError) })
		}
	}()
}

// installActions registers app.logout for menus (the sidebar menu).
func (u *ui) installActions(app *gtk.Application) {
	u.logoutAction = gio.NewSimpleAction("logout", nil)
	u.logoutAction.ConnectActivate(func(*glib.Variant) { u.confirmLogout() })
	app.AddAction(u.logoutAction)
}

// logout unlinks the account off the main thread (the backend wipes its
// data and publishes EventLoggedOut, which shows a fresh QR).
// The unlink can take a few seconds: the action is disabled and the banner
// says "Logging out…" meanwhile; a second activation is ignored. Main
// thread.
func (u *ui) logout() {
	if !u.loggingOut.begin() {
		return
	}
	u.logoutAction.SetEnabled(false)
	u.banner.Show(bannerLoggingOut)
	go func() {
		err := u.b.Logout(u.ctx)
		u.poster.post(func() {
			u.loggingOut.end()
			u.logoutAction.SetEnabled(true)
			if err != nil && u.ctx.Err() == nil {
				log.Printf("logout: %v", err)
				u.banner.Show("")
				u.toast(i18n.T(logoutFailureToast(err)))
			}
		})
	}()
}

// handle routes one backend event: the built-in routing, then the
// registered event handlers. After EventLoggedOut (once its handlers saw
// the old state) the extension state (Host.Ext) is dropped. Main thread.
func (u *ui) handle(ev model.Event) {
	u.route(ev)
	u.dispatchExtensions(ev)
	if ev.Type == model.EventLoggedOut {
		u.c.host().resetExt()
	}
}

// route is the built-in routing of one backend event.
func (u *ui) route(ev model.Event) {
	u.withdrawStale(ev)
	switch ev.Type {
	case model.EventQR:
		u.gotQR = true
		u.login.SetQR(ev.QR)
		u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), model.LoginQR))
	case model.EventStatus:
		if ev.Status.IsConnection() {
			if ev.Status != model.LoginConnected && u.chatView != nil {
				u.chatView.clearPresence()
			}
			if !u.loggingOut.busy { // "Logging out…" stays until the outcome
				u.banner.SetStatus(ev.Status)
			}
			return
		}
		if ev.Status == model.LoginError && ev.Error != "" {
			u.login.SetError(ev.Error)
		} else {
			u.login.SetStatus(ev.Status)
		}
		if ev.Status != model.LoginLoggedIn && !u.loggingOut.busy {
			u.banner.SetStatus(ev.Status) // hides it
		}
		u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), ev.Status))
		if ev.Status == model.LoginLoggedIn {
			u.sidebar.loadSelf()
			u.loadChats()
		}
	case model.EventPresence:
		v := u.chatView
		if v != nil && v.ChatID() == ev.ChatID && v.ctl.chat.Kind == model.ChatDirect && !v.ctl.isSelf(ev.ChatID) {
			v.presence = presenceLabel(ev, v.ctl.now())
			v.refreshSubtitle()
		}
	case model.EventBlockChanged:
		if u.chatView != nil && ev.JID == u.chatView.ChatID() {
			u.chatView.clearPresence()
		}
	case model.EventNewMessage, model.EventMessageStatus, model.EventChatMuted, model.EventTyping:
		u.sidebar.Apply(ev)
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
			u.chatView.followChannel(ev)
		}
	case model.EventMessageUpdate, model.EventMessageDeleted:
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
		}
	case model.EventMessageRemoved:
		// Deleted for me: the rows disappear and the chat summary changes.
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
		}
		u.loadChats()
	case model.EventGroupUpdate:
		u.groupUpdated(ev)
	case model.EventHistorySync:
		u.chatView.SetHistoryProgress(ev.Progress)
	case model.EventChatFolders:
		u.sidebar.loadFolders()
		u.sidebar.refresh()
	case model.EventChatListRefresh:
		u.sidebar.Apply(ev)
		u.loadChats()
		u.chatView.Refresh()
	case model.EventChatUpdate:
		u.sidebar.Apply(ev)
		u.chatView.chatChanged(ev.Chat)
		u.chatView.followChannel(ev)
	case model.EventPictureUpdate:
		u.sidebar.RefreshAvatar(ev.JID)
		u.chatView.pictureChanged(ev.JID)
	case model.EventNotify:
		u.notify(ev.Notification)
	case model.EventLoggedOut:
		u.loggedOut()
	}
}

// loggedOut shows a fresh QR flow after EventLoggedOut. Nothing of the old
// account stays on screen or in flight: the chat list, the open chat (its
// timeline, typing line, composer, drafts and pending fetches), the self
// avatar, and notifications still being prepared. Main thread.
func (u *ui) loggedOut() {
	u.logouts++                  // notifications in preparation belong to the old account
	u.toastSession = rand.Text() // and so do toasts still on screen
	u.login.SetStatus(model.LoginLoggedOut)
	u.banner.SetStatus(model.LoginLoggedOut)
	u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), model.LoginLoggedOut))
	u.loadSeq++ // drop a chat list load still in flight
	u.panel.closeNow()
	u.fullPages.closeAll()
	u.contentPage.close("")
	u.chatView.Close()
	u.sidebar.Reset()
	u.content.SetVisibleChildName(contentEmpty)
	u.startLogin() // a fresh QR flow
}

// groupUpdated applies the chat-level part of EventGroupUpdate: the new
// chat summary (ev.Chat) or, from the group metadata, a new name; the
// sidebar row and the open chat's header follow.
func (u *ui) groupUpdated(ev model.Event) {
	id := ev.ChatID
	if v := u.chatView; v != nil && v.input != nil && id != "" && v.input.chat.ID == id {
		k := v.input
		k.members.reset(id)
		k.popup.hide()
		if ev.Group == nil {
			k.members.get(k)
		} else if ev.Group.SelfIsMember {
			members := mentionMembers(ev.Group.Members, u.c.host().SelfJID())
			if model.CanMentionAll(max(len(members), ev.Group.ParticipantCount), ev.Group.SelfIsAdmin) {
				members = append([]view.Member{{All: true}}, members...)
			}
			k.members.show(k, members)
		}
	}
	var chat model.Chat
	switch {
	case ev.Chat != nil:
		chat = *ev.Chat
		if chat.ID == "" {
			chat.ID = id
		}
	case ev.Group != nil && strings.TrimSpace(ev.Group.Name) != "":
		cur, ok := u.sidebar.list.chat(id)
		if !ok || cur.Name == ev.Group.Name {
			return
		}
		cur.Name = ev.Group.Name
		chat = cur
	default:
		return
	}
	if chat.ID == "" {
		return
	}
	u.sidebar.Apply(model.Event{Type: model.EventChatUpdate, ChatID: chat.ID, Chat: &chat})
	u.chatView.Rename(chat)
}

// loadChats fetches the chat list off the main thread.
func (u *ui) loadChats() {
	u.loadSeq++
	seq := u.loadSeq
	go func() {
		chats, err := u.b.ListChats(u.ctx)
		u.poster.post(func() {
			if seq != u.loadSeq {
				return
			}
			u.chatsLoaded = true
			if err != nil {
				log.Printf("list chats: %v", err)
				return
			}
			u.sidebar.SetChats(chats)
			if u.opts.SelectChat != "" && !u.selected {
				u.selected = true
				u.sidebar.Select(u.opts.SelectChat)
			}
		})
	}()
}

func (u *ui) shutdown() {
	if u.nativeTray != nil {
		u.nativeTray.stop()
		u.nativeTray = nil
		u.trayRunning = false
	}
	if h, ok := u.b.(windowHost); ok {
		h.SetWindowHandler(nil)
	}
	if u.toastTimer != 0 {
		coreglib.SourceRemove(u.toastTimer)
		u.toastTimer = 0
	}
	u.withdrawAllNotifications()
	u.poster.shutdown()
	if u.theme != nil {
		u.theme.stop()
	}
	u.cancel()
	// The display outlives the application: drop the stylesheet and the
	// window so nothing of this UI keeps restyling and repainting with
	// whatever runs on the display next (each display test starts a UI).
	if u.css != nil {
		u.css.stop()
	}
	if u.window != nil {
		u.window.Destroy()
	}
	var h *Host
	if u.c != nil {
		h = u.c.host()
	}
	shutdownMedia(h)
}
