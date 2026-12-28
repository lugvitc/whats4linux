// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

type manageProbe struct {
	*fake.Backend
	changes chan model.GroupChange
	created chan model.NewGroup
}

func (b *manageProbe) GroupDetails(ctx context.Context, id string) (model.GroupInfo, error) {
	g, e := b.Backend.GroupDetails(ctx, id)
	g.SelfIsMember = true
	g.SelfIsAdmin = true
	g.ApproveNewMembers = true
	return g, e
}

func (b *manageProbe) ChangeGroup(_ context.Context, _ string, c model.GroupChange) (int, error) {
	b.changes <- c
	return 0, nil
}

func (b *manageProbe) CreateGroup(_ context.Context, g model.NewGroup) (model.Chat, int, error) {
	b.created <- g
	return model.Chat{ID: fake.M5GroupID, Name: g.Name, Kind: model.ChatGroup}, 0, nil
}

func (b *manageProbe) GroupRequests(context.Context, string) ([]model.Member, error) {
	return []model.Member{{JID: "12025550123@s.whatsapp.net", Name: "Rob"}}, nil
}

func (b *manageProbe) GroupInviteLink(context.Context, string, bool) (string, error) {
	return "https://chat.whatsapp.com/test", nil
}

func TestManageGroupPages(t *testing.T) {
	setupChatInfo(t)
	b := &manageProbe{Backend: newM5(t), changes: make(chan model.GroupChange, 10)}
	var p *chatInfoPanel
	var sw *gtk.Switch
	runUISteps(t, b, Options{}, steps(stepLoaded, stepInfo(fake.M5GroupID),
		uiStep{"permissions", func(u *ui) bool {
			p = panelOf(u)
			if !p.profile.edit.Visible() {
				failf("no group edit button")
			}
			if p.members.rows[0].menu == nil {
				failf("member menu missing")
			}
			p.permissionsPage()
			sw = findCSS(p.nav.stack.VisibleChild(), "switch").(*gtk.Switch)
			sw.SetActive(!sw.Active())
			return true
		}},
		uiStep{"edit permission changed", func(u *ui) bool {
			if !sw.Sensitive() {
				return false
			}
			select {
			case c := <-b.changes:
				if c.Action != model.RestrictEditing || c.Enabled == sw.Active() {
					failf("permission %+v", c)
				}
			default:
				failf("no permission update")
			}
			p.nav.Pop()
			p.addMembersPage()
			return true
		}},
		uiStep{"member picker", func(u *ui) bool {
			if p.memberModal == nil {
				failf("no add member picker")
				return true
			}
			p.memberModal.close()
			p.editGroupText(true)
			p.nav.Pop()
			p.picturePage()
			p.nav.Pop()
			p.invitePage()
			return true
		}},
		uiStep{"link loaded", func(u *ui) bool {
			if !hasLabel(p.nav.stack.VisibleChild(), "https://chat.whatsapp.com/test") {
				return false
			}
			p.nav.Pop()
			p.requestsPage()
			return true
		}},
		uiStep{"requests", func(u *ui) bool {
			if !hasLabel(p.nav.stack.VisibleChild(), "Rob") {
				return false
			}
			p.nav.Pop()
			g := *p.group
			g.SelfIsAdmin = false
			g.Locked = true
			g.AdminAddOnly = true
			p.applyGroup(g)
			if p.profile.edit.Visible() || p.canManage(model.RemoveMember) {
				failf("admin actions after demotion")
			}
			return true
		}},
	)...)
}

func TestCreateGroupPicker(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	s, _ := newTestSidebar(t, &manageProbe{Backend: newM5(t)})
	win := gtk.NewWindow()
	win.SetChild(s.Root)
	defer win.Destroy()
	s.openCompose()
	s.compose.newGroup()
	if s.compose.root.VisibleChildName() != "members" {
		t.Fatal("missing picker")
	}
	s.compose.groupForm([]string{"14155550123@s.whatsapp.net"})
	if s.compose.root.VisibleChildName() != "create" {
		t.Fatal("missing group form")
	}
	s.escape()
	s.escape()
	s.escape()
	if s.compose != nil {
		t.Fatal("drawer still open")
	}
}

