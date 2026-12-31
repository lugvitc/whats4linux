package gtkui

// The dialog behind a call link: what kind of call it is, who made it and
// whether somebody has to let us in. WhatsApp is asked when the user has
// clicked the link; nothing is joined, and no camera opens, before they say so
// here.

import (
	"context"
	"errors"
	"log"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// callLinkChars keeps a long name from making the dialog wide.
const callLinkChars = 38

type callLinkDialog struct {
	h     *Host
	url   string
	gen   uint64 // callCtl.gen when it opened: the account
	ctx   context.Context
	modal *pollModal

	pages    *gtk.Stack // "loading", "ready", "failed"
	spinner  *gtk.Spinner
	kind     *gtk.Label
	icons    map[bool]*gtk.DrawingArea // by video
	creator  *gtk.Label
	approval *gtk.Label
	camera   *settingsToggle
	problem  *gtk.Label // on the page "failed"
	errLabel *gtk.Label // why joining failed
	join     *gtk.Button
	cancel   *gtk.Button

	info   *model.CallLinkInfo // nil: not known
	busy   bool                // a question to WhatsApp runs
	closed bool
}

func showCallLinkDialog(h *Host, url string) *callLinkDialog {
	if !callCanStart(h) {
		return nil
	}
	ctx, stop := context.WithCancel(callCtx(h))
	d := &callLinkDialog{h: h, url: url, gen: callCtlOf(h).gen, ctx: ctx}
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
	d.cancel.GrabFocus() // a key pressed too early joins nothing
	d.look()
	return d
}

func (d *callLinkDialog) build() gtk.Widgetter {
	d.pages = gtk.NewStack()
	d.pages.AddCSSClass("call-link-pages")
	var loading *gtk.Box
	loading, d.spinner = callLinkWait(i18n.T("Checking the link…"))
	d.pages.AddNamed(loading, "loading")
	d.pages.AddNamed(d.buildReady(), "ready")
	d.problem = callsLabel("", "call-link-problem")
	d.problem.SetVAlign(gtk.AlignCenter)
	d.problem.SetXAlign(0.5)
	d.problem.SetJustify(gtk.JustifyCenter)
	d.problem.SetMaxWidthChars(callLinkChars)
	d.pages.AddNamed(d.problem, "failed")

	d.errLabel = callsLabel("", "contact-share-error")
	d.errLabel.SetVisible(false)

	d.cancel = gtk.NewButtonWithLabel(i18n.T("Cancel"))
	d.cancel.AddCSSClass("poll-dialog-cancel")
	d.cancel.SetHExpand(true) // the line above the buttons goes all the way
	d.cancel.SetHAlign(gtk.AlignEnd)
	d.cancel.ConnectClicked(func() { d.modal.close() })
	d.join = gtk.NewButtonWithLabel("")
	d.join.AddCSSClass("poll-dialog-send")
	d.join.ConnectClicked(func() {
		if d.info == nil {
			d.look()
		} else {
			d.submit()
		}
	})
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("forward-footer")
	footer.Append(d.cancel)
	footer.Append(d.join)

	card := callLinkCard(i18n.T("Join call"), func() { d.modal.close() })
	card.Append(d.pages)
	card.Append(d.errLabel)
	card.Append(footer)
	return card
}

// callLinkCard is a dialog with a title and a close button.
func callLinkCard(title string, dismiss func()) *gtk.Box {
	card := pollNewDialogBox()
	card.AddCSSClass("contact-share")
	card.AddCSSClass("call-link-dialog")
	pollA11yLabel(card, title)
	card.SetSizeRequest(400, -1)
	card.Append(composerDialogHeader(title, dismiss))
	return card
}

// callLinkWait is a page for the time in which WhatsApp is asked.
func callLinkWait(text string) (*gtk.Box, *gtk.Spinner) {
	s := gtk.NewSpinner()
	s.AddCSSClass("contact-share-spinner")
	s.SetSizeRequest(24, 24)
	s.SetHAlign(gtk.AlignCenter)
	page := gtk.NewBox(gtk.OrientationVertical, 8)
	page.SetVAlign(gtk.AlignCenter)
	page.Append(s)
	label := callsLabel(text, "call-link-note")
	label.SetXAlign(0.5)
	page.Append(label)
	return page, s
}

func (d *callLinkDialog) buildReady() gtk.Widgetter {
	page := gtk.NewBox(gtk.OrientationVertical, 12)
	page.SetVAlign(gtk.AlignCenter)
	head := gtk.NewBox(gtk.OrientationHorizontal, 14)
	d.icons = map[bool]*gtk.DrawingArea{false: newIcon(iconChatPhone, 24, "call-link-icon"), true: newIcon(callVideoIcon, 24, "call-link-icon")}
	head.Append(d.icons[false])
	head.Append(d.icons[true])
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetVAlign(gtk.AlignCenter)
	d.kind = callsLabel("", "call-link-kind")
	d.creator = callsLabel("", "call-link-note")
	d.creator.SetWrapMode(pango.WrapWordChar)
	d.creator.SetLines(2) // the name is whatever its owner likes
	d.creator.SetMaxWidthChars(callLinkChars)
	d.creator.SetEllipsize(pango.EllipsizeEnd)
	text.Append(d.kind)
	text.Append(d.creator)
	head.Append(text)
	page.Append(head)
	d.approval = callsLabel(i18n.T("Somebody in the call has to let you in."), "call-link-note")
	d.approval.SetVisible(false) // until we know, like the camera
	page.Append(d.approval)
	d.camera = newSettingsToggle(i18n.T("Turn my camera on"), "", false, nil)
	d.camera.root.SetVisible(false)
	page.Append(d.camera.root)
	return page
}

// look asks what the link is, again after a failure.
func (d *callLinkDialog) look() {
	if d.busy || d.closed {
		return
	}
	d.busy = true
	d.render()
	ls := callLinkService(d.h)
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, callLinkTimeout)
		info, err := ls.CallLinkInfo(ctx, d.url)
		cancel()
		hostPost(d.h)(func() { d.looked(info, err) })
	}()
}

