package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The message info side panel (WhatsApp Web "Message info"): the message
// as a bubble, then who read, played, received or was sent it, with
// times. Groups list members with avatars per section; direct chats show
// "Read" and "Delivered" rows. It refreshes on receipts and status
// changes of the message and closes when the message goes away.

// msgInfoPanelID is the side panel ID of the message info panel.
const msgInfoPanelID = "msginfo"

// msgInfoLoadTimeout bounds one MessageInfoOf call.
const msgInfoLoadTimeout = 15 * time.Second

// msgInfoRefreshMS debounces refreshes after receipt events.
const msgInfoRefreshMS = 300

// msgInfoAvatar is the recipient avatar size.
const msgInfoAvatar = 40

// registerMessageInfoEvents routes the events the panel and the delete
// dialog follow.
func registerMessageInfoEvents() {
	for _, t := range []model.EventType{model.EventReceipt, model.EventMessageStatus,
		model.EventMessageRemoved, model.EventMessageDeleted} {
		registerEventHandler(t, "m3-menu", onMessageMenuEvent)
	}
}

// onMessageMenuEvent dispatches an event to the open dialog and panel.
func onMessageMenuEvent(h *Host, ev model.Event) {
	onDialogEvent(h, ev)
	p := menuStateOf(h).info
	if p == nil || p.closed {
		return
	}
	switch {
	case infoClosedBy(ev, p.chatID, p.msgID):
		h.CloseSidePanel(msgInfoPanelID)
	case infoNeedsRefresh(ev, p.chatID, p.msgID):
		if ev.Type == model.EventMessageStatus && ev.NewStatus > p.status {
			p.setStatus(ev.NewStatus)
		}
		p.scheduleRefresh()
	}
}

// infoNeedsRefresh reports whether ev changes the delivery report of
// message msgID of chatID (a receipt or a status change of it).
func infoNeedsRefresh(ev model.Event, chatID, msgID string) bool {
	if ev.Type != model.EventReceipt && ev.Type != model.EventMessageStatus {
		return false
	}
	return chatID != "" && ev.ChatID == chatID && slices.Contains(ev.MessageIDs, msgID)
}

// infoClosedBy reports whether ev removes message msgID of chatID (deleted
// for me or for everyone), which closes its info panel.
func infoClosedBy(ev model.Event, chatID, msgID string) bool {
	if ev.Type != model.EventMessageRemoved && ev.Type != model.EventMessageDeleted {
		return false
	}
	return chatID != "" && ev.ChatID == chatID && slices.Contains(ev.MessageIDs, msgID)
}

// msgInfoPanel is one open message info panel. Main thread only.
type msgInfoPanel struct {
	h      *Host
	chat   model.Chat
	chatID string
	msgID  string
	msg    model.Message
	status model.MessageStatus // the preview's ticks

	ctx     context.Context // cancelled on close
	cancel  context.CancelFunc
	avatars *Context
	gen     int
	loading bool
	loaded  bool
	closed  bool
	refresh coreglib.SourceHandle // pending debounced refresh (0 = none)
	info    *model.MessageInfo

	root     *gtk.Box
	ticks    *gtk.DrawingArea
	stack    *gtk.Stack // "loading", "error", "info"
	spinner  *gtk.Spinner
	sections *gtk.Box
	empty    *gtk.Label
}

// openMessageInfo opens the info panel of m (replacing an open side
// panel). It returns nil without a backend that reports delivery.
func openMessageInfo(h *Host, chat model.Chat, m model.Message) *msgInfoPanel {
	if h == nil || messageActionsOf(h) == nil || m.ID == "" {
		return nil
	}
	if m.ChatID == "" {
		m.ChatID = chat.ID
	}
	if chat.ID == "" {
		chat.ID = m.ChatID
	}
	ctx, cancel := context.WithCancel(ctxOf(h.c))
	p := &msgInfoPanel{h: h, chat: chat, chatID: m.ChatID, msgID: m.ID, msg: m, status: m.Status, ctx: ctx, cancel: cancel}
	p.avatars = limitedAvatarContext(h.c, ctx)
	p.build()
	h.OpenSidePanel(SidePanel{ID: msgInfoPanelID, Title: "Message info", Body: p.root, OnClose: p.close})
	menuStateOf(h).info = p
	p.load(false)
	return p
}

