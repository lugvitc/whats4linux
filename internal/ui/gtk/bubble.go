package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Horizontal geometry copied from MessageItem.tsx: bubbles have "mx-5"
// (20px each side); group received bubbles have a 28px sender avatar column
// with "ml-3" (12px) and the bubble "ml-2 mr-5".
const (
	bubbleMargin       = 20
	senderAvatarSize   = 28
	senderAvatarMargin = 12
	senderAvatarIcon   = 20 // [&_svg]:w-5
	senderBubbleGap    = 8
)

// timelineRow renders one timeline row: a date separator or a message bubble.
// Instances are recycled by the list view; bind re-targets them.
type timelineRow struct {
	c    *Context
	root *gtk.Box // stack of the two variants
	key  string

	// separator
	sep      *gtk.Box
	sepLabel *gtk.Label

	// message
	row          *gtk.Box // custom row layout (65% cap)
	content      *gtk.Box // [avatar column] bubble
	avatarSlot   *gtk.Box
	avatar       *senderAvatar
	bubble       *gtk.Box
	sender       *gtk.Label
	forwarded    *gtk.Box
	text         *gtk.Label
	edited       *gtk.Label
	time         *gtk.Label
	ticks        *gtk.DrawingArea
	status       model.MessageStatus
	senderMarkup string
}

func newTimelineRow(c *Context) *timelineRow {
	w := &timelineRow{c: c}
	w.root = gtk.NewBox(gtk.OrientationVertical, 0)
	w.root.AddCSSClass("timeline-row")

	// Date separator (MessageList.tsx DateSeparator).
	w.sepLabel = gtk.NewLabel("")
	w.sepLabel.AddCSSClass("date-pill")
	w.sepLabel.SetHAlign(gtk.AlignCenter)
	w.sep = gtk.NewBox(gtk.OrientationVertical, 0)
	w.sep.AddCSSClass("date-separator")
	w.sep.Append(w.sepLabel)
	w.root.Append(w.sep)

	// Message bubble (MessageItem.tsx).
	w.sender = gtk.NewLabel("")
	w.sender.AddCSSClass("bubble-sender")
	w.sender.SetXAlign(0)
	w.sender.SetEllipsize(pango.EllipsizeEnd)

	w.text = gtk.NewLabel("")
	w.text.AddCSSClass("bubble-text")
	w.text.SetXAlign(0)
	w.text.SetYAlign(0)
	w.text.SetWrap(true)
	w.text.SetWrapMode(pango.WrapWordChar)
	w.text.SetSelectable(true)
	w.text.SetHAlign(gtk.AlignFill)
	// Breaking inside long words (URLs) must not add hyphens, like the web
	// UI's break-words.
	attrs := pango.NewAttrList()
	attrs.Insert(pango.NewAttrInsertHyphens(false))
	w.text.SetAttributes(attrs)

	w.edited = gtk.NewLabel("Edited")
	w.edited.AddCSSClass("bubble-meta")
	w.time = gtk.NewLabel("")
	w.time.AddCSSClass("bubble-meta")
	w.ticks = gtk.NewDrawingArea()
	w.ticks.AddCSSClass("msg-ticks")
	w.ticks.SetContentWidth(16)
	w.ticks.SetContentHeight(15)
	w.ticks.SetVAlign(gtk.AlignCenter)
	w.ticks.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		fg := da.Color()
		drawStatusIcon(cr, w.status, width, height,
			[4]float64{float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha())})
	})
	footer := gtk.NewBox(gtk.OrientationHorizontal, 4)
	footer.AddCSSClass("bubble-footer")
	footer.SetVAlign(gtk.AlignEnd)
	footer.Append(w.edited)
	footer.Append(w.time)
	footer.Append(w.ticks)

	body := newBubbleBody()
	body.Append(w.text)
	body.Append(footer)

	w.bubble = gtk.NewBox(gtk.OrientationVertical, 0)
	w.bubble.AddCSSClass("bubble")
	w.bubble.SetHExpand(false)
	fwdLabel := gtk.NewLabel("Forwarded")
	w.forwarded = gtk.NewBox(gtk.OrientationHorizontal, 4)
	w.forwarded.AddCSSClass("bubble-forwarded")
	w.forwarded.Append(newIcon(iconChatForwarded, 16, ""))
	w.forwarded.Append(fwdLabel)

	w.bubble.Append(w.sender)
	w.bubble.Append(w.forwarded)
	w.bubble.Append(body)

	w.avatarSlot = gtk.NewBox(gtk.OrientationVertical, 0)
	w.avatarSlot.SetSizeRequest(senderAvatarSize, senderAvatarSize)
	w.avatarSlot.SetVAlign(gtk.AlignStart)
	w.avatarSlot.SetMarginStart(senderAvatarMargin)

	w.content = gtk.NewBox(gtk.OrientationHorizontal, 0)
	w.content.Append(w.avatarSlot)
	w.content.Append(w.bubble)

	w.row = newRowContainer(2 * bubbleMargin)
	w.row.AddCSSClass("message-row")
	w.row.Append(w.content)
	w.root.Append(w.row)
	return w
}

