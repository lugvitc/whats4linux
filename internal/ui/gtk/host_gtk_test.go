// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// extBackend is a small in-test model.Backend for the extension tests
// (the C2 fakes are developed in parallel): a fixed chat list, paged
// history per chat, contact names, and an event channel the test feeds.
type extBackend struct {
	mu       sync.Mutex
	chats    []model.Chat
	msgs     map[string][]model.Message // sorted by cursor
	names    map[string]string
	events   chan model.Event
	fetches  int
	settings *model.Settings
}

var extT0 = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func newExtBackend() *extBackend {
	b := &extBackend{
		msgs:   map[string][]model.Message{},
		names:  map[string]string{"stranger@s.whatsapp.net": "Stranger Danger"},
		events: make(chan model.Event, 64),
	}
	b.chats = []model.Chat{
		{ID: "alice@s.whatsapp.net", Name: "Alice", LastAt: extT0, LastMessage: "hi"},
		{ID: "bob@s.whatsapp.net", Name: "Bob", LastAt: extT0.Add(-time.Hour), LastMessage: "yo"},
		{ID: "grp@g.us", Name: "Group", Kind: model.ChatGroup, LastAt: extT0.Add(-2 * time.Hour)},
	}
	b.msgs["alice@s.whatsapp.net"] = mkMsgs("alice@s.whatsapp.net", 5*chatPageSize, extT0, "al")
	b.msgs["bob@s.whatsapp.net"] = mkMsgs("bob@s.whatsapp.net", 3, extT0.Add(-time.Hour), "bo")
	return b
}

func (b *extBackend) Login(context.Context) error {
	b.events <- model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn}
	return nil
}
func (b *extBackend) Logout(context.Context) error { return nil }
func (b *extBackend) Self(context.Context) (model.Profile, error) {
	return model.Profile{JID: "me@s.whatsapp.net", Name: "Me"}, nil
}
func (b *extBackend) ListChats(context.Context) ([]model.Chat, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.chats), nil
}
func (b *extBackend) MarkRead(context.Context, string, []string) error { return nil }
func (b *extBackend) FetchMessages(_ context.Context, chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
	b.mu.Lock()
	b.fetches++
	all := b.msgs[chatID]
	b.mu.Unlock()
	end := len(all)
	if before != nil {
		end = sort.Search(len(all), func(i int) bool { return !model.CursorOf(all[i]).Before(*before) })
	}
	return slices.Clone(all[max(end-limit, 0):end]), nil
}
func (b *extBackend) SendText(_ context.Context, chatID, text string) (model.Message, error) {
	return model.Message{ID: fmt.Sprintf("s%d", time.Now().UnixNano()), ChatID: chatID, FromMe: true, Text: text, At: time.Now(), Status: model.StatusPending}, nil
}
func (b *extBackend) AvatarPath(context.Context, string) (string, error) { return "", nil }
func (b *extBackend) Events() <-chan model.Event                         { return b.events }
func (b *extBackend) Close() error                                       { return nil }
func (b *extBackend) ContactName(_ context.Context, jid string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.names[jid], nil
}

// settingsBackend adds a model.SettingsService.
type settingsBackend struct {
	*extBackend
}

func (b settingsBackend) LoadSettings(context.Context) (model.Settings, error) {
	return *b.settings, nil
}
func (b settingsBackend) SaveSettings(context.Context, model.Settings) error { return nil }
func (b settingsBackend) CustomCSS(context.Context) (string, error)          { return "", nil }
func (b settingsBackend) SetCustomCSS(context.Context, string) error         { return nil }

// uiStep is one step of a scripted UI test: f is polled (every 20 ms,
// up to 10 s) until it returns true.
type uiStep struct {
	name string
	f    func(u *ui) bool
}

