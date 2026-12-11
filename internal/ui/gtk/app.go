package gtkui

import (
	"context"
	"fmt"
	"log"
	"math"
	"os"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// AppID is the GApplication identifier.
const AppID = "net.lugvitc.whats4linux.native"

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
	case model.LoginLoggedOut, model.LoginQR:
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
	opts = opts.withDefaults()
	if !ValidTheme(opts.Theme) {
		log.Printf("gtkui: invalid theme %q", opts.Theme)
		return 2
	}
	if !ValidPage(opts.Page) {
		log.Printf("gtkui: invalid page %q", opts.Page)
		return 2
	}
	if b == nil {
		log.Printf("gtkui: nil backend")
		return 2
	}

	app := gtk.NewApplication(AppID, gio.ApplicationNonUnique)
	exit := 0
	var u *ui
	app.ConnectActivate(func() {
		if u != nil { // re-activation: just raise the window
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
	if status := app.Run([]string{os.Args[0]}); status != 0 {
		return status
	}
	return exit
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
	}

	assets, err := prepareAssets()
	if err != nil {
		cancel()
		return nil, err
	}

	u.window = gtk.NewApplicationWindow(app)
	u.window.SetTitle("WhatsApp")
	u.window.AddCSSClass("main-window")
	u.window.SetDefaultSize(opts.Width, opts.Height)

	u.css = newCSSManager(gdk.DisplayGetDefault(), assets, opts.CSSDevDir)
	if err := u.css.start(); err != nil {
		cancel()
		return nil, fmt.Errorf("css: %w", err)
	}
	u.theme = newTheme(opts.Theme, u.window)

	u.build()
	u.installShortcuts()

	if opts.Screenshot != "" {
		// A fixed-size, undecorated window: tiling compositors float it and
		// the capture is exactly Width×Height.
		u.window.SetDecorated(false)
		u.window.SetResizable(false)
		u.pages.SetSizeRequest(opts.Width, opts.Height)
		u.startScreenshot()
	}

	u.startEvents()
	u.window.Present()
	return u, nil
}

func (u *ui) build() {
	u.login = NewLoginView(u.c)
	u.sidebar = NewSidebar(u.c)
	u.chatView = NewChatView(u.c)
	u.sidebar.OnSelect = func(chat model.Chat) {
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
	u.pages.AddNamed(paned, PageMain)
	start := u.opts.Page
	if start == "" {
		start = PageLogin
	}
	u.pages.SetVisibleChildName(start)
	u.window.SetChild(u.pages)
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
	go func() {
		if err := u.b.Login(u.ctx); err != nil && u.ctx.Err() == nil {
			log.Printf("login: %v", err)
			u.poster.post(func() { u.login.SetStatus(model.LoginLoggedOut) })
		}
	}()
}

// handle routes one backend event. Main thread.
func (u *ui) handle(ev model.Event) {
	switch ev.Type {
	case model.EventQR:
		u.gotQR = true
		u.login.SetQR(ev.QR)
		u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), model.LoginQR))
	case model.EventStatus:
		u.login.SetStatus(ev.Status)
		u.pages.SetVisibleChildName(pageAfterStatus(u.opts.Page, u.pages.VisibleChildName(), ev.Status))
		if ev.Status == model.LoginLoggedIn {
			u.loadChats()
		}
	case model.EventNewMessage, model.EventMessageStatus, model.EventChatMuted:
		u.sidebar.Apply(ev)
		if id := eventChatID(ev); id != "" && id == u.chatView.ChatID() {
			u.chatView.Apply(ev)
		}
	case model.EventChatListRefresh:
		u.sidebar.Apply(ev)
		u.loadChats()
	}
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
	u.poster.shutdown()
	u.cancel()
}
