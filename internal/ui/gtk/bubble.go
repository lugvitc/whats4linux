package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/cairo"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The sender gap has room for the 8px tail and 4px of clear space.
const (
	bubbleMargin       = 20
	senderAvatarSize   = 28
	senderAvatarMargin = bubbleMargin
	senderBubbleGap    = 12
	announcementWidth  = 480 // every bubble of an announcement group, as on WhatsApp Web
	photoRim           = 3   // media.css .bubble.photo
	bubblePadX         = 9   // chat.css .bubble
)

// timelineRow renders one timeline row: a date separator or a message bubble.
// Instances are recycled by the list view; bind re-targets them.
type timelineRow struct {
	messageCheck *gtk.CheckButton
	c            *Context
	root         *gtk.Box // stack of the two variants
	key          string

	// separator
	sep      *gtk.Box
	sepLabel *gtk.Label

	// message
	row         *gtk.Box // custom row layout (65% cap)
	swipe       *replySwipe
	content     *gtk.Box // [avatar column] bubble
	avatarSlot  *gtk.Box
	avatar      *senderAvatar
	bubble      *gtk.Box
	body        *gtk.Box
	footer      *gtk.Box
	metaParent  *gtk.Box
	tail        *gtk.DrawingArea
	voiceAvatar *gtk.Overlay
	placeholder *mediaIcon
	sender      *gtk.Label
	forwarded   *gtk.Box
	fwdLabel    *gtk.Label
	text        *gtk.Label
	edited      *gtk.Label
	star        *gtk.DrawingArea // starred (meta row)
	time        *gtk.Label
	ticks       *gtk.DrawingArea
	status      model.MessageStatus
	senderShown string // "name\x00id" the sender label shows
	senderDark  bool
	spans       []view.AttrSpan
	menuLinks   string        // links in the text's context menu, "\x00"-joined
	names       view.NameFunc // sender and mention names

	// Extensions (nil when none is registered: the M2 row).
	parts       *rowParts             // bubble parts by slot
	menu        *rowMenu              // message-menu triggers
	chat        func() model.Chat     // the open chat (BubbleBinding.Chat)
	highlighted func(key string) bool // JumpToMessage highlight
	msg         *model.Message        // bound message (nil: separator)
	bubbleWrap  *gtk.Overlay          // bubble + menu chevron and unmeasured tail
	bubbleSide  *gtk.Box              // bubble column + side slot
	system      *gtk.Box              // system/notice pill (registerSystemRow)
	systemShown *model.Message        // message the system pill renders
	systemNames uint64                // names generation the pill was built with
	first       bool                  // bound message starts a sender run

	// Announcement header (community announcement group): avatar + sender
	// name, phone number and role atop every received bubble; built on
	// first need (announcement_meta.go).
	annHeader *gtk.Box
	annAvatar *senderAvatar
	annName   *gtk.Label
	annPhone  *gtk.Label
	annRole   *gtk.Label
	annShown  string // "name\x00id" the header shows
	annDark   bool
}

// statusTicksW × statusTicksH is the delivery indicator at 100% UI scale.
const statusTicksW, statusTicksH = 16, 15

