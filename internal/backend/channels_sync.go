package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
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
//     when the Channels tab lists them, at most once per channelListTTL
//     (after a server failure: not before a backoff of 30 s doubling to
//     5 min; a dropped connection starts none);
//     each channel is stored as a ChatNewsletter chat (name; the server's
//     mute state is authoritative);
//   - previews, lazily: in the background after a list sync, the newest
//     post of each channel that has none stored or whose preview is older
//     than channelPreviewTTL, one request every channelPreviewGap, stopping
//     at a rate limit or after channelPreviewMaxFails failures in a row;
//   - the recent posts of a channel when it is opened (FetchMessages), at
//     most once per channelPostsTTL: with posts stored they are returned at
//     once and the fetch runs in the background (EventChatListRefresh
//     refreshes the open chat), with none the read waits for it;
//   - pictures: a channel's avatar is asked for like any other (AvatarPath;
//     RefreshAvatar reads it from the channel's metadata), and metadata
//     that names a full picture (a list sync, a follow notification) has it
//     downloaded in the background — once per picture and session, at most
//     channelPictureWorkers at a time (syncChannelPicture);
//   - live updates of the open channel (NewsletterSubscribeLiveUpdates,
//     renewed before the lease ends while it stays open; a channel opened
//     offline is subscribed after Connected, before anything else runs); a
//     live update naming a post we do not have — by message ID, or by a
//     server ID newer than the newest known — fetches the newest posts.
//
// Privacy: these are plain queries. No view receipt is ever sent (whatsmeow
// sends one only from NewsletterMarkViewed, which is not used), so reading
// a channel does not raise its view counts. MarkRead sends whatsmeow's
// own-device "read-self" receipt for channels.
//
// A channel unfollowed elsewhere is hidden, not deleted: its posts stay in
// the store (re-following shows them again), and ListChannels leaves out
// stored channels missing from this session's followed list (or named by
// a leave notification). Offline, before the first sync, every stored
// channel is listed.

const (
	// channelListTTL bounds how often the followed list is fetched (tab
	// switches and reconnects reuse the last result).
	channelListTTL = 5 * time.Minute
	// channelListBackoffMin and channelListBackoffMax bound the wait after
	// a failed list fetch (doubling per failure in a row).
	channelListBackoffMin = 30 * time.Second
	channelListBackoffMax = 5 * time.Minute
	// channelPreviewTTL is how old a preview may get before it is fetched
	// again (the newest stored post's time stands in before the first
	// fetch of a session).
	channelPreviewTTL = time.Hour
	// channelPreviewMaxFails ends a preview pass after that many failed
	// fetches in a row.
	channelPreviewMaxFails = 3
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
	// channelPictureWorkers bounds the parallel picture downloads: a list
	// sync names every followed channel at once.
	channelPictureWorkers = 3
)

var (
	// channelLiveMinRenew is the shortest wait before renewing a
	// live-updates lease (a variable so tests can shorten it).
	channelLiveMinRenew = 30 * time.Second
	// channelPreviewGap is the pause between two preview fetches
	// (a variable so tests can shorten it).
	channelPreviewGap = 1500 * time.Millisecond
)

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
	mu          sync.Mutex
	listedAt    time.Time     // last successful list fetch; zero = none
	listRetryAt time.Time     // no list fetch before (after failures)
	listBackoff time.Duration // the last failure backoff; 0 after a success
	summaries   map[string]model.ChannelSummary
	duringList  map[string]bool // follow changes made while a list request is in flight
	followed    map[string]bool // last fetched list; nil = unknown
	left        map[string]bool // unfollowed per notification since
	listing     bool            // a list fetch runs
	previewing  bool            // a preview pass runs
	postsAt     map[string]time.Time
	previewAt   map[string]time.Time
	maxServer   map[string]int       // newest known post server ID per channel
	nameAt      map[string]time.Time // last name lookup of an unnamed channel
	liveFetch   map[string]bool      // live-update fetches running

	picKey     map[string]string                    // per channel: the metadata picture cached or queued this session (channelPictureKey)
	picQueue   map[string]*types.ProfilePictureInfo // pictures waiting for a download (the newest per channel)
	picWorkers int                                  // download tasks running (at most channelPictureWorkers)

	live struct {
		chat  string // the watched channel; "" = none
		gen   uint64
		timer *time.Timer // the next renewal
	}
}

