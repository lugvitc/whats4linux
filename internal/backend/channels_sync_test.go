package backend

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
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
	waitTasks(b) // with posts stored the fetch runs in the background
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

// pictureServer serves images by request path (an unknown path: 404) and
// counts the requests.
type pictureServer struct {
	*httptest.Server
	hits atomic.Int32
}

func newPictureServer(t *testing.T, images map[string][]byte) *pictureServer {
	t.Helper()
	ps := &pictureServer{}
	ps.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ps.hits.Add(1)
		img, ok := images[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(img)
	}))
	t.Cleanup(ps.Close)
	return ps
}

// pictureMeta is channel id's metadata with picture pic.
func pictureMeta(id string, pic types.ProfilePictureInfo) *types.NewsletterMetadata {
	meta := channelMeta(id, "A", false)
	meta.ThreadMeta.Picture = &pic
	return meta
}

// pictureEvents drains the events and returns the picture updates' JIDs.
func pictureEvents(b *Backend) []string {
	var out []string
	for _, ev := range ofType(drain(b), model.EventPictureUpdate) {
		out = append(out, ev.JID)
	}
	return out
}

// A channel's metadata picture is cached and announced; the same picture
// is not downloaded again by later syncs, a new one replaces it. Name and
// mute are unchanged.
func TestStoreChannelMetaPicture(t *testing.T) {
	b, _ := newChannelFake(t, nil, nil)
	png, other := testPNG(t, 4, 4), testPNG(t, 5, 5)
	srv := newPictureServer(t, map[string][]byte{"/one": png, "/two": other, "/copy": other})
	sync := func(pic types.ProfilePictureInfo) (hits int32) {
		t.Helper()
		before := srv.hits.Load()
		if id := b.storeChannelMeta(pictureMeta(chanA, pic)); id != chanA {
			t.Fatalf("id %q", id)
		}
		waitTasks(b)
		return srv.hits.Load() - before
	}
	if n := sync(types.ProfilePictureInfo{URL: srv.URL + "/one?oh=token1"}); n != 1 {
		t.Fatalf("%d downloads of a new picture", n)
	}
	p, _, err := b.st().Avatar(chanA)
	if err != nil || p == "" {
		t.Fatalf("picture %q %v", p, err)
	}
	if evs := pictureEvents(b); !slices.Equal(evs, []string{chanA}) {
		t.Fatalf("picture events %v", evs)
	}
	// The same picture again (every list sync names it; its access token
	// changes): not downloaded, not rewritten, not announced.
	for _, q := range []string{"?oh=token1", "?oh=token2&oe=1", ""} {
		if n := sync(types.ProfilePictureInfo{URL: srv.URL + "/one" + q}); n != 0 {
			t.Fatalf("unchanged picture downloaded again (%q)", q)
		}
	}
	if p2, _, _ := b.st().Avatar(chanA); p2 != p {
		t.Fatalf("same picture rewritten %q -> %q", p, p2)
	}
	if evs := pictureEvents(b); len(evs) != 0 {
		t.Fatalf("unchanged picture announced %v", evs)
	}
	// A new picture replaces it and is announced.
	if n := sync(types.ProfilePictureInfo{URL: srv.URL + "/two"}); n != 1 {
		t.Fatalf("%d downloads of a changed picture", n)
	}
	p3, _, _ := b.st().Avatar(chanA)
	if p3 == p {
		t.Fatalf("picture not replaced: %q", p3)
	}
	if evs := pictureEvents(b); !slices.Equal(evs, []string{chanA}) {
		t.Fatalf("changed picture events %v", evs)
	}
	// The same image under another name: fetched, but neither rewritten
	// nor announced.
	if n := sync(types.ProfilePictureInfo{URL: srv.URL + "/copy"}); n != 1 {
		t.Fatalf("%d downloads of a renamed picture", n)
	}
	if p4, _, _ := b.st().Avatar(chanA); p4 != p3 {
		t.Fatalf("identical image rewritten %q -> %q", p3, p4)
	}
	if evs := pictureEvents(b); len(evs) != 0 {
		t.Fatalf("identical image announced %v", evs)
	}
	// The picture ID, when the metadata has one, decides alone.
	if n := sync(types.ProfilePictureInfo{ID: "7", URL: srv.URL + "/one"}); n != 1 {
		t.Fatalf("%d downloads of picture 7", n)
	}
	if n := sync(types.ProfilePictureInfo{ID: "7", URL: srv.URL + "/two"}); n != 0 {
		t.Fatal("picture 7 downloaded again from another URL")
	}
	if n := sync(types.ProfilePictureInfo{ID: "8", URL: srv.URL + "/two"}); n != 1 {
		t.Fatalf("%d downloads of picture 8", n)
	}
	drain(b)
	// Metadata without a usable picture changes nothing.
	for _, pic := range []types.ProfilePictureInfo{{}, {ID: "9"}, {DirectPath: "relative"}} {
		if n := sync(pic); n != 0 {
			t.Fatalf("%+v downloaded", pic)
		}
	}
	meta := channelMeta(chanA, "A", false) // no picture entry at all
	b.storeChannelMeta(meta)
	waitTasks(b)
	if p5, _, err := b.st().Avatar(chanA); err != nil || p5 == "" {
		t.Fatalf("picture dropped by metadata without one: %q %v", p5, err)
	}
	if evs := pictureEvents(b); len(evs) != 0 {
		t.Fatalf("events %v", evs)
	}
	if c := mustChat(t, b, chanA); c.Name != "A" || c.Muted {
		t.Fatalf("chat %+v", c)
	}
}