// runUISteps runs the real UI on b and the steps in order. A step that
// calls failf stops the run; the failure is reported on return.
func runUISteps(t *testing.T, b model.Backend, opts Options, steps ...uiStep) {
	t.Helper()
	testUI(t)
	if opts.Width == 0 {
		opts.Width, opts.Height = 1100, 750
	}
	if opts.Theme == "" {
		opts.Theme = "light"
	}
	app := gtk.NewApplication(fmt.Sprintf("%s.ext%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
	exit := 0
	var failure string
	app.ConnectActivate(func() {
		w, h, forced := testWindowSize()
		if forced {
			opts.Width, opts.Height = w, h
		}
		u, err := newUI(app, b, opts, &exit)
		if err != nil {
			failure = err.Error()
			app.Quit()
			return
		}
		app.ConnectShutdown(u.shutdown)
		if forced {
			u.window.SetResizable(false)
			u.pages.SetSizeRequest(w, h)
		}
		i := 0
		deadline := time.Now().Add(10 * time.Second)
		coreglib.TimeoutAdd(20, func() bool {
			if testFailure != "" {
				failure, testFailure = testFailure, ""
				app.Quit()
				return false
			}
			if i == len(steps) {
				app.Quit()
				return false
			}
			if time.Now().After(deadline) {
				failure = "timed out in step " + steps[i].name
				app.Quit()
				return false
			}
			if steps[i].f(u) {
				i++
				deadline = time.Now().Add(10 * time.Second)
			}
			if testFailure != "" {
				failure, testFailure = testFailure, ""
				app.Quit()
				return false
			}
			return true
		})
	})
	if status := app.Run(nil); status != 0 {
		t.Fatalf("app exit %d", status)
	}
	if failure != "" {
		t.Fatal(failure)
	}
}

// testWindowSize is W4L_TEST_WINDOW ("975x700"): runUISteps then pins
// its windows to that size whatever the compositor would grant (a
// fixed-size, non-resizable window is floated by tiling WMs, as for
// screenshots). Display tests must pass at any window size; this runs
// them at chosen ones.
func testWindowSize() (w, h int, ok bool) {
	if _, err := fmt.Sscanf(os.Getenv("W4L_TEST_WINDOW"), "%dx%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// testFailure is set by failf inside main-loop callbacks (t.Fatal must
// not run there).
var testFailure string

func failf(format string, args ...any) {
	if testFailure == "" {
		testFailure = fmt.Sprintf(format, args...)
	}
}

// stepLoaded waits for the chat list.
var stepLoaded = uiStep{"chats loaded", func(u *ui) bool { return u.chatsLoaded && len(u.sidebar.list.chats) > 0 }}

// stepOpen selects chatID and waits for its first page.
func stepOpen(chatID string) []uiStep {
	return []uiStep{
		{"select " + chatID, func(u *ui) bool { u.sidebar.Select(chatID); return true }},
		{"loaded " + chatID, func(u *ui) bool { return u.chatView.ChatID() == chatID && u.chatView.Loaded() }},
	}
}

func steps(parts ...any) []uiStep {
	var out []uiStep
	for _, p := range parts {
		switch v := p.(type) {
		case uiStep:
			out = append(out, v)
		case []uiStep:
			out = append(out, v...)
		}
	}
	return out
}

func TestExtensionCSSParses(t *testing.T) {
	testUI(t)
	data, err := cssFS.ReadFile("css/extensions.css")
	if err != nil {
		t.Fatal(err)
	}
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	// Parse the whole stylesheet so @define-color names resolve.
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	if !strings.Contains(css, string(data)) {
		t.Fatal("extensions.css not embedded")
	}
}

func TestHostFacadeGTK(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	var started []string
	registerStartup("probe", func(h *Host) {
		if h.Window() == nil || h.Backend() != model.Backend(b) || h.Context() == nil {
			failf("startup host incomplete")
		}
		started = append(started, "probe")
	})
	registerShortcut(Shortcut{ID: "probe", Trigger: "<Control><Alt>F12", Activate: func(*Host) bool { return true }})
	registerShortcut(Shortcut{ID: "broken", Trigger: "<Nope>", Activate: func(*Host) bool { return true }})
	var events []model.EventType
	registerEventHandler(model.EventReaction, "probe", func(h *Host, ev model.Event) { events = append(events, ev.Type) })
	registerEventHandler(model.EventStatus, "probe", func(h *Host, ev model.Event) { events = append(events, ev.Type) })

	var h *Host
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"facade", func(u *ui) bool {
			h = u.c.Host()
			if len(started) != 1 {
				failf("startup hooks ran %d times", len(started))
			}
			if chat, ok := h.OpenChat(); !ok || chat.ID != "alice@s.whatsapp.net" || chat.Name != "Alice" {
				failf("OpenChat %+v %v", chat, ok)
			}
			if h.SelfJID() != "me@s.whatsapp.net" {
				failf("SelfJID %q", h.SelfJID())
			}
			if n, ok := h.Name("alice@s.whatsapp.net"); !ok || n != "Alice" {
				failf("Name %q %v", n, ok)
			}
			if h.ChatArea() == nil || h.ComposerView() == nil || h.Window() == nil {
				failf("widgets missing")
			}
			id := u.chatView.ctl.msgs[len(u.chatView.ctl.msgs)-1].ID
			if m, ok := h.Message("alice@s.whatsapp.net", id); !ok || m.ID != id {
				failf("Message %v", ok)
			}
			h.ComposerInsert("hello ")
			h.ComposerInsert("world")
			if got := u.chatView.input.text(); got != "hello world" {
				failf("composer %q", got)
			}
			h.ComposerFocus()
			h.Toast("toast!")
			if u.toastLabel.Text() != "toast!" {
				failf("toast")
			}
			b.events <- model.Event{Type: model.EventReaction, ChatID: "alice@s.whatsapp.net"}
			return true
		}},
		uiStep{"events", func(u *ui) bool { return slices.Contains(events, model.EventReaction) }},
		uiStep{"status dispatched", func(u *ui) bool {
			if !slices.Contains(events, model.EventStatus) {
				failf("status event not dispatched")
			}
			return true
		}},
	)...)
}

func TestSidePanelLifecycle(t *testing.T) {
	isolateExtensions(t)
	closes := map[string]int{}
	panel := func(id string) SidePanel {
		return SidePanel{ID: id, Title: "Panel " + id, Body: gtk.NewLabel(id), OnClose: func() { closes[id]++ }}
	}
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			h.OpenSidePanel(panel("info"))
			if h.SidePanelID() != "info" || !u.panel.root.Visible() || u.panel.title.Text() != "Panel info" {
				failf("panel not shown")
			}
			if w, _ := u.panel.root.SizeRequest(); w != sidePanelWidth {
				failf("width %d", w)
			}
			// Replace: the first closes once.
			p := panel("votes")
			p.Width = 320
			h.OpenSidePanel(p)
			if closes["info"] != 1 || h.SidePanelID() != "votes" {
				failf("replace: %v %q", closes, h.SidePanelID())
			}
			if w, _ := u.panel.root.SizeRequest(); w != 320 {
				failf("custom width %d", w)
			}
			// Closing another ID does nothing.
			h.CloseSidePanel("info")
			if h.SidePanelID() != "votes" {
				failf("closed the wrong panel")
			}
			// Escape (window shortcut) closes it.
			if !u.escape() || h.SidePanelID() != "" {
				failf("escape: %v", closes)
			}
			if u.escape() {
				failf("escape with nothing open")
			}
			// Chat switch closes it; reopening the same chat keeps it.
			h.OpenSidePanel(panel("a"))
			if closes["votes"] != 1 {
				failf("replacement did not finish close: %v", closes)
			}
			u.sidebar.Select("alice@s.whatsapp.net")
			if h.SidePanelID() != "a" {
				failf("closed on re-selecting the open chat")
			}
			u.sidebar.Select("bob@s.whatsapp.net")
			if closes["a"] != 1 || h.SidePanelID() != "" {
				failf("chat switch: %v", closes)
			}
			// The close button.
			h.OpenSidePanel(panel("b"))
			h.CloseSidePanel("")
			if h.SidePanelID() != "" {
				failf("close any did not start")
			}
			// Logout.
			h.OpenSidePanel(panel("c"))
			if closes["b"] != 1 {
				failf("replacement did not finish close: %v", closes)
			}
			u.loggedOut()
			if closes["c"] != 1 || h.SidePanelID() != "" {
				failf("logout: %v", closes)
			}
			for id, n := range closes {
				if n != 1 {
					failf("OnClose of %s ran %d times", id, n)
				}
			}
			return true
		}},
	)...)
}