func newStatusTicks(status *model.MessageStatus) *gtk.DrawingArea {
	ticks := gtk.NewDrawingArea()
	ticks.AddCSSClass("msg-ticks")
	// The ticks follow the UI scale like the time beside them.
	followUIScale(ticks, func(percent int) {
		ticks.SetContentWidth(scaleSize(statusTicksW, percent))
		ticks.SetContentHeight(scaleSize(statusTicksH, percent))
	})
	ticks.SetVAlign(gtk.AlignCenter)
	ticks.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		fg := da.Color()
		drawStatusIcon(cr, *status, width, height,
			[4]float64{float64(fg.Red()), float64(fg.Green()), float64(fg.Blue()), float64(fg.Alpha())})
	})
	return ticks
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
	w.senderProfile(w.sender)
	w.sender.SetEllipsize(pango.EllipsizeEnd)

	w.text = gtk.NewLabel("")
	w.text.AddCSSClass("bubble-text")
	w.text.SetXAlign(0)
	w.text.SetYAlign(0)
	w.text.SetWrap(true)
	w.text.SetWrapMode(pango.WrapWordChar)
	w.text.SetSelectable(true)
	w.text.SetHAlign(gtk.AlignFill)
	linkLabel(w.c.host(), w.text, func() []view.AttrSpan { return w.spans }, w.openProfile)

	w.edited = gtk.NewLabel(i18n.T("Edited"))
	w.edited.AddCSSClass("bubble-meta")
	w.time = gtk.NewLabel("")
	w.time.AddCSSClass("bubble-meta")
	w.ticks = newStatusTicks(&w.status)
	click := gtk.NewGestureClick()
	click.SetButton(1)
	click.ConnectReleased(func(n int, _, _ float64) {
		if n != 1 || w.msg == nil || (w.msg.Status != model.StatusFailed && w.msg.Status != model.StatusUnconfirmed) {
			return
		}
		if j := uploadOf(w.c.host(), w.msg.ID); j != nil {
			j.retry()
		} else if a, ok := w.actionCtx(); ok && retryVisible(a) {
			retryFailed(a)
		}
	})
	w.ticks.AddController(click)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 4)
	footer.AddCSSClass("bubble-footer")
	footer.SetVAlign(gtk.AlignEnd)
	w.star = newIcon(iconMsgStar, 12, "bubble-star")
	w.star.SetVAlign(gtk.AlignCenter)
	w.star.SetTooltipText(i18n.T("Starred"))
	footer.Append(w.star)
	footer.Append(w.edited)
	footer.Append(w.time)
	footer.Append(w.ticks)

	body := newBubbleBody()
	body.AddCSSClass("bubble-body")
	body.Append(w.text)
	body.Append(footer)
	w.body, w.footer, w.metaParent = body, footer, body

	w.bubble = gtk.NewBox(gtk.OrientationVertical, 0)
	w.bubble.AddCSSClass("bubble")
	w.bubble.SetHExpand(false)
	w.fwdLabel = gtk.NewLabel(i18n.T("Forwarded"))
	w.forwarded = gtk.NewBox(gtk.OrientationHorizontal, 4)
	w.forwarded.AddCSSClass("bubble-forwarded")
	w.forwarded.Append(newIcon(iconChatForwarded, 16, ""))
	w.forwarded.Append(w.fwdLabel)

	w.parts = newRowParts(c.host(), extensions)
	w.bubble.Append(w.sender)
	w.bubble.Append(w.forwarded)
	appendIf(w.bubble, w.parts.box(SlotQuote))
	appendIf(w.bubble, w.parts.box(SlotContent))
	w.bubble.Append(body)
	appendIf(w.bubble, w.parts.box(SlotBelowText))

	w.avatarSlot = gtk.NewBox(gtk.OrientationVertical, 0)
	w.avatarSlot.SetSizeRequest(senderAvatarSize, senderAvatarSize)
	w.avatarSlot.SetVAlign(gtk.AlignStart)
	w.avatarSlot.SetMarginStart(senderAvatarMargin)

	w.content = gtk.NewBox(gtk.OrientationHorizontal, 0)
	w.content.Append(w.avatarSlot)
	w.content.Append(w.buildBubbleColumn())

	w.row = newRowContainer(2 * bubbleMargin)
	w.row.SetHExpand(true) // Keep the full row beside the selection checkbox.
	w.row.AddCSSClass("message-row")
	w.row.Append(w.content)
	if side := w.parts.box(SlotSide); side != nil && w.bubbleSide != nil {
		setRowSide(w.row, side)
	}
	if slot := w.parts.box(SlotContent); slot != nil {
		setDesignParts(w.row, w.bubbleSide, slot, w.bubble)
	}
	w.root.Append(w.row)
	w.menu = newRowMenu(c.host(), extensions, w.actionCtx)
	if w.menu != nil {
		w.menu.albumItemAt = w.albumItemAt
		w.menu.attach(w.bubbleWrap, w.bubble, w.row, w.text)
		w.installReplySwipe()
	}
	return w
}

// appendIf appends child to box unless it is nil.
func appendIf(box *gtk.Box, child *gtk.Box) {
	if child != nil {
		box.Append(child)
	}
}