// A channel picture named by direct path (what newsletter metadata carries)
// is downloaded through the client; a failed download is tried again by
// the next sync that names the picture.
func TestStoreChannelMetaPictureDirectPath(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	const path = "/v/t61/pic.jpg?oh=token"
	var calls atomic.Int32
	fail := atomic.Bool{}
	fail.Store(true)
	png := testPNG(t, 4, 4)
	cf.downloadPath = func(_ context.Context, p string) ([]byte, error) {
		calls.Add(1)
		if p != path {
			t.Errorf("downloaded %q", p)
		}
		if fail.Load() {
			return nil, errors.New("status 503")
		}
		return png, nil
	}
	meta := pictureMeta(chanA, types.ProfilePictureInfo{ID: "1", Type: "IMAGE", DirectPath: path})
	b.storeChannelMeta(meta)
	waitTasks(b)
	if _, _, err := b.st().Avatar(chanA); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("avatar after a failed download: %v", err)
	}
	if evs := pictureEvents(b); calls.Load() != 1 || len(evs) != 0 {
		t.Fatalf("failed download: %d calls, events %v", calls.Load(), evs)
	}
	fail.Store(false)
	b.storeChannelMeta(meta)
	waitTasks(b)
	if p, _, err := b.st().Avatar(chanA); err != nil || p == "" || calls.Load() != 2 {
		t.Fatalf("retry: %q %v after %d calls", p, err, calls.Load())
	}
	if evs := pictureEvents(b); !slices.Equal(evs, []string{chanA}) {
		t.Fatalf("picture events %v", evs)
	}
	b.storeChannelMeta(meta)
	waitTasks(b)
	if calls.Load() != 2 {
		t.Fatalf("cached picture downloaded again: %d calls", calls.Load())
	}
	st := channelsOf(b.cur())
	st.mu.Lock()
	workers, queued := st.picWorkers, len(st.picQueue)
	st.mu.Unlock()
	if workers != 0 || queued != 0 {
		t.Fatalf("%d workers, %d queued after the sync", workers, queued)
	}
}

