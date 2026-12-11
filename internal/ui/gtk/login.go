package gtkui

import (
	"log"
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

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
	qrPageError   = "error"
)

// loginInstructions mirrors the numbered list in LoginScreen.tsx (Pango markup).
var loginInstructions = []string{
	"Open WhatsApp on your phone",
	"Tap <b>Menu</b> or <b>Settings</b>",
	"Select <b>Linked Devices</b>",
	"Point your phone at this screen",
}

// LoginView shows the pairing QR code, mirroring LoginScreen.tsx.
type LoginView struct {
	Root gtk.Widgetter

	c       *Context
	stack   *gtk.Stack
	picture *gtk.Image
	status  *gtk.Label

	shown    bool // a QR code has been displayed
	loggedIn bool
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
	l.Root = outer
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
	title := gtk.NewLabel("Log in to WhatsApp")
	title.AddCSSClass("login-title")
	title.SetXAlign(0)
	head.Append(title)
	left.Append(head)

	list := gtk.NewBox(gtk.OrientationVertical, 16)
	list.AddCSSClass("login-steps")
	for i, markup := range loginInstructions {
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

	spinner := gtk.NewSpinner()
	spinner.Start()
	spinner.SetSizeRequest(32, 32)
	loading := gtk.NewLabel("Loading QR…")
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
	errLabel := gtk.NewLabel("QR code unavailable")
	errLabel.AddCSSClass("login-loading")
	l.stack.AddNamed(errLabel, qrPageError)
	l.stack.SetVisibleChildName(qrPageSpinner)

	qrBox := gtk.NewBox(gtk.OrientationVertical, 0)
	qrBox.AddCSSClass("login-qr")
	qrBox.SetHAlign(gtk.AlignCenter)
	qrBox.SetVAlign(gtk.AlignStart)
	qrBox.SetVExpand(false)
	qrBox.Append(l.stack)
	right.Append(qrBox)

	caption := gtk.NewLabel("Scan this QR code with the WhatsApp app")
	caption.AddCSSClass("login-caption")
	caption.SetJustify(gtk.JustifyCenter)
	caption.SetVAlign(gtk.AlignStart)
	right.Append(caption)

	l.status = gtk.NewLabel("")
	l.status.AddCSSClass("login-status")
	l.status.SetVAlign(gtk.AlignStart)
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
	l.shown = true
	if !l.loggedIn {
		l.status.SetText("Waiting for scan")
	}
}

// qrFailed reports a render failure when there is no earlier code to keep showing.
func (l *LoginView) qrFailed() {
	if l.shown || l.loggedIn {
		return
	}
	l.stack.SetVisibleChildName(qrPageError)
	l.status.SetText("Couldn't load QR code")
}

// SetStatus reflects the login state.
func (l *LoginView) SetStatus(s model.LoginStatus) {
	l.loggedIn = s == model.LoginLoggedIn
	switch s {
	case model.LoginLoggedIn:
		l.status.SetText("Logged in")
	case model.LoginTimeout:
		l.status.SetText("QR code expired")
	case model.LoginLoggedOut:
		l.status.SetText("Logged out")
	default:
		l.status.SetText("Waiting for scan")
	}
}
