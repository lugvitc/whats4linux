package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// In-chat message search and history windows, with the semantics of the
// real backend (internal/store/msgsearch.go, window.go) over b.msgs.

var (
	_ model.MessageSearcher = (*Backend)(nil)
	_ model.MessageWindower = (*Backend)(nil)
)

const (
	maxSearchJIDLen = 1024 // the real backend's maxJIDLen
	maxWindowRadius = 50
)

// searchState holds the test switches of search.go. Guarded by b.mu.
type searchState struct {
	searchErr error             // FailSearch
	windowErr error             // FailWindow
	canonical map[string]string // stored sender JID -> canonical (SetSenderAliases)
}

// FailSearch makes SearchMessages and SearchSenders fail with err (nil
// restores them).
func (b *Backend) FailSearch(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.search.searchErr = err
}

// FailWindow makes MessagesAround and MessagesAfter fail with err (nil
// restores them).
func (b *Backend) FailWindow(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.search.windowErr = err
}

// SetSenderAliases makes stored sender JIDs aliases of canonical, as the
// real backend treats device suffixes and LIDs whose phone number is
// known: sender filters, sender lists and mention names use canonical.
func (b *Backend) SetSenderAliases(canonical string, aliases ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.search.canonical == nil {
		b.search.canonical = map[string]string{}
	}
	for _, a := range aliases {
		b.search.canonical[a] = canonical
	}
}

// canonLocked is the canonical form of sender JID j. Caller holds b.mu.
func (b *Backend) canonLocked(j string) string {
	if c, ok := b.search.canonical[j]; ok {
		return c
	}
	return j
}

// searchable reports whether m takes part in search: visible, not
// revoked, not a pin notice.
func searchable(m model.Message) bool {
	return !hidden(m) && !m.Deleted && m.Kind != model.KindPinNotice
}

// fakeUnixCeil is t in whole Unix seconds, rounded up (store.unixCeil).
func fakeUnixCeil(t time.Time) int64 {
	if t.Nanosecond() > 0 {
		return t.Unix() + 1
	}
	return t.Unix()
}

// validSearchChat rejects empty and oversized chat IDs (model.ErrInvalid).
func validSearchChat(chatID string) error {
	if chatID == "" || len(chatID) > maxSearchJIDLen {
		return fmt.Errorf("fake: chat ID of %d bytes: %w", len(chatID), model.ErrInvalid)
	}
	return nil
}

