# whats4linux GTK4 rewrite — design

Date: 2026-12-11 · Branch: `experimental-native` · Status: approved by user (2026-12-11)
Supersedes the scope of `2026-12-11-native-gtk-ui-design.md` (the mock-UI phase, which is done
and reused here).

## Intent

Replace the Wails/WebKitGTK frontend with a native GTK4 frontend and make it the app. The
webview is heavy; the native UI must be lighter, idle at ~0% CPU, and reach feature parity with
the current web frontend. The Wails app will be deprecated once this is ready, so on this
branch **everything that exists only because of Wails is removed**, including backend shapes
Wails forced (HTML-rendered message text, JSON-shaped event maps, base64 data URLs for images).
This is a full frontend rewrite; the backend is reshaped where needed. The app is still in
development: **all existing local data is discarded** (old `messages.db`, `session.wa`,
`app.db` — the account they belonged to no longer exists), so no data migration is needed.

## Goals

1. One Go module, one binary `whats4linux` that runs the GTK4 UI on the real WhatsApp backend
   (whatsmeow). Same single-instance behaviour, tray helper, notifications.
2. Feature parity with the web frontend (inventory below), visually matching it (the mock-UI
   rules continue: where a spec and the current React UI differ, React wins).
3. New message storage: **plain text + independent formatting entities** (Telegram-style), no
   HTML anywhere in the pipeline.
4. Backend exposes typed Go APIs and typed events consumed directly by the UI (no
   serialization layer).
5. The fake backend remains for development, tests and screenshots (`--fake <scenario>`).

## Non-goals

- Windows/macOS builds.
- User custom **JavaScript** injection (no webview). Custom **CSS** stays (now GTK CSS).
- The gsap animation/ease editor (`ComponentEaseSelector`, `EaseEditor`) — web-only concept.
- Data migration from the old databases.

## Anti-goals (failure even if it "works")

- Any webview/WebKit dependency left in the binary.
- Idle CPU above ~0% (no per-frame callbacks left running, no polling loops on the main thread).
- Network or disk I/O on the GTK main thread, or per-render network calls.
- Regressing protocol behaviour the current backend got right: LID↔PN canonicalisation,
  history sync on pairing and on demand, archived-chat notification suppression, community
  handling, `EmitAppStateEventsOnFullSync`.
- Schema changes beyond what this document approves without asking the user first.

## Constraints

- Go 1.26.5; whatsmeow as pinned in root `go.mod`.
- **GTK floor 4.14 (user decision 2C):** gotk4 is pinned to **v0.3.1**, whose generated
  bindings call nothing newer than GTK 4.14 (verified by mapping every `gtk_/gdk_/gsk_` symbol
  it calls to its `GDK_AVAILABLE_IN_*` header annotation; v0.4.x needs 4.22). This makes Ubuntu
  24.04 (4.14), Debian 13 (4.18), Fedora 40+ and Arch build and run targets. Our own cgo helpers
  and CSS must stay ≤ 4.14 (today they need ≤ 4.12). Features from newer GTK are used only
  behind runtime checks with fallbacks (e.g. `gtk-interface-color-scheme` is 4.20+: on older
  GTK, system dark mode comes from the XDG settings portal `org.freedesktop.appearance
  color-scheme` over D-Bus).
  > **Update 2026-12-13:** the user lifted this pin for the gotk4 v0.4.1 memory fix. The floor is now **GTK 4.22** (Arch, Fedora 43+, Ubuntu 26.04+); Ubuntu 24.04 and Debian 13 are no longer supported. The 4.14 reasoning below is historical.
- The mock UI (written against v0.4.1) is ported to v0.3.1 in M1.
- User rules: pure-Go code ≥95% unit-test coverage with edge cases; GTK widgets covered by
  display smoke/screenshot tests (exempt from the 95% rule — recorded exception); conventional
  commits with **no AI attribution**; commit as work completes; specs/plans in `docs/specs`,
  `docs/plans`.
- GTK calls only on the main thread; backend events marshalled with `glib.IdleAdd`.
- Linux only. Runtime deps: gtk4, gstreamer (media playback), libnotify via beeep, audio via
  malgo (calls).

## Approaches considered (user picked 1)

| Approach | Trade-off | Decision |
|---|---|---|
| 1. Reshape `api` into a GTK-facing backend service implementing `model.Backend` | Keeps all WhatsApp logic and the mock UI; removes Wails shapes at the source | **Chosen** |
| 2. Keep `api` and add a translation layer for GTK | Least churn; keeps HTML/JSON/Wails shapes and adds a layer to every call | Rejected |
| 3. Rewrite the backend from scratch on whatsmeow | Cleanest; discards months of protocol fixes; slowest, riskiest | Rejected |

