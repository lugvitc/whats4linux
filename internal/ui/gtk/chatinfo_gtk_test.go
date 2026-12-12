// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupChatInfo isolates the registries and registers the info panel.
func setupChatInfo(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	isolateInfoSections(t)
	registerChatInfo()
}

// newM5 is the fake m5 scenario.
func newM5(t *testing.T) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: "m5", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// panelOf is the open info panel of u (nil = none).
func panelOf(u *ui) *chatInfoPanel { return hubOf(u.c.Host()).panel }

// stepSelf waits until our JID is known (members show "You").
var stepSelf = uiStep{"self known", func(u *ui) bool { return u.c.Host().SelfJID() != "" }}

// stepInfo opens chatID and its info panel and waits for the first load.
func stepInfo(chatID string) []uiStep {
	return steps(stepOpen(chatID),
		uiStep{"open info " + chatID, func(u *ui) bool {
			chat, ok := u.c.Host().OpenChat()
			if !ok {
				return false
			}
			toggleChatInfo(u.c.Host(), chat)
			return true
		}},
		stepInfoLoaded)
}

var stepInfoLoaded = uiStep{"info loaded", func(u *ui) bool {
	p := panelOf(u)
	return p != nil && p.loaded && !p.loading && u.c.Host().SidePanelID() == chatInfoPanelID
}}

// labels collects the texts of the visible labels (and button labels)
// under w.
func labels(w gtk.Widgetter) []string {
	var out []string
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if w == nil || !w.Visible() || !w.ChildVisible() {
			return
		}
		if l, ok := w.Cast().(*gtk.Label); ok {
			out = append(out, l.Text())
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(w))
	return out
}

func hasLabel(w gtk.Widgetter, text string) bool { return slices.Contains(labels(w), text) }

func expectLabels(where string, w gtk.Widgetter, texts ...string) {
	got := labels(w)
	for _, s := range texts {
		if !slices.Contains(got, s) {
			failf("%s: label %q missing in %q", where, s, got)
			return
		}
	}
}

// pressShortcut activates the shortcut with trigger on w's shortcut
// controllers (a key press stand-in); it reports whether one handled it.
func pressShortcut(w gtk.Widgetter, trigger string) bool {
	base := gtk.BaseWidget(w)
	ctrls := base.ObserveControllers()
	for i := uint(0); i < ctrls.NItems(); i++ {
		sc, ok := ctrls.Item(i).Cast().(*gtk.ShortcutController)
		if !ok {
			continue
		}
		for j := uint(0); j < sc.NItems(); j++ {
			s, ok := sc.Item(j).Cast().(*gtk.Shortcut)
			if !ok || !strings.Contains(gtk.BaseShortcutTrigger(s.Trigger()).String(), trigger) {
				continue
			}
			if gtk.BaseShortcutAction(s.Action()).Activate(0, w, nil) {
				return true
			}
		}
	}
	return false
}

// bannerOf is the info banner of u's chat view.
func bannerOf(u *ui) *infoBanner {
	for _, b := range hubOf(u.c.Host()).banners {
		if b.h == u.c.Host() && gtk.BaseWidget(b.root).Root() != nil {
			return b
		}
	}
	return nil
}

func toast(u *ui) string { return u.toastLabel.Text() }

// confirmOf is the open confirmation dialog (nil = none).
func confirmOf(u *ui) *confirmDialog { return hubOf(u.c.Host()).confirm }

func TestChatInfoContact(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"rows", func(u *ui) bool {
			p := panelOf(u)
			if u.panel.title.Text() != "Contact info" {
				failf("title %q", u.panel.title.Text())
			}
			if !slices.Equal(p.ids, []string{"profile", "about", "media", "mute", "actions"}) {
				failf("sections %v", p.ids)
			}
			expectLabels("contact", p.nav.stack, "Dr. Ananya Rao", "+91 98000 50100", "About",
				"Available Mon–Fri, 9 am–5 pm. For emergencies call the clinic.", "Phone", "Business account",
				"Media, links and docs", "No media available", "Mute notifications", "Disappearing messages", "Off",
				"Block Dr. Ananya Rao", "Report contact")
			if hasLabel(p.nav.stack, "Exit group") {
				failf("exit group on a contact")
			}
			return true
		}},
		uiStep{"escape closes", func(u *ui) bool {
			if !pressShortcut(u.panel.root, "Escape") {
				failf("escape not handled")
			}
			if u.c.Host().SidePanelID() != "" || panelOf(u) != nil {
				failf("panel still open")
			}
			return true
		}},
	)...)
}

