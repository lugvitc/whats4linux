package model

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// In-chat message search (docs/plans/2026-12-13-port-message-search.md).

const (
	// MaxSearchResults caps the hits of one search (newest first).
	MaxSearchResults = 100
	// MaxSearchTermRunes bounds a search term (after trimming); longer
	// terms are rejected with ErrInvalid. The UI caps its field too.
	MaxSearchTermRunes = 256
	// SenderSelf is the sender filter (and SearchSender.JID) of our own
	// messages, stable even when the account's JID changed.
	SenderSelf = "me"
)

// FoldSearch is the form search terms and searched texts are compared in:
// Unicode case folding (ß = ss, K = k, Ⱥ = ⱥ) of the canonical
// decomposition, recomposed (NFC), so composed and decomposed accents
// match each other while accents still count ("cafe" does not match
// "café"). A term matches when FoldSearch(text) contains FoldSearch(term).
// Invalid UTF-8 bytes pass through unchanged. All-ASCII input (most
// names and terms) takes a fast path with the same result: lower-cased
// A-Z, without copying when there is none. Safe for concurrent use.
func FoldSearch(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return foldSearchSlow(s)
		}
	}
	return strings.ToLower(s) // ASCII: Unicode folding and NFD/NFC are identities but for A-Z
}

// foldSearchSlow is FoldSearch for any input.
func foldSearchSlow(s string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFD.String(s)))
}

// SearchQuery is an in-chat message search.
type SearchQuery struct {
	ChatID string
	// Term is trimmed by the backend; "" = filters only. A match is a
	// FoldSearch substring of the text or caption, a document's file name,
	// a poll's question or options, or the display name of a mentioned
	// contact. More than MaxSearchTermRunes runes is ErrInvalid.
	Term string
	// Sender: "" anyone, SenderSelf our own messages, else a canonical
	// JID from SearchSenders (its stored aliases match too).
	Sender string
	From   time.Time // zero = open; inclusive
	Before time.Time // zero = open; exclusive (Before <= From: no hits)
	Limit  int       // clamped to 1..MaxSearchResults; <= 0 = MaxSearchResults
}

// Empty reports whether q searches nothing: no term (after trimming) and
// no sender or time filter. Searching it returns no messages and no error.
func (q SearchQuery) Empty() bool {
	return strings.TrimSpace(q.Term) == "" && q.Sender == "" && q.From.IsZero() && q.Before.IsZero()
}

// SearchSender is an author of a chat's stored messages.
type SearchSender struct {
	// JID is the canonical sender JID, or SenderSelf for our own messages;
	// pass it back as SearchQuery.Sender.
	JID string
	// Name is the contact's name (address book, push or business name);
	// "" when only the number is known and for Self.
	Name string
	Self bool
}

// MessageSearcher searches a chat's locally stored messages (no server
// search). Disk I/O only; never call it on the GTK main thread.
type MessageSearcher interface {
	// SearchMessages returns the hits of q, newest first, at most q.Limit:
	// full messages (entities, SenderName) without aux data. An empty
	// query (SearchQuery.Empty) returns nil. Cancelling ctx stops the scan
	// with ctx's error. Unknown chats return no hits.
	SearchMessages(ctx context.Context, q SearchQuery) ([]Message, error)
	// SearchSenders lists the chat's authors (deduplicated by canonical
	// JID), most recent activity first; our own messages are one entry
	// with Self set.
	SearchSenders(ctx context.Context, chatID string) ([]SearchSender, error)
}

// DefaultWindowRadius is the usual MessagesAround radius (messages on each
// side of the target); the backend caps it at 50.
const DefaultWindowRadius = 25

// MessageWindower reads stored history around a message and after a
// cursor, for timelines detached from the newest page. Messages carry aux
// data like FetchMessages. Disk I/O only; never call it on the GTK main
// thread.
type MessageWindower interface {
	// MessagesAround returns up to radius messages before and after id
	// plus the message itself, oldest first (radius <= 0 =
	// DefaultWindowRadius). hasOlder is true (older paging may still ask
	// the phone; an empty older page ends the history); hasNewer reports
	// stored messages after the window. A missing or hidden message is
	// ErrNotFound.
	MessagesAround(ctx context.Context, chatID, id string, radius int) (msgs []Message, hasOlder, hasNewer bool, err error)
	// MessagesAfter returns up to limit messages strictly after the
	// cursor, oldest first, and whether more are stored after them. It
	// never asks the phone: local history always holds the newest part.
	MessagesAfter(ctx context.Context, chatID string, limit int, after Cursor) (msgs []Message, hasNewer bool, err error)
}
