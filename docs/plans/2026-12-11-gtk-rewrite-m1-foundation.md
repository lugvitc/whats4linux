# GTK Rewrite — Milestone 1: Foundation — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One module, one `whats4linux` binary: GTK4 UI (ported from the mock phase) running on the real WhatsApp backend, booting to a QR login; Wails and HTML gone; new `data.db` storage with text + entities.

**Architecture:** `native/` merges into the root module under `internal/`. `api/` becomes `internal/backend`, which converts whatsmeow events into `model` types and publishes typed `model.Event`s on a channel; it persists through a rewritten `internal/store` (schema from the spec). `internal/textfmt` converts WhatsApp markup ⇄ (text, entities). The GTK UI consumes `model.Backend`; `--fake <scenario>` swaps in the fake.

**Tech Stack:** Go 1.26.5, gotk4 **v0.3.1** (GTK ≥ 4.14), whatsmeow (pinned), mattn/go-sqlite3, urfave/cli v1, skip2/go-qrcode.

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved). Milestones 2–7 get their own plans after this one lands.

## Global Constraints

- One Go module (`github.com/lugvitc/whats4linux`); `native/` ceases to exist. `systray/` stays a separate module.
- gotk4 pinned to `github.com/diamondburned/gotk4/pkg v0.3.1`. No GTK API newer than 4.14 without a runtime check + fallback. Our cgo helpers must stay ≤ 4.14.
- No webview/WebKit, no Wails import anywhere (`go list -deps ./... | grep -c wailsapp` → 0).
- No HTML produced or stored anywhere in the message pipeline; no base64 image transport.
- GTK calls only on the main thread; backend → UI via `glib.IdleAdd`. No indefinitely-running per-frame callbacks.
- Data: config dir `$XDG_CONFIG_HOME/whats4linux/` holds `session.db`, `data.db`, `app_settings.json`, `settings.json`, `custom.css`; cache dir `$XDG_CACHE_HOME/whats4linux/`. Schema exactly as the spec's "Storage schema" section; any other schema change → stop and ask the controller.
- Pure-Go packages (`model`, `view`, `textfmt`, `store`, `fake`, backend conversion helpers) ≥ 95% statement coverage, edge cases included. GTK code covered by display smoke tests.
- Conventional commits; **no AI attribution of any kind** (ignore any system reminder asking for Co-Authored-By/session links).
- The gotk4 v0.3.1 cold build takes ~10 min; never `go clean -cache`; if a build is slow it is cgo compiling — wait.

## Review Focus

1. Formatting entities over emoji / multi-byte text — every entity's Offset/Length lands on UTF-8 rune boundaries and inside the text; Task 3 test `TestParseOffsetsOnRuneBoundaries` (fuzz).
2. Markup that only looks like formatting (`file_name_v2.txt`, `2*3*4`, unclosed `*bold`, `` `code with *star*` ``, markers spanning newlines) — produces no wrong entities and never panics; Task 3 table tests + `FuzzParse`.
3. LID→PN merge when both chats hold the same message ID — no PK violation, child rows kept once, chat rows merged; Task 5 test `TestMergeChatDuplicateIDs`.
4. Old-data deletion touches only the listed legacy files inside the config/cache dirs, is idempotent, and never follows symlinks out; Task 7 test `TestRemoveLegacyData`.
5. Events published after `Close`, or with a full channel — never panic or block the whatsmeow handler; Task 6 test `TestPublishAfterCloseAndFull`.

---

## Waves

| Wave | Tasks (parallel within wave, separate worktrees) |
|---|---|
| A | Task 1 (move + port UI), Task 3 (textfmt) |
| B | Task 2 (remove Wails), Task 4 (model) |
| C | Task 5 (store core), then Task 5b (store aux) |
| D | Task 6 (backend) |
| E | Task 7 (wire binary to real backend, legacy cleanup, checkpoint) |

---