func (b *manageProbe) ShareableContacts(context.Context) ([]model.Contact, error) {
	return []model.Contact{{FullName: "Casey", JID: "14155550123@s.whatsapp.net"}}, nil
}

func TestCreateGroupSubmission(t *testing.T) {
	setupChatInfo(t)
	b := &manageProbe{Backend: newM5(t), created: make(chan model.NewGroup, 1)}
	runUISteps(t, b, Options{}, steps(patient(stepLoaded, 3),
		uiStep{"open new group", func(u *ui) bool {
			u.sidebar.openCompose()
			u.sidebar.compose.newGroup()
			return true
		}},
		uiStep{"choose a member", func(u *ui) bool {
			page := gtk.BaseWidget(u.sidebar.compose.root.VisibleChild())
			if !hasLabel(page, "Casey") {
				return false
			}
			list := findCSS(page, "listview").(*gtk.ListView)
			list.Emit("activate", uint(0))
			picker := gtk.BaseWidget(page.LastChild())
			next := picker.LastChild().(*gtk.Button)
			if !next.Sensitive() {
				failf("next disabled after selecting a contact")
			}
			next.Emit("clicked")
			return true
		}},
		uiStep{"submit name and permissions", func(u *ui) bool {
			page := u.sidebar.compose.root.VisibleChild()
			if !gtk.BaseWidget(page).Mapped() {
				return false
			}
			entry := findCSS(page, "entry").(*gtk.Entry)
			entry.SetText("  Weekend  ")
			findCSS(page, "switch").(*gtk.Switch).SetActive(false)
			entry.Emit("activate")
			return true
		}},
		uiStep{"created chat opened", func(u *ui) bool {
			if u.sidebar.compose != nil {
				return false
			}
			chat, ok := u.c.Host().OpenChat()
			if !ok || chat.ID != fake.M5GroupID {
				return false
			}
			g := <-b.created
			if g.Name != "Weekend" || len(g.Members) != 1 || g.Members[0] != "14155550123@s.whatsapp.net" || !g.Settings.AdminEditOnly {
				failf("wrong group submitted: %+v", g)
			}
			return true
		}},
	)...)
}

