package backend

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

// contactName picks the best display name of a contact ("" when none),
// as valid UTF-8: address book name, first name, push name, then the
// business name. Blank names (blankName: white space, invisible
// characters) are skipped.
func contactName(info types.ContactInfo) string {
	for _, n := range []string{info.FullName, info.FirstName, info.PushName, info.BusinessName} {
		if !blankName(n) {
			return validUTF8(n)
		}
	}
	return ""
}

// contactPushName is the name a contact goes by when we have no address
// book name: the push name, else the (verified) business name, so a
// contact known only as a business is not shown as a bare number. Blank
// names count as missing; "" when neither is known.
func contactPushName(info types.ContactInfo) string {
	for _, n := range []string{info.PushName, info.BusinessName} {
		if !blankName(n) {
			return validUTF8(n)
		}
	}
	return ""
}

// fallbackName is shown when nothing better is known: "+<number>" for
// phone-number JIDs, the user part otherwise.
func fallbackName(j types.JID) string {
	if j.Server == types.DefaultUserServer && j.User != "" {
		return "+" + j.User
	}
	if j.User != "" {
		return j.User
	}
	return j.String()
}

// displayName resolves a user JID to a display name from the contact store.
// names caches lookups within one call (nil disables caching).
func (b *Backend) displayName(jidStr string, names map[string]string) string {
	if jidStr == "" {
		return ""
	}
	if n, ok := names[jidStr]; ok {
		return n
	}
	j, err := types.ParseJID(jidStr)
	if err != nil || j.IsEmpty() {
		return jidStr
	}
	name := ""
	if cs := b.contactStore(); cs != nil {
		if info, err := cs.GetContact(b.ctx, j.ToNonAD()); err == nil {
			name = contactName(info)
		}
	}
	if name == "" {
		name = fallbackName(j)
	}
	if names != nil {
		names[jidStr] = name
	}
	return name
}

// blankName reports whether name shows nothing: only white space, control
// and format characters (zero-width, bidi marks), variation selectors and
// the letters that render empty (Hangul fillers, the blank Braille
// pattern — popular for "invisible" names).
func blankName(name string) bool {
	for _, r := range name {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) &&
			!unicode.Is(unicode.Variation_Selector, r) && !blankLetter(r) {
			return false
		}
	}
	return true
}

// blankLetter reports whether r is a letter or symbol that renders empty.
func blankLetter(r rune) bool {
	switch r {
	case '\u115F', '\u1160', '\u3164', '\uFFA0', '\u2800':
		return true
	}
	return false
}

// resolveChat fills the UI-facing names of a stored chat without a
// (visible) one: the contact name of direct chats, "Channel" for channels
// (never the JID's number: a suspended channel's metadata has no name), the
// JID's user part for groups; and the last sender's display name instead of
// its JID.
func (b *Backend) resolveChat(c model.Chat, names map[string]string) model.Chat {
	if blankName(c.Name) {
		if c.Kind == model.ChatDirect {
			c.Name = b.displayName(c.ID, names)
		} else if c.Kind == model.ChatNewsletter {
			c.Name = i18n.T("Channel")
		} else if j, err := types.ParseJID(c.ID); err == nil && j.User != "" {
			c.Name = j.User
		} else {
			c.Name = c.ID
		}
	}
	if c.LastSender != "" {
		c.LastSender = b.displayName(c.LastSender, names)
	}
	return c
}

// listed reports whether a chat belongs in the main chat list: channels and
// broadcasts have their own views; chats without any message (e.g. joined
// groups from metadata sync, community parents) are hidden unless pinned.
func listed(c model.Chat) bool {
	if c.Kind == model.ChatNewsletter || c.Kind == model.ChatBroadcast {
		return false
	}
	return !c.LastAt.IsZero() || c.Pinned
}

// ListChats returns the chat list from the local store only (no network):
// pinned first, then by last activity, archived last.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) ListChats(ctx context.Context) ([]model.Chat, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	all, err := b.st().Chats()
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	// Parents usually have no messages and are omitted from the list.
	// Resolve names from this same snapshot, including for archived groups.
	parents := make(map[string]string)
	for _, c := range all {
		if c.IsParent {
			parents[c.ID] = c.Name
		}
	}
	out := make([]model.Chat, 0, len(all))
	for _, c := range all {
		if listed(c) {
			c.ParentName = parents[c.ParentJID]
			out = append(out, b.resolveChat(c, names))
		}
	}
	return out, nil
}