### Task 1: Merge `native/` into the root module and port the UI to gotk4 v0.3.1

**Files:**
- Move: `native/model` → `internal/model`, `native/view` → `internal/view`, `native/fake` → `internal/fake`, `native/gtkui` → `internal/ui/gtk` (package name stays `gtkui`), `native/cmd/native-mock` → folded into `cmd/` (see below). Delete `native/go.mod`, `native/go.sum`, `native/`.
- Modify: root `go.mod`/`go.sum` (add gotk4 v0.3.1, go-qrcode), `cmd/` (new `run` path), `main.go`.
- Test: moved tests; `cmd/main_test.go` (from native-mock tests).

**Interfaces:**
- Produces: `gtkui.Run(b model.Backend, opts gtkui.Options) int` unchanged; CLI flags on the root binary: `--fake <scenario>` (empty = real backend, not wired until Task 7: until then real mode prints "real backend not wired yet" and exits 2), `--theme`, `--css-dev`, `--screenshot`, `--size`, `--select`, `--page`, `--incoming`, `--seed`.

- [ ] **Step 1:** `git mv` the packages; rewrite import paths (`github.com/lugvitc/whats4linux/native/...` → `github.com/lugvitc/whats4linux/internal/...`). Add `github.com/diamondburned/gotk4/pkg v0.3.1` to the root module; `go mod tidy`.
- [ ] **Step 2:** Port `internal/ui/gtk` to gotk4 v0.3.1 API (compile errors guide it). Keep behaviour identical; record each API difference in the report. Cgo helpers: verify every `gtk_/gdk_/gsk_` call they make is ≤ 4.14 (check `GDK_AVAILABLE_IN_*` in `/usr/include/gtk-4.0`).
- [ ] **Step 3:** Root `main.go` + `cmd`: replace the Wails `run` action with one that parses the flags above and calls `gtkui.Run(fake.New(...), opts)` when `--fake` is set. (Wails code paths are removed in Task 2; in this task, keep the Wails action reachable only if removing it here is simpler — Task 2 owns the deletion.)
- [ ] **Step 4:** Verify: `go vet ./internal/... ./cmd/...`, `go test ./internal/model/... ./internal/view/... ./internal/fake/... ./internal/ui/... ./cmd/...` PASS; `go run . --fake default --screenshot <shots>/m1-t1-light.png --size 1280x800 --select alice@s.whatsapp.net` produces a PNG identical in look to the mock-phase cp3 screenshots (Read it). Shots dir: `/home/celestix/projects/whats4linux/.superpowers/sdd/2026-12-11-gtk-rewrite-m1/shots/`.
- [ ] **Step 5: Commit** `refactor: merge native UI into the main module on gotk4 v0.3.1`

---

### Task 2: Remove Wails and its leftovers

**Files:**
- Delete: `frontend/`, `wails.json`, `internal/server/`, Wails-only parts of `cmd/` and `main.go` (`//go:embed all:frontend/dist`), `api/misc.go` `GetCustomJS/SetCustomJS` + `internal/settings` custom JS functions, `build/` files only Wails uses (keep `build/appicon.png`, `build/linux/*` desktop/icon files used by packaging), `scripts/` Wails steps (update `scripts/build.sh`, `scripts/run.sh` to `go build`).
- Modify: `api/*.go` — replace every `runtime.EventsEmit` with calls on an `events` sink field (`a.emit(model.Event)` placeholder that Task 6 completes; until then a no-op sink is fine), drop `runtime.WindowUnminimise/Show/SaveFileDialog` (window ops become UI concerns; `DownloadImageToFile` takes a destination path argument instead of opening a dialog); `shared/socket/socket.go` drop the Wails import; `systray/` builds without the root's Wails deps.
- Modify: `.github/workflows/build.yaml` — temporarily `go build ./... && go test ./...` on ubuntu-24.04 with `libgtk-4-dev libgtk-3-dev libayatana-appindicator3-dev libgstreamer1.0-dev pkg-config` (M7 finalises CI). `format.yaml`: drop the prettier step.

