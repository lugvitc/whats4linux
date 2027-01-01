// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

const searchChat = "alice@s.whatsapp.net"

// searchUIBackend adds model.MessageSearcher to windowExtBackend: alice's
// 250 messages ("m0".."m249") are searched like the real backend (folded
// substring, sender, days, newest first, limit). gate (nil = open) holds
// searches until closed or cancelled.
type searchUIBackend struct {
	windowExtBackend
	smu       sync.Mutex
	queries   []model.SearchQuery
	cancelled int
	err       error
	gate      chan struct{}
	senders   []model.SearchSender
	senderErr error
	// aroundGate (nil = open) holds MessagesAround until closed.
	aroundGate chan struct{}
}

func (b *searchUIBackend) MessagesAround(ctx context.Context, chatID, id string, radius int) ([]model.Message, bool, bool, error) {
	b.smu.Lock()
	gate := b.aroundGate
	b.smu.Unlock()
	if gate != nil {
		<-gate
	}
	return b.windowExtBackend.MessagesAround(ctx, chatID, id, radius)
}

func newSearchUIBackend() *searchUIBackend {
	return &searchUIBackend{windowExtBackend: windowExtBackend{newExtBackend()},
		senders: []model.SearchSender{{JID: model.SenderSelf, Self: true}, {JID: searchChat, Name: "Alice"}}}
}

// searchMentionBackend adds group naming to searchUIBackend and records the
// lookups search makes while rendering mention snippets.
type searchMentionBackend struct {
	*searchUIBackend

	mmu            sync.Mutex
	groupNameFn    func(context.Context, string) (string, error)
	groupDetailsFn func(context.Context, string) (model.GroupInfo, error)
	calls          []string
}

func newSearchMentionBackend() *searchMentionBackend {
	return &searchMentionBackend{searchUIBackend: newSearchUIBackend()}
}

func (b *searchMentionBackend) record(op, jid string) {
	b.mmu.Lock()
	b.calls = append(b.calls, op+" "+jid)
	b.mmu.Unlock()
}

func (b *searchMentionBackend) setGroupName(fn func(context.Context, string) (string, error)) {
	b.mmu.Lock()
	b.groupNameFn = fn
	b.mmu.Unlock()
}

func (b *searchMentionBackend) setGroupDetails(fn func(context.Context, string) (model.GroupInfo, error)) {
	b.mmu.Lock()
	b.groupDetailsFn = fn
	b.mmu.Unlock()
}

func (b *searchMentionBackend) GroupName(ctx context.Context, jid string) (string, error) {
	b.record("group", jid)
	b.mmu.Lock()
	fn := b.groupNameFn
	b.mmu.Unlock()
	if fn == nil {
		return "", nil
	}
	return fn(ctx, jid)
}

func (b *searchMentionBackend) GroupDetails(ctx context.Context, jid string) (model.GroupInfo, error) {
	b.record("details", jid)
	b.mmu.Lock()
	fn := b.groupDetailsFn
	b.mmu.Unlock()
	if fn == nil {
		return model.GroupInfo{JID: jid, SelfIsMember: true}, nil
	}
	return fn(ctx, jid)
}

func (b *searchMentionBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *searchMentionBackend) callList() []string {
	b.mmu.Lock()
	defer b.mmu.Unlock()
	return slices.Clone(b.calls)
}

