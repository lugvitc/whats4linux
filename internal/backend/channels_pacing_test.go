package backend

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const (
	chanD = "120363000000000004@newsletter"
	chanE = "120363000000000005@newsletter"
)

func fiveChannels() []*types.NewsletterMetadata {
	var out []*types.NewsletterMetadata
	for _, id := range []string{chanA, chanB, chanC, chanD, chanE} {
		out = append(out, channelMeta(id, id[len(id)-13:], false))
	}
	return out
}

// fetchedChannels is the channels of the recorded fetches of count n.
func fetchedChannels(cf *channelFakeWA, n int) []string {
	var out []string
	for _, f := range cf.fetchCalls() {
		if f.Count == n {
			out = append(out, f.JID)
		}
	}
	return out
}

// Previews are lazy: only channels without a stored post or whose preview
// (before the first fetch: newest stored post) is channelPreviewTTL old,
// one request every channelPreviewGap; within the TTL nothing is fetched.
func TestChannelPreviewsLazyAndPaced(t *testing.T) {
	b, cf := newChannelFake(t, fiveChannels(), nil)
	now := t0.Add(10 * time.Hour)
	b.now = func() time.Time { return now }
	channelPreviewGap = 20 * time.Millisecond
	var mu sync.Mutex
	var at []time.Time
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			mu.Lock()
			at = append(at, time.Now())
			mu.Unlock()
			return nil, nil
		}
	})
	storeChannel(t, b, chanA, "A")
	b.storeChannelPosts(jid(chanA), []*types.NewsletterMessage{channelPost("a1", 1, now.Add(-10*time.Minute), "fresh")}, false)
	storeChannel(t, b, chanB, "B")
	b.storeChannelPosts(jid(chanB), []*types.NewsletterMessage{channelPost("b1", 1, now.Add(-2*time.Hour), "stale")}, false)

	if _, err := b.ListChannels(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if got := fetchedChannels(cf, channelPreviewCount); !slices.Equal(got, []string{chanB, chanC, chanD, chanE}) {
		t.Fatalf("previews fetched for %v", got)
	}
	mu.Lock()
	for i := 1; i < len(at); i++ {
		if gap := at[i].Sub(at[i-1]); gap < channelPreviewGap {
			t.Fatalf("requests %d and %d only %v apart", i-1, i, gap)
		}
	}
	mu.Unlock()
	// Within the TTL (also for channels that have no post at all): nothing.
	b.fetchChannelPreviews(b.cur())
	if n := len(cf.fetchCalls()); n != 4 {
		t.Fatalf("%d fetches", n)
	}
	// An hour later every preview is due again.
	now = now.Add(channelPreviewTTL)
	b.fetchChannelPreviews(b.cur())
	if n := len(cf.fetchCalls()); n != 9 {
		t.Fatalf("%d fetches after the TTL", n)
	}
	// Clock moved back: due.
	now = now.Add(-3 * channelPreviewTTL)
	if !b.previewDue(channelsOf(b.cur()), chanA, now) {
		t.Fatal("preview from the future not due")
	}
}

// A rate limit ends the pass at once; other failures after
// channelPreviewMaxFails in a row; failed channels stay due.
func TestChannelPreviewsStopOnErrors(t *testing.T) {
	b, cf := newChannelFake(t, fiveChannels(), nil)
	fail := whatsmeow.ErrIQRateOverLimit
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			return nil, fail
		}
	})
	if err := b.syncChannelList(context.Background(), b.cur()); err != nil {
		t.Fatal(err)
	}
	b.fetchChannelPreviews(b.cur())
	if n := len(cf.fetchCalls()); n != 1 {
		t.Fatalf("rate limited: %d fetches", n)
	}
	fail = errors.New("boom")
	b.fetchChannelPreviews(b.cur())
	if n := len(cf.fetchCalls()); n != 1+channelPreviewMaxFails {
		t.Fatalf("failing: %d fetches", n)
	}
	// One success resets the count: A fails, B succeeds, C.. fail.
	calls := 0
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			calls++
			if calls == 2 {
				return nil, nil
			}
			return nil, fail
		}
	})
	b.fetchChannelPreviews(b.cur())
	if calls != 2+channelPreviewMaxFails {
		t.Fatalf("after a success: %d fetches", calls)
	}
	// A pass waiting between requests ends with the session.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if b.pause(&session{ctx: ctx}, time.Hour) {
		t.Fatal("pause outlived its session")
	}
	if !b.pause(b.cur(), 0) || !b.pause(b.cur(), time.Millisecond) {
		t.Fatal("pause of a live session")
	}
	if b.pause(&session{ctx: ctx}, 0) {
		t.Fatal("zero pause of an ended session")
	}
}

