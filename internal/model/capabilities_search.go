package model

import (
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
// Invalid UTF-8 bytes pass through unchanged. Safe for concurrent use.
func FoldSearch(s string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFD.String(s)))
}