func TestFullPageAndContentPage(t *testing.T) {
	isolateExtensions(t)
	closes := map[string]int{}
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"pages", func(u *ui) bool {
			h := u.c.Host()
			if u.fullPages.layer.Visible() {
				failf("page layer visible without pages")
			}
			h.ShowPage(FullPage{ID: "settings", Body: gtk.NewLabel("s"), OnClose: func() { closes["settings"]++ }})
			h.ShowPage(FullPage{ID: "story", Body: gtk.NewLabel("t"), OnClose: func() { closes["story"]++ }})
			if !u.fullPages.layer.Visible() || u.fullPages.top() != "story" {
				failf("pages not stacked")
			}
			// Same ID again replaces it.
			h.ShowPage(FullPage{ID: "story", Body: gtk.NewLabel("t2"), OnClose: func() { closes["story"]++ }})
			if closes["story"] != 1 || len(u.fullPages.pages) != 2 {
				failf("re-show: %v %d", closes, len(u.fullPages.pages))
			}
			// Escape closes the top page first, then the next.
			u.escape()
			if closes["story"] != 2 || u.fullPages.top() != "settings" {
				failf("escape top: %v", closes)
			}
			h.ClosePage("nope")
			h.ClosePage("")
			if u.fullPages.top() != "settings" {
				failf("ClosePage(\"\") closed a page")
			}
			h.ClosePage("settings")
			if closes["settings"] != 1 || u.fullPages.top() != "" {
				failf("close settings: %v", closes)
			}
			return true
		}},
		// The layer hides once the last page has slid out.
		patient(uiStep{"layer hidden", func(u *ui) bool { return !u.fullPages.layer.Visible() }}, 3),
		uiStep{"content pages", func(u *ui) bool {
			h := u.c.Host()
			// Content page: replaces the welcome pane until a chat opens.
			h.ShowContent(ContentPage{ID: "community", Body: gtk.NewLabel("c"), OnClose: func() { closes["community"]++ }})
			if u.content.VisibleChildName() != contentExt {
				failf("content page not shown")
			}
			h.ShowContent(ContentPage{ID: "community2", Body: gtk.NewLabel("c2"), OnClose: func() { closes["community2"]++ }})
			if closes["community"] != 1 {
				failf("replaced content page not closed")
			}
			h.CloseContent("other")
			if u.content.VisibleChildName() != contentExt {
				failf("closed by a wrong ID")
			}
			h.CloseContent("community2")
			if closes["community2"] != 1 || u.content.VisibleChildName() != contentEmpty {
				failf("close content: %v %q", closes, u.content.VisibleChildName())
			}
			h.ShowContent(ContentPage{ID: "c3", Body: gtk.NewLabel("c3"), OnClose: func() { closes["c3"]++ }})
			u.sidebar.Select("bob@s.whatsapp.net")
			if closes["c3"] != 1 || u.content.VisibleChildName() != contentChat {
				failf("chat open: %v %q", closes, u.content.VisibleChildName())
			}
			// While a chat is open, closing a content page returns to it.
			h.ShowContent(ContentPage{ID: "c4", Body: gtk.NewLabel("c4"), OnClose: func() { closes["c4"]++ }})
			h.CloseContent("")
			if u.content.VisibleChildName() != contentChat {
				failf("did not return to the chat")
			}
			// Logout closes pages and content pages.
			h.ShowPage(FullPage{ID: "p", Body: gtk.NewLabel("p"), OnClose: func() { closes["p"]++ }})
			h.ShowContent(ContentPage{ID: "c5", Body: gtk.NewLabel("c5"), OnClose: func() { closes["c5"]++ }})
			u.loggedOut()
			if closes["p"] != 1 || closes["c5"] != 1 || u.fullPages.top() != "" {
				failf("logout: %v", closes)
			}
			return true
		}},
	)...)
}

