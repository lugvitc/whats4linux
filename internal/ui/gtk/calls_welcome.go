package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

var (
	iconCallAdd    = iconDef{24, "M3 3h5l1 5-3 2q2 5 8 8l2-3 5 1v5C11 22 2 13 3 3ZM16 3h2v3h3v2h-3v3h-2V8h-3V6h3z"}
	iconCallPerson = iconDef{24, "M9 4a4 4 0 1 1 0 8 4 4 0 1 1 0-8M1 20v-2c0-6 16-6 16 0v2zM18 6h2v3h3v2h-3v3h-2v-3h-3V9h3z"}
	iconCallIn     = iconDef{24, "M3 3h5l1 5-3 2q2 5 8 8l2-3 5 1v5C11 22 2 13 3 3ZM20 2l1.5 1.5L16 9h4v2h-8V3h2v5z"}
	iconCallOut    = iconDef{24, "M4 3h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H7l-5 4V5a2 2 0 0 1 2-2ZM7 14l1.5 1.5L15 9v4h2V6h-7v2h3z"}
	iconCallStart  = iconDef{24, "M2 4h15v6l5-4v12l-5-4v6H2zM4 6v12h11V6zM9 8h2v3h3v2h-3v3H9v-3H6v-2h3z"}
	iconCallPad    = iconDef{24, "M4 1h4v4H4zM10 1h4v4h-4zM16 1h4v4h-4zM4 7h4v4H4zM10 7h4v4h-4zM16 7h4v4h-4zM4 13h4v4H4zM10 13h4v4h-4zM16 13h4v4h-4zM10 19h4v4h-4z"}
)

func callsButton(icon iconDef, label, class string, run func()) *gtk.Button {
	b := gtk.NewButton()
	b.SetVAlign(gtk.AlignCenter)
	b.AddCSSClass(class)
	b.SetChild(newIcon(icon, 24, ""))
	setAccessibleLabel(b, label)
	b.SetTooltipText(label)
	if run != nil {
		b.SetCursorFromName("pointer")
		b.ConnectClicked(run)
	} else {
		b.SetSensitive(false)
	}
	return b
}

func callsLabel(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetXAlign(0)
	l.SetWrap(true)
	return l
}

// callsPane is a page of the Calls content pane around its parts, top to
// bottom: it scrolls in a short window and has the look of every tab's
// welcome pane (CSS .welcome: the green bar along the bottom).
func callsPane(parts ...gtk.Widgetter) *gtk.ScrolledWindow {
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.AddCSSClass("calls-pane")
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass("welcome")
	page.AddCSSClass("calls-welcome")
	page.SetVExpand(true)
	for _, p := range parts {
		page.Append(p)
	}
	scroll.SetChild(page)
	return scroll
}

func (t *callsTab) welcome() gtk.Widgetter {
	body := gtk.NewBox(gtk.OrientationVertical, 32)
	body.SetVAlign(gtk.AlignCenter)
	body.SetHAlign(gtk.AlignCenter)
	body.SetVExpand(true)
	body.AddCSSClass("calls-center")
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("calls-card")
	card.Append(callsIllustration())
	title := callsLabel(i18n.T("Voice calling"), "calls-title")
	title.SetXAlign(.5)
	card.Append(title)
	desc := callsLabel(i18n.T("Choose a contact or enter a phone number to start a voice call."), "calls-muted")
	desc.SetMaxWidthChars(33)
	desc.SetXAlign(.5)
	desc.SetJustify(gtk.JustifyCenter)
	card.Append(desc)
	body.Append(card)
	actions := gtk.NewBox(gtk.OrientationHorizontal, 0)
	actions.SetHAlign(gtk.AlignCenter)
	actions.SetHomogeneous(true)
	body.Append(actions)
	for _, a := range []struct {
		label string
		icon  iconDef
		run   func()
	}{
		{i18n.T("Start call"), iconCallStart, func() { t.setMode(callsNew) }},
		{i18n.T("New call link"), iconGalleryLink, newCallLink(t.h)},
		{i18n.T("Call a number"), iconCallPad, t.dial},
	} {
		col := gtk.NewBox(gtk.OrientationVertical, 8)
		col.AddCSSClass("calls-action")
		b := callsButton(a.icon, a.label, "calls-action-button", a.run)
		b.SetHAlign(gtk.AlignCenter)
		if a.icon == iconCallStart {
			b.AddCSSClass("calls-green")
		}
		if a.run == nil {
			col.SetTooltipText(i18n.T("Call links are unavailable on this device"))
		}
		col.Append(b)
		l := callsLabel(a.label, "calls-caption")
		l.SetXAlign(.5)
		l.SetJustify(gtk.JustifyCenter)
		col.Append(l)
		actions.Append(col)
	}
	footer := gtk.NewBox(gtk.OrientationHorizontal, 8)
	footer.AddCSSClass("calls-footer")
	footer.AddCSSClass("calls-muted")
	footer.SetHAlign(gtk.AlignCenter)
	footer.Append(newIcon(iconSettingsLock, 15, ""))
	footer.Append(callsLabel(i18n.T("Your personal calls are end-to-end encrypted"), "calls-muted"))
	return callsPane(body, footer)
}