// buildBubbleColumn returns what sits right of the avatar column: the
// bubble itself (M2), or, with extensions, the bubble wrapped for the
// menu chevron, the overhang slot under it and the side slot beside it.
func (w *timelineRow) buildBubbleColumn() gtk.Widgetter {
	over, side := w.parts.box(SlotOverhang), w.parts.box(SlotSide)
	hasMenu := len(extensions.msgActions) > 0
	if over == nil && side == nil && !hasMenu {
		return w.bubble
	}
	var top gtk.Widgetter = w.bubble
	if hasMenu {
		w.bubbleWrap = gtk.NewOverlay()
		w.bubbleWrap.SetChild(w.bubble)
		top = w.bubbleWrap
	}
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.AddCSSClass("bubble-column")
	col.Append(top)
	appendIf(col, over)
	if side == nil {
		return col
	}
	side.SetVAlign(gtk.AlignCenter)
	w.bubbleSide = newBubbleSideBox()
	w.bubbleSide.Append(col)
	w.bubbleSide.Append(side)
	return w.bubbleSide
}

// placeSide puts the side slot left of outgoing bubbles and right of
// incoming ones (MessageItem.tsx hover actions face the chat).
func (w *timelineRow) placeSide(fromMe bool) {
	side := w.parts.box(SlotSide)
	if side == nil || w.bubbleSide == nil {
		return
	}
	col := gtk.BaseWidget(side).PrevSibling()
	if fromMe {
		if col != nil { // side is last: move it first
			w.bubbleSide.ReorderChildAfter(side, nil)
		}
	} else if col == nil { // side is first: move it last
		w.bubbleSide.ReorderChildAfter(side, w.bubbleSide.LastChild())
	}
}

// actionCtx is the message-action context of the bound message (none for
// a file on its way).
func (w *timelineRow) actionCtx() (MessageActionCtx, bool) {
	if w.msg == nil || uploadOf(w.c.host(), w.msg.ID) != nil {
		return MessageActionCtx{}, false
	}
	a := MessageActionCtx{Host: w.c.host(), Chat: w.boundChat(), Msg: *w.msg}
	if w.text != nil && w.text.Visible() && a.Host.Prefs().ReplyToSelection {
		if start, end, ok := w.text.SelectionBounds(); ok {
			text := w.text.Text()
			a.Selection = view.QuoteSelection(a.Msg, text, charToByte(text, start), charToByte(text, end), w.names)
		}
	}
	return a, true
}

func (w *timelineRow) boundChat() model.Chat {
	if w.chat == nil {
		return model.Chat{}
	}
	return w.chat()
}

