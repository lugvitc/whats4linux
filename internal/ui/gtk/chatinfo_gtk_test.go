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

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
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

// patient lets s wait up to n×10 s (the machine may be loaded): n-1
// lenient copies give up after 9 s each without failing, the last one is
// s itself.
func patient(s uiStep, n int) []uiStep {
	var out []uiStep
	for i := 1; i < n; i++ {
		var start time.Time
		out = append(out, uiStep{s.name + " (waiting)", func(u *ui) bool {
			if start.IsZero() {
				start = time.Now()
			}
			return s.f(u) || time.Since(start) > 9*time.Second
		}})
	}
	return append(out, s)
}

// stepOpenSlow is stepOpen with a patient wait for the history.
func stepOpenSlow(chatID string) []uiStep {
	open := stepOpen(chatID)
	return steps(open[0], patient(open[1], 4))
}

// panelOf is the open info panel of u (nil = none).
func panelOf(u *ui) *chatInfoPanel { return hubOf(u.c.Host()).panel }

// stepSelf waits until our JID is known (members show "You").
var stepSelf = uiStep{"self known", func(u *ui) bool { return u.c.Host().SelfJID() != "" }}

// stepInfo opens chatID and its info panel and waits for the first load.
func stepInfo(chatID string) []uiStep {
	return steps(stepOpenSlow(chatID),
		uiStep{"open info " + chatID, func(u *ui) bool {
			chat, ok := u.c.Host().OpenChat()
			if !ok {
				return false
			}
			toggleChatInfo(u.c.Host(), chat)
			return true
		}},
		patient(stepInfoLoaded, 3))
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
		patient(stepLoaded, 3),
		stepInfo(fake.M5ContactID),
		uiStep{"rows", func(u *ui) bool {
			p := panelOf(u)
			if u.panel.title.Text() != "Contact info" {
				failf("title %q", u.panel.title.Text())
			}
			if !slices.Equal(p.ids, []string{"profile", "about", "media", "mute", "actions"}) {
				failf("sections %v", p.ids)
			}
			expectLabels("contact", p.nav.stack, "Dr. Ananya Rao", "+91 98000 50100", "Message", "Voice", "Video", "About",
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
			if u.c.Host().SidePanelID() != "" {
				failf("panel did not start closing")
			}
			return true
		}},
		uiStep{"panel closed", func(u *ui) bool { return panelOf(u) == nil && !u.panel.root.Visible() }},
	)...)
}

func TestChatInfoGroup(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3), stepSelf,
		stepInfo(fake.M5GroupID),
		uiStep{"group", func(u *ui) bool {
			p := panelOf(u)
			if u.panel.title.Text() != "Group info" {
				failf("title %q", u.panel.title.Text())
			}
			expectLabels("group", p.nav.stack, "Group · 14 members", "14 members", "Group admin",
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
			if len(m.rows) != 6 || !m.more.Visible() || m.more.Label() != "View all (8 more)" {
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
			// View all opens a modal. Escape returns to the group.
			m.more.Emit("clicked")
			if p.memberModal == nil || m.page == nil || len(m.page.shown) != 14 {
				failf("view all: depth %d", p.nav.depth())
			}
			if !p.memberModal.scrimKey(gdk.KEY_Escape, 0) || p.memberModal != nil || m.page != nil {
				failf("escape did not pop")
			}
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("escape on a sub-page closed the panel")
			}
			// A preview opens contact info inside the group.
			m.list.RowAtIndex(1).Activate()
			return true
		}},
		uiStep{"member profile opened", func(u *ui) bool {
			p := panelOf(u)
			return p != nil && p.kind == infoGroup && p.nav.depth() == 1 && p.nav.title[0] == "Contact info"
		}},
	)...)
}

func TestChatInfoToggle(t *testing.T) {
	setupChatInfo(t)
	var infoButton *gtk.Button
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5ContactID),
		uiStep{"header menu info", func(u *ui) bool {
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
			if u.chatView.headerMenu == nil {
				failf("chat menu did not open")
			}
			gtk.BaseWidget(u.chatView.headerMenu.Child()).FirstChild().(*gtk.Button).Emit("clicked")
			return u.c.Host().SidePanelID() == chatInfoPanelID
		}},
		stepInfoLoaded,
		uiStep{"menu info closes", func(u *ui) bool {
			infoButton.Emit("clicked")
			gtk.BaseWidget(u.chatView.headerMenu.Child()).FirstChild().(*gtk.Button).Emit("clicked")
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
		stepOpenSlow(fake.M5GroupID),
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
			toggleChatInfo(u.c.Host(), model.Chat{ID: fake.M5ChannelIDs[0], Kind: model.ChatNewsletter})
			if p := panelOf(u); p == nil || p.kind != infoChannel {
				failf("channel panel not open")
			}
			return true
		}},
	)...)
}

