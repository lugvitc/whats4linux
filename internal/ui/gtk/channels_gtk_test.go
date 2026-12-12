// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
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
			// A channel learnt by JID only gets its kind.
			dispatchEvent(extensions, h, model.Event{Type: model.EventChatUpdate, Chat: &model.Chat{ID: "new@newsletter", Name: "Fresh", LastAt: at.Add(time.Minute)}})
			if got := channelNames(tab); got[0] != "Fresh" || tab.all[len(tab.all)-1].Kind != model.ChatNewsletter {
				failf("new channel %q", got)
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
			if tab.loaded || tab.state != tabStateLoading || tab.rows[0].row.Visible() {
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
