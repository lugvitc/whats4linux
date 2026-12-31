// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// pillOf is the reactions part of a lone row (created on first bind).
func pillOf(w *timelineRow) *reactionsPart {
	if w.parts == nil || w.parts.slots[SlotOverhang] == nil {
		return nil
	}
	p, _ := w.parts.slots[SlotOverhang].parts[reactionsPartID].(*reactionsPart)
	return p
}

// pillTexts is what the pill shows (visible items, then "+N").
func pillTexts(p *reactionsPart) []string {
	var out []string
	for _, l := range p.labels {
		if l.Visible() {
			out = append(out, l.Text())
		}
	}
	if p.more.Visible() {
		out = append(out, p.more.Text())
	}
	return out
}

func pillShown(w *timelineRow) bool {
	p := pillOf(w)
	return p != nil && gtk.BaseWidget(p.Root()).Visible() && w.parts.box(SlotOverhang).Visible()
}

func TestReactionPillBind(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerReactionPills()
	c := testRowContext()
	w := newTimelineRow(c)
	if w.parts.box(SlotOverhang) == nil {
		t.Fatal("no overhang slot")
	}
	in := model.Message{ID: "1", ChatID: "c", SenderID: rtAlice, Kind: model.KindText, Text: "hi",
		Reactions: rset(rr(rtAlice, "👍"), rr(rtBob, "❤️"), mine(rtSelf, "👍"))}
	w.bind(msgRow(in), false)
	p := pillOf(w)
	if p == nil || !pillShown(w) {
		t.Fatal("pill not shown")
	}
	if got := pillTexts(p); !slices.Equal(got, []string{"👍 2", "❤️"}) {
		t.Fatalf("pill %v", got)
	}
	if got := p.a11y; got != "3 reactions: 👍 2, ❤️ 1" {
		t.Fatalf("accessible label %q", got)
	}
	if p.btn.HAlign() != gtk.AlignStart || p.btn.MarginStart() != bubbleMargin+pillInset {
		t.Fatalf("received direct placement %v %d", p.btn.HAlign(), p.btn.MarginStart())
	}
	if p.labels[0].Attributes() == nil || p.labels[1].Attributes() != nil {
		t.Fatal("count styling")
	}
	labels := slices.Clone(p.labels)

	// Our own bubble: end-aligned. Equal texts are not relabelled.
	out := in
	out.ID, out.FromMe, out.SenderID = "2", true, rtSelf
	out.Reactions = rset(rr(rtAlice, "👍"), rr(rtBob, "❤️"), mine(rtSelf, "👍"))
	w.bind(msgRow(out), false)
	if p.btn.HAlign() != gtk.AlignEnd || p.btn.MarginEnd() != bubbleMargin+pillInset {
		t.Fatalf("own placement %v %d", p.btn.HAlign(), p.btn.MarginEnd())
	}
	if !slices.Equal(p.labels, labels) || len(p.labels) != 2 {
		t.Fatal("labels recreated")
	}

	// Group received: past the avatar gap.
	grp := model.Chat{ID: "g@g.us", Kind: model.ChatGroup}
	w.chat = func() model.Chat { return grp }
	w.bind(msgRow(in), true)
	if p.btn.HAlign() != gtk.AlignStart || p.btn.MarginStart() != senderBubbleGap+pillInset {
		t.Fatalf("group placement %d", p.btn.MarginStart())
	}
	w.chat = nil

	// Many emoji kinds overflow into "+N".
	var many []model.Reaction
	for i := 0; i < 9; i++ {
		many = append(many, rr(fmt.Sprintf("%d@s.whatsapp.net", i), string(rune('😀'+i))))
	}
	over := in
	over.ID, over.Reactions = "3", rset(many...)
	w.bind(msgRow(over), false)
	if got := pillTexts(p); len(got) != pillMaxKinds || got[len(got)-1] != "+6" {
		t.Fatalf("overflow %v", got)
	}

	// Recycled to a message without reactions (or an empty set): hidden.
	plain := in
	plain.ID, plain.Reactions = "4", nil
	w.bind(msgRow(plain), false)
	if pillShown(w) {
		t.Fatal("pill shown without reactions")
	}
	empty := in
	empty.ID, empty.Reactions = "5", &model.ReactionSet{}
	w.bind(msgRow(empty), false)
	if pillShown(w) {
		t.Fatal("pill shown for an empty set")
	}
	// Back with reactions, then deleted: hidden.
	w.bind(msgRow(in), false)
	if !pillShown(w) || !slices.Equal(pillTexts(p), []string{"👍 2", "❤️"}) {
		t.Fatal("pill not back")
	}
	del := in
	del.Deleted = true
	w.bind(msgRow(del), false)
	if pillShown(w) {
		t.Fatal("pill on a deleted message")
	}

	// Dark theme binds the same way (CSS restyles it).
	c.Dark = func() bool { return true }
	w.bind(msgRow(in), false)
	if !pillShown(w) {
		t.Fatal("dark pill hidden")
	}
	// Clicking without a backend message still opens nothing harmful.
	p.ok = false
	p.activate()
	if openDetails(c.host()) != nil {
		t.Fatal("opened while unbound")
	}
	w.release()
}