Data-storage options considered: keep HTML in DB (rejected: HTML stays on the hot path),
convert old rows (moot: old data discarded). **Chosen by user: new schema, text + entities.**

## Architecture

```
cmd/whats4linux/main.go        flags (incl. --fake <scenario>, --theme, --css-dev, --screenshot)
internal/model                 (from native/model) domain types, Event, Backend interfaces
internal/view                  (from native/view) pure formatting/derivation + text rendering helpers
internal/textfmt               NEW: WhatsApp markup ⇄ (text, entities); URL detection
internal/ui/gtk                (from native/gtkui) all widgets, CSS, screenshot mode
internal/fake                  (from native/fake) fake Backend, grows with the interfaces
internal/backend               (from api/) reshaped service implementing model.Backend
internal/store                 NEW schema (below), single-writer pattern kept
internal/wa, voip, cache, misc, settings, query   kept, adjusted as needed
shared/socket, systray/        tray helper kept; the Wails runtime import in shared/socket is removed (builder check). Tray needs GTK3 + appindicator at runtime (getlantern/systray)
```

Removed: `frontend/`, `wails.json`, Wails parts of `cmd/` and `main.go` (`//go:embed
frontend/dist`), `internal/server` (asset server), `internal/markdown` (HTML renderer; replaced
by `textfmt`), all `runtime.*` Wails calls, `GetCustomJS/SetCustomJS`, base64 image APIs, the
`native/` module (merged into root). `build/` keeps only icons/desktop files needed for
packaging.

### Backend shape

- `model.Backend` is split into focused interfaces composed into one (e.g. `Auth`, `Chats`,
  `Messages`, `Media`, `Groups`, `Calls`, `Settings`), each with a fake implementation.
- Events: one typed channel `Events() <-chan model.Event`, `Event` extended with types for
  reactions, receipts, presence/typing, chat updates (pin/archive/mute/name/picture),
  history-sync progress, call state, notification toggles, logout. No `map[string]any`.
- Media is exchanged as **file paths** into the on-disk cache (plus dimensions/mime), never
  base64. Thumbnails stored as files.
- Unread counts are **persisted** (new `chats.unread_count`), updated on incoming messages and
  `MarkRead` (today the React app counts per session).
- Delivery status is **persisted per message** (`messages.status`), updated from receipts;
  receipts carry message IDs.

### Text + entities

`internal/textfmt.Parse(markup string, mentioned []types.JID) (text string, ents []model.Entity)`
converts WhatsApp markup (`*bold*`, `_italic_`, `~strike~`, `` `code` ``, ```` ```block``` ````,
`> quote`, `- `/`* ` bullets, `1. ` numbered, `@<number>` mentions resolved against
`ContextInfo.MentionedJID`, URLs) to plain text plus entities, and `textfmt.Format` does the
reverse for sending (composer produces markup the way WhatsApp clients do). Rules follow
WhatsApp's actual behaviour (markers must hug non-space text, no nesting of `code`, etc.).

```go
type EntityType uint8 // Bold, Italic, Strike, Code, Pre, Quote, BulletItem, NumberedItem, URL, Mention
type Entity struct {
    Type   EntityType
    Offset int    // byte offset into Text (UTF-8)
    Length int    // byte length
    Data   string // URL for URL; JID for Mention; language for Pre (optional)
}
```

Offsets are **UTF-8 byte offsets** (Go- and Pango-native; Telegram uses UTF-16 units, which we
don't need). The GTK layer converts (text, entities) to Pango attributes (no markup string
escaping), with mention display names resolved at render time from contacts and cached.

### Storage schema (new files, approved by approving this doc)

Config dir `$XDG_CONFIG_HOME/whats4linux/`: `session.db` (whatsmeow sqlstore,
library-managed), `data.db` (app data below, WAL, `foreign_keys=ON`, `busy_timeout=5000`),
and the existing JSON/CSS files (`app_settings.json`, `settings.json`, `custom.css`) kept as
files. Cache stays in `$XDG_CACHE_HOME/whats4linux/` (media, avatars, thumbnails), index
tables in `data.db`. At switch-over the old `messages.db`, `session.wa`, `app.db` and the old
cache directory contents are deleted once (user approved).

