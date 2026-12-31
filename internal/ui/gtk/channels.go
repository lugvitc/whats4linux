package gtkui

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The followed list stays separate from public directory results.
// Only a Follow action can add a directory entry to this list.

const channelsTabID = "channels"

func init() { registerChannels() }

// registerChannels registers the tab and its live updates (init; tests
// call it after isolateExtensions).
func registerChannels() {
	registerSidebarTab(SidebarTabSpec{ID: channelsTabID, Label: "Channels", Order: 20,
		SearchPlaceholder: "Search", New: newChannelsTab})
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
	registerEventHandler(model.EventPictureUpdate, "channels", func(h *Host, ev model.Event) {
		if t := channelTabs[h]; t != nil {
			t.pictureUpdated(ev.JID)
		}
	})
	registerEventHandler(model.EventChatMuted, "channels", func(h *Host, ev model.Event) {
		if t := channelTabs[h]; t != nil {
			t.muted(ev.ChatID, ev.Muted)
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
	browse  *channelBrowser
	h       *Host
	root    *gtk.Box
	stack   *gtk.Stack
	list    *gtk.ListBox
	empty   *gtk.Label
	refresh *gtk.Button
	avatars *Context           // ≤ maxAvatarWorkers avatar loads, while shown
	avStop  context.CancelFunc // ends avatars' loads (Hidden)

	all     []model.Chat
	shownCs []model.Chat // rows in order
	rows    []*channelRowW
	unread  *unreadMemory // what each channel's badge last showed (chatrow_unread.go)
	query   string
	state   string

	shown          bool
	loaded         bool
	loading        bool
	gen            int
	cancel         context.CancelFunc
	timer          glib.SourceHandle
	searchDebounce searchDebouncer[[]model.Chat]
}

func newChannelsTab(h *Host) SidebarTab {
	t := &channelsTab{h: h, unread: newUnreadMemory()}
	t.build()
	channelTabs[h] = t
	return t
}

func (t *channelsTab) build() {
	t.stack = gtk.NewStack()
	t.stack.SetVhomogeneous(false)
	t.stack.AddNamed(tabStatusLabel(i18n.T("Loading channels…")), tabStateLoading)
	t.stack.AddNamed(tabStatusBox(tabStatusLabel(i18n.T("Could not load channels")),
		tabButton(i18n.T("Retry"), t.load)), tabStateError)
	t.empty = tabStatusLabel("")
	t.refresh = tabButton(i18n.T("Refresh"), t.load)
	t.stack.AddNamed(tabStatusBox(t.empty, t.refresh), tabStateEmpty)
	t.stack.AddNamed(tabStatusLabel(i18n.T("Not available")), tabStateUnavailable)

	t.list = gtk.NewListBox()
	t.list.AddCSSClass("channel-list")
	atActivatableListBox(t.list) // AT-SPI selection opens a row (a11y_nav.go)
	singleTabStop(t.list)        // Tab leaves the list, arrows move between rows (a11y_tabstop.go)
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		if i := row.Index(); i >= 0 && i < len(t.shownCs) {
			t.h.SelectChatWith(t.shownCs[i])
		}
	})
	t.stack.AddNamed(t.list, tabStateList)

	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("channels-tab")
	t.browse = newChannelBrowser(t)
	t.root.Append(t.browse.pages)
	t.setState(tabStateLoading)
}

func (t *channelsTab) Root() gtk.Widgetter { return t.root }

// Shown shows the cached list at once and reloads it (React fetches
// GetChannelList on every switch); the rows' avatars load in a context
// that lives until Hidden.
func (t *channelsTab) Shown() {
	t.shown = true
	ctx, stop := context.WithCancel(ctxOf(t.h.Context()))
	t.avatars, t.avStop = limitedAvatarContext(t.h.Context(), ctx), stop
	t.browse.show()
	t.render() // the cached list, until the reload arrives
	t.load()
}

// Hidden cancels a load, a pending reload and the avatar loads, and drops
// the rows (they are rebuilt with the next Shown's avatar context).
func (t *channelsTab) Hidden() {
	t.shown = false
	t.browse.hide()
	t.stopLoad()
	t.stopTimer()
	t.searchDebounce.cancel()
	if t.avStop != nil {
		t.avStop()
		t.avStop = nil
	}
	t.dropRows()
}

// dropRows removes every row and its avatar job.
func (t *channelsTab) dropRows() {
	for _, r := range t.rows {
		r.jobs.remove(r.jobID)
	}
	t.rows = nil
	t.list.RemoveAll()
}

// Filter filters the list after a debounce off the main thread.
func (t *channelsTab) Filter(term string) {
	if t.browse.finding {
		t.searchDebounce.cancel()
		t.browse.search(term)
		return
	}
	t.query = term
	t.browse.suggest.SetVisible(strings.TrimSpace(term) == "")
	if !t.loaded || !t.shown {
		t.searchDebounce.cancel()
		return
	}
	t.searchDebounce.schedule(
		func() func() []model.Chat {
			if !t.loaded || !t.shown {
				return nil
			}
			all := slices.Clone(t.all)
			query := t.query
			return func() []model.Chat { return channelRows(all, query) }
		},
		func(rows []model.Chat) {
			if !t.loaded || !t.shown {
				return
			}
			t.renderRows(rows)
		},
	)
}

func (t *channelsTab) setState(s string) {
	t.state = s
	t.stack.SetVisibleChildName(s)
}

// load fetches the channels off the main thread; a shown list stays until
// the new one arrives, and stays when the reload fails (with nothing
// shown, a failure shows the error state with Retry).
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
				if !t.loaded || (t.state != tabStateList && t.state != tabStateEmpty) {
					t.setState(tabStateError) // nothing shown: offer Retry
				}
				return
			}
			t.loaded = true
			t.all = chats
			t.browse.syncFollowed()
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