func (p *msgInfoPanel) build() {
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("msginfo")
	p.root.Append(p.buildPreview())

	p.sections = gtk.NewBox(gtk.OrientationVertical, 0)
	p.sections.AddCSSClass("msginfo-sections")
	p.empty = gtk.NewLabel(i18n.T("No delivery reports yet"))
	p.empty.AddCSSClass("msginfo-empty")
	p.empty.SetVisible(false)
	info := gtk.NewBox(gtk.OrientationVertical, 0)
	info.Append(p.sections)
	info.Append(p.empty)

	p.spinner = gtk.NewSpinner()
	p.spinner.AddCSSClass("msginfo-spinner")
	p.spinner.SetSizeRequest(32, 32)
	p.spinner.SetHAlign(gtk.AlignCenter)
	p.spinner.SetMarginTop(24)

	errLabel := gtk.NewLabel(i18n.T("Couldn't load message info"))
	errLabel.AddCSSClass("msginfo-error")
	retry := gtk.NewButtonWithLabel(i18n.T("Retry"))
	retry.AddCSSClass("msginfo-retry")
	retry.SetHAlign(gtk.AlignCenter)
	retry.ConnectClicked(func() { p.load(false) })
	errBox := gtk.NewBox(gtk.OrientationVertical, 12)
	errBox.SetMarginTop(24)
	errBox.Append(errLabel)
	errBox.Append(retry)

	p.stack = gtk.NewStack()
	p.stack.SetVExpand(true)
	p.stack.SetVAlign(gtk.AlignStart)
	p.stack.AddNamed(p.spinner, "loading")
	p.stack.AddNamed(errBox, "error")
	p.stack.AddNamed(info, "info")
	p.root.Append(p.stack)
}

// buildPreview is the message as an outgoing bubble on the wallpaper.
func (p *msgInfoPanel) buildPreview() gtk.Widgetter {
	m := p.msg
	text, spans, phLen := view.BubbleRichWithNames(m, p.h.Name)
	label := gtk.NewLabel("")
	label.AddCSSClass("bubble-text")
	label.SetXAlign(0)
	label.SetYAlign(0)
	label.SetWrap(true)
	label.SetWrapMode(pango.WrapWordChar)
	label.SetSelectable(true)
	label.SetHAlign(gtk.AlignFill)
	setRichText(label, text, spans, textStyle{dark: p.dark(), phLen: phLen, noHyphens: true})

	timeLabel := gtk.NewLabel(view.MessageTime(m.At.Local()))
	timeLabel.AddCSSClass("bubble-meta")
	p.ticks = gtk.NewDrawingArea()
	p.ticks.AddCSSClass("msg-ticks")
	p.ticks.SetContentWidth(16)
	p.ticks.SetContentHeight(15)
	p.ticks.SetVAlign(gtk.AlignCenter)
	p.ticks.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		drawStatusIcon(cr, p.status, w, h, widgetRGBA(da))
	})
	p.setStatus(p.status)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 4)
	footer.AddCSSClass("bubble-footer")
	footer.SetVAlign(gtk.AlignEnd)
	if m.Edited {
		footer.Append(infoLabelOf(i18n.T("Edited"), "bubble-meta"))
	}
	footer.Append(timeLabel)
	footer.Append(p.ticks)

	body := newBubbleBody()
	body.Append(label)
	body.Append(footer)
	bubble := gtk.NewBox(gtk.OrientationVertical, 0)
	bubble.AddCSSClass("bubble")
	bubble.AddCSSClass("out")
	bubble.AddCSSClass("first")
	bubble.SetHExpand(false)
	bubble.Append(body)

	row := newRowContainer(2 * bubbleMargin)
	row.AddCSSClass("msginfo-bubble-row")
	content := gtk.NewBox(gtk.OrientationHorizontal, 0)
	content.SetHAlign(gtk.AlignEnd)
	bubble.SetMarginEnd(bubbleMargin)
	bubble.SetMarginStart(bubbleMargin)
	content.Append(bubble)
	row.Append(content)

	preview := gtk.NewBox(gtk.OrientationVertical, 0)
	preview.AddCSSClass("msginfo-preview")
	preview.Append(row)
	return preview
}

