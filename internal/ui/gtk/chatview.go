package gtkui

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Scrolling thresholds.
const (
	// loadOlderPx: load older history when the viewport top is this close
	// to the top of the loaded content.
	loadOlderPx = 200
	// atBottomPx: the view counts as "at the bottom" within this distance.
	atBottomPx = 40
	// pinFrames: frames spent re-pinning to the bottom after a jump, while
	// the list view replaces estimated row heights with measured ones.
	pinFrames = 8
	// pinStall: a pin that got no frame for this long counts as settled.
	// The compositor sends no frames to a hidden or occluded window, so
	// the pin's tick callback may not run until the window is shown.
	pinStall = time.Second
	// historyStale hides the history-sync row when no progress arrived for
	// this long (a sync may stop short of 100%).
	historyStale = 60 * time.Second
	// highlightTime is how long JumpToMessage highlights the row.
	highlightTime = 1500 * time.Millisecond
	// leaveIdle: after the user scrolled up, the view does not follow the
	// bottom until it has been still for this long (see leaving).
	leaveIdle = 250 * time.Millisecond
)

// ChatView shows the open conversation: header, message history and
// composer. Main-thread only.
type ChatView struct {
	Root        gtk.Widgetter
	rootBox     *gtk.Box
	batchRoot   *gtk.Box
	batchHidden []batchHiddenWidget

	c   *Context
	ctl *chatController

	avatar        *Avatar
	name          *gtk.Label
	subtitle      *gtk.Label
	channel       channelPreview
	body          *gtk.Box
	selection     *messageSelection
	selectionDrag *messageDrag
	presence      string
	typingBubble  *gtk.Revealer
	typingStack   *gtk.Overlay
	typingAvatars [3]*Avatar
	typingMore    *gtk.Label
	header        []headerEntry   // built-in icons and registered actions, in order
	titleTargets  []gtk.Widgetter // avatar and title text: activatable only with chat info
	headerMenu    *gtk.Popover
	banners       []ChatBanner
	area          gtk.Widgetter // timeline overlay (Host.ChatArea)

	history      *gtk.Revealer // history-sync progress row
	historyLabel *gtk.Label
	historyBar   *gtk.ProgressBar
	historyStop  func()

	focusWin activeWindow // window whose is-active is watched
	focusSig coreglib.SignalHandle
	focused  func() bool // window focus; tests replace it
	mapTick  uint        // reports the rows on screen after a map (chatview_map.go)
	remapped bool        // unmapped since the last map (a side panel covered it)

	list    *gtk.ListView
	keys    *gtk.StringList
	scroll  *gtk.ScrolledWindow
	adj     *gtk.Adjustment
	spinner *gtk.Spinner
	latest  *gtk.Button // "Return to latest messages" over the timeline
	input   *composer

	rows            []view.Row
	byKey           map[string]view.Row
	items           map[uintptr]*timelineRow // list item → its widget
	bound           map[string]*timelineRow  // row key → widget currently showing it
	arriving        map[string]bool          // live rows awaiting their entrance animation
	arrivalGen      uint
	communityButton *gtk.Button
	communityAvatar *squareAvatar
	communityName   string
	isGroup         bool
	drafts          map[string]string

	settled bool     // initial jump to bottom finished; paging allowed
	stick   bool     // the view follows the bottom when rows grow (keepBottom)
	seen    viewGeom // the adjustment as keepBottom last saw it
	pinning int      // frames left in the current pin-to-bottom
	tickID  uint
	ticked  bool   // a pin frame ran since the stall watch was armed
	stall   func() // stops the pin's stall watch; nil when none runs

	// visibleIdle coalesces per-frame reportVisible calls during a scroll
	// burst into one idle (issue #171); 0 when none is queued.
	visibleIdle coreglib.SourceHandle

	highlight     string // row key highlighted by JumpToMessage
	highlightStop func()
	revealTick    uint // centres the revealed row while row heights are measured
	// pagingHeld: a revealed row does not page from where it was centred
	// (plan §1: paging starts after the user scrolls). A scroll gesture
	// (scrollCtl) or the view moved half a page from heldAt releases it.
	pagingHeld bool
	heldAt     float64
	scrollCtl  *gtk.EventControllerScroll
	// At an end that cannot scroll there, keys, a touch or scrollbar drag
	// and an overshoot do not move the view: they release it too.
	timelineKeys *gtk.EventControllerKey
	timelineDrag *gtk.GestureDrag
	userScroll   userScroll // the user's own scrolling (chatview_userscroll.go)

	detached bool // the timeline is a window not reaching the newest message

	pending map[string]*pendingSend // held sends in flight, by chat (sendflow.go)
}

type batchHiddenWidget struct {
	widget  gtk.Widgetter
	visible bool
}

// showAttachmentBatch replaces the chat body while keeping its header.
func (v *ChatView) showAttachmentBatch(body *gtk.Box) {
	if v == nil || v.rootBox == nil || body == nil {
		return
	}
	if v.batchRoot != nil {
		v.hideAttachmentBatch(v.batchRoot)
	}
	v.batchRoot = body
	v.batchHidden = nil
	first := true
	for child := v.rootBox.FirstChild(); child != nil; child = gtk.BaseWidget(child).NextSibling() {
		if first {
			first = false
			continue
		} // chat header
		w := gtk.BaseWidget(child)
		v.batchHidden = append(v.batchHidden, batchHiddenWidget{widget: child, visible: w.Visible()})
		w.SetVisible(false)
	}
	v.rootBox.Append(body)
}

func (v *ChatView) hideAttachmentBatch(body *gtk.Box) {
	if v == nil || v.batchRoot != body {
		return
	}
	v.rootBox.Remove(body)
	v.batchRoot = nil
	for _, hidden := range v.batchHidden {
		gtk.BaseWidget(hidden.widget).SetVisible(hidden.visible)
	}
	v.batchHidden = nil
}