func (d *callLinkDialog) looked(info model.CallLinkInfo, err error) {
	d.busy = false
	if d.closed {
		return
	}
	if err != nil {
		log.Printf("call: look at a call link: %v", err)
		d.problem.SetText(callLinkProblem(err, i18n.T("Couldn't check the call link")))
		callA11yAnnounce(d.problem, d.problem.Text())
		if errors.Is(err, model.ErrCallLinkInvalid) { // it does not come back
			d.join.SetVisible(false)
			d.cancel.SetLabel(i18n.T("Close"))
		}
		d.render()
		return
	}
	d.info = &info
	d.kind.SetText(callLinkKind(info.Video))
	d.icons[true].SetVisible(info.Video)
	d.icons[false].SetVisible(!info.Video)
	d.creator.SetText(i18n.Tf("Link from %s", info.Creator))
	d.creator.SetVisible(info.Creator != "")
	d.approval.SetVisible(info.Approval)
	d.camera.root.SetVisible(info.Video && callVideoService(d.h) != nil)
	d.render()
	said := []string{d.kind.Text()}
	for _, l := range []*gtk.Label{d.creator, d.approval} {
		if l.Visible() {
			said = append(said, l.Text())
		}
	}
	callA11yAnnounce(d.pages, joinNonEmpty(", ", said...))
}

func callLinkKind(video bool) string {
	if video {
		return i18n.T("Video call")
	}
	return i18n.T("Voice call")
}

func (d *callLinkDialog) render() {
	page := "ready"
	switch {
	case d.info == nil && d.busy:
		page = "loading"
	case d.info == nil:
		page = "failed"
	}
	d.pages.SetVisibleChildName(page)
	d.spinner.SetSpinning(page == "loading")
	switch {
	case page == "failed":
		d.join.SetLabel(i18n.T("Try again"))
	case page == "ready" && d.busy:
		d.join.SetLabel(i18n.T("Joining…"))
	default:
		d.join.SetLabel(i18n.T("Join"))
	}
	d.join.SetSensitive(!d.busy)
	d.camera.SetBusy(d.busy)
}

// submit joins the call. The dialog stays until WhatsApp has answered; closing
// it meanwhile calls it off.
func (d *callLinkDialog) submit() {
	if d.busy || d.closed {
		return
	}
	ctl := callCtlOf(d.h)
	if ctl.placing || callInProgress(ctl.call) { // it began while the dialog was open
		d.fail(i18n.T("A call is already in progress"))
		return
	}
	camera := d.info.Video && d.camera.sw.Active()
	d.busy, ctl.placing = true, true
	d.errLabel.SetVisible(false)
	d.render()
	ls := callLinkService(d.h)
	go func() {
		ctx, cancel := context.WithTimeout(d.ctx, callLinkTimeout)
		err := ls.JoinCallLink(ctx, d.url)
		cancel()
		hostPost(d.h)(func() {
			d.busy = false
			if d.gen != ctl.gen {
				return // logged out, which ends every call
			}
			ctl.placing = false
			d.joined(err, camera)
		})
	}()
}

func (d *callLinkDialog) joined(err error, camera bool) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("call: join by a link: %v", err)
	}
	switch {
	case d.closed && err == nil: // called off too late
		if cs := callService(d.h); cs != nil {
			go func() {
				if err := cs.HangUp(); err != nil {
					log.Printf("call: call off joining by a link: %v", err)
				}
			}()
		}
	case d.closed:
	case err != nil:
		d.fail(callLinkProblem(err, i18n.T("Couldn't join the call")))
	default:
		d.modal.close()
		if camera {
			callCtlOf(d.h).wishCamera()
		}
	}
}

func (d *callLinkDialog) fail(text string) {
	d.errLabel.SetText(text)
	d.errLabel.SetVisible(true)
	callA11yAnnounce(d.errLabel, text)
	d.render()
}