func TestJumpToMessage(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	alice := b.msgs["alice@s.whatsapp.net"]
	var results []bool
	done := func(found bool) { results = append(results, found) }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("alice@s.whatsapp.net"),
		uiStep{"jump loaded", func(u *ui) bool {
			u.c.Host().JumpToMessage("alice@s.whatsapp.net", alice[len(alice)-10].ID, done)
			if !slices.Equal(results, []bool{true}) {
				failf("loaded jump %v", results)
			}
			if u.chatView.Highlighted() != "m_"+alice[len(alice)-10].ID {
				failf("highlight %q", u.chatView.Highlighted())
			}
			return true
		}},
		uiStep{"highlight shown", func(u *ui) bool {
			w := u.chatView.bound[u.chatView.Highlighted()]
			return w != nil && w.row.HasCSSClass("highlight")
		}},
		uiStep{"highlight ends", func(u *ui) bool { return u.chatView.Highlighted() == "" }},
		uiStep{"jump 3 pages back", func(u *ui) bool {
			results = nil
			u.c.Host().JumpToMessage("alice@s.whatsapp.net", alice[10].ID, done)
			return true
		}},
		uiStep{"found older", func(u *ui) bool { return len(results) == 1 }},
		uiStep{"check older", func(u *ui) bool {
			if !results[0] || u.chatView.Highlighted() != "m_"+alice[10].ID {
				failf("older jump %v %q", results, u.chatView.Highlighted())
			}
			results = nil
			u.c.Host().JumpToMessage("alice@s.whatsapp.net", "missing", done)
			return true
		}},
		uiStep{"not found", func(u *ui) bool { return len(results) == 1 }},
		uiStep{"other chat", func(u *ui) bool {
			if results[0] {
				failf("missing message found")
			}
			results = nil
			// Jumping into another chat opens it first.
			u.c.Host().JumpToMessage("bob@s.whatsapp.net", "bo0001", done)
			return true
		}},
		uiStep{"found in bob", func(u *ui) bool { return len(results) == 1 }},
		uiStep{"bob", func(u *ui) bool {
			if !results[0] || u.chatView.ChatID() != "bob@s.whatsapp.net" {
				failf("bob jump %v", results)
			}
			results = nil
			u.c.Host().JumpToMessage("", "x", done)
			if len(results) != 1 || results[0] {
				failf("empty chat ID %v", results)
			}
			// A chat outside the list opens (transient) and has no history.
			u.c.Host().JumpToMessage("unknown@s.whatsapp.net", "x", done)
			return true
		}},
		uiStep{"unknown chat", func(u *ui) bool { return len(results) == 2 }},
		uiStep{"unknown chat result", func(u *ui) bool {
			if results[1] || u.chatView.ChatID() != "unknown@s.whatsapp.net" {
				failf("unknown chat %v %q", results, u.chatView.ChatID())
			}
			return true
		}},
	)...)
}

