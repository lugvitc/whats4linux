package gtkui

import (
	"context"
	"errors"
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

// Forwarding (wave 3; WhatsApp: "Forward" → pick up to five chats →
// Send). The "forward" message action opens a dialog listing the direct
// and group chats with a search; rows are checked to select, at most
// view.ForwardLimit of the message (one for a message forwarded many
// times). On partial failure the picker keeps only the unsent chats
// when the backend supports retrying the original message IDs.

const (
	actionForward  = "forward"
	orderForward   = 25
	forwardTimeout = 60 * time.Second
	// forwardSendTimeout bounds one forward: old media is downloaded and
	// uploaded again first (up to 100 MB), then each copy is sent.
	forwardSendTimeout = 5 * time.Minute
	forwardListHeight  = 360
	forwardExtKey      = "w3.forward"
)

// iconMsgForward is Material "forward" (the arrow WhatsApp's menu shows).
var iconMsgForward = iconDef{24, "M14 8V4l7 7-7 7v-4.1c-5 0-8.5 1.6-11 5.1 1-5 4-10 11-11z"}

func init() { registerForwardExtensions() }

// registerForwardExtensions registers the forward action (init; tests
// call it after isolateExtensions).
func registerForwardExtensions() {
	registerMessageAction(MessageAction{ID: actionForward, Label: "Forward", Icon: &iconMsgForward, Order: orderForward,
		Visible: forwardVisible, Activate: func(a MessageActionCtx) { openForwardDialog(a.Host, a.Chat, a.Msg) }})
}

// forwarderOf is the backend's model.MessageForwarder (nil without).
func forwarderOf(h *Host) model.MessageForwarder {
	if h == nil {
		return nil
	}
	f, _ := h.Backend().(model.MessageForwarder)
	return f
}

// forwardVisible: the backend forwards and view.CanForward allows it.
func forwardVisible(a MessageActionCtx) bool {
	return forwarderOf(a.Host) != nil && view.CanForward(a.Msg)
}

// forwardTargetChats is the forward dialog's list: direct and group chats
// (not channels, broadcasts, communities or status), in the backend's
// order.
func forwardTargetChats(all []model.Chat) []model.Chat {
	out := make([]model.Chat, 0, len(all))
	for _, c := range all {
		if c.ID != "" && (c.Kind == model.ChatDirect || c.Kind == model.ChatGroup) {
			out = append(out, c)
		}
	}
	return out
}

// filterForwardChats keeps the chats whose name (case-insensitive) or
// number contains query (trimmed; "" keeps all).
func filterForwardChats(all []model.Chat, query string) []model.Chat {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	digits := strings.TrimLeft(q, "+")
	out := make([]model.Chat, 0, len(all))
	for _, c := range all {
		if strings.Contains(strings.ToLower(c.Name), q) ||
			(digits != "" && strings.Contains(view.JIDUser(c.ID), digits)) {
			out = append(out, c)
		}
	}
	return out
}

// forwardChatName is a chat's display name in the dialog.
func forwardChatName(c model.Chat) string {
	if strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	return jidFallbackName(c.ID)
}

// forwardErrorText is the error a failed forward shows.
func forwardErrorText(err error) string {
	switch {
	case errors.Is(err, model.ErrOffline):
		return i18n.T("Couldn't forward the message. Check your connection.")
	case errors.Is(err, model.ErrTooLarge):
		return i18n.T("File too large to forward")
	case errors.Is(err, model.ErrNotAllowed):
		return i18n.T("This message can't be forwarded")
	case errors.Is(err, model.ErrExpired):
		return i18n.T("Media expired")
	}
	return i18n.T("Couldn't forward the message")
}

// forwardState is the per-account state (Host.Ext): the open dialog.
type forwardState struct{ dialog *forwardDialog }

func forwardStateOf(h *Host) *forwardState {
	return hostExt(h, forwardExtKey, func() *forwardState { return &forwardState{} })
}

// forwardDialog is the open forward dialog.
type forwardDialog struct {
	h     *Host
	chat  model.Chat
	msg   model.Message
	limit int
	link  string
	batch []model.Message
	modal *pollModal

	search   *gtk.Text
	hint     *gtk.Label
	errLabel *gtk.Label
	stack    *gtk.Stack
	spinner  *gtk.Spinner
	empty    *gtk.Label
	keys     *gtk.StringList
	list     *gtk.ListView
	rows     map[uintptr]*forwardRow
	// spaceKeys toggles the focused row on Space (capture phase: before
	// the list item's own Space binding, which selects in the model).
	spaceKeys *gtk.EventControllerKey
	summary   *gtk.Label
	send      *gtk.Button

	all, shown []model.Chat
	selected   []string          // chat IDs in selection order
	retryIDs   map[string]string // failed destination -> original message ID
	names      map[string]string
	loaded     bool
	loadErr    bool
	sending    bool
	closed     bool
	ready      func(*forwardDialog) // runs once the chats are shown (tests)
}

// forwardRow is one list row.
type forwardRow struct {
	avatar *Avatar
	item   *gtk.ListItem
	box    *gtk.Box
	check  *gtk.CheckButton
	name   *gtk.Label
	id     string
	pos    int // index in shown
}

// openForwardDialog opens the forward dialog for m of chat (one at a
// time).
func openForwardDialog(h *Host, chat model.Chat, m model.Message) *forwardDialog {
	return forwardOpen(h, chat, m, nil)
}

func forwardOpen(h *Host, chat model.Chat, m model.Message, ready func(*forwardDialog)) *forwardDialog {
	if h == nil || chat.ID == "" || m.ID == "" || forwarderOf(h) == nil {
		return nil
	}
	return showForwardPicker(h, chat, m, ready, "", nil)
}

func showForwardPicker(h *Host, chat model.Chat, m model.Message, ready func(*forwardDialog), link string, batch []model.Message) *forwardDialog {
	st := forwardStateOf(h)
	if st.dialog != nil {
		return nil
	}
	d := &forwardDialog{h: h, chat: chat, msg: m, limit: view.ForwardLimit(m), rows: map[uintptr]*forwardRow{},
		names: map[string]string{}, ready: ready}
	d.link, d.batch = link, batch
	for _, item := range batch {
		d.limit = min(d.limit, view.ForwardLimit(item))
	}
	card := d.build()
	d.modal = pollShowModal(h, "contact-share-scrim", card, func() {
		d.closed = true
		if st := forwardStateOf(h); st.dialog == d {
			st.dialog = nil
		}
	})
	if d.modal == nil {
		return nil
	}
	st.dialog = d
	d.render()
	d.search.GrabFocus()
	d.load()
	return d
}

func (d *forwardDialog) build() gtk.Widgetter {
	heading := i18n.T("Forward message to")
	if d.link != "" {
		heading = i18n.T("Send link to")
	} else if len(d.batch) > 1 {
		heading = i18n.T("Forward updates to")
	}
	title := composerDialogHeader(heading, d.close)

	// A search box to assistive technologies (a bare GtkText inside a
	// GtkEntry has no role: a11y_nav.go).
	d.search = newSearchText()
	d.search.AddCSSClass("contact-share-search")
	setSearchHint(d.search, i18n.T("Search chats"))
	d.search.ConnectChanged(d.filter)

	d.hint = gtk.NewLabel("")
	d.hint.AddCSSClass("forward-hint")
	d.hint.SetXAlign(0)
	d.hint.SetWrap(true)
	d.hint.SetVisible(false)

	d.errLabel = gtk.NewLabel("")
	d.errLabel.AddCSSClass("contact-share-error")
	d.errLabel.SetXAlign(0)
	d.errLabel.SetWrap(true)
	d.errLabel.SetWrapMode(pango.WrapWordChar)
	d.errLabel.SetVisible(false)

	d.spinner = gtk.NewSpinner()
	d.spinner.SetSizeRequest(24, 24)
	d.spinner.SetHAlign(gtk.AlignCenter)
	d.spinner.SetVAlign(gtk.AlignStart)
	d.spinner.SetMarginTop(24)
	d.spinner.Start()

	d.empty = gtk.NewLabel("")
	d.empty.AddCSSClass("contact-share-empty")
	d.empty.SetVAlign(gtk.AlignStart)
	d.empty.SetMarginTop(24)

	d.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(d.setupRow)
	factory.ConnectBind(d.bindRow)
	factory.ConnectTeardown(func(obj *coreglib.Object) { delete(d.rows, obj.Native()) })
	d.list = gtk.NewListView(gtk.NewNoSelection(d.keys), &factory.ListItemFactory)
	d.list.AddCSSClass("contact-share-list")
	d.list.AddCSSClass("forward-list")
	d.list.SetSingleClickActivate(true)
	d.list.ConnectActivate(func(pos uint) { d.toggle(int(pos)) })
	d.list.SetTabBehavior(gtk.ListTabItem) // Tab leaves the list; arrows move between rows
	d.spaceKeys = gtk.NewEventControllerKey()
	d.spaceKeys.SetPropagationPhase(gtk.PhaseCapture)
	d.spaceKeys.ConnectKeyPressed(d.spaceKey)
	d.list.AddController(d.spaceKeys)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(d.list)

	d.stack = gtk.NewStack()
	d.stack.AddCSSClass("contact-share-body")
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(forwardListHeight)
	d.stack.AddNamed(d.spinner, "loading")
	d.stack.AddNamed(d.empty, "empty")
	d.stack.AddNamed(scroll, "list")

	d.summary = gtk.NewLabel("")
	d.summary.AddCSSClass("forward-summary")
	d.summary.SetXAlign(0)
	d.summary.SetHExpand(true)
	d.summary.SetEllipsize(pango.EllipsizeEnd)
	d.send = gtk.NewButton()
	d.send.AddCSSClass("forward-send")

	d.send.SetLabel(i18n.T("Send"))
	d.send.ConnectClicked(d.submit)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("forward-footer")
	footer.Append(d.summary)
	footer.Append(d.send)

	card := pollNewDialogBox()
	card.AddCSSClass("contact-share")
	card.AddCSSClass("forward-dialog")
	pollA11yLabel(card, heading)
	card.SetSizeRequest(448, -1)
	card.Append(title)
	card.Append(dialogSearch(d.search))
	card.Append(d.hint)
	card.Append(d.errLabel)
	card.Append(d.stack)
	card.Append(footer)
	return card
}

func (d *forwardDialog) setupRow(obj *coreglib.Object) {
	li := chatListItem(obj)
	r := &forwardRow{item: li, pos: -1}
	r.check = gtk.NewCheckButton()
	r.check.AddCSSClass("forward-check")
	r.check.SetCanTarget(false) // the row's activation toggles it
	r.check.SetCanFocus(false)
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("contact-share-name")
	r.name.SetXAlign(0)
	r.name.SetHExpand(true)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.box = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.box.AddCSSClass("contact-share-row")
	r.box.Append(r.check)
	r.avatar = NewAvatar(d.h.Context(), "", "", 40)
	r.box.Append(r.avatar.Root)
	r.box.Append(r.name)
	li.SetChild(r.box)
	d.rows[obj.Native()] = r
}

func (d *forwardDialog) bindRow(obj *coreglib.Object) {
	r := d.rows[obj.Native()]
	so, ok := chatListItem(obj).Item().Cast().(*gtk.StringObject)
	if r == nil || !ok {
		return
	}
	i, err := strconv.Atoi(so.String())
	if err != nil || i < 0 || i >= len(d.shown) {
		return
	}
	c := d.shown[i]
	r.id, r.pos = c.ID, i
	name := forwardChatName(c)
	r.avatar.Update(c.ID, name)
	r.name.SetText(name)
	// Screen readers read the row and its checkbox by the chat's name.
	r.item.SetAccessibleLabel(name)
	setAccessibleLabel(r.check, name)
	d.syncRow(r)
}

// syncRow shows r's check state; unchecked rows are dimmed once the limit
// is reached.
func (d *forwardDialog) syncRow(r *forwardRow) {
	on := slices.Contains(d.selected, r.id)
	r.check.SetActive(on)
	r.check.SetSensitive(on || len(d.selected) < d.limit)
}

// load reads the chats off the main thread.
func (d *forwardDialog) load() {
	b, c := d.h.Backend(), d.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), forwardTimeout)
		defer cancel()
		list, err := b.ListChats(ctx)
		c.Post(func() { d.loadedChats(list, err) })
	}()
}