func TestChatInfoGroup(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded, stepSelf,
		stepInfo(fake.M5GroupID),
		uiStep{"group", func(u *ui) bool {
			p := panelOf(u)
			if u.panel.title.Text() != "Group info" {
				failf("title %q", u.panel.title.Text())
			}
			expectLabels("group", p.nav.stack, "Group · 14 participants", "14 members", "Group admin",
				"Disappearing messages", "7 days", "Exit group", "Report group")
			created := ""
			for _, l := range labels(p.nav.stack) {
				if strings.HasPrefix(l, "Group created by Rajesh Kumar, on ") {
					created = l
				}
			}
			if created == "" {
				failf("created line missing: %q", labels(p.nav.stack))
			}
			m := p.members
			if len(m.rows) != 10 || !m.more.Visible() || m.more.Label() != "View all (4 more)" {
				failf("preview %d rows, more %v %q", len(m.rows), m.more.Visible(), m.more.Label())
			}
			var titles []string
			for _, r := range m.rows {
				titles = append(titles, r.title.Text())
			}
			want := []string{"You", "Rajesh Kumar", "Sunita Rao", "Tom Becker", "Aisha Khan", "Benoît Laurent"}
			if !slices.Equal(titles[:len(want)], want) {
				failf("order %v", titles)
			}
			if !m.rows[1].badge.Visible() || m.rows[4].badge.Visible() || m.rows[0].sub.Visible() {
				failf("badges/subtitles wrong")
			}
			if row := m.list.RowAtIndex(0); row.Activatable() {
				failf("self row activatable")
			}
			// View all pushes the members page; Escape pops it.
			m.more.Emit("clicked")
			if p.nav.depth() != 1 || m.page == nil || len(m.page.shown) != 14 {
				failf("view all: depth %d", p.nav.depth())
			}
			if !pressShortcut(p.nav.stack, "Escape") || p.nav.depth() != 0 || m.page != nil {
				failf("escape did not pop")
			}
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("escape on a sub-page closed the panel")
			}
			// Activating a member opens their direct chat (closing the panel).
			m.list.RowAtIndex(1).Activate()
			return true
		}},
		uiStep{"member chat opened", func(u *ui) bool {
			return u.chatView.ChatID() == "919800050001@s.whatsapp.net" && panelOf(u) == nil
		}},
	)...)
}

func TestChatInfoToggle(t *testing.T) {
	setupChatInfo(t)
	var infoButton *gtk.Button
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepOpen(fake.M5ContactID),
		uiStep{"header icon", func(u *ui) bool {
			for _, e := range u.chatView.header {
				if e.id == headerInfo {
					b, ok := e.widget.(*gtk.Button)
					if !ok || !b.Visible() {
						failf("info is not a visible button")
					}
					infoButton = b
				}
			}
			infoButton.Emit("clicked")
			return u.c.Host().SidePanelID() == chatInfoPanelID
		}},
		stepInfoLoaded,
		uiStep{"icon closes", func(u *ui) bool {
			infoButton.Emit("clicked")
			if u.c.Host().SidePanelID() != "" {
				failf("second click did not close")
			}
			// The title activation toggles too.
			chat, _ := u.c.Host().OpenChat()
			extensions.titleActivate(u.c.Host(), chat)
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("title did not open")
			}
			extensions.titleActivate(u.c.Host(), chat)
			if u.c.Host().SidePanelID() != "" {
				failf("title did not close")
			}
			extensions.titleActivate(u.c.Host(), chat)
			return true
		}},
		stepOpen(fake.M5GroupID),
		uiStep{"switch closes", func(u *ui) bool {
			if u.c.Host().SidePanelID() != "" || panelOf(u) != nil {
				failf("panel survived a chat switch")
			}
			// Opening the group's panel while the contact's would be open
			// replaces it.
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			if p := panelOf(u); p == nil || p.kind != infoGroup {
				failf("group panel not open")
			}
			toggleChatInfo(u.c.Host(), model.Chat{ID: "x@newsletter", Kind: model.ChatNewsletter})
			if panelOf(u) == nil {
				failf("a channel toggled the panel")
			}
			return true
		}},
	)...)
}

