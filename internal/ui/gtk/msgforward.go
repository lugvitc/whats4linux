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

// Forwarding starts with a timeline selection. The recipient picker accepts
// direct and group chats, up to the strictest limit in the selection:
// view.ForwardLimit (one for a message forwarded many
// times). On partial failure the picker keeps only the unsent chats
// when the backend supports retrying the original message IDs.

const (
	actionForward  = "forward"
	orderForward   = 25
	forwardTimeout = 60 * time.Second
	// forwardSendTimeout bounds one forward: old media is downloaded and
	// uploaded again first (up to 100 MB), then each copy is sent.
	forwardSendTimeout = 5 * time.Minute
	forwardListHeight  = 700
	forwardExtKey      = "w3.forward"
)

// iconMsgForward is Material "forward" (the arrow WhatsApp's menu shows).
var iconMsgForward = iconDef{24, "M14 8V4l7 7-7 7v-4.1c-5 0-8.5 1.6-11 5.1 1-5 4-10 11-11z"}

func init() { registerForwardExtensions() }

// registerForwardExtensions registers the forward action (init; tests
// call it after isolateExtensions).
func registerForwardExtensions() {
	registerMessageAction(MessageAction{ID: actionForward, Label: "Forward", Icon: &iconMsgForward, Order: orderForward,
		Visible: forwardVisible, Activate: startForward})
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
		if c.ID != "" && !c.IsParent && (c.Kind == model.ChatDirect || c.Kind == model.ChatGroup) {
			out = append(out, c)
		}
	}
	return out
}

// filterForwardChats keeps the chats whose name (case-insensitive) or
// number contains query (trimmed; "" keeps all).
func filterForwardChats(all []model.Chat, query string) []model.Chat {
	return searchForwardChats(all, nil, query)
}