func (d *forwardDialog) loadedChats(list []model.Chat, err error) {
	if d.closed {
		return
	}
	d.loaded, d.loadErr, d.all = true, err != nil, forwardTargetChats(list)
	for _, c := range d.all {
		d.names[c.ID] = forwardChatName(c)
	}
	d.filter()
	if d.ready != nil {
		ready := d.ready
		d.ready = nil
		ready(d)
	}
}

// filter applies the search to the list.
func (d *forwardDialog) filter() {
	if !d.loaded || d.loadErr {
		d.render()
		return
	}
	d.shown = filterForwardChats(d.all, d.search.Text())
	keys := make([]string, len(d.shown))
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	d.keys.Splice(0, d.keys.NItems(), keys)
	d.render()
}

// spaceKey toggles the focused row on a plain Space, like a check list
// (the row's Return activation toggles too); it reports whether it did.
func (d *forwardDialog) spaceKey(keyval, _ uint, state gdk.ModifierType) bool {
	if keyval != gdk.KEY_space && keyval != gdk.KEY_KP_Space {
		return false
	}
	if state&gtk.AcceleratorGetDefaultModMask() != 0 {
		return false
	}
	for _, r := range d.rows {
		if p := gtk.BaseWidget(r.box).Parent(); r.pos >= 0 && p != nil && gtk.BaseWidget(p).HasFocus() {
			d.toggle(r.pos)
			return true
		}
	}
	return false
}