// bind shows r. isGroup selects the group layout (sender names, avatars).
func (w *timelineRow) bind(r view.Row, isGroup bool) {
	if w.key != r.Key || r.Msg == nil || w.msg == nil || r.Msg.ID != w.msg.ID || r.Msg.ChatID != w.msg.ChatID {
		w.swipe.reset()
	}
	w.key = r.Key
	if w.highlighted != nil {
		setClass(&w.row.Widget, "highlight", w.highlighted(r.Key))
	}
	if f, ok := extensions.systemRowFor(r.Msg); ok && r.Kind != view.RowSeparator {
		w.bindSystem(r.Msg, f)
		return
	}
	if w.system != nil {
		w.system.SetVisible(false)
		w.systemShown = nil
	}
	if r.Kind == view.RowSeparator || r.Msg == nil {
		w.msg = nil
		w.menu.close()
		w.parts.unbindAll(w.bubble)
		w.row.SetVisible(false)
		w.sep.SetVisible(true)
		w.sepLabel.SetText(r.Label)
		return
	}
	w.sep.SetVisible(false)
	w.row.SetVisible(true)
	m := r.Msg
	w.msg, w.first = m, r.FirstInGroup
	w.placeSide(m.FromMe)

	setClass(&w.row.Widget, "first-in-group", r.FirstInGroup)
	setClass(&w.row.Widget, "last-in-group", r.LastInGroup)
	setClass(&w.bubble.Widget, "out", m.FromMe)
	setClass(&w.bubble.Widget, "in", !m.FromMe)
	setClass(&w.bubble.Widget, "first", r.FirstInGroup)
	setClass(&w.bubble.Widget, "last", r.LastInGroup)

	// A community's announcement group: bubbles of one width, centred,
	// every received one headed by its sender (no avatar column).
	announcement := isGroup && w.boundChat().IsDefaultSub
	setClass(&w.row.Widget, "announcement", announcement)
	mediaW := 0
	if announcement {
		mediaW = scaleSize(announcementWidth-2*photoRim, uiScalePercent)
	}
	switch {
	case announcement:
		w.content.SetHAlign(gtk.AlignCenter)
	case m.FromMe:
		w.content.SetHAlign(gtk.AlignEnd)
	default:
		w.content.SetHAlign(gtk.AlignStart)
	}
	w.showAnnouncementHeader(announcement && !m.FromMe, m)

	// Group received: avatar column (avatar on the first of a run, spacer
	// after), sender name on the first bubble.
	groupIn := isGroup && !m.FromMe && !announcement
	w.avatarSlot.SetVisible(groupIn)
	// Keep the row gutters outside the menu overlay so its top-right
	// corner coincides with the painted bubble, including in group chats.
	outer := &w.bubble.Widget
	if w.bubbleWrap != nil {
		outer = &w.bubbleWrap.Widget
	}
	extra := 2 * bubbleMargin
	if groupIn {
		outer.SetMarginStart(senderBubbleGap)
		extra = senderAvatarMargin + senderAvatarSize + senderBubbleGap + bubbleMargin
	} else {
		outer.SetMarginStart(bubbleMargin)
	}
	outer.SetMarginEnd(bubbleMargin)

	showSender := groupIn && r.FirstInGroup
	w.sender.SetVisible(showSender)
	if showSender {
		name := senderName(w.profileName(m.SenderID))
		if key := name + "\x00" + m.SenderID; key != w.senderShown || w.senderDark != w.dark() {
			w.senderShown, w.senderDark = key, w.dark()
			w.sender.SetText(name)
			w.sender.SetAttributes(senderAttrs(m.SenderID, w.senderDark))
		}
	}

	fwd := forwardedText(view.ForwardedLabel(*m))
	w.forwarded.SetVisible(fwd != "")
	if fwd != "" && w.fwdLabel.Text() != fwd {
		w.fwdLabel.SetText(fwd)
	}

	content := w.parts.bind(w.bubble, BubbleBinding{Album: r.Album, Host: w.c.host(), Chat: w.boundChat(), Msg: *m, First: r.FirstInGroup, Dark: w.dark(), mediaW: mediaW, Names: w.c.host().namesGen()})
	var text string
	var spans []view.AttrSpan
	var phLen int
	showText := true
	if content == nil {
		text, spans, phLen = view.BubbleRichWithNames(*m, w.names)
	} else {
		// The part renders the kind: the text is the caption (or hidden).
		switch content.Caption {
		case CaptionHidden:
			showText = false
		default:
			if len(r.Album) > 0 {
				text, spans = view.AlbumCaptions(r.Album, w.names)
			} else {
				text, spans = view.CaptionRichWithNames(*m, w.names)
			}
			showText = text != ""
		}
	}
	if phLen > 0 {
		kind := m.Kind
		if m.Deleted {
			kind = model.KindDeleted
		}
		text, phLen = w.placeholderText(kind, text, phLen, spans)
	} else if w.placeholder != nil {
		w.placeholder.SetVisible(false)
	}
	w.text.SetVisible(showText)
	setClass(&w.row.Widget, "photo-row", content != nil && content.BubbleClass == "photo")
	isPoll := content != nil && content.BubbleClass == "poll"
	bareSticker := w.bubble.HasCSSClass("sticker") && !w.bubble.HasCSSClass("quoted")
	w.showTail(r.FirstInGroup && !announcement && !bareSticker, m.FromMe)
	rowW := 0
	switch {
	case announcement && bareSticker:
		// No bubble to see: sender, sticker and time stay together.
		rowW = view.StickerSize + scaleSize(2*bubblePadX, uiScalePercent) + 2*bubbleMargin
	case announcement:
		rowW = scaleSize(announcementWidth, uiScalePercent) + 2*bubbleMargin
	}
	setRowDesignWidth(w.row, w.bubbleSide, rowW)
	extra += w.layoutPoll(isPoll || content != nil && content.BubbleClass == "event", m.FromMe)
	setRowExtra(w.row, extra)
	voice := w.placeFooter(content, showText)
	if groupIn {
		w.showSenderAvatar(r.FirstInGroup && !voice, m.SenderID)
	}
	w.spans = spans
	if w.menu != nil {
		w.menu.close()
		w.menu.bound(w.text, spans)
	} else if key := strings.Join(uniqueLinks(spans), "\x00"); key != w.menuLinks {
		w.menuLinks = key
		setLinkMenu(w.text, spans)
	}
	// Breaking inside long words (URLs) must not add hyphens, like the web
	// UI's break-words.
	setRichText(w.text, text, spans, textStyle{
		dark: w.dark(), phLen: phLen, noHyphens: true,
	})

	w.edited.SetVisible(m.Edited && !m.Deleted)
	w.star.SetVisible(m.Starred && !m.Deleted)
	at, status := m.At, m.Status
	// The shared tick advances only once every item has reached that state.
	for _, child := range r.Album {
		at = child.At
		if child.Status == model.StatusUnconfirmed || status != model.StatusUnconfirmed && child.Status < status {
			status = child.Status
		}
	}
	w.time.SetText(view.MessageTime(at))
	w.ticks.SetVisible(m.FromMe && !m.Kind.IsNotice())
	if w.menu != nil {
		setClass(&w.menu.chevron.Widget, "retry-visible", m.FromMe && (status == model.StatusFailed || status == model.StatusUnconfirmed))
	}
	if m.FromMe {
		w.setStatus(status)
	}
}