// render binds the rows to the channels matching the query (a hidden
// tab only keeps the data; Shown renders it).
func (t *channelsTab) render() {
	t.searchDebounce.cancel()
	if !t.loaded || !t.shown {
		return
	}
	t.renderRows(channelRows(t.all, t.query))
}

func (t *channelsTab) renderRows(rows []model.Chat) {
	t.shownCs = rows
	t.unread.sync(t.all)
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
		r.chat.seen = t.unread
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
			r.jobs.remove(r.jobID) // hidden by the search: no avatar load
			r.jobID = ""
			r.row.SetVisible(false)
			continue
		}
		c := t.shownCs[i]
		rejoin := r.jobID == "" && r.chat.avatarID == c.ID // a load may have been skipped meanwhile
		if r.jobID != c.ID {
			r.jobs.remove(r.jobID)
			r.jobs.add(c.ID)
			r.jobID = c.ID
		}
		if meta := c.Channel; meta != nil && meta.Owner && c.LastAt.IsZero() && c.LastMessage == "" {
			c.LastAt = meta.CreatedAt
			c.LastMessage = i18n.Tf("You created this channel, “%s”.", c.Name)
		}
		r.chat.bind(c, c.ID == open, false, now)
		settingsA11yLabelC(r.row, r.chat.a11y) // the row is what AT sees
		if rejoin {
			r.chat.avatar.Reload()
		}
		r.row.SetVisible(true)
	}
}

// known returns the tab's value of a channel, or c itself when the tab (nil
// before the UI is built) has not loaded it.
func (t *channelsTab) known(c model.Chat) model.Chat {
	if t != nil {
		if i := slices.IndexFunc(t.all, func(o model.Chat) bool { return o.ID == c.ID }); i >= 0 {
			return t.all[i]
		}
	}
	return c
}

// opened moves the highlight to channel id, whose posts are read now.
func (t *channelsTab) opened(id string) {
	if t == nil {
		return
	}
	t.all = view.ClearUnread(t.all, id)
	t.browse.syncFollowed()
	t.render()
}

// chatUpdated applies a channel's new list value. A channel not listed
// reloads the list instead: the backend decides whether it is followed (an
// update of an unfollowed channel must not bring it back).
func (t *channelsTab) chatUpdated(c model.Chat) {
	if !t.loaded || (c.Kind != model.ChatNewsletter && !isChannelID(c.ID)) {
		return
	}
	if !slices.ContainsFunc(t.all, func(o model.Chat) bool { return o.ID == c.ID }) {
		t.scheduleReload()
		return
	}
	if c.Kind != model.ChatNewsletter {
		c.Kind = model.ChatNewsletter
	}
	if c.Channel == nil {
		c.Channel = t.known(c).Channel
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

// pictureUpdated reloads the avatar of channel jid (its picture arrived
// or changed; a cold AvatarPath returns "" and the picture follows as
// EventPictureUpdate).
func (t *channelsTab) pictureUpdated(jid string) {
	if jid == "" {
		return
	}
	t.browse.reloadPhoto(jid)
	for _, r := range t.rows {
		if r.jobID == jid {
			r.chat.avatar.Reload()
		}
	}
}

// muted applies a channel's mute switch (the row's bell).
func (t *channelsTab) muted(chatID string, on bool) {
	if !t.loaded || !slices.ContainsFunc(t.all, func(c model.Chat) bool { return c.ID == chatID }) {
		return
	}
	t.all = view.ApplyMuted(t.all, chatID, on)
	t.render()
}

// reset forgets the account's channels (logout).
func (t *channelsTab) reset() {
	t.stopLoad()
	t.stopTimer()
	t.searchDebounce.cancel()
	t.all, t.shownCs, t.loaded = nil, nil, false
	t.browse.reset()
	t.unread.reset()
	t.dropRows()
	t.setState(tabStateLoading)
}

// nowOf is c's clock (time.Now without one).
func nowOf(c *Context) time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