func TestUpdateMessageRebinds(t *testing.T) {
	isolateExtensions(t)
	binds := 0
	registerBubblePart(BubblePartSpec{ID: "reactions", Slot: SlotOverhang, New: func(*Host) BubblePart {
		return &probePart{bind: func(b BubbleBinding) bool { binds++; return b.Msg.Reactions != nil }}
	}})
	b := newExtBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"update", func(u *ui) bool {
			h := u.c.Host()
			key := "m_bo0002"
			w := u.chatView.bound[key]
			if w == nil {
				failf("row not bound")
				return true
			}
			box := w.parts.box(SlotOverhang)
			if box.Visible() {
				failf("overhang shown without reactions")
			}
			n := binds
			rs := &model.ReactionSet{}
			if !h.UpdateMessage("bob@s.whatsapp.net", "bo0002", func(m model.Message) model.Message { m.Reactions = rs; return m }) {
				failf("UpdateMessage refused")
			}
			if binds == n || !box.Visible() {
				failf("row not rebound (binds %d→%d)", n, binds)
			}
			if m, _ := h.Message("bob@s.whatsapp.net", "bo0002"); m.Reactions != rs {
				failf("message not updated")
			}
			if h.UpdateMessage("bob@s.whatsapp.net", "nope", func(m model.Message) model.Message { return m }) {
				failf("update of a missing message")
			}
			h.RefreshOpenChat()
			return true
		}},
	)...)
}

