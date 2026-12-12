package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Channels (newsletters). Nothing a linked device receives lists the
// channels the account follows — history sync carries none and their
// posts are not pushed as messages — so, like WhatsApp Web, the backend
// asks for them:
//
//   - the followed list (GetSubscribedNewsletters) after connecting and
//     when the Channels tab lists them, at most once per channelListTTL;
//     each channel is stored as a ChatNewsletter chat (name, mute);
//   - each followed channel's newest post for its preview, in the
//     background after a list sync (at most once per channelListTTL);
//   - the recent posts of a channel when it is opened (FetchMessages),
//     at most once per channelPostsTTL;
//   - live updates of the open channel (NewsletterSubscribeLiveUpdates,
//     renewed before the lease ends while it stays open); a live update
//     naming a post we do not have fetches the newest posts.
//
// Privacy: these are plain queries. No view receipt is ever sent (whatsmeow
// sends one only from NewsletterMarkViewed, which is not used), so reading
// a channel here does not raise its view counts.
//
// A channel unfollowed elsewhere is hidden, not deleted: its posts stay in
// the store (re-following shows them again), and ListChannels leaves out
// stored channels missing from this session's followed list (or named by
// a leave notification). Offline, before the first sync, every stored
// channel is listed.

const (
	// channelListTTL bounds how often the followed list and the previews
	// are fetched (tab switches and reconnects reuse the last result).
	channelListTTL = 5 * time.Minute
	// channelPostsTTL bounds how often an opened channel's posts are fetched.
	channelPostsTTL = 2 * time.Minute
	// channelPostsCount is how many recent posts opening a channel fetches.
	channelPostsCount = 50
	// channelPreviewCount is how many posts a preview fetch asks for.
	channelPreviewCount = 1
	// channelLiveFetchCount is the least a live update's fetch asks for.
	channelLiveFetchCount = 10
	// channelNetTimeout bounds each channel query.
	channelNetTimeout = 10 * time.Second
)

// channelLiveMinRenew is the shortest wait before renewing a live-updates
// lease (a variable so tests can shorten it).
var channelLiveMinRenew = 30 * time.Second

// waNewsletterClient is the part of *whatsmeow.Client the channel sync uses
// beyond waClient (asserted like waGroupClient, so client.go stays as is).
type waNewsletterClient interface {
	GetSubscribedNewsletters(ctx context.Context) ([]*types.NewsletterMetadata, error)
	GetNewsletterMessages(ctx context.Context, jid types.JID, params *whatsmeow.GetNewsletterMessagesParams) ([]*types.NewsletterMessage, error)
	NewsletterSubscribeLiveUpdates(ctx context.Context, jid types.JID) (time.Duration, error)
}

var _ waNewsletterClient = waAdapter{}

// newsletterClient returns c as a waNewsletterClient, or an error wrapping
// model.ErrUnsupported.
func newsletterClient(c waClient) (waNewsletterClient, error) {
	if nc, ok := c.(waNewsletterClient); ok {
		return nc, nil
	}
	return nil, fmt.Errorf("%w: client cannot list channels", model.ErrUnsupported)
}

func init() { registerEventHook(channelEventHook) }

type channelStateKey struct{}

// channelState is a session's channel sync state.
type channelState struct {
	mu         sync.Mutex
	listedAt   time.Time       // last successful list fetch; zero = none
	followed   map[string]bool // last fetched list; nil = unknown
	left       map[string]bool // unfollowed per notification since
	listing    bool            // a list fetch runs
	previewing bool            // a preview pass runs
	postsAt    map[string]time.Time
	previewAt  map[string]time.Time
	liveFetch  map[string]bool // live-update fetches running

	live struct {
		chat  string // the subscribed channel; "" = none
		gen   uint64
		timer *time.Timer // the next renewal
	}
}

func channelsOf(s *session) *channelState {
	return sessionValue(s, channelStateKey{}, func() *channelState {
		return &channelState{postsAt: map[string]time.Time{}, previewAt: map[string]time.Time{},
			left: map[string]bool{}, liveFetch: map[string]bool{}}
	})
}

// shows reports whether stored channel id belongs in the list.
func (st *channelState) shows(id string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return !st.left[id] && (st.followed == nil || st.followed[id])
}

// claim marks key in at as fetched now and reports true when its last
// fetch is at least ttl old (or never happened).
func (st *channelState) claim(at map[string]time.Time, key string, ttl time.Duration, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if last, ok := at[key]; ok && now.Sub(last) < ttl && !now.Before(last) {
		return false
	}
	at[key] = now
	return true
}

func (st *channelState) unclaim(at map[string]time.Time, key string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(at, key)
}

// sessCtx is the context that ends with session s.
func (b *Backend) sessCtx(s *session) context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return b.ctx
}