func (b *searchUIBackend) SearchMessages(ctx context.Context, q model.SearchQuery) ([]model.Message, error) {
	b.smu.Lock()
	b.queries = append(b.queries, q)
	gate, err := b.gate, b.err
	b.smu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			b.smu.Lock()
			b.cancelled++
			b.smu.Unlock()
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	all := b.history(q.ChatID)
	term := model.FoldSearch(strings.TrimSpace(q.Term))
	var out []model.Message
	for i := len(all) - 1; i >= 0 && len(out) < q.Limit; i-- {
		m := all[i]
		switch {
		case term != "" && !strings.Contains(model.FoldSearch(m.Text), term),
			q.Sender == model.SenderSelf && !m.FromMe,
			q.Sender != "" && q.Sender != model.SenderSelf && m.SenderID != q.Sender,
			!q.From.IsZero() && m.At.Before(q.From),
			!q.Before.IsZero() && !m.At.Before(q.Before):
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func (b *searchUIBackend) SearchSenders(context.Context, string) ([]model.SearchSender, error) {
	b.smu.Lock()
	defer b.smu.Unlock()
	return slices.Clone(b.senders), b.senderErr
}

func (b *searchUIBackend) lastQuery() (model.SearchQuery, int) {
	b.smu.Lock()
	defer b.smu.Unlock()
	if len(b.queries) == 0 {
		return model.SearchQuery{}, 0
	}
	return b.queries[len(b.queries)-1], len(b.queries)
}

func (b *searchUIBackend) set(f func(b *searchUIBackend)) {
	b.smu.Lock()
	defer b.smu.Unlock()
	f(b)
}

// fastSearch shortens the debounce and records announcements.
func fastSearch(t *testing.T) *[]string {
	t.Helper()
	prevD, prevA := msgSearchDebounce, msgSearchAnnounce
	var said []string
	msgSearchDebounce = 20 * time.Millisecond
	msgSearchAnnounce = func(_ gtk.Widgetter, msg string) { said = append(said, msg) }
	t.Cleanup(func() { msgSearchDebounce, msgSearchAnnounce = prevD, prevA })
	return &said
}

// searchPanelIn is the open search panel (nil = none).
func searchPanelIn(u *ui) *msgSearchPanel { return openSearchPanel(u.c.Host()) }

// stepSearchOpen opens alice's search panel with Ctrl+F's handler.
func stepSearchOpen() []uiStep {
	return steps(stepOpen(searchChat), uiStep{"open search", func(u *ui) bool {
		if !messageSearchShortcut(u.c.Host()) || searchPanelIn(u) == nil {
			failf("Ctrl+F did not open the search panel")
		}
		return true
	}})
}

// stepType sets the field and waits until results for it are shown.
func stepType(term string, done func(p *msgSearchPanel) bool) []uiStep {
	return []uiStep{
		{"type " + term, func(u *ui) bool { searchPanelIn(u).field.SetText(term); return true }},
		{"results for " + term, func(u *ui) bool { p := searchPanelIn(u); return p != nil && done(p) }},
	}
}

func isSearchDone(p *msgSearchPanel) bool   { return p.state == searchDone }
func isSearchFailed(p *msgSearchPanel) bool { return p.state == searchFailed }

func headerSearchButton(u *ui) *gtk.Button {
	for _, e := range u.chatView.header {
		if e.id == msgSearchActionID {
			if b, ok := e.widget.(*gtk.Button); ok {
				return b
			}
		}
	}
	failf("no search header button")
	return nil
}

func TestSearchHeaderButtonTogglesPanel(t *testing.T) {
	fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		uiStep{"button", func(u *ui) bool {
			b := headerSearchButton(u)
			if !b.IsVisible() || b.TooltipText() != "Search messages" {
				failf("header button visible %v tooltip %q", b.IsVisible(), b.TooltipText())
			}
			b.Emit("clicked")
			return true
		}},
		uiStep{"panel open", func(u *ui) bool {
			p := searchPanelIn(u)
			if p == nil || u.panel.title.Text() != "Search messages" {
				failf("panel not open")
				return true
			}
			if w, _ := u.panel.root.SizeRequest(); w != msgSearchWidth {
				failf("width %d", w)
			}
			return p.field.IsFocus()
		}},
		uiStep{"toggle closes", func(u *ui) bool {
			headerSearchButton(u).Emit("clicked")
			if searchPanelIn(u) != nil || u.c.Host().SidePanelID() != "" {
				failf("second click did not close the panel")
			}
			// Not for the status list.
			u.chatView.updateHeader(model.Chat{ID: model.StatusBroadcastJID})
			if headerSearchButton(u).IsVisible() {
				failf("search shown for the status list")
			}
			u.chatView.updateHeader(model.Chat{ID: searchChat})
			return true
		}},
	)...)
}

func TestSearchCtrlF(t *testing.T) {
	fastSearch(t)
	if !slices.ContainsFunc(extensions.shortcuts, func(s Shortcut) bool { return s.ID == "message-search" && s.Trigger == "<Control>f" }) {
		t.Fatal("Ctrl+F not registered")
	}
	b := newSearchUIBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"no chat open", func(u *ui) bool {
			if messageSearchShortcut(u.c.Host()) {
				failf("Ctrl+F handled with no chat open")
			}
			return true
		}},
		stepSearchOpen(),
		uiStep{"focus again", func(u *ui) bool {
			p := searchPanelIn(u)
			u.chatView.input.focus()
			if !messageSearchShortcut(u.c.Host()) || searchPanelIn(u) != p {
				failf("second Ctrl+F replaced the panel")
			}
			return p.field.IsFocus()
		}},
		uiStep{"switch chat closes", func(u *ui) bool {
			u.sidebar.Select("bob@s.whatsapp.net")
			return u.chatView.ChatID() == "bob@s.whatsapp.net"
		}},
		uiStep{"closed", func(u *ui) bool {
			if searchPanelIn(u) != nil || msgSearchOf(u.c.Host()).panel != nil {
				failf("panel survived a chat switch")
			}
			// A backend without search: nothing opens.
			if openMessageSearch(nil, model.Chat{ID: "x"}) != nil {
				failf("opened without a host")
			}
			return true
		}},
	)...)
}

