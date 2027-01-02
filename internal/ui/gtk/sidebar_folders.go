package gtkui

import (
	"slices"
	"strconv"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type folderChip struct {
	id, name       string
	button, option *gtk.Button
	label          *gtk.Label
	count          int
	width          int
}
type folderStrip struct {
	s                  *Sidebar
	root, row, options *gtk.Box
	viewport           *gtk.ScrolledWindow
	more               *gtk.MenuButton
	chips              []*folderChip
	pending            bool
}

func (s *Sidebar) loadFolders() {
	if src, ok := s.c.host().Backend().(interface{ ChatFolders() model.ChatFolders }); ok {
		folders := src.ChatFolders()
		same := slices.EqualFunc(s.list.folders.Custom, folders.Custom, func(a, b model.ChatFolder) bool { return a.ID == b.ID && a.Name == b.Name })
		s.list.folders = folders
		if !same {
			s.filters.rebuild()
		}
		// Folder favourites feed the calls tab's cached sorted list.
		if t := visibleCalls(s.c.host()); t != nil {
			t.invalidateSortedFav()
		}
	}
}

func newFolderStrip(s *Sidebar) *folderStrip {
	f := &folderStrip{s: s, root: gtk.NewBox(gtk.OrientationHorizontal, 0), row: gtk.NewBox(gtk.OrientationHorizontal, 8), options: gtk.NewBox(gtk.OrientationVertical, 0)}
	f.root.AddCSSClass("folder-strip")
	f.root.ConnectMap(f.queueFit)
	// A long list must never increase the minimum window width.
	f.viewport = gtk.NewScrolledWindow()
	f.viewport.SetPolicy(gtk.PolicyExternal, gtk.PolicyNever)
	f.viewport.SetHExpand(true)
	f.viewport.SetChild(f.row)
	f.viewport.HAdjustment().ConnectChanged(f.queueFit)
	f.root.Append(f.viewport)
	f.more = gtk.NewMenuButton()
	f.more.AddCSSClass("folder-more")
	f.more.SetAlwaysShowArrow(false)
	f.more.SetChild(newIcon(iconDef{24, "M6 9h12l-6 6Z"}, 16, ""))
	f.more.SetTooltipText(i18n.T("Chat lists"))
	setAccessibleLabel(f.more, i18n.T("Chat lists"))
	f.more.SetCursorFromName("pointer")
	pop := gtk.NewPopover()
	pop.AddCSSClass("chat-menu")
	pop.SetHasArrow(false)
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetMaxContentHeight(320)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetChild(f.options)
	pop.SetChild(scroll)
	f.more.SetPopover(pop)
	guardMenuButton(f.more)
	f.row.Append(f.more)
	f.rebuild()
	return f
}

func (f *folderStrip) rebuild() {
	f.more.Popdown()
	for _, chip := range f.chips {
		releaseGoHandlers(chip.button)
		releaseGoHandlers(chip.option)
		f.row.Remove(chip.button)
		f.options.Remove(chip.option)
	}
	f.chips = nil
	add := func(id, name string) {
		chip := &folderChip{id: id, name: name, button: gtk.NewButton(), option: gtk.NewButtonWithLabel(name), label: gtk.NewLabel(name)}
		chip.label.SetEllipsize(pango.EllipsizeEnd)
		chip.label.SetMaxWidthChars(13)
		chip.button.SetChild(chip.label)
		chip.button.AddCSSClass("folder-chip")
		chip.button.SetTooltipText(name)
		chip.button.SetCursorFromName("pointer")
		chip.option.AddCSSClass("folder-option")
		l := chip.option.Child().(*gtk.Label)
		l.SetXAlign(0)
		l.SetMaxWidthChars(28)
		l.SetEllipsize(pango.EllipsizeEnd)
		choose := func() {
			f.more.Popdown()
			f.s.list.filter = id
			f.queueFit()
			f.s.refresh()
			if f.s.ids.NItems() > 0 {
				f.s.view.ScrollTo(0, gtk.ListScrollNone, nil)
			}
		}
		chip.button.ConnectClicked(choose)
		chip.option.ConnectClicked(choose)
		f.row.InsertChildAfter(chip.button, gtk.BaseWidget(f.more).PrevSibling())
		f.options.Append(chip.option)
		f.chips = append(f.chips, chip)
	}
	add(folderAll, i18n.T("All"))
	add(folderUnread, i18n.T("Unread"))
	add(folderFavorites, i18n.T("Favourites"))
	for _, folder := range f.s.list.folders.Custom {
		add("list:"+folder.ID, folder.Name)
	}
	add(folderGroups, i18n.T("Groups"))
	if !slices.ContainsFunc(f.chips, func(c *folderChip) bool { return c.id == f.s.list.filter }) {
		f.s.list.filter = folderAll
	}
	f.queueFit()
}

// Refit at idle, outside GTK allocation. Keep the active list visible even
// when it was selected through the overflow menu.
func (f *folderStrip) queueFit() {
	if f.pending {
		return
	}
	f.pending = true
	glib.IdleAdd(func() {
		f.pending = false
		width := f.viewport.Width()
		if width <= 0 {
			return
		}
		_, more, _, _ := f.more.Measure(gtk.OrientationHorizontal, -1)
		width -= more
		for _, c := range f.chips {
			if c.button.Visible() || c.width == 0 {
				_, c.width, _, _ = c.button.Measure(gtk.OrientationHorizontal, -1)
			}
			if c.id == f.s.list.filter {
				width -= c.width + 8
			}
		}
		for _, c := range f.chips {
			active := c.id == f.s.list.filter
			fits := c.width+8 <= width
			c.button.SetVisible(active || fits)
			if !active && fits {
				width -= c.width + 8
			}
		}
	})
}

func (s *Sidebar) updateFilters() {
	var unread, groups, badge int
	for _, c := range s.list.chats {
		if c.Archived || !view.ShowsUnread(c) {
			continue
		}
		unread++
		if c.Kind == model.ChatGroup {
			groups++
		}
		if !c.Muted {
			badge++
		}
	}
	if s.unreadBadge != nil {
		label := strconv.Itoa(badge)
		if badge > 99 {
			label = "99+"
		}
		s.unreadBadge.SetText(label)
		s.unreadBadge.SetVisible(badge > 0)
	}
	// The strip stays in the inbox page: the archive drawer covers it.
	f := s.filters
	for _, c := range f.chips {
		count := 0
		switch c.id {
		case folderUnread:
			count = unread
		case folderGroups:
			count = groups
		}
		if c.count != count {
			c.count = count
			text := c.name
			if count > 0 {
				text += " " + strconv.Itoa(count)
			}
			c.label.SetText(text)
			c.option.Child().(*gtk.Label).SetText(text)
			c.button.SetVisible(true)
			f.queueFit()
		}
		active := c.id == s.list.filter
		setClass(&c.button.Widget, "active", active)
		setClass(&c.option.Widget, "active", active)
	}
}
