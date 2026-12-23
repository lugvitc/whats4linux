package gtkui

import (
	"context"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

var iconNewCommunity = iconDef{24, "M12 2a10 10 0 1 0 0 20 10 10 0 1 0 0-20zm0 2a8 8 0 1 1 0 16 8 8 0 1 1 0-16zM11 7h2v4h4v2h-4v4h-2v-4H7v-2h4z"}

func communityShortcut(label string, icon iconDef, large bool, fn func()) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("community-shortcut")
	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	size := 22
	if large {
		size = 28
		b.AddCSSClass("community-create")
	}
	glyph := newIcon(icon, size, "community-action-icon")
	glyph.SetVAlign(gtk.AlignCenter)
	box.Append(glyph)
	name := newRowLabel("chat-name")
	name.SetText(label)
	name.SetHExpand(true)
	box.Append(name)
	b.SetChild(box)
	b.ConnectClicked(fn)
	return b
}

func (p *communityHome) moreMenu() *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.AddCSSClass("header-button")
	b.SetVAlign(gtk.AlignCenter)
	b.SetAlwaysShowArrow(false)
	b.SetTooltipText(i18n.T("Menu"))
	b.SetChild(newIcon(iconMenu, 24, ""))
	pop := gtk.NewPopover()
	pop.AddCSSClass("chat-menu")
	pop.SetHasArrow(false)
	list := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, item := range []struct {
		title string
		icon  iconDef
		run   func()
	}{
		{i18n.T("Community info"), iconChatInfo, p.info},
		{i18n.T("View members"), iconCommunityPeople, p.members},
		{i18n.T("Exit community"), iconInfoExit, p.exit},
	} {
		btn := gtk.NewButton()
		btn.AddCSSClass("flat")
		btn.AddCSSClass("msg-action")
		line := gtk.NewBox(gtk.OrientationHorizontal, 12)
		line.Append(newIcon(item.icon, 20, "info-icon"))
		line.Append(gtk.NewLabel(item.title))
		btn.SetChild(line)
		btn.ConnectClicked(func() {
			pop.Popdown()
			if p.t != nil && !p.closed {
				item.run()
			}
		})
		list.Append(btn)
	}
	pop.SetChild(list)
	b.SetPopover(pop)
	guardMenuButton(b)
	return b
}

func (t *communitiesTab) closeExtra() {
	if t.extra == nil {
		return
	}
	if page := t.extra.LastChild(); page != nil {
		t.extra.Remove(page)
	}
	t.root.Remove(t.extra)
	t.extra = nil
	if t.home != nil {
		t.home.root.SetVisible(true)
	} else {
		t.overview.SetVisible(true)
	}
}

func (t *communitiesTab) subpage(title string, body gtk.Widgetter) {
	t.closeExtra()
	if t.home != nil {
		t.home.root.SetVisible(false)
	} else {
		t.overview.SetVisible(false)
	}
	back := gtk.NewButton()
	back.AddCSSClass("community-back")
	back.SetVAlign(gtk.AlignCenter)
	back.SetChild(newIcon(iconGoBack, backIconSize, ""))
	back.SetTooltipText(i18n.T("Back"))
	back.ConnectClicked(t.closeExtra)
	head := gtk.NewBox(gtk.OrientationHorizontal, 8)
	head.AddCSSClass("community-topbar")
	head.Append(back)
	label := newRowLabel("community-top-name")
	label.SetText(title)
	label.SetHExpand(true)
	head.Append(label)
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.Append(head)
	page.Append(body)
	t.root.Append(page)
	t.extra = page
}

func (p *communityHome) info() {
	if p.heroScroll == nil {
		p.heroScroll = vScrollable(p.hero)
	}
	p.t.subpage(i18n.T("Community info"), p.heroScroll)
}

func (p *communityHome) members() {
	svc, ok := p.h.Backend().(model.GroupService)
	if !ok {
		p.h.Toast(i18n.T("Not available"))
		return
	}
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(tabStatusLabel(i18n.T("Loading members…")))
	p.t.subpage(i18n.T("View members"), box)
	page := p.t.extra
	id := p.c.JID
	if p.ann != nil {
		id = p.ann.g.JID
	}
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, tabLoadTimeout)
		defer cancel()
		info, err := svc.GroupDetails(ctx, id)
		p.h.Context().Post(func() {
			if p.closed || p.t.extra != page {
				return
			}
			box.Remove(box.FirstChild())
			if err != nil {
				box.Append(tabStatusLabel(i18n.T("Could not load members")))
				return
			}
			box.Append(newMembersPage(p.h, info.Members, p.h.SelfJID(), true))
		})
	}()
}

