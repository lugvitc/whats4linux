package gtkui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type callsMode int

const (
	callsHome callsMode = iota
	callsNew
	callsAdd
	callsSelect
)

type callsTab struct {
	previousSearch        string
	link                  *gtk.Button
	h                     *Host
	log                   model.CallLog
	root                  *gtk.Stack
	controls, banner      *gtk.Box
	back, del             *gtk.Button
	menu                  *gtk.MenuButton
	picker                *directory
	list                  *gtk.StringList
	keys                  []string
	rows                  []callListRow
	mode                  callsMode
	selected              map[string]bool
	favorites             []string
	sortedFav             []string
	recent                []recentCall
	names                 map[string]string
	generation, request   int
	dismissed, loadFailed bool
}

type callListRow struct {
	heading string
	jid     string
	call    *recentCall
}

func visibleCalls(h *Host) *callsTab {
	if h == nil || h.sidebar == nil || h.sidebar.curTab != callsTabID {
		return nil
	}
	for _, entry := range h.sidebar.tabs {
		if tab, ok := entry.tab.(*callsTab); ok {
			return tab
		}
	}
	return nil
}

// Calls stack pages: the log, and the contact picker that slides over it.
const (
	callsHomePage = "home"
	callsPick     = "pick"
)

func newCallsTab(h *Host) SidebarTab {
	t := &callsTab{h: h, root: gtk.NewStack(), picker: newDirectory(h, true), list: gtk.NewStringList(nil)}
	t.log, _ = h.Backend().(model.CallLog)
	t.root.SetVhomogeneous(false)
	t.header()
	home := gtk.NewBox(gtk.OrientationVertical, 0)
	home.AddCSSClass("calls-home")
	t.banner = t.notificationBanner()
	t.banner.SetVisible(false)
	home.Append(t.banner)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectBind(func(obj *coreglib.Object) {
		item := listItem(obj)
		if i := int(item.Position()); i < len(t.rows) {
			r := t.rows[i]
			item.SetActivatable(r.heading == "" && (t.mode == callsSelect || !callLinkPeer(r.jid)))
			item.SetChild(t.row(r))
		}
	})
	factory.ConnectUnbind(func(obj *coreglib.Object) { listItem(obj).SetChild(nil) })
	list := gtk.NewListView(gtk.NewNoSelection(t.list), &factory.ListItemFactory)
	list.AddCSSClass("chat-list")
	list.AddCSSClass("calls-list")
	list.SetSingleClickActivate(true)
	// One Tab stop, the arrows move between the rows (like the chat list);
	// the headings never keep the focus (list_headings.go).
	list.SetTabBehavior(gtk.ListTabItem)
	skipHeadings(list, "calls-heading", true)
	list.ConnectActivate(t.activate)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(list)
	home.Append(scroll)
	t.root.AddNamed(home, callsHomePage)
	pick := gtk.NewBox(gtk.OrientationVertical, 0)
	pick.AddCSSClass(drawerPageClass) // slides over the log
	t.link = newCallLinkEntry(h)
	pick.Append(t.link)
	t.picker.root.SetVExpand(true)
	pick.Append(t.picker.root)
	t.link.SetVisible(false)
	t.root.AddNamed(pick, callsPick)
	t.picker.onPick = func(c model.Contact) {
		if t.mode == callsAdd {
			if h.sidebar.list.folders.Favorites[c.JID] || slices.Contains(t.favorites, c.JID) {
				t.h.Toast(i18n.T("Already in favourites"))
				return
			}
			t.favorite(c.JID, true)
		} else {
			t.call(c.JID)
		}
	}
	t.picker.onLoaded = func() {
		t.names = make(map[string]string, len(t.picker.all))
		for _, c := range t.picker.all {
			t.names[c.JID] = c.DisplayName()
		}
		t.sortedFav = nil
		t.refresh()
	}
	return t
}

func (t *callsTab) Root() gtk.Widgetter { return t.root }

func (t *callsTab) Shown() {
	s := t.h.sidebar
	t.previousSearch = s.search.Text()
	s.header.AddCSSClass("calls-header")
	s.headerMenu.SetVisible(false)
	t.h.CloseSidePanel("")
	t.h.ShowContent(ContentPage{ID: callsTabID, Body: t.welcome()})
	t.setMode(callsHome)
	t.picker.Shown()
	t.loadLog()
	callsSeen(t.h, "")
}

