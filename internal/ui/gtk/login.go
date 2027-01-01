package gtkui

import (
	"log"
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	qrDisplaySize  = 264
	loginMaxWidth  = 900
	loginMinWidth  = 640
	loginMinHeight = 520
	// loginStepChars bounds the left column natural width so the card is
	// ~loginMaxWidth wide when there is room (halign=center uses natural width).
	loginStepChars = 40
)

// Names of the QR stack children.
const (
	qrPageSpinner = "spinner"
	qrPagePicture = "picture"
	qrPageRetry   = "retry" // a terminal state: message below, Try again here
)

// Login view texts (the React screen showed the raw status string).
const (
	loginWaitingScan = "Waiting for scan"
	loginExpired     = "QR code expired"
	loginFailed      = "Couldn't connect to WhatsApp. Check your internet connection."
	loginQRFailed    = "Couldn't load QR code"
	loginRetryLabel  = "Try again"
)

// loginInstructions mirrors the numbered list in LoginScreen.tsx (Pango markup).
var loginInstructions = []string{
	"Open WhatsApp on your phone",
	"Tap <b>Menu</b> or <b>Settings</b>",
	"Select <b>Linked devices</b> and tap <b>Link a device</b>",
	"Point your phone at this screen",
}

// LoginView shows the pairing QR code, mirroring LoginScreen.tsx.
type LoginView struct {
	Root gtk.Widgetter

	// OnRetry starts a new login attempt after a timeout or error (the
	// app calls Backend.Login off the main thread). Main thread.
	OnRetry func()

	c       *Context
	stack   *gtk.Stack
	picture *gtk.Image
	status  *gtk.Label
	spinner *gtk.Spinner
	retry   *gtk.Button
	qrBox   *gtk.Box
	caption *gtk.Label

	shown    bool // a QR code has been displayed
	loggedIn bool
	reason   bool // the retry text is a specific reason from SetError
}

// NewLoginView creates the login screen.
func NewLoginView(c *Context) *LoginView {
	l := &LoginView{c: c}

	card := gtk.NewBox(gtk.OrientationHorizontal, 0)
	card.AddCSSClass("login-card")
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignCenter)
	card.SetHomogeneous(true)
	card.SetSizeRequest(loginMinWidth, loginMinHeight)
	card.SetOverflow(gtk.OverflowHidden)
	card.Append(l.buildLeft())
	card.Append(l.buildRight())

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("login")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.SetHAlign(gtk.AlignFill)
	outer.SetVAlign(gtk.AlignFill)
	outer.Append(card)
	// The card scrolls in a window smaller than it (minsize.go).
	l.Root = shrinkable(outer, gtk.PolicyAutomatic, gtk.PolicyAutomatic)
	return l
}

func (l *LoginView) buildLeft() gtk.Widgetter {
	left := gtk.NewBox(gtk.OrientationVertical, 0)
	left.AddCSSClass("login-left")
	left.SetHExpand(true)
	left.SetVAlign(gtk.AlignCenter)

	head := gtk.NewBox(gtk.OrientationHorizontal, 12)
	head.AddCSSClass("login-head")
	logo := gtk.NewImageFromIconName("call-start-symbolic")
	logo.AddCSSClass("login-logo")
	logo.SetPixelSize(22)
	logo.SetHAlign(gtk.AlignCenter)
	logo.SetVAlign(gtk.AlignCenter)
	head.Append(logo)
	title := gtk.NewLabel(i18n.Tf("Link %s", appName))
	title.AddCSSClass("login-title")
	title.SetXAlign(0)
	head.Append(title)
	left.Append(head)

	list := gtk.NewBox(gtk.OrientationVertical, 16)
	list.AddCSSClass("login-steps")
	instructions := []string{
		i18n.T("Open WhatsApp on your phone"),
		i18n.T("Tap <b>Menu</b> or <b>Settings</b>"),
		i18n.T("Select <b>Linked devices</b> and tap <b>Link a device</b>"),
		i18n.T("Point your phone at this screen"),
	}
	for i, markup := range instructions {
		row := gtk.NewBox(gtk.OrientationHorizontal, 0)
		num := gtk.NewLabel(strconv.Itoa(i+1) + ".")
		num.AddCSSClass("login-step")
		num.SetXAlign(0)
		num.SetYAlign(0)
		num.SetSizeRequest(24, -1)
		text := gtk.NewLabel("")
		text.SetMarkup(markup)
		text.AddCSSClass("login-step")
		text.SetXAlign(0)
		text.SetWrap(true)
		text.SetMaxWidthChars(loginStepChars)
		text.SetHExpand(true)
		row.Append(num)
		row.Append(text)
		list.Append(row)
	}
	left.Append(list)

	// Natural-width spacer: a scrolled window with propagate-natural-width
	// reports its child's natural width (loginStepChars) but a minimum of 0, so
	// the card is ~loginMaxWidth wide when there is room and still shrinks.
	spacer := gtk.NewLabel("")
	spacer.SetWidthChars(loginStepChars)
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
	sw.SetPropagateNaturalWidth(true)
	sw.SetMinContentWidth(0)
	sw.SetChild(spacer)
	left.Append(sw)
	return left
}