// NewChatView creates the conversation pane.
func NewChatView(c *Context) *ChatView {
	v := &ChatView{
		c:        c,
		byKey:    map[string]view.Row{},
		items:    map[uintptr]*timelineRow{},
		bound:    map[string]*timelineRow{},
		arriving: map[string]bool{},
		drafts:   map[string]string{},
	}
	v.ctl = newChatController(c, v)
	v.focused = v.windowFocused
	if h := c.host(); h != nil && h.chat == nil {
		h.chat = v
	}

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("chat-view")
	root.Append(v.buildHeader())
	root.Append(v.channelAdvisory())
	for _, spec := range extensions.banners {
		b := spec.New(c.host())
		v.banners = append(v.banners, b)
		root.Append(b.Root())
	}
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.Append(v.buildHistory())
	root.ConnectMap(v.mapped)
	root.ConnectUnmap(v.unmapped)
	// Unrealize, not destroy: Go keeps a reference to the root, so it is not
	// disposed with its window; unrealize always runs when the window goes.
	root.ConnectUnrealize(v.unwatchFocus)

	v.input = newComposer(c)
	v.input.onSend = v.submit
	body.Append(v.input.root)
	body.Append(v.channelNotice())
	v.body = body
	// Paint the wallpaper continuously behind the conversation and composer.
	tile := gtk.NewBox(gtk.OrientationVertical, 0)
	tile.AddCSSClass("chat-wallpaper-tile")
	tile.SetCanTarget(false)
	wallpaper := gtk.NewOverlay()
	wallpaper.AddCSSClass("chat-wallpaper")
	wallpaper.SetVExpand(true)
	wallpaper.SetChild(tile)
	wallpaper.AddOverlay(body)
	wallpaper.SetMeasureOverlay(body, true)
	root.Append(wallpaper)

	v.Root = root
	v.rootBox = root
	return v
}

// buildHeader copies ChatHeader.tsx: avatar, name, subtitle, call and info
// icons. The icons stay decorative until a HeaderAction with their ID is
// registered; registered actions add buttons; a registered title
// activation makes the avatar and title clickable (ChatInfo).
func (v *ChatView) buildHeader() gtk.Widgetter {
	v.avatar = NewAvatar(v.c, "", "", 40)

	v.name = gtk.NewLabel("")
	v.name.AddCSSClass("chat-title")
	v.name.SetXAlign(0)
	v.name.SetEllipsize(pango.EllipsizeEnd)

	v.subtitle = gtk.NewLabel("")
	v.subtitle.AddCSSClass("chat-subtitle")
	v.subtitle.SetXAlign(0)
	v.subtitle.SetEllipsize(pango.EllipsizeEnd)
	v.subtitle.SetVisible(false)

	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetVAlign(gtk.AlignCenter)
	text.SetHExpand(true)
	text.Append(v.channelTitle())
	text.Append(v.subtitle)

	h := gtk.NewBox(gtk.OrientationHorizontal, 12)
	h.AddCSSClass("chat-header")
	h.Append(v.avatar.Root)
	h.Append(text)
	if f := extensions.titleActivate; f != nil {
		for _, w := range []gtk.Widgetter{v.avatar.Root, text} {
			click := gtk.NewGestureClick()
			click.ConnectReleased(func(int, float64, float64) {
				if chat, ok := v.c.host().OpenChat(); ok {
					safeCall("header title activation", func() { f(v.c.host(), chat) })
				}
			})
			gtk.BaseWidget(w).AddController(click)
			v.titleTargets = append(v.titleTargets, w)
		}
	}
	v.communityButton = gtk.NewButton()
	v.communityButton.AddCSSClass("header-action")
	v.communityButton.SetVAlign(gtk.AlignCenter)
	v.communityButton.SetVisible(false)
	v.communityButton.ConnectClicked(func() {
		host := v.c.host()
		if c, ok := host.OpenChat(); ok && hasCommunitySection(c) {
			returnToCommunity(host, model.Community{JID: c.ParentJID, Name: c.ParentName})
		}
	})
	h.Append(v.communityButton)
	h.Append(v.channel.follow)
	v.addChannelControls(h)
	v.header = headerEntries(extensions.headerActions)
	for i := range v.header {
		e := &v.header[i]
		switch {
		case e.builtin && e.id == headerCall:
			e.widget = newIcon(iconChatPhone, 22, "header-icon")
		case e.builtin:
			e.widget = newIcon(iconChatInfo, chatHeaderIconSize, "header-icon")
		default:
			e.widget = newHeaderActionButton(v.c.host(), e.action, func() model.Chat {
				chat, _ := v.c.host().OpenChat()
				return chat
			})
		}
		h.Append(e.widget)
	}
	return h
}

// updateHeader shows the header entries that apply to chat: the built-in
// phone icon only for direct chats (M2), registered actions per Visible.
func (v *ChatView) updateHeader(chat model.Chat) {
	host := v.c.host()
	linked := hasCommunitySection(chat) && communitiesTabOf(host) != nil
	v.communityButton.SetVisible(linked)
	v.communityName = ""
	if linked {
		v.communityName = chat.ParentName
		if v.communityAvatar == nil {
			v.communityAvatar = newSquareAvatar(host, "", "", 24)
			box := gtk.NewBox(gtk.OrientationHorizontal, 4)
			box.Append(v.communityAvatar.root)
			box.Append(newIcon(iconChevronDown, 18, ""))
			v.communityButton.SetChild(box)
		}
		v.communityAvatar.bindTo(chat.ParentJID, chat.ParentName, host.communityPool())
		v.communityButton.SetTooltipText(joinNonEmpty(" · ", i18n.T("Community"), chat.ParentName))
	}
	// The title looks (and points) clickable only when a click does something.
	activatable := hasChatInfo(chat)
	for _, w := range v.titleTargets {
		if activatable {
			gtk.BaseWidget(w).AddCSSClass("header-title-activatable")
			pointerCursor(w)
		} else {
			gtk.BaseWidget(w).RemoveCSSClass("header-title-activatable")
			setPointerCursor(w, false)
		}
	}
	for _, e := range v.header {
		vis := true
		switch {
		case e.builtin && e.id == headerCall:
			vis = chat.Kind != model.ChatGroup && !isChannelID(chat.ID)
		case !e.builtin && e.action.Visible != nil:
			vis = false
			safeCall("header action "+e.id+" Visible", func() { vis = e.action.Visible(host, chat) })
		}
		gtk.BaseWidget(e.widget).SetVisible(vis)
	}
}

// buildHistorySync is the slim "Syncing chat history" row at the top of
// the timeline, shown while a history sync reports progress below 100%.
// It floats over the messages and fades: showing it never moves what the
// user is reading, and pointer input goes through to the messages.
func (v *ChatView) buildHistorySync() gtk.Widgetter {
	v.historyLabel = gtk.NewLabel("")
	v.historyLabel.AddCSSClass("history-sync-label")
	v.historyLabel.SetXAlign(0)
	v.historyBar = gtk.NewProgressBar()
	v.historyBar.AddCSSClass("history-sync-bar")
	box := gtk.NewBox(gtk.OrientationVertical, 4)
	box.AddCSSClass("history-sync")
	box.Append(v.historyLabel)
	box.Append(v.historyBar)
	v.history = gtk.NewRevealer()
	v.history.SetTransitionType(gtk.RevealerTransitionTypeCrossfade)
	v.history.SetTransitionDuration(motionBase)
	v.history.SetVAlign(gtk.AlignStart)
	v.history.SetCanTarget(false)
	v.history.SetChild(box)
	v.history.SetRevealChild(false)
	return v.history
}