// showTail keeps the first bubble in a run aligned with its neighbours.
// The tail paints into the gutter without moving the menu or capturing input.
func (w *timelineRow) showTail(show, outgoing bool) {
	show = show && w.bubbleWrap != nil
	setClass(&w.bubble.Widget, "tailed", show)
	if !show {
		if w.tail != nil {
			w.tail.SetVisible(false)
		}
		return
	}
	if w.tail == nil {
		w.tail = gtk.NewDrawingArea()
		w.tail.AddCSSClass("bubble-tail")
		w.tail.SetContentWidth(8)
		w.tail.SetContentHeight(12)
		w.tail.SetVAlign(gtk.AlignStart)
		w.tail.SetCanTarget(false)
		w.tail.SetDrawFunc(drawBubbleTail)
		w.bubbleWrap.AddOverlay(w.tail)
	}
	w.tail.SetVisible(true)
	if outgoing {
		w.tail.SetHAlign(gtk.AlignEnd)
	} else {
		w.tail.SetHAlign(gtk.AlignStart)
	}
}

func drawBubbleTail(da *gtk.DrawingArea, cr *cairo.Context, width, height int) {
	color := da.Color()
	cr.SetSourceRGBA(float64(color.Red()), float64(color.Green()), float64(color.Blue()), float64(color.Alpha()))
	cr.MoveTo(8, 0)
	cr.LineTo(2.5, 0)
	cr.CurveTo(1.1, 0, 0.6, 1.3, 1.45, 2.65)
	cr.LineTo(8, 11.5)
	cr.ClosePath()
	cr.Fill()
}

// A missing media part or a deleted message uses the fallback label.
// Only its generated prefix may change. Caption spans use UTF-8 byte offsets.
func (w *timelineRow) placeholderText(kind model.MessageKind, text string, n int, spans []view.AttrSpan) (string, int) {
	if w.placeholder == nil {
		w.placeholder = newMediaIcon(16, "bubble-meta")
		w.placeholder.SetVAlign(gtk.AlignStart)
		line := gtk.NewBox(gtk.OrientationHorizontal, 4)
		w.bubble.InsertChildAfter(line, w.body)
		w.bubble.Remove(w.body)
		line.Append(w.placeholder.Box)
		w.body.SetHExpand(true)
		line.Append(w.body)
	}
	if !w.placeholder.show(kind) {
		return text, n
	}
	label := mediaLabel(text[:n])
	delta := len(label) - n
	for i := range spans {
		spans[i].Start += delta
		spans[i].End += delta
	}
	return label + text[n:], len(label)
}

// placeFooter shares the timestamp and interactive status between text,
// photo, poll and voice layouts. Only a voice note already includes the avatar.
func (w *timelineRow) placeFooter(content *BubblePartSpec, showText bool) (hasAvatar bool) {
	parent := w.body
	tileStamps := false
	if content != nil && !showText {
		part := w.parts.slots[SlotContent].parts[content.ID]
		if poll, ok := part.(*pollPart); ok {
			parent = poll.meta
		}
		if event, ok := part.(*eventPart); ok {
			parent = event.meta
		}
		if photo, ok := part.(*mediaPart); ok && photo.kind == model.KindImage {
			parent = photo.photoFooter()
		}
		if video, ok := part.(*videoPart); ok {
			parent = video.videoFooter()
		}
		if album, ok := part.(*albumPart); ok {
			tileStamps = len(album.stamps) != 0
		}
		if a, ok := part.(*audioPart); ok && a.msg.Media.Voice {
			hasAvatar = true
			parent = a.details
			if w.voiceAvatar != a.portrait {
				w.voiceAvatar = a.portrait
				w.senderProfile(a.portrait)
			}
		}
	}
	if parent != w.metaParent {
		w.metaParent.Remove(w.footer)
		parent.Append(w.footer)
		w.metaParent = parent
	}
	w.body.SetVisible(parent == w.body && !tileStamps)
	return hasAvatar
}