func (l *LoginView) buildRight() gtk.Widgetter {
	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("login-right")
	outer.SetHExpand(true)
	right := gtk.NewBox(gtk.OrientationVertical, 0)
	right.SetVAlign(gtk.AlignCenter)
	right.SetVExpand(true)
	outer.Append(right)

	// gtk.Image has a fixed intrinsic size (no height-for-width growth like Picture).
	l.picture = gtk.NewImage()
	l.picture.SetPixelSize(qrDisplaySize)
	l.picture.SetSizeRequest(qrDisplaySize, qrDisplaySize)

	// The spinner only runs while waiting for a code: an idle spinning
	// spinner in a terminal state cost ~4% CPU (M1 review).
	spinner := gtk.NewSpinner()
	spinner.Start()
	spinner.SetSizeRequest(32, 32)
	l.spinner = spinner
	loading := gtk.NewLabel(i18n.T("Loading QR…"))
	loading.AddCSSClass("login-loading")
	spinBox := gtk.NewBox(gtk.OrientationVertical, 12)
	spinBox.SetVAlign(gtk.AlignCenter)
	spinBox.SetHAlign(gtk.AlignCenter)
	spinBox.Append(spinner)
	spinBox.Append(loading)

	l.stack = gtk.NewStack()
	l.stack.SetSizeRequest(qrDisplaySize, qrDisplaySize)
	l.stack.SetVhomogeneous(false)
	l.stack.SetVExpand(false)
	l.stack.SetHExpand(false)
	l.stack.SetVAlign(gtk.AlignStart)
	l.stack.SetHAlign(gtk.AlignStart)
	l.stack.AddNamed(spinBox, qrPageSpinner)
	l.stack.AddNamed(l.picture, qrPagePicture)
	l.retry = gtk.NewButtonWithLabel(i18n.T(loginRetryLabel))
	l.retry.AddCSSClass("login-retry")
	l.retry.SetHAlign(gtk.AlignCenter)
	l.retry.SetVAlign(gtk.AlignCenter)
	l.retry.ConnectClicked(l.onRetry)
	l.stack.AddNamed(l.retry, qrPageRetry)
	l.stack.SetVisibleChildName(qrPageSpinner)

	qrBox := gtk.NewBox(gtk.OrientationVertical, 0)
	l.qrBox = qrBox
	qrBox.AddCSSClass("login-qr")
	qrBox.SetHAlign(gtk.AlignCenter)
	qrBox.SetVAlign(gtk.AlignStart)
	qrBox.SetVExpand(false)
	qrBox.Append(l.stack)
	right.Append(qrBox)

	caption := gtk.NewLabel(i18n.T("Scan this QR code with your phone"))
	l.caption = caption
	caption.AddCSSClass("login-caption")
	caption.SetJustify(gtk.JustifyCenter)
	caption.SetVAlign(gtk.AlignStart)
	right.Append(caption)

	l.status = gtk.NewLabel("")
	l.status.AddCSSClass("login-status")
	l.status.SetVAlign(gtk.AlignStart)
	l.status.SetJustify(gtk.JustifyCenter)
	l.status.SetWrap(true)
	l.status.SetMaxWidthChars(36)
	right.Append(l.status)
	return outer
}

