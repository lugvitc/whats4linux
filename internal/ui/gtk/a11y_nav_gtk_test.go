// AT-SPI checks of the navigation widgets (a11y_nav.go): the search
// fields are entries with a name, and selecting a list row through the
// AT-SPI Selection interface opens it. The checks ask the accessibility
// bus from a Python (gi Atspi) process while the UI's main loop serves the
// requests; without python3-gi/Atspi or an accessibility bus they skip.

//go:build !race

package gtkui

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// atspiScript queries this process's accessibility tree. Commands:
//
//	entry NAME        the showing entry named NAME: {"found", "states"}
//	select TEXT ROLE  the showing ROLE ("list item") whose name contains
//	                  TEXT is selected through its parent's Selection
//	                  interface: {"found", "ok", "actions"}
//	state TEXT ROLE   {"found", "states"} of that item
//	exact NAME ROLE   like state, for the ROLE named exactly NAME
//	focused           the showing node with the focused state
//	named NAME        the showing node named NAME, whatever its role
//
// It retries until found (the tree fills in lazily) for up to 8 s. Exit
// status 77: no Atspi bindings or no accessibility bus.
const atspiScript = `
import json, sys, time
try:
    import gi
    gi.require_version('Atspi', '2.0')
    from gi.repository import Atspi
    Atspi.get_desktop(0).get_child_count()
except Exception:
    sys.exit(77)
pid, cmd, args = int(sys.argv[1]), sys.argv[2], sys.argv[3:]
if cmd == 'ping':
    print(json.dumps({'found': True}))
    sys.exit(0)

def apps():
    d = Atspi.get_desktop(0)
    for i in range(d.get_child_count()):
        try:
            a = d.get_child_at_index(i)
            if a is not None and a.get_process_id() == pid:
                yield a
        except Exception:
            pass

def walk(o, depth=0):
    yield o
    if depth > 80:
        return
    try:
        n = o.get_child_count()
    except Exception:
        return
    for i in range(n):
        try:
            c = o.get_child_at_index(i)
        except Exception:
            continue
        if c is not None:
            yield from walk(c, depth + 1)

def states(o):
    ss = o.get_state_set()
    return sorted(Atspi.StateType(s).value_nick for s in ss.get_states())

def showing(o):
    try:
        return o.get_state_set().contains(Atspi.StateType.SHOWING)
    except Exception:
        return False

def find(pred):
    for a in apps():
        for o in walk(a):
            try:
                if showing(o) and pred(o):
                    return o
            except Exception:
                pass
    return None

def actions(o):
    a = o.get_action_iface()
    if a is None:
        return []
    return [a.get_action_name(i) for i in range(a.get_n_actions())]

deadline = time.time() + 8
while True:
    if cmd == 'entry':
        o = find(lambda o: o.get_role_name() == 'entry' and o.get_name() == args[0])
    elif cmd == 'named':
        o = find(lambda o: o.get_name() == args[0])
    elif cmd == 'focused':
        o = find(lambda o: o.get_state_set().contains(Atspi.StateType.FOCUSED))
    elif cmd == 'exact':
        o = find(lambda o: o.get_role_name() == args[1] and o.get_name() == args[0])
    else:
        o = find(lambda o: o.get_role_name() == args[1] and args[0] in (o.get_name() or ''))
    if o is not None or time.time() > deadline:
        break
    time.sleep(0.2)
if o is None:
    print(json.dumps({'found': False}))
    sys.exit(0)
out = {'found': True, 'role': o.get_role_name(), 'states': states(o), 'name': o.get_name(), 'description': o.get_description() or '', 'index': o.get_index_in_parent()}
if cmd == 'select':
    parent = o.get_parent()
    sel = parent.get_selection_iface() if parent is not None else None
    out['actions'] = actions(o)
    out['ok'] = bool(sel.select_child(o.get_index_in_parent())) if sel is not None else False
print(json.dumps(out))
`

// atspiReply is the script's answer.
type atspiReply struct {
	Found   bool     `json:"found"`
	OK      bool     `json:"ok"`
	States  []string `json:"states"`
	Actions []string `json:"actions"`
	Name    string   `json:"name"`
	Role    string   `json:"role"`
	Index   int      `json:"index"`
	// Description is the accessible description.
	Description string `json:"description"`
}

