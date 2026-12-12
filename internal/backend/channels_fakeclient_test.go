package backend

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// channelFakeWA adds the channel methods (waNewsletterClient) to fakeWA.
type channelFakeWA struct {
	*fakeWA

	cmu        sync.Mutex
	subscribed func(ctx context.Context) ([]*types.NewsletterMetadata, error)
	messages   func(ctx context.Context, jid types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error)
	live       func(ctx context.Context, jid types.JID) (time.Duration, error)
	fetches    []channelFetch // GetNewsletterMessages calls
	lives      []string       // NewsletterSubscribeLiveUpdates calls (JIDs)
}

// channelFetch is one GetNewsletterMessages call.
type channelFetch struct {
	JID   string
	Count int
}

var _ waNewsletterClient = (*channelFakeWA)(nil)

func (f *channelFakeWA) GetSubscribedNewsletters(ctx context.Context) ([]*types.NewsletterMetadata, error) {
	f.record("GetSubscribedNewsletters")
	f.cmu.Lock()
	g := f.subscribed
	f.cmu.Unlock()
	if g != nil {
		return g(ctx)
	}
	return []*types.NewsletterMetadata{}, nil
}

func (f *channelFakeWA) GetNewsletterMessages(ctx context.Context, jid types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
	f.record("GetNewsletterMessages")
	f.cmu.Lock()
	n := 0
	if p != nil {
		n = p.Count
	}
	f.fetches = append(f.fetches, channelFetch{jid.String(), n})
	g := f.messages
	f.cmu.Unlock()
	if g != nil {
		return g(ctx, jid, p)
	}
	return nil, nil
}

func (f *channelFakeWA) NewsletterSubscribeLiveUpdates(ctx context.Context, jid types.JID) (time.Duration, error) {
	f.record("NewsletterSubscribeLiveUpdates")
	f.cmu.Lock()
	f.lives = append(f.lives, jid.String())
	g := f.live
	f.cmu.Unlock()
	if g != nil {
		return g(ctx, jid)
	}
	return 5 * time.Minute, nil
}

func (f *channelFakeWA) fetchCalls() []channelFetch {
	f.cmu.Lock()
	defer f.cmu.Unlock()
	return append([]channelFetch(nil), f.fetches...)
}

func (f *channelFakeWA) liveCalls() []string {
	f.cmu.Lock()
	defer f.cmu.Unlock()
	return append([]string(nil), f.lives...)
}

func (f *channelFakeWA) set(fn func(f *channelFakeWA)) {
	f.cmu.Lock()
	defer f.cmu.Unlock()
	fn(f)
}

// newChannelFake is a paired, connected backend whose client follows the
// given channels (posts answers GetNewsletterMessages per channel JID).
func newChannelFake(t *testing.T, followed []*types.NewsletterMetadata, posts map[string][]*types.NewsletterMessage) (*Backend, *channelFakeWA) {
	t.Helper()
	oldGap := channelPreviewGap
	channelPreviewGap = 0
	t.Cleanup(func() { channelPreviewGap = oldGap })
	b, fk := newPairedFake(t)
	cf := &channelFakeWA{fakeWA: fk}
	cf.subscribed = func(context.Context) ([]*types.NewsletterMetadata, error) { return followed, nil }
	cf.messages = func(_ context.Context, jid types.JID, p *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error) {
		all := posts[jid.String()]
		if p != nil && p.Count > 0 && len(all) > p.Count {
			all = all[len(all)-p.Count:]
		}
		return all, nil
	}
	setClient(b, cf)
	b.now = func() time.Time { return t0.Add(time.Hour) }
	drain(b)
	return b, cf
}

// channelMeta is the metadata of a followed channel.
func channelMeta(id, name string, muted bool) *types.NewsletterMetadata {
	mute := types.NewsletterMuteOff
	if muted {
		mute = types.NewsletterMuteOn
	}
	return &types.NewsletterMetadata{
		ID:         jid(id),
		State:      types.WrappedNewsletterState{Type: types.NewsletterStateActive},
		ThreadMeta: types.NewsletterThreadMetadata{Name: types.NewsletterText{Text: name}, VerificationState: types.NewsletterVerificationStateVerified},
		ViewerMeta: &types.NewsletterViewerMetadata{Mute: mute, Role: types.NewsletterRoleSubscriber},
	}
}

// channelPost is a fetched channel post with text body.
func channelPost(id string, serverID int, at time.Time, body string) *types.NewsletterMessage {
	return &types.NewsletterMessage{MessageServerID: serverID, MessageID: id, Type: "text", Timestamp: at,
		Message: &waE2E.Message{Conversation: proto.String(body)}}
}