// A list sync that names many channels downloads their pictures a few at a
// time (channelPictureWorkers), each once, and later syncs download none.
func TestChannelPictureSyncBounded(t *testing.T) {
	const channels = 40
	var metas []*types.NewsletterMetadata
	ids := make([]string, channels)
	for i := range channels {
		ids[i] = "1203630000000001" + string(rune('0'+i/10)) + string(rune('0'+i%10)) + "@newsletter"
	}
	png := testPNG(t, 4, 4)
	var inFlight, peak, total atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := inFlight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		total.Add(1)
		time.Sleep(5 * time.Millisecond) // long enough for the others to pile up
		inFlight.Add(-1)
		_, _ = w.Write(png)
	}))
	defer srv.Close()
	for i, id := range ids {
		metas = append(metas, pictureMeta(id, types.ProfilePictureInfo{URL: srv.URL + "/" + string(rune('a'+i%26)) + id}))
	}
	b, _ := newChannelFake(t, metas, nil)
	var now atomic.Int64 // read by background tasks too
	now.Store(t0.Add(time.Hour).UnixNano())
	b.now = func() time.Time { return time.Unix(0, now.Load()) }
	ctx := context.Background()
	cs, err := b.ListChannels(ctx)
	if err != nil || len(cs) != channels {
		t.Fatalf("%d channels %v", len(cs), err)
	}
	waitTasks(b)
	if got := total.Load(); got != channels {
		t.Fatalf("%d downloads for %d channels", got, channels)
	}
	if p := peak.Load(); p > channelPictureWorkers {
		t.Fatalf("%d downloads at once, want at most %d", p, channelPictureWorkers)
	}
	for _, id := range ids {
		if p, _, err := b.st().Avatar(id); err != nil || p == "" {
			t.Fatalf("%s: picture %q %v", id, p, err)
		}
	}
	if evs := pictureEvents(b); len(evs) != channels {
		t.Fatalf("%d picture events", len(evs))
	}
	// The next list syncs name the same pictures: nothing is downloaded.
	for range 3 {
		now.Add(int64(channelListTTL + time.Second))
		if _, err := b.ListChannels(ctx); err != nil {
			t.Fatal(err)
		}
		waitTasks(b)
	}
	if got := total.Load(); got != channels {
		t.Fatalf("%d downloads after three more syncs, want %d", got, channels)
	}
	if evs := pictureEvents(b); len(evs) != 0 {
		t.Fatalf("picture events without a change: %v", evs)
	}
}

// A newer picture of a channel whose download is still queued replaces the
// queued one: the channel is downloaded once, with the newest picture.
func TestChannelPictureQueueKeepsNewest(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	release := make(chan struct{})
	started := make(chan string, 16)
	var mu sync.Mutex
	var got []string
	cf.downloadPath = func(ctx context.Context, p string) ([]byte, error) {
		started <- p
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		return testPNG(t, 2, len(p)), nil
	}
	// Fill every worker, then queue two pictures for one more channel.
	busy := []string{"120363000000000011@newsletter", "120363000000000012@newsletter", "120363000000000013@newsletter"}
	if len(busy) != channelPictureWorkers {
		t.Fatalf("test needs %d busy channels", channelPictureWorkers)
	}
	for i, id := range busy {
		b.storeChannelMeta(pictureMeta(id, types.ProfilePictureInfo{DirectPath: "/busy" + string(rune('0'+i))}))
	}
	for range busy {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("workers never started")
		}
	}
	b.storeChannelMeta(pictureMeta(chanA, types.ProfilePictureInfo{ID: "old", DirectPath: "/old"}))
	b.storeChannelMeta(pictureMeta(chanA, types.ProfilePictureInfo{ID: "new", DirectPath: "/new"}))
	st := channelsOf(b.cur())
	st.mu.Lock()
	workers, queued := st.picWorkers, len(st.picQueue)
	st.mu.Unlock()
	if workers != channelPictureWorkers || queued != 1 {
		t.Fatalf("%d workers, %d queued; want %d and 1", workers, queued, channelPictureWorkers)
	}
	close(release)
	waitTasks(b)
	mu.Lock()
	defer mu.Unlock()
	if slices.Contains(got, "/old") || !slices.Contains(got, "/new") || len(got) != channelPictureWorkers+1 {
		t.Fatalf("downloaded %q", got)
	}
}