func (r atspiReply) has(state string) bool {
	for _, s := range r.States {
		if s == state {
			return true
		}
	}
	return false
}

// atspiProbe runs atspiScript against this process. Construct it before
// the UI runs (it skips the test when AT-SPI is unavailable).
type atspiProbe struct {
	script string
	ctx    context.Context // the test's: a query cannot outlive it

	mu    sync.Mutex
	done  bool
	reply atspiReply
	err   error
}

func newATSPIProbe(t *testing.T) *atspiProbe {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3 for AT-SPI checks")
	}
	p := &atspiProbe{script: filepath.Join(t.TempDir(), "atspi_probe.py"), ctx: t.Context()}
	if err := os.WriteFile(p.script, []byte(atspiScript), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.CommandContext(p.ctx, "python3", "-I", p.script, "0", "ping").Run(); err != nil {
		t.Skipf("no AT-SPI: %v", err)
	}
	return p
}

// start runs a query in the background (the main loop must keep running
// to answer it); a step polls finished.
func (p *atspiProbe) start(args ...string) {
	p.mu.Lock()
	p.done, p.reply, p.err = false, atspiReply{}, nil
	p.mu.Unlock()
	go func() {
		out, err := exec.CommandContext(p.ctx, "python3", append([]string{"-I", p.script, strconv.Itoa(os.Getpid())}, args...)...).Output()
		var r atspiReply
		if err == nil {
			err = json.Unmarshal(out, &r)
		}
		p.mu.Lock()
		p.done, p.reply, p.err = true, r, err
		p.mu.Unlock()
	}()
}

// finished reports whether the query answered (failing the run on errors).
func (p *atspiProbe) finished() (atspiReply, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.done {
		return atspiReply{}, false
	}
	if p.err != nil {
		failf("AT-SPI probe: %v", p.err)
	}
	return p.reply, true
}

// stepATSPI runs the query args() (evaluated when the step runs) and
// hands the reply to check.
func stepATSPI(p *atspiProbe, name string, args func() []string, check func(u *ui, r atspiReply)) []uiStep {
	return []uiStep{
		{name + " (ask)", func(*ui) bool { p.start(args()...); return true }},
		{name, func(u *ui) bool {
			r, ok := p.finished()
			if ok {
				check(u, r)
			}
			return ok
		}},
	}
}

func TestSearchFieldsAreSearchBoxes(t *testing.T) {
	testUI(t)
	s, _ := newTestSidebar(t, newSidebarBackend())
	if got := s.search.AccessibleRole(); got != gtk.AccessibleRoleSearchBox {
		t.Fatalf("sidebar search role %v", got)
	}
	if !gtk.TestAccessibleHasProperty(s.search, gtk.AccessiblePropertyLabel) {
		t.Fatal("sidebar search has no accessible label")
	}
	if s.search.PlaceholderText() != searchPlaceholder {
		t.Fatalf("placeholder %q", s.search.PlaceholderText())
	}
	h, _ := loneHost(newSidebarBackend())
	p := newSettingsPage(h)
	if got := p.search.AccessibleRole(); got != gtk.AccessibleRoleSearchBox {
		t.Fatalf("settings search role %v", got)
	}
	if !gtk.TestAccessibleHasProperty(p.search, gtk.AccessiblePropertyLabel) {
		t.Fatal("settings search has no accessible label")
	}
}

func TestSearchFieldATSPI(t *testing.T) {
	setupCommunities(t)
	probe := newATSPIProbe(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepATSPI(probe, "chats search", func() []string { return []string{"entry", searchPlaceholder} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("editable") || !r.has("focusable") {
				failf("chats search entry: %+v", r)
			}
		}),
		stepTab(channelsTabID),
		stepATSPI(probe, "channels search", func() []string { return []string{"entry", "Search channels"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("channels search entry not found")
			}
		}),
		stepTab(communitiesTabID),
		stepATSPI(probe, "communities search", func() []string { return []string{"entry", "Search communities"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("communities search entry not found")
			}
		}),
	)...)
}