func (t *callsTab) Hidden() {
	t.generation++
	t.request++
	// The sidebar shares one search field. Restore the chat query without
	// carrying the dialled number or contact name into the next tab.
	t.h.sidebar.search.SetText(t.previousSearch)
	t.previousSearch = ""
	t.picker.Hidden()
	t.names, t.favorites, t.sortedFav, t.recent, t.rows, t.keys, t.selected = nil, nil, nil, nil, nil, nil, nil
	t.list.Splice(0, t.list.NItems(), nil)
	t.loadFailed = false
	t.menu.Popdown()
	t.banner.SetVisible(false)
	t.link.SetVisible(false)
	t.controls.SetVisible(false)
	t.back.SetVisible(false)
	t.del.SetVisible(false)
	s := t.h.sidebar
	s.title.RemoveCSSClass("picking")
	s.header.RemoveCSSClass("calls-header")
	s.headerMenu.SetVisible(true)
	t.h.CloseContent(callsTabID)
	// Shown starts at home: no picker sliding away as the tab reappears.
	jumpDrawerPage(t.root, callsHomePage)
}

func (t *callsTab) Filter(q string) {
	q = strings.TrimSpace(q)
	t.link.SetVisible(t.mode == callsNew && q == "")
	if t.mode == callsNew || t.mode == callsAdd || q != "" {
		t.picker.Filter(strings.TrimPrefix(q, "@"))
		showDrawerPage(t.root, callsPick, callsHomePage)
	} else {
		showDrawerPage(t.root, callsHomePage, callsHomePage)
	}
}

func (t *callsTab) setMode(mode callsMode) {
	t.mode = mode
	t.selected = make(map[string]bool)
	s := t.h.sidebar
	setClass(&s.title.Widget, "picking", mode != callsHome)
	s.title.SetText([]string{i18n.T("Calls"), i18n.T("New call"), i18n.T("Add favourite"), i18n.T("Select calls")}[mode])
	t.controls.SetVisible(mode == callsHome)
	t.back.SetVisible(mode != callsHome)
	t.del.SetVisible(mode == callsSelect)
	t.del.SetSensitive(false)
	s.searchBar.SetVisible(mode != callsSelect)
	s.search.SetText("")
	t.Filter("")
	t.updateBanner()
	t.refresh()
	if mode == callsNew || mode == callsAdd {
		s.search.GrabFocus()
	}
}

func (t *callsTab) header() {
	s := t.h.sidebar
	t.back = callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() { t.setMode(callsHome) })
	t.back.SetVisible(false)
	s.header.Prepend(t.back)
	t.controls = gtk.NewBox(gtk.OrientationHorizontal, 8)
	t.controls.SetVisible(false)
	t.menu = gtk.NewMenuButton()
	t.menu.AddCSSClass("header-button")
	t.menu.SetAlwaysShowArrow(false)
	t.menu.SetChild(newIcon(iconMenu, headerIconSize, ""))
	t.menu.SetTooltipText(i18n.T("Menu"))
	t.menu.SetVAlign(gtk.AlignCenter)
	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	items := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, a := range []struct {
		label string
		run   func()
	}{
		{i18n.T("Select calls"), func() { t.setMode(callsSelect) }},
		{i18n.T("Clear call log"), func() { t.confirmDelete(true) }},
	} {
		l := gtk.NewLabel(a.label)
		l.SetXAlign(0)
		b := gtk.NewButton()
		b.SetChild(l)
		b.AddCSSClass("flat")
		b.AddCSSClass("msg-action")
		b.ConnectClicked(func() { t.menu.Popdown(); a.run() })
		items.Append(b)
	}
	pop.SetChild(items)
	t.menu.SetPopover(pop)
	guardMenuButton(t.menu)
	t.menu.SetSensitive(t.log != nil)
	t.controls.Append(t.menu)
	t.controls.Append(callsButton(iconCallAdd, i18n.T("New call"), "calls-green", func() { t.setMode(callsNew) }))
	s.header.Append(t.controls)
	t.del = gtk.NewButtonWithLabel(i18n.T("Delete"))
	t.del.SetVAlign(gtk.AlignCenter)
	t.del.AddCSSClass("destructive-action")
	t.del.ConnectClicked(func() { t.confirmDelete(false) })
	t.del.SetVisible(false)
	s.header.Append(t.del)
}

