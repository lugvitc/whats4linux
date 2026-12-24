// GTK display tests for the C3 review fixes (see sidebar_gtk_test.go for
// why they skip -race).

//go:build !race

package gtkui

import (
	"math"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// boundProbe is a BubblePart that tracks whether it is bound now.
type boundProbe struct {
	root  *gtk.Label
	bound bool
}

func (p *boundProbe) Root() gtk.Widgetter     { return p.root }
func (p *boundProbe) Bind(BubbleBinding) bool { p.bound = true; return true }
func (p *boundProbe) Unbind()                 { p.bound = false }

func TestRowsReleasedOnChatSwitch(t *testing.T) {
	isolateExtensions(t)
	var parts []*boundProbe
	registerBubblePart(BubblePartSpec{ID: "probe", Slot: SlotOverhang, New: func(*Host) BubblePart {
		p := &boundProbe{root: gtk.NewLabel("p")}
		parts = append(parts, p)
		return p
	}})
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
	registerSystemRow(model.KindUnsupported, func(*Host, model.Message) gtk.Widgetter { return gtk.NewLabel("notice") })
	prev := popupPopover
	popupPopover = func(*gtk.Popover) {}
	defer func() { popupPopover = prev }()

	b := newExtBackend()
	notice := b.msgs["bob@s.whatsapp.net"][1]
	notice.Kind = model.KindUnsupported
	b.msgs["bob@s.whatsapp.net"][1] = notice
	countBound := func() int {
		n := 0
		for _, p := range parts {
			if p.bound {
				n++
			}
		}
		return n
	}
	var menuRow *timelineRow
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"parts bound", func(u *ui) bool { return countBound() > 0 }},
		uiStep{"switch", func(u *ui) bool {
			for _, w := range u.chatView.bound {
				if w.msg != nil {
					menuRow = w
					break
				}
			}
			if menuRow == nil || !menuRow.menu.open(nil) || !menuRow.menu.shown {
				failf("menu did not open")
				return true
			}
			u.sidebar.Select("bob@s.whatsapp.net")
			if n := countBound(); n != 0 {
				failf("%d parts still bound after the chat switch", n)
			}
			if menuRow.menu.shown {
				failf("message menu still open after the chat switch")
			}
			return true
		}},
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"system pill", func(u *ui) bool {
			for _, w := range u.chatView.bound {
				if w.systemShown != nil {
					return true
				}
			}
			return false
		}},
		uiStep{"logout", func(u *ui) bool {
			u.loggedOut()
			if n := countBound(); n != 0 {
				failf("%d parts bound after logout", n)
			}
			for _, w := range u.chatView.items {
				if w.systemShown != nil || (w.system != nil && w.system.FirstChild() != nil) {
					failf("system pill kept after logout")
				}
			}
			return true
		}},
	)...)
}

func TestRowReleaseAndSkipEqual(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	var probes []*probePart
	registerBubblePart(BubblePartSpec{ID: "p", Slot: SlotBelowText, New: func(*Host) BubblePart {
		p := &probePart{}
		probes = append(probes, p)
		return p
	}})
	dark := false
	c := testRowContext()
	c.Dark = func() bool { return dark }
	w := newTimelineRow(c)
	m := model.Message{ID: "1", Text: "hi"}
	w.bind(msgRow(m), false)
	w.bind(msgRow(m), false) // equal: no churn
	p := probes[0]
	if p.binds != 1 || p.unbinds != 0 {
		t.Fatalf("equal rebind: binds %d unbinds %d", p.binds, p.unbinds)
	}
	dark = true // theme change: rebinds
	w.bind(msgRow(m), false)
	if p.binds != 2 || p.unbinds != 1 {
		t.Fatalf("theme rebind: binds %d unbinds %d", p.binds, p.unbinds)
	}
	m.Reactions = &model.ReactionSet{} // aux change: rebinds
	w.bind(msgRow(m), false)
	if p.binds != 3 {
		t.Fatal("aux change not rebound")
	}
	w.release()
	if p.unbinds != 3 || p.root.Visible() || w.msg != nil {
		t.Fatalf("release: unbinds %d", p.unbinds)
	}
	w.bind(msgRow(m), false) // after release the same message binds again
	if p.binds != 4 {
		t.Fatal("bind after release skipped")
	}
}