func TestEventRoutingGTK(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	var seen []model.EventType
	for _, typ := range []model.EventType{model.EventMessageRemoved, model.EventGroupUpdate, model.EventReceipt} {
		registerEventHandler(typ, "seen", func(_ *Host, ev model.Event) { seen = append(seen, ev.Type) })
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("bob@s.whatsapp.net"),
		uiStep{"send events", func(u *ui) bool {
			// The backend stores what it announces (the removal reloads the
			// chat list).
			b.mu.Lock()
			b.chats[1].Name, b.chats[2].Name = "Bobby", "Renamed"
			b.mu.Unlock()
			b.events <- model.Event{Type: model.EventMessageRemoved, ChatID: "bob@s.whatsapp.net", MessageIDs: []string{"bo0001"}}
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us", Group: &model.GroupInfo{JID: "grp@g.us", Name: "Renamed"}}
			b.events <- model.Event{Type: model.EventGroupUpdate, ChatID: "bob@s.whatsapp.net", Chat: &model.Chat{Name: "Bobby", LastAt: extT0}}
			b.events <- model.Event{Type: model.EventReceipt, ChatID: "bob@s.whatsapp.net"}
			return true
		}},
		uiStep{"routed", func(u *ui) bool { return len(seen) == 4 }},
		uiStep{"check", func(u *ui) bool {
			if _, ok := u.chatView.ctl.message("bob@s.whatsapp.net", "bo0001"); ok {
				failf("removed message still loaded")
			}
			if c, _ := u.sidebar.list.chat("grp@g.us"); c.Name != "Renamed" {
				failf("group rename: %q", c.Name)
			}
			if c, _ := u.sidebar.list.chat("bob@s.whatsapp.net"); c.Name != "Bobby" {
				failf("chat update: %q", c.Name)
			}
			if u.chatView.name.Text() != "Bobby" {
				failf("header %q", u.chatView.name.Text())
			}
			// Group update without a usable name or for an unknown chat:
			// nothing happens.
			u.groupUpdated(model.Event{Type: model.EventGroupUpdate, ChatID: "x@g.us", Group: &model.GroupInfo{Name: "X"}})
			u.groupUpdated(model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us"})
			u.groupUpdated(model.Event{Type: model.EventGroupUpdate, ChatID: "grp@g.us", Group: &model.GroupInfo{Name: "Renamed"}})
			u.groupUpdated(model.Event{Type: model.EventGroupUpdate, Chat: &model.Chat{}})
			if _, ok := u.sidebar.list.chat("x@g.us"); ok {
				failf("unknown group added")
			}
			return true
		}},
	)...)
}

func TestSelectChatTransientGTK(t *testing.T) {
	isolateExtensions(t)
	b := newExtBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"select unknown", func(u *ui) bool {
			u.sidebar.ShowArchived(false)
			u.c.Host().SelectChat("stranger@s.whatsapp.net")
			if u.chatView.ChatID() != "stranger@s.whatsapp.net" {
				failf("chat not opened")
			}
			if !u.sidebar.list.isTransient("stranger@s.whatsapp.net") || u.sidebar.list.position("stranger@s.whatsapp.net") < 0 {
				failf("no transient row")
			}
			if u.chatView.name.Text() != "stranger" {
				failf("fallback name %q", u.chatView.name.Text())
			}
			return true
		}},
		uiStep{"name resolved", func(u *ui) bool { return u.chatView.name.Text() == "Stranger Danger" }},
		uiStep{"row renamed", func(u *ui) bool {
			if c, _ := u.sidebar.list.chat("stranger@s.whatsapp.net"); c.Name != "Stranger Danger" {
				failf("row name %q", c.Name)
			}
			// Known name from the caller: no lookup.
			u.c.Host().SelectChatWith(model.Chat{ID: "chan@newsletter", Name: "Tech News"})
			if u.chatView.name.Text() != "Tech News" || u.chatView.ctl.chat.Kind != model.ChatNewsletter {
				failf("channel %q %v", u.chatView.name.Text(), u.chatView.ctl.chat.Kind)
			}
			if u.sidebar.list.isTransient("stranger@s.whatsapp.net") {
				failf("previous transient kept")
			}
			// A known chat opens normally.
			u.c.Host().SelectChat("alice@s.whatsapp.net")
			if u.chatView.ChatID() != "alice@s.whatsapp.net" || u.sidebar.list.isTransient("chan@newsletter") {
				failf("known chat")
			}
			return true
		}},
	)...)
}