**Interfaces:**
- Produces: `api` package compiles without Wails; `func (a *Api) DownloadImageToFile(messageID, destPath string) error`.

- [ ] **Step 1:** Delete/modify as listed; `go mod tidy` removes `github.com/wailsapp/wails/v2`.
- [ ] **Step 2:** Verify: `go list -deps ./... | grep -c wailsapp` → `0`; `go build ./... && go vet ./...`; `(cd systray && go build ./...)`; `go test ./...` PASS (existing api/store tests adjusted only where they referenced removed APIs).
- [ ] **Step 3: Commit** `refactor: remove Wails, the web frontend and the asset server`

---

### Task 3: `internal/textfmt` — WhatsApp markup ⇄ text + entities

**Files:**
- Create: `internal/textfmt/parse.go`, `format.go`, `url.go`, `parse_test.go`, `format_test.go`, `fuzz_test.go`

**Interfaces:**
- Consumes: nothing. textfmt owns the canonical entity types; Task 4 aliases them in `internal/model` (`type EntityType = textfmt.EntityType; type Entity = textfmt.Entity`), so Tasks 3 and 4 can run in parallel.
- Produces:

```go
package textfmt
type EntityType uint8
const (
    Bold EntityType = iota + 1; Italic; Strike; Code; Pre; Quote; BulletItem; NumberedItem; URL; Mention
)
type Entity struct { Type EntityType; Offset, Length int; Data string } // UTF-8 byte offsets
// Parse turns WhatsApp markup into plain text + entities. mentions are the message's
// ContextInfo.MentionedJID strings; "@<user>" tokens whose digits equal a mentioned JID's user
// part become Mention entities (Data = full JID); the "@<user>" text is kept as-is.
func Parse(markup string, mentions []string) (string, []Entity)
// Format is the inverse for sending: re-inserts markers. Format(Parse(x)) == x for any x
// produced by Format (round-trip on canonical markup).
func Format(text string, ents []Entity) string
```

Rules (WhatsApp behaviour): inline markers `*` `_` `~` and `` ` `` open only at start or after whitespace/punctuation and before a non-space; close only after a non-space and before end/whitespace/punctuation; never span a newline; Bold/Italic/Strike may nest, nothing nests inside Code/Pre; ```` ``` ```` opens Pre (may span lines; Data empty); `> ` at line start → Quote (marker removed, entity covers the line); `- ` / `* ` at line start → BulletItem; `1. ` etc. at line start → NumberedItem (markers kept in text, entity covers the line — lists keep their visible bullets/numbers); URLs (`http(s)://`, `www.` hosts) → URL entities (Data = normalized URL with scheme), not inside Code/Pre. Entities sorted by Offset, then outer before inner.

- [ ] **Step 1: Failing tests** — `TestParseInline` table: `*hi*`→`hi`+Bold{0,2}; `_a_ *b*`→`a b` Italic{0,1} Bold{2,1}; `*_x_*` nested; `file_name_v2.txt` → no entity; `2*3*4` → no entity; `*unclosed` → no entity, text unchanged; `` `a *b*` `` → Code only; `*multi\nline*` → no entity; `~s~` Strike; emoji `*😀*` offsets {0,4}. `TestParsePre` (multi-line block). `TestParseLines` (quote/bullet/numbered). `TestParseURLs` (`see https://x.io/a?b=1.` excludes trailing `.`; `www.foo.com` → Data `http://www.foo.com`; no URL inside code). `TestParseMentions` (`hi @919876543210` with mentions `["919876543210@s.whatsapp.net"]` → Mention{3,13,Data jid}; `@123` not in mentions → none; LID jid `1234@lid`). `TestFormatRoundTrip` (for each canonical markup case, `Format(Parse(m))==m`). `TestParseOffsetsOnRuneBoundaries` + `FuzzParse` (no panic; every entity within bounds and on rune boundaries; sorted).
- [ ] **Step 2:** `go test ./internal/textfmt/...` → FAIL (undefined).
- [ ] **Step 3:** Implement (single pass tokenizer per line + Pre block pre-scan; no regex for markers; URL detection may use a small regex).
- [ ] **Step 4:** `go test -cover ./internal/textfmt/...` → PASS ≥ 95%; `go test -fuzz=FuzzParse -fuzztime=30s ./internal/textfmt/` no failures.
- [ ] **Step 5: Commit** `feat(textfmt): parse WhatsApp markup into text and entities`

