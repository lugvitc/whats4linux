package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// In-chat message search and history windows
// (docs/plans/2026-12-13-port-message-search.md). Privacy: search terms,
// message texts and resolved names are never logged.

var (
	_ model.MessageSearcher = (*Backend)(nil)
	_ model.MessageWindower = (*Backend)(nil)
)

// searchTerm trims a search term and rejects invalid UTF-8 and terms of
// more than model.MaxSearchTermRunes runes (model.ErrInvalid).
func searchTerm(term string) (string, error) {
	term = strings.TrimSpace(term)
	if !utf8.ValidString(term) || utf8.RuneCountInString(term) > model.MaxSearchTermRunes {
		return "", fmt.Errorf("%w: search term of %d bytes", model.ErrInvalid, len(term))
	}
	return term, nil
}

// SearchMessages searches the locally stored messages of q.ChatID
// (model.MessageSearcher); no server search. The chat is validated and
// canonicalised like other actions (model.ErrInvalid). A sender filter
// matches every stored JID that canonicalises to it (device suffixes,
// LIDs stored before their phone number was known). Besides text,
// captions, document file names and poll texts, a term matches messages
// that mention a contact whose current display name contains it
// (mentionedBy; names are resolved per search, never stored). Results
// carry sender names, not aux data.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) SearchMessages(ctx context.Context, q model.SearchQuery) ([]model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	chatJID, err := b.actionChat(q.ChatID)
	if err != nil {
		return nil, err
	}
	chat := chatJID.String()
	term, err := searchTerm(q.Term)
	if err != nil {
		return nil, err
	}
	if q.Empty() {
		return nil, nil
	}
	sq := store.SearchQuery{Term: term, From: q.From, Before: q.Before, Limit: q.Limit}
	switch q.Sender {
	case "":
	case model.SenderSelf:
		sq.Self = true
	default:
		if sq.Senders, err = b.senderAliases(ctx, chat, q.Sender); err != nil {
			return nil, err
		}
	}
	if term != "" {
		sq.Mentions = b.mentionedBy(ctx, term)
	}
	msgs, err := b.st().SearchMessages(ctx, chat, sq)
	if err != nil {
		return nil, err
	}
	b.fillSenderNames(msgs)
	return msgs, nil
}

// senderAliases is the canonical form of sender (a JID from the UI,
// model.ErrInvalid otherwise) and every stored sender JID of chat that
// canonicalises to it.
func (b *Backend) senderAliases(ctx context.Context, chat, sender string) ([]string, error) {
	if len(sender) > maxJIDLen {
		return nil, fmt.Errorf("%w: sender JID of %d bytes", model.ErrInvalid, len(sender))
	}
	j, err := parseJID(sender)
	if err != nil || j.User == "" {
		return nil, fmt.Errorf("%w: sender %q", model.ErrInvalid, sender)
	}
	target := b.canon(j.ToNonAD()).String()
	stored, err := b.st().MessageSenders(ctx, chat)
	if err != nil {
		return nil, err
	}
	out := []string{target}
	for _, s := range stored {
		if s != store.SelfSender && s != target && canonJIDString(b.canon, s) == target {
			out = append(out, s)
		}
	}
	return out, nil
}

// mentionedBy returns the JIDs a stored Mention entity may name for every
// contact whose display name (contactName: full, first, push or business
// name) contains term (folded, see model.FoldSearch): the contact's JID,
// its canonical form and, for a phone number, its LID — a mention is
// stored with the JID canonical when it arrived. Each distinct name is
// folded once per call (a person is often stored under both its number
// and its LID); blank names are skipped unfolded. Without a contact store
// it returns nil; a failing one is logged (never the term) and ignored.
func (b *Backend) mentionedBy(ctx context.Context, term string) []string {
	cs := b.contactStore()
	if cs == nil {
		return nil
	}
	all, err := cs.GetAllContacts(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.log.Warnf("search: contact names: %v", err)
		}
		return nil
	}
	ft := model.FoldSearch(term)
	seen := map[string]bool{}
	var out []string
	add := func(j types.JID) {
		if s := j.String(); !j.IsEmpty() && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	hits := make(map[string]bool, len(all)) // name -> matches ft
	for j, info := range all {
		name := contactName(info)
		hit, known := hits[name]
		if !known {
			hit = !blankName(name) && strings.Contains(model.FoldSearch(name), ft)
			hits[name] = hit
		}
		if !hit {
			continue
		}
		j = j.ToNonAD()
		add(j)
		c := b.canon(j)
		add(c)
		if lid, ok := lidForPN(ctx, b.lidMap(), c); ok {
			add(lid)
		}
	}
	return out
}

