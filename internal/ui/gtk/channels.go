package gtkui

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The Channels sidebar tab (React ChatScreen.tsx with view "channels":
// GetChannelList rendered with the chat rows): the followed channels,
// newest first, searchable; a row opens the channel's chat.

const channelsTabID = "channels"

func init() { registerChannels() }

// registerChannels registers the tab and its live updates (init; tests
// call it after isolateExtensions).
func registerChannels() {
	registerSidebarTab(SidebarTabSpec{ID: channelsTabID, Label: "Channels", Order: 20,
		SearchPlaceholder: "Search channels", New: newChannelsTab})
	registerEventHandler(model.EventChatUpdate, "channels", func(h *Host, ev model.Event) {
		if t := channelTabs[h]; t != nil && ev.Chat != nil {
			t.chatUpdated(*ev.Chat)
		}
	})
	registerEventHandler(model.EventNewMessage, "channels", func(h *Host, ev model.Event) {
		if t := channelTabs[h]; t != nil && ev.Message != nil {
			t.newMessage(*ev.Message)
		}
	})
	registerEventHandler(model.EventChatListRefresh, "channels", func(h *Host, _ model.Event) {
		if t := channelTabs[h]; t != nil {
			t.scheduleReload()
		}
	})
	registerEventHandler(model.EventLoggedOut, "channels", func(h *Host, _ model.Event) {
		if t := channelTabs[h]; t != nil {
			t.reset()
		}
	})
	registerStartup("channels", func(h *Host) {
		if w := h.Window(); w != nil {
			w.ConnectUnrealize(func() { delete(channelTabs, h) }) // window closed
		}
	})
	registerChannelsShot()
}

// channelTabs maps a Host to its Channels tab (main thread only).
var channelTabs = map[*Host]*channelsTab{}

// channelRowW is one list entry: a chat row in a list box row.
type channelRowW struct {
	row   *gtk.ListBoxRow
	chat  *chatRow
	jobs  *avatarJobs
	jobID string // the avatar ID registered with jobs
}

// channelsTab is the tab's content (SidebarTab). Main thread only.
type channelsTab struct {
	h       *Host
	root    *gtk.Box
	stack   *gtk.Stack
	list    *gtk.ListBox
	empty   *gtk.Label
	refresh *gtk.Button
	avatars *Context // ≤ maxAvatarWorkers avatar loads

	all     []model.Chat
	shownCs []model.Chat // rows in order
	rows    []*channelRowW
	query   string
	state   string

	shown   bool
	loaded  bool
	loading bool
	gen     int
	cancel  context.CancelFunc
	timer   glib.SourceHandle
}

func newChannelsTab(h *Host) SidebarTab {
	t := &channelsTab{h: h}
	t.avatars = limitedAvatarContext(h.Context(), ctxOf(h.Context()))
	t.build()
	channelTabs[h] = t
	return t
}

func (t *channelsTab) build() {
	t.stack = gtk.NewStack()
	t.stack.SetVExpand(true)
	t.stack.AddNamed(tabStatusLabel(i18n.T("Loading channels…")), tabStateLoading)
	t.stack.AddNamed(tabStatusBox(tabStatusLabel(i18n.T("Could not load channels")),
		tabButton(i18n.T("Retry"), t.load)), tabStateError)
	t.empty = tabStatusLabel("")
	t.refresh = tabButton(i18n.T("Refresh"), t.load)
	t.stack.AddNamed(tabStatusBox(t.empty, t.refresh), tabStateEmpty)
	t.stack.AddNamed(tabStatusLabel(i18n.T("Not available")), tabStateUnavailable)

	t.list = gtk.NewListBox()
	t.list.AddCSSClass("channel-list")
	t.list.SetSelectionMode(gtk.SelectionNone)
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(t.shownCs) {
			t.h.SelectChatWith(t.shownCs[i])
		}
	})
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(t.list)
	t.stack.AddNamed(scroll, tabStateList)

	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("channels-tab")
	t.root.Append(t.stack)
	t.setState(tabStateLoading)
}

func (t *channelsTab) Root() gtk.Widgetter { return t.root }

// Shown reloads the list (React fetches GetChannelList on every switch).
func (t *channelsTab) Shown() {
	t.shown = true
	t.load()
}

// Hidden cancels a load and a pending reload.
func (t *channelsTab) Hidden() {
	t.shown = false
	t.stopLoad()
	t.stopTimer()
}

// Filter filters the list live.
func (t *channelsTab) Filter(term string) {
	t.query = term
	t.render()
}