// SearchMessages searches the chat's messages like the real backend: a
// folded term (model.FoldSearch) in the text or caption, a document's file
// name, a poll's question or options, or the fixture name of a mentioned
// contact; sender (with SetSenderAliases), self and time filters; newest
// first, at most q.Limit (1..model.MaxSearchResults). Unknown chats have
// no hits; an empty query returns nil.
func (b *Backend) SearchMessages(ctx context.Context, q model.SearchQuery) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validSearchChat(q.ChatID); err != nil {
		return nil, err
	}
	term := strings.TrimSpace(q.Term)
	if !utf8.ValidString(term) || utf8.RuneCountInString(term) > model.MaxSearchTermRunes {
		return nil, fmt.Errorf("fake: search term of %d bytes: %w", len(term), model.ErrInvalid)
	}
	if q.Sender != "" && q.Sender != model.SenderSelf {
		user, server, ok := strings.Cut(q.Sender, "@")
		if !ok || user == "" || server == "" || len(q.Sender) > maxSearchJIDLen {
			return nil, fmt.Errorf("fake: sender %q: %w", q.Sender, model.ErrInvalid)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if b.search.searchErr != nil {
		return nil, b.search.searchErr
	}
	if q.Empty() {
		return nil, nil
	}
	if !q.From.IsZero() && !q.Before.IsZero() && fakeUnixCeil(q.Before) <= fakeUnixCeil(q.From) {
		return nil, nil
	}
	limit := q.Limit
	if limit < 1 || limit > model.MaxSearchResults {
		limit = model.MaxSearchResults
	}
	ft := model.FoldSearch(term)
	sender := b.canonLocked(q.Sender)
	msgs := slices.Clone(b.msgs[q.ChatID])
	slices.SortStableFunc(msgs, func(x, y model.Message) int { return model.CursorOf(y).Compare(model.CursorOf(x)) })
	var out []model.Message
	for _, m := range msgs {
		if len(out) == limit {
			break
		}
		if !searchable(m) || !b.searchFilterLocked(m, q, sender) {
			continue
		}
		if ft != "" && !b.searchMatchLocked(m, ft) {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

// searchFilterLocked applies the sender and time filters of q (sender is
// q.Sender canonical). Caller holds b.mu.
func (b *Backend) searchFilterLocked(m model.Message, q model.SearchQuery, sender string) bool {
	switch q.Sender {
	case "":
	case model.SenderSelf:
		if !m.FromMe {
			return false
		}
	default:
		if m.FromMe || b.canonLocked(m.SenderID) != sender {
			return false
		}
	}
	ts := m.At.Unix()
	if !q.From.IsZero() && ts < fakeUnixCeil(q.From) {
		return false
	}
	return q.Before.IsZero() || ts < fakeUnixCeil(q.Before)
}

// searchMatchLocked reports whether m matches the folded term ft. Caller
// holds b.mu.
func (b *Backend) searchMatchLocked(m model.Message, ft string) bool {
	has := func(s string) bool { return s != "" && strings.Contains(model.FoldSearch(s), ft) }
	if has(m.Text) {
		return true
	}
	if m.Kind == model.KindDocument {
		if has(m.FileName) || (m.Media != nil && has(m.Media.FileName)) {
			return true
		}
	}
	if m.Kind == model.KindPoll && m.Poll != nil {
		if has(m.Poll.Question) || slices.ContainsFunc(m.Poll.Options, has) {
			return true
		}
	}
	for _, e := range m.Entities {
		if e.Type == textfmt.Mention && e.Data != "" && has(b.contactNameLocked(b.canonLocked(e.Data))) {
			return true
		}
	}
	return false
}

// SearchSenders lists who wrote the chat's searchable messages, most
// recent first, deduplicated by canonical JID (SetSenderAliases), our own
// messages as one Self entry; Name is the fixture contact name ("" when
// unknown). Unknown chats list nobody.
func (b *Backend) SearchSenders(ctx context.Context, chatID string) ([]model.SearchSender, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validSearchChat(chatID); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if b.search.searchErr != nil {
		return nil, b.search.searchErr
	}
	msgs := slices.Clone(b.msgs[chatID])
	slices.SortStableFunc(msgs, func(x, y model.Message) int { return model.CursorOf(y).Compare(model.CursorOf(x)) })
	out := []model.SearchSender{}
	seen := map[string]bool{}
	for _, m := range msgs {
		if !searchable(m) {
			continue
		}
		key, s := model.SenderSelf, model.SearchSender{JID: model.SenderSelf, Self: true}
		if !m.FromMe {
			if m.SenderID == "" {
				continue
			}
			key = b.canonLocked(m.SenderID)
			s = model.SearchSender{JID: key, Name: b.contactNameLocked(key)}
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	return out, nil
}

// visibleSorted is a copy of the chat's visible messages in timeline
// order. Caller holds b.mu.
func (b *Backend) visibleSorted(chatID string) []model.Message {
	msgs := visibleOnly(slices.Clone(b.msgs[chatID]))
	slices.SortStableFunc(msgs, func(x, y model.Message) int { return model.CursorOf(x).Compare(model.CursorOf(y)) })
	return msgs
}

// windowCheckLocked is the common precondition of the window reads.
// Caller holds b.mu.
func (b *Backend) windowCheckLocked() error {
	if b.closed {
		return ErrClosed
	}
	return b.search.windowErr
}

// MessagesAround returns up to radius visible messages on each side of id
// plus the message (radius <= 0 = model.DefaultWindowRadius, at most 50),
// oldest first; hasOlder is always true, like the real backend. A missing
// or hidden message (or chat) is model.ErrNotFound.
func (b *Backend) MessagesAround(ctx context.Context, chatID, id string, radius int) ([]model.Message, bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, false, err
	}
	if err := validSearchChat(chatID); err != nil {
		return nil, false, false, err
	}
	if id == "" {
		return nil, false, false, fmt.Errorf("fake: empty message ID: %w", model.ErrInvalid)
	}
	if radius <= 0 {
		radius = model.DefaultWindowRadius
	}
	radius = min(radius, maxWindowRadius)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.windowCheckLocked(); err != nil {
		return nil, false, false, err
	}
	msgs := b.visibleSorted(chatID)
	i := slices.IndexFunc(msgs, func(m model.Message) bool { return m.ID == id })
	if i < 0 {
		return nil, false, false, errUnknownMessage(chatID, id)
	}
	end := min(i+radius+1, len(msgs))
	return slices.Clone(msgs[max(i-radius, 0):end]), true, end < len(msgs), nil
}

// MessagesAfter returns up to limit visible messages strictly after the
// cursor (limit clamped to 1..200), oldest first, and whether more follow.
// Unknown chats return nothing.
func (b *Backend) MessagesAfter(ctx context.Context, chatID string, limit int, after model.Cursor) ([]model.Message, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if err := validSearchChat(chatID); err != nil {
		return nil, false, err
	}
	limit = min(max(limit, 1), maxFetchLimit)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.windowCheckLocked(); err != nil {
		return nil, false, err
	}
	msgs := b.visibleSorted(chatID)
	start, _ := slices.BinarySearchFunc(msgs, after, func(m model.Message, c model.Cursor) int {
		if c.Before(model.CursorOf(m)) {
			return 1
		}
		return -1
	})
	end := min(start+limit, len(msgs))
	return slices.Clone(msgs[start:end]), end < len(msgs), nil
}
