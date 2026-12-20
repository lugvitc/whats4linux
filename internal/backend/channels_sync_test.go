package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	chanA = "120363000000000001@newsletter"
	chanB = "120363000000000002@newsletter"
	chanC = "120363000000000003@newsletter" // stored, no longer followed
)

func channelIDs(cs []model.Chat) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	slices.Sort(out)
	return out
}

func storeChannel(t *testing.T, b *Backend, id, name string) {
	t.Helper()
	kind := model.ChatNewsletter
	if err := b.st().UpsertChat(store.ChatPatch{JID: id, Kind: &kind, Name: &name}); err != nil {
		t.Fatal(err)
	}
}

// ListChannels asks WhatsApp for the followed channels (nothing else
// lists them: history sync carries none) and stores each as a newsletter
// chat with its name and mute state; a stored channel that is no longer
// followed is left out. The followed list is fetched at most once per
// channelListTTL.
func TestListChannelsSyncsFollowed(t *testing.T) {
	ctx := context.Background()
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{
		channelMeta(chanA, "News \xff Daily", false),
		channelMeta(chanB, "Muted", true),
		nil,
		channelMeta("123@g.us", "not a channel", false),
		{ID: jid(chanA)}, // duplicate without metadata: keeps the name
	}, nil)
	storeChannel(t, b, chanC, "Unfollowed")
	// Read by background preview fetches too: keep it race-free.
	var now atomic.Int64
	now.Store(t0.Add(time.Hour).UnixNano())
	b.now = func() time.Time { return time.Unix(0, now.Load()) }

	cs, err := b.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := channelIDs(cs); !slices.Equal(got, []string{chanA, chanB}) {
		t.Fatalf("channels %v", got)
	}
	for _, c := range cs {
		switch c.ID {
		case chanA:
			if c.Name != "News � Daily" || c.Muted || c.Kind != model.ChatNewsletter {
				t.Fatalf("A %+v", c)
			}
		case chanB:
			if c.Name != "Muted" || !c.Muted {
				t.Fatalf("B %+v", c)
			}
		}
	}
	if c, err := b.st().Chat("123@g.us"); err == nil && c.Kind == model.ChatNewsletter {
		t.Fatal("a group stored as a channel")
	}
	// Channels stay out of the chat list.
	chats, err := b.ListChats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chats {
		if strings.HasSuffix(c.ID, "@newsletter") {
			t.Fatalf("channel in chat list: %+v", c)
		}
	}
	// Within the TTL: no second fetch.
	if _, err := b.ListChannels(ctx); err != nil || cf.count("GetSubscribedNewsletters") != 1 {
		t.Fatalf("fetches %d %v", cf.count("GetSubscribedNewsletters"), err)
	}
	// The server's mute is authoritative both ways: a local mute of A
	// (server: off) is undone, B unmuted on the server is unmuted.
	if err := b.applyMute(chanA, true, 0); err != nil {
		t.Fatal(err)
	}
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) {
			return []*types.NewsletterMetadata{channelMeta(chanA, "A", false), channelMeta(chanB, "B", false)}, nil
		}
	})
	now.Add(int64(channelListTTL + time.Second))
	cs, err = b.ListChannels(ctx)
	if err != nil || cf.count("GetSubscribedNewsletters") != 2 {
		t.Fatalf("after TTL: fetches %d %v", cf.count("GetSubscribedNewsletters"), err)
	}
	for _, c := range cs {
		if c.Muted {
			t.Fatalf("server mute off not applied: %+v", c)
		}
	}
	waitTasks(b)
}