func TestScreenshotAction(t *testing.T) {
	isolateExtensions(t)
	var finish func(error)
	calls := 0
	registerScreenshotAction("probe", func(h *Host, done func(error)) {
		calls++
		finish = done
	})
	registerScreenshotAction("broken", func(*Host, func(error)) { panic("x") })
	runUISteps(t, newExtBackend(), Options{Page: PageMain}, steps(
		stepLoaded,
		uiStep{"show", func(u *ui) bool {
			u.opts.Show = "probe"
			if u.ready() || calls != 1 {
				failf("ready before the action finished (calls %d)", calls)
			}
			if u.ready() || calls != 1 {
				failf("action started twice")
			}
			finish(nil)
			finish(fmt.Errorf("late")) // only the first call counts
			if !u.ready() || u.showErr != nil {
				failf("not ready after done: %v", u.showErr)
			}
			// An error is reported; a panic is an error.
			u.showStarted, u.showDone, u.showErr = false, false, nil
			u.ready()
			finish(fmt.Errorf("no media"))
			if !u.ready() || u.showErr == nil || u.showErr.Error() != "no media" {
				failf("error: %v", u.showErr)
			}
			u.opts.Show = "broken"
			u.showStarted, u.showDone, u.showErr = false, false, nil
			if !u.ready() || u.showErr == nil {
				failf("panic not an error")
			}
			u.opts.Show = "unregistered"
			u.showStarted, u.showDone, u.showErr = false, false, nil
			if !u.ready() || u.showErr == nil {
				failf("unknown action not an error")
			}
			u.opts.Show = ""
			return true
		}},
	)...)
}

func TestApplyPrefsGTK(t *testing.T) {
	isolateExtensions(t)
	saved := model.DefaultSettings()
	saved.Theme = "dark"
	saved.MinimizeToTray = true
	b := newExtBackend()
	b.settings = &saved
	sb := settingsBackend{b}
	opts := Options{Theme: "system"}
	opts.prefs = loadSavedSettings(sb)
	if opts.prefs == nil || opts.prefs.Theme != "dark" {
		t.Fatalf("saved settings not loaded: %+v", opts.prefs)
	}
	if loadSavedSettings(b) != nil {
		t.Fatal("settings without a service")
	}
	bad := saved
	bad.FontScale = 7
	b.settings = &bad
	if loadSavedSettings(sb) != nil {
		t.Fatal("invalid saved settings accepted")
	}
	runUISteps(t, b, opts, steps(
		stepLoaded,
		uiStep{"prefs", func(u *ui) bool {
			h := u.c.Host()
			if !u.theme.isDark() || h.Prefs().Theme != "dark" || !u.closeToTray {
				failf("saved prefs not applied: dark=%v %+v", u.theme.isDark(), h.Prefs())
			}
			// Without a tray the window closes normally.
			if u.closeRequested() {
				failf("hid without a tray")
			}
			var got []string
			stop := h.OnPrefsChanged(func(s model.Settings) { got = append(got, s.Theme) })
			s := h.Prefs()
			s.Theme = "light"
			s.MinimizeToTray = false
			s.EnterIsSend = false
			h.ApplyPrefs(s)
			if u.theme.isDark() || u.closeToTray || !slices.Equal(got, []string{"light"}) {
				failf("ApplyPrefs: dark=%v tray=%v %v", u.theme.isDark(), u.closeToTray, got)
			}
			if u.chatView.input.enterIsSend() {
				failf("EnterIsSend not read")
			}
			stop()
			// --theme forces light/dark over saved prefs.
			u.opts.Theme = "dark"
			h.ApplyPrefs(s)
			if !u.theme.isDark() {
				failf("--theme dark lost to prefs")
			}
			u.trayRunning, u.closeToTray = true, true
			if !u.closeRequested() || u.window.Visible() {
				failf("close-to-tray did not hide")
			}
			u.window.SetVisible(true)
			u.trayRunning = false
			return true
		}},
	)...)
}