```sql
CREATE TABLE chats (
  jid TEXT PRIMARY KEY, kind INTEGER NOT NULL,            -- direct/group/community/newsletter/broadcast
  name TEXT, parent_jid TEXT, is_parent INTEGER DEFAULT 0, is_default_sub INTEGER DEFAULT 0,
  pinned_at INTEGER, archived INTEGER DEFAULT 0, muted_until INTEGER DEFAULT 0,
  unread_count INTEGER DEFAULT 0, last_message_id TEXT, last_activity INTEGER DEFAULT 0
);
CREATE INDEX chats_activity ON chats(archived, pinned_at DESC, last_activity DESC);

CREATE TABLE messages (
  chat_jid TEXT NOT NULL, id TEXT NOT NULL, sender_jid TEXT NOT NULL,
  ts INTEGER NOT NULL, from_me INTEGER NOT NULL, kind INTEGER NOT NULL,
  text TEXT NOT NULL DEFAULT '',           -- plain text (body or caption), no markup
  reply_to_id TEXT, reply_to_sender TEXT,
  edited INTEGER DEFAULT 0, forwarded INTEGER DEFAULT 0, deleted INTEGER DEFAULT 0,
  status INTEGER DEFAULT 0,                -- pending/sent/delivered/read/played/failed
  PRIMARY KEY (chat_jid, id)
) WITHOUT ROWID;
CREATE INDEX messages_cursor ON messages(chat_jid, ts DESC, id DESC);
CREATE INDEX messages_sender ON messages(sender_jid);   -- user-approved 2026-12-12 (LID→PN sender rewrite)

-- user-approved 2026-12-12 (M3 message info; replies to unstored messages)
ALTER TABLE messages ADD COLUMN reply_to_kind INTEGER;
ALTER TABLE messages ADD COLUMN reply_to_text TEXT;
-- user-approved 2026-12-12 (M3 marked-unread dot; M4 media metadata before download)
ALTER TABLE chats ADD COLUMN marked_unread INTEGER DEFAULT 0;
ALTER TABLE message_media ADD COLUMN file_length INTEGER;
ALTER TABLE message_media ADD COLUMN seconds INTEGER;
ALTER TABLE message_media ADD COLUMN ptt INTEGER DEFAULT 0;
-- user-approved 2026-12-12 (arrival order within the same second)
ALTER TABLE messages ADD COLUMN seq INTEGER;            -- monotonic per first insert; paging/sort by (ts, seq)
CREATE INDEX messages_seq ON messages(chat_jid, ts, seq);
-- user-approved 2026-12-12 (disappearing-message timers survive restarts)
ALTER TABLE chats ADD COLUMN ephemeral_timer INTEGER NOT NULL DEFAULT 0;  -- seconds, 0 = off
ALTER TABLE chats ADD COLUMN ephemeral_since INTEGER NOT NULL DEFAULT 0;  -- unix s of the setting change
CREATE TABLE message_receipts (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, recipient_jid TEXT NOT NULL,
  delivered_at INTEGER, read_at INTEGER, played_at INTEGER,   -- user-approved 2026-12-12 (both times kept)
  PRIMARY KEY (chat_jid, message_id, recipient_jid),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;

CREATE TABLE message_entities (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL, idx INTEGER NOT NULL,
  type INTEGER NOT NULL, offset INTEGER NOT NULL, length INTEGER NOT NULL, data TEXT,
  PRIMARY KEY (chat_jid, message_id, idx),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id) ON DELETE CASCADE
) WITHOUT ROWID;
```

Auxiliary tables (builder check, my calls):
- Message-scoped tables (`message_media`, `reactions`, `polls`, `poll_votes`, `link_previews`,
  `pinned_messages`) keep their columns, re-keyed on `(chat_jid, message_id)` with FKs
  `ON DELETE CASCADE ON UPDATE CASCADE`.
- `call_history` keeps its own key (`call_id`), no FK.
- `read_receipts` is dropped (unused today; per-message `status` replaces it).
- `image_index` keeps its own key, no FK; avatars move to their own `avatars(jid PRIMARY KEY,
  path, updated_at)` table so cache eviction and avatar refresh are independent of messages.
- `pinned_chats`, `archived_chats`, `muted_chats` and `whats4linux_groups` fold into `chats`.