func TestMembersPageSearch(t *testing.T) {
	setupChatInfo(t)
	var page *membersPage
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3), stepSelf,
		stepInfo(fake.M5GroupID),
		uiStep{"search button", func(u *ui) bool {
			p := panelOf(u)
			p.members.search.Emit("clicked")
			page = p.members.page
			if page == nil || p.memberModal == nil || !hasLabel(p.memberModal.card, "Search members") {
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
			return true
		}},
		uiStep{"number match", func(u *ui) bool {
			if len(page.shown) != 1 || page.shown[0].Name != "Rajesh Kumar" {
				return false
			}
			page.entry.SetText("zzz")
			return true
		}},
		uiStep{"no match", func(u *ui) bool {
			if len(page.shown) != 0 || !page.empty.Visible() {
				return false
			}
			page.entry.SetText("")
			return true
		}},
		uiStep{"reset", func(u *ui) bool {
			return len(page.shown) == 14 && !page.empty.Visible()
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
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),
		uiStep{"view all", func(u *ui) bool {
			p := panelOf(u)
			if p.members.more.Label() != "View all (1018 more)" || !hasLabel(p.nav.stack, "1024 members") {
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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
				!p.mute.timerRow.Visible() && !b.root.Visible() // a left group is the send lock's notice
		}},
		uiStep{"toast", func(u *ui) bool {
			if toast(u) != doneExit {
				failf("toast %q", toast(u))
			}
			// The report notice of a left group offers no alternative.
			panelOf(u).actions.report.Emit("clicked")
			if d := confirmOf(u); d == nil || d.confirm != nil || d.cancel.Label() != "OK" {
				failf("report notice of a left group")
			}
			confirmOf(u).cancel.Emit("clicked")
			return true
		}},
	)...)
}

// reportCountBackend counts ReportChat calls (there must be none).
type reportCountBackend struct {
	*fake.Backend
	mu      sync.Mutex
	reports int
}

func (b *reportCountBackend) ReportChat(context.Context, string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reports++
	return model.ErrUnsupported
}

func TestChatInfoReportUnsupported(t *testing.T) {
	setupChatInfo(t)
	rb := &reportCountBackend{Backend: newM5(t)}
	notice := func(u *ui, alt string) *confirmDialog {
		d := confirmOf(u)
		switch {
		case d == nil || u.fullPages.top() != confirmPageID:
			failf("no notice")
		case !hasLabel(d.root, "Reporting isn't available") || d.check != nil || d.cancel.Label() != "OK":
			failf("notice %q", labels(d.root))
		case hasLabel(d.root, "The last 5 messages will be sent to WhatsApp."):
			failf("notice promises a report")
		case alt == "" && d.confirm != nil, alt != "" && (d.confirm == nil || d.confirm.Label() != alt):
			failf("alternative button, want %q", alt)
		default:
			return d
		}
		return nil
	}
	runUISteps(t, rb, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5ContactID),
		uiStep{"OK closes", func(u *ui) bool {
			panelOf(u).actions.report.Emit("clicked")
			d := notice(u, "Block contact")
			if d == nil {
				return true
			}
			if !pressShortcut(d.card, "Return") { // Enter is the safe OK
				failf("enter")
			}
			if confirmOf(u) != nil || infoStateOf(u.c.Host()).blocked[fake.M5ContactID] {
				failf("OK blocked the contact")
			}
			panelOf(u).actions.report.Emit("clicked")
			if d := notice(u, "Block contact"); d != nil {
				d.confirm.Emit("clicked")
			}
			return true
		}},
		uiStep{"blocked instead", func(u *ui) bool {
			return infoStateOf(u.c.Host()).blocked[fake.M5ContactID] && bannerOf(u).root.Visible() &&
				toast(u) == "Blocked Dr. Ananya Rao"
		}},
		uiStep{"blocked contact: no alternative", func(u *ui) bool {
			panelOf(u).actions.report.Emit("clicked")
			if d := notice(u, ""); d != nil {
				d.cancel.Emit("clicked")
			}
			return true
		}},
		stepInfo(fake.M5GroupID),
		uiStep{"group notice", func(u *ui) bool {
			panelOf(u).actions.report.Emit("clicked")
			if d := notice(u, "Exit group"); d != nil {
				d.confirm.Emit("clicked")
			}
			return true
		}},
		uiStep{"left instead", func(u *ui) bool { return !panelOf(u).selfIsMember() && toast(u) == doneExit }},
		uiStep{"nothing reported", func(u *ui) bool {
			rb.mu.Lock()
			defer rb.mu.Unlock()
			if rb.reports != 0 {
				failf("ReportChat called %d times", rb.reports)
			}
			return true
		}},
	)...)
}

func TestBlockedBannerFollowsEvents(t *testing.T) {
	setupChatInfo(t)
	fb := newM5(t)
	ctx := context.Background()
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5BlockedID),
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
		stepOpenSlow(fake.M5ContactID),
		uiStep{"contact has none", func(u *ui) bool { return !bannerOf(u).root.Visible() }},
		stepOpenSlow(fake.M5GroupID),
		uiStep{"leave on the phone", func(u *ui) bool {
			go fb.LeaveGroup(ctx, fake.M5GroupID)
			return true
		}},
		uiStep{"left: no bar (the send lock's notice)", func(u *ui) bool {
			return infoStateOf(u.c.Host()).left[fake.M5GroupID] || !bannerOf(u).root.Visible()
		}},
		stepSettle("left", 300*time.Millisecond),
		uiStep{"still no bar", func(u *ui) bool {
			if bannerOf(u).root.Visible() {
				failf("bar shown for a left group")
			}
			return true
		}},
	)...)
}