// Chat returns one chat with resolved names, or store.ErrNotFound.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) Chat(ctx context.Context, chatID string) (model.Chat, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Chat{}, opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return model.Chat{}, err
	}
	c, err := b.st().Chat(chatID)
	if err != nil {
		return model.Chat{}, err
	}
	if c.ParentJID != "" {
		if parent, err := b.st().Chat(c.ParentJID); err == nil {
			c.ParentName = parent.Name
		}
	}
	return b.resolveChat(c, map[string]string{}), nil
}

// ListChannels returns followed channels (newsletters). Connected, it
// first fetches the followed list from WhatsApp when the last fetch is
// older than channelListTTL (channels_sync.go: nothing else lists them)
// and starts the preview fetch in the background; a failed fetch falls
// back to the stored channels. Channels missing from the fetched list
// (unfollowed elsewhere) are left out. Names unknown locally are looked up.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) ListChannels(ctx context.Context) ([]model.Chat, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	s := b.cur()
	if connected(b.client()) && b.channelListDue(s) {
		if err := b.syncChannelList(ctx, s); err == nil {
			b.startBackground(func() { b.fetchChannelPreviews(s) })
		} else if !errors.Is(err, model.ErrUnsupported) {
			b.log.Warnf("channels: %v", err)
		}
	}
	all, err := b.st().Chats()
	if err != nil {
		return nil, err
	}
	st := channelsOf(s)
	var cs []model.Chat
	var unnamed []string
	for _, c := range all {
		if c.Kind != model.ChatNewsletter || !st.shows(c.ID) {
			continue
		}
		cs = append(cs, c)
		if blankName(c.Name) {
			unnamed = append(unnamed, c.ID)
		}
	}
	var names map[string]string
	if wc := b.client(); len(unnamed) > 0 && wc != nil && wc.IsConnected() {
		names = b.fetchChannelNames(ctx, wc, st, unnamed)
	}
	out := make([]model.Chat, 0, len(cs))
	for _, c := range cs {
		if name := names[c.ID]; name != "" {
			c.Name = name
		}
		chat := b.resolveChat(c, nil)
		st.mu.Lock()
		summary, ok := st.summaries[c.ID]
		st.mu.Unlock()
		if ok {
			chat.Channel = &summary
		}
		out = append(out, chat)
	}
	return out, nil
}

// MarkRead clears the chat's unread count and its marked-unread flag
// (telling our other devices with an app-state patch when it was set) and
// sends read receipts for the given incoming messages (grouped by sender,
// as WhatsApp requires in groups). Receipts and the patch need a
// connection (the patch is queued until then); the local clear does not.
// EventChatUpdate follows the local clear.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) MarkRead(ctx context.Context, chatID string, messageIDs []string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.clearUnread(chatID); err != nil {
		return err
	}
	// A chat marked unread (on any device) is read now: the mark goes too.
	marked := b.setMarked(chatID, false)
	// The chat list and notifications follow the cleared count (a chat
	// read when the window regains focus withdraws its notification).
	b.publishChatUpdate(chatID)
	// Receipts first (senders see blue ticks at once), then the app-state
	// patch telling our other devices the marked chat was read.
	err := b.sendReadReceipts(ctx, chatID, messageIDs)
	if marked {
		b.syncMarkRead(ctx, chatID)
	}
	return err
}

// sendReadReceipts sends read receipts for the given incoming messages of
// chatID, grouped by sender (as WhatsApp requires in groups). Without a
// paired account nothing is sent (best effort: nil).
func (b *Backend) sendReadReceipts(ctx context.Context, chatID string, messageIDs []string) error {
	if len(messageIDs) == 0 {
		return nil
	}
	client, err := b.loggedIn()
	if err != nil {
		return nil //nolint:nilerr // receipts are best-effort; the local state is cleared
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return err
	}
	bySender := map[string][]types.MessageID{}
	var order []string
	for _, id := range messageIDs {
		m, err := b.st().Message(chatID, id)
		if err != nil || m.FromMe || m.Kind.IsNotice() {
			continue
		}
		if _, ok := bySender[m.SenderID]; !ok {
			order = append(order, m.SenderID)
		}
		bySender[m.SenderID] = append(bySender[m.SenderID], id)
	}
	// The type is explicit and fails closed (readReceiptType): whatsmeow's
	// own choice reads GetPrivacySettings, whose zero value on a failed
	// fetch would send "read" with receipts off. settingsSvcMu keeps a
	// concurrent SaveSettings from changing the setting mid-send.
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, receiptSendTimeout)
	defer cancel()
	rt := readReceiptType()
	var errs []error
	for _, s := range order {
		sender, _ := types.ParseJID(s)
		if err := client.MarkRead(ctx, bySender[s], time.Now(), chat, sender, rt); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ToggleChatPin pins or unpins a chat: stored locally first, then synced to
// the other devices through app state (syncChatState: queued while offline
// or after a failed send and resent after the next Connected; a broken
// app-state hash chain is repaired by a full resync). A failed local store
// write is returned and nothing is synced. The chat ID is canonicalised.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) ToggleChatPin(ctx context.Context, chatID string, pinned bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	jid, err := parseJID(chatID)
	if err != nil {
		return err
	}
	jid = b.canon(jid)
	id, at := jid.String(), time.Now()
	apply := func() error { return b.applyChatPin(id, pinned, at) }
	if err := apply(); err != nil {
		return err
	}
	b.syncChatState(ctx, "pin", id, appstate.BuildPin(jid, pinned), apply)
	return nil
}