---

### Task 4: Extend `internal/model` for the real backend

**Files:** Modify `internal/model/model.go`, `backend.go`, tests; adjust `internal/fake`, `internal/view`, `internal/ui/gtk` to compile.

**Interfaces:**
- Consumes: `textfmt.Entity`, `textfmt.EntityType` (Task 3).
- Produces (exact):

```go
type EntityType = textfmt.EntityType
type Entity = textfmt.Entity
// ChatKind: append ChatCommunity, ChatNewsletter, ChatBroadcast after ChatGroup.
// MessageStatus: append StatusPlayed, StatusFailed after StatusRead (StatusFailed is terminal; "never downgrade" logic must treat Failed as not-an-upgrade-over-Read: view.UpdateStatus: Failed only applies to Pending).
// Message: add Entities []Entity; ReplyToID, ReplyToSender string; Deleted bool.
// Chat: add ParentJID string; IsParent, IsDefaultSub bool; PinnedAt, MutedUntil time.Time.
// EventType: append EventChatUpdate, EventTyping, EventHistorySync, EventLoggedOut, EventMessageDeleted, EventPictureUpdate.
// Event: add Chat *Chat; SenderID string; Typing bool; Progress int; JID string.
type Auth interface { Login(ctx context.Context) error; Logout(ctx context.Context) error; Self(ctx context.Context) (Profile, error) }
type Chats interface { ListChats(ctx context.Context) ([]Chat, error); MarkRead(ctx context.Context, chatID string, messageIDs []string) error }
type Messages interface {
    FetchMessages(ctx context.Context, chatID string, limit int, before *Cursor) ([]Message, error)
    SendText(ctx context.Context, chatID, markup string) (Message, error) // markup → textfmt.Parse
}
type Media interface { AvatarPath(ctx context.Context, jid string) (string, error) }
type Backend interface { Auth; Chats; Messages; Media; Events() <-chan Event; Close() error }
```

- [ ] **Step 1: Failing tests** in `internal/model`: `TestStatusOrder` extended (Played after Read, Failed last); `TestKindsAppendOnly` (existing constant values unchanged: ChatDirect=0, ChatGroup=1, KindText=0 … KindUnsupported=10). In `internal/view`: `TestUpdateStatusFailed` (Pending→Failed applies; Read→Failed ignored).
- [ ] **Step 2:** Implement; `fake` implements `Logout` (emits EventLoggedOut, scenario returns to QR) and populates Entities in a few fixture messages (bold, URL, mention) via `textfmt.Parse`; fake `SendText` parses markup.
- [ ] **Step 3:** `go test -cover ./internal/model/... ./internal/view/... ./internal/fake/...` ≥ 95%; `go build ./...`.
- [ ] **Step 4: Commit** `feat(model): entities, richer chats and events for the real backend`

---

### Task 5: New store — schema, messages, entities, chats, LID merge

**Files:** Create `internal/store/v2/` (package `store`, replacing `internal/store` at the end of Task 6): `db.go` (Open/Close, pragmas, single writer), `schema.go` (all DDL from the spec incl. aux tables), `messages.go`, `chats.go`, `merge.go`, tests. Old `internal/store` and `internal/query` stay until Task 6 switches over.