// bareBackend hides every optional capability of the fake.
type bareBackend struct{ model.Backend }

func TestChatInfoMissingCapabilities(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5ContactID),
		uiStep{"contact", func(u *ui) bool {
			p := panelOf(u)
			if p.contact != nil || p.actions.block.Visible() || !p.actions.report.Visible() || p.mute.root.Visible() {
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
			if p.group != nil || p.members.root.Visible() || p.actions.exit.Visible() || !p.actions.report.Visible() {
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
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5GroupID),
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
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5GroupID),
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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
		patient(stepLoaded, 3),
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

// aboutFlakyBackend loses the About text after the first ContactDetails
// (a refresh that could not fetch it).
type aboutFlakyBackend struct {
	*fake.Backend
	mu    sync.Mutex
	calls int
}

func (b *aboutFlakyBackend) ContactDetails(ctx context.Context, jid string) (model.ContactInfo, error) {
	ci, err := b.Backend.ContactDetails(ctx, jid)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	if b.calls > 1 {
		ci.About, ci.AboutAt = "", time.Time{}
	}
	return ci, err
}

func TestChatInfoKeepsAboutOnRefresh(t *testing.T) {
	setupChatInfo(t)
	ab := &aboutFlakyBackend{Backend: newM5(t)}
	const about = "Available Mon–Fri, 9 am–5 pm. For emergencies call the clinic."
	runUISteps(t, ab, Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5ContactID),
		uiStep{"refresh", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			onInfoEvent(u.c.Host(), model.Event{Type: model.EventChatUpdate, ChatID: chat.ID, Chat: &chat})
			return panelOf(u).loading
		}},
		uiStep{"refreshed", func(u *ui) bool { return !panelOf(u).loading }},
		uiStep{"about kept", func(u *ui) bool {
			ab.mu.Lock()
			calls := ab.calls
			ab.mu.Unlock()
			if calls < 2 || !hasLabel(panelOf(u).nav.stack, about) || hasLabel(panelOf(u).nav.stack, "No about info") {
				failf("about replaced after a failed refresh (%d calls)", calls)
			}
			return true
		}},
	)...)
}

func TestConfirmDialogAccessibility(t *testing.T) {
	setupChatInfo(t)
	var result []bool
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5ContactID),
		uiStep{"open", func(u *ui) bool {
			showConfirm(u.c.Host(), blockConfirm("Al", false), func(ok, _ bool) { result = append(result, ok) })
			return true
		}},
		uiStep{"trapped", func(u *ui) bool {
			d := confirmOf(u)
			if d == nil || d.layer == nil {
				return false
			}
			if d.card.AccessibleRole() != gtk.AccessibleRoleAlertDialog {
				failf("role %v", d.card.AccessibleRole())
			}
			if u.pages.CanFocus() || !d.layer.HasCSSClass("info-dialog-layer") {
				failf("focus not trapped")
			}
			if !d.confirm.IsFocus() || !d.layer.CanFocus() {
				failf("confirm not focused")
			}
			d.cancel.Emit("clicked")
			if !u.pages.CanFocus() || d.layer.HasCSSClass("info-dialog-layer") || len(result) != 1 || result[0] {
				failf("not released: %v", result)
			}
			// A notice without an alternative: OK only, focused.
			showConfirm(u.c.Host(), reportNotice(infoContact, "Al", false), func(ok, _ bool) { result = append(result, ok) })
			return true
		}},
		uiStep{"notice", func(u *ui) bool {
			d := confirmOf(u)
			if d == nil || d.confirm != nil || d.cancel.Label() != "OK" || !d.cancel.HasCSSClass("info-dialog-default") {
				failf("notice buttons")
				return true
			}
			// Logout closes it as cancelled and the hub forgets it.
			u.fullPages.closeAll()
			onInfoLoggedOut(u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if hubOf(u.c.Host()).confirm != nil || hubOf(u.c.Host()).panel != nil || len(result) != 2 || result[1] {
				failf("logout: %v", result)
			}
			onInfoLoggedOut(&Host{}, model.Event{}) // no hub: nothing happens
			return true
		}},
	)...)
}

func TestBubbleContactProfile(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(patient(stepLoaded, 3), stepOpenSlow(fake.M5GroupID),
		uiStep{"open group sender profile", func(u *ui) bool {
			w := newTimelineRow(u.c)
			w.msg = &model.Message{SenderID: fake.M5ContactID, SenderName: "Ananya"}
			w.openProfile(w.msg.SenderID)
			return true
		}}, stepInfoLoaded,
		uiStep{"group stays open", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			if p := panelOf(u); p.kind != infoContact || p.chat.ID != fake.M5ContactID || chat.ID != fake.M5GroupID {
				failf("profile %s, chat %s", p.chat.ID, chat.ID)
			}
			return true
		}})...)
}