func searchForwardChats(all []model.Chat, contacts map[string]string, query string) []model.Chat {
	q := contactShareFold(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	digits := contactShareQueryDigits(q)
	out := make([]model.Chat, 0, len(all))
	for _, c := range all {
		if strings.Contains(contactShareFold(c.Name), q) ||
			(digits != "" && (strings.Contains(view.JIDUser(c.ID), digits) || strings.Contains(contacts[c.ID], digits))) {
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
	h      *Host
	chat   model.Chat
	msg    model.Message
	limit  int
	link   string
	batch  []model.Message
	modal  *pollModal
	source *messageSelection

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
	spaceKeys      *gtk.EventControllerKey
	summary        *gtk.Label
	footer, extras *gtk.Box
	newGroup       *gtk.Button
	self           string
	contacts       map[string]string
	firstContact   int
	send           *gtk.Button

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
	avatar    *Avatar
	item      *gtk.ListItem
	box, line *gtk.Box
	check     *gtk.CheckButton
	name      *gtk.Label
	sub       *gtk.Label
	heading   *gtk.Label
	id        string
	pos       int // index in shown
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
	d.self = h.SelfJID()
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
		heading = i18n.Tf("Forward %d messages to", len(d.batch))
		if isChannelID(d.chat.ID) {
			heading = i18n.Tf("Forward %d updates to", len(d.batch))
		}
	}
	title := composerDialogHeader(heading, d.close)
	title.ReorderChildAfter(title.LastChild(), nil)
	if _, ok := d.h.Backend().(model.GroupManager); ok && d.h.sidebar != nil {
		d.newGroup = callsButton(iconNewGroup, i18n.T("New group"), "header-button", d.createGroup)
		title.Append(d.newGroup)
	}

	// A search box to assistive technologies (a bare GtkText inside a
	// GtkEntry has no role: a11y_nav.go).
	d.search = newSearchText()
	d.search.AddCSSClass("contact-share-search")
	setSearchHint(d.search, i18n.T("Search name or number"))
	d.search.ConnectActivate(func() {
		if len(d.shown) == 1 && d.toggle(0) {
			d.search.SetText("")
		}
	})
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
	d.extras = gtk.NewBox(gtk.OrientationVertical, 0)
	d.buildStatusShortcut()
	scroll.SetChild(d.list)
	d.installRecipientDrag()

	d.stack = gtk.NewStack()
	d.stack.AddCSSClass("contact-share-body")
	d.stack.SetVExpand(true)
	// Reserve a fixed space shared by the list and confirmation controls.
	// Checking a row must not move the next recipient under the pointer.
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.SetSizeRequest(-1, min(forwardListHeight, max(150, d.h.Window().Height()-245)))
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

	d.send.SetChild(newIcon(iconChatSend, 22, ""))
	d.send.SetTooltipText(i18n.T("Send"))
	setAccessibleLabel(d.send, i18n.T("Send"))
	d.send.SetVAlign(gtk.AlignCenter)
	d.send.ConnectClicked(d.submit)
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("forward-footer")
	footer.Append(d.summary)
	footer.Append(d.send)
	d.footer = footer

	card := pollNewDialogBox()
	card.AddCSSClass("contact-share")
	card.AddCSSClass("forward-dialog")
	pollA11yLabel(card, heading)
	card.SetSizeRequest(min(456, max(320, d.h.Window().Width()-20)), -1)
	card.Append(title)
	card.Append(dialogSearch(d.search))
	body.Append(d.extras)
	body.Append(d.stack)
	body.Append(d.errLabel)
	body.Append(d.hint)
	body.Append(footer)
	card.Append(body)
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
	r.line = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.line.AddCSSClass("contact-share-row")
	r.line.Append(r.check)
	r.avatar = NewAvatar(d.h.Context(), "", "", 48)
	r.line.Append(r.avatar.Root)
	labels := gtk.NewBox(gtk.OrientationVertical, 4)
	labels.SetVAlign(gtk.AlignCenter)
	labels.SetHExpand(true)
	labels.Append(r.name)
	r.sub = gtk.NewLabel("")
	r.sub.SetXAlign(0)
	r.sub.SetEllipsize(pango.EllipsizeEnd)
	r.sub.AddCSSClass("contact-share-phone")
	labels.Append(r.sub)
	r.line.Append(labels)
	r.box = gtk.NewBox(gtk.OrientationVertical, 0)
	r.heading = callsLabel("", "forward-section")
	r.box.Append(r.heading)
	r.box.Append(r.line)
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
	name := d.names[c.ID]
	sub := ""
	if d.self != "" && sameUser(d.self, c.ID) {
		sub = i18n.T("Message yourself")
	} else if c.Kind == model.ChatGroup {
		sub = c.ParentName
		if sub == "" {
			sub = i18n.T("Group")
		}
	}
	r.sub.SetText(sub)
	r.sub.SetVisible(sub != "")
	heading := ""
	if i == d.firstContact {
		heading = i18n.T("Contacts")
	} else if i == 0 {
		heading = i18n.T("Recent chats")
	}
	r.heading.SetText(heading)
	r.heading.SetVisible(heading != "")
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
	enabled := on || len(d.selected) < d.limit
	r.check.SetSensitive(enabled)
	r.box.SetOpacity(1)
	if !enabled {
		r.box.SetOpacity(.5)
	}
}

// load reads the chats off the main thread.
func (d *forwardDialog) load() {
	b, c := d.h.Backend(), d.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), forwardTimeout)
		defer cancel()
		list, err := b.ListChats(ctx)
		var contacts []model.Contact
		if svc, ok := b.(model.ContactShare); ok && err == nil {
			contacts, _ = svc.ShareableContacts(ctx)
		}
		c.Post(func() {
			if d.closed {
				return
			}
			list, d.contacts = withForwardContacts(list, contacts)
			d.loadedChats(list, err)
		})
	}()
}