func TestReactionEventUpdates(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend(), gate: make(chan struct{})}
	ev := func(sender, emoji string) model.Event {
		return model.Event{Type: model.EventReaction, ChatID: reactChat, MessageIDs: []string{reactMsg}, SenderID: sender, Emoji: emoji}
	}
	set := func(u *ui) *model.ReactionSet {
		m, _ := u.c.Host().Message(reactChat, reactMsg)
		return m.Reactions
	}
	pill := func(u *ui) []string {
		w := u.chatView.bound[reactKeyB]
		if w == nil || !pillShown(w) {
			return nil
		}
		return pillTexts(pillOf(w))
	}
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	var before *model.ReactionSet
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"add", func(u *ui) bool {
			dispatchEvent(extensions, u.c.Host(), ev(rtAlice, "👍"))
			return true
		}},
		uiStep{"pill shows", func(u *ui) bool { return slices.Equal(pill(u), []string{"👍"}) }},
		uiStep{"replace and add", func(u *ui) bool {
			h := u.c.Host()
			dispatchEvent(extensions, h, ev(rtAlice, "❤️"))
			dispatchEvent(extensions, h, ev(rtBob, "❤️"))
			if s := set(u); len(s.Items) != 2 || s.Items[0].Emoji != "❤️" {
				failf("replace: %v", s.Items)
			}
			return true
		}},
		uiStep{"pill relabels", func(u *ui) bool { return slices.Equal(pill(u), []string{"❤️ 2"}) }},
		uiStep{"ignored events", func(u *ui) bool {
			h := u.c.Host()
			before = set(u)
			dispatchEvent(extensions, h, ev(rtCy, ""))                      // removing an absent reaction
			dispatchEvent(extensions, h, ev(rtAlice, "❤️"))                 // the same again
			dispatchEvent(extensions, h, ev("", "👍"))                       // no sender
			dispatchEvent(extensions, h, ev(rtCy, "\xff"))                  // malformed
			dispatchEvent(extensions, h, ev(rtCy, strings.Repeat("😀", 30))) // oversized
			dispatchEvent(extensions, h, model.Event{Type: model.EventReaction, ChatID: reactChat, SenderID: rtCy, Emoji: "👍"})
			dispatchEvent(extensions, h, model.Event{Type: model.EventReaction, ChatID: reactChat, MessageIDs: []string{"nope"}, SenderID: rtCy, Emoji: "👍"})
			dispatchEvent(extensions, h, model.Event{Type: model.EventReaction, ChatID: "other@s.whatsapp.net", MessageIDs: []string{reactMsg}, SenderID: rtCy, Emoji: "👍"})
			if set(u) != before {
				failf("a no-op event replaced the set")
			}
			return true
		}},
		uiStep{"ordering: an older event never wins", func(u *ui) bool {
			h := u.c.Host()
			e := ev(rtCy, "🙏")
			e.At = t0.Add(time.Minute)
			dispatchEvent(extensions, h, e)
			old := ev(rtCy, "😂")
			old.At = t0
			dispatchEvent(extensions, h, old)
			s := set(u)
			if len(s.Items) != 3 || s.Items[2].Emoji != "🙏" {
				failf("older event applied: %v", s.Items)
			}
			// Same sender from another device, older: still ignored.
			old.SenderID = "cy:4@s.whatsapp.net"
			dispatchEvent(extensions, h, old)
			if set(u).Items[2].Emoji != "🙏" {
				failf("older device event applied")
			}
			dispatchEvent(extensions, h, ev(rtCy, "")) // no time: applied
			if len(set(u).Items) != 2 {
				failf("timeless removal ignored")
			}
			return true
		}},
		uiStep{"own reaction in flight: echo left to T10", func(u *ui) bool {
			h := u.c.Host()
			sendReaction(h, reactChat, reactMsg, "😂")
			opt := set(u)
			if view.MyReaction(opt) != "😂" {
				failf("no optimistic reaction")
			}
			dispatchEvent(extensions, h, ev("me@s.whatsapp.net", "👍")) // a stale echo
			if set(u) != opt {
				failf("own echo applied over the optimistic set")
			}
			close(b.gate)
			return true
		}},
		uiStep{"call done", func(u *ui) bool { return len(b.reacts()) == 1 && !reactInFlight(u.c.Host(), reactChat, reactMsg) }},
		uiStep{"own echo merges by value", func(u *ui) bool {
			h := u.c.Host()
			before = set(u)
			dispatchEvent(extensions, h, ev("me@s.whatsapp.net", "😂"))
			dispatchEvent(extensions, h, ev("me:3@s.whatsapp.net", "😂"))
			if set(u) != before {
				failf("own echo rebuilt the set")
			}
			// Our entry stored under a LID: echoes in either form match.
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = rset(rr(rtAlice, "❤️"), rr(rtBob, "❤️"), mine("999@lid", "😂"))
				return m
			})
			before = set(u)
			dispatchEvent(extensions, h, ev("me@s.whatsapp.net", "😂"))
			dispatchEvent(extensions, h, ev("999@lid", "😂"))
			if set(u) != before {
				failf("own echo in another JID form changed the set")
			}
			dispatchEvent(extensions, h, ev("999@lid", "👍"))
			s := set(u)
			if len(s.Items) != 3 || view.MyReaction(s) != "👍" {
				failf("own change from the phone: %v", s.Items)
			}
			return true
		}},
		uiStep{"remove to zero hides the pill", func(u *ui) bool {
			h := u.c.Host()
			dispatchEvent(extensions, h, ev(rtAlice, ""))
			dispatchEvent(extensions, h, ev(rtBob, ""))
			dispatchEvent(extensions, h, ev("me@s.whatsapp.net", ""))
			s := set(u)
			if s == nil || len(s.Items) != 0 {
				failf("not emptied: %v", s)
			}
			return true
		}},
		uiStep{"pill hidden", func(u *ui) bool { return pill(u) == nil }},
		uiStep{"logout resets the clock", func(u *ui) bool {
			h := u.c.Host()
			e := ev(rtCy, "🙏")
			e.At = t0.Add(time.Hour)
			dispatchEvent(extensions, h, e)
			dispatchEvent(extensions, h, model.Event{Type: model.EventLoggedOut})
			if reactionClockOf(h).at != nil {
				failf("clock kept after logout")
			}
			return true
		}},
	)...)
}