func TestExtensionCallbacksContained(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	news := 0
	registerBubblePart(BubblePartSpec{ID: "new-panics", Slot: SlotQuote, New: func(*Host) BubblePart { news++; panic("new") }})
	registerBubblePart(BubblePartSpec{ID: "bind-panics", Slot: SlotBelowText, New: func(*Host) BubblePart {
		return &probePart{bind: func(BubbleBinding) bool { panic("bind") }}
	}})
	ran := 0
	registerMessageAction(MessageAction{ID: "vis-panics", Label: "A", Visible: func(MessageActionCtx) bool { panic("vis") },
		Activate: func(MessageActionCtx) { ran++ }})
	registerMessageAction(MessageAction{ID: "act-panics", Label: "B", DoubleClick: true, Activate: func(MessageActionCtx) { panic("act") }})
	registerHeaderAction(HeaderAction{ID: "hdr", Icon: iconChatInfo, Visible: func(*Host, model.Chat) bool { panic("hv") },
		Activate: func(*Host, model.Chat) { panic("ha") }})
	registerSidebarMenuItem(SidebarMenuItem{ID: "menu", Label: "M", Activate: func(*Host) { panic("menu") }})

	w := newTimelineRow(testRowContext())
	w.bind(msgRow(model.Message{ID: "1", Text: "a"}), false)
	w.bind(msgRow(model.Message{ID: "2", Text: "b"}), false)
	if news != 1 {
		t.Fatalf("New retried %d times", news)
	}
	if w.parts.box(SlotBelowText).Visible() {
		t.Fatal("part whose Bind panicked shown")
	}
	a, _ := w.actionCtx()
	if vis := visibleMessageActions(w.menu.actions, a); len(vis) != 1 || vis[0].ID != "act-panics" {
		t.Fatalf("visible %v", actionIDs(vis))
	}
	w.menu.run("act-panics") // contained
	w.menu.run("vis-panics") // hidden: not run
	if ran != 0 {
		t.Fatal("hidden action ran")
	}

	v := NewChatView(testRowContext())
	v.Open(chatA) // Visible panics → hidden
	for _, e := range v.header {
		if e.id == "hdr" {
			if gtk.BaseWidget(e.widget).Visible() {
				t.Fatal("header action with a panicking Visible shown")
			}
			e.widget.(*gtk.Button).Emit("clicked") // contained
		}
	}
	s, _ := newTestSidebar(t, newSidebarBackend())
	gtk.BaseWidget(s.Root).ActivateAction(sidebarExtGroup+"."+sidebarExtRun, glibString("menu"))
}

var registerTestCatalog sync.Once

// TestRenderTimeI18n: registered labels are msgids translated when shown.
func TestRenderTimeI18n(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerTestCatalog.Do(func() {
		i18n.Register("x-c3test", "C3 test", map[string]string{
			"Reply": "Antworten", "Poll": "Umfrage", "Chats": "Plaudern", "Status": "Zustand",
			"Search status": "Zustand suchen", "Settings": "Einstellungen", "Log out": "Abmelden",
			"Info": "Infos", "Group info": "Gruppeninfo", searchPlaceholder: "Suchen",
		})
	})
	if err := i18n.SetLanguage("x-c3test"); err != nil {
		t.Fatal(err)
	}
	defer i18n.SetLanguage("en")

	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
	registerAttachMenuItem(AttachMenuItem{ID: "poll", Label: "Poll", Activate: func(*Host, string) {}})
	registerSidebarTab(SidebarTabSpec{ID: "status", Label: "Status", SearchPlaceholder: "Search status", New: func(*Host) SidebarTab {
		return &probeTab{root: gtk.NewLabel("s")}
	}})
	registerSidebarMenuItem(SidebarMenuItem{ID: "settings", Label: "Settings", Activate: func(*Host) {}})
	registerHeaderAction(HeaderAction{ID: "info", Icon: iconChatInfo, Tooltip: "Info", Activate: func(*Host, model.Chat) {}})
	prev := popupPopover
	popupPopover = func(*gtk.Popover) {}
	defer func() { popupPopover = prev }()

	w := newTimelineRow(testRowContext())
	w.bind(msgRow(model.Message{ID: "1", Text: "x"}), false)
	w.menu.open(nil)
	if got := popoverLabels(w.menu.popover); len(got) != 1 || got[0] != "Antworten" {
		t.Fatalf("action label %v", got)
	}
	v := NewChatView(testRowContext())
	box := v.input.attach.Popover().Child().(*gtk.Box)
	if l := gtk.BaseWidget(gtk.BaseWidget(box.FirstChild().(*gtk.Button).Child()).LastChild()).Cast().(*gtk.Label); l.Text() != "Umfrage" {
		t.Fatalf("attach label %q", l.Text())
	}
	for _, e := range v.header {
		if e.id == "info" && gtk.BaseWidget(e.widget).TooltipText() != "Infos" {
			t.Fatalf("tooltip %q", gtk.BaseWidget(e.widget).TooltipText())
		}
	}
	s, _ := newTestSidebar(t, newSidebarBackend())
	if s.tabs[0].button.TooltipText() != "Plaudern" || s.tabs[1].button.TooltipText() != "Zustand" {
		t.Fatalf("tabs %q %q", s.tabs[0].button.TooltipText(), s.tabs[1].button.TooltipText())
	}
	s.ShowTab("status")
	if s.search.PlaceholderText() != "Zustand suchen" {
		t.Fatalf("placeholder %q", s.search.PlaceholderText())
	}
	s.ShowTab(tabChats)
	if s.search.PlaceholderText() != "Suchen" {
		t.Fatalf("chats placeholder %q", s.search.PlaceholderText())
	}
	m := headerMenuModelFor(headerMenuItems(extensions.menuItems))
	if m.ItemAttributeValue(0, "label", nil).String() != "Einstellungen" || m.ItemAttributeValue(1, "label", nil).String() != "Abmelden" {
		t.Fatal("menu labels not translated")
	}
	p := newSidePanelHost()
	p.open(SidePanel{ID: "info", Title: "Group info", Body: gtk.NewLabel("b")})
	if p.title.Text() != "Gruppeninfo" {
		t.Fatalf("panel title %q", p.title.Text())
	}
	p.open(SidePanel{ID: "c", Title: "Alice", Body: gtk.NewLabel("b")}) // a name passes through
	if p.title.Text() != "Alice" {
		t.Fatal("untranslated title changed")
	}
}