func TestSearchDebounceAndCancel(t *testing.T) {
	fastSearch(t)
	b := newSearchUIBackend()
	var gate chan struct{}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"type fast", func(u *ui) bool {
			p := searchPanelIn(u)
			for _, s := range []string{"m", "m2", "m24"} {
				p.field.SetText(s)
			}
			if !p.clear.IsVisible() {
				failf("clear button hidden")
			}
			return true
		}},
		stepType("m24", isSearchDone)[1],
		uiStep{"one search", func(u *ui) bool {
			q, n := b.lastQuery()
			if n != 1 || q.Term != "m24" || q.ChatID != searchChat {
				failf("searches %d last %q", n, q.Term)
			}
			if got := len(searchPanelIn(u).hits); got != 11 { // m24, m240..m249
				failf("hits %d", got)
			}
			gate = make(chan struct{})
			b.set(func(b *searchUIBackend) { b.gate = gate })
			searchPanelIn(u).field.SetText("m1")
			return true
		}},
		uiStep{"in flight", func(u *ui) bool {
			_, n := b.lastQuery()
			p := searchPanelIn(u)
			return n == 2 && p.state == searchBusy && p.status.Text() == "Searching…" && p.status.IsVisible()
		}},
		uiStep{"newer search", func(u *ui) bool { searchPanelIn(u).field.SetText("m12"); return true }},
		uiStep{"first cancelled", func(u *ui) bool {
			_, n := b.lastQuery()
			b.smu.Lock()
			c := b.cancelled
			b.smu.Unlock()
			return n == 3 && c == 1
		}},
		uiStep{"release", func(u *ui) bool { close(gate); return true }},
		uiStep{"results of the newer", func(u *ui) bool {
			p := searchPanelIn(u)
			return p.state == searchDone && len(p.hits) == 11 && p.hits[0].id == "al0129"
		}},
		uiStep{"clear", func(u *ui) bool {
			b.set(func(b *searchUIBackend) { b.gate = nil })
			p := searchPanelIn(u)
			p.clear.Emit("clicked")
			if p.field.Text() != "" || p.clear.IsVisible() {
				failf("clear left %q", p.field.Text())
			}
			return true
		}},
		uiStep{"idle", func(u *ui) bool {
			p := searchPanelIn(u)
			return p.state == searchIdle && len(p.rows) == 0 && !p.status.IsVisible() && !p.results.IsVisible()
		}},
	)...)
}

func TestSearchResultsAndCapFooter(t *testing.T) {
	said := fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("M", isSearchDone), // case-insensitive: every message
		uiStep{"capped", func(u *ui) bool {
			p := searchPanelIn(u)
			if len(p.rows) != model.MaxSearchResults || p.hits[0].id != "al0249" || p.hits[0].snippet != "m249" {
				failf("rows %d first %+v", len(p.rows), p.hits[0])
			}
			if !p.footer.IsVisible() || !strings.Contains(p.footer.Text(), "first 100 results") || p.status.IsVisible() {
				failf("footer %q visible %v", p.footer.Text(), p.footer.IsVisible())
			}
			if len(*said) == 0 || (*said)[len(*said)-1] != "100 results" {
				failf("announced %v", *said)
			}
			if p.hits[0].when == "" {
				failf("no time")
			}
			return true
		}},
		stepType("m7", isSearchDone),
		uiStep{"uncapped", func(u *ui) bool {
			p := searchPanelIn(u)
			if len(p.rows) != 11 || p.footer.IsVisible() {
				failf("rows %d footer %v", len(p.rows), p.footer.IsVisible())
			}
			// Down in the field moves to the first result.
			if !p.fieldKey(0xff54, 0, 0) { // GDK_KEY_Down
				failf("Down not handled")
			}
			if p.fieldKey(0xff52, 0, 0) { // GDK_KEY_Up
				failf("Up handled")
			}
			return p.rows[0].HasFocus() || p.rows[0].IsFocus()
		}},
	)...)
}

func TestSearchGroupMentionNameResolution(t *testing.T) {
	fastSearch(t)
	const (
		groupA = "120363025550050100@g.us"
		groupB = "120363025550050200@g.us"
	)
	b := newSearchMentionBackend()
	b.setGroupName(func(_ context.Context, jid string) (string, error) {
		if jid == groupB {
			return "", errors.New("offline")
		}
		return "Family", nil
	})
	b.setGroupDetails(func(_ context.Context, jid string) (model.GroupInfo, error) {
		if jid == groupB {
			return model.GroupInfo{JID: jid, Name: "Neighbors"}, nil
		}
		return model.GroupInfo{}, model.ErrNotFound
	})
	mention := func(group string) (string, []model.Entity) {
		text := "@" + strings.Split(group, "@")[0] + " groupneedle"
		return text, []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: len(strings.Split(text, " ")[0]), Data: group}}
	}
	textA, entsA := mention(groupA)
	textB, entsB := mention(groupB)
	b.mu.Lock()
	b.msgs[searchChat] = append(b.msgs[searchChat],
		model.Message{ID: "gm1", ChatID: searchChat, SenderID: searchChat, SenderName: "Alice",
			Kind: model.KindText, Text: textA, Entities: entsA, At: extT0.Add(2 * time.Minute), Status: model.StatusRead},
		model.Message{ID: "gm2", ChatID: searchChat, SenderID: searchChat, SenderName: "Alice",
			Kind: model.KindText, Text: textB, Entities: entsB, At: extT0.Add(time.Minute), Status: model.StatusRead},
	)
	b.mu.Unlock()

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("groupneedle", isSearchDone),
		uiStep{"resolved group mention snippets", func(u *ui) bool {
			p := searchPanelIn(u)
			if len(p.hits) != 2 {
				failf("hits = %+v", p.hits)
				return true
			}
			if p.hits[0].id != "gm2" || p.hits[0].snippet != "@Neighbors groupneedle" {
				failf("group details hit = %+v", p.hits[0])
			}
			if p.hits[1].id != "gm1" || p.hits[1].snippet != "@Family groupneedle" {
				failf("group namer hit = %+v", p.hits[1])
			}
			return true
		}},
		uiStep{"group lookup chain", func(u *ui) bool {
			want := []string{"group " + groupB, "details " + groupB, "group " + groupA}
			if got := b.callList(); !slices.Equal(got, want) {
				failf("lookups %v, want %v", got, want)
			}
			return true
		}},
	)...)
}