// detailsInWindow moves the open list into its own window (tests cannot
// pop popovers up on every compositor) so its rows get bound.
func detailsInWindow(d *reactionDetails, height int) *gtk.Window {
	d.pop.SetChild(nil)
	win := gtk.NewWindow()
	win.SetDefaultSize(detailsWidth+40, height)
	d.scroll.SetSizeRequest(detailsWidth, height-detailsHeaderHeight)
	win.SetChild(d.root)
	win.Present()
	return win
}

func boundReactorRows(d *reactionDetails) (rows []*reactorRow) {
	for _, r := range d.rows {
		if r.bound {
			rows = append(rows, r)
		}
	}
	return rows
}

func reactorRowFor(d *reactionDetails, jid string, self bool) *reactorRow {
	for _, r := range d.rows {
		if r.bound && !r.it.header && r.it.self == self && (self || r.it.jid == jid) {
			return r
		}
	}
	return nil
}

// The list is as high as its people: no blank row under a single
// reactor, and a long list still stops at its cap and scrolls.
func TestReactionDetailsFitsPeople(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	people := func(n int) *model.ReactionSet {
		var rs []model.Reaction
		for i := range n {
			rs = append(rs, rr(fmt.Sprintf("91980000%04d@s.whatsapp.net", i), "❤️"))
		}
		return rset(rs...)
	}
	var d *reactionDetails
	var win *gtk.Window
	show := func(set *model.ReactionSet) uiStep {
		return uiStep{fmt.Sprintf("show %d", len(set.Items)), func(u *ui) bool {
			m, ok := u.c.Host().Message(reactChat, reactMsg)
			if !ok {
				return false
			}
			m.Reactions = set
			if d != nil {
				d.refresh(m)
				return true
			}
			w := u.chatView.bound[reactKeyB]
			if w == nil {
				return false
			}
			if d = openReactionDetails(u.c.Host(), w.root, model.Chat{ID: reactChat}, m); d == nil {
				failf("not opened")
				return true
			}
			// Its own window, at its natural height as in the popover. The
			// viewport keeps it when a tiling desktop makes the window short.
			d.pop.SetChild(nil)
			d.root.SetVAlign(gtk.AlignStart)
			view := gtk.NewViewport(nil, nil)
			view.SetVScrollPolicy(gtk.ScrollNatural)
			view.SetChild(d.root)
			outer := gtk.NewScrolledWindow()
			outer.SetChild(view)
			win = gtk.NewWindow()
			win.SetDefaultSize(detailsWidth+40, 900)
			win.SetChild(outer)
			win.Present()
			return true
		}}
	}
	fits := func(n int) uiStep {
		return uiStep{fmt.Sprintf("%d fit", n), func(u *ui) bool {
			rows := boundReactorRows(d)
			if len(rows) != n || rows[0].root.Height() == 0 {
				return false
			}
			want := detailsListPadding
			for _, r := range rows {
				want += r.root.Height()
			}
			return d.scroll.Height() == want
		}}
	}
	runUISteps(t, &reactUIBackend{extBackend: newExtBackend()}, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		show(people(1)), fits(1),
		show(people(3)), fits(3),
		show(people(2)), fits(2),
		show(people(1)), fits(1),
		show(rset(mine("me@s.whatsapp.net", "❤️"))), fits(1),
		show(people(60)),
		uiStep{"60 scroll", func(u *ui) bool {
			adj := d.scroll.VAdjustment()
			return d.scroll.Height() == d.scroll.MaxContentHeight() && adj.Upper() > adj.PageSize()
		}},
		show(people(1)), fits(1),
		uiStep{"clean up", func(u *ui) bool {
			d.close()
			win.Destroy()
			return true
		}},
	)...)
}