// channelListDue reports whether the followed list should be fetched.
func (b *Backend) channelListDue(s *session) bool {
	st := channelsOf(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	now := b.clock()
	return st.listedAt.IsZero() || now.Sub(st.listedAt) >= channelListTTL || now.Before(st.listedAt)
}

// syncChannelList fetches the followed channels and stores each one. A
// fetch already running makes this a no-op. Network and disk I/O.
func (b *Backend) syncChannelList(ctx context.Context, s *session) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	nc, err := newsletterClient(client)
	if err != nil {
		return err
	}
	if !client.IsConnected() {
		return whatsmeow.ErrNotConnected
	}
	st := channelsOf(s)
	st.mu.Lock()
	if st.listing {
		st.mu.Unlock()
		return nil
	}
	st.listing = true
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.listing = false
		st.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
	defer cancel()
	list, err := nc.GetSubscribedNewsletters(ctx)
	if err != nil {
		return fmt.Errorf("followed channels: %w", err)
	}
	followed := map[string]bool{}
	for _, meta := range list {
		if id := b.storeChannelMeta(meta); id != "" {
			followed[id] = true
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.listedAt = b.clock()
	if list != nil { // a response without the list proves nothing
		st.followed = followed
		for id := range followed {
			delete(st.left, id)
		}
	}
	return nil
}

// storeChannelMeta stores a followed channel as a newsletter chat (name
// when known; muted when the server says so — a local mute is never
// undone here) and returns its JID ("" when meta is no channel).
func (b *Backend) storeChannelMeta(meta *types.NewsletterMetadata) string {
	if meta == nil || meta.ID.Server != types.NewsletterServer || meta.ID.User == "" {
		return ""
	}
	id := meta.ID.ToNonAD().String()
	kind := model.ChatNewsletter
	p := store.ChatPatch{JID: id, Kind: &kind}
	if name := validUTF8(meta.ThreadMeta.Name.Text); name != "" {
		p.Name = &name
	}
	if vm := meta.ViewerMeta; vm != nil && vm.Mute == types.NewsletterMuteOn {
		if old, err := b.st().Chat(id); err != nil || !old.Muted {
			forever := store.MuteForever
			p.MutedUntil = &forever
		}
	}
	if err := b.st().UpsertChat(p); err != nil {
		b.log.Warnf("store channel %s: %v", id, err)
	}
	b.chatMu.Lock()
	b.kindKnown[id] = true
	b.chatMu.Unlock()
	return id
}

// fetchChannelPreviews fetches the newest post of each followed channel
// whose preview is older than channelListTTL, one at a time, and asks the
// UI to reload the list when any was stored. Background task.
func (b *Backend) fetchChannelPreviews(s *session) {
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil || b.cur() != s || !connected(client) {
		return
	}
	st := channelsOf(s)
	st.mu.Lock()
	if st.previewing || st.followed == nil {
		st.mu.Unlock()
		return
	}
	st.previewing = true
	ids := make([]string, 0, len(st.followed))
	for id := range st.followed {
		ids = append(ids, id)
	}
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.previewing = false
		st.mu.Unlock()
	}()
	slices.Sort(ids)
	stored := 0
	for _, id := range ids {
		ctx := b.sessCtx(s)
		if ctx.Err() != nil || b.cur() != s || !client.IsConnected() {
			break
		}
		if !st.claim(st.previewAt, id, channelListTTL, b.clock()) {
			continue
		}
		j, err := types.ParseJID(id)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
		msgs, err := nc.GetNewsletterMessages(ctx, j, &whatsmeow.GetNewsletterMessagesParams{Count: channelPreviewCount})
		cancel()
		if err != nil {
			st.unclaim(st.previewAt, id)
			b.log.Debugf("channel preview %s: %v", id, err)
			continue
		}
		stored += b.storeChannelPosts(j, msgs, false)
	}
	if stored > 0 {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// storeChannelPosts stores fetched channel posts (oldest first; posts
// without content, ID or time are skipped) through the normal conversion:
// quietly when live is false (no events, unread counts or notifications),
// as new messages otherwise. It returns how many were stored.
func (b *Backend) storeChannelPosts(chat types.JID, msgs []*types.NewsletterMessage, live bool) int {
	posts := make([]*types.NewsletterMessage, 0, len(msgs))
	for _, nm := range msgs {
		if nm != nil && nm.Message != nil && nm.MessageID != "" && !nm.Timestamp.IsZero() {
			posts = append(posts, nm)
		}
	}
	sort.SliceStable(posts, func(i, j int) bool {
		if !posts[i].Timestamp.Equal(posts[j].Timestamp) {
			return posts[i].Timestamp.Before(posts[j].Timestamp)
		}
		return posts[i].MessageServerID < posts[j].MessageServerID
	})
	chat = chat.ToNonAD()
	stored := 0
	var ops []converted
	for _, nm := range posts {
		info := types.MessageInfo{MessageSource: types.MessageSource{Chat: chat, Sender: chat},
			ID: nm.MessageID, ServerID: nm.MessageServerID, Type: nm.Type, Timestamp: nm.Timestamp}
		c := convert(info, nm.Message, b.canon)
		c.raw = &events.Message{Info: info, Message: nm.Message, RawMessage: nm.Message}
		switch c.op {
		case opSave:
			if b.saveNew(c, live) {
				stored++
			}
		case opSkip, opPollVote:
		default:
			ops = append(ops, c)
		}
	}
	for _, c := range ops {
		b.apply(c, live)
	}
	return stored
}

// openChannel runs when a channel's newest page is read (FetchMessages):
// it subscribes to the channel's live updates and, at most once per
// channelPostsTTL, fetches its recent posts into the store (bounded by
// channelNetTimeout; a failure is logged and the stored posts are shown).
// Other chats, an offline or unsupported client: nothing.
func (b *Backend) openChannel(ctx context.Context, chatID string) {
	j, err := types.ParseJID(chatID)
	if err != nil || j.Server != types.NewsletterServer || j.User == "" {
		return
	}
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil || !connected(client) {
		return
	}
	s := b.cur()
	b.watchChannel(s, j)
	st := channelsOf(s)
	id := j.ToNonAD().String()
	if !st.claim(st.postsAt, id, channelPostsTTL, b.clock()) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
	defer cancel()
	msgs, err := nc.GetNewsletterMessages(ctx, j, &whatsmeow.GetNewsletterMessagesParams{Count: channelPostsCount})
	if err != nil {
		st.unclaim(st.postsAt, id)
		b.log.Warnf("channel posts %s: %v", id, err)
		return
	}
	b.storeChannelPosts(j, msgs, false)
}

// isChannelChat reports whether chatID is a channel JID.
func isChannelChat(chatID string) bool {
	j, err := types.ParseJID(chatID)
	return err == nil && j.Server == types.NewsletterServer
}

// watchChannel subscribes session s to the live updates of channel j (the
// open one), replacing a subscription to another channel. Reopening the
// subscribed channel changes nothing.
func (b *Backend) watchChannel(s *session, j types.JID) {
	id := j.ToNonAD().String()
	st := channelsOf(s)
	st.mu.Lock()
	if st.live.chat == id {
		st.mu.Unlock()
		return
	}
	if st.live.timer != nil {
		st.live.timer.Stop()
		st.live.timer = nil
	}
	st.live.chat = id
	st.live.gen++
	gen := st.live.gen
	st.mu.Unlock()
	b.startBackground(func() { b.subscribeChannelLive(s, gen, false) })
}

// endLive drops subscription gen (when still current).
func (st *channelState) endLive(gen uint64) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.live.gen != gen {
		return
	}
	if st.live.timer != nil {
		st.live.timer.Stop()
		st.live.timer = nil
	}
	st.live.chat = ""
}

// subscribeChannelLive takes (renewal: renews) live-updates subscription
// gen of session s and schedules its renewal at 4/5 of the lease (at least
// channelLiveMinRenew). A renewal whose channel is no longer the open chat
// ends the subscription, as does a refused one; a zero lease is not
// renewed. A stale generation, an ended session or Close (no background
// task starts) stop the chain; offline, the subscription is kept for the
// next Connected. Background task.
func (b *Backend) subscribeChannelLive(s *session, gen uint64, renewal bool) {
	if b.cur() != s {
		return
	}
	st := channelsOf(s)
	st.mu.Lock()
	chat := st.live.chat
	current := st.live.gen == gen && chat != ""
	st.mu.Unlock()
	if !current {
		return
	}
	if renewal && !b.isActiveChat(chat) {
		st.endLive(gen)
		return
	}
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil || !connected(client) {
		return
	}
	j, err := types.ParseJID(chat)
	if err != nil || j.Server != types.NewsletterServer {
		st.endLive(gen)
		return
	}
	ctx, cancel := context.WithTimeout(b.sessCtx(s), channelNetTimeout)
	defer cancel()
	d, err := nc.NewsletterSubscribeLiveUpdates(ctx, j)
	if err != nil {
		b.log.Warnf("channel live updates %s: %v", chat, err)
		st.endLive(gen)
		return
	}
	if d <= 0 {
		return
	}
	next := max(d*4/5, channelLiveMinRenew)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.live.gen != gen {
		return
	}
	st.live.timer = time.AfterFunc(next, func() {
		b.startBackground(func() { b.subscribeChannelLive(s, gen, true) })
	})
}

// resubscribeChannelLive renews the open channel's subscription after a
// reconnect (the server forgets it with the connection).
func (b *Backend) resubscribeChannelLive(s *session) {
	st := channelsOf(s)
	st.mu.Lock()
	chat := st.live.chat
	if chat == "" || !b.isActiveChat(chat) {
		st.mu.Unlock()
		return
	}
	if st.live.timer != nil {
		st.live.timer.Stop()
		st.live.timer = nil
	}
	st.live.gen++
	gen := st.live.gen
	st.mu.Unlock()
	b.subscribeChannelLive(s, gen, false)
}

// channelsOnConnected syncs the followed list when due (then tells the UI
// to reload), fetches due previews and renews the open channel's live
// updates. Background task.
func (b *Backend) channelsOnConnected(s *session) {
	if b.cur() != s {
		return
	}
	if b.channelListDue(s) {
		err := b.syncChannelList(b.sessCtx(s), s)
		switch {
		case err == nil:
			b.publish(model.Event{Type: model.EventChatListRefresh})
		case !errors.Is(err, model.ErrUnsupported):
			b.log.Warnf("channels: %v", err)
		}
	}
	b.fetchChannelPreviews(s)
	b.resubscribeChannelLive(s)
}

// channelEventHook handles the channel events: Connected starts the
// background sync; follow, unfollow and mute notifications (other devices)
// update the list; a live update naming unknown posts fetches them.
// Event goroutine: local I/O only, network work is backgrounded.
func channelEventHook(b *Backend, s *session, evt any) {
	if s.store == nil {
		return
	}
	switch v := evt.(type) {
	case *events.Connected:
		b.startBackground(func() { b.channelsOnConnected(s) })
	case *events.NewsletterLiveUpdate:
		b.channelLiveUpdate(s, v)
	case *events.NewsletterJoin:
		if id := b.storeChannelMeta(&v.NewsletterMetadata); id != "" {
			st := channelsOf(s)
			st.mu.Lock()
			delete(st.left, id)
			if st.followed != nil {
				st.followed[id] = true
			}
			st.mu.Unlock()
			b.publish(model.Event{Type: model.EventChatListRefresh})
		}
	case *events.NewsletterLeave:
		if v.ID.Server == types.NewsletterServer {
			st := channelsOf(s)
			st.mu.Lock()
			st.left[v.ID.ToNonAD().String()] = true
			st.mu.Unlock()
			b.publish(model.Event{Type: model.EventChatListRefresh})
		}
	case *events.NewsletterMuteChange:
		id := v.ID.ToNonAD().String()
		if _, err := s.store.Chat(id); err == nil && v.ID.Server == types.NewsletterServer {
			_ = b.applyMute(id, v.Mute == types.NewsletterMuteOn, 0)
		}
	}
}

// channelLiveUpdate fetches the newest posts of a channel whose live update
// names posts we do not store (one fetch per channel at a time); updates
// of known posts only carry view and reaction counts, which are not shown.
func (b *Backend) channelLiveUpdate(s *session, v *events.NewsletterLiveUpdate) {
	if v.JID.Server != types.NewsletterServer {
		return
	}
	id := v.JID.ToNonAD().String()
	unknown := 0
	for _, nm := range v.Messages {
		if nm == nil || nm.MessageID == "" {
			continue
		}
		if has, err := s.store.HasMessage(id, nm.MessageID); err == nil && !has {
			unknown++
		}
	}
	if unknown == 0 {
		return
	}
	st := channelsOf(s)
	st.mu.Lock()
	if st.liveFetch[id] {
		st.mu.Unlock()
		return
	}
	st.liveFetch[id] = true
	st.mu.Unlock()
	done := func() {
		st.mu.Lock()
		delete(st.liveFetch, id)
		st.mu.Unlock()
	}
	count := min(max(unknown, channelLiveFetchCount), channelPostsCount)
	if !b.startBackground(func() {
		defer done()
		b.fetchNewChannelPosts(s, v.JID.ToNonAD(), count)
	}) {
		done()
	}
}

// fetchNewChannelPosts fetches the newest count posts of chat and stores
// the new ones live (EventNewMessage). Background task.
func (b *Backend) fetchNewChannelPosts(s *session, chat types.JID, count int) {
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil || b.cur() != s || !connected(client) {
		return
	}
	ctx, cancel := context.WithTimeout(b.sessCtx(s), channelNetTimeout)
	defer cancel()
	msgs, err := nc.GetNewsletterMessages(ctx, chat, &whatsmeow.GetNewsletterMessagesParams{Count: count})
	if err != nil {
		b.log.Warnf("channel posts %s: %v", chat, err)
		return
	}
	b.storeChannelPosts(chat, msgs, true)
}