// setStatus shows the delivery state: blue ticks once read or played, a red
// mark with a tooltip when sending failed.
func (w *timelineRow) setStatus(st model.MessageStatus) {
	setClass(&w.ticks.Widget, "read", st == model.StatusRead || st == model.StatusPlayed)
	setClass(&w.ticks.Widget, "failed", st == model.StatusFailed || st == model.StatusUnconfirmed)
	retryable := false
	if (st == model.StatusFailed || st == model.StatusUnconfirmed) && w.msg != nil {
		a, ok := w.actionCtx()
		retryable = ok && retryVisible(a) || uploadOf(w.c.host(), w.msg.ID) != nil
	}
	setPointerCursor(w.ticks, retryable)
	if st == model.StatusUnconfirmed {
		w.ticks.SetTooltipText(i18n.T("Delivery unconfirmed; check your phone before sending again"))
	} else if retryable {
		w.ticks.SetTooltipText(i18n.T("Send again"))
	} else if st == model.StatusFailed {
		w.ticks.SetTooltipText(i18n.T("Not sent"))
	} else {
		w.ticks.SetTooltipText("")
	}
	if w.status != st {
		w.status = st
		w.ticks.QueueDraw()
	}
}

func (w *timelineRow) dark() bool { return w.c != nil && w.c.Dark != nil && w.c.Dark() }

// Recheck the shared name cache on every bind, including the redraw
// after an asynchronous contact lookup finishes.
func (w *timelineRow) profileName(jid string) string {
	if name := w.names.Sender(jid); name != "" {
		return name
	}
	if w.msg != nil && w.msg.SenderID == jid {
		return w.msg.SenderName
	}
	return ""
}

func (w *timelineRow) openProfile(jid string) {
	if w.msg == nil || view.MentionUser(jid) == "" {
		return
	}
	h := w.c.host()
	if h == nil {
		return
	}
	openChatInfo(h, model.Chat{ID: jid, Name: w.profileName(jid), Kind: model.ChatDirect})
}

func (w *timelineRow) senderProfile(widget gtk.Widgetter) {
	target := gtk.BaseWidget(widget)
	target.SetCursorFromName("pointer")
	click := gtk.NewGestureClick()
	click.SetButton(1)
	var pressed *model.Message
	click.ConnectPressed(func(n int, _, _ float64) {
		pressed = nil
		if n == 1 {
			pressed = w.msg
			click.SetState(gtk.EventSequenceClaimed)
		}
	})
	click.ConnectReleased(func(_ int, x, y float64) {
		m := pressed
		pressed = nil
		if m != nil && m == w.msg && target.Contains(x, y) {
			w.openProfile(m.SenderID)
		}
	})
	target.AddController(click)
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
		w.senderProfile(w.avatar.root)
	}
	w.avatar.set(id, w.profileName(id))
	w.avatar.root.SetVisible(true)
}

// pictureChanged loads jid's picture again in every sender avatar of the row,
// hidden ones too: they keep their picture for the next message.
func (w *timelineRow) pictureChanged(jid string) {
	w.avatar.pictureChanged(jid)
	w.annAvatar.pictureChanged(jid)
	w.parts.pictureChanged(jid)
}