// The search fields are as much a search box over AT-SPI as GTK can
// make one: GTK 4.24 maps the search-box role to the AT-SPI role
// "entry", the role a GtkSearchEntry has too (AT-SPI has no search box
// role; a GtkEntry is a "text"). Switching to GtkSearchEntry would not
// change what screen readers see.
func TestSearchFieldRoleIsSearchEntryRole(t *testing.T) {
	testUI(t)
	probe := newATSPIProbe(t)
	ref := gtk.NewSearchEntry()
	settingsA11yLabelC(ref, "Reference search entry")
	plain := gtk.NewEntry()
	settingsA11yLabelC(plain, "Reference plain entry")
	ours := newSearchText()
	setSearchHint(ours, "Our search field")
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(ref)
	box.Append(plain)
	box.Append(ours)
	showInWindow(t, box)
	role := func(name string) atspiReply {
		probe.start("named", name)
		var r atspiReply
		pumpUntil(t, "AT-SPI "+name, func() bool {
			var ok bool
			r, ok = probe.finished()
			return ok
		})
		if testFailure != "" {
			msg := testFailure
			testFailure = ""
			t.Fatal(msg)
		}
		if !r.Found {
			t.Fatalf("%q not on the accessibility bus", name)
		}
		return r
	}
	refRole, plainRole, our := role("Reference search entry"), role("Reference plain entry"), role("Our search field")
	if our.Role != refRole.Role || our.Role != "entry" || plainRole.Role != "text" {
		t.Fatalf("roles: ours %q, GtkSearchEntry %q, GtkEntry %q", our.Role, refRole.Role, plainRole.Role)
	}
	if !our.has("editable") || !our.has("focusable") {
		t.Fatalf("our states %v", our.States)
	}
}

func TestChatListATSPISelectOpensChat(t *testing.T) {
	probe := newATSPIProbe(t)
	fb := newM5(t)
	var target model.Chat
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"pick", func(u *ui) bool {
			// The second row: not open, its name unique in the list.
			id := u.sidebar.ids.String(1)
			c, ok := u.sidebar.list.chat(id)
			if !ok || u.chatView.ChatID() == id {
				failf("no second chat")
			}
			target = c
			return true
		}},
		uiStep{"select (ask)", func(*ui) bool { probe.start("select", target.Name+",", "list item"); return true }},
		uiStep{"select", func(u *ui) bool {
			r, ok := probe.finished()
			if !ok {
				return false
			}
			if !r.Found || !r.OK {
				failf("AT-SPI select: %+v", r)
			}
			return true
		}},
		uiStep{"opened", func(u *ui) bool { return u.chatView.ChatID() == target.ID }},
		stepATSPI(probe, "selected state", func() []string { return []string{"state", target.Name + ",", "list item"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("selected") {
				failf("open chat not selected: %+v (model selected %d, position %d)", r, u.sidebar.sel.Selected(), u.sidebar.list.position(target.ID))
			}
		}),
	)...)
}

func TestChatListSelectionFollowsOpenChat(t *testing.T) {
	var target string
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"nothing open", func(u *ui) bool {
			if got := u.sidebar.sel.Selected(); got != gtk.INVALID_LIST_POSITION {
				failf("selected %d before any chat opened", got)
			}
			return true
		}},
		stepOpen(fake.AliceChatID),
		uiStep{"alice selected", func(u *ui) bool {
			pos := u.sidebar.list.position(fake.AliceChatID)
			if pos < 0 || u.sidebar.sel.Selected() != uint(pos) {
				failf("selection %d, alice at %d", u.sidebar.sel.Selected(), pos)
			}
			// Items are not selectable: the keyboard and pointer only
			// activate, so arrowing through the list opens nothing.
			for _, r := range u.sidebar.rows {
				if r.item != nil && r.item.Selectable() {
					failf("row %s selectable", r.id)
				}
			}
			// A model selection (what AT-SPI SelectChild does) opens the
			// chat on the next idle.
			other := u.sidebar.ids.String(uint(max(0, 1-pos)))
			u.sidebar.sel.SelectItem(uint(u.sidebar.list.position(other)), false)
			target = other
			return true
		}},
		uiStep{"other opened", func(u *ui) bool {
			return u.chatView.ChatID() == target && u.sidebar.sel.Selected() == uint(u.sidebar.list.position(target))
		}},
		uiStep{"unselect keeps the chat", func(u *ui) bool {
			u.sidebar.sel.UnselectAll()
			return true
		}},
		uiStep{"resynced", func(u *ui) bool {
			u.sidebar.refresh()
			return u.chatView.ChatID() == target && u.sidebar.sel.Selected() == uint(u.sidebar.list.position(target))
		}},
	)...)
}