// After a reconnect the open channel is subscribed before (and not behind)
// the preview pass.
func TestConnectedResubscribesBeforePreviews(t *testing.T) {
	b, cf := newChannelFake(t, fiveChannels(), nil)
	gate := make(chan struct{})
	cf.set(func(f *channelFakeWA) {
		f.messages = func(ctx context.Context, _ types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			if p.Count == channelPreviewCount {
				select {
				case <-gate:
				case <-ctx.Done():
				}
			}
			return nil, nil
		}
	})
	b.SetActiveChat(chanA)
	if _, err := b.FetchMessages(context.Background(), chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	n := len(cf.liveCalls())
	b.handleEvent(&events.Connected{})
	waitFor(t, func() bool { return cf.count("GetNewsletterMessages") >= 2 }) // a preview is blocked
	waitFor(t, func() bool { return len(cf.liveCalls()) == n+1 })
	close(gate)
	waitTasks(b)
}

// With posts stored, opening a channel returns them at once and fetches in
// the background; new posts make the UI refresh (EventChatListRefresh).
func TestOpenChannelCachedReturnsAtOnce(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	storeChannel(t, b, chanA, "A")
	b.storeChannelPosts(jid(chanA), []*types.NewsletterMessage{channelPost("a1", 1, t0, "cached")}, false)
	gate := make(chan struct{})
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			<-gate
			return []*types.NewsletterMessage{channelPost("a1", 1, t0, "cached"), channelPost("a2", 2, t0.Add(time.Minute), "new")}, nil
		}
	})
	drain(b)
	type page struct {
		msgs []model.Message
		err  error
	}
	got := make(chan page, 1)
	go func() {
		msgs, err := b.FetchMessages(context.Background(), chanA, 50, nil)
		got <- page{msgs, err}
	}()
	select {
	case p := <-got:
		if p.err != nil || len(p.msgs) != 1 || p.msgs[0].ID != "a1" {
			t.Fatalf("cached page %+v %v", p.msgs, p.err)
		}
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("the cached page waited for the fetch")
	}
	close(gate)
	waitTasks(b)
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n != 1 {
		t.Fatalf("%d refreshes", n)
	}
	if msgs, _ := b.FetchMessages(context.Background(), chanA, 50, nil); len(msgs) != 2 {
		t.Fatalf("after refresh %d", len(msgs))
	}
	// Nothing new: no refresh; offline at fetch time: the claim is freed.
	b.now = func() time.Time { return t0.Add(time.Hour + channelPostsTTL + time.Second) }
	if _, err := b.FetchMessages(context.Background(), chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n != 0 {
		t.Fatalf("%d refreshes without new posts", n)
	}
	st := channelsOf(b.cur())
	cf.setConnected(false)
	st.unclaim(st.postsAt, chanA)
	st.claim(st.postsAt, chanA, 0, b.clock())
	b.refreshChannelPosts(b.cur(), jid(chanA))
	if !st.claim(st.postsAt, chanA, channelPostsTTL, b.clock()) {
		t.Fatal("claim kept after an offline refresh")
	}
}

// A channel opened while offline is subscribed and fetched once connected.
func TestChannelOpenedOfflineWatchedOnConnect(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	cf.setConnected(false)
	b.SetActiveChat(chanA)
	if _, err := b.FetchMessages(context.Background(), chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	if len(cf.liveCalls()) != 0 || len(cf.fetchCalls()) != 0 {
		t.Fatalf("offline: live %v fetches %v", cf.liveCalls(), cf.fetchCalls())
	}
	cf.setConnected(true)
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if got := cf.liveCalls(); !slices.Equal(got, []string{chanA}) {
		t.Fatalf("live %v", got)
	}
	if got := fetchedChannels(cf, channelPostsCount); !slices.Equal(got, []string{chanA}) {
		t.Fatalf("posts fetched for %v", got)
	}
}

// Live updates carry <message server_id=…> entries, possibly without an
// ID: a server ID newer than the newest known one (or any, while none is
// known) fetches the newest posts; older ones are count updates.
func TestChannelLiveUpdateServerIDs(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	b.storeChannelPosts(jid(chanA), []*types.NewsletterMessage{channelPost("a1", 1, t0, "x"), channelPost("a3", 3, t0, "y")}, false)
	upd := func(chat string, ids ...int) {
		var ms []*types.NewsletterMessage
		for _, id := range ids {
			ms = append(ms, &types.NewsletterMessage{MessageServerID: id})
		}
		b.handleEvent(&events.NewsletterLiveUpdate{JID: jid(chat), Messages: ms})
		waitTasks(b)
	}
	upd(chanA, 2, 3)
	if n := len(cf.fetchCalls()); n != 0 {
		t.Fatalf("count update fetched %d", n)
	}
	upd(chanA, 4)
	if got := cf.fetchCalls(); len(got) != 1 || got[0].JID != chanA {
		t.Fatalf("newer post: %+v", got)
	}
	upd(chanB, 1) // nothing known yet
	if got := cf.fetchCalls(); len(got) != 2 || got[1].JID != chanB {
		t.Fatalf("unknown channel: %+v", got)
	}
	// A live post (events.Message) moves the newest known server ID.
	b.handleEvent(&events.Message{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: jid(chanA), Sender: jid(chanA)},
		ID: "a9", ServerID: 9, Timestamp: t0}, Message: text("live")})
	upd(chanA, 5)
	if n := len(cf.fetchCalls()); n != 2 {
		t.Fatalf("older than a live post fetched: %d", n)
	}
}

