package gtkui

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// AppID is the GApplication identifier (single instance per session).
const AppID = "net.lugvitc.whats4linux"

// Page names of the top-level stack and the content stack.
const (
	PageLogin = "login"
	PageMain  = "main"

	contentEmpty = "empty"
	contentChat  = "chat"
)

// Layout constants copied from ChatScreen.tsx.
const (
	sidebarWidth    = 380
	sidebarMinWidth = 300
	contentMinWidth = 400
)

// Options configures Run.
type Options struct {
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

	if setupNotificationBackend() {
		opts.TransientEnv = append(opts.TransientEnv, envNotifyBackend)
	}
	app := gtk.NewApplication(AppID, appFlags(opts))
	args := []string{os.Args[0]}
	if appFlags(opts) != gio.ApplicationNonUnique {
		if err := app.Register(context.Background()); err != nil {
			log.Printf("gtkui: register application: %v", err)
			return 1
		}
		if app.IsRemote() {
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

	logoutAction *gio.SimpleAction
	loggingOut   logoutGuard
	askLogout    func(done func(ok bool)) // logout confirmation (nil = dialog; tests replace it)

	toastLabel *gtk.Label
	toastBox   *gtk.Revealer
	toastTimer coreglib.SourceHandle
	focus      latest            // SetWindowFocused calls
	notified   map[string]string // chat ID -> message ID of the notification shown
	logouts    int               // EventLoggedOut count: notifications prepared before one are dropped

	loadSeq     int  // ListChats generation; stale results are dropped
	chatsLoaded bool // first ListChats finished (ok or error)
	gotQR       bool
	selected    bool // Options.SelectChat already applied
}

func newUI(app *gtk.Application, b model.Backend, opts Options, exit *int) (*ui, error) {
	ctx, cancel := context.WithCancel(context.Background())
	u := &ui{app: app, b: b, opts: opts, exit: exit, ctx: ctx, cancel: cancel, poster: newMainLoopPoster()}
	u.c = &Context{
		Ctx:     ctx,
		Backend: b,
		Now:     time.Now,
		Dark:    func() bool { return u.theme != nil && u.theme.isDark() },
		Post:    u.poster.post,
		Toast:   func(text string) { u.chatToast(text) },
	}

	assets, err := prepareAssets()
	if err != nil {
		cancel()
		return nil, err
	}

	u.opts.applyAutoRenderer(displayMonitors, os.Setenv) // before the first window is realized
	u.window = gtk.NewApplicationWindow(app)
	u.window.SetTitle("WhatsApp")
	u.window.AddCSSClass("main-window")
	u.window.SetDefaultSize(opts.Width, opts.Height)

	u.css = newCSSManager(gdk.DisplayGetDefault(), assets, opts.CSSDevDir)
	if err := u.css.start(); err != nil {
		cancel()
		return nil, fmt.Errorf("css: %w", err)
	}
	u.theme = newTheme(opts.Theme, u.window, u.poster.post)

	u.build()
	u.theme.onChange = u.chatView.restyle // link colors follow the theme
	u.installShortcuts()
	u.installActions(app)
	u.installNotificationActions(app)
	u.trackFocus()

	if opts.Screenshot != "" {
		// A fixed-size, undecorated window: tiling compositors float it and
		// the capture is exactly Width×Height.
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(opts.Width, opts.Height)
		u.startScreenshot()
	}

	u.startEvents()
	if opts.Screenshot == "" {
		u.startTray()
	}
	u.window.Present()
	u.scrubEnv()
	return u, nil
}

// windowHost is the optional backend side of the system tray
// (*backend.Backend implements it).
type windowHost interface {
	SetWindowHandler(func(model.WindowCommand))
	StartTray() error
}

// startTray routes the tray's show/hide/quit to the window and starts the
// tray helper off the main thread.
func (u *ui) startTray() {
	h, ok := u.b.(windowHost)
	if !ok {
		return
	}
	h.SetWindowHandler(func(cmd model.WindowCommand) {
		u.poster.post(func() { u.windowCommand(cmd) })
	})
	go func() {
		if err := h.StartTray(); err != nil && u.ctx.Err() == nil {
			log.Printf("tray: %v", err)
		}
	}()
}

// windowCommand applies a tray command. Main thread.
func (u *ui) windowCommand(cmd model.WindowCommand) {
	switch cmd {
	case model.WindowShow:
		u.window.SetVisible(true)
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

// toast shows text in a small overlay at the bottom of the window for a few
// seconds (a newer toast replaces it). Main thread.
func (u *ui) toast(text string) {
	if u.toastLabel == nil {
		return
	}
	u.toastLabel.SetText(text)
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
		u.chatView.Open(chat)
		u.content.SetVisibleChildName(contentChat)
	}

	u.content = gtk.NewStack()
	u.content.AddCSSClass("content-pane")
	u.content.SetSizeRequest(contentMinWidth, -1)
	u.content.AddNamed(newWelcome(), contentEmpty)
	u.content.AddNamed(u.chatView.Root, contentChat)
	u.content.SetVisibleChildName(contentEmpty)

	gtk.BaseWidget(u.sidebar.Root).SetSizeRequest(sidebarMinWidth, -1)
	paned := gtk.NewPaned(gtk.OrientationHorizontal)
	paned.AddCSSClass("main-paned")
	paned.SetStartChild(u.sidebar.Root)
	paned.SetResizeStartChild(false)
	paned.SetShrinkStartChild(false)
	paned.SetEndChild(u.content)
	paned.SetResizeEndChild(true)
	paned.SetShrinkEndChild(false)
	paned.SetPosition(sidebarWidth)

	u.pages = gtk.NewStack()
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
	u.toastBox.SetHAlign(gtk.AlignCenter)
	u.toastBox.SetVAlign(gtk.AlignEnd)
	u.toastBox.SetCanTarget(false)
	u.toastBox.SetChild(u.toastLabel)
	ov := gtk.NewOverlay()
	ov.SetChild(u.pages)
	ov.AddOverlay(u.toastBox)
	u.window.SetChild(ov)
}

// newWelcome copies ChatScreen.tsx WelcomeScreen.
func newWelcome() gtk.Widgetter {
	icon := gtk.NewDrawingArea()
	icon.AddCSSClass("welcome-icon")
	icon.SetContentWidth(120)
	icon.SetContentHeight(120)
	icon.SetHAlign(gtk.AlignCenter)
	icon.SetDrawFunc(drawChatBubbleIcon)

	title := gtk.NewLabel("WhatsApp for Linux")
	title.AddCSSClass("welcome-title")

	text := gtk.NewLabel("Send and receive messages without keeping your phone online.\n" +
		"Use WhatsApp on up to 4 linked devices and 1 phone.")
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
	ctrl := gtk.NewShortcutController()
	ctrl.SetScope(gtk.ShortcutScopeManaged)
	ctrl.AddShortcut(gtk.NewShortcut(
		gtk.NewShortcutTriggerParseString("<Control><Shift>d"),
		gtk.NewCallbackAction(func(gtk.Widgetter, *glib.Variant) bool {
			u.theme.toggle()
			return true
		}),
	))
	u.window.AddController(ctrl)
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
				u.toast(logoutFailureToast(err))
			}
		})
	}()
}