func (p *communityHome) exit() {
	svc, ok := p.h.Backend().(model.GroupService)
	if !ok {
		p.h.Toast(i18n.T("Not available"))
		return
	}
	showConfirm(p.h, confirmSpec{Title: i18n.T("Exit community"), Body: i18n.Tf("Exit %s and its linked groups?", p.topName.Text()), Confirm: i18n.T("Exit"), Danger: true, SafeDefault: true}, func(ok, _ bool) {
		if !ok || p.closed {
			return
		}
		p.t.change(func(ctx context.Context) (model.Community, error) {
			return model.Community{}, svc.LeaveGroup(ctx, p.c.JID)
		}, func(model.Community) { p.t.back() })
	})
}

func (p *communityHome) addGroups() {
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.Append(communityShortcut(i18n.T("Create new group"), iconCallPerson, false, func() { p.t.createForm(p.c.JID) }))
	col.Append(communityShortcut(i18n.T("Add existing group"), iconNewCommunity, false, p.chooseGroup))
	col.Append(communitySectionHeader(i18n.T("Groups in this community")))
	for _, r := range p.groupRows() {
		name := communityGroupTitle(r.g)
		if r.g.IsAnnouncement {
			name = i18n.T("Announcements")
		}
		l := newRowLabel("chat-name")
		l.SetText(name)
		l.AddCSSClass("community-existing")
		col.Append(l)
	}
	p.t.subpage(i18n.T("Add groups"), vScrollable(col))
}

func (p *communityHome) chooseGroup() {
	svc, ok := p.h.Backend().(model.CommunityManager)
	if !ok {
		p.h.Toast(i18n.T("Not available"))
		return
	}
	col := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, c := range p.h.sidebar.list.chats {
		if c.Kind != model.ChatGroup || c.IsParent || c.ParentJID != "" || c.IsDefaultSub {
			continue
		}
		b := gtk.NewButton()
		b.AddCSSClass("community-group-row")
		name := newRowLabel("chat-name")
		name.SetText(c.Name)
		b.SetChild(name)
		b.ConnectClicked(func() {
			showConfirm(p.h, confirmSpec{Title: i18n.T("Add existing group"), Body: i18n.Tf("Add %s to %s?", c.Name, p.topName.Text()), Confirm: i18n.T("Add group")}, func(ok, _ bool) {
				if !ok || p.closed {
					return
				}
				p.t.change(func(ctx context.Context) (model.Community, error) {
					return model.Community{}, svc.LinkCommunityGroup(ctx, p.c.JID, c.ID)
				}, func(model.Community) { p.load(true) })
			})
		})
		col.Append(b)
	}
	if col.FirstChild() == nil {
		col.Append(tabStatusLabel(i18n.T("No groups available")))
	}
	p.t.subpage(i18n.T("Add existing group"), vScrollable(col))
}

func (t *communitiesTab) createForm(parent string) {
	svc, ok := t.h.Backend().(model.CommunityManager)
	if !ok {
		t.h.Toast(i18n.T("Not available"))
		return
	}
	title, placeholder := i18n.T("New community"), i18n.T("Community name")
	if parent != "" {
		title, placeholder = i18n.T("Create new group"), i18n.T("Group name")
	}
	col := gtk.NewBox(gtk.OrientationVertical, 18)
	col.AddCSSClass("community-form")
	entry := gtk.NewEntry()
	entry.SetPlaceholderText(placeholder)
	entry.SetMaxLength(25)
	col.Append(entry)
	submit := tabButton(i18n.T("Create"), func() {
		name := strings.TrimSpace(entry.Text())
		if name == "" {
			return
		}
		t.change(func(ctx context.Context) (model.Community, error) {
			if parent == "" {
				return svc.CreateCommunity(ctx, name)
			}
			return model.Community{}, svc.CreateCommunityGroup(ctx, parent, name)
		}, func(c model.Community) {
			if parent == "" {
				t.open(c)
			} else if t.home != nil {
				t.home.load(true)
			}
		})
	})
	submit.SetSensitive(false)
	entry.ConnectChanged(func() { submit.SetSensitive(strings.TrimSpace(entry.Text()) != "") })
	col.Append(submit)
	t.subpage(title, col)
	entry.GrabFocus()
}

// Keep account changes off the main thread. Never redirect a user who
// already left the originating page while a request was pending.
func (t *communitiesTab) change(work func(context.Context) (model.Community, error), done func(model.Community)) {
	if t.saving {
		return
	}
	t.saving = true
	page, home := t.extra, t.home
	c := t.h.Context()
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), tabLoadTimeout)
		defer cancel()
		result, err := work(ctx)
		c.Post(func() {
			t.saving = false
			if err != nil {
				t.h.Toast(i18n.T("Could not update the community. Check your connection and permissions."))
				return
			}
			if t.shown && page == t.extra && home == t.home {
				t.closeExtra()
				done(result)
			}
			t.scheduleReload()
		})
	}()
}