func TestListBoxATSelectActivates(t *testing.T) {
	testUI(t)
	list := gtk.NewListBox()
	a := atActivatableListBox(list)
	var activated []int
	list.ConnectRowActivated(func(row *gtk.ListBoxRow) { activated = append(activated, row.Index()) })
	for range 3 {
		list.Append(gtk.NewLabel("row"))
	}
	win := gtk.NewWindow()
	win.SetChild(list)
	t.Cleanup(win.Destroy)

	// A selection while the row is not focused (AT-SPI SelectChild).
	row := list.RowAtIndex(1)
	list.SelectRow(row)
	if !row.IsSelected() {
		t.Fatal("selection refused: AT-SPI SelectChild would report false")
	}
	pumpUntil(t, "activation", func() bool { return len(activated) == 1 && !row.IsSelected() })
	pumpFor(50 * time.Millisecond) // activating re-selects the row: no second activation
	if len(activated) != 1 || activated[0] != 1 || row.IsSelected() || list.SelectedRow() != nil {
		t.Fatalf("activated %v, selected %v", activated, row.IsSelected())
	}

	// An activation (Enter, a click, row.Activate) selects the row first:
	// one activation, no second one from the selection.
	list.RowAtIndex(2).Activate()
	pumpFor(50 * time.Millisecond)
	if len(activated) != 2 || activated[1] != 2 || list.SelectedRow() != nil {
		t.Fatalf("activate: %v, selected %v", activated, list.SelectedRow() != nil)
	}
	activated = activated[:1]

	// Input (keys, clicks) never selects: while an event is handled the
	// list is SelectionNone, so the selection that arrows and clicks make
	// finds nothing to do; one switch back is queued, at high priority.
	a.input()
	a.input()
	row0 := list.RowAtIndex(0)
	win.SetFocus(row0)
	list.SelectRow(row0)
	if row0.IsSelected() || list.SelectionMode() != gtk.SelectionNone {
		t.Fatal("input selected a row")
	}
	pumpUntil(t, "selection back on", func() bool { return list.SelectionMode() == gtk.SelectionSingle })
	if len(activated) != 1 || a.restoring {
		t.Fatalf("input activated: %v", activated)
	}
	// The row with the keyboard focus selected through AT-SPI (a screen
	// reader user arrowed onto it) opens too.
	list.SelectRow(row0)
	if !row0.IsSelected() {
		t.Fatal("focused row: selection refused")
	}
	pumpUntil(t, "focused row activation", func() bool { return len(activated) == 2 })
	if activated[1] != 0 || row0.IsSelected() {
		t.Fatalf("focused row: %v", activated)
	}
	activated = activated[:1]

	for _, ev := range []gdk.EventType{gdk.KeyPress, gdk.KeyRelease, gdk.ButtonPress, gdk.ButtonRelease, gdk.TouchBegin, gdk.TouchUpdate, gdk.TouchEnd, gdk.TouchCancel} {
		if !selectingInput(ev) {
			t.Errorf("%v not treated as input", ev)
		}
	}
	for _, ev := range []gdk.EventType{gdk.Delete, gdk.MotionNotify, gdk.Scroll, gdk.EnterNotify, gdk.LeaveNotify, gdk.FocusChange} {
		if selectingInput(ev) {
			t.Errorf("%v treated as input", ev)
		}
	}

	// A row removed before the idle: nothing happens.
	row2 := list.RowAtIndex(2)
	list.SelectRow(row2)
	list.Remove(row2)
	pumpFor(50 * time.Millisecond)
	if len(activated) != 1 {
		t.Fatalf("removed row activated: %v", activated)
	}

	// A non-activatable row is not activated.
	row1 := list.RowAtIndex(1)
	row1.SetActivatable(false)
	list.SelectRow(row1)
	pumpFor(50 * time.Millisecond)
	if len(activated) != 1 || row1.IsSelected() {
		t.Fatalf("inactive row activated: %v", activated)
	}
	list.SelectRow(nil) // unselect all: ignored
}