func TestSearchNoResultsAndError(t *testing.T) {
	said := fastSearch(t)
	b := newSearchUIBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("zzz", isSearchDone),
		uiStep{"none", func(u *ui) bool {
			p := searchPanelIn(u)
			if p.status.Text() != "No messages found" || !p.status.IsVisible() || p.results.IsVisible() {
				failf("status %q", p.status.Text())
			}
			if (*said)[len(*said)-1] != "No messages found" {
				failf("announced %v", *said)
			}
			b.set(func(b *searchUIBackend) { b.err = errors.New("disk") })
			return true
		}},
		stepType("m1", isSearchFailed),
		uiStep{"failed", func(u *ui) bool {
			p := searchPanelIn(u)
			if p.status.Text() != "Search failed. Try again." || len(p.rows) != 0 {
				failf("status %q rows %d", p.status.Text(), len(p.rows))
			}
			return true
		}},
	)...)
}

func TestSearchResultJumps(t *testing.T) {
	fastSearch(t)
	overlaid := false
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		stepType("m10", isSearchDone),
		uiStep{"activate the oldest hit", func(u *ui) bool {
			p := searchPanelIn(u)
			overlaid = u.panel.overlaid()
			last := p.rows[len(p.rows)-1]
			if p.hits[len(p.hits)-1].id != "al0010" {
				failf("oldest hit %s", p.hits[len(p.hits)-1].id)
			}
			last.Activate()
			return true
		}},
		uiStep{"window shown", func(u *ui) bool {
			return u.chatView.Detached() && u.chatView.Highlighted() == "m_al0010"
		}},
		uiStep{"panel closes only when it covered the chat", func(u *ui) bool {
			if open := searchPanelIn(u) != nil; open == overlaid {
				failf("panel open %v after a jump, overlaid %v", open, overlaid)
			}
			// A message that cannot be shown toasts.
			showWindowOrToast(u.c.Host(), searchChat, "missing")
			return true
		}},
		uiStep{"toast", func(u *ui) bool { return u.toastLabel.Text() == "Could not open that message" }},
		uiStep{"superseded jumps do not toast", func(u *ui) bool {
			u.toastLabel.SetText("")
			h := u.c.Host()
			showWindowOrToast(h, searchChat, "missing")
			h.JumpToMessage(searchChat, "al0249", nil)
			showWindowOrToast(h, "bob@s.whatsapp.net", "x") // not the open chat: ignored
			return true
		}},
		uiStep{"settle", func(u *ui) bool { pumpFor(100 * time.Millisecond); return true }},
		uiStep{"no toast", func(u *ui) bool {
			if u.toastLabel.Text() != "" {
				failf("toast %q for a superseded jump", u.toastLabel.Text())
			}
			return true
		}},
	)...)
}

// Sending, or Return to latest, while a search result's window loads
// cancels that jump without the "Could not open that message" toast.
func TestSearchJumpSupersededByUserNoToast(t *testing.T) {
	fastSearch(t)
	b := newSearchUIBackend()
	var gate chan struct{}
	var act string
	acts := []string{"send", "return"}
	// ready is the open panel showing the hits for "m10" (opened and typed
	// first when needed).
	ready := func(u *ui) *msgSearchPanel {
		p := searchPanelIn(u)
		switch {
		case p == nil:
			messageSearchShortcut(u.c.Host())
			return nil
		case p.field.Text() != "m10":
			p.field.SetText("m10")
			return nil
		case p.state != searchDone || len(p.rows) == 0:
			return nil
		}
		return p
	}
	loop := []uiStep{
		{"window around the oldest hit", func(u *ui) bool {
			p := ready(u)
			if p == nil {
				return false
			}
			act, acts = acts[0], acts[1:]
			p.rows[len(p.rows)-1].Activate() // al0010
			return true
		}},
		{"detached", func(u *ui) bool { return u.chatView.Detached() && u.chatView.Highlighted() == "m_al0010" }},
		{"another hit loads", func(u *ui) bool {
			p := ready(u)
			if p == nil {
				return false
			}
			gate = make(chan struct{})
			b.set(func(b *searchUIBackend) { b.aroundGate = gate })
			u.toastLabel.SetText("")
			p.rows[0].Activate() // al0109: not in the window
			if act == "send" {
				u.chatView.ctl.send("hi")
			} else {
				u.chatView.latest.Activate()
			}
			close(gate)
			b.set(func(b *searchUIBackend) { b.aroundGate = nil })
			return true
		}},
		{"back at the newest", func(u *ui) bool { return !u.chatView.Detached() && u.chatView.ctl.loaded }},
		{"settle", func(u *ui) bool { pumpFor(150 * time.Millisecond); return true }},
		{"no toast", func(u *ui) bool {
			if u.toastLabel.Text() != "" {
				failf("%s: toast %q for a jump the user superseded", act, u.toastLabel.Text())
			}
			return true
		}},
	}
	runUISteps(t, b, Options{}, steps(stepLoaded, stepOpen(searchChat), loop, loop)...)
}