// ToggleChatArchive archives or unarchives a chat (local first, then app
// state; the chat ID is canonicalised).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) ToggleChatArchive(ctx context.Context, chatID string, archived bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	jid, err := parseJID(chatID)
	if err != nil {
		return err
	}
	jid = b.canon(jid)
	id := jid.String()
	// The server's time is an estimate; what the chat shows is covered.
	at := b.serverNow()
	if c, err := b.st().Chat(id); err == nil && c.LastAt.After(at) {
		at = c.LastAt
	}
	apply := func() error { return b.applyArchive(id, archived, at) }
	if err := apply(); err != nil {
		return err
	}
	patch := appstate.BuildArchive(jid, archived, at, nil)
	patch.Timestamp = at // when it was done, not when it is sent
	b.syncChatState(ctx, "archive", id, patch, apply)
	return nil
}

// ToggleChatMute mutes (forever) or unmutes a chat (local first, then app
// state; the chat ID is canonicalised).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) ToggleChatMute(ctx context.Context, chatID string, muted bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	jid, err := parseJID(chatID)
	if err != nil {
		return err
	}
	jid = b.canon(jid)
	id := jid.String()
	apply := func() error { return b.applyMute(id, muted, 0) }
	if err := apply(); err != nil {
		return err
	}
	// Duration 0 with muted=true means "muted forever" (appstate.BuildMute).
	b.syncChatState(ctx, "mute", id, appstate.BuildMute(jid, muted, 0), apply)
	return nil
}

// MuteChatFor mutes a chat until a time (zero = forever; local first, then
// app state; the chat ID is canonicalised). An end time that has already
// passed is refused.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) MuteChatFor(ctx context.Context, chatID string, until time.Time) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	jid, err := parseJID(chatID)
	if err != nil {
		return err
	}
	if until.IsZero() {
		return b.ToggleChatMute(ctx, chatID, true)
	}
	if !until.After(time.Now()) {
		return fmt.Errorf("backend: mute end %v has passed", until)
	}
	jid = b.canon(jid)
	end := until.UnixMilli()
	id := jid.String()
	apply := func() error { return b.applyMute(id, true, end) }
	if err := apply(); err != nil {
		return err
	}
	b.syncChatState(ctx, "mute", id, appstate.BuildMuteAbs(jid, true, &end), apply)
	return nil
}

var _ model.TimedMuter = (*Backend)(nil)

// SendChatPresence sends typing/recording state for a chat.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) SendChatPresence(ctx context.Context, chatID string, state types.ChatPresence, media types.ChatPresenceMedia) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	jid, err := parseJID(chatID)
	if err != nil {
		return err
	}
	return client.SendChatPresence(ctx, jid, state, media)
}

// resyncAppState fully re-syncs the archive/pin (regular_low) and mute
// (regular_high) collections. With EmitAppStateEventsOnFullSync every
// mutation is dispatched to handleEvent, which stores it. This recovers a
// corrupted local hash chain ("mismatching LTHash").
func (b *Backend) resyncAppState() {
	if !b.appStateSync.CompareAndSwap(false, true) {
		return
	}
	defer b.appStateSync.Store(false)
	client, err := b.loggedIn()
	if err != nil {
		return
	}
	for _, name := range []appstate.WAPatchName{appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh} {
		if err := client.FetchAppState(b.ctx, name, true, false); err != nil {
			b.log.Warnf("app state full sync %s: %v", name, err)
			continue
		}
	}
	// The snapshot predates changes still queued here: keep showing them.
	b.reapplyQueued()
	b.publish(model.Event{Type: model.EventChatListRefresh})
}