// Offline, failing or malformed fetches never hide stored channels.
func TestListChannelsFallsBackToStore(t *testing.T) {
	ctx := context.Background()
	b, cf := newChannelFake(t, nil, nil)
	storeChannel(t, b, chanA, "A")
	storeChannel(t, b, chanC, "C")
	want := []string{chanA, chanC}

	cf.setConnected(false)
	if cs, err := b.ListChannels(ctx); err != nil || !slices.Equal(channelIDs(cs), want) {
		t.Fatalf("offline %v %v", channelIDs(cs), err)
	}
	if cf.count("GetSubscribedNewsletters") != 0 {
		t.Fatal("offline fetch")
	}
	cf.setConnected(true)
	now := t0.Add(time.Hour)
	b.now = func() time.Time { return now }
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) { return nil, errors.New("boom") }
	})
	if cs, err := b.ListChannels(ctx); err != nil || !slices.Equal(channelIDs(cs), want) {
		t.Fatalf("failed fetch %v %v", channelIDs(cs), err)
	}
	// Failures back off: 30 s, then doubling up to 5 min.
	fetches := func() int { return cf.count("GetSubscribedNewsletters") }
	for i, wait := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		n := fetches()
		now = now.Add(wait - time.Second)
		if _, err := b.ListChannels(ctx); err != nil || fetches() != n {
			t.Fatalf("failure %d: fetched within the %v backoff (%v)", i+1, wait, err)
		}
		now = now.Add(time.Second)
		if _, err := b.ListChannels(ctx); err != nil || fetches() != n+1 {
			t.Fatalf("failure %d: not retried after the %v backoff (%v)", i+1, wait, err)
		}
	}
	// A cancelled caller does not count as a failure.
	now = now.Add(5 * time.Minute)
	cctx, cancel := context.WithCancel(ctx)
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) {
			cancel()
			return nil, context.Canceled
		}
	})
	_, _ = b.ListChannels(cctx)
	// A success clears the backoff; a response without the list hides nothing.
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) { return nil, nil }
	})
	n := fetches()
	if cs, err := b.ListChannels(ctx); err != nil || !slices.Equal(channelIDs(cs), want) || fetches() != n+1 {
		t.Fatalf("missing list %v %v %d", channelIDs(cs), err, fetches()-n)
	}
	if st := channelsOf(b.cur()); st.listBackoff != 0 || !st.listRetryAt.IsZero() {
		t.Fatalf("backoff kept after success: %v %v", st.listBackoff, st.listRetryAt)
	}
	// An empty (but present) list means nothing is followed.
	now = now.Add(2 * channelListTTL)
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) { return []*types.NewsletterMetadata{}, nil }
	})
	if cs, err := b.ListChannels(ctx); err != nil || len(cs) != 0 {
		t.Fatalf("unfollowed all: %v %v", channelIDs(cs), err)
	}
	waitTasks(b)
}

// A client without the channel methods lists the stored channels.
func TestListChannelsUnsupportedClient(t *testing.T) {
	b, _ := newPairedFake(t)
	storeChannel(t, b, chanA, "A")
	if cs, err := b.ListChannels(context.Background()); err != nil || !slices.Equal(channelIDs(cs), []string{chanA}) {
		t.Fatalf("%v %v", channelIDs(cs), err)
	}
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if _, err := b.FetchMessages(context.Background(), chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.syncChannelList(context.Background(), b.cur()); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("sync on unsupported client: %v", err)
	}
}

// After connecting, the followed channels are synced in the background and
// each one's newest post is fetched for its preview (stored quietly: no
// unread count, no notification); the Channels tab is told to reload.
func TestChannelSyncAfterConnect(t *testing.T) {
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false), channelMeta(chanB, "B", false)},
		map[string][]*types.NewsletterMessage{
			chanA: {channelPost("a1", 100, t0.Add(-2*time.Hour), "older"), channelPost("a2", 101, t0, "newest A")},
		})
	rec := &notifyRecorder{}
	b.notify = rec.notify
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	cs, err := b.ListChannels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := channelIDs(cs); !slices.Equal(got, []string{chanA, chanB}) {
		t.Fatalf("channels %v", got)
	}
	for _, c := range cs {
		if c.ID == chanA && (c.LastMessage != "newest A" || c.Unread != 0 || !c.LastAt.Equal(t0)) {
			t.Fatalf("preview %+v", c)
		}
	}
	if got := cf.fetchCalls(); !slices.Equal(got, []channelFetch{{chanA, channelPreviewCount}, {chanB, channelPreviewCount}}) {
		t.Fatalf("fetches %+v", got)
	}
	if cf.count("GetSubscribedNewsletters") != 1 {
		t.Fatalf("list fetched %d times", cf.count("GetSubscribedNewsletters"))
	}
	evs := drain(b)
	if len(ofType(evs, model.EventChatListRefresh)) == 0 {
		t.Fatal("no chat list refresh")
	}
	if n := len(ofType(evs, model.EventNewMessage)); n != 0 {
		t.Fatalf("%d new-message events for previews", n)
	}
	if rec.count() != 0 {
		t.Fatal("preview notified")
	}
	// A reconnect within the TTLs fetches nothing again.
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if cf.count("GetSubscribedNewsletters") != 1 || len(cf.fetchCalls()) != 2 {
		t.Fatalf("reconnect refetched: %d %d", cf.count("GetSubscribedNewsletters"), len(cf.fetchCalls()))
	}
}