// handle routes one backend event. Main thread.
func (u *ui) handle(ev model.Event) {
	u.withdrawStale(ev)
	switch ev.Type {
	case model.EventQR:
		u.gotQR = true
		u.login.SetQR(ev.QR)
		u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), model.LoginQR))
	case model.EventStatus:
		if ev.Status.IsConnection() {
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
	case model.EventNewMessage, model.EventMessageStatus, model.EventChatMuted:
		u.sidebar.Apply(ev)
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
		}
	case model.EventMessageUpdate, model.EventMessageDeleted, model.EventTyping:
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
		}
	case model.EventHistorySync:
		u.chatView.SetHistoryProgress(ev.Progress)
	case model.EventChatListRefresh:
		u.sidebar.Apply(ev)
		u.loadChats()
		u.chatView.Refresh()
	case model.EventChatUpdate:
		u.sidebar.Apply(ev)
		u.chatView.chatChanged(ev.Chat)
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
	u.logouts++ // notifications in preparation belong to the old account
	u.login.SetStatus(model.LoginLoggedOut)
	u.banner.SetStatus(model.LoginLoggedOut)
	u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), model.LoginLoggedOut))
	u.loadSeq++ // drop a chat list load still in flight
	u.chatView.Close()
	u.sidebar.Reset()
	u.content.SetVisibleChildName(contentEmpty)
	u.startLogin() // a fresh QR flow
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
}