func TestMembersPageSearch(t *testing.T) {
	setupChatInfo(t)
	var page *membersPage
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded, stepSelf,
		stepInfo(fake.M5GroupID),
		uiStep{"search button", func(u *ui) bool {
			p := panelOf(u)
			p.members.search.Emit("clicked")
			page = p.members.page
			if page == nil || p.nav.depth() != 1 || p.nav.title[0] != "14 members" {
				failf("members page did not open")
			}
			page.entry.SetText("rajesh")
			return true
		}},
		uiStep{"filtered by name", func(u *ui) bool {
			return len(page.shown) == 1 && page.shown[0].Name == "Rajesh Kumar"
		}},
		uiStep{"filtered by number", func(u *ui) bool {
			page.entry.SetText("+91 98000 50001")
			page.filter()
			if len(page.shown) != 1 || page.shown[0].Name != "Rajesh Kumar" {
				failf("number search %v", page.shown)
			}
			page.entry.SetText("zzz")
			page.filter()
			if len(page.shown) != 0 || !page.empty.Visible() {
				failf("no match not shown")
			}
			page.entry.SetText("")
			page.filter()
			if len(page.shown) != 14 || page.empty.Visible() {
				failf("reset %d", len(page.shown))
			}
			return true
		}},
		uiStep{"rows bound", func(u *ui) bool { return page.boundRows() > 0 }},
	)...)
}

// bigGroupBackend serves a 1024-member M5GroupID.
type bigGroupBackend struct{ *fake.Backend }

func (b bigGroupBackend) GroupDetails(ctx context.Context, id string) (model.GroupInfo, error) {
	g, err := b.Backend.GroupDetails(ctx, id)
	if err != nil || id != fake.M5GroupID {
		return g, err
	}
	for i := len(g.Members); i < 1024; i++ {
		g.Members = append(g.Members, model.Member{JID: fmt.Sprintf("4477%06d@s.whatsapp.net", i), Name: fmt.Sprintf("Member %04d", i)})
	}
	g.ParticipantCount = len(g.Members)
	return g, nil
}

func TestMembersPageVirtualised(t *testing.T) {
	setupChatInfo(t)
	var page *membersPage
	runUISteps(t, bigGroupBackend{newM5(t)}, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"view all", func(u *ui) bool {
			p := panelOf(u)
			if p.members.more.Label() != "View all (1014 more)" || !hasLabel(p.nav.stack, "1024 members") {
				failf("labels %q", p.members.more.Label())
			}
			p.members.openPage(false)
			page = p.members.page
			return true
		}},
		uiStep{"bound", func(u *ui) bool { return page.boundRows() > 0 }},
		uiStep{"allocated", func(u *ui) bool { return page.list.AllocatedHeight() > 0 }},
		uiStep{"virtualised", func(u *ui) bool {
			// GtkListView keeps at most a few hundred row widgets; the
			// page's list must be height-constrained (not 1024 rows tall).
			if n := page.boundRows(); n > 256 || len(page.rows) > 256 {
				failf("%d rows bound, %d built for 1024 members", n, len(page.rows))
			}
			if h := page.list.AllocatedHeight(); h > u.window.AllocatedHeight() {
				failf("list height %d: not virtualised", h)
			}
			return true
		}},
	)...)
}

// muteFailBackend fails every mute change.
type muteFailBackend struct{ *fake.Backend }

func (muteFailBackend) ToggleChatMute(context.Context, string, bool) error {
	return errors.New("offline")
}

