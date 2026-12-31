package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// mutedForever is the stored muted_until of a chat muted with no end
// (same convention as the previous muted_chats table).
const mutedForever = -1

// MuteForever, passed as ChatPatch.MutedUntil, mutes a chat with no end.
// A zero time unmutes.
var MuteForever = time.Unix(mutedForever, 0)

// ChatPatch updates a chat row; nil fields are left unchanged. Missing rows
// are created (Kind defaults to model.ChatDirect). A zero PinnedAt unpins,
// a zero MutedUntil unmutes, MuteForever mutes with no end.
type ChatPatch struct {
	JID                              string
	Kind                             *model.ChatKind
	Name                             *string
	ParentJID                        *string
	IsParent, IsDefaultSub, Archived *bool
	PinnedAt, MutedUntil             *time.Time
	MarkedUnread                     *bool // chats.marked_unread (model.Chat.MarkedUnread)
}

func pinnedValue(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.Unix()
}

func mutedValue(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func ensureChat(tx *sql.Tx, jid string, kind model.ChatKind) error {
	_, err := tx.Exec(`INSERT INTO chats (jid, kind) VALUES (?, ?) ON CONFLICT (jid) DO NOTHING`, jid, int(kind))
	return err
}

// UpsertChat creates or updates a chat row with the non-nil fields of p.
func (s *Store) UpsertChat(p ChatPatch) error {
	if p.JID == "" {
		return errors.New("store: empty chat JID")
	}
	type set struct {
		col string
		val any
	}
	var sets []set
	if p.Kind != nil {
		sets = append(sets, set{"kind", int(*p.Kind)})
	}
	if p.Name != nil {
		sets = append(sets, set{"name", nullIfEmpty(*p.Name)})
	}
	if p.ParentJID != nil {
		sets = append(sets, set{"parent_jid", nullIfEmpty(*p.ParentJID)})
	}
	if p.IsParent != nil {
		sets = append(sets, set{"is_parent", boolInt(*p.IsParent)})
	}
	if p.IsDefaultSub != nil {
		sets = append(sets, set{"is_default_sub", boolInt(*p.IsDefaultSub)})
	}
	if p.Archived != nil {
		sets = append(sets, set{"archived", boolInt(*p.Archived)})
	}
	if p.PinnedAt != nil {
		sets = append(sets, set{"pinned_at", pinnedValue(*p.PinnedAt)})
	}
	if p.MutedUntil != nil {
		sets = append(sets, set{"muted_until", mutedValue(*p.MutedUntil)})
	}
	if p.MarkedUnread != nil {
		sets = append(sets, set{"marked_unread", boolInt(*p.MarkedUnread)})
	}
	return s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, p.JID, model.ChatDirect); err != nil {
			return err
		}
		if len(sets) == 0 {
			return nil
		}
		q := `UPDATE chats SET `
		args := make([]any, 0, len(sets)+1)
		for i, st := range sets {
			if i > 0 {
				q += `, `
			}
			q += st.col + ` = ?` // column names are constants above
			args = append(args, st.val)
		}
		_, err := tx.Exec(q+` WHERE jid = ?`, append(args, p.JID)...)
		return err
	})
}

// TouchChat records a new message in a chat, creating the row if needed.
// The preview (last_message_id) and activity only move forward in time; an
// equal timestamp replaces the preview. incUnread adds one unread message.
func (s *Store) TouchChat(chatJID, lastMessageID string, at time.Time, incUnread bool) error {
	if chatJID == "" {
		return errors.New("store: empty chat JID")
	}
	return s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, chatJID, model.ChatDirect); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE chats SET
			last_message_id = CASE WHEN ?1 >= last_activity THEN ?2 ELSE last_message_id END,
			last_activity = MAX(last_activity, ?1),
			unread_count = unread_count + ?3
			WHERE jid = ?4`, at.Unix(), nullIfEmpty(lastMessageID), boolInt(incUnread), chatJID)
		return err
	})
}

// ClearUnread resets the unread count of a chat. Unknown chats are ignored.
func (s *Store) ClearUnread(chatJID string) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE chats SET unread_count = 0 WHERE jid = ?`, chatJID)
		return err
	})
}

// ChatKey holds the fields used by the LID and community caches.
type ChatKey struct {
	ID       string
	IsParent bool
}

