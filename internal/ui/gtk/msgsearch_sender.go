package gtkui

import (
	"log"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The "Messages from" popover of the search panel (master SenderPicker.tsx):
// a people search, "Anyone" (while that search is empty), then the chat's
// authors, most recent first ("You" among them), at most
// view.MaxSenderRows. Escape closes only the popover (GtkPopover handles
// it before the panel).

// searchSenderAvatar is a sender row's avatar.
const searchSenderAvatar = 32

// senderItem is one row: anyone, or a sender.
type senderItem struct {
	anyone bool
	s      model.SearchSender
}

// senderPicker is the panel's sender popover, built on first open.
type senderPicker struct {
	p       *msgSearchPanel
	pop     *gtk.Popover
	field   *gtk.Text
	list    *gtk.ListBox
	rows    []*gtk.ListBoxRow
	items   []senderItem
	note    *gtk.Label // loading, failure, "No people found"
	more    *gtk.Label
	senders []model.SearchSender
	loading bool
	loaded  bool
}

func newSenderPicker(p *msgSearchPanel) *senderPicker { return &senderPicker{p: p} }

func (sp *senderPicker) build() {
	title := gtk.NewLabel(i18n.T("Messages from"))
	title.AddCSSClass("msg-search-pop-title")
	title.SetXAlign(0)

	sp.field = newSearchText()
	sp.field.AddCSSClass("msg-search-people")
	setSearchHint(sp.field, i18n.T("Search people"))
	sp.field.SetMaxLength(model.MaxSearchTermRunes)
	sp.field.ConnectChanged(sp.render)
	sp.field.ConnectActivate(func() {
		if len(sp.rows) > 0 {
			sp.rows[0].Activate()
		}
	})

	sp.list = gtk.NewListBox()
	sp.list.AddCSSClass("msg-search-senders")
	atActivatableListBox(sp.list)
	sp.list.ConnectRowActivated(sp.activated)

	sp.note = gtk.NewLabel("")
	sp.note.AddCSSClass("msg-search-pop-note")
	sp.note.SetVisible(false)
	sp.more = gtk.NewLabel(i18n.T("Search to find more people"))
	sp.more.AddCSSClass("msg-search-pop-note")
	sp.more.SetVisible(false)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(360)
	scroll.SetChild(sp.list)

	box := gtk.NewBox(gtk.OrientationVertical, 6)
	box.AddCSSClass("msg-search-pop")
	box.SetSizeRequest(280, -1)
	box.Append(title)
	box.Append(sp.field)
	box.Append(scroll)
	box.Append(sp.note)
	box.Append(sp.more)

	sp.pop = guardPopover(gtk.NewPopover())
	sp.pop.AddCSSClass("msg-search-popover")
	sp.pop.SetHasArrow(false)
	sp.pop.SetChild(box)
	sp.pop.SetParent(sp.p.senderBtn)
}

// open shows the popover with an empty people search, loading the chat's
// senders on first use.
func (sp *senderPicker) open() {
	if sp.p.closed {
		return
	}
	if sp.pop == nil {
		sp.build()
	}
	sp.field.SetText("")
	sp.render()
	showPopover(sp.pop)
	sp.field.GrabFocus()
	sp.load()
}

// load fetches the chat's senders off the main thread (once; a failure is
// retried on the next open).
func (sp *senderPicker) load() {
	if sp.loaded || sp.loading {
		return
	}
	sp.loading = true
	ctx, ms, chatID, post := sp.p.ctx, sp.p.ms, sp.p.chat.ID, hostPost(sp.p.h)
	go func() {
		list, err := ms.SearchSenders(ctx, chatID)
		post(func() { sp.loadedSenders(list, err) })
	}()
}

func (sp *senderPicker) loadedSenders(list []model.SearchSender, err error) {
	sp.loading = false
	if sp.p.closed || sp.pop == nil {
		return
	}
	if err != nil {
		if sp.p.ctx.Err() == nil {
			log.Printf("chat %s: search senders: %v", sp.p.chat.ID, err)
		}
		sp.note.SetText(i18n.T("Could not load people"))
		sp.note.SetVisible(true)
		return
	}
	sp.loaded, sp.senders = true, list
	sp.render()
}

// render lists the rows matching the people search.
func (sp *senderPicker) render() {
	if sp.pop == nil {
		return
	}
	for _, r := range sp.rows {
		sp.list.Remove(r)
		// The avatar's Go handlers would keep the dropped row alive
		// (gobject_release.go).
		releaseGoHandlers(r)
	}
	clear(sp.rows) // the backing array must not keep dropped rows either
	sp.rows, sp.items = sp.rows[:0], sp.items[:0]
	query := sp.field.Text()
	matches, more := senderRows(sp.senders, query)
	if strings.TrimSpace(query) == "" {
		sp.add(senderItem{anyone: true})
	}
	for _, s := range matches {
		sp.add(senderItem{s: s})
	}
	switch {
	case !sp.loaded && sp.loading:
		sp.note.SetText(i18n.T("Loading…"))
	case sp.loaded && len(matches) == 0:
		sp.note.SetText(i18n.T("No people found"))
	default:
		sp.note.SetText("")
	}
	sp.note.SetVisible(sp.note.Text() != "")
	sp.more.SetVisible(more)
}

// add appends the row of it: avatar, label and a check on the selected
// sender.
func (sp *senderPicker) add(it senderItem) {
	f := sp.p.filters
	label, selected := i18n.T("Anyone"), !f.hasSender
	var lead gtk.Widgetter
	if it.anyone {
		lead = newIcon(iconSearchPerson, 24, "msg-search-anyone")
	} else {
		label, selected = view.SearchSenderLabel(it.s), f.hasSender && f.sender.JID == it.s.JID
		jid := it.s.JID
		if it.s.Self {
			jid = sp.p.h.SelfJID()
		}
		lead = NewAvatar(sp.p.h.Context(), jid, label, searchSenderAvatar).Root
	}
	name := gtk.NewLabel(label)
	name.SetXAlign(0)
	name.SetHExpand(true)
	name.SetEllipsize(pango.EllipsizeEnd)
	box := gtk.NewBox(gtk.OrientationHorizontal, 10)
	box.Append(lead)
	box.Append(name)
	a11y := label
	if selected {
		box.Append(newIcon(iconPollCheck, 18, "msg-search-check"))
		a11y = joinNonEmpty(", ", label, i18n.T("Selected"))
	}
	row := gtk.NewListBoxRow()
	row.AddCSSClass("msg-search-sender")
	row.SetChild(box)
	setAccessibleLabel(row, a11y)
	sp.list.Append(row)
	sp.rows = append(sp.rows, row)
	sp.items = append(sp.items, it)
}

// activated applies the picked row and closes the popover.
func (sp *senderPicker) activated(row *gtk.ListBoxRow) {
	i := row.Index()
	if sp.p.closed || i < 0 || i >= len(sp.items) {
		return
	}
	it := sp.items[i]
	sp.p.filters.hasSender, sp.p.filters.sender = !it.anyone, it.s
	sp.pop.Popdown()
	sp.p.filtersChanged()
}

// release pops the popover down and detaches it (panel closed); it
// returns the popover's content for releaseGoHandlers (nil = none).
func (sp *senderPicker) release() gtk.Widgetter {
	if sp.pop == nil {
		return nil
	}
	content := sp.pop.Child()
	sp.pop.Popdown()
	sp.pop.Unparent()
	sp.pop, sp.rows, sp.items = nil, nil, nil
	return content
}