func TestSenderPickerFilterAndSelect(t *testing.T) {
	fastSearch(t)
	stubPopups(t)
	b := newSearchUIBackend()
	var sp *senderPicker
	rowLabels := func() []string {
		var out []string
		for _, it := range sp.items {
			if it.anyone {
				out = append(out, "Anyone")
			} else {
				out = append(out, view.SearchSenderLabel(it.s))
			}
		}
		return out
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"open picker", func(u *ui) bool {
			p := searchPanelIn(u)
			p.senderBtn.Emit("clicked")
			sp = p.senders
			return sp.pop != nil
		}},
		uiStep{"senders", func(u *ui) bool { return sp.loaded }},
		uiStep{"rows", func(u *ui) bool {
			if got := rowLabels(); !slices.Equal(got, []string{"Anyone", "You", "Alice"}) {
				failf("rows %v", got)
			}
			if sp.more.Visible() || sp.note.Visible() {
				failf("notes shown")
			}
			sp.field.SetText("ALI")
			if got := rowLabels(); !slices.Equal(got, []string{"Alice"}) {
				failf("filtered %v", got)
			}
			sp.field.SetText("nobody")
			if len(sp.rows) != 0 || sp.note.Text() != "No people found" {
				failf("no match: %d rows, note %q", len(sp.rows), sp.note.Text())
			}
			sp.field.SetText("ali")
			sp.field.Emit("activate") // Enter picks the first row
			return true
		}},
		uiStep{"filtered search", func(u *ui) bool {
			p := searchPanelIn(u)
			q, _ := b.lastQuery()
			if !p.filters.hasSender || p.filters.sender.JID != searchChat || q.Sender != searchChat {
				return false
			}
			if !p.senderChip.IsVisible() || p.senderText.Text() != "From Alice" || !p.senderBtn.HasCSSClass("active") {
				failf("chip %q", p.senderText.Text())
			}
			return p.state == searchDone && len(p.hits) == model.MaxSearchResults
		}},
		uiStep{"anyone", func(u *ui) bool {
			p := searchPanelIn(u)
			p.senders.open()
			if !slices.Equal(rowLabels(), []string{"Anyone", "You", "Alice"}) {
				failf("reopened rows %v", rowLabels())
			}
			sp.rows[0].Activate()
			return !p.filters.hasSender && !p.chips.IsVisible()
		}},
		uiStep{"chip clear", func(u *ui) bool {
			p := searchPanelIn(u)
			p.senders.open()
			sp.rows[2].Activate() // Alice
			if !p.senderChip.IsVisible() {
				failf("no chip")
			}
			p.clearSender()
			if p.filters.hasSender || p.senderChip.IsVisible() {
				failf("chip not cleared")
			}
			return true
		}},
		uiStep{"many senders", func(u *ui) bool {
			p := searchPanelIn(u)
			var many []model.SearchSender
			for i := range 45 {
				many = append(many, model.SearchSender{JID: fmt.Sprintf("9100%02d@s.whatsapp.net", i), Name: fmt.Sprintf("Person %02d", i)})
			}
			sp.senders = many
			p.senders.open()
			if len(sp.rows) != view.MaxSenderRows+1 || !sp.more.Visible() {
				failf("rows %d more %v", len(sp.rows), sp.more.Visible())
			}
			return true
		}},
	)...)
}

// Rows the people search drops (re-rendering) are freed with every widget
// in them: the avatars' Go handlers no longer keep those alive
// (gobject_release.go), nor does the rows slice's backing array.
func TestSenderPickerDroppedRowsFreed(t *testing.T) {
	fastSearch(t)
	stubPopups(t)
	b := newSearchUIBackend()
	var sp *senderPicker
	var freed atomic.Int32
	watched, polls := 0, 0
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"open picker", func(u *ui) bool {
			p := searchPanelIn(u)
			p.senderBtn.Emit("clicked")
			sp = p.senders
			return sp.pop != nil
		}},
		uiStep{"rows", func(u *ui) bool { return sp.loaded && len(sp.rows) == 3 }},
		uiStep{"drop them", func(u *ui) bool {
			pumpFor(100 * time.Millisecond) // avatars bound
			for _, r := range sp.rows {
				watched += watchTree(r, &freed) // the avatars too
			}
			sp.field.SetText("nobody")
			if len(sp.rows) != 0 {
				failf("rows %d", len(sp.rows))
			}
			return true
		}},
		uiStep{"freed", func(u *ui) bool {
			runtime.GC()
			if polls++; polls > 200 {
				failf("dropped sender rows kept: %d of %d freed", freed.Load(), watched)
			}
			return int(freed.Load()) == watched
		}},
	)...)
}

func TestSenderPickerLoadFailure(t *testing.T) {
	fastSearch(t)
	stubPopups(t)
	b := newSearchUIBackend()
	b.senderErr = errors.New("disk")
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"open", func(u *ui) bool { searchPanelIn(u).senderBtn.Emit("clicked"); return true }},
		uiStep{"failure note", func(u *ui) bool {
			sp := searchPanelIn(u).senders
			return !sp.loading && sp.note.Text() == "Could not load people"
		}},
		uiStep{"retry on reopen", func(u *ui) bool {
			b.set(func(b *searchUIBackend) { b.senderErr = nil })
			searchPanelIn(u).senders.open()
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return searchPanelIn(u).senders.loaded }},
	)...)
}