// Logout ends the picture downloads of the old account: they are
// cancelled, nothing of theirs reaches the next session, and no worker is
// left behind.
func TestChannelPictureSyncEndsWithSession(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	ctx := context.Background()
	blocked := make(chan struct{}, 16)
	png := testPNG(t, 3, 3)
	cf.downloadPath = func(ctx context.Context, _ string) ([]byte, error) {
		blocked <- struct{}{}
		<-ctx.Done()
		time.Sleep(10 * time.Millisecond)
		return png, nil // a late success: it must not reach the next session
	}
	const channels = 8
	ids := make([]string, channels)
	for i := range channels {
		ids[i] = "12036300000000002" + string(rune('0'+i)) + "@newsletter"
		b.storeChannelMeta(pictureMeta(ids[i], types.ProfilePictureInfo{DirectPath: "/p" + string(rune('0'+i))}))
	}
	for range channelPictureWorkers {
		select {
		case <-blocked:
		case <-time.After(5 * time.Second):
			t.Fatal("downloads never started")
		}
	}
	old := channelsOf(b.cur())
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	done := make(chan error, 1)
	go func() { done <- b.Logout(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Logout waited for the picture downloads")
	}
	waitTasks(b)
	old.mu.Lock()
	workers := old.picWorkers
	old.mu.Unlock()
	if workers != 0 {
		t.Fatalf("%d picture workers of the old session still running", workers)
	}
	if n := len(blocked); n != 0 {
		t.Fatalf("%d more downloads started after the session ended", n)
	}
	for _, id := range ids {
		if _, _, err := b.st().Avatar(id); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: the old account's picture is in the new session (%v)", id, err)
		}
	}
	for _, ev := range eventsAfterLogout(t, drain(b)) {
		if ev.Type == model.EventPictureUpdate {
			t.Fatalf("old account's picture announced after logout: %+v", ev)
		}
	}
}

// Close does not wait for queued picture downloads: the running ones are
// cancelled and the rest never start.
func TestChannelPictureSyncEndsWithClose(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	var calls atomic.Int32
	blocked := make(chan struct{}, 16)
	cf.downloadPath = func(ctx context.Context, _ string) ([]byte, error) {
		calls.Add(1)
		blocked <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for i := range 10 {
		b.storeChannelMeta(pictureMeta("12036300000000003"+string(rune('0'+i))+"@newsletter",
			types.ProfilePictureInfo{DirectPath: "/p" + string(rune('0'+i))}))
	}
	for range channelPictureWorkers {
		select {
		case <-blocked:
		case <-time.After(5 * time.Second):
			t.Fatal("downloads never started")
		}
	}
	done := make(chan error, 1)
	go func() { done <- b.Close() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waited for the picture downloads")
	}
	if n := calls.Load(); n != channelPictureWorkers {
		t.Fatalf("%d downloads started, want only the %d running at Close", n, channelPictureWorkers)
	}
	// After Close nothing is queued or started.
	b.queueChannelPicture(chanA, &types.ProfilePictureInfo{DirectPath: "/late"})
	if n := calls.Load(); n != channelPictureWorkers {
		t.Fatalf("a download started after Close (%d)", n)
	}
}

// A picture that cannot be stored is neither announced nor reported as
// cached (so the next sync naming it tries again).
func TestChannelPictureStoreFailure(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	png := testPNG(t, 3, 3)
	cf.downloadPath = func(context.Context, string) ([]byte, error) { return png, nil }
	breakStore(t, b)
	if b.syncChannelPicture(b.cur(), chanA, &types.ProfilePictureInfo{ID: "1", DirectPath: "/p"}) {
		t.Fatal("picture reported cached on a broken store")
	}
	if evs := pictureEvents(b); len(evs) != 0 {
		t.Fatalf("unsaved picture announced %v", evs)
	}
}

func TestChannelPictureKey(t *testing.T) {
	for _, c := range []struct {
		pic  types.ProfilePictureInfo
		want string
	}{
		{types.ProfilePictureInfo{ID: "5", URL: "https://h/a?x=1", DirectPath: "/a?x=1"}, "id:5"},
		{types.ProfilePictureInfo{URL: "https://h/a.jpg?oh=1&oe=2"}, "ref:https://h/a.jpg"},
		{types.ProfilePictureInfo{URL: "https://h/a.jpg"}, "ref:https://h/a.jpg"},
		{types.ProfilePictureInfo{DirectPath: "/v/a.jpg?oh=1"}, "ref:/v/a.jpg"},
		{types.ProfilePictureInfo{}, "ref:"},
	} {
		if got := channelPictureKey(&c.pic); got != c.want {
			t.Errorf("%+v: key %q, want %q", c.pic, got, c.want)
		}
	}
}