// showAnnouncementHeader shows (on) or hides the announcement header with
// m's sender: avatar, name (plain text, the sender's color) and phone
// number, and under them the role. Name and number are labels of their own:
// in one text a name written from right to left would turn the number round.
func (w *timelineRow) showAnnouncementHeader(on bool, m *model.Message) {
	if !on {
		if w.annHeader != nil {
			w.annHeader.SetVisible(false)
		}
		return
	}
	if w.annHeader == nil {
		w.annAvatar = newSenderAvatar(w.c)
		w.annAvatar.root.SetVAlign(gtk.AlignCenter)
		w.annName = gtk.NewLabel("")
		w.annName.AddCSSClass("announcement-sender")
		w.annName.SetXAlign(0)
		w.annName.SetEllipsize(pango.EllipsizeEnd)
		w.annPhone = gtk.NewLabel("")
		w.annPhone.AddCSSClass("announcement-phone")
		w.annPhone.SetVAlign(gtk.AlignBaseline)
		w.annRole = gtk.NewLabel(i18n.T("Community admin"))
		w.annRole.AddCSSClass("announcement-role")
		w.annRole.SetXAlign(0)
		w.annRole.SetEllipsize(pango.EllipsizeEnd)
		who := gtk.NewBox(gtk.OrientationHorizontal, 6)
		who.Append(w.annName)
		who.Append(w.annPhone)
		text := gtk.NewBox(gtk.OrientationVertical, 0)
		text.SetHExpand(true)
		text.SetVAlign(gtk.AlignCenter)
		text.Append(who)
		text.Append(w.annRole)
		w.annHeader = gtk.NewBox(gtk.OrientationHorizontal, 8)
		w.annHeader.AddCSSClass("announcement-header")
		w.annHeader.Append(w.annAvatar.root)
		w.annHeader.Append(text)
		w.senderProfile(w.annHeader)
		w.bubble.Prepend(w.annHeader)
	}
	w.annHeader.SetVisible(true)
	shown := w.profileName(m.SenderID)
	w.annAvatar.set(m.SenderID, shown)
	meta := announcementMetaOf(w.c.host())
	name, phone := announcementSender(meta.person(m.SenderID), shown)
	if key := name + "\x00" + m.SenderID; key != w.annShown || w.annDark != w.dark() {
		w.annShown, w.annDark = key, w.dark()
		w.annName.SetText(name)
		w.annName.SetAttributes(senderAttrs(m.SenderID, w.annDark))
	}
	w.annPhone.SetText(phone)
	w.annPhone.SetVisible(phone != "")
	w.annRole.SetVisible(meta.isAdmin(w.boundChat(), m.SenderID))
}

// senderName is the group sender line text.
func senderName(name string) string {
	if name == "" {
		return i18n.T("~ Unknown")
	}
	return name
}

func senderAttrs(id string, dark bool) *pango.AttrList {
	list := pango.NewAttrList()
	list.Insert(pango.NewAttrForeground(rgb16(view.SenderTextColor(id, dark))))
	return list
}

// rebindNames refreshes only the elements that show contact names
// (system pill, sender/announcement headers, mention text, and parts
// registered with UsesNames). Media, poll, reaction and other parts keep
// their binding.
func (w *timelineRow) rebindNames(r view.Row, isGroup bool) {
	if r.Kind == view.RowSeparator || r.Msg == nil {
		return
	}
	if f, ok := extensions.systemRowFor(r.Msg); ok {
		w.bindSystem(r.Msg, f)
		return
	}
	m := r.Msg
	announcement := isGroup && w.boundChat().IsDefaultSub
	if announcement && !m.FromMe {
		w.showAnnouncementHeader(true, m)
	}
	if isGroup && !m.FromMe && !announcement && r.FirstInGroup {
		name := senderName(w.profileName(m.SenderID))
		if key := name + "\x00" + m.SenderID; key != w.senderShown || w.senderDark != w.dark() {
			w.senderShown, w.senderDark = key, w.dark()
			w.sender.SetText(name)
			w.sender.SetAttributes(senderAttrs(m.SenderID, w.senderDark))
		}
	}
	if w.parts != nil {
		w.parts.rebindNames(BubbleBinding{Album: r.Album, Host: w.c.host(), Chat: w.boundChat(), Msg: *m, First: r.FirstInGroup, Dark: w.dark(), Names: w.c.host().namesGen()})
	}
	if hasMentions(*m, r.Album) {
		var content *BubblePartSpec
		if w.parts != nil {
			content = w.parts.content
		}
		var text string
		var spans []view.AttrSpan
		var phLen int
		showText := true
		if content == nil {
			text, spans, phLen = view.BubbleRichWithNames(*m, w.names)
		} else {
			switch content.Caption {
			case CaptionHidden:
				showText = false
			default:
				if len(r.Album) > 0 {
					text, spans = view.AlbumCaptions(r.Album, w.names)
				} else {
					text, spans = view.CaptionRichWithNames(*m, w.names)
				}
				showText = text != ""
			}
		}
		if phLen > 0 {
			kind := m.Kind
			if m.Deleted {
				kind = model.KindDeleted
			}
			text, phLen = w.placeholderText(kind, text, phLen, spans)
		} else if w.placeholder != nil {
			w.placeholder.SetVisible(false)
		}
		w.text.SetVisible(showText)
		if showText {
			w.spans = spans
			setRichText(w.text, text, spans, textStyle{
				dark: w.dark(), phLen: phLen, noHyphens: true,
			})
		}
	}
}

