package gtkui

import (
	"context"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The group preview and searchable directory share the same avatar size.
const memberAvatarSize = 48

// sameMemberJIDs reports whether a and b list the same member JIDs
// (multiset equality: duplicates count).
func sameMemberJIDs(a, b []model.Member) bool {
	if len(a) != len(b) {
		return false
	}
	counts := make(map[string]int, len(a))
	for _, m := range a {
		counts[m.JID]++
	}
	for _, m := range b {
		counts[m.JID]--
		if counts[m.JID] < 0 {
			return false
		}
	}
	return true
}

// maxAvatarWorkers bounds concurrent avatar loads of one panel.
const maxAvatarWorkers = 4

// avatarJobs is the set of avatar IDs a panel still shows (refcounted);
// a load whose row was rebound or released is skipped. Safe for
// concurrent use (loads run on goroutines).
type avatarJobs struct {
	mu   sync.Mutex
	want map[string]int
}

func (j *avatarJobs) add(id string) {
	if j == nil || id == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.want[id]++
}

func (j *avatarJobs) remove(id string) {
	if j == nil || id == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.want[id] <= 1 {
		delete(j.want, id)
		return
	}
	j.want[id]--
}

func (j *avatarJobs) wanted(id string) bool {
	if j == nil {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.want[id] > 0
}

// limitedAvatars serialises AvatarPath to at most cap(sem) concurrent
// calls; waiting honours the caller's context, and a load no row wants
// any more is skipped before and after waiting (no path, no error: the
// avatar keeps what it shows).
type limitedAvatars struct {
	model.Backend
	sem  chan struct{}
	jobs *avatarJobs
}

func (l limitedAvatars) AvatarPath(ctx context.Context, id string) (string, error) {
	if !l.jobs.wanted(id) {
		return "", nil
	}
	select {
	case l.sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-l.sem }()
	if !l.jobs.wanted(id) {
		return "", nil
	}
	return l.Backend.AvatarPath(ctx, id)
}

// limitedAvatarContext is a Context for avatars of one panel: loads use
// ctx (cancelled with the panel), at most maxAvatarWorkers run at once,
// and only IDs registered with jobsOf(c).add load. nil c gives nil
// (initials only).
func limitedAvatarContext(c *Context, ctx context.Context) *Context {
	if c == nil {
		return nil
	}
	var b model.Backend
	if c.Backend != nil {
		b = limitedAvatars{Backend: c.Backend, sem: make(chan struct{}, maxAvatarWorkers),
			jobs: &avatarJobs{want: map[string]int{}}}
	}
	return &Context{Ctx: ctx, Backend: b, Now: c.Now, Dark: c.Dark, Post: c.Post, Toast: c.Toast}
}

// jobsOf is the avatar job set of a limitedAvatarContext (nil otherwise:
// every load runs).
func jobsOf(c *Context) *avatarJobs {
	if c == nil {
		return nil
	}
	if l, ok := c.Backend.(limitedAvatars); ok {
		return l.jobs
	}
	return nil
}

// memberRow is one member line.
type memberRow struct {
	end      *gtk.Box
	section  *gtk.Label
	check    *gtk.CheckButton
	full     bool
	updating bool
	root     *gtk.Box
	avatar   *Avatar
	title    *gtk.Label
	sub      *gtk.Label
	menu     *gtk.MenuButton
	member   model.Member
	badge    *gtk.Label
	jid      string
	jobs     *avatarJobs
	a11y     string // accessible name of the bound member: title, subtitle, badge
}

func newMemberRow(avatars *Context) *memberRow {
	r := &memberRow{jobs: jobsOf(avatars)}
	r.avatar = NewAvatar(avatars, "", "", memberAvatarSize)
	r.title = gtk.NewLabel("")
	r.title.AddCSSClass("member-title")
	r.title.SetXAlign(0)
	r.title.SetEllipsize(pango.EllipsizeEnd)
	r.sub = gtk.NewLabel("")
	r.sub.AddCSSClass("member-subtitle")
	r.sub.SetXAlign(0)
	r.sub.SetEllipsize(pango.EllipsizeEnd)
	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(r.title)
	text.Append(r.sub)
	r.badge = gtk.NewLabel("")
	r.badge.AddCSSClass("admin-pill")
	r.badge.SetVAlign(gtk.AlignCenter)
	r.root = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.root.AddCSSClass("member-row")
	r.root.Append(r.avatar.Root)
	r.root.Append(text)
	r.end = gtk.NewBox(gtk.OrientationVertical, 0)
	r.end.SetVAlign(gtk.AlignCenter)
	r.end.SetHAlign(gtk.AlignEnd)
	r.end.Append(r.badge)
	r.root.Append(r.end)
	return r
}

// bind shows m (self as "You").
func (r *memberRow) bind(m model.Member, self string) {
	title := view.MemberTitle(m, self)
	r.title.SetText(title)
	sub := view.MemberSubtitle(m, self)
	r.sub.SetText(sub)
	r.sub.SetVisible(sub != "")
	badge := view.MemberBadge(m)
	r.badge.SetText(badge)
	r.badge.SetVisible(badge != "" && r.check == nil)
	r.a11y = joinNonEmpty(", ", title, sub, badge)
	if r.jid != m.JID {
		r.jobs.remove(r.jid)
		r.jobs.add(m.JID)
		r.jid = m.JID
		r.avatar.Update(m.JID, title)
	}
}

// release forgets the row's avatar job (row removed or torn down).
func (r *memberRow) release() {
	if r.menu != nil {
		r.menu.Popdown()
	}
	r.member = model.Member{}
	r.jobs.remove(r.jid)
	r.jid = ""
}

// openMember opens the direct chat of m (Decision 7); self does nothing.
func openMember(h *Host, m model.Member) {
	if m.JID == "" || m.JID == h.SelfJID() {
		return
	}
	name := m.Name
	if name == "" {
		name = view.MemberTitle(m, "")
	}
	h.SelectChatWith(model.Chat{ID: m.JID, Name: name, Kind: model.ChatDirect})
}

// membersSection is the members block of a group's info page.
type membersSection struct {
	p           *chatInfoPanel
	root        *gtk.Box
	add, invite *gtk.Button
	count       *gtk.Label
	search      *gtk.Button
	list        *gtk.ListBox
	rows        []*memberRow
	shown       []model.Member
	more        *gtk.Button
	sorted      []model.Member
	page        *membersPage // the open members page
}

func newMembersSection(p *chatInfoPanel) *membersSection {
	s := &membersSection{p: p}
	s.count = gtk.NewLabel("")
	s.count.AddCSSClass("info-row-title")
	s.count.AddCSSClass("members-count")
	s.count.SetXAlign(0)
	s.count.SetHExpand(true)
	s.search = gtk.NewButton()
	s.search.AddCSSClass("members-search")
	s.search.SetTooltipText(i18n.T("Search members"))
	s.search.SetChild(newIcon(iconSearch, 20, "info-icon"))
	s.search.ConnectClicked(func() { s.openPage(true) })
	head := gtk.NewBox(gtk.OrientationHorizontal, 12)
	head.AddCSSClass("info-row")
	head.Append(s.count)
	head.Append(s.search)

	s.list = gtk.NewListBox()
	s.list.AddCSSClass("members-preview")
	atActivatableListBox(s.list) // AT-SPI selection opens a row (a11y_nav.go)
	singleTabStop(s.list)        // Tab leaves the list, arrows move between rows (a11y_tabstop.go)
	s.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(s.shown) {
			p.memberProfile(s.shown[i])
		}
	})

	s.more = gtk.NewButtonWithLabel("")
	s.more.SetHAlign(gtk.AlignStart)
	s.more.AddCSSClass("members-more")
	s.more.ConnectClicked(func() { s.openPage(false) })

	s.root = infoBlock()
	s.root.AddCSSClass("info-members")
	s.root.Append(head)
	if p.manager() != nil {
		s.add = memberShortcut(i18n.T("Add member"), iconCallPerson, true, p.addMembersPage)
		s.invite = memberShortcut(i18n.T("Invite to group via email"), memberMailIcon, true, p.emailGroupLink)
		s.root.Append(s.add)
		s.root.Append(s.invite)
	}
	s.root.Append(s.list)
	s.root.Append(s.more)
	if _, ok := p.h.Backend().(model.GroupMemberHistory); ok {
		s.root.Append(memberShortcut(i18n.T("View member changes"), memberChangesIcon, false, p.memberChanges))
	}
	s.Refresh()
	return s
}