// historySyncText is the history-sync row text, or "" to hide the row.
func historySyncText(progress int) string {
	if progress <= 0 || progress >= 100 {
		return ""
	}
	return i18n.Tf("Syncing chat history… %d%%", progress)
}

// SetHistoryProgress shows EventHistorySync progress (0..100); the row
// hides at 100 or when progress stalls for historyStale.
func (v *ChatView) SetHistoryProgress(progress int) {
	if v.historyStop != nil {
		v.historyStop()
		v.historyStop = nil
	}
	text := historySyncText(progress)
	v.history.SetRevealChild(text != "")
	if text == "" {
		return
	}
	v.historyLabel.SetText(text)
	v.historyBar.SetFraction(float64(progress) / 100)
	v.historyStop = v.ctl.schedule(historyStale, func() {
		v.historyStop = nil
		v.history.SetRevealChild(false)
	})
}

// HistoryVisible reports whether the history-sync row is shown.
func (v *ChatView) HistoryVisible() bool { return v.history.RevealChild() }

func (v *ChatView) buildHistory() gtk.Widgetter {
	v.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(v.setupItem)
	factory.ConnectBind(v.bindItem)
	factory.ConnectUnbind(v.unbindItem)
	factory.ConnectTeardown(v.teardownItem)
	// The timeline keeps GTK_LIST_TAB_ALL: its items are not focusable,
	// so Tab is the way to its bubbles' controls (menu chevron, media,
	// documents, links); GTK_LIST_TAB_ITEM would strand them.
	v.list = gtk.NewListView(gtk.NewNoSelection(v.keys), &factory.ListItemFactory)
	v.list.AddCSSClass("message-list")

	v.scroll = gtk.NewScrolledWindow()
	v.scroll.AddCSSClass("chat-scroll")
	v.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	v.scroll.SetChild(v.list)
	v.adj = v.scroll.VAdjustment()
	v.adj.ConnectValueChanged(v.scrolled)
	v.adj.ConnectChanged(v.scrolled)
	// Wheel and touchpad scrolls are the user's, even at an end where
	// the view cannot move (a revealed window that fits on screen).
	v.scrollCtl = gtk.NewEventControllerScroll(gtk.EventControllerScrollVertical)
	v.scrollCtl.SetPropagationPhase(gtk.PhaseCapture)
	v.scrollCtl.ConnectScrollBegin(v.fingersDown)
	v.scrollCtl.ConnectScrollEnd(v.fingersUp)
	v.scrollCtl.ConnectScroll(func(_, dy float64) bool {
		v.userScrollBy(dy)
		return false // the scrolled window still scrolls
	})
	v.scroll.AddController(v.scrollCtl)
	v.timelineKeys = gtk.NewEventControllerKey()
	v.timelineKeys.SetPropagationPhase(gtk.PhaseCapture)
	v.timelineKeys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		return v.timelineKey(keyval)
	})
	v.scroll.AddController(v.timelineKeys)
	// Never claimed: list rows, the scrollbar and kinetic scrolling keep
	// their own gestures.
	v.timelineDrag = gtk.NewGestureDrag()
	v.timelineDrag.SetPropagationPhase(gtk.PhaseCapture)
	v.timelineDrag.ConnectDragBegin(func(x, y float64) { v.userScroll.dragging = true; v.beginSelectionDrag(x, y) })
	v.timelineDrag.ConnectDragEnd(func(_, _ float64) { v.userScroll.dragging = false; v.endSelectionDrag() })
	v.timelineDrag.ConnectCancel(func(*gdk.EventSequence) { v.userScroll.dragging = false; v.endSelectionDrag() })
	v.timelineDrag.ConnectDragUpdate(func(dx, dy float64) {
		if v.updateSelectionDrag(dx, dy) {
			return
		}
		if math.Abs(dy) >= dragReleasePx {
			v.stopCarry()
			v.userScrolled()
		}
	})
	v.scroll.AddController(v.timelineDrag)
	v.scroll.ConnectUnmap(v.endSelectionDrag)
	v.scroll.ConnectEdgeOvershot(func(gtk.PositionType) { v.userScrolled() })

	v.spinner = gtk.NewSpinner()
	v.spinner.SetSizeRequest(32, 32)
	v.spinner.SetHAlign(gtk.AlignCenter)
	v.spinner.SetVAlign(gtk.AlignCenter)
	v.spinner.SetVisible(false)

	ov := gtk.NewOverlay()

	ov.SetVExpand(true)
	ov.SetChild(gtk.NewBox(gtk.OrientationVertical, 0))
	v.buildTypingBubble()
	ov.AddOverlay(v.scroll)
	v.channel.start = channelScroller(nil)
	v.channel.start.SetVisible(false)
	ov.AddOverlay(v.channel.start)
	ov.AddOverlay(v.spinner)
	ov.AddOverlay(v.typingBubble)
	ov.AddOverlay(v.buildLatestButton())
	ov.AddOverlay(v.buildHistorySync())
	v.area = ov
	return ov
}

// iconReturnLatest is Material "keyboard_double_arrow_down".
var iconReturnLatest = iconDef{24, "M18 6.41 16.59 5 12 9.58 7.41 5 6 6.41l6 6z M18 13l-1.41-1.41L12 16.17l-4.59-4.58L6 13l6 6z"}

// buildLatestButton is the round "Return to latest messages" button at the
// timeline's bottom end: shown while the timeline is a detached window or
// scrolled more than a screen up from the newest message.
func (v *ChatView) buildLatestButton() gtk.Widgetter {
	label := i18n.T("Return to latest messages")
	b := gtk.NewButton()
	b.AddCSSClass("return-latest")
	b.SetHAlign(gtk.AlignEnd)
	b.SetVAlign(gtk.AlignEnd)
	b.SetTooltipText(label)
	setAccessibleLabel(b, label) // icon-only: name it for screen readers
	b.SetChild(newIcon(iconReturnLatest, 24, "return-latest-icon"))
	b.SetVisible(false)
	b.ConnectClicked(v.returnToLatest)
	v.latest = b
	return b
}

// returnToLatest leaves a detached window for the newest page, or scrolls
// an attached timeline to its end.
func (v *ChatView) returnToLatest() {
	if v.ctl.hasNewer {
		v.ctl.returnToLatest()
	} else if v.ctl.loaded {
		v.pinToBottom()
	}
	v.updateLatest()
}

