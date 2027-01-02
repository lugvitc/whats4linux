package store

// schemaVersion is stored in PRAGMA user_version. Open refuses databases
// written by a newer schema and upgrades older ones with migrations.
const schemaVersion = 19

// schemaSQL is the version 1 data.db schema. Message-scoped auxiliary tables
// keep the columns of their predecessors in internal/query, re-keyed on
// (chat_jid, message_id) with cascading foreign keys so deletes and LID->PN
// merges carry child rows.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS chats (
  jid TEXT PRIMARY KEY, kind INTEGER NOT NULL,
  name TEXT, parent_jid TEXT, is_parent INTEGER DEFAULT 0, is_default_sub INTEGER DEFAULT 0,
  pinned_at INTEGER, archived INTEGER DEFAULT 0, muted_until INTEGER DEFAULT 0,
  unread_count INTEGER DEFAULT 0, last_message_id TEXT, last_activity INTEGER DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chats_activity ON chats(archived, pinned_at DESC, last_activity DESC);

CREATE TABLE IF NOT EXISTS messages (
  chat_jid TEXT NOT NULL, id TEXT NOT NULL, sender_jid TEXT NOT NULL,
  ts INTEGER NOT NULL, from_me INTEGER NOT NULL, kind INTEGER NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  reply_to_id TEXT, reply_to_sender TEXT,
  edited INTEGER DEFAULT 0, forwarded INTEGER DEFAULT 0, deleted INTEGER DEFAULT 0,
  status INTEGER DEFAULT 0,
  PRIMARY KEY (chat_jid, id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS messages_cursor ON messages(chat_jid, ts DESC, id DESC);
CREATE INDEX IF NOT EXISTS messages_sender ON messages(sender_jid);

CREATE TABLE IF NOT EXISTS message_entities (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, idx INTEGER NOT NULL,
  type INTEGER NOT NULL, offset INTEGER NOT NULL, length INTEGER NOT NULL, data TEXT,
  PRIMARY KEY (chat_jid, message_id, idx),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS message_media (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  type INTEGER NOT NULL, url TEXT, mimetype TEXT, direct_path TEXT, media_key BLOB,
  file_sha256 BLOB, file_enc_sha256 BLOB, width INTEGER, height INTEGER, file_name TEXT,
  gif_playback INTEGER DEFAULT 0, thumbnail BLOB,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);

CREATE TABLE IF NOT EXISTS reactions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  sender_id TEXT NOT NULL, emoji TEXT NOT NULL,
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE INDEX IF NOT EXISTS reactions_message ON reactions(chat_jid, message_id);
CREATE INDEX IF NOT EXISTS reactions_sender ON reactions(sender_id);

CREATE TABLE IF NOT EXISTS polls (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  name TEXT NOT NULL, options_json TEXT NOT NULL, selectable_count INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);

CREATE TABLE IF NOT EXISTS poll_votes (
  chat_jid TEXT NOT NULL, poll_message_id TEXT NOT NULL,
  sender_jid TEXT NOT NULL, options_json TEXT NOT NULL, updated_at INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, poll_message_id, sender_jid),
  FOREIGN KEY (chat_jid, poll_message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);

CREATE TABLE IF NOT EXISTS link_previews (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  url TEXT, title TEXT, description TEXT, thumbnail BLOB,
  direct_path TEXT, media_key BLOB, file_sha256 BLOB, file_enc_sha256 BLOB,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);

CREATE TABLE IF NOT EXISTS pinned_messages (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  sender_jid TEXT NOT NULL, pinned_at INTEGER NOT NULL, expiry INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE INDEX IF NOT EXISTS pinned_messages_sender ON pinned_messages(sender_jid);
CREATE INDEX IF NOT EXISTS pinned_messages_pinned_at ON pinned_messages(pinned_at DESC);

CREATE TABLE IF NOT EXISTS call_history (
  call_id TEXT PRIMARY KEY,
  peer_jid TEXT NOT NULL, chat_jid TEXT NOT NULL,
  direction TEXT NOT NULL, state TEXT NOT NULL, reason TEXT DEFAULT '',
  started_at INTEGER NOT NULL, ended_at INTEGER DEFAULT 0
);
CREATE INDEX IF NOT EXISTS call_history_started ON call_history(started_at DESC);
CREATE INDEX IF NOT EXISTS call_history_chat ON call_history(chat_jid, started_at DESC);

CREATE TABLE IF NOT EXISTS image_index (
  message_id TEXT PRIMARY KEY,
  sha256 TEXT NOT NULL, mime TEXT, width INTEGER, height INTEGER, created_at INTEGER
);
CREATE INDEX IF NOT EXISTS image_index_sha ON image_index(sha256);

CREATE TABLE IF NOT EXISTS avatars (
  jid TEXT PRIMARY KEY, path TEXT NOT NULL, updated_at INTEGER NOT NULL DEFAULT 0
);
`

// migrations upgrade the schema one version at a time: migrations[i] turns
// version i+1 into version i+2. Append only; never edit a shipped step. Each
// runs inside the transaction that applies schemaSQL and bumps user_version,
// so a failing step leaves the database untouched.
var migrations = []string{
	// 2 (user-approved 2026-12-12): a snippet of the quoted message for
	// replies to messages that are not stored locally, and per-recipient
	// delivery receipts (message info). ts is Unix seconds of the receipt.
	`ALTER TABLE messages ADD COLUMN reply_to_kind INTEGER;
ALTER TABLE messages ADD COLUMN reply_to_text TEXT;
CREATE TABLE message_receipts (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, recipient_jid TEXT NOT NULL,
  status INTEGER NOT NULL, ts INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, message_id, recipient_jid),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;`,
	// 3 (user-approved 2026-12-12): the marked-unread flag of a chat, media
	// metadata known before download (size in bytes, duration in seconds,
	// voice note), and receipts keeping each recipient's delivered, read
	// and played times (Unix seconds; NULL = not yet) instead of one status.
	// message_receipts is rebuilt (create, copy, drop, rename): an old row's
	// ts moves into the column of its status (2 delivered, 3 read, 4 played,
	// the append-only model.MessageStatus values); other statuses keep the
	// row with no time. Orphan receipts (no parent message, only possible if
	// foreign keys were ever off) are dropped instead of failing the copy. messages.seq is the arrival sequence (assigned on
	// first insert, never changed; ties at one second keep arrival order):
	// existing rows are numbered in (ts, id) order, and messages_seq serves
	// the (ts, seq) paging order.
	`ALTER TABLE chats ADD COLUMN marked_unread INTEGER DEFAULT 0;
ALTER TABLE message_media ADD COLUMN file_length INTEGER;
ALTER TABLE message_media ADD COLUMN seconds INTEGER;
ALTER TABLE message_media ADD COLUMN ptt INTEGER DEFAULT 0;
CREATE TABLE message_receipts_v3 (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, recipient_jid TEXT NOT NULL,
  delivered_at INTEGER, read_at INTEGER, played_at INTEGER,
  PRIMARY KEY (chat_jid, message_id, recipient_jid),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;
INSERT INTO message_receipts_v3 (chat_jid, message_id, recipient_jid, delivered_at, read_at, played_at)
  SELECT chat_jid, message_id, recipient_jid,
    CASE WHEN status = 2 THEN ts END, CASE WHEN status = 3 THEN ts END, CASE WHEN status = 4 THEN ts END
  FROM message_receipts
  WHERE EXISTS (SELECT 1 FROM messages m
    WHERE m.chat_jid = message_receipts.chat_jid AND m.id = message_receipts.message_id);
DROP TABLE message_receipts;
ALTER TABLE message_receipts_v3 RENAME TO message_receipts;
ALTER TABLE messages ADD COLUMN seq INTEGER;
UPDATE messages SET seq = r.n FROM
  (SELECT chat_jid, id, ROW_NUMBER() OVER (ORDER BY ts, id) AS n FROM messages) AS r
  WHERE messages.chat_jid = r.chat_jid AND messages.id = r.id;
CREATE INDEX messages_seq ON messages(chat_jid, ts, seq);`,
	// 4 (user-approved 2026-12-12): a chat's disappearing-messages timer
	// (seconds, 0 = off) and when that setting changed (Unix seconds), so
	// the timer survives restarts and an older update never overwrites a
	// newer one.
	`ALTER TABLE chats ADD COLUMN ephemeral_timer INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chats ADD COLUMN ephemeral_since INTEGER NOT NULL DEFAULT 0;`,
	// 5 (M5 integration, 2026-12-12): status updates (status@broadcast)
	// the user viewed, so the status rings stay grey across restarts, and
	// the raw sender JID (LID or phone number, without device) a status
	// arrived with, so its seen receipt answers in that addressing even
	// when the update is known only from the store (messages keep the
	// canonical phone-number sender). Times are Unix seconds of the local
	// clock; both tables are pruned with the 24-hour status window. Keyed
	// by status ID only (status@broadcast is one chat), with no foreign
	// key: a row may precede or outlive its message.
	`CREATE TABLE status_views (
  status_id TEXT PRIMARY KEY, viewed_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX status_views_at ON status_views(viewed_at);
CREATE TABLE status_senders (
  status_id TEXT PRIMARY KEY, sender_raw TEXT NOT NULL, received_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX status_senders_at ON status_senders(received_at);`,
	// 6 (wave 3, 2026-12-13): starred messages and the view-once flag.
	// starred_messages is keyed by message with no foreign key: a star
	// synced from another device (app state) may arrive before history
	// sync stores its message, and shows once the message is stored.
	// starred_at is Unix seconds of the star (newest first in the starred
	// list). messages.view_once marks view-once messages (never
	// forwarded). messages.forwarded keeps holding 0/1 for old rows and
	// now stores the forwarding score (0 = not forwarded) for new ones.
	// message_media.media_key_timestamp is when the media key was made
	// (Unix seconds, NULL = unknown): forwards re-upload media the CDN may
	// have dropped.
	`CREATE TABLE starred_messages (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, starred_at INTEGER NOT NULL,
  PRIMARY KEY (chat_jid, message_id)
) WITHOUT ROWID;
CREATE INDEX starred_messages_at ON starred_messages(starred_at DESC);
ALTER TABLE messages ADD COLUMN view_once INTEGER NOT NULL DEFAULT 0;
ALTER TABLE message_media ADD COLUMN media_key_timestamp INTEGER;`,
	// 7 (business/community port, user-approved 2026-12-13): business
	// cards and the video-note flag. business_cards holds the decoded,
	// sanitized card of a business message (model.BusinessCard: format,
	// header title, footer, actions as JSON), never the raw protobuf; it
	// follows its message on delete and LID->PN merge (cascade) and is
	// dropped by revokes and edits. message_media.ptv marks a video note
	// (PTV, a round video message), so previews say "Video note" and a
	// forward stays one.
	`ALTER TABLE message_media ADD COLUMN ptv INTEGER NOT NULL DEFAULT 0;
CREATE TABLE business_cards (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  format INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '', footer TEXT NOT NULL DEFAULT '',
  actions_json TEXT NOT NULL,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;`,
	// 8: preserve the parent message ID of WhatsApp album items.
	`ALTER TABLE message_media ADD COLUMN album_id TEXT;`,
	// 9: keep local deletions until linked devices have received them.
	`CREATE TABLE IF NOT EXISTS pending_delete_for_me (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, sender_jid TEXT NOT NULL,
  from_me INTEGER NOT NULL, ts INTEGER NOT NULL,
  UNIQUE (chat_jid, message_id)
);`,
	// 10: phone-synced sticker references and desktop favorites. Stickers
	// already in chat history are queried in place, without copying files.
	`CREATE TABLE IF NOT EXISTS sticker_library (
  sha BLOB PRIMARY KEY CHECK(length(sha) = 32),
  direct_path TEXT, media_key BLOB, enc_sha BLOB, file_length INTEGER,
  favorite INTEGER NOT NULL DEFAULT 0, local_favorite INTEGER,
  sent_at INTEGER NOT NULL DEFAULT 0, removed_at INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS sticker_sources ON message_media(file_sha256) WHERE type = 5;`,
	// 11: desktop call shortcuts, separate from WhatsApp's synced favourites.
	`CREATE TABLE IF NOT EXISTS call_favorites (jid TEXT PRIMARY KEY) WITHOUT ROWID;`,
	// 12: ephemeral status styling and per-account hidden status senders.
	`CREATE TABLE IF NOT EXISTS status_styles (
 status_id TEXT PRIMARY KEY, background INTEGER NOT NULL,
 font INTEGER NOT NULL, posted_at INTEGER NOT NULL
 ) WITHOUT ROWID;
 CREATE TABLE IF NOT EXISTS status_hidden (jid TEXT PRIMARY KEY) WITHOUT ROWID;`,
	// 13: extended poll settings, retained for display and failed-send retry.
	addPollHideNames + addPollEndTime,
	// 14: selected text belongs to the reply, not the quoted message.
	`ALTER TABLE messages ADD COLUMN reply_selection TEXT;`,
	// 15: keep edits recoverable when the app closes before their send settles.
	`CREATE TABLE IF NOT EXISTS pending_edits (
 chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
 original_text TEXT NOT NULL, original_entities TEXT NOT NULL, original_edited INTEGER NOT NULL,
 new_text TEXT NOT NULL, new_entities TEXT NOT NULL, payload BLOB NOT NULL,
 PRIMARY KEY (chat_jid, message_id),
 FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;`,
	// 16: remember whether a call was a video call.
	`ALTER TABLE call_history ADD COLUMN video INTEGER NOT NULL DEFAULT 0;`,
	// 17: only outgoing messages with StatusPending need recovery.
	`CREATE INDEX IF NOT EXISTS messages_pending_send ON messages(status) WHERE ` + pendingSendWhere + `;`,
	// 18: the first v17 builds also indexed every message just to read MAX(seq).
	// Seed the counter once, then retire that index. Inserts and filling a
	// legacy NULL sequence advance the counter in the message transaction.
	// Removing a message must never move the counter backwards.
	`CREATE TABLE IF NOT EXISTS message_sequence (
  id INTEGER PRIMARY KEY CHECK(id=1), value INTEGER NOT NULL
);
INSERT INTO message_sequence VALUES (1, (SELECT COALESCE(MAX(seq), 0) FROM messages))
ON CONFLICT(id) DO UPDATE SET value = MAX(value, excluded.value);
DROP INDEX IF EXISTS messages_max_seq;
CREATE TRIGGER IF NOT EXISTS messages_seq_insert AFTER INSERT ON messages WHEN NEW.seq IS NOT NULL
BEGIN
  UPDATE message_sequence SET value = NEW.seq WHERE id = 1 AND value < NEW.seq;
END;
CREATE TRIGGER IF NOT EXISTS messages_seq_update AFTER UPDATE OF seq ON messages
WHEN NEW.seq IS NOT NULL AND (OLD.seq IS NULL OR OLD.seq < NEW.seq)
BEGIN
  UPDATE message_sequence SET value = NEW.seq WHERE id = 1 AND value < NEW.seq;
END;
CREATE INDEX IF NOT EXISTS messages_reply_sender ON messages(reply_to_sender) WHERE reply_to_sender IS NOT NULL;
CREATE INDEX IF NOT EXISTS messages_lid_sender ON messages(sender_jid) WHERE ` + lidSenderWhere + `;`,
	// 19: what puts chats in the archive and takes them out (archive.go).
	// Chats archived before keep their place whatever messages they hold,
	// until the next full sync tells when they were archived.
	`ALTER TABLE chats ADD COLUMN archive_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chats ADD COLUMN unarchived_at INTEGER NOT NULL DEFAULT 0;
UPDATE chats SET archive_at = MAX(1, last_activity) WHERE archived = 1;
CREATE TABLE IF NOT EXISTS unarchive_period (
  id INTEGER PRIMARY KEY CHECK (id = 1), since INTEGER NOT NULL, until INTEGER NOT NULL
);`,
}

// Keep these predicates identical in partial indexes and their lookups.
// StatusPending is persisted as 0. SQLite's LIKE is ASCII case-insensitive.
const (
	pendingSendWhere = "from_me = 1 AND status = 0"
	lidSenderWhere   = "substr(sender_jid, -4) COLLATE NOCASE = '@lid'"
)

const (
	addPollHideNames = "ALTER TABLE polls ADD COLUMN hide_voter_names INTEGER NOT NULL DEFAULT 0;"
	addPollEndTime   = "ALTER TABLE polls ADD COLUMN end_time INTEGER NOT NULL DEFAULT 0;"
)