func TestCSSLayerOrder(t *testing.T) {
	testUI(t)
	m := newCSSManager(gdk.DisplayGetDefault(), "/tmp", "")
	defer m.stop()
	l := gtk.NewLabel("x")
	l.AddCSSClass("c3-layer-probe")
	win := gtk.NewWindow()
	win.SetChild(l)
	defer win.Destroy()
	win.Present()
	red := func() float64 {
		for i := 0; i < 20; i++ {
			glib.MainContextDefault().Iteration(false)
		}
		return float64(l.Color().Red())
	}
	if math.Abs(red()-1) < 0.01 {
		t.Fatal("probe red before any layer")
	}
	set := func(name, color string) {
		t.Helper()
		if err := m.setLayer(name, ".c3-layer-probe { color: "+color+"; }"); err != nil {
			t.Fatal(err)
		}
	}
	set("a", "#ff0000")
	if math.Abs(red()-1) > 0.01 {
		t.Fatalf("layer a not applied: red=%v", red())
	}
	set("b", "#0000ff") // b is later: wins
	if math.Abs(red()) > 0.01 {
		t.Fatalf("b does not win: red=%v", red())
	}
	set("a", "#ff0000") // replacing a keeps a below b
	if math.Abs(red()) > 0.01 {
		t.Fatalf("replaced layer jumped above a later one: red=%v", red())
	}
	if len(m.layerOrder) != 2 || m.layerOrder[0] != "a" {
		t.Fatalf("order %v", m.layerOrder)
	}
	if err := m.setLayer("b", ""); err != nil {
		t.Fatal(err)
	}
	if math.Abs(red()-1) > 0.01 || len(m.layerOrder) != 1 {
		t.Fatalf("after removing b: red=%v order %v", red(), m.layerOrder)
	}
	m.setLayer("a", "")
}

func TestSelectOrAddShowsChatsTab(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerSidebarTab(SidebarTabSpec{ID: "status", Label: "Status", New: func(*Host) SidebarTab { return &probeTab{root: gtk.NewLabel("s")} }})
	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats([]model.Chat{{ID: "a@s.whatsapp.net", Name: "A"}})
	s.ShowTab("status")
	s.SelectOrAdd(model.Chat{ID: "a@s.whatsapp.net"})
	if s.CurrentTab() != tabChats {
		t.Fatal("known chat: tab not switched")
	}
	s.ShowTab("status")
	s.SelectOrAdd(model.Chat{ID: "new@s.whatsapp.net", Name: "New"})
	if s.CurrentTab() != tabChats {
		t.Fatal("transient chat: tab not switched")
	}
}

func glibString(s string) *glib.Variant { return glib.NewVariantString(s) }