// setStatus shows st on the preview's ticks (blue once read or played).
func (p *msgInfoPanel) setStatus(st model.MessageStatus) {
	p.status = st
	setClass(&p.ticks.Widget, "read", st == model.StatusRead || st == model.StatusPlayed)
	setClass(&p.ticks.Widget, "failed", st == model.StatusFailed)
	p.ticks.QueueDraw()
}

// load fetches the report off the main thread. silent keeps the shown
// report while reloading (events).
func (p *msgInfoPanel) load(silent bool) {
	if p.closed {
		return
	}
	ma := messageActionsOf(p.h)
	if ma == nil || p.h.c.Post == nil {
		p.show("error")
		return
	}
	p.gen++
	gen := p.gen
	if !silent || !p.loaded {
		p.show("loading")
	}
	p.loading = true
	post, chatID, msgID := p.h.c.Post, p.chatID, p.msgID
	ctx, cancel := context.WithTimeout(p.ctx, msgInfoLoadTimeout)
	go func() {
		defer cancel()
		info, err := ma.MessageInfoOf(ctx, chatID, msgID)
		post(func() { p.loadResult(gen, info, err) })
	}()
}

// loadResult applies a finished load (main thread).
func (p *msgInfoPanel) loadResult(gen int, info model.MessageInfo, err error) {
	if p.closed || gen != p.gen {
		return
	}
	p.loading = false
	if err != nil {
		if errors.Is(err, context.Canceled) && p.ctx.Err() != nil {
			return
		}
		log.Printf("message info %s/%s: %v", p.chatID, p.msgID, err)
		if !p.loaded {
			p.show("error")
		}
		return
	}
	if info.ChatID == "" {
		info.ChatID = p.chatID
	}
	p.info = &info
	p.loaded = true
	if info.Status > p.status {
		p.setStatus(info.Status)
	}
	p.render()
	p.show("info")
}

// show switches the status stack; the spinner runs only while shown.
func (p *msgInfoPanel) show(name string) {
	p.stack.SetVisibleChildName(name)
	if name == "loading" {
		p.spinner.Start()
	} else {
		p.spinner.Stop()
	}
}

// scheduleRefresh reloads silently after msgInfoRefreshMS (coalesced).
func (p *msgInfoPanel) scheduleRefresh() {
	if p.closed || p.refresh != 0 {
		return
	}
	p.refresh = coreglib.TimeoutAdd(msgInfoRefreshMS, func() bool {
		p.refresh = 0
		p.load(true)
		return false
	})
}

// close runs once when the side panel closes.
func (p *msgInfoPanel) close() {
	if p.closed {
		return
	}
	p.closed = true
	p.cancel()
	p.spinner.Stop()
	if p.refresh != 0 {
		coreglib.SourceRemove(p.refresh)
		p.refresh = 0
	}
	if st := menuStateOf(p.h); st.info == p {
		st.info = nil
	}
}

// render rebuilds the sections from p.info.
func (p *msgInfoPanel) render() {
	for c := p.sections.FirstChild(); c != nil; c = p.sections.FirstChild() {
		p.sections.Remove(c)
	}
	secs := view.ReceiptSections(*p.info)
	p.empty.SetVisible(len(secs) == 0)
	group := strings.HasSuffix(p.info.ChatID, "@g.us")
	now := hostNow(p.h).Local()
	for _, sec := range secs {
		if group {
			p.sections.Append(p.groupSection(sec, now))
		} else {
			p.sections.Append(p.directSection(sec, now))
		}
	}
}