// ChatKeys includes archived chats and communities with no messages.
func (s *Store) ChatKeys() ([]ChatKey, error) {
	rows, err := s.db.Query("SELECT jid, is_parent FROM chats")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatKey
	for rows.Next() {
		var c ChatKey
		if err := rows.Scan(&c.ID, &c.IsParent); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UnnamedGroups returns only groups whose names still need to be fetched.
// As with ChatKeys, this runs on connection and needs no message previews.
func (s *Store) UnnamedGroups() ([]string, error) {
	rows, err := s.db.Query(`SELECT jid FROM chats
		WHERE kind IN (?, ?) AND COALESCE(name, '') = ''
		ORDER BY archived, pinned_at DESC, last_activity DESC, jid`, model.ChatGroup, model.ChatCommunity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Chats returns every chat (archived included), pinned first (newest pin
// first), then by last activity; archived chats sort last. Last* fields come
// from the message named by last_message_id, or when that is a Hidden row
// from the newest visible message (see previewChats); LastSender is the
// sender JID for incoming messages in non-direct chats (the caller
// resolves names).
func (s *Store) Chats() ([]model.Chat, error) {
	return s.queryChats(``)
}

// Chat returns one chat row (same derivation as Chats) or ErrNotFound.
func (s *Store) Chat(jid string) (model.Chat, error) {
	cs, err := s.queryChats(`WHERE c.jid = ?`, jid)
	if err != nil {
		return model.Chat{}, err
	}
	if len(cs) == 0 {
		return model.Chat{}, ErrNotFound
	}
	return cs[0], nil
}

// queryer is what queryChats reads through (*sql.DB, *sql.Conn).
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// queryChats reads the chat rows and their last messages' entities in one
// deferred read transaction on one connection, so all SELECTs see the same
// WAL snapshot: a message stored between them cannot pair one message's text
// with another's entities. (db.Begin is not used: the DSN's
// _txlock=immediate would make it take the write lock.)
func (s *Store) queryChats(where string, args ...any) (out []model.Chat, err error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		return nil, err
	}
	defer func() {
		if _, rerr := conn.ExecContext(ctx, `ROLLBACK`); rerr != nil && err == nil {
			out, err = nil, rerr
		}
	}()
	out, err = scanChats(ctx, conn, where, args)
	if err != nil {
		return nil, err
	}
	if s.chatsReadHook != nil {
		s.chatsReadHook()
	}
	if err := loadLastEntities(ctx, conn, where, args, out); err != nil {
		return nil, err
	}
	return out, nil
}

// previewChats is the chats rows matching where (on alias c) with two
// derived columns: hid (the stored preview, last_message_id, is a Hidden
// row) and last_id, the preview to show: last_message_id, or for a hidden
// one the chat's newest visible message (NULL when there is none, so the
// chat reads as one without messages). Computed on read: no schema change,
// and nothing is lost when the rows become visible again.
func previewChats(where string) string {
	return `(SELECT c.*, h.id IS NOT NULL AS hid,
		CASE WHEN h.id IS NULL THEN c.last_message_id ELSE
			(SELECT v.id FROM messages v WHERE v.chat_jid = c.jid AND ` + visibleRow("v") + ` AND v.kind <> ` + strconv.Itoa(int(model.KindGroupNotice)) + `
			ORDER BY v.ts DESC, v.seq DESC, v.id DESC LIMIT 1) END AS last_id
		FROM chats c
		LEFT JOIN messages h ON h.chat_jid = c.jid AND h.id = c.last_message_id AND NOT ` + visibleRow("h") + `
		` + where + `) c`
}

// scanChats runs the chat-row SELECT of queryChats. A chat whose preview
// was a Hidden row takes its time (LastAt and the list order) from the
// visible message shown instead.
func scanChats(ctx context.Context, q queryer, where string, args []any) ([]model.Chat, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.jid, c.kind, COALESCE(c.name, ''), COALESCE(c.parent_jid, ''),
		c.is_parent, c.is_default_sub, COALESCE(c.pinned_at, 0), c.archived, c.muted_until,
		c.unread_count, CASE WHEN c.hid THEN COALESCE(m.ts, 0) ELSE c.last_activity END AS activity,
		COALESCE(c.marked_unread, 0),
		COALESCE(m.text, ''), COALESCE(m.kind, 0), COALESCE(m.sender_jid, ''), COALESCE(m.from_me, 0),
		COALESCE(m.status, 0), COALESCE(m.deleted, 0),
		COALESCE(mm.file_name, ''), COALESCE(mm.gif_playback, 0), COALESCE(mm.ptv, 0)
		FROM `+previewChats(where)+`
		LEFT JOIN messages m ON m.chat_jid = c.jid AND m.id = c.last_id
		LEFT JOIN message_media mm ON mm.chat_jid = c.jid AND mm.message_id = c.last_id
		ORDER BY c.archived ASC, c.pinned_at DESC, activity DESC, c.jid ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().Unix()
	var out []model.Chat
	for rows.Next() {
		var c model.Chat
		var isParent, isDefaultSub, archived, fromMe, deleted, marked, gif, videoNote int
		var pinnedAt, mutedUntil, lastActivity int64
		var sender string
		if err := rows.Scan(&c.ID, &c.Kind, &c.Name, &c.ParentJID, &isParent, &isDefaultSub,
			&pinnedAt, &archived, &mutedUntil, &c.Unread, &lastActivity, &marked,
			&c.LastMessage, &c.LastKind, &sender, &fromMe, &c.LastStatus, &deleted,
			&c.LastFileName, &gif, &videoNote); err != nil {
			return nil, err
		}
		if deleted != 0 {
			c.LastKind, c.LastMessage = model.KindDeleted, ""
		}
		// Only a document's name and a video's GIF flag are preview labels.
		if c.LastKind != model.KindDocument {
			c.LastFileName = ""
		}
		c.LastGIF = gif != 0 && c.LastKind == model.KindVideo
		c.LastVideoNote = videoNote != 0 && c.LastKind == model.KindVideo
		c.IsParent, c.IsDefaultSub, c.Archived, c.LastFromMe = isParent != 0, isDefaultSub != 0, archived != 0, fromMe != 0
		c.MarkedUnread = marked != 0
		if pinnedAt != 0 {
			c.Pinned, c.PinnedAt = true, time.Unix(pinnedAt, 0)
		}
		switch {
		case mutedUntil == mutedForever:
			c.Muted = true
		case mutedUntil != 0:
			c.MutedUntil = time.Unix(mutedUntil, 0)
			c.Muted = mutedUntil > now
		}
		if lastActivity != 0 {
			c.LastAt = time.Unix(lastActivity, 0)
		}
		if c.Kind != model.ChatDirect && !c.LastFromMe {
			c.LastSender = sender
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func lastEntitiesSQL(where string, byChat bool) string {
	join := "JOIN"
	if byChat {
		// SQLite preserves the order of a CROSS JOIN. Start with chats so
		// each preview looks up just its (chat_jid, message_id) range.
		join = "CROSS JOIN"
	}
	return `SELECT e.chat_jid, e.type, e.offset, e.length, COALESCE(e.data, '')
		FROM ` + previewChats(where) + `
		` + join + ` message_entities e ON e.chat_jid = c.jid AND e.message_id = c.last_id
		ORDER BY e.chat_jid, e.idx`
}

// loadLastEntities reads formatting for the previews in this snapshot.
func loadLastEntities(ctx context.Context, q queryer, where string, args []any, chats []model.Chat) error {
	if len(chats) == 0 {
		return nil
	}
	pos := make(map[string]int, len(chats))
	for i, c := range chats {
		pos[c.ID] = i
	}
	var byChat bool
	if where == "" {
		// With sparse formatting the planner can cheaply start from the entities.
		// The crossover is around four entities per chat. Bound the probe by
		// the chat count even when there are millions of historical entities.
		const probe = `SELECT EXISTS(SELECT 1 FROM message_entities LIMIT 1 OFFSET ?)`
		if err := q.QueryRowContext(ctx, probe, 4*len(chats)).Scan(&byChat); err != nil {
			return err
		}
	}
	rows, err := q.QueryContext(ctx, lastEntitiesSQL(where, byChat), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var jid string
		var e model.Entity
		if err := rows.Scan(&jid, &e.Type, &e.Offset, &e.Length, &e.Data); err != nil {
			return err
		}
		if i, ok := pos[jid]; ok {
			chats[i].LastEntities = append(chats[i].LastEntities, e)
		}
	}
	return rows.Err()
}

// SetUnread sets the unread count of a chat (history sync seeds the count
// the phone reports), creating the row if needed. n must not be negative.
func (s *Store) SetUnread(chatJID string, n int) error {
	if chatJID == "" {
		return errors.New("store: empty chat JID")
	}
	if n < 0 {
		return errors.New("store: negative unread count")
	}
	return s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, chatJID, model.ChatDirect); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE chats SET unread_count = ? WHERE jid = ?`, n, chatJID)
		return err
	})
}