// bind shows r. isGroup selects the group layout (sender names, avatars).
func (w *timelineRow) bind(r view.Row, isGroup bool) {
	w.key = r.Key
	if r.Kind == view.RowSeparator || r.Msg == nil {
		w.row.SetVisible(false)
		w.sep.SetVisible(true)
		w.sepLabel.SetText(r.Label)
		return
	}
	w.sep.SetVisible(false)
	w.row.SetVisible(true)
	m := r.Msg

	setClass(&w.row.Widget, "first-in-group", r.FirstInGroup)
	setClass(&w.bubble.Widget, "out", m.FromMe)
	setClass(&w.bubble.Widget, "in", !m.FromMe)
	setClass(&w.bubble.Widget, "first", r.FirstInGroup)

	if m.FromMe {
		w.content.SetHAlign(gtk.AlignEnd)
	} else {
		w.content.SetHAlign(gtk.AlignStart)
	}

	// Group received: avatar column (avatar on the first of a run, spacer
	// after), sender name on the first bubble.
	groupIn := isGroup && !m.FromMe
	w.avatarSlot.SetVisible(groupIn)
	if groupIn {
		w.bubble.SetMarginStart(senderBubbleGap)
		setRowExtra(w.row, senderAvatarMargin+senderAvatarSize+senderBubbleGap+bubbleMargin)
		w.showSenderAvatar(r.FirstInGroup, m.SenderID)
	} else {
		w.bubble.SetMarginStart(bubbleMargin)
		setRowExtra(w.row, 2*bubbleMargin)
	}
	w.bubble.SetMarginEnd(bubbleMargin)

	showSender := groupIn && r.FirstInGroup
	w.sender.SetVisible(showSender)
	if showSender {
		markup := senderMarkup(m.SenderName, m.SenderID)
		if markup != w.senderMarkup {
			w.senderMarkup = markup
			w.sender.SetMarkup(markup)
		}
	}

	w.forwarded.SetVisible(m.Forwarded)

	if ph := view.Placeholder(m.Kind, m.FileName); ph != "" {
		w.text.SetMarkup(placeholderMarkup(ph, m.Text))
	} else {
		w.text.SetText(m.Text)
	}

	w.edited.SetVisible(m.Edited)
	w.time.SetText(view.MessageTime(m.At))
	w.ticks.SetVisible(m.FromMe)
	if m.FromMe {
		setClass(&w.ticks.Widget, "read", m.Status == model.StatusRead)
		if w.status != m.Status {
			w.status = m.Status
			w.ticks.QueueDraw()
		}
	}
}

func (w *timelineRow) showSenderAvatar(first bool, id string) {
	if !first {
		if w.avatar != nil {
			w.avatar.root.SetVisible(false)
		}
		return
	}
	if w.avatar == nil {
		w.avatar = newSenderAvatar(w.c)
		w.avatarSlot.Append(w.avatar.root)
	}
	w.avatar.set(id)
	w.avatar.root.SetVisible(true)
}

// senderMarkup is the group sender line: the name in the sender's profile
// color (view.SenderColor, the web UI's GetProfileColor), same in both themes.
func senderMarkup(name, id string) string {
	if name == "" {
		name = "~ Unknown"
	}
	return `<span foreground="` + view.SenderColor(id) + `">` + glib.MarkupEscapeText(name) + `</span>`
}

// placeholderMarkup renders a non-text kind as an italic, muted first line,
// followed by the caption (if any) in normal style.
func placeholderMarkup(ph, caption string) string {
	s := `<span style="italic" alpha="60%">` + glib.MarkupEscapeText(ph) + `</span>`
	if caption != "" {
		s += "\n" + glib.MarkupEscapeText(caption)
	}
	return s
}