func TestSetCSSLayerGTK(t *testing.T) {
	isolateExtensions(t)
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"layers", func(u *ui) bool {
			h := u.c.Host()
			if err := h.SetCSSLayer("theme", ".sidebar { background-color: #123456; }"); err != nil {
				failf("valid layer: %v", err)
			}
			first := u.css.layers["theme"]
			if err := h.SetCSSLayer("theme", ".sidebar { color: ; nonsense"); err == nil {
				failf("broken CSS accepted")
			}
			if u.css.layers["theme"] != first {
				failf("old layer not kept")
			}
			if err := h.SetCSSLayer("theme", ""); err != nil || u.css.layers["theme"] != nil {
				failf("remove: %v", err)
			}
			if err := h.SetCSSLayer("never", ""); err != nil {
				failf("removing an unknown layer: %v", err)
			}
			return true
		}},
	)...)
}

func TestSidebarMenuItems(t *testing.T) {
	isolateExtensions(t)
	var ran []string
	registerSidebarMenuItem(SidebarMenuItem{ID: "settings", Label: "Settings", Order: 50, Activate: func(h *Host) {
		if h.Window() == nil {
			failf("menu host without window")
		}
		ran = append(ran, "settings")
	}})
	registerSidebarMenuItem(SidebarMenuItem{ID: "about", Label: "About", Order: 200, Activate: func(*Host) { ran = append(ran, "about") }})
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"menu", func(u *ui) bool {
			pop := u.sidebar.headerMenu.Popover()
			if pop == nil {
				failf("header menu popover is nil")
			}
			var labels []string
			for w := pop.Child().(*gtk.Box).FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
				if btn, ok := w.(*gtk.Button); ok {
					if row, ok := btn.Child().(*gtk.Box); ok {
						for cw := row.FirstChild(); cw != nil; cw = gtk.BaseWidget(cw).NextSibling() {
							if lbl, ok := cw.(*gtk.Label); ok {
								labels = append(labels, lbl.Text())
							}
						}
					}
				}
			}
			for _, want := range []string{"Settings", menuLogout, "About"} {
				if !slices.Contains(labels, want) {
					failf("labels %v missing %q", labels, want)
				}
			}
			root := gtk.BaseWidget(u.sidebar.Root)
			root.ActivateAction(sidebarExtGroup+"."+sidebarExtRun, glib.NewVariantString("about"))
			root.ActivateAction(sidebarExtGroup+"."+sidebarExtRun, glib.NewVariantString("settings"))
			root.ActivateAction(sidebarExtGroup+"."+sidebarExtRun, glib.NewVariantString("unknown"))
			if !slices.Equal(ran, []string{"about", "settings"}) {
				failf("ran %v", ran)
			}
			return true
		}},
	)...)
}

// probePart is a BubblePart recording its calls.
type probePart struct {
	root    *gtk.Label
	bind    func(b BubbleBinding) bool
	binds   int
	unbinds int
	last    BubbleBinding
}

func (p *probePart) Root() gtk.Widgetter {
	if p.root == nil {
		p.root = gtk.NewLabel("part")
	}
	return p.root
}

func (p *probePart) Bind(b BubbleBinding) bool {
	p.binds++
	p.last = b
	if p.bind == nil {
		return true
	}
	return p.bind(b)
}

func (p *probePart) Unbind() { p.unbinds++ }