// toggle selects or deselects shown[i] (within the limit).
func (d *forwardDialog) toggle(i int) bool {
	if d.sending || d.closed || i < 0 || i >= len(d.shown) {
		return false
	}
	id := d.shown[i].ID
	if j := slices.Index(d.selected, id); j >= 0 {
		d.selected = slices.Delete(d.selected, j, j+1)
	} else if len(d.selected) < d.limit {
		d.selected = append(d.selected, id)
	} else {
		return false
	}
	d.render()
	return true
}

// render shows the loading/empty/list state, the selection summary, the
// limit hint and the Send button's state.
func (d *forwardDialog) render() {
	if d.loaded {
		d.spinner.Stop()
	}
	switch {
	case !d.loaded:
		d.stack.SetVisibleChildName("loading")
	case d.loadErr:
		d.empty.SetText(i18n.T("Failed to load chats"))
		d.stack.SetVisibleChildName("empty")
	case len(d.shown) == 0:
		d.empty.SetText(i18n.T("No chats found"))
		d.stack.SetVisibleChildName("empty")
	default:
		d.stack.SetVisibleChildName("list")
	}
	names := make([]string, 0, len(d.selected))
	for _, id := range d.selected {
		names = append(names, d.names[id])
	}
	d.summary.SetText(strings.Join(names, ", "))
	full := len(d.selected) >= d.limit
	switch {
	case full && d.limit == 1:
		d.hint.SetText(i18n.T("Messages forwarded many times can be shared with one chat at a time"))
	case full:
		d.hint.SetText(i18n.Tf("You can share with up to %d chats", d.limit))
	}
	d.hint.SetVisible(full)
	d.send.SetSensitive(len(d.selected) > 0 && !d.sending)
	d.list.SetSensitive(!d.sending)
	d.search.SetSensitive(!d.sending)
	for _, r := range d.rows {
		d.syncRow(r)
	}
}