func TestChatInfoMuteRollback(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, muteFailBackend{newM5(t)}, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"toggle", func(u *ui) bool {
			sw := panelOf(u).mute.sw
			if sw.Active() {
				failf("muted at start")
			}
			sw.SetActive(true)
			if !panelOf(u).mute.busy || sw.Sensitive() {
				failf("not busy")
			}
			return true
		}},
		uiStep{"rolled back", func(u *ui) bool {
			m := panelOf(u).mute
			return !m.busy && !m.sw.Active() && m.sw.Sensitive() && toast(u) == failMute
		}},
	)...)
}

func TestChatInfoMuteSync(t *testing.T) {
	setupChatInfo(t)
	fb := newM5(t)
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"mute", func(u *ui) bool { panelOf(u).mute.sw.SetActive(true); return true }},
		uiStep{"muted in list", func(u *ui) bool {
			c, ok := u.sidebar.list.chat(fake.M5ContactID)
			return ok && c.Muted && panelOf(u).mute.sw.Active() && !panelOf(u).mute.busy
		}},
		uiStep{"unmute elsewhere", func(u *ui) bool {
			go fb.ToggleChatMute(context.Background(), fake.M5ContactID, false)
			return true
		}},
		uiStep{"switch follows", func(u *ui) bool { return !panelOf(u).mute.sw.Active() }},
	)...)
}

func TestChatInfoDisappearing(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"open timer page", func(u *ui) bool {
			m := panelOf(u).mute
			m.timerRow.Emit("clicked")
			if m.radios == nil || !m.radios[0].Active() || panelOf(u).nav.depth() != 1 {
				failf("timer page")
			}
			m.radios[24*time.Hour].SetActive(true)
			return true
		}},
		uiStep{"set", func(u *ui) bool {
			m := panelOf(u).mute
			return !m.timerBusy && m.timerValue.Text() == "24 hours" && panelOf(u).contact.DisappearingTimer == 24*time.Hour
		}},
		uiStep{"pop", func(u *ui) bool {
			p := panelOf(u)
			p.nav.Pop()
			if p.mute.radios != nil || p.nav.depth() != 0 {
				failf("pop kept the radios")
			}
			return true
		}},
	)...)
}

func TestChatInfoBlockFlow(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"cancel", func(u *ui) bool {
			panelOf(u).actions.block.Emit("clicked")
			d := confirmOf(u)
			if d == nil || u.fullPages.top() != confirmPageID || !hasLabel(d.root, "Block Dr. Ananya Rao?") {
				failf("no block dialog")
				return true
			}
			if !pressShortcut(u.window, "Escape") && !u.fullPages.close("") {
				failf("escape")
			}
			if confirmOf(u) != nil || infoStateOf(u.c.Host()).blocked[fake.M5ContactID] {
				failf("cancel blocked")
			}
			panelOf(u).actions.block.Emit("clicked")
			confirmOf(u).confirm.Emit("clicked")
			return true
		}},
		uiStep{"blocked", func(u *ui) bool {
			b := bannerOf(u)
			return infoStateOf(u.c.Host()).blocked[fake.M5ContactID] && toast(u) == "Blocked Dr. Ananya Rao" &&
				panelOf(u).actions.blockLabel.Text() == "Unblock Dr. Ananya Rao" &&
				b != nil && b.root.Visible() && b.label.Text() == bannerBlocked && b.unblock.Visible()
		}},
		uiStep{"unblock from banner", func(u *ui) bool {
			bannerOf(u).unblock.Emit("clicked")
			d := confirmOf(u)
			if d == nil || !hasLabel(d.root, "Unblock Dr. Ananya Rao?") {
				failf("no unblock dialog")
				return true
			}
			// Enter confirms.
			if !pressShortcut(d.card, "Return") {
				failf("enter not handled")
			}
			return true
		}},
		uiStep{"unblocked", func(u *ui) bool {
			return !infoStateOf(u.c.Host()).blocked[fake.M5ContactID] && !bannerOf(u).root.Visible() &&
				panelOf(u).actions.blockLabel.Text() == "Block Dr. Ananya Rao"
		}},
	)...)
}

