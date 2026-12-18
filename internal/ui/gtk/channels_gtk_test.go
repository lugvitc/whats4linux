// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"image/color"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// chanProbe wraps a backend with a scripted model.ChannelLister.
type chanProbe struct {
	model.Backend
	mu    sync.Mutex
	errs  []error // per call; nil entries (or past the end) list chats
	chats []model.Chat
	calls int
	gate  chan struct{}
}

func (p *chanProbe) ListChannels(ctx context.Context) ([]model.Chat, error) {
	p.mu.Lock()
	p.calls++
	var err error
	if p.calls <= len(p.errs) {
		err = p.errs[p.calls-1]
	}
	gate, chats := p.gate, slices.Clone(p.chats)
	p.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return chats, err
}

func (p *chanProbe) n() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func chanTab(u *ui) *channelsTab { return channelTabs[u.c.Host()] }

// channelNames is the visible rows' names.
func channelNames(t *channelsTab) []string {
	var out []string
	for i, r := range t.rows {
		if r.row.Visible() && i < len(t.shownCs) {
			out = append(out, r.chat.name.Text())
		}
	}
	return out
}

func stepChanState(s string) uiStep {
	return uiStep{"channels " + s, func(u *ui) bool { return chanTab(u).state == s && !chanTab(u).loading }}
}

func TestChannelsTab(t *testing.T) {
	setupCommunities(t)
	fb := newM5(t)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"rows", func(u *ui) bool {
			tab := chanTab(u)
			want := []string{"Tech Daily \U0001F4F0", "City Weather Alerts ⛅", "Indie Music Weekly \U0001F3B8"}
			if got := channelNames(tab); !slices.Equal(got, want) {
				failf("rows %q", got)
			}
			expectLabels("previews", tab.list, "Five tips for faster Go builds https://go.example.dev/tips")
			// Search.
			u.sidebar.search.SetText("WEATHER")
			return true
		}},
		uiStep{"search", func(u *ui) bool {
			tab := chanTab(u)
			if tab.query != "WEATHER" {
				return false
			}
			if got := channelNames(tab); !slices.Equal(got, []string{"City Weather Alerts ⛅"}) {
				failf("search %q", got)
			}
			u.sidebar.search.SetText("nothing here")
			return true
		}},
		uiStep{"no match", func(u *ui) bool {
			tab := chanTab(u)
			if tab.query != "nothing here" {
				return false
			}
			if tab.state != tabStateEmpty || !hasLabel(tab.root, "No channels match your search.") || tab.refresh.Visible() {
				failf("no-match state %q", tab.state)
			}
			u.sidebar.search.SetText("")
			return true
		}},
		uiStep{"cleared", func(u *ui) bool { return len(channelNames(chanTab(u))) == 3 }},
		uiStep{"live", func(u *ui) bool {
			h := u.c.Host()
			id := fake.M5ChannelIDs[2]
			at := time.Now()
			dispatchEvent(extensions, h, model.Event{Type: model.EventNewMessage, Message: &model.Message{
				ID: "live-1", ChatID: id, Text: "Breaking: new single out now", At: at, SenderName: "Indie"}})
			tab := chanTab(u)
			if got := channelNames(tab); got[0] != "Indie Music Weekly \U0001F3B8" || !hasLabel(tab.list, "Breaking: new single out now") {
				failf("new post: %q", got)
			}
			c := tab.shownCs[0]
			c.Name = "Indie Weekly (renamed)"
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate, Chat: &c})
			if !hasLabel(tab.list, "Indie Weekly (renamed)") {
				failf("rename not applied")
			}
			// Non-channel events are ignored.
			n := len(tab.all)
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: "x@g.us", Name: "G"}})
			dispatchEvent(extensions, h, model.Event{Type: model.EventNewMessage, Message: &model.Message{ChatID: "x@g.us"}})
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate})
			dispatchEvent(extensions, h, model.Event{Type: model.EventNewMessage})
			if len(tab.all) != n || tab.timer != 0 {
				failf("non-channel event applied")
			}
			// A listed channel learnt by JID only gets its kind; an unlisted
			// one reloads the list (the backend knows whether it is followed).
			c2 := tab.shownCs[1]
			c2.Kind = model.ChatDirect
			c2.Name = "Kind restored"
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate, Chat: &c2})
			if !hasLabel(tab.list, "Kind restored") || slices.ContainsFunc(tab.all, func(c model.Chat) bool { return c.Kind != model.ChatNewsletter }) {
				failf("listed channel update")
			}
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: "new@newsletter", Name: "Fresh", LastAt: at.Add(time.Minute)}})
			if slices.Contains(channelNames(tab), "Fresh") || tab.timer == 0 {
				failf("unlisted channel added %q", channelNames(tab))
			}
			// A post of an unknown channel reloads the list.
			dispatchEvent(extensions, h, model.Event{Type: model.EventNewMessage, Message: &model.Message{ChatID: "other@newsletter", At: at}})
			if tab.timer == 0 {
				failf("no reload for an unknown channel")
			}
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool {
			tab := chanTab(u)
			return tab.timer == 0 && !tab.loading && len(channelNames(tab)) == 3
		}},
		uiStep{"open", func(u *ui) bool {
			tab := chanTab(u)
			id := tab.shownCs[1].ID
			tab.rows[1].row.Activate()
			chat, ok := u.c.Host().OpenChat()
			if !ok || chat.ID != id || chat.Kind != model.ChatNewsletter || u.sidebar.CurrentTab() != tabChats {
				failf("open %v %q kind %d tab %q", ok, chat.ID, chat.Kind, u.sidebar.CurrentTab())
			}
			return true
		}},
		stepTab(channelsTabID),
		stepChanState(tabStateList),
		uiStep{"selected", func(u *ui) bool {
			tab := chanTab(u)
			if !tab.rows[1].chat.root.HasCSSClass("selected") || tab.rows[0].chat.root.HasCSSClass("selected") {
				failf("open channel not highlighted")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if tab.loaded || tab.state != tabStateLoading || len(tab.rows) != 0 {
				failf("logout kept the channels")
			}
			tab.Filter("x") // nothing loaded: no render
			return true
		}},
	)...)
}