// updateLatest shows the return-to-latest button while the timeline is
// detached or the newest message is more than a screen below the view.
func (v *ChatView) updateLatest() {
	g := v.geom()
	away := g.upper-(g.value+g.page) > g.page && v.pinning == 0
	show := v.ctl.loaded && (v.detached || away)
	if v.latest.Visible() != show {
		v.latest.SetVisible(show)
	}
	// Float over history without changing the reader's viewport. At the
	// live edge, reserve the bubble's height so the last message slides up.
	reserve := v.follows(g)
	if v.typingBubble.RevealChild() && reserve != v.list.HasCSSClass("with-typing") {
		v.setTypingSpace(reserve)
	}
}

// LatestVisible reports whether the return-to-latest button is shown.
func (v *ChatView) LatestVisible() bool { return v.latest.Visible() }

// chatListItem extracts the *gtk.ListItem a factory signal refers to.
func chatListItem(obj *coreglib.Object) *gtk.ListItem {
	if li, ok := obj.Cast().(*gtk.ListItem); ok {
		return li
	}
	return &gtk.ListItem{Object: obj}
}

func (v *ChatView) setupItem(obj *coreglib.Object) {
	li := chatListItem(obj)
	li.SetActivatable(false)
	li.SetFocusable(false)
	li.SetSelectable(false)
	w := newTimelineRow(v.c)
	w.names = v.ctl.nameOf
	w.chat = func() model.Chat { return v.ctl.chat }
	w.highlighted = func(key string) bool { return key == v.highlight }
	li.SetChild(w.root)
	v.items[obj.Native()] = w
}

func (v *ChatView) bindItem(obj *coreglib.Object) {
	w := v.items[obj.Native()]
	if w == nil {
		return
	}
	so, ok := chatListItem(obj).Item().Cast().(*gtk.StringObject)
	if !ok {
		return
	}
	key := so.String()
	r, ok := v.byKey[key]
	if !ok {
		return
	}
	w.bind(r, v.isGroup)
	v.bindMessageCheck(w)
	setClass(&w.row.Widget, "arriving", v.arriving[key] && r.Msg != nil)
	v.bound[key] = w
}

func (v *ChatView) unbindItem(obj *coreglib.Object) {
	w := v.items[obj.Native()]
	if w == nil {
		return
	}
	if v.bound[w.key] == w {
		delete(v.bound, w.key)
	}
	w.release()
	noteHeapDrop()
}

// teardownItem ends a row's life: the list view dropped its list item.
// teardown breaks the row's callback cycles so it can be freed.
func (v *ChatView) teardownItem(obj *coreglib.Object) {
	if w := v.items[obj.Native()]; w != nil {
		if v.bound[w.key] == w {
			delete(v.bound, w.key)
		}
		w.teardown()
	}
	delete(v.items, obj.Native())
	noteHeapDrop()
}

// releaseRows releases every row's parts, menus and system pills (chat
// switch, logout) without waiting for the list view to unbind them.
func (v *ChatView) releaseRows() {
	// Never animate the previous chat's participants over the next chat.
	v.typingBubble.SetVisible(false)
	v.typingBubble.SetRevealChild(false)
	v.list.RemoveCSSClass("with-typing")
	for _, w := range v.items {
		w.release()
	}
	if id := v.ctl.chatID(); id != "" {
		mediaLoaderFor(v.c.host()).dropChat(id)
	}
	noteHeapDrop()
}

// Open shows chat.
func (v *ChatView) Open(chat model.Chat) {
	if v.ChatID() != chat.ID {
		v.input.batch.close() // return the chat draft before saving it below
		v.selectMessages(false)
	}
	if v.headerMenu != nil {
		v.headerMenu.Popdown()
	}
	if prev := v.ctl.chatID(); prev != "" {
		if t := v.input.text(); t != "" {
			v.drafts[prev] = t
		} else {
			delete(v.drafts, prev)
		}
	}
	if chat.IsDefaultSub && hasCommunitySection(chat) && chat.Name == chat.ParentName {
		chat.Name = i18n.T("Announcements")
	}
	v.applyChatTheme(chat.ID)
	v.name.SetText(chat.Name)
	v.isGroup = chat.Kind == model.ChatGroup
	// Show the parent community between typing updates.
	v.updateHeader(chat)
	if chat.ID != v.ctl.chatID() {
		v.presence = ""
	}
	v.avatar.Update(chat.ID, chat.Name)

	if isChannelID(v.ctl.chatID()) {
		v.input.setLocked(false)
	}
	v.input.setChat(chat)
	if chat.ID != v.ctl.chatID() {
		v.input.clear()
		v.input.restore(v.drafts[chat.ID])
		delete(v.drafts, chat.ID)
		v.clearHighlight()
		v.releaseRows()
		v.ctl.open(chat)
	}
	for _, b := range v.banners {
		b.SetChat(chat)
	}
	v.updateChannel(chat)
	v.loadChannelDetails(chat)
	v.refreshSubtitle()
	v.heldFor(chat.ID) // a send of this chat still in flight holds it again
	if v.input.root.Visible() {
		v.input.focus()
	}
}

// Rename shows a newer value of the open chat in the header (a name that
// arrived for a transient chat, EventGroupUpdate). Other chats are
// ignored.
func (v *ChatView) Rename(chat model.Chat) {
	if chat.ID == "" || chat.ID != v.ctl.chatID() {
		return
	}
	v.ctl.chat.Name = chat.Name
	v.name.SetText(chat.Name)
	v.avatar.Update(chat.ID, chat.Name)
}

// Close shows no chat (logout): the controller forgets the chat and the
// account, and the header, history-sync row, composer and per-chat drafts
// are cleared, so nothing of the old account is shown after a new login.
func (v *ChatView) Close() {
	v.input.batch.close()
	v.selectMessages(false)
	if v.headerMenu != nil {
		v.headerMenu.Popdown()
	}
	v.releaseRows()
	v.presence = ""
	v.ctl.close()
	v.stopPin()
	v.stopReveal()
	v.stopVisibleReport()
	v.resetUserScroll()
	v.settled = false
	v.SetHistoryProgress(0)
	v.clearHighlight()
	v.name.SetText("")
	v.communityName = ""
	v.communityButton.SetVisible(false)
	v.setSubtitle("")
	v.avatar.Update("", "")
	v.loadChannelDetails(model.Chat{})
	v.channel.dismissed = ""
	v.channel.advisoryClosed = ""
	v.input.setLocked(false)
	v.input.setChat(model.Chat{})
	v.updateChannel(model.Chat{})
	v.pending = nil // sends of the old account no longer touch the composer
	v.input.setHeld(false)
	v.input.clear()
	v.drafts = map[string]string{}
	for _, b := range v.banners {
		b.SetChat(model.Chat{})
	}
}