func TestChatInfoLeaveFlow(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"exit", func(u *ui) bool {
			panelOf(u).actions.exit.Emit("clicked")
			d := confirmOf(u)
			if d == nil || !hasLabel(d.root, "Exit \"Neighbourhood Watch \U0001F3D8️\"?") ||
				!hasLabel(d.root, "Only group admins will be notified that you left the group.") {
				failf("no exit dialog: %q", labels(d.root))
				return true
			}
			d.confirm.Emit("clicked")
			return true
		}},
		uiStep{"left", func(u *ui) bool {
			p := panelOf(u)
			b := bannerOf(u)
			return !p.selfIsMember() && !p.actions.exit.Visible() && p.actions.report.Visible() &&
				!p.mute.timerRow.Visible() && b.root.Visible() && b.label.Text() == bannerLeft && !b.unblock.Visible()
		}},
		uiStep{"toast", func(u *ui) bool {
			if toast(u) != doneExit {
				failf("toast %q", toast(u))
			}
			// The report dialog of a left group has no "Also exit group".
			panelOf(u).actions.report.Emit("clicked")
			if d := confirmOf(u); d == nil || d.check != nil {
				failf("report dialog of a left group")
			}
			confirmOf(u).cancel.Emit("clicked")
			return true
		}},
	)...)
}

func TestChatInfoReportUnsupported(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"report + block", func(u *ui) bool {
			panelOf(u).actions.report.Emit("clicked")
			d := confirmOf(u)
			if d == nil || d.check == nil || !hasLabel(d.root, "Also block contact") ||
				!hasLabel(d.root, "The last 5 messages will be sent to WhatsApp.") {
				failf("report dialog")
				return true
			}
			d.check.SetActive(true)
			d.confirm.Emit("clicked")
			return true
		}},
		uiStep{"unsupported, still blocked", func(u *ui) bool {
			return toast(u) == "Reporting isn't available. Contact blocked." &&
				infoStateOf(u.c.Host()).blocked[fake.M5ContactID] && bannerOf(u).root.Visible()
		}},
		stepInfo(fake.M5GroupID),
		uiStep{"group report", func(u *ui) bool {
			panelOf(u).actions.report.Emit("clicked")
			d := confirmOf(u)
			if d == nil || d.check == nil || !hasLabel(d.root, "Also exit group") {
				failf("group report dialog")
				return true
			}
			d.confirm.Emit("clicked")
			return true
		}},
		uiStep{"group unsupported", func(u *ui) bool {
			return toast(u) == "Reporting isn't available." && panelOf(u).selfIsMember()
		}},
	)...)
}

func TestBlockedBannerFollowsEvents(t *testing.T) {
	setupChatInfo(t)
	fb := newM5(t)
	ctx := context.Background()
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M5BlockedID),
		uiStep{"blocked banner", func(u *ui) bool {
			b := bannerOf(u)
			return b != nil && b.root.Visible() && b.label.Text() == bannerBlocked
		}},
		uiStep{"unblock on the phone", func(u *ui) bool {
			go fb.SetBlocked(ctx, fake.M5BlockedID, false)
			return true
		}},
		uiStep{"banner hides", func(u *ui) bool { return !bannerOf(u).root.Visible() }},
		uiStep{"block again", func(u *ui) bool {
			go fb.SetBlocked(ctx, fake.M5BlockedID, true)
			return true
		}},
		uiStep{"banner shows", func(u *ui) bool { return bannerOf(u).root.Visible() }},
		// Another chat: the banner follows the open chat only.
		stepOpen(fake.M5ContactID),
		uiStep{"contact has none", func(u *ui) bool { return !bannerOf(u).root.Visible() }},
		stepOpen(fake.M5GroupID),
		uiStep{"leave on the phone", func(u *ui) bool {
			go fb.LeaveGroup(ctx, fake.M5GroupID)
			return true
		}},
		uiStep{"left banner", func(u *ui) bool {
			b := bannerOf(u)
			return b.root.Visible() && b.label.Text() == bannerLeft
		}},
	)...)
}

// bareBackend hides every optional capability of the fake.
type bareBackend struct{ model.Backend }