// sectionStatus is the tick icon of a section.
func sectionStatus(title string) model.MessageStatus {
	switch title {
	case view.TitleReadBy, view.TitleRead:
		return model.StatusRead
	case view.TitlePlayedBy, view.TitlePlayed:
		return model.StatusPlayed
	case view.TitleDeliveredTo, view.TitleDelivered:
		return model.StatusDelivered
	}
	return model.StatusSent
}

// sectionHeader is a tick icon and the section title.
func sectionHeader(sec view.ReceiptSection) *gtk.Box {
	st := sectionStatus(sec.Title)
	ticks := gtk.NewDrawingArea()
	ticks.AddCSSClass("msg-ticks")
	ticks.AddCSSClass("msginfo-ticks")
	ticks.SetContentWidth(18)
	ticks.SetContentHeight(17)
	ticks.SetVAlign(gtk.AlignCenter)
	setClass(&ticks.Widget, "read", st == model.StatusRead || st == model.StatusPlayed)
	ticks.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		drawStatusIcon(cr, st, w, h, widgetRGBA(da))
	})
	head := gtk.NewBox(gtk.OrientationHorizontal, 10)
	head.AddCSSClass("msginfo-section-header")
	head.Append(ticks)
	head.Append(infoLabelOf(i18n.T(sec.Title), "msginfo-section-title"))
	return head
}

// groupSection is a titled list of recipients with avatars and times.
func (p *msgInfoPanel) groupSection(sec view.ReceiptSection, now time.Time) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("msginfo-section")
	box.Append(sectionHeader(sec))
	for _, r := range sec.Rows {
		name := r.Name
		if name == "" {
			name, _ = view.QuoteSender(model.Quote{SenderID: r.JID}, p.h.Name)
		}
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.AddCSSClass("msginfo-recipient")
		row.Append(NewAvatar(p.avatars, r.JID, name, msgInfoAvatar).Root)
		text := gtk.NewBox(gtk.OrientationVertical, 2)
		text.SetHExpand(true)
		text.SetVAlign(gtk.AlignCenter)
		title := infoLabelOf(name, "msginfo-name")
		title.SetEllipsize(pango.EllipsizeEnd)
		text.Append(title)
		if t := view.RecipientTime(sec.Title, r); !t.IsZero() {
			text.Append(infoLabelOf(view.ReceiptTime(t.Local(), now), "msginfo-time"))
		}
		row.Append(text)
		box.Append(row)
	}
	return box
}

// directSection is one "Read" / "Delivered" row of a direct chat: the
// section header with the peer's time under it.
func (p *msgInfoPanel) directSection(sec view.ReceiptSection, now time.Time) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 4)
	box.AddCSSClass("msginfo-section")
	box.AddCSSClass("direct")
	box.Append(sectionHeader(sec))
	var t time.Time
	if len(sec.Rows) > 0 {
		t = view.RecipientTime(sec.Title, sec.Rows[0])
	}
	if !t.IsZero() {
		lbl := infoLabelOf(view.ReceiptTime(t.Local(), now), "msginfo-time")
		lbl.AddCSSClass("direct")
		box.Append(lbl)
	}
	return box
}

// infoLabelOf is a left-aligned label with class.
func infoLabelOf(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetXAlign(0)
	return l
}

// widgetRGBA is the widget's CSS colour as cairo RGBA.
func widgetRGBA(w *gtk.DrawingArea) [4]float64 {
	fg := w.Color()
	return [4]float64{float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha())}
}

func (p *msgInfoPanel) dark() bool { return p.h.c != nil && p.h.c.Dark != nil && p.h.c.Dark() }