// setSubtitle shows text under the chat name; "" hides the line.
func (v *ChatView) setSubtitle(text string) {
	v.subtitle.SetText(text)
	v.subtitle.SetVisible(text != "")
}

// Subtitle is the header's second line ("" when hidden).
func (v *ChatView) Subtitle() string {
	if !v.subtitle.IsVisible() {
		return ""
	}
	return v.subtitle.Text()
}

// restyle rebinds the rows on screen, e.g. after a theme change (link and
// mention colors are Pango attributes computed for the current theme).
func (v *ChatView) restyle() {
	for key, w := range v.bound {
		if r, ok := v.byKey[key]; ok {
			w.bind(r, v.isGroup)
		}
	}
}

// Apply handles the open chat's message, status, edit, delete and typing
// events.
func (v *ChatView) Apply(ev model.Event) { v.ctl.apply(ev) }

// Refresh refetches the open chat's newest messages (EventChatListRefresh:
// events may have been dropped, or a history batch landed).
func (v *ChatView) Refresh() { v.ctl.refresh() }

// ChatID is the open chat's ID, or "".
func (v *ChatView) ChatID() string { return v.ctl.chatID() }

// Loaded reports whether the open chat's first page is shown and the view
// has settled at the bottom, or got no frame to settle in for pinStall
// (used by screenshot mode).
func (v *ChatView) Loaded() bool { return v.ctl.loaded && v.settled }

// --- chatSurface ---

func (v *ChatView) setRows(rows []view.Row, upd rowUpdate) {
	d := diffTimeline(v.rows, rows)
	d.rebuilt = true
	v.applyDiff(rows, d, upd)
}

func (v *ChatView) applyDiff(rows []view.Row, d timelineDiff, upd rowUpdate) {
	atEnd := !v.detached && v.follows(v.geom())
	follow := upd == updSent || upd == updReset || (upd == updNew && !v.isLeaving() && v.atBottom())

	if upd == updReset {
		v.arrivalGen++
		clear(v.arriving)
	}
	if animateArrivals(upd, len(d.added), atEnd) {
		v.markArriving(d.added)
	}
	old := v.rows
	v.rows = rows
	v.syncSelectedMessages()
	v.syncChannelStart()
	if d.rebuilt {
		v.byKey = make(map[string]view.Row, len(rows))
		for _, r := range rows {
			v.byKey[r.Key] = r
		}
	} else {
		// Remove deleted keys first in case a key moved within the splice.
		for i := d.pos; i < d.pos+d.removed; i++ {
			delete(v.byKey, old[i].Key)
		}
		for i := d.pos; i < d.pos+len(d.added); i++ {
			v.byKey[rows[i].Key] = rows[i]
		}
		for _, i := range d.changedIdx {
			v.byKey[rows[i].Key] = rows[i]
		}
	}
	if upd == updOlder && len(d.added) > 0 {
		v.holdPlace()
	}
	if d.removed > 0 || len(d.added) > 0 {
		v.keys.Splice(uint(d.pos), uint(d.removed), d.added)
	}
	for _, key := range d.changed {
		if w := v.bound[key]; w != nil {
			w.bind(v.byKey[key], v.isGroup)
			v.bindMessageCheck(w)
		}
	}

	switch upd {
	case updReset:
		v.stopReveal()
		// A visible report queued for the previous chat must not fire
		// against this chat's (just-cleared) rows.
		v.stopVisibleReport()
		v.resetUserScroll()
		v.settled = false
		v.pagingHeld = false
	case updWindow:
		v.stopReveal()
		v.resetUserScroll()
		// reveal (which follows) settles the view at the target; a pin
		// still running from the previous timeline must not pull it down.
		v.stopPin()
		v.settled = false
		v.stick = false
	case updNewer:
		v.stick = false // rows added below keep the view where it is
	}
	if follow {
		v.pinToBottom()
	}
	v.updateLatest()
}

// maxArrivals: an update adding more rows than this (a reconnect backlog,
// an album, a forwarded batch) adds them without the entrance animation.
const maxArrivals = 3

// animateArrivals reports whether the added rows of a live update play the
// entrance animation (css message-slide-in): only a few rows, landing at
// the end the user is looking at, and only with animations enabled.
func animateArrivals(upd rowUpdate, added int, atEnd bool) bool {
	return (upd == updNew || upd == updSent) && added > 0 && added <= maxArrivals &&
		atEnd && animationsEnabled()
}

// arrivalSlack is how much longer than message-slide-in (motionBase) a
// row keeps .arriving: the animation starts with the first frame that
// paints the row, a frame or more after markArriving, and removing the
// class ends it at once, cutting off its last steps.
const arrivalSlack = 40

// arrivalMillis is how long a row keeps .arriving.
const arrivalMillis = motionBase + arrivalSlack

// markArriving gives keys the entrance animation for arrivalMillis (the
// length of message-slide-in, plus slack). A reset meanwhile
// (arrivalGen) has already cleared them.
func (v *ChatView) markArriving(keys []string) {
	for _, key := range keys {
		v.arriving[key] = true
	}
	gen := v.arrivalGen
	coreglib.TimeoutAdd(arrivalMillis, func() bool {
		if gen == v.arrivalGen {
			for _, key := range keys {
				delete(v.arriving, key)
				if w := v.bound[key]; w != nil {
					w.row.RemoveCSSClass("arriving")
				}
			}
		}
		return false
	})
}

func (v *ChatView) setLoading(loading bool) {
	v.spinner.SetVisible(loading)
	v.spinner.SetSpinning(loading)
	// firstPage publishes the new rows after clearing the spinner.
	if loading {
		v.syncChannelStart()
	}
	gtk.BaseWidget(v.scroll).SetVisible(!loading)
	v.updateLatest()
}

func (v *ChatView) restoreDraft(text string) { v.input.restore(text) }

func (v *ChatView) setTyping(text string) {
	setClass(&v.subtitle.Widget, "typing", text != "")
	if text == "" {
		text = v.idleSubtitle()
	}
	v.setSubtitle(text)
	v.updateTypingBubble()
}

