package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// A failed preview fetch is retried by the next pass; previews of a
// channel list never fetched this session are not attempted.
func TestChannelPreviewRetry(t *testing.T) {
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)},
		map[string][]*types.NewsletterMessage{chanA: {channelPost("a1", 1, t0, "hi")}})
	b.fetchChannelPreviews(b.cur()) // list unknown: nothing
	if n := len(cf.fetchCalls()); n != 0 {
		t.Fatalf("%d fetches before the list", n)
	}
	fail := true
	cf.set(func(f *channelFakeWA) {
		inner := f.messages
		f.messages = func(ctx context.Context, j types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			if fail {
				return nil, errors.New("boom")
			}
			return inner(ctx, j, p)
		}
	})
	if _, err := b.ListChannels(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	cf.set(func(*channelFakeWA) { fail = false })
	b.fetchChannelPreviews(b.cur())
	if c, err := b.st().Chat(chanA); err != nil || c.LastMessage != "hi" {
		t.Fatalf("preview after retry %+v %v", c, err)
	}
	if n := len(cf.fetchCalls()); n != 2 {
		t.Fatalf("%d fetches", n)
	}
	// Offline or for another session: nothing.
	cf.setConnected(false)
	b.fetchChannelPreviews(b.cur())
	cf.setConnected(true)
	b.fetchChannelPreviews(&session{})
	if n := len(cf.fetchCalls()); n != 2 {
		t.Fatalf("%d fetches", n)
	}
}

// Operations among fetched posts (a revoke) apply to stored posts; votes
// and protocol noise are skipped; a live fetch stores posts as new.
func TestStoreChannelPostsOps(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	ch := jid(chanA)
	if n := b.storeChannelPosts(ch, []*types.NewsletterMessage{channelPost("p1", 1, t0, "one")}, false); n != 1 {
		t.Fatalf("stored %d", n)
	}
	revoke := &types.NewsletterMessage{MessageServerID: 2, MessageID: "p2", Timestamp: t0.Add(time.Minute), Message: revokeOf("p1")}
	vote := &types.NewsletterMessage{MessageServerID: 3, MessageID: "p3", Timestamp: t0.Add(time.Minute),
		Message: &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{PollCreationMessageKey: mkey("p1")}}}
	noise := &types.NewsletterMessage{MessageServerID: 4, MessageID: "p4", Timestamp: t0.Add(time.Minute), Message: &waE2E.Message{}}
	same := channelPost("p5", 5, t0.Add(2*time.Minute), "five")
	same0 := channelPost("p6", 4, t0.Add(2*time.Minute), "six") // same time, lower server ID: first
	if n := b.storeChannelPosts(ch, []*types.NewsletterMessage{same, revoke, vote, noise, same0}, true); n != 2 {
		t.Fatalf("stored %d", n)
	}
	if m, err := b.st().Message(chanA, "p1"); err != nil || !m.Deleted {
		t.Fatalf("revoked %+v %v", m, err)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 2 || evs[0].Message.ID != "p6" || evs[1].Message.ID != "p5" {
		t.Fatalf("events %+v", evs)
	}
	// fetchNewChannelPosts: offline, another session, a failing fetch.
	cf.setConnected(false)
	b.fetchNewChannelPosts(b.cur(), ch, 10)
	cf.setConnected(true)
	b.fetchNewChannelPosts(&session{}, ch, 10)
	if n := len(cf.fetchCalls()); n != 0 {
		t.Fatalf("%d fetches", n)
	}
	cf.set(func(f *channelFakeWA) {
		f.messages = func(context.Context, types.JID, *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
			return nil, errors.New("boom")
		}
	})
	b.fetchNewChannelPosts(b.cur(), ch, 10)
	if n := len(cf.fetchCalls()); n != 1 {
		t.Fatalf("%d fetches", n)
	}
}