func TestDateRangeRules(t *testing.T) {
	fastSearch(t)
	stubPopups(t)
	b := newSearchUIBackend()
	today := view.DateOf(time.Now())
	day := func(back int) view.CivilDate { return view.DateOf(time.Now().AddDate(0, 0, -back)) }
	pick := func(dp *datePicker, d view.CivilDate) {
		dp.cal.SelectDay(glib.NewDateTimeLocal(d.Year, int(d.Month), d.Day, 12, 0, 0))
	}
	var dp *datePicker
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"open", func(u *ui) bool {
			p := searchPanelIn(u)
			p.dateBtn.Emit("clicked")
			dp = p.dates
			if dp.pop == nil || dp.mode != pickFrom || !dp.fromBtn.Active() || dp.calendarDay() != today {
				failf("opened mode %v day %v", dp.mode, dp.calendarDay())
			}
			if dp.fromVal.Text() != "Any date" || dp.throughVal.Text() != "Any date" {
				failf("end labels %q %q", dp.fromVal.Text(), dp.throughVal.Text())
			}
			return true
		}},
		uiStep{"future refused", func(u *ui) bool {
			pick(dp, view.DateOf(time.Now().AddDate(0, 0, 1)))
			p := searchPanelIn(u)
			if !p.filters.from.IsZero() || dp.calendarDay() != today {
				failf("future day accepted: %v, shown %v", p.filters.from, dp.calendarDay())
			}
			return true
		}},
		uiStep{"start", func(u *ui) bool {
			pick(dp, day(10))
			p := searchPanelIn(u)
			if p.filters.from != day(10) || dp.mode != pickThrough || !dp.throughBtn.Active() {
				failf("start %v mode %v", p.filters.from, dp.mode)
			}
			if dp.fromVal.Text() != day(10).String() || !p.dateChip.IsVisible() || !p.dateBtn.HasCSSClass("active") {
				failf("start label %q chip %v", dp.fromVal.Text(), p.dateChip.IsVisible())
			}
			if !dp.cal.DayIsMarked(uint(day(10).Day)) {
				failf("start not marked")
			}
			return true
		}},
		uiStep{"start searched", func(u *ui) bool {
			q, _ := b.lastQuery()
			return !q.From.IsZero() && q.Before.IsZero()
		}},
		uiStep{"end before start refused", func(u *ui) bool {
			pick(dp, day(12))
			p := searchPanelIn(u)
			if !p.filters.through.IsZero() || dp.calendarDay() != day(10) {
				failf("early end accepted %v, shown %v", p.filters.through, dp.calendarDay())
			}
			return true
		}},
		uiStep{"end", func(u *ui) bool {
			pick(dp, day(5))
			p := searchPanelIn(u)
			if p.filters.through != day(5) || p.dateText.Text() != view.DateRangeLabel(day(10), day(5)) {
				failf("end %v chip %q", p.filters.through, p.dateText.Text())
			}
			if !dp.cal.DayIsMarked(uint(day(5).Day)) {
				failf("end not marked")
			}
			return true
		}},
		uiStep{"range searched", func(u *ui) bool {
			q, _ := b.lastQuery()
			return !q.From.IsZero() && !q.Before.IsZero()
		}},
		uiStep{"switch ends", func(u *ui) bool {
			dp.fromBtn.SetActive(true)
			if dp.mode != pickFrom || dp.calendarDay() != day(10) {
				failf("from toggle: mode %v day %v", dp.mode, dp.calendarDay())
			}
			dp.cal.Emit("next-month")
			dp.cal.Emit("prev-month")
			return true
		}},
		uiStep{"clear", func(u *ui) bool {
			p := searchPanelIn(u)
			gtkClick(t, dp.pop, "Clear dates")
			if !p.filters.from.IsZero() || !p.filters.through.IsZero() || p.dateChip.IsVisible() || p.chips.IsVisible() {
				failf("clear left %v %v", p.filters.from, p.filters.through)
			}
			if dp.fromVal.Text() != "Any date" || dp.cal.DayIsMarked(uint(day(10).Day)) {
				failf("cleared picker %q", dp.fromVal.Text())
			}
			gtkClick(t, dp.pop, "Done")
			// The chip's clear works too.
			pick(dp, day(3))
			p.clearDates()
			return p.filters.from.IsZero()
		}},
	)...)
}

// gtkClick clicks the button labelled label inside root.
func gtkClick(t *testing.T, root gtk.Widgetter, label string) {
	var found *gtk.Button
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		if found != nil || w == nil {
			return
		}
		if b, ok := w.(*gtk.Button); ok && b.Label() == label && b.Sensitive() {
			found = b
			return
		}
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(c)
		}
	}
	walk(root)
	if found == nil {
		failf("no button %q", label)
		return
	}
	found.Emit("clicked")
}

// Closing the search panel with the focus in it (Escape, ×, the header
// toggle) gives the focus to the composer, not to nothing.
func TestSearchPanelCloseKeepsKeyboardFocus(t *testing.T) {
	fastSearch(t)
	composer := func(u *ui) bool {
		f := u.window.Focus()
		return f != nil && sameObject(f, u.chatView.input.view)
	}
	closeWith := func(name string, close func(u *ui)) []uiStep {
		return []uiStep{
			{"open for " + name, func(u *ui) bool {
				if searchPanelIn(u) == nil && !messageSearchShortcut(u.c.Host()) {
					return false
				}
				return searchPanelIn(u).field.IsFocus()
			}},
			{name, func(u *ui) bool { close(u); return true }},
			{"composer focused after " + name, func(u *ui) bool { return searchPanelIn(u) == nil && composer(u) }},
		}
	}
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		closeWith("escape", func(u *ui) {
			if !u.escape() {
				failf("Escape closed nothing")
			}
		}),
		closeWith("close button", func(u *ui) {
			header := gtk.BaseWidget(u.panel.root.FirstChild())
			if !gtk.BaseWidget(header.FirstChild()).Activate() {
				failf("no close button")
			}
		}),
		closeWith("header toggle", func(u *ui) { headerSearchButton(u).Emit("clicked") }),
	)...)
}