func (t *callsTab) notificationBanner() *gtk.Box {
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("calls-banner")
	box.Append(newIcon(iconMutedBell, 34, "calls-accent"))
	enable := gtk.NewButton()
	enable.AddCSSClass("flat")
	enable.SetHExpand(true)
	line := gtk.NewBox(gtk.OrientationHorizontal, 4)
	label := gtk.NewLabel(i18n.T("Notifications are off."))
	label.SetWrap(true)
	label.SetXAlign(0)
	line.Append(label)
	turnOn := gtk.NewLabel(i18n.T("Turn on"))
	turnOn.AddCSSClass("calls-accent") // the stylesheet's green, per theme
	turnOn.AddCSSClass("calls-turn-on")
	line.Append(turnOn)
	enable.SetChild(line)
	enable.ConnectClicked(func() {
		settingsPrefsOf(t.h).Update(func(s model.Settings) model.Settings { s.CallNotifications = true; return s }, nil)
	})
	box.Append(enable)
	box.Append(callsButton(iconSidePanelClose, i18n.T("Dismiss"), "header-button", func() { t.dismissed = true; t.updateBanner() }))
	t.h.OnPrefsChanged(func(model.Settings) { t.updateBanner() })
	return box
}

func (t *callsTab) updateBanner() {
	t.banner.SetVisible(visibleCalls(t.h) == t && !t.dismissed && !t.h.Prefs().CallNotifications && t.mode == callsHome)
}

func (t *callsTab) loadLog() {
	if t.log == nil {
		return
	}
	t.request++
	req, post := t.request, hostPost(t.h)
	// Snapshot display names, folder favourites and self JID so sorting
	// runs off the main thread.
	selfJID := t.h.SelfJID()
	knownNames := make(map[string]string, len(t.names))
	for k, v := range t.names {
		knownNames[k] = v
	}
	chatNames := make(map[string]string, len(t.h.sidebar.list.byID))
	for k, c := range t.h.sidebar.list.byID {
		chatNames[k] = c.Name
	}
	var folderFavs []string
	for jid, on := range t.h.sidebar.list.folders.Favorites {
		if on {
			folderFavs = append(folderFavs, jid)
		}
	}
	go func() {
		history, err := t.log.CallHistory("", 200)
		fav, ferr := t.log.CallFavorites()
		var recent []recentCall
		if err == nil {
			recent = recentCalls(history)
		}
		var sortedFav []string
		if ferr == nil {
			sortedFav = slices.Clone(fav)
			for _, jid := range folderFavs {
				if (strings.HasSuffix(jid, "@s.whatsapp.net") || strings.HasSuffix(jid, "@lid")) && !callSameUser(selfJID, jid) && !slices.Contains(sortedFav, jid) {
					sortedFav = append(sortedFav, jid)
				}
			}
			nameOf := func(jid string) string {
				return callDisplayName(model.Call{PeerJID: jid, Name: chatNames[jid]}, knownNames[jid])
			}
			slices.SortFunc(sortedFav, func(a, b string) int { return strings.Compare(nameOf(a), nameOf(b)) })
		}
		post(func() {
			if req != t.request {
				return
			}
			t.loadFailed = err != nil
			if err == nil {
				t.recent = recent
			}
			if ferr == nil {
				t.favorites = fav
				t.sortedFav = sortedFav
			} else {
				t.h.Toast(i18n.T("Couldn’t load favourites"))
			}
			// Folder favourites may have changed since the snapshot was
			// taken; then the off-thread sort is stale.
			if !slices.EqualFunc(folderFavs, func() []string {
				out := make([]string, 0, len(t.h.sidebar.list.folders.Favorites))
				for jid, on := range t.h.sidebar.list.folders.Favorites {
					if on {
						out = append(out, jid)
					}
				}
				slices.Sort(out)
				return out
			}(), func(a, b string) bool { return a == b }) {
				t.sortedFav = nil
			}
			t.refresh()
		})
	}()
}

func (t *callsTab) name(jid string) string {
	if callLinkPeer(jid) {
		return i18n.T("Call link")
	}
	return callDisplayName(model.Call{PeerJID: jid, Name: t.h.sidebar.list.byID[jid].Name}, t.names[jid])
}

func (t *callsTab) rowKey(r callListRow) string {
	if r.heading != "" {
		return "h:" + r.heading
	}
	if r.jid == "" {
		return "add"
	}
	if r.call == nil {
		return "f:" + r.jid + ":" + t.name(r.jid)
	}
	sel := t.mode == callsSelect && len(r.call.ids) > 0 && t.selected[r.call.ids[0]]
	return fmt.Sprintf("c:%s:%s:%d:%d:%v:%v", r.jid, r.call.status, len(r.call.ids), r.call.at.Unix(), r.call.video, sel)
}