func TestChatInfoMissingCapabilities(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5ContactID),
		uiStep{"contact", func(u *ui) bool {
			p := panelOf(u)
			if p.contact != nil || p.actions.root.Visible() || p.mute.root.Visible() {
				failf("rows shown without capabilities")
			}
			expectLabels("bare contact", p.nav.stack, "Dr. Ananya Rao", "+919800050100", "No about info")
			if hasLabel(p.nav.stack, "Couldn't load info") {
				failf("error page counted as visible")
			}
			return true
		}},
		stepInfo(fake.M5GroupID),
		uiStep{"group", func(u *ui) bool {
			p := panelOf(u)
			if p.group != nil || p.members.root.Visible() || p.actions.root.Visible() {
				failf("group rows shown without capabilities")
			}
			if b := bannerOf(u); b.root.Visible() {
				failf("banner without capabilities")
			}
			return true
		}},
	)...)
}

// gateBackend holds GroupDetails until the gate opens (ignoring the
// context, like a slow network), and fails the first call when failOnce.
type gateBackend struct {
	*fake.Backend
	gate     chan struct{}
	mu       sync.Mutex
	failOnce bool
}

func (b *gateBackend) GroupDetails(ctx context.Context, id string) (model.GroupInfo, error) {
	b.mu.Lock()
	fail := b.failOnce
	b.failOnce = false
	b.mu.Unlock()
	if fail {
		return model.GroupInfo{}, errors.New("network down")
	}
	if b.gate != nil {
		<-b.gate
	}
	return b.Backend.GroupDetails(ctx, id)
}

func TestChatInfoLateResultIgnored(t *testing.T) {
	setupChatInfo(t)
	gb := &gateBackend{Backend: newM5(t), gate: make(chan struct{})}
	var first *chatInfoPanel
	runUISteps(t, gb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M5GroupID),
		uiStep{"open slow", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			first = openChatInfo(u.c.Host(), chat)
			if first.status.VisibleChildName() != "loading" || !first.spinner.Spinning() {
				failf("no spinner while loading")
			}
			return true
		}},
		stepInfo(fake.M5ContactID),
		uiStep{"release", func(u *ui) bool {
			if !first.closed || first.ctx.Err() == nil || first.spinner.Spinning() {
				failf("first panel not closed and cancelled")
			}
			close(gb.gate)
			return true
		}},
		uiStep{"settle", func(u *ui) bool { time.Sleep(50 * time.Millisecond); return true }},
		uiStep{"ignored", func(u *ui) bool {
			p := panelOf(u)
			if p == first || p.kind != infoContact || first.group != nil || first.loaded {
				failf("late group result landed")
			}
			return true
		}},
	)...)
}

func TestChatInfoLoadErrorRetry(t *testing.T) {
	setupChatInfo(t)
	gb := &gateBackend{Backend: newM5(t)}
	runUISteps(t, gb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M5GroupID),
		uiStep{"settle", func(u *ui) bool { time.Sleep(100 * time.Millisecond); return true }},
		uiStep{"open", func(u *ui) bool {
			gb.mu.Lock()
			gb.failOnce = true
			gb.mu.Unlock()
			chat, _ := u.c.Host().OpenChat()
			openChatInfo(u.c.Host(), chat)
			return true
		}},
		uiStep{"error", func(u *ui) bool {
			p := panelOf(u)
			return p.status.VisibleChildName() == "error" && hasLabel(p.status, "Couldn't load info")
		}},
		uiStep{"retry", func(u *ui) bool { panelOf(u).retry.Emit("clicked"); return true }},
		stepInfoLoaded,
		uiStep{"shown", func(u *ui) bool { return panelOf(u).status.VisibleChildName() == "info" }},
	)...)
}

func TestChatInfoGroupEvents(t *testing.T) {
	setupChatInfo(t)
	fb := newM5(t)
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"timer change reloads", func(u *ui) bool {
			go fb.SetDisappearingTimer(context.Background(), fake.M5GroupID, 0)
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool {
			p := panelOf(u)
			return p.group != nil && p.group.DisappearingTimer == 0 && p.mute.timerValue.Text() == "Off"
		}},
		uiStep{"picture", func(u *ui) bool {
			onInfoEvent(u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: fake.M5GroupID})
			onInfoEvent(u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: "919800050001@s.whatsapp.net"})
			return true
		}},
	)...)
}