// Opening a channel fetches its recent posts (history sync has none) into
// the store and returns them oldest first; the fetch is not repeated within
// channelPostsTTL. Paging back past them never asks the phone (it has no
// channel history to send). Nothing is sent that counts as a view.
func TestOpenChannelFetchesRecentPosts(t *testing.T) {
	ctx := context.Background()
	var posts []*types.NewsletterMessage
	for i := range 60 {
		posts = append(posts, channelPost("p"+string(rune('A'+i/26))+string(rune('a'+i%26)), 1000+i, t0.Add(time.Duration(i)*time.Minute), "post"))
	}
	posts = append(posts, nil, &types.NewsletterMessage{MessageID: "nobody"}, &types.NewsletterMessage{MessageID: "", Message: posts[0].Message},
		&types.NewsletterMessage{MessageID: "notime", Message: posts[0].Message})
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, map[string][]*types.NewsletterMessage{chanA: posts})
	cf.set(func(f *channelFakeWA) {
		inner := f.messages
		f.messages = func(ctx context.Context, j types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			out, err := inner(ctx, j, &whatsmeow.GetNewsletterMessagesParams{Count: 64})
			return out, err
		}
	})
	storeChannel(t, b, chanA, "A")
	msgs, err := b.FetchMessages(ctx, chanA, 50, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cf.fetchCalls(); len(got) != 1 || got[0] != (channelFetch{chanA, channelPostsCount}) {
		t.Fatalf("fetches %+v", got)
	}
	if len(msgs) != 50 || msgs[0].ID != "pAk" || msgs[49].ID != "pCh" || msgs[49].SenderID != chanA || msgs[49].FromMe {
		t.Fatalf("messages %d %+v", len(msgs), msgs[len(msgs)-1])
	}
	if _, err := b.st().Message(chanA, "notime"); err == nil {
		t.Fatal("post without a time stored")
	}
	// Again within the TTL: store only.
	if _, err := b.FetchMessages(ctx, chanA, 50, nil); err != nil || len(cf.fetchCalls()) != 1 {
		t.Fatalf("refetched: %d %v", len(cf.fetchCalls()), err)
	}
	// Paging back: no on-demand history request to the phone.
	c := model.CursorOf(msgs[0])
	older, err := b.FetchMessages(ctx, chanA, 50, &c)
	if err != nil || len(older) != 10 || cf.count("SendPeerMessage") != 0 {
		t.Fatalf("older %d %v peer=%d", len(older), err, cf.count("SendPeerMessage"))
	}
	// No receipts of any kind, no unread count, no notification events.
	if got := cf.sentReceipts(); len(got) != 0 {
		t.Fatalf("receipts %+v", got)
	}
	if ch, err := b.st().Chat(chanA); err != nil || ch.Unread != 0 {
		t.Fatalf("chat %+v %v", ch, err)
	}
	// A failed fetch is logged and the stored posts are returned.
	b.now = func() time.Time { return t0.Add(time.Hour + channelPostsTTL + time.Second) }
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			return nil, errors.New("boom")
		}
	})
	if msgs, err := b.FetchMessages(ctx, chanA, 50, nil); err != nil || len(msgs) != 50 {
		t.Fatalf("after failed fetch %d %v", len(msgs), err)
	}
	// Not a channel, or offline: no fetch.
	cf.setConnected(false)
	if _, err := b.FetchMessages(ctx, chanB, 50, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.FetchMessages(ctx, dm, 50, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(cf.fetchCalls()); n != 2 {
		t.Fatalf("%d fetches", n)
	}
	waitTasks(b)
}

// The open channel is subscribed to live updates, renewed before the
// returned duration ends while it stays open and dropped once another chat
// is open; a live update naming an unknown post fetches it (stored live:
// EventNewMessage). Logout ends the subscription.
func TestChannelLiveUpdates(t *testing.T) {
	ctx := context.Background()
	oldMin := channelLiveMinRenew
	channelLiveMinRenew = 5 * time.Millisecond
	t.Cleanup(func() { channelLiveMinRenew = oldMin })
	posts := map[string][]*types.NewsletterMessage{chanA: {channelPost("a1", 1, t0, "first")}}
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, posts)
	cf.set(func(f *channelFakeWA) {
		f.live = func(context.Context, types.JID) (time.Duration, error) { return 10 * time.Millisecond, nil }
	})
	b.SetActiveChat(chanA)
	if _, err := b.FetchMessages(ctx, chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(cf.liveCalls()) >= 3 })
	// Opening it again while subscribed does not subscribe twice at once.
	if _, err := b.FetchMessages(ctx, chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	b.SetActiveChat(dm)
	time.Sleep(50 * time.Millisecond)
	n := len(cf.liveCalls())
	time.Sleep(50 * time.Millisecond)
	if got := len(cf.liveCalls()); got != n {
		t.Fatalf("renewed after the channel closed: %d -> %d", n, got)
	}
	for _, j := range cf.liveCalls() {
		if j != chanA {
			t.Fatalf("subscribed %s", j)
		}
	}
	drain(b)

	// A live update with a post we do not have fetches the newest posts.
	posts[chanA] = append(posts[chanA], channelPost("a2", 2, t0.Add(time.Minute), "second"))
	b.handleEvent(&events.NewsletterLiveUpdate{JID: jid(chanA), Time: t0, Messages: []*types.NewsletterMessage{
		{MessageServerID: 1, MessageID: "a1"}, {MessageServerID: 2, MessageID: "a2"}, nil}})
	waitTasks(b)
	if m, err := b.st().Message(chanA, "a2"); err != nil || m.Text != "second" {
		t.Fatalf("a2 %+v %v", m, err)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message.ID != "a2" {
		t.Fatalf("new message events %+v", evs)
	}
	// Known posts only (view/reaction counts): no fetch.
	before := len(cf.fetchCalls())
	b.handleEvent(&events.NewsletterLiveUpdate{JID: jid(chanA), Messages: []*types.NewsletterMessage{{MessageID: "a2"}}})
	b.handleEvent(&events.NewsletterLiveUpdate{JID: jid(dm), Messages: []*types.NewsletterMessage{{MessageID: "zz"}}})
	waitTasks(b)
	if got := len(cf.fetchCalls()); got != before {
		t.Fatalf("fetched for known posts: %d -> %d", before, got)
	}

	// A failing subscription is not renewed; a zero duration neither.
	cf.set(func(f *channelFakeWA) {
		f.live = func(context.Context, types.JID) (time.Duration, error) { return 0, errors.New("nope") }
	})
	b.SetActiveChat(chanB)
	if _, err := b.FetchMessages(ctx, chanB, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	cf.set(func(f *channelFakeWA) {
		f.live = func(context.Context, types.JID) (time.Duration, error) { return 0, nil }
	})
	b.SetActiveChat(chanA)
	b.now = func() time.Time { return t0.Add(time.Hour + channelPostsTTL + time.Second) }
	if _, err := b.FetchMessages(ctx, chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	n = len(cf.liveCalls())
	time.Sleep(30 * time.Millisecond)
	if got := len(cf.liveCalls()); got != n {
		t.Fatalf("zero duration renewed: %d -> %d", n, got)
	}
	// After a reconnect the open channel is subscribed again.
	cf.set(func(f *channelFakeWA) {
		f.live = func(context.Context, types.JID) (time.Duration, error) { return time.Hour, nil }
	})
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if got := cf.liveCalls(); got[len(got)-1] != chanA || len(got) != n+1 {
		t.Fatalf("resubscribe after reconnect: %v", got)
	}
	// A renewal for a session that is not current does nothing.
	b.subscribeChannelLive(&session{}, 1, true)
	if got := len(cf.liveCalls()); got != n+1 {
		t.Fatalf("stale session subscribed: %d", got)
	}
}

// Follow, unfollow and mute changes made on another device arrive as
// notifications and update the list at once.
func TestChannelNotifications(t *testing.T) {
	ctx := context.Background()
	b, _ := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, nil)
	if _, err := b.ListChannels(ctx); err != nil {
		t.Fatal(err)
	}
	drain(b)
	b.handleEvent(&events.NewsletterJoin{NewsletterMetadata: *channelMeta(chanB, "Joined", false)})
	b.handleEvent(&events.NewsletterMuteChange{ID: jid(chanB), Mute: types.NewsletterMuteOn})
	b.handleEvent(&events.NewsletterLeave{ID: jid(chanA), Role: types.NewsletterRoleGuest})
	b.handleEvent(&events.NewsletterJoin{NewsletterMetadata: types.NewsletterMetadata{ID: jid("1@g.us")}})
	b.handleEvent(&events.NewsletterMuteChange{ID: jid(chanC), Mute: types.NewsletterMuteOff})
	cs, err := b.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := channelIDs(cs); !slices.Equal(got, []string{chanB}) || cs[0].Name != "Joined" || !cs[0].Muted {
		t.Fatalf("channels %+v", cs)
	}
	if n := len(ofType(drain(b), model.EventChatListRefresh)); n < 2 {
		t.Fatalf("%d refreshes", n)
	}
	// Unmuted elsewhere.
	b.handleEvent(&events.NewsletterMuteChange{ID: jid(chanB), Mute: types.NewsletterMuteOff})
	if c, err := b.st().Chat(chanB); err != nil || c.Muted {
		t.Fatalf("unmute %+v %v", c, err)
	}
}

// A channel's metadata picture is cached and announced; the same image is
// not announced again, a new one replaces it. Name and mute are unchanged.
func TestStoreChannelMetaPicture(t *testing.T) {
	b, _ := newChannelFake(t, nil, nil)
	png, other := testPNG(t, 4, 4), testPNG(t, 5, 5)
	images := map[string][]byte{"/one": png, "/two": other}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(images[r.URL.Path])
	}))
	defer srv.Close()
	meta := channelMeta(chanA, "A", false)
	meta.ThreadMeta.Picture = &types.ProfilePictureInfo{URL: srv.URL + "/one"}
	if id := b.storeChannelMeta(meta); id != chanA {
		t.Fatalf("id %q", id)
	}
	waitTasks(b)
	p, _, err := b.st().Avatar(chanA)
	if err != nil || p == "" {
		t.Fatalf("picture %q %v", p, err)
	}
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 || evs[0].JID != chanA {
		t.Fatalf("picture events %+v", evs)
	}
	// The same picture again: not rewritten, not announced.
	b.storeChannelMeta(meta)
	waitTasks(b)
	if p2, _, _ := b.st().Avatar(chanA); p2 != p {
		t.Fatalf("same picture rewritten %q -> %q", p, p2)
	}
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 0 {
		t.Fatalf("unchanged picture announced %+v", evs)
	}
	// A new picture replaces it and is announced.
	meta.ThreadMeta.Picture = &types.ProfilePictureInfo{URL: srv.URL + "/two"}
	b.storeChannelMeta(meta)
	waitTasks(b)
	if p3, _, _ := b.st().Avatar(chanA); p3 == p {
		t.Fatalf("picture not replaced: %q", p3)
	}
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 || evs[0].JID != chanA {
		t.Fatalf("changed picture events %+v", evs)
	}
	if c := mustChat(t, b, chanA); c.Name != "A" || c.Muted {
		t.Fatalf("chat %+v", c)
	}
}