func TestGroupAdminDirectory(t *testing.T) {
	setupChatInfo(t)
	b := &manageProbe{Backend: newM5(t), changes: make(chan model.GroupChange, 12)}
	var p *chatInfoPanel
	var editor *adminPicker
	var promote, demote model.Member
	var regular, admin *memberRow
	shot := func(name string, w gtk.Widgetter) {
		if dir := os.Getenv("W4L_GROUP_SHOTS"); dir != "" {
			widget := gtk.BaseWidget(w)
			if err := saveWidgetPNG(w, widget.Width(), widget.Height(), filepath.Join(dir, name+".png")); err != nil {
				failf("save %s: %v", name, err)
			}
		}
	}
	runUISteps(t, b, Options{Theme: "dark"}, steps(stepLoaded, stepSelf, stepInfo(fake.M5GroupID),
		uiStep{"group controls", func(u *ui) bool {
			p = panelOf(u)
			if p.memberModal != nil || len(p.members.rows) != 6 {
				failf("unexpected group preview")
			}
			for _, m := range p.group.Members {
				if p.canEditMember(m) {
					if m.IsAdmin {
						demote = m
					} else {
						promote = m
					}
				}
			}
			if promote.JID == "" || demote.JID == "" || p.canEditMember(p.members.shown[0]) || p.canEditMember(p.members.shown[1]) {
				failf("wrong editable roles")
				return true
			}
			u.window.SetDefaultSize(1600, 900)
			return true
		}},
		stepSizeSettled(),
		uiStep{"preview", func(u *ui) bool {
			shot("members", p.members.root)
			expectLabels("shortcuts", p.members.root, "Add member", "Invite to group via email")
			for _, r := range p.members.rows {
				if r.member.IsAdmin && p.canEditMember(r.member) {
					admin = r
					r.menu.Popup()
					break
				}
			}
			if admin == nil {
				failf("no editable admin in preview")
			}
			return true
		}},
		uiStep{"admin actions", func(u *ui) bool {
			pop := admin.menu.Popover()
			if pop == nil || !pop.Mapped() {
				return false
			}
			expectLabels("admin menu", pop, "Dismiss as admin", "Remove", "Verify security code")
			if hasLabel(pop, "Make group admin") || hasLabel(pop, "Contact info") {
				failf("wrong actions in admin preview")
			}
			admin.menu.Popdown()
			p.members.openPage(true)
			return true
		}},
		stepSizeSettled(),
		uiStep{"open actions", func(u *ui) bool {
			page := p.members.page
			if page == nil || page.boundRows() == 0 {
				return false
			}
			shot("directory", p.memberModal.card)
			for key, i := range page.rowItems {
				r := page.rows[key]
				if p.canEditMember(r.member) && !r.member.IsAdmin && r.root.Mapped() {
					regular = r
					page.list.Emit("activate", uint(i))
					break
				}
			}
			if regular == nil {
				failf("no member row")
			}
			return true
		}},
		uiStep{"role menu", func(u *ui) bool {
			pop := regular.menu.Popover()
			if pop == nil || !pop.Mapped() {
				return false
			}
			expectLabels("member menu", pop, "Make group admin", "Remove", "Contact info", "Verify security code")
			if hasLabel(pop, "Dismiss as admin") {
				failf("dismiss offered on a member")
			}
			regular.menu.Popdown()
			p.memberModal.close()
			p.permissionsPage()
			return true
		}},
		stepSizeSettled(),
		uiStep{"edit admins", func(u *ui) bool {
			expectLabels("permissions", p.nav.stack.VisibleChild(), "Members can", "Admins can", "Edit group admins", "Send message history")
			shot("permissions", p.nav.stack.VisibleChild())
			p.editAdmins()
			editor = p.adminEditor
			return editor != nil
		}},
		stepSizeSettled(),
		uiStep{"admin search", func(u *ui) bool {
			shot("admins", p.memberModal.card)
			editor.toggle(p.members.shown[0])
			editor.toggle(p.members.shown[1])
			if len(editor.edits) != 0 {
				failf("owner or self editable")
			}
			editor.page.entry.SetText(promote.Name)
			return true
		}},
		uiStep{"check role", func(u *ui) bool {
			for _, r := range editor.page.rows {
				if r.member.JID == promote.JID && r.root.Mapped() {
					if r.check.Active() {
						failf("regular checked")
					}
					r.check.SetActive(true)
					editor.toggle(demote)
					editor.page.entry.SetText("")
					editor.refresh()
					if len(b.changes) != 0 || len(editor.edits) != 2 {
						failf("selection lost or saved too early")
					}
					editor.submit()
					return true
				}
			}
			return false
		}},
		uiStep{"admin changes", func(u *ui) bool {
			if p.adminEditor != nil {
				return false
			}
			for _, c := range []model.GroupChange{{Action: model.PromoteMember, Members: []string{promote.JID}}, {Action: model.DemoteMember, Members: []string{demote.JID}}} {
				select {
				case got := <-b.changes:
					if got.Action != c.Action || !slices.Equal(got.Members, c.Members) {
						failf("got %+v want %+v", got, c)
					}
				default:
					failf("no role change")
				}
			}
			p.editAdmins()
			p.adminEditor.toggle(promote)
			p.memberModal.close()
			if len(b.changes) != 0 {
				failf("cancel saved changes")
			}
			p.editAdmins()
			g := *p.group
			g.SelfIsAdmin = false
			p.applyGroup(g)
			if p.adminEditor != nil || p.memberModal != nil || p.permissions.root.Sensitive() {
				failf("demotion kept management controls active")
			}
			return true
		}})...)
}