func TestSearchEscapeOrder(t *testing.T) {
	fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		uiStep{"reply", func(u *ui) bool {
			h := u.c.Host()
			m, _ := h.Message(searchChat, aliceLast)
			startReply(h, model.Chat{ID: searchChat, Name: "Alice"}, m)
			return replyBarOf(h).active()
		}},
		uiStep{"search", func(u *ui) bool { return messageSearchShortcut(u.c.Host()) }},
		uiStep{"escape closes the panel first", func(u *ui) bool {
			if !u.escape() || searchPanelIn(u) != nil {
				failf("Escape did not close the panel")
			}
			if !replyBarOf(u.c.Host()).active() {
				failf("Escape cancelled the reply while the panel was open")
			}
			return true
		}},
	)...)
}

// TestSearchEscapeRealKeys sends real Escapes through Hyprland: the
// sender popover closes first, then the panel; the reply stays.
func TestSearchEscapeRealKeys(t *testing.T) {
	if os.Getenv("W4L_REAL_KEYS") != "1" {
		t.Skip("set W4L_REAL_KEYS=1 to send real keys through Hyprland")
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") == "" {
		t.Skip("not on Hyprland")
	}
	if _, err := exec.LookPath("hyprctl"); err != nil {
		t.Skip("no hyprctl")
	}
	fastSearch(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		uiStep{"reply", func(u *ui) bool {
			h := u.c.Host()
			m, _ := h.Message(searchChat, aliceLast)
			startReply(h, model.Chat{ID: searchChat, Name: "Alice"}, m)
			return messageSearchShortcut(h)
		}},
		uiStep{"picker", func(u *ui) bool { searchPanelIn(u).senders.open(); return true }},
		uiStep{"picker shown", func(u *ui) bool {
			sp := searchPanelIn(u).senders
			if sp.pop.Mapped() {
				hyprKey(t.Context(), u.app.ApplicationID(), "Escape")
				return true
			}
			return false
		}},
		uiStep{"picker closed, panel open", func(u *ui) bool {
			p := searchPanelIn(u)
			if p == nil {
				failf("Escape in the popover closed the panel")
				return true
			}
			if p.senders.pop.IsVisible() {
				return false
			}
			p.field.GrabFocus()
			hyprKey(t.Context(), u.app.ApplicationID(), "Escape")
			return true
		}},
		uiStep{"panel closed", func(u *ui) bool { return searchPanelIn(u) == nil }},
		uiStep{"reply kept", func(u *ui) bool {
			if !replyBarOf(u.c.Host()).active() {
				failf("reply cancelled")
			}
			return true
		}},
	)...)
}

func TestSearchA11yRolesAndNames(t *testing.T) {
	fastSearch(t)
	probe := newATSPIProbe(t)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"roles", func(u *ui) bool {
			p := searchPanelIn(u)
			if p.field.AccessibleRole() != gtk.AccessibleRoleSearchBox || !gtk.TestAccessibleHasProperty(p.field, gtk.AccessiblePropertyLabel) {
				failf("field role %v", p.field.AccessibleRole())
			}
			if p.status.AccessibleRole() != gtk.AccessibleRoleStatus {
				failf("status role %v", p.status.AccessibleRole())
			}
			for _, b := range []*gtk.Button{p.dateBtn, p.senderBtn, p.clear} {
				if !gtk.TestAccessibleHasProperty(b, gtk.AccessiblePropertyLabel) || b.TooltipText() == "" {
					failf("unnamed button %q", b.TooltipText())
				}
			}
			return true
		}},
		stepATSPI(probe, "search entry", func() []string { return []string{"entry", "Search in chat"} }, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("editable") || !r.has("focusable") {
				failf("search entry %+v", r)
			}
		}),
		stepATSPI(probe, "sender button", func() []string { return []string{"exact", "Filter by sender", "button"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("sender filter button not found")
			}
		}),
		stepType("m24", isSearchDone),
		stepATSPI(probe, "result row", func() []string { return []string{"state", "m249", "list item"} }, func(u *ui, r atspiReply) {
			if !r.Found || !strings.Contains(r.Name, "m249") {
				failf("result row %+v", r)
			}
		}),
		uiStep{"activate oldest", func(u *ui) bool { p := searchPanelIn(u); p.rows[len(p.rows)-1].Activate(); return true }},
		uiStep{"detached", func(u *ui) bool { return u.chatView.Detached() && u.chatView.LatestVisible() }},
		stepATSPI(probe, "return button", func() []string { return []string{"exact", "Return to latest messages", "button"} }, func(u *ui, r atspiReply) {
			if !r.Found {
				failf("return-to-latest button not found")
			}
		}),
	)...)
}