// Keep presence outside the message model so it cannot be selected, marked
// read or used as a paging cursor. GTK only animates the dots while mapped.
func (v *ChatView) buildTypingBubble() {
	row := gtk.NewBox(gtk.OrientationHorizontal, 8)
	row.AddCSSClass("typing-bubble")
	row.SetHAlign(gtk.AlignStart)
	// Measure the overlapping circles as one group. Paint the first
	// participant last so the leading photo is fully visible.
	const size, stride = 28, 22
	v.typingStack = gtk.NewOverlay()
	v.typingStack.AddCSSClass("typing-stack")
	v.typingMore = gtk.NewLabel("")
	v.typingMore.SetMarginStart(len(v.typingAvatars) * stride)
	v.typingMore.SetSizeRequest(size, size)
	v.typingMore.SetVAlign(gtk.AlignCenter)
	v.typingMore.SetVisible(false)
	v.typingStack.SetChild(v.typingMore)
	for i := len(v.typingAvatars) - 1; i >= 0; i-- {
		a := NewAvatar(v.c, "", "", size)
		a.box.SetHAlign(gtk.AlignStart)
		a.box.SetMarginStart(i * stride)
		a.box.SetVisible(false)
		v.typingStack.AddOverlay(a.Root)
		v.typingStack.SetMeasureOverlay(a.Root, true)
		v.typingAvatars[i] = a
	}
	row.Append(v.typingStack)
	dots := gtk.NewBox(gtk.OrientationHorizontal, 4)
	dots.SetVAlign(gtk.AlignCenter)
	dots.AddCSSClass("typing-dots")
	for range 3 {
		dot := gtk.NewBox(gtk.OrientationHorizontal, 0)
		dot.AddCSSClass("typing-dot")
		dot.SetVAlign(gtk.AlignCenter)
		dots.Append(dot)
	}
	row.Append(dots)

	v.typingBubble = gtk.NewRevealer()
	v.typingBubble.SetTransitionType(gtk.RevealerTransitionTypeSlideUp)
	v.typingBubble.SetTransitionDuration(motionBase) // css: the list's margin-bottom transition
	v.typingBubble.SetChild(row)
	v.typingBubble.SetCanTarget(false)
	v.typingBubble.SetHAlign(gtk.AlignStart)
	v.typingBubble.SetVAlign(gtk.AlignEnd)
	v.typingBubble.NotifyProperty("child-revealed", func() {
		if !v.typingBubble.RevealChild() {
			v.setTypingAvatars(nil)
		}
	})
}

func (v *ChatView) setTypingSpace(reserve bool) {
	// Keep the scrolled window full height so GTK paints the overshoot
	// behind the typing overlay, all the way down to the composer.
	setClass(&v.list.Widget, "with-typing", reserve)
	setClass(&v.typingBubble.Widget, "floating", !reserve)
}

func (v *ChatView) updateTypingBubble() {
	state := &v.ctl.typing
	ids := state.TextTypers(v.ctl.now())
	if v.detached || len(ids) == 0 {
		// Keep the avatars beside the dots until the slide finishes.
		v.typingBubble.SetRevealChild(false)
		v.list.RemoveCSSClass("with-typing")
		return
	}
	if !state.Group {
		ids = nil
	}
	v.setTypingAvatars(ids)
	v.typingBubble.SetVisible(true)
	v.typingBubble.SetRevealChild(true)
	v.setTypingSpace(v.follows(v.geom()))
}

func (v *ChatView) setTypingAvatars(ids []string) {
	v.typingStack.SetVisible(len(ids) > 0)
	for i, avatar := range v.typingAvatars {
		if i >= len(ids) {
			if avatar.id != "" {
				avatar.box.SetVisible(false)
				avatar.Update("", "")
			}
			continue
		}
		id := ids[i]
		name := v.ctl.typerName(id)
		if id != avatar.id {
			avatar.Update(id, name)
		} else if name != avatar.name {
			avatar.UpdateName(name)
		}
		avatar.box.SetTooltipText(name)
		avatar.box.SetVisible(true)
	}
	extra := len(ids) - len(v.typingAvatars)
	v.typingMore.SetVisible(extra > 0)
	if extra > 0 {
		v.typingMore.SetText("+" + strconv.Itoa(extra))
	}
}

func (v *ChatView) namesChanged() { v.restyle() }

// setDetached records that the timeline is a window not reaching the
// newest message: the view stops following the bottom and the
// return-to-latest button shows.
func (v *ChatView) setDetached(detached bool) {
	v.detached = detached
	v.updateTypingBubble()
	if detached {
		v.stick = false
	}
	v.updateLatest()
}

// showWindow reveals message id of the open chat, in a window of stored
// history around it when it is not loaded (search results); done reports
// whether it was shown.
func (v *ChatView) showWindow(id string, done func(bool)) { v.ctl.showWindow(id, done) }

// Detached reports whether the timeline is a window not reaching the
// newest message.
func (v *ChatView) Detached() bool { return v.detached }

// rebind re-renders the row of key if it is on screen.
func (v *ChatView) rebind(key string) {
	if w := v.bound[key]; w != nil {
		if r, ok := v.byKey[key]; ok {
			w.bind(r, v.isGroup)
		}
	}
}

// reveal scrolls to the row of key and highlights it for highlightTime
// (JumpToMessage). A running pin-to-bottom stops.
func (v *ChatView) reveal(key string) {
	v.revealWithMotion(key, false)
}

func (v *ChatView) revealAnimated(key string) {
	v.revealWithMotion(key, true)
}

func (v *ChatView) revealWithMotion(key string, smooth bool) {
	pos := slices.IndexFunc(v.rows, func(r view.Row) bool { return r.ContainsKey(key) })
	if pos < 0 {
		return
	}
	key = v.rows[pos].Key
	v.stopPin()
	if v.ctl.loaded {
		v.settled = true
	}
	v.stick = false // the jump is not undone by rows growing below
	v.pagingHeld = true
	v.centreReveal(key, pos, smooth)
	v.clearHighlight()
	v.highlight = key
	v.rebind(key)
	v.highlightStop = v.ctl.schedule(highlightTime, func() {
		v.highlightStop = nil
		v.clearHighlight()
	})
}