// submit forwards to the selected chats off the main thread.
func (d *forwardDialog) submit() {
	if d.sending || d.closed || len(d.selected) == 0 {
		return
	}
	f := forwarderOf(d.h)
	if f == nil && d.link == "" {
		return
	}
	d.sending = true
	d.errLabel.SetVisible(false)
	d.render()
	c, chatID, msgID, to := d.h.Context(), d.chat.ID, d.msg.ID, slices.Clone(d.selected)
	retryIDs := d.retryIDs
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), forwardSendTimeout)
		defer cancel()
		if d.link != "" || len(d.batch) > 0 {
			err := d.sendChannelItems(ctx, f, to)
			c.Post(func() {
				if !d.closed {
					d.close()
				}
				if err != nil {
					d.h.Toast(i18n.T("Couldn’t send all updates. Check the destination chats."))
				}
			})
			return
		}
		stored, err := forwardSelected(ctx, f, chatID, msgID, to, retryIDs)
		c.Post(func() { d.done(stored, err) })
	}()
}

// After partial success only failed destinations remain selectable.
// Backends without same-ID retry close the dialog to avoid duplicates.
func (d *forwardDialog) done(stored []model.Message, err error) {
	if err == nil {
		if !d.closed {
			d.close()
		}
		return
	}
	text := forwardErrorText(err)
	if slices.ContainsFunc(stored, func(m model.Message) bool { return m.Status != model.StatusFailed }) {
		text = i18n.T("Couldn't forward the message to every chat")
	}
	if !d.closed && len(stored) > 0 && len(d.selected) > 0 {
		if _, ok := forwarderOf(d.h).(model.MessageRetrier); ok && d.keepFailures(stored) {
			d.sending = false
			d.send.SetLabel(i18n.T("Retry"))
			d.search.SetText("")
			d.errLabel.SetText(text)
			d.errLabel.SetVisible(true)
			d.filter()
			return
		}
	}
	if d.closed || len(stored) > 0 {
		if !d.closed {
			d.close()
		}
		d.h.Toast(text)
		return
	}
	d.sending = false
	d.errLabel.SetText(text)
	d.errLabel.SetVisible(true)
	d.render()
}

func (d *forwardDialog) close() { d.modal.close() }