func (t *callsTab) invalidateSortedFav() { t.sortedFav = nil }

func (t *callsTab) refresh() {
	var rows []callListRow
	if t.mode != callsSelect {
		rows = append(rows, callListRow{heading: i18n.T("Favourites")}, callListRow{})
		fav := t.sortedFav
		if fav == nil {
			fav = slices.Clone(t.favorites)
			for jid, on := range t.h.sidebar.list.folders.Favorites {
				if on && (strings.HasSuffix(jid, "@s.whatsapp.net") || strings.HasSuffix(jid, "@lid")) && !callSameUser(t.h.SelfJID(), jid) && !slices.Contains(fav, jid) {
					fav = append(fav, jid)
				}
			}
			slices.SortFunc(fav, func(a, b string) int { return strings.Compare(t.name(a), t.name(b)) })
			t.sortedFav = fav
		}
		for _, id := range fav {
			rows = append(rows, callListRow{jid: id})
		}
	}
	rows = append(rows, callListRow{heading: i18n.T("Recent")})
	for i := range t.recent {
		rows = append(rows, callListRow{jid: t.recent[i].jid, call: &t.recent[i]})
	}
	if len(t.recent) == 0 {
		text := i18n.T("No recent calls")
		if t.loadFailed {
			text = i18n.T("Couldn’t load calls")
		}
		rows = append(rows, callListRow{heading: text})
	}
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = t.rowKey(r)
	}
	splices := smallSplices(t.keys, keys)
	t.rows = rows
	t.keys = keys
	for _, sp := range splices {
		t.list.Splice(uint(sp.pos), uint(sp.removed), sp.added)
	}
}

func (t *callsTab) row(r callListRow) gtk.Widgetter {
	if r.heading != "" {
		label := callsLabel(r.heading, "calls-heading")
		if r.heading == i18n.T("Recent") {
			label.AddCSSClass("calls-recent")
		}
		if r.heading != i18n.T("Favourites") && r.heading != i18n.T("Recent") {
			label.AddCSSClass("calls-muted")
		}
		return label
	}
	// The Chats row (chatrow.go): avatar column, 16 px, name over a second
	// line, the time at the end of the name's line.
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	box.AddCSSClass("calls-row")
	if r.jid == "" {
		plus := newIcon(iconCallPerson, 28, "calls-plus") // 48 px with its padding, as "New community"
		box.Append(plus)
		add := callsLabel(i18n.T("Add favourite"), "calls-name")
		add.AddCSSClass("chat-name")
		add.SetHExpand(true)
		box.Append(add)
		box.SetSensitive(t.log != nil)
		return box
	}
	if t.mode == callsSelect {
		check := gtk.NewCheckButton()
		check.SetActive(t.selected[r.call.ids[0]])
		check.SetCanTarget(false)
		check.SetFocusable(false)
		box.Append(check)
	}
	name := t.name(r.jid)
	if callLinkPeer(r.jid) { // nobody whose picture it could be
		box.Append(newIcon(iconGalleryLink, 28, "calls-plus"))
	} else {
		box.Append(NewAvatar(t.h.Context(), r.jid, name, 48).Root)
	}
	lines := gtk.NewBox(gtk.OrientationVertical, 0)
	lines.SetVAlign(gtk.AlignCenter)
	lines.SetHExpand(true)
	label := gtk.NewLabel(name)
	label.AddCSSClass("calls-name")
	label.AddCSSClass("chat-name")
	label.SetEllipsize(pango.EllipsizeEnd)
	label.SetXAlign(0)
	label.SetHExpand(true)
	label.SetVAlign(gtk.AlignBaseline)
	top := gtk.NewBox(gtk.OrientationHorizontal, 4)
	top.Append(label)
	lines.Append(top)
	box.Append(lines)
	if r.call == nil {
		if slices.Contains(t.favorites, r.jid) {
			box.Append(callsButton(iconSidePanelClose, i18n.T("Remove favourite"), "header-button", func() { t.favorite(r.jid, false) }))
		}
		box.Append(newIcon(iconChatPhone, 20, "calls-muted"))
		return box
	}
	top.AddCSSClass("chat-row-top") // 4 px above the second line
	status := gtk.NewBox(gtk.OrientationHorizontal, 4)
	status.AddCSSClass("calls-muted")
	icon := iconCallIn
	if r.call.status == "Outgoing" {
		icon = iconCallOut
	}
	if r.call.status == "Missed" {
		status.AddCSSClass("calls-missed")
	}
	status.Append(newIcon(icon, 16, ""))
	text := i18n.T("Incoming")
	switch r.call.status {
	case "Outgoing":
		text = i18n.T("Outgoing")
	case "Missed":
		text = i18n.T("Missed")
	}
	if n := len(r.call.ids); n > 1 {
		text += fmt.Sprintf(" (%d)", n)
	}
	status.Append(gtk.NewLabel(text))
	if r.call.video {
		badge := newIcon(callVideoIcon, 16, "")
		setAccessibleLabel(badge, i18n.T("Video call"))
		status.Append(badge)
		if callVideoService(t.h) != nil && t.mode != callsSelect && !callLinkPeer(r.jid) {
			box.SetTooltipText(i18n.T("Call back with video")) // a click turns the camera on
		}
	}
	if group := strings.HasSuffix(r.jid, "@g.us"); group && !r.call.video && t.mode != callsSelect {
		box.SetTooltipText(i18n.T("Start voice chat"))
	}
	lines.Append(status)
	stamp := gtk.NewLabel(callStamp(r.call.at, time.Now()))
	stamp.AddCSSClass("chat-time")
	stamp.SetVAlign(gtk.AlignBaseline)
	top.Append(stamp)
	return box
}

