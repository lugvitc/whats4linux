package gtkui

// "New call link" of the Calls tab: voice or video, then the link, to be sent
// in a chat or copied.

import (
	"context"
	"log"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type newCallLinkDialog struct {
	h     *Host
	ctx   context.Context
	modal *pollModal

	pages    *gtk.Stack // "choose", "making", "made"
	spinner  *gtk.Spinner
	choices  map[bool]*gtk.Button // by video
	errLabel *gtk.Label
	link     *gtk.Label
	busy     bool
	closed   bool
}

// newCallLink is what "New call link" does; nil where links cannot be made.
func newCallLink(h *Host) func() {
	if callLinkService(h) == nil {
		return nil
	}
	return func() { openNewCallLink(h) }
}

// newCallLinkEntry is the line above the contacts of a new call.
func newCallLinkEntry(h *Host) *gtk.Button {
	line := gtk.NewBox(gtk.OrientationHorizontal, 12)
	line.Append(newIcon(iconGalleryLink, 24, "calls-plus"))
	label := callsLabel(i18n.T("New call link"), "calls-link-label")
	label.SetHExpand(true) // on one line
	line.Append(label)
	b := gtk.NewButton()
	b.AddCSSClass("calls-link")
	b.SetChild(line)
	if run := newCallLink(h); run != nil {
		b.ConnectClicked(run)
	} else {
		b.SetTooltipText(i18n.T("Call links are unavailable on this device"))
		b.SetSensitive(false)
	}
	return b
}

func openNewCallLink(h *Host) *newCallLinkDialog {
	ctx, stop := context.WithCancel(callCtx(h))
	d := &newCallLinkDialog{h: h, ctx: ctx}
	st := callLinkStateOf(h)
	d.modal = pollShowModal(h, "contact-share-scrim", d.build(), func() {
		d.closed = true
		stop()
		st.modal = nil
	})
	if d.modal == nil {
		stop()
		return nil
	}
	st.modal = d.modal
	d.choices[false].GrabFocus()
	return d
}

func (d *newCallLinkDialog) build() gtk.Widgetter {
	choose := gtk.NewBox(gtk.OrientationVertical, 4)
	choose.Append(callsLabel(i18n.T("Anyone with the link can join the call."), "call-link-note"))
	d.choices = map[bool]*gtk.Button{
		false: communityShortcut(callLinkKind(false), iconChatPhone, false, func() { d.create(false) }),
		true:  communityShortcut(callLinkKind(true), callVideoIcon, false, func() { d.create(true) }),
	}
	choose.Append(d.choices[false])
	choose.Append(d.choices[true])

	made := gtk.NewBox(gtk.OrientationVertical, 4)
	d.link = infoLabel("", "call-link-url")
	made.Append(d.link)
	made.Append(communityShortcut(i18n.T("Send link in a chat"), iconMsgForward, false, d.send))
	made.Append(communityShortcut(i18n.T("Copy link"), iconMsgCopy, false, func() {
		d.link.Clipboard().SetText(d.link.Text())
		d.h.Toast(i18n.T("Link copied"))
	}))
	made.Append(communityShortcut(i18n.T("Join call"), iconChatPhone, false, func() {
		if !callCanStart(d.h) {
			return // the link is only here
		}
		d.modal.close()
		openCallLink(d.h, d.link.Text())
	}))

	var making *gtk.Box
	making, d.spinner = callLinkWait(i18n.T("Making the link…"))
	d.pages = gtk.NewStack()
	d.pages.AddCSSClass("call-link-pages")
	d.pages.SetVhomogeneous(false)
	d.pages.AddNamed(choose, "choose")
	d.pages.AddNamed(making, "making")
	d.pages.AddNamed(made, "made")
	d.errLabel = callsLabel("", "contact-share-error")
	d.errLabel.SetVisible(false)

	card := callLinkCard(i18n.T("New call link"), func() { d.modal.close() })
	card.Append(d.pages)
	card.Append(d.errLabel)
	return card
}

func (d *newCallLinkDialog) show(page string) {
	d.pages.SetVisibleChildName(page)
	d.spinner.SetSpinning(page == "making")
}

func (d *newCallLinkDialog) create(video bool) {
	if d.busy || d.closed {
		return
	}
	d.busy = true
	d.errLabel.SetVisible(false)
	d.show("making")
	ls := callLinkService(d.h)
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, callLinkTimeout)
		url, err := ls.CreateCallLink(ctx, video)
		cancel()
		hostPost(d.h)(func() { d.created(url, err) })
	}()
}

func (d *newCallLinkDialog) created(url string, err error) {
	d.busy = false
	if d.closed {
		return
	}
	if err != nil {
		log.Printf("call: make a call link: %v", err)
		text := callLinkProblem(err, i18n.T("Couldn't make a call link"))
		d.errLabel.SetText(text)
		d.errLabel.SetVisible(true)
		callA11yAnnounce(d.errLabel, text)
		d.show("choose")
		return
	}
	d.link.SetText(url)
	d.show("made")
}

// send lets the user choose the chats; only one dialog can be open.
func (d *newCallLinkDialog) send() {
	d.modal.close()
	showForwardPicker(d.h, model.Chat{}, model.Message{}, nil, d.link.Text(), nil)
}