func channelsOf(s *session) *channelState {
	return sessionValue(s, channelStateKey{}, func() *channelState {
		return &channelState{summaries: map[string]model.ChannelSummary{}, postsAt: map[string]time.Time{}, previewAt: map[string]time.Time{},
			left: map[string]bool{}, maxServer: map[string]int{}, liveFetch: map[string]bool{},
			nameAt: map[string]time.Time{}, picKey: map[string]string{}, picQueue: map[string]*types.ProfilePictureInfo{}}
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

// noteServerIDs records the newest server ID among posts of chat.
func (st *channelState) noteServerIDs(chat string, posts []*types.NewsletterMessage) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, nm := range posts {
		if nm != nil && nm.MessageServerID > st.maxServer[chat] {
			st.maxServer[chat] = nm.MessageServerID
		}
	}
}

// sessCtx is the context that ends with session s.
func (b *Backend) sessCtx(s *session) context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return b.ctx
}

// pause waits d; false when session s or the backend ended meanwhile.
func (b *Backend) pause(s *session, d time.Duration) bool {
	if d <= 0 {
		return b.sessCtx(s).Err() == nil && b.ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return b.sessCtx(s).Err() == nil && b.ctx.Err() == nil
	case <-b.sessCtx(s).Done():
		return false
	case <-b.ctx.Done():
		return false
	}
}

// channelListDue reports whether the followed list should be fetched: the
// last success is channelListTTL old (or none) and no failure backoff runs.
func (b *Backend) channelListDue(s *session) bool {
	st := channelsOf(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	now := b.clock()
	if now.Before(st.listRetryAt) {
		return false
	}
	return st.listedAt.IsZero() || now.Sub(st.listedAt) >= channelListTTL || now.Before(st.listedAt)
}

// listFailed starts or doubles the failure backoff.
func (st *channelState) listFailed(now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.listBackoff = min(max(st.listBackoff*2, channelListBackoffMin), channelListBackoffMax)
	st.listRetryAt = now.Add(st.listBackoff)
}

// syncChannelList fetches the followed channels and stores each one. A
// fetch already running makes this a no-op. A failed fetch (not one the
// caller cancelled) starts the backoff. Network and disk I/O.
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
	st.duringList = make(map[string]bool)
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.listing = false
		st.duringList = nil
		st.mu.Unlock()
	}()
	fctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
	defer cancel()
	list, err := nc.GetSubscribedNewsletters(fctx)
	if err != nil {
		// A cancelled caller or a dropped connection is no server failure:
		// the next Connected must still sync the list.
		if ctx.Err() == nil && !connLost(err) {
			st.listFailed(b.clock())
		}
		return fmt.Errorf("followed channels: %w", err)
	}
	followed := map[string]bool{}
	summaries := make(map[string]model.ChannelSummary, len(list))
	for _, meta := range list {
		if id := b.storeChannelMeta(meta); id != "" {
			followed[id] = true
			summaries[id] = channelSummary(meta)
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.listedAt, st.listRetryAt, st.listBackoff = b.clock(), time.Time{}, 0
	if list != nil { // a response without the list proves nothing
		// A notification or action that arrived during the request wins.
		for id, on := range st.duringList {
			if on {
				followed[id] = true
				summaries[id] = st.summaries[id]
			} else {
				delete(followed, id)
				delete(summaries, id)
			}
		}
		// Subscription lists often omit the subscriber count, creation
		// date and invite. Preserve details fetched for an open channel.
		for id, entry := range summaries {
			if prev, ok := st.summaries[id]; ok && prev.Complete {
				if entry.Name != "" {
					prev.Name = entry.Name
				}
				if entry.Followers > 0 {
					prev.Followers = entry.Followers
				}
				prev.CanPost, prev.Owner = entry.CanPost, entry.Owner
				summaries[id] = prev
			}
		}
		st.summaries, st.followed = summaries, followed
		for id := range followed {
			delete(st.left, id)
		}
	}
	return nil
}

// storeChannelMeta stores a followed channel as a newsletter chat (name
// when known; muted or unmuted as the server says — the server's mute is
// authoritative for channels) and returns its JID ("" when meta is no
// channel).
func (b *Backend) storeChannelMeta(meta *types.NewsletterMetadata) string {
	if meta == nil || meta.ID.Server != types.NewsletterServer || meta.ID.User == "" {
		return ""
	}
	id := meta.ID.ToNonAD().String()
	kind := model.ChatNewsletter
	p := store.ChatPatch{JID: id, Kind: &kind}
	if name := validUTF8(meta.ThreadMeta.Name.Text); !blankName(name) { // keep a known name
		p.Name = &name
	}
	if vm := meta.ViewerMeta; vm != nil {
		old, err := b.st().Chat(id)
		switch {
		case vm.Mute == types.NewsletterMuteOn && (err != nil || !old.Muted):
			forever := store.MuteForever
			p.MutedUntil = &forever
		case vm.Mute == types.NewsletterMuteOff && err == nil && old.Muted:
			p.MutedUntil = &time.Time{}
		}
	}
	if err := b.st().UpsertChat(p); err != nil {
		b.log.Warnf("store channel %s: %v", id, err)
	}
	b.chatMu.Lock()
	b.kindKnown[id] = true
	b.chatMu.Unlock()
	if pic := meta.ThreadMeta.Picture; pictureDownloadable(pic) {
		// Queued: storeChannelMeta also runs on the event goroutine, which
		// never does network I/O.
		b.queueChannelPicture(id, pic)
	}
	return id
}

// channelPictureKey identifies a channel picture from one metadata answer
// to the next: its ID, else its URL or direct path without the query (the
// path names the image; the query holds access tokens that expire).
func channelPictureKey(pic *types.ProfilePictureInfo) string {
	if pic.ID != "" {
		return "id:" + pic.ID
	}
	ref := pic.URL
	if ref == "" {
		ref = pic.DirectPath
	}
	ref, _, _ = strings.Cut(ref, "?")
	return "ref:" + ref
}

// queueChannelPicture schedules the download of channel id's metadata
// picture pic (pictureDownloadable) unless that picture was already cached,
// or is queued, this session: a list sync names every followed channel
// each time and their pictures rarely change. At most
// channelPictureWorkers downloads run at once; a newer picture of a queued
// channel replaces the queued one. Local only (no I/O).
func (b *Backend) queueChannelPicture(id string, pic *types.ProfilePictureInfo) {
	s := b.cur()
	st := channelsOf(s)
	key := channelPictureKey(pic)
	st.mu.Lock()
	if st.picKey[id] == key {
		st.mu.Unlock()
		return
	}
	st.picKey[id] = key
	queued := *pic
	st.picQueue[id] = &queued
	start := st.picWorkers < channelPictureWorkers
	if start {
		st.picWorkers++
	}
	st.mu.Unlock()
	if !start {
		return // the running workers take it
	}
	ended := func() {
		st.mu.Lock()
		st.picWorkers--
		st.mu.Unlock()
	}
	if !b.startBackgroundElse(func() { b.channelPictureWorker(s, st) }, ended) {
		ended()
	}
}

// channelPictureWorker downloads queued channel pictures until none is
// left or session s ends (Logout, Close). A picture that could not be
// cached is forgotten, so the next metadata naming it queues it again (a
// list sync: at most once per channelListTTL). Background task.
func (b *Backend) channelPictureWorker(s *session, st *channelState) {
	for {
		st.mu.Lock()
		var id string
		var pic *types.ProfilePictureInfo
		if b.sessCtx(s).Err() == nil {
			for id, pic = range st.picQueue {
				break
			}
		}
		if pic == nil {
			st.picWorkers--
			st.mu.Unlock()
			return
		}
		delete(st.picQueue, id)
		st.mu.Unlock()
		if b.syncChannelPicture(s, id, pic) {
			continue
		}
		st.mu.Lock()
		if st.picKey[id] == channelPictureKey(pic) { // not replaced by a newer picture meanwhile
			delete(st.picKey, id)
		}
		st.mu.Unlock()
	}
}

// syncChannelPicture caches channel id's metadata picture and reports
// whether the cache holds it now. It is announced when the image differs
// from the cached one, so open rows and the header reload. Network and
// disk I/O, bounded by session s.
func (b *Backend) syncChannelPicture(s *session, id string, pic *types.ProfilePictureInfo) bool {
	data, mime, err := fetchPicture(b.sessCtx(s), s.wa, pic)
	if err != nil {
		b.log.Debugf("channel picture %s: %v", id, err)
		return false
	}
	if old, _, err := s.store.Avatar(id); err == nil {
		if cached, err := os.ReadFile(old); err == nil && bytes.Equal(cached, data) {
			return true
		}
	}
	if _, err := s.store.SaveAvatar(id, data, mime); err != nil {
		b.log.Warnf("store channel picture %s: %v", id, err)
		return false
	}
	b.publish(model.Event{Type: model.EventPictureUpdate, JID: id})
	return true
}

// nameDue reports whether unnamed channel id may be looked up now (at
// most once per channelListTTL) and records the lookup.
func (st *channelState) nameDue(id string, now time.Time) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if at, ok := st.nameAt[id]; ok && now.Sub(at) < channelListTTL && !now.Before(at) {
		return false
	}
	st.nameAt[id] = now
	return true
}

// nameUndue gives back the lookup slot nameDue took at at (the lookup was
// cut short by the caller, not answered).
func (st *channelState) nameUndue(id string, at time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.nameAt[id].Equal(at) {
		delete(st.nameAt, id)
	}
}

// Name lookups of unnamed channels (ListChannels): channelNameWorkers at a
// time, all within channelNamesBudget.
const channelNameWorkers = 3

var channelNamesBudget = channelNetTimeout // a var for tests

// fetchChannelNames looks up the names of the unnamed channels ids that are
// due (nameDue) and returns those found. A lookup the caller's ctx or the
// budget cuts short keeps no slot: the next listing asks again. Network and
// disk I/O.
func (b *Backend) fetchChannelNames(ctx context.Context, wc waClient, st *channelState, ids []string) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, channelNamesBudget)
	defer cancel()
	var (
		mu    sync.Mutex
		names = map[string]string{}
		wg    sync.WaitGroup
		slots = make(chan struct{}, channelNameWorkers)
	)
	for _, id := range ids {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break // cancelled or out of time: keep the remaining slots
		}
		now := b.clock()
		if !st.nameDue(id, now) {
			<-slots
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			name := b.fetchChannelName(ctx, wc, id)
			if name == "" && ctx.Err() != nil {
				st.nameUndue(id, now)
				return
			}
			if name != "" {
				mu.Lock()
				names[id] = name
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return names
}

// fetchChannelName looks up the name of channel id and stores it; "" when
// the lookup fails or the channel has no name (the server leaves it out of
// suspended channels). Network and disk I/O.
func (b *Backend) fetchChannelName(ctx context.Context, wc waClient, id string) string {
	j, err := types.ParseJID(id)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
	defer cancel()
	info, err := wc.GetNewsletterInfo(ctx, j)
	if err != nil {
		b.log.Debugf("channel %s name: %v", id, err)
		return ""
	}
	if info == nil || blankName(info.ThreadMeta.Name.Text) {
		state := types.NewsletterState("")
		if info != nil {
			state = info.State.Type
		}
		b.log.Infof("channel %s has no name (state %q)", id, state)
		return ""
	}
	name := validUTF8(info.ThreadMeta.Name.Text)
	if err := b.st().UpsertChat(store.ChatPatch{JID: id, Name: &name}); err != nil {
		b.log.Warnf("store channel name %s: %v", id, err)
	}
	return name
}

// previewDue reports whether channel id's preview should be fetched: none
// is stored, or the last fetch this session (before any: the newest stored
// post) is channelPreviewTTL old.
func (b *Backend) previewDue(st *channelState, id string, now time.Time) bool {
	st.mu.Lock()
	at, ok := st.previewAt[id]
	st.mu.Unlock()
	if !ok {
		c, err := b.st().Chat(id)
		if err != nil || c.LastAt.IsZero() {
			return true
		}
		at = c.LastAt
	}
	return now.Sub(at) >= channelPreviewTTL || now.Before(at)
}

// connLost reports an error caused by the connection being down or
// dropping mid-request (any whatsmeow DisconnectedError).
func connLost(err error) bool {
	var de *whatsmeow.DisconnectedError
	return errors.Is(err, whatsmeow.ErrNotConnected) || errors.As(err, &de)
}

// previewStop reports an error that ends a preview pass at once.
func previewStop(err error) bool {
	return errors.Is(err, whatsmeow.ErrIQRateOverLimit) || errors.Is(err, whatsmeow.ErrIQResourceLimit) || connLost(err)
}

// fetchChannelPreviews fetches the newest post of each followed channel
// whose preview is due (previewDue), one request every channelPreviewGap,
// and asks the UI to reload the list when any was stored. A rate limit or
// a lost connection ends the pass, as do channelPreviewMaxFails failures in
// a row; failed channels are retried by the next pass. Background task.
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
	stored, fetched, fails := 0, 0, 0
	for _, id := range ids {
		if b.cur() != s || !client.IsConnected() || b.sessCtx(s).Err() != nil {
			break
		}
		if !b.previewDue(st, id, b.clock()) {
			continue
		}
		if fetched > 0 && !b.pause(s, channelPreviewGap) {
			break
		}
		j, err := types.ParseJID(id)
		if err != nil {
			continue
		}
		fetched++
		st.claim(st.previewAt, id, 0, b.clock())
		ctx, cancel := context.WithTimeout(b.sessCtx(s), channelNetTimeout)
		msgs, err := nc.GetNewsletterMessages(ctx, j, &whatsmeow.GetNewsletterMessagesParams{Count: channelPreviewCount})
		cancel()
		if err != nil {
			st.unclaim(st.previewAt, id)
			b.log.Debugf("channel preview %s: %v", id, err)
			if fails++; previewStop(err) || fails >= channelPreviewMaxFails {
				b.log.Warnf("channel previews paused: %v", err)
				break
			}
			continue
		}
		fails = 0
		stored += b.storeChannelPosts(j, msgs, false)
	}
	if stored > 0 {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// storeChannelPosts stores fetched channel posts (oldest first; posts
// without content, ID or time are skipped) through the normal conversion:
// quietly when live is false (no events, unread counts or notifications),
// as new messages otherwise. The newest server ID is remembered for live
// updates. It returns how many were stored.
func (b *Backend) storeChannelPosts(chat types.JID, msgs []*types.NewsletterMessage, live bool) int {
	chat = chat.ToNonAD()
	channelsOf(b.cur()).noteServerIDs(chat.String(), msgs)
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

// fetchChannelPosts fetches the newest channelPostsCount posts of chat
// into the store (quietly) and returns how many were new. A failure frees
// the channel's channelPostsTTL claim and is logged.
func (b *Backend) fetchChannelPosts(ctx context.Context, s *session, nc waNewsletterClient, chat types.JID) int {
	id := chat.ToNonAD().String()
	ctx, cancel := context.WithTimeout(ctx, channelNetTimeout)
	defer cancel()
	msgs, err := nc.GetNewsletterMessages(ctx, chat, &whatsmeow.GetNewsletterMessagesParams{Count: channelPostsCount})
	if err != nil {
		channelsOf(s).unclaim(channelsOf(s).postsAt, id)
		b.log.Warnf("channel posts %s: %v", id, err)
		return 0
	}
	return b.storeChannelPosts(chat, msgs, false)
}

// refreshChannelPosts is the background fetch of an open channel's posts:
// new ones make the UI refresh the open chat and the lists
// (EventChatListRefresh). Background task.
func (b *Backend) refreshChannelPosts(s *session, chat types.JID) {
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil || b.cur() != s || !connected(client) {
		channelsOf(s).unclaim(channelsOf(s).postsAt, chat.ToNonAD().String())
		return
	}
	if b.fetchChannelPosts(b.sessCtx(s), s, nc, chat) > 0 {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}

// openChannel runs when a channel's newest page is read (FetchMessages):
// it watches the channel's live updates (offline: from the next Connected)
// and, at most once per channelPostsTTL, fetches its recent posts — in the
// background when posts are stored (the read returns them at once), else
// before the read (bounded by channelNetTimeout). Other chats or an
// unsupported client: nothing.
func (b *Backend) openChannel(ctx context.Context, chatID string) {
	j, err := types.ParseJID(chatID)
	if err != nil || j.Server != types.NewsletterServer || j.User == "" {
		return
	}
	client := b.client()
	nc, err := newsletterClient(client)
	if err != nil {
		return
	}
	s := b.cur()
	b.watchChannel(s, j)
	if !connected(client) {
		return
	}
	st := channelsOf(s)
	id := j.ToNonAD().String()
	if !st.claim(st.postsAt, id, channelPostsTTL, b.clock()) {
		return
	}
	if cached, err := b.st().Messages(id, 1, nil); err == nil && len(cached) > 0 {
		if !b.startBackground(func() { b.refreshChannelPosts(s, j) }) {
			st.unclaim(st.postsAt, id)
		}
		return
	}
	b.fetchChannelPosts(ctx, s, nc, j)
}

// isChannelChat reports whether chatID is a channel JID.
func isChannelChat(chatID string) bool {
	j, err := types.ParseJID(chatID)
	return err == nil && j.Server == types.NewsletterServer
}

// watchChannel subscribes session s to the live updates of channel j (the
// open one), replacing a subscription to another channel. Reopening the
// watched channel changes nothing.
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
// task starts) stop the chain; offline, the channel stays watched for the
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

// Close stops any active live-subscription renewal timer so a closed
// session is not retained in the runtime timer heap.
func (st *channelState) Close() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.live.gen++
	if st.live.timer != nil {
		st.live.timer.Stop()
		st.live.timer = nil
	}
}

// resubscribeChannelLive subscribes the open, watched channel again after
// a reconnect (the server forgets the subscription with the connection; a
// channel opened offline gets its first one) and fetches its posts when
// due. It reports whether a channel was open.
func (b *Backend) resubscribeChannelLive(s *session) bool {
	st := channelsOf(s)
	st.mu.Lock()
	chat := st.live.chat
	if chat == "" || !b.isActiveChat(chat) {
		st.mu.Unlock()
		return false
	}
	if st.live.timer != nil {
		st.live.timer.Stop()
		st.live.timer = nil
	}
	st.live.gen++
	gen := st.live.gen
	st.mu.Unlock()
	b.subscribeChannelLive(s, gen, false)
	if j, err := types.ParseJID(chat); err == nil && st.claim(st.postsAt, chat, channelPostsTTL, b.clock()) {
		b.refreshChannelPosts(s, j)
	}
	return true
}

// channelsOnConnected syncs the followed list when due (then tells the UI
// to reload) and fetches due previews. Background task; the open channel's
// live updates are renewed by a task of their own started first.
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
}

// channelEventHook handles the channel events: Connected renews the open
// channel's live updates, then starts the list and preview sync (separate
// tasks: the open channel never waits for previews); follow, unfollow and
// mute notifications (other devices) update the list; live posts and live
// updates keep the newest known server ID, updates naming unknown posts
// fetch them. Event goroutine: local I/O only, network work is
// backgrounded.
func channelEventHook(b *Backend, s *session, evt any) {
	if s.store == nil {
		return
	}
	switch v := evt.(type) {
	case *events.Connected:
		b.startBackground(func() { b.resubscribeChannelLive(s) })
		b.startBackground(func() { b.channelsOnConnected(s) })
	case *events.Message:
		if v.Info.Chat.Server == types.NewsletterServer && v.Info.ServerID > 0 {
			channelsOf(s).noteServerIDs(v.Info.Chat.ToNonAD().String(),
				[]*types.NewsletterMessage{{MessageServerID: v.Info.ServerID}})
		}
	case *events.NewsletterLiveUpdate:
		b.channelLiveUpdate(s, v)
	case *events.NewsletterJoin:
		if id := b.storeChannelMeta(&v.NewsletterMetadata); id != "" {
			st := channelsOf(s)
			st.mu.Lock()
			delete(st.left, id)
			st.summaries[id] = channelSummary(&v.NewsletterMetadata)
			if st.listing {
				st.duringList[id] = true
			}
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
			id := v.ID.ToNonAD().String()
			st.left[id] = true
			delete(st.summaries, id)
			if st.listing {
				st.duringList[id] = false
			}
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
// names posts we do not have: a message ID not stored, or (whatsmeow parses
// the update's <message server_id=…> entries, which may lack the ID) a
// server ID newer than the newest known one — or any server ID while none
// is known. Updates of known posts only carry view and reaction counts,
// which are not shown. One fetch per channel runs at a time.
func (b *Backend) channelLiveUpdate(s *session, v *events.NewsletterLiveUpdate) {
	if v.JID.Server != types.NewsletterServer {
		return
	}
	id := v.JID.ToNonAD().String()
	st := channelsOf(s)
	st.mu.Lock()
	newest := st.maxServer[id]
	st.mu.Unlock()
	unknown, newer := 0, false
	for _, nm := range v.Messages {
		switch {
		case nm == nil:
		case nm.MessageID != "":
			if has, err := s.store.HasMessage(id, nm.MessageID); err == nil && !has {
				unknown++
			}
		case nm.MessageServerID > 0 && (newest == 0 || nm.MessageServerID > newest):
			newer = true
		}
	}
	if unknown == 0 && !newer {
		return
	}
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