func (t *callsTab) dial() {
	t.setMode(callsHome)
	card := gtk.NewBox(gtk.OrientationVertical, 16)
	card.AddCSSClass("calls-card")
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignCenter)
	card.SetVExpand(true) // centred in the pane
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	title := callsLabel(i18n.T("Call a number"), "calls-name")
	title.SetHExpand(true)
	head.Append(title)
	closeDial := func() { t.h.ShowContent(ContentPage{ID: callsTabID, Body: t.welcome()}) }
	head.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", closeDial))
	card.Append(head)
	entry := gtk.NewEntry()
	entry.AddCSSClass("calls-number")
	entry.SetInputPurpose(gtk.InputPurposePhone)
	entry.SetPlaceholderText(i18n.T("Number with country code"))
	entry.SetMaxLength(32)
	entry.SetAlignment(.5)
	card.Append(entry)
	for _, digits := range []string{"123", "456", "789", "+0⌫"} {
		row := gtk.NewBox(gtk.OrientationHorizontal, 8)
		row.SetHomogeneous(true)
		for _, digit := range digits {
			b := gtk.NewButtonWithLabel(string(digit))
			b.AddCSSClass("calls-digit")
			b.ConnectClicked(func() {
				if digit == '⌫' {
					entry.Delegate().Emit("backspace")
				} else {
					entry.Delegate().Emit("insert-at-cursor", string(digit))
				}
				entry.GrabFocusWithoutSelecting()
			})
			row.Append(b)
		}
		card.Append(row)
	}
	dial := callsButton(iconChatPhone, i18n.T("Voice call"), "calls-green", func() {
		if id := dialJID(entry.Text()); id != "" {
			closeDial()
			t.call(id)
		}
	})
	var video *gtk.Button
	if callVideoService(t.h) != nil {
		video = callsButton(callVideoIcon, i18n.T("Video call"), "calls-green", func() {
			if id := dialJID(entry.Text()); id != "" {
				closeDial()
				t.callKind(id, true)
			}
		})
		video.SetSensitive(false)
	}
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 24) // apart: a video call turns the camera on
	buttons.SetHAlign(gtk.AlignCenter)
	buttons.SetHomogeneous(true)
	dial.SetSensitive(false)
	entry.ConnectChanged(func() {
		ok := dialJID(entry.Text()) != ""
		dial.SetSensitive(ok)
		if video != nil {
			video.SetSensitive(ok)
		}
	})
	buttons.Append(dial)
	if video != nil {
		buttons.Append(video)
	}
	card.Append(buttons)
	t.h.ShowContent(ContentPage{ID: callsTabID, Body: callsPane(card)})
	entry.GrabFocus()
}

// Vector art keeps the laptop, handset and screen crisp at any scale.
func callsIllustration() *gtk.DrawingArea {
	art := gtk.NewDrawingArea()
	art.SetHAlign(gtk.AlignCenter)
	art.SetContentWidth(132)
	art.SetContentHeight(84)
	art.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, _, _ int) {
		cr.SetLineWidth(1.5)
		draw := func(path, fill string) {
			ops, err := parseSVGPath(path)
			if err != nil {
				return
			}
			tracePath(cr, ops)
			if fill != "" {
				cr.SetSourceRGB(hexRGB(fill))
				cr.FillPreserve()
			}
			cr.SetSourceRGB(.06, .09, .08)
			cr.Stroke()
		}
		draw("M11 76V16Q11 10 17 10H109Q115 10 115 16V76ZM1 76H125Q123 83 116 83H10Q3 83 1 76Z", "#e2ffdb")
		draw("M49 76Q49 80 54 80H72Q77 80 77 76", "")
		draw("M26 61V7Q26 1 32 1H125Q131 1 131 7V61Q131 67 125 67H32Q26 67 26 61Z", "#fbf5ec")
		draw("M26 61V7Q26 1 32 1H60V67H32Q26 67 26 61Z", "#25d366")
		draw("M31 5L35 9M35 5L31 9M33 23H54M33 31H54M33 39H54", "")
		draw("M84 19Q87 17 89 20L92 26Q93 28 89 30L95 40Q99 37 101 40L105 46Q106 50 99 50C89 50 74 24 84 19Z", "#25d366")
	})
	return art
}