// centreReveal centres the row of key for pinFrames frames: rows around a
// jump target (a whole new window, a page of older history) have
// estimated heights until they are measured, which moves the target.
func (v *ChatView) centreReveal(key string, pos int, smooth bool) {
	v.stopReveal()
	start, target := v.adj.Value(), 0.0
	if !animationsEnabled() {
		smooth = false // reduced motion: the jump lands at once
	}
	if smooth {
		g := v.geom()
		known := false
		if w := v.bound[key]; w != nil && w.root.Mapped() {
			if b, ok := w.root.ComputeBounds(v.scroll); ok && b.Height() > 0 {
				target = g.value + float64(b.Y()) - (g.page-float64(b.Height()))/2
				known = true
			}
		}
		if !known && len(v.rows) > 1 {
			// shortcut: virtual rows have estimated heights, centreRow corrects them after the scroll.
			target = float64(pos) / float64(len(v.rows)-1) * (g.upper - g.page)
			known = true
		}
		target = max(0, min(target, g.upper-g.page))
		smooth = known && g.upper > g.page && math.Abs(target-start) > 24
		if smooth {
			v.stopMomentum()
		}
	}
	frames := pinFrames
	var began int64
	v.revealTick = v.list.AddTickCallback(func(_ gtk.Widgetter, fc gdk.FrameClocker) bool {
		if smooth {
			now := gdk.BaseFrameClock(fc).FrameTime()
			if began == 0 {
				began = now
			}
			t := min(float64(now-began)/(motionPage*1000), 1) // frame times are µs
			ease := 1 - (1-t)*(1-t)*(1-t)
			v.adj.SetValue(start + (target-start)*ease)
			if t < 1 {
				return true
			}
			smooth = false
		}
		v.centreRow(key)
		if frames--; frames > 0 {
			return true
		}
		v.revealTick = 0
		v.heldAt = v.adj.Value() // paging waits for the user to scroll
		v.reportVisible()
		v.updateLatest()
		return false
	})
}

// stopReveal ends a running centreReveal.
func (v *ChatView) stopReveal() {
	if v.revealTick != 0 {
		v.list.RemoveTickCallback(v.revealTick)
		v.revealTick = 0
	}
}

// Stop the scrolled window's deceleration tick before a jump. Otherwise
// the edge glow can pull the adjustment back to the old end on every frame.
// Restore kinetic scrolling immediately for the next gesture.
func (v *ChatView) stopMomentum() {
	v.stopCarry()
	if v.scroll.KineticScrolling() {
		v.scroll.SetKineticScrolling(false)
		v.scroll.SetKineticScrolling(true)
	}
}

// centreRow scrolls the row of key to the middle of the viewport once it is
// on screen and measured, else into view.
func (v *ChatView) centreRow(key string) {
	if w := v.bound[key]; w != nil && w.root.Mapped() {
		if b, ok := w.root.ComputeBounds(v.scroll); ok && b.Height() > 0 {
			g := v.geom()
			target := g.value + float64(b.Y()) - (g.page-float64(b.Height()))/2
			target = max(0, min(target, g.upper-g.page))
			if math.Abs(target-g.value) > 0.5 {
				v.stopMomentum()
				v.adj.SetValue(target)
			}
			return
		}
	}
	if pos := slices.IndexFunc(v.rows, func(r view.Row) bool { return r.Key == key }); pos >= 0 {
		v.stopMomentum()
		v.list.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
	}
}

// clearHighlight removes the JumpToMessage highlight.
func (v *ChatView) clearHighlight() {
	if v.highlightStop != nil {
		v.highlightStop()
		v.highlightStop = nil
	}
	if key := v.highlight; key != "" {
		v.highlight = ""
		v.rebind(key)
	}
}

// Highlighted is the row key JumpToMessage highlights ("" = none).
func (v *ChatView) Highlighted() string { return v.highlight }

// jumpTo is Host.JumpToMessage for the open chat.
func (v *ChatView) jumpTo(id string, done func(bool), animate ...bool) {
	v.ctl.jump(id, done, animate...)
}

// --- read receipts ---

// activeWindow is the part of a GtkWindow the view watches.
type activeWindow interface {
	IsActive() bool
	NotifyProperty(name string, f func()) coreglib.SignalHandle
	HandlerDisconnect(h coreglib.SignalHandle)
}

// windowFocused reports whether the window holding the view is active.
func (v *ChatView) windowFocused() bool {
	return v.focusWin != nil && v.focusWin.IsActive()
}

// watchFocus follows the window's is-active (on map): gaining focus may
// make unread messages on screen read.
func (v *ChatView) watchFocus() {
	root := gtk.BaseWidget(v.Root).Root()
	if root == nil {
		return
	}
	w, ok := root.Cast().(activeWindow)
	if !ok || w == v.focusWin {
		return
	}
	v.unwatchFocus()
	v.focusWin = w
	v.focusSig = w.NotifyProperty("is-active", v.reportVisible)
}

// unwatchFocus disconnects the is-active watcher (re-map, window gone).
func (v *ChatView) unwatchFocus() {
	if v.focusWin != nil {
		v.focusWin.HandlerDisconnect(v.focusSig)
		v.focusWin, v.focusSig = nil, 0
	}
}

// scheduleVisibleReport coalesces reportVisible calls emitted on every
// adjustment value-changed during a scroll burst. At most one idle is
// queued; GTK runs it once the high-priority scroll/frame work settles, so
// the per-row ComputeBounds scan happens once per burst (issue #171).
func (v *ChatView) scheduleVisibleReport() {
	if v.visibleIdle != 0 {
		return
	}
	v.visibleIdle = coreglib.IdleAdd(func() {
		v.visibleIdle = 0
		v.reportVisible()
	})
}

func (v *ChatView) stopVisibleReport() {
	if v.visibleIdle != 0 {
		coreglib.SourceRemove(v.visibleIdle)
		v.visibleIdle = 0
	}
}

// reportVisible passes the messages on screen to the controller, which
// sends read receipts for unread incoming ones while the window is focused.
func (v *ChatView) reportVisible() {
	if len(v.ctl.unread) == 0 || !v.focused() || !v.scroll.Mapped() {
		return
	}
	height := float32(v.scroll.Height())
	var ids []string
	for key, w := range v.bound {
		id, ok := strings.CutPrefix(key, "m_")
		if !ok || !w.root.Mapped() {
			continue
		}
		b, ok := w.root.ComputeBounds(v.scroll)
		if !ok || b.Height() <= 0 {
			continue
		}
		if y := b.Y(); y+b.Height() > 0 && y < height {
			if album := v.byKey[key].Album; len(album) > 0 {
				for _, m := range album {
					ids = append(ids, m.ID)
				}
			} else {
				ids = append(ids, id)
			}
		}
	}
	v.ctl.markVisible(ids, true)
}

// --- scrolling ---

func (v *ChatView) atBottom() bool { return v.followAt(v.geom()) }

// The typing margin changes the page size as it slides. Once the pill
// floats over history, that resize can bring the gap back under atBottomPx.
// Only resume following at the actual end, or the margin will keep reversing.
func (v *ChatView) followAt(g viewGeom) bool {
	if !g.atBottom() {
		return false
	}
	if v.typingBubble.RevealChild() && !v.list.HasCSSClass("with-typing") {
		return g.upper-(g.value+g.page) <= 1
	}
	return true
}