// infoLog records Info and Debug lines too.
type infoLog struct{ recordLog }

func (l *infoLog) Infof(f string, a ...any)  { l.add("I "+f, a...) }
func (l *infoLog) Debugf(f string, a ...any) { l.add("D "+f, a...) }

// The blocklist loads once per session after connecting, so a blocked
// sender's live status is not announced; undecryptable messages are logged
// without content (Info for status@broadcast).
func TestStatusConnHook(t *testing.T) {
	b, bf := newBlockFake(t, blockList("h1", blkLID, blkPN))
	lg := &infoLog{recordLog{Logger: waLog.Noop}}
	b.log = lg
	b.now = func() time.Time { return t0.Add(time.Hour) }
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if n := bf.count("GetBlocklist"); n != 1 || !b.blocks().isLoaded() {
		t.Fatalf("blocklist fetched %d times, loaded %t", n, b.blocks().isLoaded())
	}
	drain(b)
	b.handleEvent(msgEvent(statusChatJID, blkPN, "blocked", false, t0, text("hidden")))
	if evs := statusEvents(b); len(evs) != 0 {
		t.Fatalf("blocked sender announced %+v", evs)
	}
	src := types.MessageSource{Chat: types.StatusBroadcastJID, Sender: jid(dm)}
	b.handleEvent(&events.UndecryptableMessage{Info: types.MessageInfo{MessageSource: src, ID: "u1"}, IsUnavailable: true})
	b.handleEvent(&events.UndecryptableMessage{Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: jid(dm), Sender: jid(dm)}, ID: "u2"},
		DecryptFailMode: events.DecryptFailHide})
	lg.mu.Lock()
	lines := strings.Join(lg.lines, "\n")
	lg.mu.Unlock()
	if !strings.Contains(lines, "I undecryptable message u1 in status@broadcast from "+dm+" (unavailable=true") ||
		!strings.Contains(lines, "D undecryptable message u2 in "+dm) {
		t.Fatalf("log:\n%s", lines)
	}
	// A failing load is logged; another session's Connected loads nothing.
	b2, bf2 := newBlockFake(t, nil)
	lg2 := &infoLog{recordLog{Logger: waLog.Noop}}
	b2.log = lg2
	bf2.setGet(func(context.Context, string) (*types.Blocklist, error) { return nil, errors.New("boom") })
	b2.loadBlocklistOnConnect(b2.cur())
	b2.loadBlocklistOnConnect(&session{})
	if n := bf2.count("GetBlocklist"); n != 1 {
		t.Fatalf("%d fetches", n)
	}
	lg2.mu.Lock()
	defer lg2.mu.Unlock()
	if len(lg2.lines) != 1 || !strings.Contains(lg2.lines[0], "blocklist") {
		t.Fatalf("log %v", lg2.lines)
	}
}

// A list fetch cut by a disconnect starts no backoff: the Connected of a
// quick reconnect still syncs the list.
func TestChannelListNoBackoffOnDisconnect(t *testing.T) {
	for _, cut := range []error{whatsmeow.ErrNotConnected, whatsmeow.ErrIQDisconnected,
		&whatsmeow.DisconnectedError{Action: "mex query"}} {
		b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, nil)
		fail := true
		cf.set(func(f *channelFakeWA) {
			f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) {
				if fail {
					return nil, cut
				}
				return []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, nil
			}
		})
		if _, err := b.ListChannels(context.Background()); err != nil {
			t.Fatal(err)
		}
		cf.set(func(*channelFakeWA) { fail = false })
		b.handleEvent(&events.Connected{}) // same instant: within any backoff
		waitTasks(b)
		if n := cf.count("GetSubscribedNewsletters"); n != 2 {
			t.Fatalf("%v: %d list fetches", cut, n)
		}
		if cs, err := b.ListChannels(context.Background()); err != nil || len(cs) != 1 {
			t.Fatalf("%v: channels %v %v", cut, cs, err)
		}
	}
}