// failBackend fails block, leave and timer changes; its group has an
// owner who is not a member and is locked with us not an admin.
type failBackend struct{ *fake.Backend }

func (failBackend) SetBlocked(context.Context, string, bool) error { return errors.New("offline") }
func (failBackend) LeaveGroup(context.Context, string) error       { return errors.New("offline") }
func (failBackend) SetDisappearingTimer(context.Context, string, time.Duration) error {
	return fmt.Errorf("locked: %w", model.ErrNotAllowed)
}
func (b failBackend) GroupDetails(ctx context.Context, id string) (model.GroupInfo, error) {
	g, err := b.Backend.GroupDetails(ctx, id)
	g.OwnerJID = "15550001@s.whatsapp.net"
	g.SelfIsAdmin = false
	return g, err
}

func TestChatInfoActionFailures(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, failBackend{newM5(t)}, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"locked timer, owner number", func(u *ui) bool {
			p := panelOf(u)
			if p.mute.timerRow.Sensitive() || p.mute.timerRow.TooltipText() != adminsOnly {
				failf("locked timer row sensitive")
			}
			found := false
			for _, l := range labels(p.nav.stack) {
				found = found || strings.HasPrefix(l, "Group created by +15550001, on ")
			}
			if !found {
				failf("owner fallback: %q", labels(p.nav.stack))
			}
			// The timer page still reports the backend's refusal.
			p.mute.openTimerPage()
			p.mute.setTimer(24 * time.Hour)
			return true
		}},
		uiStep{"timer refused", func(u *ui) bool {
			m := panelOf(u).mute
			return !m.timerBusy && toast(u) == adminsOnly && m.radios[7*24*time.Hour].Active()
		}},
		uiStep{"exit fails", func(u *ui) bool {
			panelOf(u).nav.Pop()
			panelOf(u).actions.exit.Emit("clicked")
			confirmOf(u).confirm.Emit("clicked")
			return true
		}},
		uiStep{"exit toast", func(u *ui) bool { return toast(u) == failExit && panelOf(u).selfIsMember() }},
		stepInfo(fake.M5ContactID),
		uiStep{"block fails", func(u *ui) bool {
			panelOf(u).actions.block.Emit("clicked")
			confirmOf(u).confirm.Emit("clicked")
			return true
		}},
		uiStep{"block toast", func(u *ui) bool {
			return toast(u) == "Couldn't block Dr. Ananya Rao. Try again." && !infoStateOf(u.c.Host()).blocked[fake.M5ContactID]
		}},
		uiStep{"unblock fails", func(u *ui) bool {
			setChatBlocked(u.c.Host(), fake.M5ContactID, "X", false)
			return true
		}},
		uiStep{"unblock toast", func(u *ui) bool { return toast(u) == "Couldn't unblock X. Try again." }},
	)...)
}

func TestMembersPageStandalone(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		uiStep{"page", func(u *ui) bool {
			ms := []model.Member{{JID: "1@s.whatsapp.net", Name: "One"}, {JID: "2@lid"}}
			w := newMembersPage(u.c.Host(), ms, "1@s.whatsapp.net", true)
			if w == nil || newMembersPage(nil, nil, "", false) == nil {
				failf("no page")
			}
			p := buildMembersPage(u.c.Host(), nil, ms, "", false)
			p.pictureChanged("1@s.whatsapp.net")
			if len(p.shown) != 2 {
				failf("shown %d", len(p.shown))
			}
			// Opening self does nothing; a member opens a direct chat.
			openMember(u.c.Host(), model.Member{JID: u.c.Host().SelfJID()})
			openMember(u.c.Host(), model.Member{})
			openMember(u.c.Host(), model.Member{JID: "15550002@s.whatsapp.net"})
			return true
		}},
		uiStep{"member chat", func(u *ui) bool { return u.chatView.ChatID() == "15550002@s.whatsapp.net" }},
	)...)
}