func TestSearchPanelReleasedOnClose(t *testing.T) {
	fastSearch(t)
	popped := stubPopups(t)
	var rootFreed, panelFreed atomic.Int32
	polls := 0
	b := newSearchUIBackend()
	var p *msgSearchPanel
	var tops uint
	var gate chan struct{}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		uiStep{"count windows", func(u *ui) bool { tops = gtk.WindowGetToplevels().NItems(); return true }},
		uiStep{"open everything", func(u *ui) bool {
			if !messageSearchShortcut(u.c.Host()) {
				return false
			}
			p = searchPanelIn(u)
			p.senders.open()
			p.dates.open()
			gate = make(chan struct{})
			b.set(func(b *searchUIBackend) { b.gate = gate })
			p.field.SetText("m1")
			return true
		}},
		uiStep{"search in flight", func(u *ui) bool { _, n := b.lastQuery(); return n > 0 && p.state == searchBusy }},
		uiStep{"typing pending", func(u *ui) bool { p.field.SetText("m12"); return p.debounce != nil }},
		uiStep{"close", func(u *ui) bool { u.c.Host().CloseSidePanel(msgSearchPanelID); return true }},
		uiStep{"released", func(u *ui) bool {
			if !p.closed || p.ctx.Err() == nil || p.debounce != nil || p.running != nil {
				failf("work left: closed %v ctx %v debounce %v", p.closed, p.ctx.Err(), p.debounce != nil)
			}
			if p.senders.pop != nil || p.dates.pop != nil || msgSearchOf(u.c.Host()).panel != nil {
				failf("popovers or panel kept")
			}
			b.smu.Lock()
			c := b.cancelled
			b.smu.Unlock()
			return c == 1
		}},
		uiStep{"no late work", func(u *ui) bool {
			close(gate)
			pumpFor(100 * time.Millisecond)
			_, n := b.lastQuery()
			if n != 1 {
				failf("the pending debounced search ran after close (%d searches)", n)
			}
			if got := gtk.WindowGetToplevels().NItems(); got != tops {
				failf("toplevels %d → %d", tops, got)
			}
			// Late calls on a closed panel are no-ops.
			p.search()
			p.termChanged()
			p.senders.open()
			p.dates.open()
			p.close()
			if n2 := p.searches; n2 != 1 {
				failf("searched after close (%d)", n2)
			}
			// Nothing keeps the dropped panel alive: its widgets and the Go
			// panel are freed.
			watchFinalize(p.root, &rootFreed)
			runtime.AddCleanup(p, func(int) { panelFreed.Add(1) }, 0)
			p, *popped = nil, nil
			return true
		}},
		uiStep{"panel freed", func(u *ui) bool {
			runtime.GC()
			if polls++; polls > 200 {
				failf("dropped panel kept: root freed %d, panel collected %d", rootFreed.Load(), panelFreed.Load())
			}
			return rootFreed.Load() == 1 && panelFreed.Load() == 1
		}},
	)...)
}

func TestSearchPanelEdgeCases(t *testing.T) {
	fastSearch(t)
	stubPopups(t)
	runUISteps(t, newExtBackend(), Options{}, steps(
		stepLoaded,
		stepOpen(searchChat),
		uiStep{"no search backend", func(u *ui) bool {
			if messageSearchShortcut(u.c.Host()) || searchPanelIn(u) != nil {
				failf("search opened on a backend that cannot search")
			}
			if openSearchPanel(nil) != nil {
				failf("panel of a nil host")
			}
			return true
		}},
	)...)
	runUISteps(t, newSearchUIBackend(), Options{}, steps(
		stepLoaded,
		stepSearchOpen(),
		uiStep{"chips reopen pickers", func(u *ui) bool {
			p := searchPanelIn(u)
			p.filters.hasSender, p.filters.sender = true, model.SearchSender{JID: model.SenderSelf, Self: true}
			p.filters.from = view.DateOf(time.Now())
			p.filtersChanged()
			if p.senderText.Text() != "From You" {
				failf("self chip %q", p.senderText.Text())
			}
			gtkClick(t, p.senderChip, "") // the chip body (a label child, no button label)
			gtkClick(t, p.dateChip, "")
			if p.senders.pop == nil || p.dates.pop == nil {
				failf("chip did not open its picker")
			}
			// Loading note while the senders are on their way.
			p.senders.loaded, p.senders.loading = false, true
			p.senders.render()
			if p.senders.note.Text() != "Loading…" {
				failf("note %q", p.senders.note.Text())
			}
			// Out-of-range activations are ignored.
			p.rowActivated(gtk.NewListBoxRow())
			p.senders.activated(gtk.NewListBoxRow())
			// The real announcement reaches GTK without crashing.
			announceC(p.status, "1 result")
			// Revealing then pinning stops the reveal's centring.
			v := u.chatView
			v.reveal("m_" + aliceLast)
			v.pinToBottom()
			if v.revealTick != 0 {
				failf("reveal centring kept running under a pin")
			}
			return true
		}},
		uiStep{"late sender results after close", func(u *ui) bool {
			p := searchPanelIn(u)
			sp, dp := p.senders, p.dates
			u.c.Host().CloseSidePanel(msgSearchPanelID)
			sp.loadedSenders(nil, nil)
			sp.render()
			dp.mark()
			dp.sync()
			return true
		}},
	)...)
}