// SearchSenders lists the authors of chatID's stored messages
// (model.MessageSearcher): most recent activity first, deduplicated by
// canonical JID (the first, most recent, wins), our own messages as one
// Self entry. Name is the contact's name, looked up under the canonical
// JID and then its LID; "" when only the number is known.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) SearchSenders(ctx context.Context, chatID string) ([]model.SearchSender, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	chat, err := b.actionChat(chatID)
	if err != nil {
		return nil, err
	}
	stored, err := b.st().MessageSenders(ctx, chat.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.SearchSender, 0, len(stored))
	seen := map[string]bool{}
	for _, s := range stored {
		if s == store.SelfSender {
			out = append(out, model.SearchSender{JID: model.SenderSelf, Self: true})
			continue
		}
		c := canonJIDString(b.canon, s)
		if seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, model.SearchSender{JID: c, Name: b.knownName(ctx, c)})
	}
	return out, nil
}

// knownName is the contact name of canonical JID jid ("" when only the
// number is known): from the contact under jid, else under its LID.
func (b *Backend) knownName(ctx context.Context, jid string) string {
	cs := b.contactStore()
	j, err := types.ParseJID(jid)
	if cs == nil || err != nil {
		return ""
	}
	if info, err := cs.GetContact(ctx, j); err == nil {
		if n := contactName(info); !blankName(n) {
			return n
		}
	}
	if lid, ok := lidForPN(ctx, b.lidMap(), j); ok {
		if info, err := cs.GetContact(ctx, lid); err == nil && !blankName(contactName(info)) {
			return contactName(info)
		}
	}
	return ""
}

// MessagesAround returns the stored history around message id of chatID
// (model.MessageWindower; see store.MessagesAround: radius <= 0 = 25, at
// most 50) with sender names and aux data, like FetchMessages. The chat
// and ID are validated (model.ErrInvalid); a missing or hidden message is
// model.ErrNotFound. No network.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) MessagesAround(ctx context.Context, chatID, id string, radius int) ([]model.Message, bool, bool, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, false, false, opErr
	}
	defer done()
	chatJID, err := b.actionChat(chatID)
	if err != nil {
		return nil, false, false, err
	}
	if err := validMessageID(id); err != nil {
		return nil, false, false, err
	}
	chat := chatJID.String()
	msgs, older, newer, err := b.st().MessagesAround(chat, id, radius)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, false, fmt.Errorf("%w: message %s/%s", model.ErrNotFound, chat, id)
	}
	if err != nil {
		return nil, false, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, false, err
	}
	b.fillSenderNames(msgs)
	b.enrich(chat, msgs)
	return msgs, older, newer, nil
}

// MessagesAfter returns up to limit stored messages of chatID strictly
// after the cursor, oldest first, and whether more are stored after them
// (model.MessageWindower; limit clamped to 1..200), with sender names and
// aux data. It never asks the phone: local history holds the newest part.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) MessagesAfter(ctx context.Context, chatID string, limit int, after model.Cursor) ([]model.Message, bool, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, false, opErr
	}
	defer done()
	chatJID, err := b.actionChat(chatID)
	if err != nil {
		return nil, false, err
	}
	chat := chatJID.String()
	msgs, newer, err := b.st().MessagesAfter(chat, limit, after)
	if err != nil {
		return nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	b.fillSenderNames(msgs)
	b.enrich(chat, msgs)
	return msgs, newer, nil
}