// SetQR shows a new pairing code.
func (l *LoginView) SetQR(code string) {
	data, err := qrPNG(code, qrDisplaySize)
	if err != nil {
		log.Printf("login: render QR: %v", err)
		l.qrFailed()
		return
	}
	tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data))
	if err != nil {
		log.Printf("login: QR texture: %v", err)
		l.qrFailed()
		return
	}
	l.picture.SetFromPaintable(tex)
	l.stack.SetVisibleChildName(qrPagePicture)
	l.spinner.Stop()
	l.showQRArea(true)
	l.shown, l.reason = true, false
	if !l.loggedIn {
		l.setStatusText(i18n.T(loginWaitingScan), false)
	}
}

// qrFailed reports a render failure when there is no earlier code to keep showing.
func (l *LoginView) qrFailed() {
	if l.shown || l.loggedIn {
		return
	}
	l.showRetry(i18n.T(loginQRFailed))
}

// SetStatus reflects a login state. Connection states of a paired device
// (connecting/connected/disconnected) belong to the main page's banner and
// leave the login view alone. Main thread.
func (l *LoginView) SetStatus(s model.LoginStatus) {
	switch s {
	case model.LoginLoggedIn:
		l.loggedIn = true
		l.spinner.Stop()
		l.setStatusText(i18n.T("Logged in"), false)
	case model.LoginTimeout:
		l.loggedIn = false
		l.showRetry(i18n.T(loginExpired))
	case model.LoginError:
		l.loggedIn = false
		if l.reason && l.stack.VisibleChildName() == qrPageRetry {
			return // keep the specific reason SetError just showed
		}
		l.showRetry(i18n.T(loginFailed))
	case model.LoginLoggedOut:
		// A fresh QR flow follows: wait for its first code.
		l.loggedIn = false
		l.showWaiting()
	case model.LoginQR:
		if !l.loggedIn {
			l.setStatusText(i18n.T(loginWaitingScan), false)
		}
	}
}

// SetError shows a login failure with its reason and a retry. Main thread.
func (l *LoginView) SetError(msg string) {
	l.loggedIn = false
	l.showRetry(msg)
	l.reason = msg != ""
}

// showWaiting shows the spinner until a code arrives.
func (l *LoginView) showWaiting() {
	l.shown, l.reason = false, false
	l.picture.SetFromPaintable(nil)
	l.stack.SetVisibleChildName(qrPageSpinner)
	l.spinner.Start()
	l.showQRArea(true)
	l.setStatusText("", false)
}

// showRetry ends the flow on screen: msg below the QR area, Try again in it.
// The QR panel and its "Scan this QR code" caption go away with the code.
func (l *LoginView) showRetry(msg string) {
	l.shown, l.reason = false, false
	l.stack.SetVisibleChildName(qrPageRetry)
	l.spinner.Stop()
	l.showQRArea(false)
	l.setStatusText(msg, true)
}

// showQRArea switches between the white QR panel with its caption (a code
// is shown or expected) and a bare retry button.
func (l *LoginView) showQRArea(on bool) {
	l.caption.SetVisible(on)
	setClass(&l.qrBox.Widget, "retry", !on)
}

func (l *LoginView) setStatusText(text string, failed bool) {
	l.status.SetText(text)
	setClass(&l.status.Widget, "failed", failed)
}

// onRetry starts a new attempt: back to the spinner, then OnRetry.
func (l *LoginView) onRetry() {
	l.showWaiting()
	if l.OnRetry != nil {
		l.OnRetry()
	}
}