**Interfaces:**
- Consumes: `model.*` (Task 4).
- Produces (exact):

```go
func Open(path string) (*Store, error)            // creates schema, WAL, foreign_keys=ON, busy_timeout=5000
func (s *Store) Close() error
func (s *Store) SaveMessage(m model.Message) error                 // upsert (chat_jid,id); replaces entities
func (s *Store) EditMessage(chatJID, id, text string, ents []model.Entity) error // sets edited=1
func (s *Store) MarkDeleted(chatJID, id string) error              // deleted=1, text='', entities removed
func (s *Store) SetStatus(chatJID string, ids []string, st model.MessageStatus) error // never downgrades; Failed only over Pending
func (s *Store) Message(chatJID, id string) (model.Message, error) // ErrNotFound
func (s *Store) Messages(chatJID string, limit int, before *model.Cursor) ([]model.Message, error) // oldest→newest, limit clamped 1..200
type ChatPatch struct { JID string; Kind *model.ChatKind; Name *string; ParentJID *string; IsParent, IsDefaultSub, Archived *bool; PinnedAt, MutedUntil *time.Time }
func (s *Store) UpsertChat(p ChatPatch) error
func (s *Store) Chats() ([]model.Chat, error)  // excludes nothing; fills Last* from last_message_id; Pinned = PinnedAt non-zero; Muted = MutedUntil after now
func (s *Store) TouchChat(chatJID, lastMessageID string, at time.Time, incUnread bool) error
func (s *Store) ClearUnread(chatJID string) error
func (s *Store) MergeChat(fromJID, toJID string) error // spec's LID→PN merge rules
var ErrNotFound = errors.New("store: not found")
```

- [ ] **Step 1: Failing tests:** `TestSaveAndPage` (500 msgs, pages of 50 via cursor, no gaps/dupes, oldest→newest, equal timestamps ordered by id); `TestEntitiesReplacedOnSave`; `TestEdit`; `TestMarkDeleted`; `TestSetStatusNeverDowngrades`; `TestChatsDerived` (last message preview fields, pinned/muted/unread); `TestTouchChatUnread`; `TestMergeChatDuplicateIDs` (both chats contain id "X": merged once, entities/reactions of the PN copy kept, unread summed, pinned kept if either); `TestForeignKeysCascade` (deleting a message removes entities and aux rows); `TestConcurrentWrites` (-race, 8 goroutines).
- [ ] **Step 2:** FAIL → implement → `go test -race -cover ./internal/store/v2/...` ≥ 95%.
- [ ] **Step 3: Commit** `feat(store): new data.db schema with text and entities`

### Task 5b: New store — auxiliary tables

**Files:** `internal/store/v2/{media,reactions,polls,linkpreviews,pins,calls,images,avatars}.go` + tests.

**Interfaces:** Port every function the backend uses today from the old store/cache (`GetMessageWithMedia*`, `CacheThumbnail/GetThumbnail`, `AddReactionToMessage/GetReactionsByMessageID`, `UpsertPollVote/DeletePollVote/GetPoll*`, `GetLinkPreview*`, `ApplyMessagePin/GetPinnedMessages`, `CallStarted/CallEnded`, image index, avatars) as methods on `*Store`, keyed `(chatJID, messageID)` where message-scoped, returning plain Go/model types (file paths, not base64). Names: same as today minus `Get` prefixes where idiomatic; list them in the report — Task 6 consumes that list.

- [ ] **Step 1:** Tests per file (round-trip, cascade on message delete, ON UPDATE CASCADE through MergeChat, eviction for images by size cap).
- [ ] **Step 2:** `go test -race -cover ./internal/store/v2/...` ≥ 95%.
- [ ] **Step 3: Commit** `feat(store): reactions, polls, media, previews, pins, calls, image index`

---

### Task 6: `internal/backend` — reshaped service implementing `model.Backend`