func TestChannelsStatusCommunitiesATSPISelect(t *testing.T) {
	setupCommunities(t)
	registerStatus()
	probe := newATSPIProbe(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"select channel (ask)", func(*ui) bool { probe.start("select", "City Weather Alerts", "list item"); return true }},
		uiStep{"select channel", func(u *ui) bool {
			r, ok := probe.finished()
			if ok && (!r.Found || !r.OK) {
				failf("channel select: %+v", r)
			}
			return ok
		}},
		uiStep{"channel opened", func(u *ui) bool {
			return u.chatView.ChatID() == fake.M5ChannelIDs[1]
		}},
		stepTab(statusTabID),
		uiStep{"status loaded", func(u *ui) bool { t := statusTabIn(u); return t.loaded && len(t.rows) == 3 }},
		uiStep{"focus the row", func(u *ui) bool {
			// A screen-reader user arrowed onto the row: selecting it
			// must still open it.
			statusTabIn(u).rows[1].GrabFocus()
			return true
		}},
		uiStep{"select status (ask)", func(*ui) bool { probe.start("select", "Jonah Reed", "list item"); return true }},
		uiStep{"select status", func(u *ui) bool {
			r, ok := probe.finished()
			if ok && (!r.Found || !r.OK) {
				failf("status select: %+v", r)
			}
			return ok
		}},
		uiStep{"viewer opened", func(u *ui) bool {
			v := storyViewerOf(u.c.Host())
			return v != nil && u.fullPages.top() == storyViewerID && v.name.Text() == "Jonah Reed"
		}},
		uiStep{"close viewer", func(u *ui) bool { u.escape(); return u.fullPages.top() != storyViewerID }},
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		uiStep{"select community (ask)", func(u *ui) bool {
			probe.start("select", commTab(u).order[0].c.Name, "list item")
			return true
		}},
		uiStep{"select community", func(u *ui) bool {
			r, ok := probe.finished()
			if ok && (!r.Found || !r.OK) {
				failf("community select: %+v", r)
			}
			return ok
		}},
		uiStep{"community home", func(u *ui) bool { return commTab(u).home != nil && commTab(u).home.root.Visible() }},
	)...)
}

func TestListViewATSelectActivates(t *testing.T) {
	testUI(t)
	ids := gtk.NewStringList([]string{"a", "b", "c"})
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(func(obj *coreglib.Object) {
		item := listItem(obj)
		item.SetSelectable(false)
		item.SetChild(gtk.NewLabel("row"))
	})
	sel := gtk.NewSingleSelection(ids)
	list := gtk.NewListView(sel, &factory.ListItemFactory)
	atActivatableListView(list, sel)
	var activated []uint
	list.ConnectActivate(func(pos uint) { activated = append(activated, pos) })
	if sel.Selected() != gtk.INVALID_LIST_POSITION {
		t.Fatal("autoselected")
	}

	if !sel.SelectItem(2, false) || sel.Selected() != 2 {
		t.Fatal("selection refused: AT-SPI SelectChild would report false")
	}
	pumpUntil(t, "activation", func() bool { return len(activated) == 1 })
	if activated[0] != 2 || sel.Selected() != gtk.INVALID_LIST_POSITION {
		t.Fatalf("activated %v, selected %d", activated, sel.Selected())
	}

	// Changed before the idle: only the last one counts.
	sel.SelectItem(0, false)
	sel.SelectItem(1, false)
	pumpUntil(t, "second activation", func() bool { return len(activated) == 2 })
	pumpFor(50 * time.Millisecond)
	if len(activated) != 2 || activated[1] != 1 {
		t.Fatalf("activated %v", activated)
	}
	// Unselected before the idle: nothing.
	sel.SelectItem(0, false)
	sel.UnselectAll()
	pumpFor(50 * time.Millisecond)
	if len(activated) != 2 {
		t.Fatalf("activated %v", activated)
	}
}

func TestMembersPageATSelect(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"select self", func(u *ui) bool {
			ms := []model.Member{{JID: "1@lid", Name: "Me"}, {JID: "15550003@s.whatsapp.net", Name: "Three"}}
			p := buildMembersPage(u.c.Host(), nil, ms, "1@lid", false)
			sel := p.list.Model().Cast().(*gtk.SingleSelection)
			sel.SelectItem(0, false) // our own row: input cannot open it either
			pumpFor(50 * time.Millisecond)
			if u.chatView.ChatID() == "1@lid" {
				failf("own row opened")
			}
			sel.SelectItem(1, false)
			return true
		}},
		uiStep{"member chat", func(u *ui) bool { return u.chatView.ChatID() == "15550003@s.whatsapp.net" }},
	)...)
}