func TestReactionDetails(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	popped := stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	b.names["dana@s.whatsapp.net"] = "Dana Scully"
	var reactors []model.Reaction
	reactors = append(reactors, rr("dana@s.whatsapp.net", "👍"), mine("me@s.whatsapp.net", "👍"))
	for i := 0; i < 18; i++ {
		reactors = append(reactors, rr(fmt.Sprintf("91980000%04d@s.whatsapp.net", i), []string{"👍", "❤️", "😂"}[i%3]))
	}
	var d *reactionDetails
	var win *gtk.Window
	var p *reactionsPart
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"reactions", func(u *ui) bool {
			u.c.Host().UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = rset(reactors...)
				return m
			})
			return true
		}},
		uiStep{"pill click opens", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			if w == nil || !pillShown(w) {
				return false
			}
			p = pillOf(w)
			p.btn.Emit("clicked")
			d = openDetails(u.c.Host())
			if d == nil || len(*popped) != 1 || d.msgID != reactMsg || !d.anchoredTo(p.btn) {
				failf("details not opened")
				return true
			}
			if len(d.items) != 3+20 || d.items[0].emoji != "👍" || !d.items[1].self {
				failf("items %v", d.items)
			}
			if d.title.Text() != "20 reactions" || len(d.shown) != 20 {
				failf("header %q, shown %d", d.title.Text(), len(d.shown))
			}
			win = detailsInWindow(d, 500)
			return true
		}},
		uiStep{"rows bound", func(u *ui) bool {
			return len(boundReactorRows(d)) >= 6
		}},
		uiStep{"names resolve in place", func(u *ui) bool {
			if r := reactorRowFor(d, "", true); r == nil || r.name.Text() != "You" || !r.sub.Visible() {
				return false
			}
			if r := reactorRowFor(d, "919800000000@s.whatsapp.net", false); r == nil || r.name.Text() != "+919800000000" {
				return false
			}
			r := reactorRowFor(d, "dana@s.whatsapp.net", false)
			return r != nil && r.name.Text() == "Dana Scully" && !r.sub.Visible()
		}},
		uiStep{"avatar jobs only for bound rows", func(u *ui) bool {
			jobs := jobsOf(d.avatars)
			jobs.mu.Lock()
			n := len(jobs.want)
			jobs.mu.Unlock()
			if n == 0 || n > len(boundReactorRows(d)) {
				failf("avatar jobs %d for %d rows", n, len(boundReactorRows(d)))
			}
			return true
		}},
		uiStep{"live event updates the open list", func(u *ui) bool {
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventReaction, ChatID: reactChat,
				MessageIDs: []string{reactMsg}, SenderID: "dana@s.whatsapp.net", Emoji: "🙏"})
			if openDetails(u.c.Host()) != d {
				failf("list closed on a live update")
				return true
			}
			last := d.items[len(d.items)-2:]
			if !last[0].header || last[0].emoji != "🙏" || last[1].jid != "dana@s.whatsapp.net" {
				failf("event not shown: %v", last)
			}
			return true
		}},
		uiStep{"still open after the rebind", func(u *ui) bool {
			// The row's unbind/rebind pass leaves an idle check behind.
			return openDetails(u.c.Host()) == d && d.anchoredTo(p.btn)
		}},
		uiStep{"own row removes our reaction", func(u *ui) bool {
			pos := slices.IndexFunc(d.shown, func(it reactorItem) bool { return it.self })
			d.activate(uint(pos))
			if myReactionOf(u) != "" || slices.ContainsFunc(d.items, func(it reactorItem) bool { return it.self }) {
				failf("own reaction not removed")
			}
			// Headers and others' rows do nothing.
			n := len(d.items)
			d.activate(0)
			d.activate(uint(len(d.items) - 1))
			d.activate(9999)
			if len(d.items) != n {
				failf("other rows acted")
			}
			return true
		}},
		uiStep{"removal sent", func(u *ui) bool { return slices.Equal(b.reacts(), []string{reactMsg + ":"}) }},
		uiStep{"pill toggles the list", func(u *ui) bool {
			p.btn.Emit("clicked") // open → close
			if openDetails(u.c.Host()) != nil {
				failf("second click kept the list")
			}
			win.Destroy()
			p.btn.Emit("clicked")
			if d = openDetails(u.c.Host()); d == nil {
				failf("reopen failed")
			}
			return true
		}},
		uiStep{"popover closed (Escape, outside click) closes", func(u *ui) bool {
			d.pop.Emit("closed")
			return true
		}},
		uiStep{"closed", func(u *ui) bool { return openDetails(u.c.Host()) == nil && d.closed }},
		uiStep{"timeline scroll closes", func(u *ui) bool {
			p.btn.Emit("clicked")
			d = openDetails(u.c.Host())
			if d == nil || d.scrollCtl == nil {
				failf("not reopened with a scroll watch")
				return true
			}
			// Generic Emit supplies an untyped return GValue for this
			// boolean signal. Exercise the typed callback directly.
			if d.timelineScroll(0, 1) {
				failf("timeline scroll was consumed")
			}
			return true
		}},
		uiStep{"closed by scroll", func(u *ui) bool {
			return openDetails(u.c.Host()) == nil && d.closed && d.scrollOn == nil
		}},
		uiStep{"emoji chip reacts", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			if w == nil || !pillShown(w) {
				return false
			}
			pillOf(w).btn.Emit("clicked")
			d = openDetails(u.c.Host())
			if d == nil {
				failf("details did not reopen")
				return true
			}
			chip := gtk.BaseWidget(d.tabs.FirstChild()).NextSibling()
			chip.(*gtk.Button).Emit("clicked")
			if openDetails(u.c.Host()) != nil || myReactionOf(u) != "👍" {
				failf("chip did not react")
			}
			return true
		}},
		uiStep{"deletion closes", func(u *ui) bool {
			p.btn.Emit("clicked")
			if openDetails(u.c.Host()) == nil {
				failf("not reopened")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: reactChat, MessageIDs: []string{"x", reactMsg}})
			if openDetails(u.c.Host()) != nil {
				failf("deleted message kept its list")
			}
			p.btn.Emit("clicked")
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventMessageRemoved, ChatID: reactChat, MessageIDs: []string{"other"}})
			if openDetails(u.c.Host()) == nil {
				failf("another message's removal closed it")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventMessageRemoved, ChatID: reactChat, MessageIDs: []string{reactMsg}})
			if openDetails(u.c.Host()) != nil {
				failf("removed message kept its list")
			}
			return true
		}},
		uiStep{"logout closes", func(u *ui) bool {
			p.btn.Emit("clicked")
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if openDetails(u.c.Host()) != nil {
				failf("logout kept the list")
			}
			return true
		}},
		uiStep{"chat switch closes", func(u *ui) bool {
			p.btn.Emit("clicked")
			d = openDetails(u.c.Host())
			if d == nil {
				failf("not reopened")
				return true
			}
			u.sidebar.Select("alice@s.whatsapp.net")
			return true
		}},
		uiStep{"closed after switch", func(u *ui) bool { return d.closed && openDetails(u.c.Host()) == nil }},
	)...)
}