func (s *membersSection) Root() gtk.Widgetter { return s.root }

func (s *membersSection) Refresh() {
	g := s.p.group
	if g == nil || len(g.Members) == 0 {
		if s.page != nil {
			s.p.memberModal.close()
		}
		s.root.SetVisible(false)
		return
	}
	self := s.p.selfJID()
	if s.add != nil {
		s.add.SetVisible(s.p.canManage(model.AddMembers))
		s.invite.SetVisible(s.p.canManage(model.RestrictEditing))
	}
	// Reuse the off-main-thread sort only when it is a permutation of
	// this group's members: a length-only match could reuse a stale
	// order after a membership change that bypassed applyGroup.
	if s.p.sortedMembers != nil && len(s.p.sortedMembers) == len(g.Members) && sameMemberJIDs(s.p.sortedMembers, g.Members) {
		s.sorted = s.p.sortedMembers
	} else {
		s.sorted = view.SortMembers(g.Members, self)
	}
	n := max(g.ParticipantCount, len(s.sorted))
	s.count.SetText(view.MembersCountLabel(n))
	shown, more := view.PreviewMembers(s.sorted, false)
	s.shown = shown
	for len(s.rows) < len(shown) {
		r := newMemberRow(s.p.avatars)
		r.enableManagement(s.p)
		s.rows = append(s.rows, r)
		s.list.Append(r.root)
	}
	for len(s.rows) > len(shown) {
		s.rows[len(s.rows)-1].release()
		s.rows = s.rows[:len(s.rows)-1]
		if row := s.list.RowAtIndex(len(s.rows)); row != nil {
			s.list.Remove(row)
		}
	}
	for i, m := range shown {
		s.rows[i].bind(m, self)
		s.rows[i].bindManagement(m, self)
		if row := s.list.RowAtIndex(i); row != nil {
			setListBoxRowActivatable(row, m.JID != self) // rows are refilled in place
			settingsA11yLabelC(row, s.rows[i].a11y)      // the row is what AT sees
		}
	}
	s.more.SetLabel(i18n.Tf("View all (%d more)", more))
	s.more.SetVisible(more > 0)
	s.root.SetVisible(true)
	if s.page != nil {
		s.page.setMembers(s.sorted, self)
	}
}

func (s *membersSection) Close() {
	for _, r := range s.rows {
		r.release()
	}
	s.page = nil
}

// Search and View all open the same directory over the conversation.
func (s *membersSection) openPage(focusSearch bool) {
	p := s.p
	if p.closed || len(s.sorted) == 0 || s.page != nil {
		return
	}
	page := buildMembersPage(p.h, p.avatars, s.sorted, p.selfJID(), false)
	page.owner = p
	s.page = page
	if !p.memberDialog(i18n.T("Search members"), page.root, func() { page.release(); s.page = nil }) {
		return
	}
	if focusSearch {
		page.entry.GrabFocus()
	} else {
		page.list.GrabFocus()
	}
}

// pictureChanged reloads the avatars of jid.
func (s *membersSection) pictureChanged(jid string) {
	for _, r := range s.rows {
		if r.jid == jid {
			r.avatar.Reload()
		}
	}
	if s.page != nil {
		s.page.pictureChanged(jid)
	}
}