func TestChannelsTabStates(t *testing.T) {
	setupCommunities(t)
	gate := make(chan struct{})
	p := &chanProbe{Backend: newM5(t), errs: []error{errors.New("boom"), nil}, gate: gate}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		uiStep{"loading", func(u *ui) bool {
			tab := chanTab(u)
			if tab.state != tabStateLoading || !hasLabel(tab.root, "Loading channels…") {
				failf("state %q", tab.state)
			}
			close(gate)
			return true
		}},
		stepChanState(tabStateError),
		uiStep{"retry", func(u *ui) bool {
			tab := chanTab(u)
			expectLabels("error", tab.root, "Could not load channels", "Retry")
			tab.load()
			return true
		}},
		stepChanState(tabStateEmpty),
		uiStep{"empty", func(u *ui) bool {
			tab := chanTab(u)
			if !hasLabel(tab.root, "No channels yet.") || !tab.refresh.Visible() {
				failf("empty state")
			}
			// Refresh failing after a load keeps the (empty) list.
			p.mu.Lock()
			p.errs = append(p.errs, errors.New("again"))
			p.mu.Unlock()
			tab.refresh.Emit("clicked")
			return true
		}},
		uiStep{"kept", func(u *ui) bool {
			tab := chanTab(u)
			if p.n() != 3 || tab.loading {
				return false
			}
			if tab.state != tabStateEmpty {
				failf("failed refresh replaced the list: %q", tab.state)
			}
			// Hiding cancels a load in flight.
			p.mu.Lock()
			p.gate = make(chan struct{})
			p.mu.Unlock()
			tab.load()
			u.sidebar.ShowTab(tabChats)
			if tab.loading || tab.cancel != nil {
				failf("hidden tab still loading")
			}
			// Refreshes while hidden do nothing.
			tab.scheduleReload()
			if tab.timer != 0 {
				failf("hidden tab scheduled a reload")
			}
			return true
		}},
	)...)
}

func TestChannelsUnavailable(t *testing.T) {
	setupCommunities(t)
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		uiStep{"unavailable", func(u *ui) bool {
			tab := chanTab(u)
			if tab.state != tabStateUnavailable || !hasLabel(tab.root, "Not available") {
				failf("state %q", tab.state)
			}
			if !nowOf(nil).After(time.Time{}) {
				failf("nowOf")
			}
			return true
		}},
	)...)
}

// chanAvatars serves channel pictures: "" (a cold cache) until path is
// set; other JIDs have none.
type chanAvatars struct {
	model.Backend
	mu    sync.Mutex
	path  string
	calls map[string]int
}

func (b *chanAvatars) AvatarPath(_ context.Context, jid string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !isChannelID(jid) {
		return "", nil
	}
	b.calls[jid]++
	return b.path, nil
}