func TestReactionDetailsLarge(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	const n = 1500
	var reactors []model.Reaction
	for i := 0; i < n; i++ {
		reactors = append(reactors, rr(fmt.Sprintf("4477%08d@s.whatsapp.net", i), []string{"👍", "🔥"}[i%2]))
	}
	var d *reactionDetails
	var win *gtk.Window
	var start time.Time
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"open", func(u *ui) bool {
			h := u.c.Host()
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = rset(reactors...)
				return m
			})
			w := u.chatView.bound[reactKeyB]
			if w == nil || !pillShown(w) {
				return false
			}
			m, _ := h.Message(reactChat, reactMsg)
			chat, _ := h.OpenChat()
			start = time.Now()
			d = openReactionDetails(h, pillOf(w).btn, chat, m)
			t.Logf("open (model + popover) took %v", time.Since(start))
			if d == nil || len(d.items) != n+2 {
				failf("items")
				return true
			}
			win = detailsInWindow(d, 600)
			return true
		}},
		uiStep{"virtualised", func(u *ui) bool {
			rows := len(d.rows)
			if len(boundReactorRows(d)) < 5 {
				return false
			}
			t.Logf("1500 reactors: %d row widgets, %d bound, first rows after %v", rows, len(boundReactorRows(d)), time.Since(start))
			if rows > 400 {
				failf("%d row widgets for %d reactors", rows, n)
			}
			return true
		}},
		uiStep{"end bound", func(u *ui) bool {
			// Scrolling to the end binds the last rows (the list's size
			// estimate grows as it lays out: keep scrolling).
			adj := d.scroll.VAdjustment()
			adj.SetValue(adj.Upper() - adj.PageSize())
			return reactorRowFor(d, fmt.Sprintf("4477%08d@s.whatsapp.net", n-1), false) != nil && len(d.rows) <= 400
		}},
		uiStep{"close releases jobs", func(u *ui) bool {
			d.close()
			jobs := jobsOf(d.avatars)
			jobs.mu.Lock()
			left := len(jobs.want)
			jobs.mu.Unlock()
			if left != 0 || d.ctx.Err() == nil {
				failf("%d avatar jobs left after close", left)
			}
			win.Destroy()
			return true
		}},
	)...)
}