// viewGeom is the scroll adjustment's state.
type viewGeom struct{ value, upper, page float64 }

func (v *ChatView) geom() viewGeom {
	return viewGeom{v.adj.Value(), v.adj.Upper(), v.adj.PageSize()}
}

func (g viewGeom) atBottom() bool {
	return g.upper <= 0 || g.value+g.page >= g.upper-atBottomPx
}

// keepBottom keeps a view that sat at the bottom there when rows change
// height in place (a reaction pill, a link preview's poster, a picture or
// a quote resolving) or the viewport shrinks: the content's end would
// otherwise slide out of view. It runs on every adjustment change. A
// change of value alone is a scroll (the user's, a jump, or ours) and
// decides whether the view follows (see followAt). A change of the
// content or viewport size leaves that decision
// alone, even when the list moved the value with it (GtkListView
// re-anchors on relayout, often upwards), and scrolls a following view
// back to the end. reveal (a jump) stops following explicitly. It
// reports whether it scrolled: the value-changed it caused has run
// scrolled already.
func (v *ChatView) keepBottom() bool {
	leaving := v.isLeaving() // before seen moves on: a lapse reads the view at rest
	prev, g := v.seen, v.geom()
	v.seen = g
	if leaving {
		v.stillLeaving(prev, g)
		return false
	}
	switch {
	case g.upper == prev.upper && g.page == prev.page:
		v.stick = !v.detached && v.followAt(g) // a detached window has no bottom to follow
	case v.stick && g.upper-(g.value+g.page) > 0.5:
		if g.page != prev.page {
			// Keep GTK's row anchor at the end during a viewport resize.
			v.scrollEnd()
		} else {
			v.adj.SetValue(g.upper - g.page)
		}
		return true
	}
	return false
}

// pinToBottom scrolls to the last row and keeps it there for a few frames
// while row heights are measured.
func (v *ChatView) pinToBottom() {
	v.stopReveal()
	v.pinning = pinFrames
	v.scrollEnd()
	v.watchStall()
	if v.tickID != 0 {
		return
	}
	v.tickID = v.list.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		v.ticked = true
		v.scrollEnd()
		v.pinning--
		if v.pinning > 0 {
			return true
		}
		v.tickID = 0
		v.stopStall()
		if v.ctl.loaded {
			v.settled = true
			v.maybeLoadOlder()
			v.reportVisible()
		}
		v.updateLatest()
		return false
	})
}

// watchStall settles the view when the running pin gets no frame for
// pinStall: the frame clock of a hidden or occluded window stops, and
// Loaded must not wait for it. The pin itself stays (paging waits for it)
// and finishes when frames resume. The watch is a one-shot timer re-armed
// only while frames still come, and ends with the pin: none outlives it.
func (v *ChatView) watchStall() {
	if v.stall != nil {
		return
	}
	v.ticked = false
	v.stall = v.ctl.schedule(pinStall, func() {
		v.stall = nil
		switch {
		case v.tickID == 0:
		case v.ticked:
			v.watchStall()
		case v.ctl.loaded:
			v.settled = true
		}
	})
}

func (v *ChatView) stopStall() {
	if v.stall != nil {
		v.stall()
		v.stall = nil
	}
}

// stopPin ends a running pin-to-bottom and its stall watch.
func (v *ChatView) stopPin() {
	if v.tickID != 0 {
		v.list.RemoveTickCallback(v.tickID)
		v.tickID = 0
	}
	v.stopStall()
	v.pinning = 0
}

func (v *ChatView) scrollEnd() {
	v.stick = true
	v.userScroll.leaving = false
	if n := v.keys.NItems(); n > 0 {
		v.list.ScrollTo(n-1, gtk.ListScrollNone, nil)
	}
	if upper, page := v.adj.Upper(), v.adj.PageSize(); upper > page {
		v.adj.SetValue(upper - page)
	}
}

// scrolled runs when the viewport moves or the content size changes.
func (v *ChatView) scrolled() {
	v.noteMotion()
	if v.keepBottom() {
		return // the nested scrolled (value-changed) did the rest
	}
	if v.pagingHeld && v.revealTick == 0 && math.Abs(v.adj.Value()-v.heldAt) > v.adj.PageSize()/2 {
		v.pagingHeld = false // moved away from the revealed row (scrollbar, keys)
	}
	v.maybeLoadOlder()
	v.maybeLoadNewer()
	v.scheduleVisibleReport() // coalesce the per-frame bounds scan
	v.updateLatest()
}

// dragReleasePx is how far a drag in the timeline moves before it counts
// as the user scrolling (a click wobbles a few px).
const dragReleasePx = 8

// timelineKey releases held paging on a key that scrolls the timeline;
// the key is never consumed (the list and the scrolled window scroll).
func (v *ChatView) timelineKey(keyval uint) bool {
	switch keyval {
	case gdk.KEY_Page_Up, gdk.KEY_Home, gdk.KEY_Up, gdk.KEY_KP_Page_Up, gdk.KEY_KP_Home, gdk.KEY_KP_Up:
		v.userScrollBy(-1)
	case gdk.KEY_Page_Down, gdk.KEY_End, gdk.KEY_Down, gdk.KEY_KP_Page_Down, gdk.KEY_KP_End, gdk.KEY_KP_Down:
		v.userScrollBy(1)
	}
	return false
}

// userScrolled releases paging held at a revealed row and pages when the
// view is near an end (a scroll gesture, a scrolling key, a drag, an
// overshoot).
func (v *ChatView) userScrolled() {
	if v.revealTick != 0 {
		v.stopReveal()
		v.pagingHeld = false
	}
	if !v.pagingHeld {
		return
	}
	v.pagingHeld = false
	v.maybeLoadOlder()
	v.maybeLoadNewer()
}

// maybeLoadNewer pages in newer history of a detached window when the
// viewport nears the bottom.
func (v *ChatView) maybeLoadNewer() {
	if !v.detached || !v.settled || v.pinning > 0 || v.revealTick != 0 || v.pagingHeld {
		return
	}
	if g := v.geom(); g.upper-(g.value+g.page) < loadOlderPx {
		v.ctl.loadNewer()
	}
}

// maybeLoadOlder pages in history when the viewport nears the top.
func (v *ChatView) maybeLoadOlder() {
	if !v.settled || v.pinning > 0 || v.revealTick != 0 || v.pagingHeld || v.olderSettling() {
		return
	}
	if v.adj.Value() < loadOlderPx && v.ctl.loadOlder() {
		v.flingStarted()
	}
}