func (t *callsTab) activate(pos uint) {
	if int(pos) >= len(t.rows) {
		return
	}
	r := t.rows[pos]
	switch {
	case r.heading != "":
		return
	case t.mode == callsSelect:
		on := !t.selected[r.call.ids[0]]
		for _, id := range r.call.ids {
			if on {
				t.selected[id] = true
			} else {
				delete(t.selected, id)
			}
		}
		t.del.SetSensitive(len(t.selected) > 0)
		key := t.rowKey(r)
		if int(pos) < len(t.keys) {
			t.keys[pos] = key
		}
		t.list.Splice(pos, 1, []string{key})
	case r.jid == "":
		if t.log != nil {
			t.setMode(callsAdd)
		}
	case callLinkPeer(r.jid):
	default:
		t.callKind(r.jid, r.call != nil && r.call.video)
	}
}

func (t *callsTab) call(jid string) {
	t.callKind(jid, false)
}

func (t *callsTab) callKind(jid string, video bool) {
	name := t.name(jid)
	t.setMode(callsHome)
	chat := model.Chat{ID: jid, Name: name, Kind: model.ChatDirect}
	if strings.HasSuffix(jid, "@g.us") {
		chat.Kind = model.ChatGroup
	}
	if video && callVideoService(t.h) != nil {
		placeVideoCall(t.h, chat)
		return
	}
	if callGroupChat(chat) {
		startVoiceChat(t.h, chat)
		return
	}
	placeCall(t.h, chat)
}

func (t *callsTab) favorite(jid string, on bool) {
	t.edit(func() error { return t.log.SetCallFavorite(jid, on) })
}

func (t *callsTab) confirmDelete(all bool) {
	var ids []string
	for id := range t.selected {
		ids = append(ids, id)
	}
	title := i18n.T("Delete selected calls?")
	if all {
		title = i18n.T("Clear call log?")
	}
	d := newAlertDialog(title)
	d.SetDetail(i18n.T("This removes calls from this device only."))
	d.SetButtons([]string{i18n.T("Cancel"), i18n.T("Delete")})
	d.SetDefaultButton(0)
	d.SetCancelButton(0)
	d.SetModal(true)
	gen := t.generation
	d.Choose(callCtx(t.h), windowOf(t.root), func(res gio.AsyncResulter) {
		if i, err := d.ChooseFinish(res); err == nil && i == 1 && gen == t.generation {
			t.edit(func() error { return t.log.DeleteCalls(ids, all) })
		}
	})
}

func (t *callsTab) edit(save func() error) {
	gen, post := t.generation, hostPost(t.h)
	t.setMode(callsHome)
	go func() {
		err := save()
		post(func() {
			if gen != t.generation {
				return
			}
			if err != nil {
				t.h.Toast(i18n.T("Couldn’t update calls"))
			}
			t.loadLog()
		})
	}()
}