func TestReactionPillClicks(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	var replied int
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Order: 10, DoubleClick: true,
		Activate: func(MessageActionCtx) { replied++ }})
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"reactions", func(u *ui) bool {
			u.c.Host().UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = rset(rr(rtAlice, "👍"))
				return m
			})
			return true
		}},
		uiStep{"double click on the pill is not a reply", func(u *ui) bool {
			w := u.chatView.bound[reactKeyB]
			if w == nil || !pillShown(w) {
				return false
			}
			pb, ok := gtk.BaseWidget(pillOf(w).btn).ComputeBounds(w.row)
			if !ok || pb.Width() == 0 {
				return false
			}
			if w.menu.doubleClick(float64(pb.X()+pb.Width()/2), float64(pb.Y()+pb.Height()/2)) || replied != 0 {
				failf("double click on the pill ran Reply")
			}
			// A single click (the button's clicked) opens the list.
			pillOf(w).btn.Emit("clicked")
			if openDetails(u.c.Host()) == nil {
				failf("click did not open the list")
			}
			closeReactionDetails(u.c.Host())
			return true
		}},
		uiStep{"opening the list closes the picker", func(u *ui) bool {
			h := u.c.Host()
			w := u.chatView.bound[reactKeyB]
			m, _ := h.Message(reactChat, reactMsg)
			chat, _ := h.OpenChat()
			openReactionPicker(h, w.bubble, chat, m)
			rp := reactionPickerOf(h)
			if rp.pop == nil {
				failf("picker not opened")
				return true
			}
			pillOf(w).btn.Emit("clicked")
			if openDetails(h) == nil {
				failf("list not opened")
			}
			// And the other way round: the picker closes an open list.
			openReactionPicker(h, w.bubble, chat, m)
			if openDetails(h) != nil {
				failf("picker kept the reactor list open")
			}
			pillOf(w).btn.Emit("clicked")
			// A controller without a current event (synthetic emission)
			// is never taken for a popover's event.
			if eventFromPopover(gtk.NewGestureClick(), w.row) {
				failf("synthetic event taken for a popover event")
			}
			// Without an anchor or reactions nothing opens.
			if openReactionDetails(h, nil, chat, m) != nil || openReactionDetails(h, w.bubble, chat, model.Message{ID: "x"}) != nil {
				failf("opened without anchor/reactions")
			}
			closeReactionDetails(h)
			return true
		}},
	)...)
}

// TestReactionDetailsIdle: an open, then closed, list leaves no timers or
// sources behind (idle CPU zero): only one-shot idles run.
func TestReactionDetailsIdle(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	registerReactionPills()
	stubPopups(t)
	b := &reactUIBackend{extBackend: newExtBackend()}
	var d *reactionDetails
	var ticks int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"open and close", func(u *ui) bool {
			h := u.c.Host()
			h.UpdateMessage(reactChat, reactMsg, func(m model.Message) model.Message {
				m.Reactions = rset(rr(rtAlice, "👍"), rr(rtBob, "😂"))
				return m
			})
			w := u.chatView.bound[reactKeyB]
			if w == nil || !pillShown(w) {
				return false
			}
			pillOf(w).btn.Emit("clicked")
			d = openDetails(h)
			if d == nil {
				failf("not opened")
				return true
			}
			d.close()
			coreglib.IdleAdd(func() { ticks++ })
			return true
		}},
		uiStep{"settled", func(u *ui) bool {
			if ticks == 0 {
				return false
			}
			if d.scrollOn != nil || d.scrollCtl != nil || d.pop.Parent() != nil {
				failf("closed list still attached")
			}
			return true
		}},
	)...)
}