func hasMentions(m model.Message, album []model.Message) bool {
	for _, e := range m.Entities {
		if e.Type == textfmt.Mention {
			return true
		}
	}
	for _, a := range album {
		for _, e := range a.Entities {
			if e.Type == textfmt.Mention {
				return true
			}
		}
	}
	return false
}

// bindSystem shows m as a centred notice pill rendered by f (system rows,
// e.g. "X pinned a message"); the pill content is rebuilt only when the
// message changed.
func (w *timelineRow) bindSystem(m *model.Message, f SystemRowFactory) {
	w.msg = nil
	w.menu.close()
	w.parts.unbindAll(w.bubble)
	w.row.SetVisible(false)
	w.sep.SetVisible(false)
	if w.system == nil {
		w.system = gtk.NewBox(gtk.OrientationVertical, 0)
		w.system.AddCSSClass("date-separator")
		w.system.AddCSSClass("system-row")
		w.root.Append(w.system)
	}
	w.system.SetVisible(true)
	names := w.c.host().namesGen()
	if w.systemShown != nil && timelineMsgEqual(*w.systemShown, *m) && w.systemNames == names {
		return // a name resolved since (names generation) rebuilds the pill
	}
	if old := w.system.FirstChild(); old != nil {
		w.system.Remove(old)
	}
	var child gtk.Widgetter
	safeCall("system row", func() { child = f(w.c.host(), *m) })
	if child != nil {
		cw := gtk.BaseWidget(child)
		cw.SetHAlign(gtk.AlignCenter)
		cw.AddCSSClass("system-pill")
		w.system.Append(child)
	}
	mm := *m
	w.systemShown, w.systemNames = &mm, names
}

// release drops everything the row holds for its bound message (list item
// unbound or torn down, chat switched, logout): parts are unbound, an
// open message menu closes and a system pill is removed.
func (w *timelineRow) release() {
	w.swipe.reset()
	w.msg = nil
	w.menu.close()
	w.parts.unbindAll(w.bubble)
	if w.system != nil {
		if old := w.system.FirstChild(); old != nil {
			w.system.Remove(old)
		}
		w.system.SetVisible(false)
	}
	w.systemShown = nil
}

// teardown ends the row's life (list factory teardown): release, then
// break the cycles through the row's callbacks so its widgets and Go state
// can be freed (gobject_release.go). The row is not used again.
func (w *timelineRow) teardown() {
	w.release()
	w.dropHostPopovers()
	w.menu.detach()
	releaseGoHandlers(w.root)
}

// dropHostPopovers takes the Host's shared popovers out of the row before
// it is released, synchronously: the reaction picker (its content is
// reused by every row) and the reactor list, when anchored inside the
// row, and the open popover the guard tracks when it lives in the row
// (otherwise it would keep pointing at a dead row's popover).
func (w *timelineRow) dropHostPopovers() {
	if w.root == nil {
		return
	}
	inRow := func(x gtk.Widgetter) bool {
		if x == nil {
			return false
		}
		bw := gtk.BaseWidget(x)
		return widgetIs(bw, &w.root.Widget) || bw.IsAncestor(w.root)
	}
	if popCur != nil && inRow(popCur) { // before the owners unparent it
		closeOtherPopover(nil)
	}
	if h := w.c.host(); h != nil {
		if p, ok := h.Ext(reactPickerKey, nil).(*reactionPicker); ok && inRow(p.anchor) {
			p.detach()
		}
		if d := openDetails(h); d != nil && inRow(d.anchor) {
			d.close()
		}
	}
}

// widgetIs reports whether a and b are the same (non-nil) widget.
func widgetIs(a, b *gtk.Widget) bool {
	return a != nil && b != nil && coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}

// forwardedText translates view.ForwardedLabel's msgids.
func forwardedText(label string) string {
	switch label {
	case "Forwarded":
		return i18n.T("Forwarded")
	case "Forwarded many times":
		return i18n.T("Forwarded many times")
	}
	return label
}