// Offline, a live subscription is kept for the reconnect; opening another
// channel replaces the pending renewal; an unparsable stored channel ends.
func TestChannelLiveEdges(t *testing.T) {
	oldMin := channelLiveMinRenew
	channelLiveMinRenew = time.Hour
	t.Cleanup(func() { channelLiveMinRenew = oldMin })
	b, cf := newChannelFake(t, nil, nil)
	s := b.cur()
	st := channelsOf(s)
	b.SetActiveChat(chanA)
	b.watchChannel(s, jid(chanA))
	waitTasks(b)
	st.mu.Lock()
	timer := st.live.timer
	st.mu.Unlock()
	if timer == nil {
		t.Fatal("no renewal scheduled")
	}
	b.SetActiveChat(chanB)
	b.watchChannel(s, jid(chanB))
	waitTasks(b)
	if timer.Stop() {
		t.Fatal("the old renewal still pending")
	}
	if got := cf.liveCalls(); len(got) != 2 || got[1] != chanB {
		t.Fatalf("live %v", got)
	}
	// Offline: nothing sent, the channel stays subscribed for Connected.
	cf.setConnected(false)
	st.mu.Lock()
	st.live.gen++
	gen := st.live.gen
	st.mu.Unlock()
	b.subscribeChannelLive(s, gen, false)
	st.mu.Lock()
	chat := st.live.chat
	st.mu.Unlock()
	if chat != chanB || len(cf.liveCalls()) != 2 {
		t.Fatalf("offline: chat %q calls %d", chat, len(cf.liveCalls()))
	}
	cf.setConnected(true)
	// An unparsable channel ends the subscription.
	st.mu.Lock()
	st.live.chat = "@@bad"
	st.mu.Unlock()
	b.subscribeChannelLive(s, gen, false)
	st.mu.Lock()
	chat = st.live.chat
	st.mu.Unlock()
	if chat != "" {
		t.Fatalf("bad chat kept: %q", chat)
	}
	// Nothing to resubscribe; a stale endLive changes nothing.
	b.resubscribeChannelLive(s)
	st.endLive(gen - 1)
	if b.sessCtx(&session{}) != b.ctx {
		t.Fatal("sessCtx without a session context")
	}
}

// Concurrent listings share one fetch of the followed list.
func TestListChannelsConcurrent(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	release := make(chan struct{})
	var list []*types.NewsletterMetadata
	for i := range 300 {
		list = append(list, channelMeta(fmt.Sprintf("1203630000%05d@newsletter", i), fmt.Sprintf("Channel %d", i), i%2 == 0))
	}
	cf.set(func(f *channelFakeWA) {
		f.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) {
			<-release
			return list, nil
		}
	})
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			_, err := b.ListChannels(context.Background())
			errs <- err
		})
	}
	waitFor(t, func() bool { return cf.count("GetSubscribedNewsletters") == 1 })
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := cf.count("GetSubscribedNewsletters"); n != 1 {
		t.Fatalf("%d list fetches", n)
	}
	cs, err := b.ListChannels(context.Background())
	if err != nil || len(cs) != 300 {
		t.Fatalf("%d channels %v", len(cs), err)
	}
	waitTasks(b)
}

// After Logout the old session's channel state is gone: a pending renewal
// and live updates of the old account do nothing.
func TestChannelStateEndsWithSession(t *testing.T) {
	b, cf := newChannelFake(t, []*types.NewsletterMetadata{channelMeta(chanA, "A", false)}, nil)
	old := b.cur()
	b.SetActiveChat(chanA)
	if _, err := b.FetchMessages(context.Background(), chanA, 50, nil); err != nil {
		t.Fatal(err)
	}
	waitTasks(b)
	n := len(cf.liveCalls())
	if err := b.Logout(context.Background()); err != nil && !errors.Is(err, model.ErrRestartNeeded) {
		t.Logf("logout: %v", err)
	}
	b.subscribeChannelLive(old, channelsOf(old).live.gen, true)
	channelEventHook(b, old, &events.NewsletterLiveUpdate{JID: jid(chanA), Messages: []*types.NewsletterMessage{{MessageID: "x"}}})
	waitTasks(b)
	if got := len(cf.liveCalls()); got != n {
		t.Fatalf("old session subscribed after logout: %d -> %d", n, got)
	}
}

// Reading a channel clears its unread count and sends whatsmeow's
// own-device "read-self" receipt (other devices see it read); never a
// view receipt, which would raise the post's view count.
func TestMarkReadChannelSendsReadSelf(t *testing.T) {
	b, cf := newChannelFake(t, nil, nil)
	b.storeChannelPosts(jid(chanA), []*types.NewsletterMessage{channelPost("p1", 1, t0, "one")}, true)
	if c, err := b.st().Chat(chanA); err != nil || c.Unread != 1 {
		t.Fatalf("unread %+v %v", c, err)
	}
	if err := b.MarkRead(context.Background(), chanA, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	got := cf.sentReceipts()
	if len(got) != 1 || got[0].rtype != types.ReceiptTypeReadSelf || got[0].chat.String() != chanA {
		t.Fatalf("receipts %+v", got)
	}
	for _, r := range got {
		if r.rtype == "view" {
			t.Fatalf("view receipt sent: %+v", r)
		}
	}
	if c, err := b.st().Chat(chanA); err != nil || c.Unread != 0 {
		t.Fatalf("unread after read %+v %v", c, err)
	}
}