// hyprKey sends key to the window of app class through Hyprland (no-op
// result checks: the test waits for the effect).
func hyprKey(ctx context.Context, class, key string) {
	go exec.CommandContext(ctx, "hyprctl", "dispatch",
		"hl.dsp.send_shortcut({ mods = '', key = '"+key+"', window = 'class:"+class+"' })").Run()
}

// Real key events (Hyprland send_shortcut) through a ListBox list: arrows
// move the focus without selecting a row, Enter still opens it.
// send_shortcut briefly moves the desktop's keyboard focus to the test
// window, so it only runs when asked for (W4L_REAL_KEYS=1).
func TestListBoxRealKeysDoNotSelect(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" {
		t.Skip("set W4L_REAL_KEYS=1 to send real keys through Hyprland")
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("not on Hyprland")
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		t.Skip("no hyprctl")
	}
	setupStatus(t)
	var tab *statusTab
	selected := 0
	var sent time.Time
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"status", func(u *ui) bool { u.sidebar.ShowTab(statusTabID); tab = statusTabIn(u); return true }},
		uiStep{"rows", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 && tab.rows[0].Mapped() }},
		uiStep{"focus first", func(u *ui) bool {
			tab.list.ConnectRowSelected(func(row *gtk.ListBoxRow) {
				if row != nil {
					selected++
				}
			})
			tab.rows[0].GrabFocus()
			hyprKey(t.Context(), u.app.ApplicationID(), "Down")
			sent = time.Now()
			return true
		}},
		uiStep{"down moved the focus", func(u *ui) bool {
			if !tab.rows[1].HasFocus() && !widgetIs(gtk.BaseWidget(u.window.Focus()), &tab.rows[1].Widget) {
				if time.Since(sent) > 3*time.Second {
					hyprKey(t.Context(), u.app.ApplicationID(), "Down") // the window may not have been mapped yet
					sent = time.Now()
				}
				return false
			}
			if selected != 0 || tab.list.SelectedRow() != nil {
				failf("arrow selected a row (%d selections)", selected)
			}
			hyprKey(t.Context(), u.app.ApplicationID(), "Return")
			return true
		}},
		uiStep{"enter opened it", func(u *ui) bool {
			v := storyViewerOf(u.c.Host())
			return v != nil && v.name.Text() == tab.groups[1].Name
		}},
		uiStep{"no selection left", func(u *ui) bool {
			if selected != 0 || tab.list.SelectedRow() != nil || tab.list.SelectionMode() != gtk.SelectionSingle {
				failf("selections %d, mode %v", selected, tab.list.SelectionMode())
			}
			return true
		}},
	)...)
}

// markReadCounter counts MarkRead calls per chat: all of them (n) and
// those marking the whole chat read (whole: no IDs, the sidebar's).
type markReadCounter struct {
	*fake.Backend
	mu    sync.Mutex
	n     map[string]int
	whole map[string]int
}

func (m *markReadCounter) MarkRead(ctx context.Context, chatID string, ids []string) error {
	m.mu.Lock()
	m.n[chatID]++
	if len(ids) == 0 {
		if m.whole == nil {
			m.whole = map[string]int{}
		}
		m.whole[chatID]++
	}
	m.mu.Unlock()
	return m.Backend.MarkRead(ctx, chatID, ids)
}

// snapshot copies the per-chat counts.
func (m *markReadCounter) snapshot() (n, whole map[string]int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.n), maps.Clone(m.whole)
}