func (b *chanAvatars) ListChannels(ctx context.Context) ([]model.Chat, error) {
	return b.Backend.(model.ChannelLister).ListChannels(ctx)
}

func (b *chanAvatars) n(jid string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[jid]
}

// channelRowOf is the shown row of channel id (nil = none).
func channelRowOf(t *channelsTab, id string) *channelRowW {
	for i, r := range t.rows {
		if i < len(t.shownCs) && t.shownCs[i].ID == id {
			return r
		}
	}
	return nil
}

func TestChannelsPicturesAndMute(t *testing.T) {
	setupCommunities(t)
	b := &chanAvatars{Backend: newM5(t), calls: map[string]int{}}
	id := fake.M5ChannelIDs[0]
	var oldAvatars *Context
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		uiStep{"cold avatar", func(u *ui) bool { return b.n(id) == 1 }},
		uiStep{"picture arrives", func(u *ui) bool {
			if r := channelRowOf(chanTab(u), id); r == nil || r.chat.avatar.image != nil {
				failf("picture before it arrived")
			}
			b.mu.Lock()
			b.path = writePNG(t, 6, 6, func(x, y int) color.Color { return color.RGBA{0, 0, 200, 255} })
			b.mu.Unlock()
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: id})
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventPictureUpdate})
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: "x@s.whatsapp.net"})
			return true
		}},
		uiStep{"picture shown", func(u *ui) bool {
			r := channelRowOf(chanTab(u), id)
			return r != nil && r.chat.avatar.image != nil && r.chat.avatar.image.Visible()
		}},
		uiStep{"mute", func(u *ui) bool {
			tab := chanTab(u)
			if channelRowOf(tab, id).chat.muted.Visible() {
				failf("muted before the event")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventChatMuted, ChatID: id, Muted: true})
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventChatMuted, ChatID: "x@g.us", Muted: true})
			if !channelRowOf(tab, id).chat.muted.Visible() {
				failf("mute icon not shown")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventChatMuted, ChatID: id})
			if channelRowOf(tab, id).chat.muted.Visible() {
				failf("mute icon not cleared")
			}
			// Rows hidden by the search drop their avatar jobs.
			u.sidebar.search.SetText("weather")
			return true
		}},
		uiStep{"search", func(u *ui) bool {
			tab := chanTab(u)
			if tab.query != "weather" {
				return false
			}
			jobs := jobsOf(tab.avatars)
			for i, r := range tab.rows {
				if i >= len(tab.shownCs) && r.jobID != "" {
					failf("hidden row %d keeps job %q", i, r.jobID)
				}
			}
			if jobs.wanted(id) || !jobs.wanted(fake.M5ChannelIDs[1]) {
				failf("jobs after search")
			}
			u.sidebar.search.SetText("")
			return true
		}},
		uiStep{"search cleared", func(u *ui) bool {
			tab := chanTab(u)
			if tab.query != "" {
				return false
			}
			if !jobsOf(tab.avatars).wanted(id) {
				failf("job not restored")
			}
			oldAvatars = tab.avatars
			u.sidebar.ShowTab(tabChats)
			if oldAvatars.Ctx.Err() == nil || len(tab.rows) != 0 || tab.avStop != nil {
				failf("hidden tab keeps avatar loads or rows")
			}
			// Hidden: events keep the data but render nothing.
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventChatMuted, ChatID: id, Muted: true})
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventPictureUpdate, JID: id})
			if len(tab.rows) != 0 || !tab.all[slices.IndexFunc(tab.all, func(c model.Chat) bool { return c.ID == id })].Muted {
				failf("hidden tab rendered or lost the mute")
			}
			return true
		}},
		stepTab(channelsTabID),
		stepChanState(tabStateList),
		uiStep{"fresh rows", func(u *ui) bool {
			tab := chanTab(u)
			r := channelRowOf(tab, id)
			if tab.avatars == oldAvatars || tab.avatars.Ctx.Err() != nil || r == nil {
				failf("no fresh avatar context")
				return true
			}
			return r.chat.avatar.image != nil && r.chat.avatar.image.Visible()
		}},
	)...)
}