func (d *forwardDialog) loadedChats(list []model.Chat, err error) {
	if d.closed {
		return
	}
	d.loaded, d.loadErr, d.all = true, err != nil, forwardTargetChats(list)
	if d.self != "" {
		if i := slices.IndexFunc(d.all, func(c model.Chat) bool { return sameUser(c.ID, d.self) }); i >= 0 {
			me := d.all[i]
			copy(d.all[1:i+1], d.all[:i])
			d.all[0] = me
			delete(d.contacts, me.ID)

		}
	}
	for _, c := range d.all {
		name := forwardChatName(c)
		if d.self != "" && sameUser(d.self, c.ID) && !strings.HasSuffix(name, "(You)") {
			name = i18n.Tf("%s (You)", name)
		}
		d.names[c.ID] = name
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
	d.shown = searchForwardChats(d.all, d.contacts, d.search.Text())
	d.firstContact = slices.IndexFunc(d.shown, func(c model.Chat) bool { _, ok := d.contacts[c.ID]; return ok })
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
	d.summary.SetTooltipText(strings.Join(names, ", "))
	d.footer.SetVisible(len(names) != 0)
	d.extras.SetVisible(d.loaded && d.search.Text() == "" && d.retryIDs == nil)
	d.extras.SetSensitive(len(names) == 0 && !d.sending)
	if d.newGroup != nil {
		d.newGroup.SetSensitive(!d.sending && len(names) < d.limit && d.retryIDs == nil)
	}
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
	if d.search.HasFocus() {
		d.modal.win.SetFocus(nil)
	}
	d.errLabel.SetVisible(false)
	d.render()
	c, chatID, msgID, to := d.h.Context(), d.chat.ID, d.msg.ID, slices.Clone(d.selected)
	retryIDs := d.retryIDs
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), forwardSendTimeout)
		defer cancel()
		if d.link != "" || len(d.batch) > 0 {
			sent, err := d.sendForwardBatch(ctx, f, to)
			c.Post(func() {
				if err == nil || sent == 0 {
					d.done(nil, err)
					return
				}
				d.finishSelection()
				if !d.closed {
					d.close()
				}
				d.h.Toast(i18n.T("Forwarding stopped. Check the destination chats before trying again."))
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
		d.finishSelection()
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
			d.send.SetChild(newIcon(iconMediaRetry, 22, ""))
			d.send.SetTooltipText(i18n.T("Retry"))
			setAccessibleLabel(d.send, i18n.T("Retry"))
			d.search.SetText("")
			d.errLabel.SetText(text)
			d.errLabel.SetVisible(true)
			d.filter()
			return
		}
	}
	if d.closed || len(stored) > 0 {
		if len(stored) > 0 {
			d.finishSelection()
		}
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

func (d *forwardDialog) close() {
	if !d.closed && d.search.HasFocus() {
		d.modal.win.SetFocus(nil)
	}
	d.modal.close()
}

func shareChannelLink(h *Host, m model.ChannelSummary) {
	if m.Link == "" {
		h.Toast(i18n.T("Channel link unavailable. Please try again."))
		return
	}
	showForwardPicker(h, channelChat(m), model.Message{}, nil, m.Link, nil)
}

// Both the share sheet and the update picker require the user to choose
// destinations and press Send. Never retry a partially sent batch automatically.
func (d *forwardDialog) sendForwardBatch(ctx context.Context, f model.MessageForwarder, to []string) (int, error) {
	sent := 0
	if d.link != "" {
		for _, id := range to {
			if _, err := d.h.Backend().SendText(ctx, id, d.link); err != nil {
				return sent, err
			}
			sent++
		}
		return sent, nil
	}
	for _, msg := range d.batch {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		stored, err := f.ForwardMessage(ctx, d.chat.ID, msg.ID, to)
		if err != nil {
			return sent + len(stored), err
		}
		sent += len(to)
	}
	return sent, nil
}

func (d *forwardDialog) finishSelection() {
	if v := d.h.chat; d.source != nil && v != nil && v.selection == d.source && v.ChatID() == d.chat.ID {
		v.selectMessages(false)
	}
}