func (t *channelsTab) setState(s string) {
	t.state = s
	t.stack.SetVisibleChildName(s)
}

// load fetches the channels off the main thread; a shown list stays until
// the new one arrives.
func (t *channelsTab) load() {
	t.stopLoad()
	lister, ok := t.h.Backend().(model.ChannelLister)
	c := t.h.Context()
	if !ok || c == nil || c.Post == nil {
		t.setState(tabStateUnavailable)
		return
	}
	gen := t.gen
	ctx, cancel := context.WithTimeout(ctxOf(c), tabLoadTimeout)
	t.cancel, t.loading = cancel, true
	if !t.loaded {
		t.setState(tabStateLoading)
	}
	go func() {
		chats, err := lister.ListChannels(ctx)
		c.Post(func() {
			cancel()
			if gen != t.gen {
				return
			}
			t.cancel, t.loading = nil, false
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					log.Printf("channels: %v", err)
				}
				if !t.loaded {
					t.setState(tabStateError)
				}
				return
			}
			t.loaded = true
			t.all = chats
			t.render()
		})
	}()
}

func (t *channelsTab) stopLoad() {
	t.gen++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.loading = false
}

func (t *channelsTab) stopTimer() {
	if t.timer != 0 {
		glib.SourceRemove(t.timer)
		t.timer = 0
	}
}

// scheduleReload reloads the shown list after communitiesReloadDelayMS
// (coalesced); a hidden tab reloads when shown.
func (t *channelsTab) scheduleReload() {
	if !t.shown || t.timer != 0 {
		return
	}
	t.timer = glib.TimeoutAdd(communitiesReloadDelayMS, func() bool {
		t.timer = 0
		if t.shown {
			t.load()
		}
		return false
	})
}

// render binds the rows to the channels matching the query.
func (t *channelsTab) render() {
	if !t.loaded {
		return
	}
	t.shownCs = channelRows(t.all, t.query)
	if len(t.shownCs) == 0 {
		searching := strings.TrimSpace(t.query) != ""
		if searching {
			t.empty.SetText(i18n.T("No channels match your search."))
		} else {
			t.empty.SetText(i18n.T("No channels yet."))
		}
		t.refresh.SetVisible(!searching)
		t.setState(tabStateEmpty)
	} else {
		t.setState(tabStateList)
	}
	for len(t.rows) < len(t.shownCs) {
		r := &channelRowW{chat: newChatRow(t.avatars), jobs: jobsOf(t.avatars)}
		r.row = gtk.NewListBoxRow()
		r.row.SetChild(r.chat.root)
		t.rows = append(t.rows, r)
		t.list.Append(r.row)
	}
	open := ""
	if chat, ok := t.h.OpenChat(); ok {
		open = chat.ID
	}
	now := nowOf(t.h.Context())
	for i, r := range t.rows {
		if i >= len(t.shownCs) {
			r.row.SetVisible(false)
			continue
		}
		c := t.shownCs[i]
		if r.jobID != c.ID {
			r.jobs.remove(r.jobID)
			r.jobs.add(c.ID)
			r.jobID = c.ID
		}
		r.chat.bind(c, c.ID == open, now)
		r.row.SetVisible(true)
	}
}

// chatUpdated applies a channel's new list value.
func (t *channelsTab) chatUpdated(c model.Chat) {
	if !t.loaded || (c.Kind != model.ChatNewsletter && !isChannelID(c.ID)) {
		return
	}
	if c.Kind != model.ChatNewsletter {
		c.Kind = model.ChatNewsletter
	}
	t.all = upsertChannel(t.all, c)
	t.render()
}

// newMessage folds a channel post into its row (an unknown channel
// reloads the list).
func (t *channelsTab) newMessage(m model.Message) {
	if !t.loaded || !isChannelID(m.ChatID) {
		return
	}
	open := ""
	if chat, ok := t.h.OpenChat(); ok {
		open = chat.ID
	}
	out, ok := applyChannelMessage(t.all, m, open)
	if !ok {
		t.scheduleReload()
		return
	}
	t.all = out
	t.render()
}

// reset forgets the account's channels (logout).
func (t *channelsTab) reset() {
	t.stopLoad()
	t.stopTimer()
	t.all, t.shownCs, t.loaded = nil, nil, false
	for _, r := range t.rows {
		r.jobs.remove(r.jobID)
		r.jobID = ""
		r.row.SetVisible(false)
	}
	t.setState(tabStateLoading)
}

// nowOf is c's clock (time.Now without one).
func nowOf(c *Context) time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