// Privacy: the selection mirrors the open chat, so rows moving around it
// (new messages elsewhere) must neither open another chat nor mark one
// read; the selection follows the open chat.
//
// Flake (2026-12-13, "reorder marked chats read: 1 -> 2"): opening the
// chat also sends read receipts for its unread messages on screen, batched
// readDelay (500 ms) after they are first seen with the window focused.
// That batch landed ~440 ms after "opened" and the snapshot was taken at
// 500 ms, so under load it slipped past the snapshot. The snapshot now
// waits for the open chat's receipts to go out (or for none to be due),
// and the check is per chat: no other chat gets any MarkRead and no chat
// is marked read as a whole.
func TestChatListReorderKeepsOpenChat(t *testing.T) {
	b := &markReadCounter{Backend: newM5(t), n: map[string]int{}}
	var open, other1, other2 string
	selects := 0
	var marks, wholes map[string]int
	var settle time.Time
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"pick", func(u *ui) bool {
			ids := u.sidebar.list.shown
			if len(ids) < 6 {
				failf("too few chats: %d", len(ids))
			}
			// A chat below the pins, and two below it that will jump above.
			open, other1, other2 = ids[3], ids[4], ids[5]
			return true
		}},
		uiStep{"open", func(u *ui) bool { u.sidebar.Select(open); return true }},
		uiStep{"opened", func(u *ui) bool {
			if u.chatView.ChatID() != open || !u.chatView.Loaded() {
				return false
			}
			orig := u.sidebar.OnSelect
			u.sidebar.OnSelect = func(c model.Chat) { selects++; orig(c) }
			settle = time.Now()
			return true
		}},
		uiStep{"settled", func(u *ui) bool {
			k := u.chatView.ctl
			if time.Since(settle) < readDelay+200*time.Millisecond || k.readStop != nil || len(k.pendingRead) > 0 {
				return false // the open chat's receipts are still due
			}
			if len(k.unread) > 0 && u.chatView.focused() {
				return false // on screen soon: receipts follow
			}
			marks, wholes = b.snapshot()
			return true
		}},
		uiStep{"reorder", func(u *ui) bool {
			before := u.sidebar.list.position(open)
			now := time.Now()
			for i, id := range []string{other1, other2, other1} {
				m := &model.Message{ID: "reorder-" + strconv.Itoa(i), ChatID: id, SenderID: id, Text: "moved",
					At: now.Add(time.Duration(i) * time.Second)}
				u.sidebar.Apply(model.Event{Type: model.EventNewMessage, ChatID: id, Message: m})
			}
			after := u.sidebar.list.position(open)
			if after == before {
				failf("open chat did not move (%d)", after)
			}
			settle = time.Now()
			return true
		}},
		uiStep{"after", func(u *ui) bool {
			if time.Since(settle) < 500*time.Millisecond {
				return false
			}
			if selects != 0 {
				failf("reorder opened a chat %d times", selects)
			}
			n, whole := b.snapshot()
			for chat, c := range n {
				if chat != open && c != marks[chat] {
					failf("reorder marked chat %s read: %d -> %d", chat, marks[chat], c)
				}
			}
			if !maps.Equal(whole, wholes) {
				failf("reorder marked chats read as a whole: %v -> %v", wholes, whole)
			}
			if u.chatView.ChatID() != open || u.sidebar.list.selected != open {
				failf("open chat changed to %s", u.chatView.ChatID())
			}
			if pos := u.sidebar.list.position(open); pos < 0 || u.sidebar.sel.Selected() != uint(pos) {
				failf("selection %d, open chat at %d", u.sidebar.sel.Selected(), pos)
			}
			return true
		}},
	)...)
}

func TestMemberRowAccessibleName(t *testing.T) {
	testUI(t)
	r := newMemberRow(nil)
	r.bind(model.Member{JID: "15550001@s.whatsapp.net", Name: "Ann", Phone: "+1 555 0001", IsAdmin: true}, "")
	if want := "Ann, " + r.sub.Text() + ", Group admin"; r.sub.Text() == "" || r.a11y != want {
		t.Fatalf("admin: %q, want %q", r.a11y, want)
	}
	r.bind(model.Member{JID: "15550001@s.whatsapp.net"}, "15550001@s.whatsapp.net")
	if r.a11y != "You" {
		t.Fatalf("self: %q", r.a11y)
	}

	// The rows carry it: the info section's ListBox rows and the page's
	// list items.
	list := gtk.NewListBox()
	list.Append(r.root)
	row := list.RowAtIndex(0)
	settingsA11yLabelC(row, r.a11y)
	if !gtk.TestAccessibleHasProperty(row, gtk.AccessiblePropertyLabel) {
		t.Fatal("no label")
	}
}

func TestStatusRowAccessibleNameWithoutName(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	tab := &statusTab{h: h, now: time.Now}
	row, _, _ := tab.newRow(model.StatusGroup{SenderID: "a@s.whatsapp.net", Updates: []model.Message{{ID: "1"}}}, false)
	if !gtk.TestAccessibleHasProperty(row, gtk.AccessiblePropertyLabel) {
		t.Fatal("no label")
	}
}