func TestChannelsReshowKeepsList(t *testing.T) {
	setupCommunities(t)
	chats := []model.Chat{
		{ID: "a@newsletter", Name: "Alpha", Kind: model.ChatNewsletter, LastAt: time.Now()},
		{ID: "b@newsletter", Name: "Beta", Kind: model.ChatNewsletter, LastAt: time.Now().Add(-time.Hour)},
	}
	p := &chanProbe{Backend: newM5(t), chats: chats}
	fail := func() {
		p.mu.Lock()
		p.errs = make([]error, 100)
		for i := range p.errs {
			p.errs[i] = errors.New("offline")
		}
		p.mu.Unlock()
	}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		stepChanState(tabStateList),
		uiStep{"listed", func(u *ui) bool {
			if got := channelNames(chanTab(u)); !slices.Equal(got, []string{"Alpha", "Beta"}) {
				failf("rows %q", got)
			}
			fail()
			return true
		}},
		stepTab(tabChats),
		uiStep{"cached rows at once", func(u *ui) bool {
			u.sidebar.ShowTab(channelsTabID)
			tab := chanTab(u)
			if !tab.loading || tab.state != tabStateList || !slices.Equal(channelNames(tab), []string{"Alpha", "Beta"}) {
				failf("re-shown tab: loading=%v state %q rows %q", tab.loading, tab.state, channelNames(tab))
			}
			return true
		}},
		uiStep{"reload failed", func(u *ui) bool { return p.n() == 2 && !chanTab(u).loading }},
		uiStep{"kept", func(u *ui) bool {
			tab := chanTab(u)
			if tab.state != tabStateList || !slices.Equal(channelNames(tab), []string{"Alpha", "Beta"}) {
				failf("failed reload lost the list: state %q rows %q", tab.state, channelNames(tab))
			}
			// With nothing shown, a failed reload offers Retry.
			tab.setState(tabStateLoading)
			tab.load()
			return true
		}},
		uiStep{"error", func(u *ui) bool { return p.n() == 3 && !chanTab(u).loading }},
		uiStep{"retry offered", func(u *ui) bool {
			tab := chanTab(u)
			if tab.state != tabStateError || !hasLabel(tab.root, "Retry") {
				failf("no error state: %q", tab.state)
			}
			// Logged out: the next show has nothing cached and shows the error.
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			u.sidebar.ShowTab(tabChats)
			return true
		}},
		stepTab(channelsTabID),
		uiStep{"nothing cached", func(u *ui) bool {
			tab := chanTab(u)
			if len(channelNames(tab)) != 0 {
				failf("rows after logout")
			}
			return true
		}},
		stepChanState(tabStateError),
	)...)
}

// A post moving a channel to the top binds it to the first row, which
// showed another channel: its badge pops all the same, and the shifted
// channels' badges do not. A logout forgets the counts.
func TestChannelsBadgePopsOnMoveToTop(t *testing.T) {
	setupCommunities(t)
	now := time.Now()
	chats := []model.Chat{
		{ID: "a@newsletter", Name: "Alpha", Kind: model.ChatNewsletter, LastAt: now, Unread: 1},
		{ID: "b@newsletter", Name: "Beta", Kind: model.ChatNewsletter, LastAt: now.Add(-time.Hour), Unread: 2},
		{ID: "c@newsletter", Name: "Gamma", Kind: model.ChatNewsletter, LastAt: now.Add(-2 * time.Hour), Unread: 3},
	}
	p := &chanProbe{Backend: newM5(t), chats: chats}
	runUISteps(t, p, Options{}, steps(
		patient(stepLoaded, 3),
		stepTab(channelsTabID),
		stepChanState(tabStateList),
		uiStep{"listed without pops", func(u *ui) bool {
			tab := chanTab(u)
			for i, r := range tab.rows {
				if cls := entranceOf(r.chat.badge); cls != "" {
					failf("row %d popped on the first load: %q", i, cls)
				}
			}
			tab.newMessage(model.Message{ID: "post", ChatID: "c@newsletter", Text: "news", At: now.Add(time.Minute)})
			return true
		}},
		uiStep{"moved to the top", func(u *ui) bool {
			tab := chanTab(u)
			if got := channelNames(tab); !slices.Equal(got, []string{"Gamma", "Alpha", "Beta"}) {
				failf("rows %q", got)
			}
			if r := tab.rows[0].chat; r.unread != 4 || entranceOf(r.badge) == "" {
				failf("the moved channel did not pop: %d unread, %q", r.unread, entranceOf(r.badge))
			}
			for i, r := range tab.rows[1:] {
				if cls := entranceOf(r.chat.badge); cls != "" {
					failf("shifted row %d popped: %q", i+1, cls)
				}
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if len(tab.unread.seen) != 0 {
				failf("logout kept %d channels in the unread memory", len(tab.unread.seen))
			}
			return true
		}},
	)...)
}