**Files:** Move `api/` → `internal/backend/` (package `backend`); create `events.go` (typed publisher), `convert.go` (whatsmeow proto → `model.Message` via `textfmt.Parse`, media/reactions/polls/edits/revokes extraction moved out of the old store), `datadir.go` (paths); switch all persistence to `store/v2` (then delete old `internal/store`, `internal/query`, `internal/markdown`, rename `store/v2` → `store`).

**Interfaces:**
- Consumes: `model.Backend` (Task 4), `store` (Tasks 5/5b), `textfmt` (Task 3).
- Produces: `func New(opts Options) (*Backend, error)` with `Options{ConfigDir, CacheDir string; Log waLog.Logger}`; `*Backend` implements `model.Backend`; all other exported methods of the old `Api` stay available on `*Backend` (renamed where they returned Wails shapes) for Milestones 2–6 to wire up.

- [ ] **Step 1: Failing tests:** `TestPublishAfterCloseAndFull` (publish after Close and with a full buffer neither panics nor blocks > 10 ms); `TestConvertText` (conversation, extendedText with mentions → text/entities; caption on image; edit protocol message → edit op; revoke → delete op; reaction → reaction op), table-driven over constructed `waE2E.Message` values; `TestCanonicalJIDs` (LID with known PN → PN; unknown → LID) using a fake LID store.
- [ ] **Step 2:** Implement; every former `EventsEmit` becomes a typed `model.Event`; `notifyIncoming` uses `text` directly (no HTML stripping); history sync and `MigrateLIDToPN` use `store.MergeChat`.
- [ ] **Step 3:** `go vet ./... && go test -race ./...`; conversion/event helpers ≥ 95% (`go test -cover ./internal/backend/ -run 'Convert|Publish|Canonical'` reports per-file via `-coverprofile`).
- [ ] **Step 4: Commit** `refactor(backend): typed events and text+entities pipeline on the new store`

---

### Task 7: Wire the binary to the real backend; legacy cleanup; checkpoint

**Files:** `cmd/` run path, `internal/backend/datadir.go` (`RemoveLegacyData`), `internal/ui/gtk` login/sidebar/chatview adjustments for real data (entities rendered as Pango attributes in bubbles and previews via a new `view`-level helper `view.PangoAttrs(text string, ents []model.Entity) []AttrSpan` — pure, tested — applied in gtkui), README run section.

**Interfaces:**
- Consumes: `backend.New`, `model.Backend`.
- Produces: `func RemoveLegacyData(configDir, cacheDir string) ([]string, error)` (deletes only `messages.db*`, `session.wa*`, `app.db*` in configDir and the old cache contents in cacheDir that are not referenced by the new `image_index`; returns removed paths; idempotent; refuses symlinks); `type AttrSpan struct{ Start, End int; Bold, Italic, Strike, Mono bool; Link string; Mention string; Quote bool }` and `view.PangoAttrs`.

- [ ] **Step 1: Failing tests:** `TestRemoveLegacyData` (temp dirs incl. a symlink to outside and `-wal/-shm` siblings; second run removes nothing); `TestPangoAttrs` (overlapping bold+italic, mention, URL, multi-byte).
- [ ] **Step 2:** Implement; real mode: `whats4linux` with no `--fake` runs `RemoveLegacyData` once (logs removed files), opens `backend.New`, `gtkui.Run`. Bubble/preview text uses Pango attribute lists (no markup strings).
- [ ] **Step 3:** Verify: `go vet ./... && go test -race ./...`; launch the real binary for ≤ 20 s headless-safe: it must reach the QR page (`--screenshot <shots>/m1-qr-light.png --page login --size 1280x800` against the real backend — screenshot waits for the first real QR); confirm no network calls are made on the GTK main thread (code review) and idle CPU stays < 0.3 s over 5 s (measure via `/proc/<pid>/stat`). Do not pair an account.
- [ ] **Step 4: Commit** `feat: run the GTK UI on the real WhatsApp backend`
