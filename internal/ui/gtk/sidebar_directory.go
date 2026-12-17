package gtkui

import (
	"context"
	"slices"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const callsTabID = "calls"

// directory backs both New chat and the Calls tab. Only visible rows
// create GTK widgets, even with a large address book.
type directory struct {
	h          *Host
	calls      bool
	root       *gtk.Stack
	status     *gtk.Label
	ids        *gtk.StringList
	all, shown []model.Contact
	query      string
	cancel     context.CancelFunc
	generation int
	onPick     func(model.Contact)
	onLoaded   func()
}

func newDirectory(h *Host, calls bool) *directory {
	d := &directory{h: h, calls: calls, ids: gtk.NewStringList(nil), root: gtk.NewStack(), status: gtk.NewLabel("")}
	factory := gtk.NewSignalListItemFactory()
	avatars := make(map[uintptr]*Avatar)
	factory.ConnectSetup(func(obj *coreglib.Object) {
		name := gtk.NewLabel("")
		name.SetEllipsize(pango.EllipsizeEnd)
		name.SetXAlign(0)
		name.SetHExpand(true)
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.AddCSSClass("directory-row")
		row.Append(name)
		if calls {
			row.AddCSSClass("calls-picker")
			avatar := NewAvatar(h.Context(), "", "", 48)
			avatars[obj.Native()] = avatar
			row.Prepend(avatar.Root)
			row.Append(newIcon(iconChatPhone, 20, ""))
		}
		listItem(obj).SetChild(row)
	})
	factory.ConnectBind(func(obj *coreglib.Object) {
		item := listItem(obj)
		if i := int(item.Position()); i < len(d.shown) {
			row := gtk.BaseWidget(item.Child())
			contact := d.shown[i]
			label := row.FirstChild()
			if avatar := avatars[obj.Native()]; avatar != nil {
				avatar.Update(contact.JID, contact.DisplayName())
				label = gtk.BaseWidget(label).NextSibling()
			}
			label.(*gtk.Label).SetText(contact.DisplayName())
			row.SetTooltipText(contact.Phone)
		}
	})
	factory.ConnectTeardown(func(obj *coreglib.Object) { delete(avatars, obj.Native()) })
	list := gtk.NewListView(gtk.NewNoSelection(d.ids), &factory.ListItemFactory)
	list.AddCSSClass("chat-list")
	list.SetSingleClickActivate(true)
	list.SetTabBehavior(gtk.ListTabItem)
	list.ConnectActivate(d.activate)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(list)
	d.status.AddCSSClass("chat-list-empty")
	d.status.SetWrap(true)
	d.root.AddNamed(d.status, "status")
	d.root.AddNamed(scroll, "list")
	return d
}

func (d *directory) Root() gtk.Widgetter { return d.root }
func (d *directory) Hidden() {
	d.generation++
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
	d.ids.Splice(0, d.ids.NItems(), nil)
	d.all, d.shown = nil, nil
}
func (d *directory) Shown() {
	d.Hidden()
	d.root.SetVisibleChildName("status")
	d.status.SetText(i18n.T("Loading contacts…"))
	service, ok := d.h.Backend().(model.ContactShare)
	if !ok {
		d.status.SetText(i18n.T("Failed to load contacts"))
		return
	}
	ctx, cancel := context.WithTimeout(ctxOf(d.h.Context()), contactShareTimeout)
	d.cancel = cancel
	gen, post := d.generation, hostPost(d.h)
	go func() {
		defer cancel()
		contacts, err := service.ShareableContacts(ctx)
		post(func() {
			if gen != d.generation {
				return
			}
			if err != nil {
				d.status.SetText(i18n.T("Failed to load contacts"))
				return
			}
			if d.calls {
				self := d.h.SelfJID()
				contacts = slices.DeleteFunc(slices.Clone(contacts), func(c model.Contact) bool { return self != "" && callSameUser(self, c.JID) })
			}
			d.all = contacts
			d.status.SetText(i18n.T("No contacts found"))
			d.Filter(d.query)
			if d.onLoaded != nil {
				d.onLoaded()
			}
		})
	}()
}

func (d *directory) Filter(q string) {
	d.query = q
	if d.all == nil {
		return
	}
	d.shown = filterShareContacts(d.all, q)
	keys := make([]string, len(d.shown))
	for i, c := range d.shown {
		keys[i] = c.JID
	}
	d.ids.Splice(0, d.ids.NItems(), keys)
	if len(keys) > 0 {
		d.root.SetVisibleChildName("list")
	} else {
		d.root.SetVisibleChildName("status")
	}
}
func (d *directory) activate(pos uint) {
	if pos >= uint(len(d.shown)) {
		return
	}
	c := d.shown[pos]
	chat := model.Chat{ID: c.JID, Name: c.DisplayName(), Kind: model.ChatDirect}
	if d.onPick != nil {
		d.onPick(c)
		return
	}
	if d.calls {
		placeCall(d.h, chat)
		return
	}
	s := d.h.sidebar
	s.newChat.Popdown()
	s.list.filter = folderAll
	s.filters.queueFit()
	s.search.SetText("")
	s.ShowArchived(false)
	d.h.SelectChatWith(chat)
}

func (s *Sidebar) newChatButton() *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.AddCSSClass("new-chat")
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(i18n.T("New chat"))
	setAccessibleLabel(b, i18n.T("New chat"))
	b.SetAlwaysShowArrow(false)
	b.SetChild(newIcon(railNew, 24, ""))
	b.SetCursorFromName("pointer")
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.SetSizeRequest(300, 320)
	box.AddCSSClass("directory-picker")
	d := newDirectory(s.c.host(), false)
	search := gtk.NewEntry()
	search.SetPlaceholderText(i18n.T("Search contacts"))
	search.ConnectChanged(func() { d.Filter(search.Text()) })
	search.ConnectActivate(func() { d.activate(0) })
	box.Append(dialogSearch(search))
	h := s.c.host()
	if _, ok := h.Backend().(model.GroupJoinService); ok {
		box.Append(communityShortcut(i18n.T("Join via link"), iconGalleryLink, false, func() {
			pop.Popdown()
			showGroupJoin(h, model.GroupInvite{}, nil)
		}))
	}
	d.root.SetVExpand(true)
	box.Append(d.root)
	pop.SetChild(box)
	pop.ConnectMap(func() { d.Shown(); search.GrabFocus() })
	pop.ConnectUnmap(func() { d.Hidden(); search.SetText("") })
	b.SetPopover(pop)
	guardMenuButton(b)
	return b
}
