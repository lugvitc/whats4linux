package gtkui

import (
	"context"
	"slices"
	"strconv"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The share-contact dialog (React ContactShareDialog.tsx): a search
// entry over the address book; clicking a contact sends it as a contact
// card and closes the dialog.

const (
	contactShareTimeout    = 30 * time.Second
	contactShareListHeight = 360
	contactShareExtKey     = "m6.contactshare"
)

// contactShareState is the per-account state (Host.Ext): the open dialog.
type contactShareState struct{ dialog *contactShareDialog }

func contactShareStateOf(h *Host) *contactShareState {
	return hostExt(h, contactShareExtKey, func() *contactShareState { return &contactShareState{} })
}

// contactShareDialog is the open share-contact dialog.
type contactShareDialog struct {
	h        *Host
	chat     model.Chat
	modal    *pollModal
	search   *gtk.Entry
	errLabel *gtk.Label
	stack    *gtk.Stack
	spinner  *gtk.Spinner
	empty    *gtk.Label
	keys     *gtk.StringList
	list     *gtk.ListView
	rows     map[uintptr]*contactShareRow

	all, shown     []model.Contact
	loaded         bool // ShareableContacts answered (ok or not)
	loadErr        bool
	sending        bool
	sendingJID     string
	closed         bool
	ready          func(*contactShareDialog) // runs once the contacts are shown (screenshots)
	searchDebounce searchDebouncer[[]model.Contact]
}

// contactShareRow is one list row.
type contactShareRow struct {
	avatar      *Avatar
	name, phone *gtk.Label
	spinner     *gtk.Spinner
	jid         string
}

// openContactShareDialog opens the share-contact dialog for chat (one at
// a time).
func openContactShareDialog(h *Host, chat model.Chat) { contactShareOpen(h, chat, nil) }

func contactShareOpen(h *Host, chat model.Chat, ready func(*contactShareDialog)) *contactShareDialog {
	if h == nil || chat.ID == "" {
		return nil
	}
	st := contactShareStateOf(h)
	if st.dialog != nil {
		return nil
	}
	d := &contactShareDialog{h: h, chat: chat, rows: map[uintptr]*contactShareRow{}, ready: ready}
	card := d.build()
	d.modal = pollShowModal(h, "contact-share-scrim", card, func() {
		d.closed = true
		d.searchDebounce.cancel()
		if st := contactShareStateOf(h); st.dialog == d {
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

func (d *contactShareDialog) build() gtk.Widgetter {
	title := composerDialogHeader(i18n.T("Share contact"), d.close)

	d.search = gtk.NewEntry()
	d.search.AddCSSClass("contact-share-search")
	d.search.SetPlaceholderText(i18n.T("Search contacts"))
	d.search.ConnectChanged(d.filter)
	d.search.ConnectActivate(func() {
		if len(d.shown) > 0 {
			d.share(0)
		}
	})

	d.errLabel = gtk.NewLabel("")
	d.errLabel.AddCSSClass("contact-share-error")
	d.errLabel.SetXAlign(0)
	d.errLabel.SetWrap(true)
	d.errLabel.SetWrapMode(pango.WrapWordChar)
	d.errLabel.SetVisible(false)

	d.spinner = gtk.NewSpinner()
	d.spinner.AddCSSClass("contact-share-spinner")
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
	d.list.SetSingleClickActivate(true)
	d.list.SetTabBehavior(gtk.ListTabItem) // Tab leaves the list; arrows move between contacts
	d.list.ConnectActivate(func(pos uint) { d.share(int(pos)) })
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(d.list)

	d.stack = gtk.NewStack()
	d.stack.AddCSSClass("contact-share-body")
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(contactShareListHeight)
	d.stack.AddNamed(d.spinner, "loading")
	d.stack.AddNamed(d.empty, "empty")
	d.stack.AddNamed(scroll, "list")

	card := pollNewDialogBox()
	card.AddCSSClass("contact-share")
	pollA11yLabel(card, i18n.T("Share contact"))
	card.SetSizeRequest(448, -1)
	card.Append(title)
	card.Append(dialogSearch(d.search))
	card.Append(d.errLabel)
	card.Append(d.stack)
	return card
}

func (d *contactShareDialog) setupRow(obj *coreglib.Object) {
	li := chatListItem(obj)
	r := &contactShareRow{}
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("contact-share-name")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.phone = gtk.NewLabel("")
	r.phone.AddCSSClass("contact-share-phone")
	r.phone.SetXAlign(0)
	r.phone.SetEllipsize(pango.EllipsizeEnd)
	col := gtk.NewBox(gtk.OrientationVertical, 2)
	col.SetHExpand(true)
	col.Append(r.name)
	col.Append(r.phone)
	r.spinner = gtk.NewSpinner()
	r.spinner.AddCSSClass("contact-share-row-spinner")
	r.spinner.SetVisible(false)
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("contact-share-row")
	r.avatar = NewAvatar(d.h.Context(), "", "", 40)
	box.Append(r.avatar.Root)
	box.Append(col)
	box.Append(r.spinner)
	li.SetChild(box)
	d.rows[obj.Native()] = r
}

func (d *contactShareDialog) bindRow(obj *coreglib.Object) {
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
	r.jid = c.JID
	r.avatar.Update(c.JID, c.DisplayName())
	r.name.SetText(c.DisplayName())
	phone := c.Phone
	if phone == "" {
		if u := view.JIDUser(c.JID); u != "" {
			phone = "+" + u
		}
	}
	r.phone.SetText(phone)
	r.phone.SetVisible(phone != "")
	d.syncSpinner(r)
}

// syncSpinner shows r's spinner while its contact is being sent.
func (d *contactShareDialog) syncSpinner(r *contactShareRow) {
	on := d.sending && r.jid != "" && r.jid == d.sendingJID
	r.spinner.SetVisible(on)
	if on {
		r.spinner.Start()
	} else {
		r.spinner.Stop()
	}
}

// load reads the address book off the main thread.
func (d *contactShareDialog) load() {
	cs, ok := d.h.Backend().(model.ContactShare)
	if !ok {
		d.loadedContacts(nil, model.ErrUnsupported)
		return
	}
	c := d.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, contactShareTimeout)
		defer cancel()
		list, err := cs.ShareableContacts(ctx)
		c.Post(func() { d.loadedContacts(list, err) })
	}()
}

func (d *contactShareDialog) loadedContacts(list []model.Contact, err error) {
	if d.closed {
		return
	}
	d.loaded, d.loadErr, d.all = true, err != nil, list
	d.filterNow()
	if d.ready != nil {
		ready := d.ready
		d.ready = nil
		ready(d)
	}
}

// filter debounces search filtering and folds contacts off the main thread.
func (d *contactShareDialog) filter() {
	if !d.loaded || d.loadErr {
		d.searchDebounce.cancel()
		d.render()
		return
	}
	d.searchDebounce.schedule(
		func() func() []model.Contact {
			if d.closed || !d.loaded || d.loadErr {
				return nil
			}
			all := slices.Clone(d.all)
			query := d.search.Text()
			return func() []model.Contact { return filterShareContacts(all, query) }
		},
		func(shown []model.Contact) {
			if d.closed {
				return
			}
			d.applyShown(shown)
		},
	)
}

// filterNow cancels any pending debounce and filters synchronously.
func (d *contactShareDialog) filterNow() {
	d.searchDebounce.cancel()
	if !d.loaded || d.loadErr {
		d.render()
		return
	}
	d.applyShown(filterShareContacts(d.all, d.search.Text()))
}

func (d *contactShareDialog) applyShown(shown []model.Contact) {
	d.shown = shown
	keys := make([]string, len(d.shown))
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	d.keys.Splice(0, d.keys.NItems(), keys)
	d.render()
}

// render shows the spinner, the empty/error text or the list.
func (d *contactShareDialog) render() {
	if d.loaded {
		d.spinner.Stop() // no animation once hidden (idle CPU)
	}
	switch {
	case !d.loaded:
		d.stack.SetVisibleChildName("loading")
	case d.loadErr:
		d.empty.SetText(i18n.T("Failed to load contacts"))
		d.stack.SetVisibleChildName("empty")
	case len(d.shown) == 0:
		d.empty.SetText(i18n.T("No contacts found"))
		d.stack.SetVisibleChildName("empty")
	default:
		d.stack.SetVisibleChildName("list")
	}
	d.list.SetSensitive(!d.sending)
	d.search.SetSensitive(!d.sending)
	for _, r := range d.rows {
		d.syncSpinner(r)
	}
}

// share sends shown[i] as a contact card off the main thread; the dialog
// closes on success. A second click while sending is ignored.
func (d *contactShareDialog) share(i int) {
	if d.sending || d.closed || i < 0 || i >= len(d.shown) {
		return
	}
	cs, ok := d.h.Backend().(model.ContactShare)
	if !ok {
		return
	}
	c := d.shown[i]
	d.sending, d.sendingJID = true, c.JID
	d.errLabel.SetVisible(false)
	d.render()
	ctx, chatID := d.h.Context(), d.chat.ID
	go func() {
		tctx, cancel := context.WithTimeout(ctx.Ctx, contactShareTimeout)
		defer cancel()
		_, err := cs.SendContactCard(tctx, chatID, c)
		ctx.Post(func() { d.sent(err) })
	}()
}

func (d *contactShareDialog) sent(err error) {
	if d.closed {
		// Closed (Escape, scrim) while sending: a failure must not vanish
		// with the dialog.
		if err != nil {
			d.h.Toast(contactShareError(err))
		}
		return
	}
	d.sending, d.sendingJID = false, ""
	if err != nil {
		d.errLabel.SetText(contactShareError(err))
		d.errLabel.SetVisible(true)
		d.render()
		return
	}
	d.close()
}

func (d *contactShareDialog) close() { d.modal.close() }