LID→PN canonicalisation (builder check, my call — keeps today's behaviour, which is an
anti-regression item): rows are canonicalised at insert time when the mapping is known, and the
existing post-hoc rewrite on `Connected` is kept. Because `chat_jid` is part of primary keys,
the rewrite is a **merge**: for each LID chat with a known PN, move messages into the PN chat
(`ON UPDATE CASCADE` carries child rows), skip duplicates by `id`, merge `chats` rows (sum
unread, max activity, keep pin/mute/archive if either has it), all inside one write
transaction on the single writer.
Business-card payloads (`business_messages`, from PR #133) are out of scope unless that PR
lands first. Any further schema change during implementation → ask the user.

## Parity means working behaviour (user decision 1A)

Parity is with what the web app's UI **promises**, not its stubs. These are stubs or missing
today and must work for real (new backend APIs + fake + tests):
- Log out (unlink device, wipe local data, back to QR).
- Message menu: delete for me / delete for everyone (revoke, within WhatsApp's time limit),
  message info (delivery/read per recipient for own messages in groups, status for direct).
- Chat info: exit group, block / unblock contact, report contact/group.
- Incoming typing/recording indicator (presence subscription for the open chat, group
  "X is typing").
- Settings that are only saved today become effective: read-receipts privacy (whatsmeow
  privacy settings), block unknown senders, start at login (XDG autostart `.desktop`), language
  (UI strings via a simple catalog; English first, structure for more), font size (CSS scale),
  spell check (if a GTK4-compatible spell library is available; otherwise hidden — builder
  reports), notification/message sounds.

## Feature inventory (parity target) and milestones

| # | Milestone | Contents (web component → native) |
|---|---|---|
| M1 | Foundation | merge `native/` into root; remove Wails/frontend/server/markdown; `internal/backend` from `api` (typed events, no HTML/base64); new `store` + `textfmt`; fake updated; app boots to QR on the real backend |
| M2 | Core messaging | real login (QR, logout), chat list (live, unread persisted, pin/archive/mute, archived view), chat view (history paging, on-demand history sync, entities rendered, receipts/ticks, typing indicator, edits, deletes), composer (markup, Enter/Shift+Enter, mentions autocomplete `@`), notifications + window-focus, tray, single instance |
| M3 | Message features | `MessageMenu` (reply, copy, react, pin/unpin, delete, info), `QuotedMessage` + reply composer bar + jump-to-message, `Reactions` (chips, reactor list, quick bar), **emoji tray** (custom picker matching the web one: categories, search, skin tones, recents; used by composer and reactions), `LinkPreview`, pinned-messages banner |
| M4 | Media | `MediaContent` (image, sticker, video, GIF, audio/voice with player, document), download/save, `Lightbox`, send attachments + paste image + drag-and-drop, thumbnails |
| M5 | Info & groups | `ChatInfo` panel (contact/group info, members list with admins, mute, media/links/docs gallery, leave/exit hooks the web has), `Communities` view, channels list, `Status` viewer |
| M6 | Rest | `PollCard`, `PollDialog`, `PollVotesSidebar`, `ContactShareDialog`, `CallOverlay` (voip: place/answer/reject/hangup, device pickers), Settings (General, Chats, Notifications, Privacy, Account/Security, Advanced = custom CSS, Keyboard shortcuts, Help, Log out), theme colour selector |
| M7 | Ship | CI (`build.yaml` → `go build` + tests on ubuntu-24.04 with `libgtk-4-dev` 4.14 (superseded 2026-12-13: GTK 4.22 needed), gstreamer dev, GTK3/appindicator for the tray), `format.yaml` (gofmt only), `release.yaml`, Nix (`package.nix`/`shell.nix`: gtk4, gst plugins; new `vendorHash`; flake input bumped if needed for Go 1.26), AppImage packaging built on 24.04 (GTK from the host system, not bundled), README/CONTRIBUTING updated |

Each milestone ends with screenshots (light/dark) shown to the user and a review gate.

## Decided

- Approach 1; GTK4 via gotk4 **v0.3.1** (GTK ≥ 4.14; superseded 2026-12-13: v0.4.1, GTK ≥ 4.22); WhatsApp-web look via GTK CSS (from mock phase).
- Parity = working behaviour, including the web app's stubs (list above).
- Old data deleted; new schema above; text + entities.
- Wails, frontend, custom JS, ease editor removed.

## Calls I made (check these)

- Single binary with `--fake <scenario>` for dev, instead of a separate mock binary.
- One app database `data.db` (instead of `messages.db` + `app.db`), `session.db` for whatsmeow.
- Entity offsets in UTF-8 bytes.
- `chats` table consolidates pin/archive/mute/group-metadata tables and persists unread count.
- Message primary key `(chat_jid, id)` (today `message_id` alone).
- Emoji tray is a custom GTK picker matching the web one (not `GtkEmojiChooser`); emoji data
  from a permissively licensed dataset embedded in the binary (builder picks, e.g. Unicode CLDR
  / emoji-data).
- Theme colour selector kept; ease editor dropped.

## Left to the builder

Exact Go names, widget decomposition, the event type list details, which aux-table columns
change type, emoji dataset choice (license-compatible with AGPL-3.0), how history-sync progress
is shown, test layout — within the constraints above.
