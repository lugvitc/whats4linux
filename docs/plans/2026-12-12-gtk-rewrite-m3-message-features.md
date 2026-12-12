# GTK Rewrite — Milestone 3: Message features — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Everything the web app's message UI promises works on the real backend: the message menu (reply, copy, react, pin/unpin, delete for me, delete for everyone within WhatsApp's limit, message info with per-recipient delivered/read), quoted replies (bubble quote, reply bar, jump-to-message, snippet for originals we never stored), reactions (pill, reactor list, quick bar), a custom emoji tray (categories, search, skin tones, recents) used by the composer and reactions, link previews, the pinned-messages banner plus a "pinned a message" system row, group ticks that turn blue only when every member has read, `@lid` mentions, the "marked as unread" dot, and reactions/poll votes/receipts imported from history sync.

**Architecture:** M3 only **adds** files on top of the contracts (C1–C3). Backend capability `model.MessageActions` is implemented in `internal/backend/actions_*.go`; aux data (`Quote`, `Reactions`, `LinkPreview`) is attached by enrichers (`enrich_*.go`); receipt, history, save and app-state paths are reached through hook registries that Task 0 adds to the shared backend files once. UI features plug into the C3 registries (bubble parts, message actions, composer accessories, chat banner, side panel, event handlers, shortcuts, screenshot actions). Pure logic lives in `internal/view` (M3 files) and the new `internal/emoji` package. Tasks own disjoint files and run in parallel worktrees.

**Tech Stack:** as M1/M2/C (Go 1.26.5, gotk4 v0.3.1 / GTK ≥ 4.14, whatsmeow as pinned, sqlite). Emoji data: Unicode `emoji-test.txt` 15.1 + CLDR 44 English annotations (Unicode License v3, permissive, AGPL-3.0 compatible), converted once by a checked-in generator and embedded.

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved; schema incl. `message_receipts`, `messages.reply_to_kind/reply_to_text`). Contracts: `docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md` (C1–C3 must be merged before Wave B). Brief: `.superpowers/sdd/m3-6-parallel-brief.md`. Deferred to M3: `.superpowers/archive/m1/progress.md` (per-recipient receipts, pin system message, reply preview, keyboard-accessible links already done in M2), `.superpowers/sdd/2026-12-12-gtk-rewrite-m2-core-messaging/progress.md` (`@lid` mentions, MarkedAsUnread dot). React reference: `git show 6709253:frontend/src/components/chat/{MessageMenu,MessageItem,Reactions,QuotedMessage,LinkPreview,ChatInput,EmojiPickerLazy}.tsx`, `components/chat/emojiPicker.css`, `screens/ChatDetail.tsx`.

## Global Constraints

- All M1, M2 and C Global Constraints apply: one module; gotk4 v0.3.1, GTK ≥ 4.14 (our cgo/CSS ≤ 4.14); no Wails/WebKit/HTML/base64; GTK calls on the main thread only; backend I/O never on the main thread; UI and fake never import `internal/backend` or whatsmeow; conventional commits with **no AI attribution**; the controller commits per task.
- Code against the C contracts **exactly** (type, method, registry and Host names). A needed contract change is NEEDS_CONTEXT to the controller — except Task 0, which is the controller-approved M3 addendum to C (see "Decisions" D2).
- **File ownership:** a task edits only the files it lists. Shared files (`internal/model/*`, `app.go`, `bubble.go`, `chatview.go`, `chatctl.go`, `composer.go`, `sidebar.go`, backend `handler.go`/`history.go`/`messages.go`/`convert.go`/`backend.go`/`chats.go`, `fake.go`, `store/schema.go`) are touched by Task 0 only.
- **No schema change** beyond the spec (C1 lands `message_receipts` and `reply_to_kind/reply_to_text`, `user_version` 2). D1 (`chats.marked_unread`) needs user approval first.
- whatsmeow event hooks run on whatsmeow's goroutine: local disk I/O only; network work goes to a background goroutine (bounded, deduplicated).
- Every user-visible string goes through `i18n.T`/`i18n.Tf`/`i18n.N`.
- Coverage: `internal/emoji`, `internal/view`, `internal/store`, `internal/backend`, `internal/fake` stay ≥ 95 % statements; pure helpers in `internal/ui/gtk` (listed per task) ≥ 95 %; GTK widgets covered by display smoke tests (`//go:build !race`, pattern of `sidebar_gtk_test.go`) and screenshots. Edge cases always: nil/empty, oversized input (emoji ≥ 64 bytes, 1 MiB search query, 10 000 message IDs), unknown chat/message, cancelled ctx, closed backend, concurrent calls under `-race`.
- React parity: where the spec and React differ, React wins; where React only stubs (delete, info), it must work like WhatsApp Web (user decision 1A).
- Screenshots: fake scenario `m3` (C2 fixtures + Task 6 additions), `./whats4linux --fake m3 --theme <t> --size 1280x800 --select <chatID> [--show <action>] --screenshot <file>`; light and dark where named; files land in `.superpowers/sdd/<m3 dir>/shots/`.
- The real binary may be run only to reach the QR page.

## Decisions for the controller (flagged, not decided)

1. **D1 — MarkedAsUnread storage.** A chat marked unread (phone or another device) shows a dot, not a count. Persisting the flag needs `ALTER TABLE chats ADD COLUMN marked_unread INTEGER NOT NULL DEFAULT 0` (migration step to `user_version` 3, after C1's 2) — **user approval required**. If rejected, Task 0 skips Step 6 and the M2 behaviour (seed a count of 1) stays; the dot is then not delivered in M3.
2. **D2 — Contract gaps; Task 0 is the fix.** C1–C3 give M3 no way to reach: the save path (to store `reply_to_kind/reply_to_text` from `ContextInfo.QuotedMessage`), the receipt path (per-recipient rows, all-read aggregate), history sync (reactions, poll votes, user receipts in `WebMessageInfo`), unhandled whatsmeow events (`DeleteForMe`, `MarkChatAsRead`), the send path (`@lid` mention JIDs), the applied-op path (pin → system row), and per-session/per-Host state (Go cannot add `Backend`/`Host` fields from another file). The model lacks a system-row kind (`KindPinNotice`) with a timeline row type, `Chat.MarkedUnread` and `LinkPreview.HasPoster` (React reserves the poster area before the poster loads). Task 0 adds exactly these seams; the controller may instead fold Task 0 into C1/C3 if they are still open.
3. **D3 — `MessageInfo` for direct chats.** C1's godoc says `Recipients` is nil for direct chats, which loses the read/delivered times WhatsApp shows. Proposal: one entry for the peer. Task 0 updates the godoc; Task 4 and Task 6 implement it.
4. **D4 — Ownership addendum.** M3 additionally owns `internal/store/replyctx.go`, `internal/store/m3batch.go`, `internal/view/msgactions.go`; Task 0 (shared) edits `internal/view/mentions.go` and `internal/ui/gtk/chatrow.go` (no other milestone touches them).
5. **D5 — Revoke window.** WhatsApp allows "delete for everyone" for 2 days 12 hours (60 h), for own messages and for group admins deleting others' messages. One constant `view.RevokeWindow = 60 * time.Hour`; the backend mirrors it (test asserts equality); the fake moves from C2's 48 h to 60 h.
6. **D6 — Receipt times.** `message_receipts` keeps one `(status, ts)` per recipient (approved schema), so a recipient's delivered time is unknown once they have read. Message info shows the read time for readers and the delivered time for the rest. No further DDL proposed.

7. **D7 — Admin revokes (controller ruling).** Outgoing: M3's `Revoke` and the delete dialog let a group admin delete other members' messages. The UI learns admin status by type-asserting `model.GroupService` (M5) and reading `GroupDetails(ctx, chatID).SelfIsAdmin` off the main thread; when the backend does not implement it (or the call fails), only own messages offer "Delete for everyone". The backend authorises with its own roster (`groupRoster.SelfAdmin`, fresh `GetGroupInfo`, ≤ 10 min old) so it never depends on M5 code at compile time; the server enforces it too. Incoming admin revokes (the `sameAuthor` check in `handler.go`) are **C4's** revoke-authorizer hook, not M3.

## Review Focus

1. Group ticks: 6-member group, receipts duplicated, out of order (read before delivered), from a member who left, before the roster is known, and after a restart — double grey only when all delivered, blue only when all read, never backwards; Task 4 tests `TestGroupAggregateAllRead`, `TestAggregateWithoutRoster`.
2. Delete rules: own message at 59 h 59 m vs 60 h 1 m, someone else's message as non-admin/admin, already deleted, a pin notice, deleting the chat's last message for me (preview falls back), the same delete synced from our phone; Task 3 tests `TestRevokeRules`, `TestDeleteForMeLastMessage`, `TestDeleteForMeFromOtherDevice`.
3. Replies to messages we never stored (history gap) and jumping to a target 25 pages back — snippet from `reply_to_text`, "message not available" toast after 20 pages, no spinner left behind; Task 5 `TestQuoteMissingUsesReplyContext`, Task 8 `TestJumpNotFound`.
4. Own reaction races: optimistic set → backend echo → removal by tapping the same emoji → the same reaction from our phone → failure rollback; one pill entry per sender, no flicker; Task 2 `TestApplyReactionIdempotent`, Task 10 `TestReactRollback`.
5. Emoji tray cost: first open < 50 ms on the main thread with ~1 900 emojis (virtualised rows), search per keystroke < 5 ms, 0 % idle CPU after closing, recents/tone persisted 0600 and corrupt files ignored; Task 1 `BenchmarkSearch`, Task 10 `TestEmojiTrayOpenCost`.
6. `@lid` mentions: a LID-only member is suggested, inserted as `@<lid digits>` and sent with `MentionedJID = <digits>@lid`; a phone number that happens to equal a LID user is not rewritten outside that group; Task 5 `TestResolveMentions`, Task 0 `TestMentionCandidatesLID`.

---

## Waves

| Wave | Tasks (parallel within a wave; one worktree each) |
|---|---|
| A | Task 0 (shared seams + roster) ‖ Task 1 (`internal/emoji`) ‖ Task 2 (view helpers) |
| B | Task 3 (backend actions: reply/react/pin/delete) ‖ Task 4 (backend receipts + message info) ‖ Task 5 (backend quotes, mentions, history aux, enrichers) ‖ Task 6 (fake) ‖ Task 7 (UI menu, delete, copy, message info) ‖ Task 8 (UI quote + reply bar) ‖ Task 9 (UI reactions pill + reactors) ‖ Task 10 (UI emoji tray + reaction picker) ‖ Task 11 (UI pins + link previews) |
| C | Task 12 (integration, gallery, verification guide) |

Wave B tasks need Task 0 merged (hooks, model fields, `Host.Ext`, notice rows) and, for UI tasks, Task 1/Task 2. UI tasks test against small in-test backends and the C2 `m3` fake; screenshots that need Task 6 fixtures (pin notice, marked-unread chat, LID member, direct receipts) are taken in Task 12.

Message-action order (one table so parallel tasks agree): reply 10 (Task 8, `DoubleClick`), copy 20 (Task 7), react 30 (Task 10), pin/unpin 40 (Task 11, two actions with complementary `Visible`), info 50 (Task 7), delete 60 (Task 7, `Danger`).

---

### Task 0: Shared seams for M3 (controller-approved addendum to C)

**Depends on:** C1–C3 merged; D1/D2 answered. **Runs in parallel with:** Task 1, Task 2 (disjoint: they touch only `internal/emoji` and M3 view files).

**Files:**
- Model: modify `internal/model/model.go` (append `KindPinNotice` after the last `MessageKind`; append `Chat.MarkedUnread bool`), `internal/model/aux.go` (append `LinkPreview.HasPoster bool`), `internal/model/capabilities_messages.go` (godoc of `MessageInfo.Recipients`, D3); tests in `model_test.go`.
- Backend: create `internal/backend/hooks.go`, `hooks_test.go`, `actions_roster.go`, `actions_roster_test.go`; modify `convert.go` (`converted.raw`), `handler.go` (hook call sites, `events.MarkChatAsRead`), `history.go` (history hook call, marked-unread seeding), `messages.go` (`Send` mention resolver), `backend.go` (session extension state), `chats.go` (`MarkRead` clears the mark).
- Store (only with D1): modify `internal/store/schema.go` (migration step 3), `internal/store/chats.go` (`marked_unread` read/patch); tests.
- View: modify `internal/view/rows.go` (`RowNotice`), `internal/view/text.go` (`Placeholder`/`PreviewText` for notices), `internal/view/chats.go` (`ApplyNewMessage`: notices never count as unread), `internal/view/mentions.go` (LID members); tests.
- UI: create `internal/ui/gtk/noticerow.go`, `noticerow_gtk_test.go`; modify `registry.go` (`registerNotice`), `host.go` (`Ext`), `chatview.go`/`chatctl.go` (bind `RowNotice`; opening a marked chat calls `MarkRead(ctx, id, nil)`), `chatrow.go` (dot), `css/chat.css` (`.notice-row` block), `css/sidebar.css` (`.unread-dot` block).
- Fake core: modify `internal/fake/fake.go` (`MarkRead` clears `MarkedUnread`; `KindPinNotice` rows pass through paging and chat previews).

**Interfaces:**

`internal/model`:
```go
KindPinNotice // system row "X pinned a message": SenderID = who pinned, ReplyToID = pinned message, Text "" (append after the last kind)
// Chat:
MarkedUnread bool // marked unread on a device; the UI shows a dot when Unread == 0
// LinkPreview:
HasPoster bool // a poster exists (embedded or downloadable via LinkPreviewer) even while ThumbPath == ""
// MessageInfo.Recipients godoc: groups — one per member except us; direct — exactly one entry, the peer.
```

`internal/backend/hooks.go` (all registration in `init()` only; panics on empty/duplicate name or nil func; hooks run in name order; a panicking hook is recovered and logged, the others still run — same rules as `registerEnricher`):
```go
// saveHook runs after a new message row was stored (live, history and our own sends via sendAndStore).
// content is the unwrapped protobuf content (nil for synthetic rows). Local I/O only.
type saveHook func(b *Backend, m model.Message, content *waE2E.Message, live bool)
func registerSaveHook(name string, f saveHook)

// opHook runs after apply performed a non-save operation (edit, revoke, reaction, pin) successfully.
// c.msg is the header of the operation message (its own ID, sender, time); c.target the affected message.
type opHook func(b *Backend, c converted, live bool)
func registerOpHook(name string, f opHook)

// receiptHook sees every non-ReadSelf receipt before the default status path; any hook returning
// true skips the default (receiptStatusIn + advanceStatus).
type receiptHook func(b *Backend, v *events.Receipt) (handled bool)
func registerReceiptHook(name string, f receiptHook)

// historyHook runs once per history conversation after storeConversation's second pass.
type historyHook func(b *Backend, chat types.JID, conv *waHistorySync.Conversation)
func registerHistoryHook(name string, f historyHook)

// eventHook sees whatsmeow events the built-in switch does not handle (before handleConnEvent).
type eventHook func(b *Backend, evt any) (handled bool)
func registerEventHook(name string, f eventHook)

// mentionResolver maps "@<digits>" tokens of outgoing markup to JIDs; nil = mentionJIDs (PN only).
// It may use the network with ctx (Send runs off the main thread). At most one.
type mentionResolver func(ctx context.Context, b *Backend, chatID, markup string) []string
func setMentionResolver(f mentionResolver)

// extState returns the value stored under key for the current session, creating it with mk.
// Values are dropped when the session ends (Logout, remote logout). Safe for concurrent use.
func (b *Backend) extState(key string, mk func() any) any
```
Call sites: `saveNew` (after `SaveMessage`+aux rows, before publishing) and therefore `sendAndStore`; `apply` (after the store op succeeded, before publishing); `handleReceipt` (before `receiptStatusIn`); `storeConversation` (end); `handleSessionEvent` default branch; `Send` (replaces `mentionJIDs(out.Text)` when a resolver is set; explicit `out.Mentions` still merged). `converted` gains `raw *waE2E.Message // unwrapped content, for hooks`.

Marked unread (D1): `store.SetMarkedUnread(jid string, marked bool) error` and `store.ChatPatch.MarkedUnread *bool`; `seedUnread` stores the mark (count stays 0) for `MarkedAsUnread` conversations without a count; `events.MarkChatAsRead` → `Action.Read == false` sets the mark, `true` clears unread count and mark (like ReadSelf); `MarkRead` on a marked chat clears the mark and sends `appstate.BuildMarkChatAsRead(chat, true, …)` best effort; each change publishes `EventChatUpdate`.

`internal/backend/actions_roster.go` (M3-owned file created here because Tasks 3–5 all need it):
```go
type groupRoster struct {
	Members      []model.Member    // canonical JIDs, self included
	LIDUsers     map[string]string // LID user digits → "<digits>@lid" for members addressed by LID
	SelfAdmin    bool              // we are admin or super admin
	LIDAddressed bool              // GroupInfo.AddressingMode == types.AddressingModeLID
	FetchedAt    time.Time
}
// roster returns the cached roster when younger than maxAge, else fetches it (GetGroupInfo, network).
// Non-group chats → model.ErrInvalid. Cached in extState("m3.roster").
func (b *Backend) roster(ctx context.Context, chatID string, maxAge time.Duration) (groupRoster, error)
func (b *Backend) cachedRoster(chatID string) (groupRoster, bool) // no I/O
// refreshRosterAsync fetches in the background (one in flight per chat, 15 s bound) and calls then(r) on success.
func (b *Backend) refreshRosterAsync(chatID string, then func(groupRoster))
// keyParticipant is the participant for a message key in chatID: the LID of senderJID when the group is
// LID-addressed and the mapping is in the local LID store, else senderJID. No network.
func (b *Backend) keyParticipant(chatID, senderJID string) string
const rosterMaxAge = 10 * time.Minute
```

`internal/view`:
```go
const RowNotice RowKind = iota + 2 // (appended) Msg set; Key "n_<id>"; ends a sender group on both sides
// Placeholder(model.KindPinNotice, "") == "pinned a message"; PreviewText shows "You pinned a message" /
// "<sender> pinned a message" (no colon). ApplyNewMessage never bumps Unread for KindPinNotice.
func MentionUser(jid string) string // phone digits for "<digits>@s.whatsapp.net", LID digits for "<digits>@lid", else ""
// Member.User() uses MentionUser; Member.Label() falls back to "~<digits>" for an unnamed LID-only member.
```

`internal/ui/gtk`:
```go
// registry.go
type NoticeSpec struct {
	Kind     model.MessageKind
	Text     func(h *Host, m model.Message) string // "" hides the row
	Activate func(h *Host, m model.Message)        // nil = not clickable
}
func registerNotice(s NoticeSpec) // one per Kind; same freezing/duplicate rules as the other registries
// host.go
func (h *Host) Ext(key string, mk func() any) any // per-Host extension state (main thread only); cleared on logout
```
`noticerow.go`: a centered pill row (day-separator look, `.notice-row` class, keyboard-activatable button when `Activate` is set). Without a registration the row is hidden. `chatrow.go`: badge shows the count when `Unread > 0`; else a 10 px `.unread-dot` (green `#25d366`, dark `#21c063`) when `MarkedUnread`; the time label turns green in both cases.

- [ ] **Step 1: Failing tests:** `TestKindPinNoticeAppendOnly`, `TestHookRegistration` (empty/duplicate/nil panics, name order, frozen after first run), `TestHookPanicContained`, `TestSaveHookSeesContent` (live, history, `sendAndStore`), `TestOpHookAfterApply` (not called when the target is unstored), `TestReceiptHookHandledSkipsDefault`, `TestHistoryHookPerConversation`, `TestEventHookUnhandledOnly`, `TestMentionResolverUsed` (explicit mentions merged, no duplicates), `TestExtStateResetOnLogout` (-race, concurrent `extState`), `TestRosterCacheAndRefresh` (fake waClient: miss → fetch, hit within max age, stale → refetch, non-group → `ErrInvalid`, concurrent refresh deduplicated, ctx cancelled), `TestKeyParticipant` (PN group, LID-addressed with/without mapping), `TestMarkedUnreadSeedAndClear` (D1: seed, live mark/unmark, `MarkRead` clears + app-state patch sent, offline best effort), `TestRowNotice` (grouping broken around a notice; key), `TestNoticePreviewAndUnread`, `TestMentionCandidatesLID` (LID-only member suggested; label; self excluded), `TestInsertMentionLID`.
- [ ] **Step 2: Failing display tests:** `TestNoticeRowRegistered` (text, click activates, Enter activates), `TestNoticeRowUnregisteredHidden`, `TestUnreadDot` (count beats dot; dot only when `MarkedUnread`; dark), `TestHostExt` (same value per key, cleared on logout), `TestM2LookUnchanged` still green.
- [ ] **Step 3:** Implement. Godoc on every new name (goroutine, I/O, ordering, which event follows).
- [ ] **Step 4:** `go vet ./... && go test -race ./...` plus non-race `go test ./internal/ui/gtk/`; backend, store, view, fake ≥ 95 %; `--fake default` screenshots pixel-identical to M2.
- [ ] **Step 5:** Report (call sites with line numbers, coverage). Controller commits `feat: M3 seams — backend hooks, notice rows, marked-unread and LID mentions`.

---

### Task 1: `internal/emoji` — embedded dataset and pure picker logic

**Depends on:** nothing. **Runs in parallel with:** Task 0, Task 2.

**Files:** create `internal/emoji/emoji.go`, `search.go`, `tone.go`, `recents.go`, `layout.go`, `data/emoji.tsv` (generated), `data/LICENSE-UNICODE.txt`, `gen/main.go` (generator, `//go:build ignore`, run with `go run ./internal/emoji/gen`), tests `emoji_test.go`, `search_test.go`, `tone_test.go`, `recents_test.go`, `layout_test.go`, `data_test.go`.

**Interfaces:**
```go
package emoji

type Category int // order = picker order
const (
	Recent Category = iota // "Frequently Used" (emoji-picker-react label)
	SmileysPeople          // emoji-test groups "Smileys & Emotion" + "People & Body"
	AnimalsNature
	FoodDrink
	TravelPlaces
	Activities
	Objects
	Symbols
	Flags
)
type CategoryInfo struct{ ID Category; Label string } // English msgid, translated by the UI with i18n.T
func Categories() []CategoryInfo

type Tone uint8 // ToneNone, ToneLight (U+1F3FB) … ToneDark (U+1F3FF)
const (ToneNone Tone = iota; ToneLight; ToneMediumLight; ToneMedium; ToneMediumDark; ToneDark)

type Emoji struct {
	Char     string   // fully-qualified base sequence
	Name     string   // CLDR short name, lower case
	Keywords []string // CLDR annotations, lower case
	Category Category
	toned    [5]string // exact fully-qualified toned sequences from emoji-test.txt; "" = not toneable
}
func All() []Emoji                         // parsed once (sync.Once) from the embedded TSV; never mutated
func ByCategory(c Category) []Emoji        // Recent → nil (recents come from State)
func (e Emoji) Toneable() bool
func (e Emoji) WithTone(t Tone) string     // Char for ToneNone or non-toneable
func Lookup(s string) (Emoji, bool)        // any toned/unqualified variant → its base (strips FE0F and modifiers)
func Search(query string, limit int) []Emoji // folded; word-prefix of name/keyword first, then substring; stable; "" or > 64 runes → nil; limit ≤ 0 = no limit
var QuickReactions = []string{"👍", "❤️", "😂", "😮", "😢", "🙏"} // React WHATSAPP_REACTIONS

type State struct {
	Recents []string // newest first, ≤ MaxRecents, base sequences
	Tone    Tone
}
const MaxRecents = 27 // three rows of nine
func (s State) Use(char string) State      // copy with char (any variant → base via Lookup) moved to the front; unknown → unchanged
func LoadState(path string) (State, error) // missing → zero State, nil; corrupt / > 16 KiB / symlink / unknown entries → zero or filtered State, nil error, logged by caller
func SaveState(path string, s State) error // atomic (temp + rename), 0600 file, 0700 dir, refuses symlinks

type RowKind uint8 // RowLabel, RowEmojis
type LayoutRow struct {
	Kind     RowKind
	Category Category
	Emojis   []string // RowEmojis: up to cols sequences, tone applied
}
type Group struct{ Category Category; Emojis []Emoji }
func Groups(st State) []Group // Recent (from st.Recents) then every category; empty groups omitted
func SearchGroups(query string) []Group // matches grouped by category (React shows results under their categories)
func Layout(groups []Group, cols int, tone Tone) []LayoutRow // label row + emoji rows per group; cols < 1 → 1
func CategoryRow(rows []LayoutRow, c Category) int           // index of c's label row, -1 if absent
func CategoryAt(rows []LayoutRow, row int) Category          // category of the row at index (for the active nav tab)
```
Data: `gen/main.go` downloads `https://www.unicode.org/Public/emoji/15.1/emoji-test.txt`, `https://raw.githubusercontent.com/unicode-org/cldr/release-44/common/annotations/en.xml` and `…/annotationsDerived/en.xml`, verifies pinned SHA-256 sums (constants in the file, filled in by the implementer on first run and recorded in the report), keeps `fully-qualified` entries except group "Component", folds toned variants (single-modifier sequences) into their base, and writes `data/emoji.tsv` (`category\tchar\tname\tkeywords(|)\ttoned(|)`), sorted in emoji-test order. Emoji 15.1 is the newest set Noto Color Emoji renders on Ubuntu 24.04. `LICENSE-UNICODE.txt` is the Unicode License v3 text.

- [ ] **Step 1: Failing tests:** `TestDataIntegrity` (≥ 1 800 emojis; valid UTF-8; unique chars; every category non-empty except Recent; toned variants end in or contain one skin modifier; no Component entries), `TestCategoriesOrder`, `TestSearch` ("thumbs" → 👍 first; "HEART" case-folded; "smil" word prefix before substring; "" / whitespace / 65 runes / 1 MiB → nil, no panic; limit), `BenchmarkSearch` (< 5 ms/op for 1-char query), `TestWithTone` (👍 + Medium = 👍🏽; ❤️ unchanged; a ZWJ person sequence uses the exact emoji-test variant), `TestLookup` (toned, unqualified, unknown), `TestStateUse` (dedupe, front, cap 27, variant → base, unknown ignored, input State not mutated), `TestLoadSaveState` (round trip; missing file; corrupt JSON; 17 KiB file; symlink path refused for both; file mode 0600; dir 0700; concurrent saves -race), `TestLayout` (cols 1/9/40, empty groups omitted, tone applied only to toneable, `CategoryRow`/`CategoryAt` at boundaries), `TestSearchGroups`.
- [ ] **Step 2:** Run the generator once, commit its output (not its inputs); implement.
- [ ] **Step 3:** `go test -race -cover ./internal/emoji/` ≥ 95 %; `go vet`.
- [ ] **Step 4:** Report (source URLs + SHA-256, emoji count, TSV size). Controller commits `feat(emoji): embedded Unicode emoji data with search, skin tones and recents`.

---

### Task 2: View helpers for quotes, reactions, receipts and message actions

**Depends on:** C1. **Runs in parallel with:** Task 0, Task 1.

**Files:** create `internal/view/quote.go`, `reactions.go`, `receipts.go`, `msgactions.go` (D4) and tests `quote_test.go`, `reactions_test.go`, `receipts_test.go`, `msgactions_test.go`.

**Interfaces:**
```go
// quote.go — React QuotedMessage.getText / ChatInput reply preview
func QuoteSnippet(q model.Quote) string // text; else "📷 Photo", "🎥 Video", "🎵 Audio", "📄 <file name>"|"📄 Document",
	// "Sticker", "📊 <question>", "👤 Contact", "📍 Location", "This message was deleted"; Missing with no text → "Message"
func QuoteOf(m model.Message) model.Quote  // reply-bar quote of a loaded message (Text/Entities/Kind/FileName, FromMe)
func QuoteSender(q model.Quote, name NameFunc) (label string, self bool) // "You" for FromMe; name or "+<digits>"/"~<digits>"
const QuoteSelfColor = "#21c063" // accent for quotes of our own messages (React)

// reactions.go — React ReactionBubble / ReactionDetails
type ReactionGroup struct {
	Emoji   string
	Senders []string // canonical JIDs in arrival order
	Mine    bool
}
func GroupReactions(set *model.ReactionSet) []ReactionGroup // first-appearance order; nil/empty → nil
func PillLabel(groups []ReactionGroup) []string            // per group: emoji, or emoji+" "+count when count > 1
func MyReaction(set *model.ReactionSet) string
// ApplyReaction returns a NEW set with sender's reaction replaced/removed ("" removes); returns set itself
// (same pointer) when nothing changes; never mutates set. A removal leaving no items returns &ReactionSet{}.
func ApplyReaction(set *model.ReactionSet, senderID, emoji string, fromMe bool) *model.ReactionSet
func ToggleReaction(current, picked string) string // picked == current → "" (remove), else picked

// receipts.go — message info panel
type ReceiptSection struct {
	Title string                  // msgid: "Read by", "Delivered to", "Played by", "Sent to"
	Rows  []model.RecipientStatus // newest first, then name
}
func ReceiptSections(info model.MessageInfo) []ReceiptSection // empty sections omitted; direct: "Read", "Delivered" rows
func ReceiptTime(t, now time.Time) string                     // "Today 10:02", "Yesterday 10:02", weekday, else "02/01/2006 10:02"; zero → "—"

// msgactions.go — rules shared by the menu and the backend (D5)
const RevokeWindow = 60 * time.Hour
func CanRevoke(m model.Message, chat model.Chat, selfAdmin bool, now time.Time) bool // !Deleted, not a notice, not Pending/Failed,
	// FromMe or (group && selfAdmin); now - m.At < RevokeWindow
func CanReply(m model.Message, chat model.Chat) bool  // !Deleted, not a notice, not Pending/Failed, chat not a broadcast/announcement-only channel
func CanReact(m model.Message, chat model.Chat) bool  // same as CanReply, also not KindUnsupported
func CanPin(m model.Message, chat model.Chat) bool    // !Deleted, not a notice, direct/group chats only
func CanInfo(m model.Message) bool                    // FromMe, not a notice, not Pending/Failed
func PinNoticeText(m model.Message, self bool, name string) string // "You pinned a message" / "<name> pinned a message"
func PinnedPreview(p model.PinnedMessage) string    // text, else QuoteSnippet of its kind, else "Pinned message"
```

- [ ] **Step 1: Failing tests:** `TestQuoteSnippet` (every kind, file name with emoji, deleted, missing with/without text, 10 KiB text not truncated here), `TestQuoteOf`, `TestQuoteSender` (self, named, PN, LID, unknown), `TestGroupReactions` (order, counts, mine), `TestPillLabel`, `TestApplyReactionIdempotent` (same emoji twice → same pointer; replace; remove; remove absent → same pointer; nil set; input never mutated — checked with a deep copy), `TestToggleReaction`, `TestReceiptSections` (group mix read/delivered/sent/played; direct; empty), `TestReceiptTime` (zero, today, yesterday, 6 days, last year, DST boundary), `TestCanRevoke` (59:59:59 vs 60:00:01; others' message admin/non-admin in group and direct; deleted; notice; pending/failed), `TestCanReplyReactPinInfo` (table), `TestPinNoticeText`, `TestPinnedPreview`.
- [ ] **Step 2:** Implement (strings are English msgids; the UI wraps them with `i18n.T`).
- [ ] **Step 3:** `go test -race -cover ./internal/view/` ≥ 95 %.
- [ ] **Step 4:** Report. Controller commits `feat(view): quote, reaction, receipt and message-action helpers`.

---

### Task 3: Backend — reply, react, pin (+ system rows), delete for me, delete for everyone

**Depends on:** Task 0. **Runs in parallel with:** Tasks 4–11.

**Files:** create `internal/backend/actions_messages.go` (`SendTextWith`, `React`, `Revoke`), `actions_pins.go` (`PinMessage`, `ListPinned`, pin notice rows), `actions_deleteforme.go` (`DeleteForMe`, app-state patch, incoming `events.DeleteForMe`), `internal/store/delete.go`; tests `actions_messages_test.go`, `actions_pins_test.go`, `actions_deleteforme_test.go`, `internal/store/delete_test.go`.

**Interfaces** (methods of `model.MessageActions` on `*Backend`; the `var _ model.MessageActions` assertion is added in Task 12 once Task 4's `MessageInfoOf` exists):
```go
// SendTextWith: opts.QuotedID must name a stored message of chatID (else ErrNotFound wrapped);
// delegates to Send(Outgoing{Kind: OutText, Text: markup, QuotedID: opts.QuotedID}); the result is enriched (Quote set).
func (b *Backend) SendTextWith(ctx context.Context, chatID, markup string, opts model.SendOptions) (model.Message, error)
// React: emoji "" or one valid UTF-8 sequence ≤ 32 bytes without whitespace/control (else ErrInvalid);
// message must be stored (ErrNotFound), not deleted/notice (ErrNotAllowed). Key participant via keyParticipant.
// Stores our reaction and publishes EventReaction{ChatID, MessageIDs:[id], SenderID: own JID, Emoji}.
func (b *Backend) React(ctx context.Context, chatID, messageID, emoji string) error
// Revoke: ErrNotFound; already deleted → nil; notice or Pending/Failed → ErrNotAllowed;
// not ours → allowed only in a group where roster(ctx, chatID, rosterMaxAge).SelfAdmin (D7), else ErrNotAllowed;
// b.now()-m.At ≥ revokeWindow → ErrExpired. Sends ProtocolMessage{Type: REVOKE, Key{RemoteJID, FromMe, ID,
// Participant: keyParticipant(sender) for others' group messages}}, then MarkDeleted, EventMessageDeleted, EventChatUpdate.
func (b *Backend) Revoke(ctx context.Context, chatID, messageID string) error
const revokeWindow = 60 * time.Hour // == view.RevokeWindow (asserted by a test that imports view)

// PinMessage: stored message (ErrNotFound), not deleted/notice (ErrNotAllowed). Sends PinInChatMessage with a
// generated ID (PIN_FOR_ALL + MessageAddOnDurationInSecs = PinDuration, or UNPIN_FOR_ALL), applies
// ApplyMessagePin, publishes EventPinsChanged; a pin also stores a KindPinNotice row (savePinNotice).
func (b *Backend) PinMessage(ctx context.Context, chatID, messageID string, pin bool) error
// ListPinned: store.PinnedMessages + Kind/Entities of each pinned message; ExpiresAt = PinnedAt+Expiry (zero = never).
func (b *Backend) ListPinned(ctx context.Context, chatID string) ([]model.PinnedMessage, error)
// savePinNotice stores {ID: noticeID, Kind: KindPinNotice, SenderID: pinner, FromMe, At, ReplyToID: target,
// ReplyToSender: target's sender}, touches the chat without unread or notification, publishes EventNewMessage when live.
// Idempotent on noticeID. Registered as opHook "pinnotice" for incoming/history opPin with pin == true.
func (b *Backend) savePinNotice(chatID, noticeID, pinnerJID, targetID string, at time.Time, live bool)

// DeleteForMe: 1..100 unique non-empty IDs (else ErrInvalid); unknown IDs ignored; none known → ErrNotFound.
// Deletes rows (cascade), publishes EventMessageRemoved{ChatID, removed} and EventChatUpdate, then best effort
// SendAppState(PatchInfo{Type: WAPatchRegularHigh, Mutations: one per message, Index
// [IndexDeleteMessageForMe, chat, id, "1"|"0", participant|"0"], Version 3, Value DeleteMessageForMeAction{
// DeleteMedia: true, MessageTimestamp: m.At.Unix()}}) in the background (logged on failure; offline skipped).
func (b *Backend) DeleteForMe(ctx context.Context, chatID string, messageIDs []string) error
// eventHook "deleteforme": *events.DeleteForMe from our other devices → same local delete + events (no patch).
```
`internal/store/delete.go`:
```go
// DeleteMessages deletes the listed messages of a chat (child rows cascade) and, when the chat's last message
// was among them, points chats.last_message_id at the newest remaining message ("" when none; last_activity kept).
// Returns the IDs actually deleted, in input order. Chunked for > 500 IDs.
func (s *Store) DeleteMessages(chatJID string, ids []string) ([]string, error)
```

- [ ] **Step 1: Failing tests** (fake `waClient` from `fakeclient_test.go`, wrapped in a test type recording `SendMessage`/`SendAppState`): `TestSendTextWithQuote` (ContextInfo StanzaID/Participant/QuotedMessage; result Quote set; unknown quoted ID; empty markup; closed backend), `TestReactRules` (own message key FromMe; group participant via keyParticipant; remove; invalid emoji: 33 bytes, "a b", "\n", invalid UTF-8; deleted target; EventReaction payload), `TestRevokeRules` (D5/D7 table: own 59h59m ok, 60h01m ErrExpired, others' non-admin ErrNotAllowed, others' admin ok with participant key, roster fetch error → ErrNotAllowed, direct chat others' → ErrNotAllowed, already deleted → nil without sending, notice, pending; events), `TestRevokeWindowMatchesView`, `TestPinMessage` (pin/unpin protobuf, notice stored once, unpin no notice, EventPinsChanged, unknown → ErrNotFound), `TestPinNoticeOpHook` (live → EventNewMessage, history quiet, duplicate notice ID ignored, unpin skipped, unstored target skipped), `TestListPinned` (order, kind/entities, expiry, empty chat), `TestDeleteForMe` (validation: 0 and 101 IDs, duplicates, empty ID; unknown chat; events; app-state mutation index/value; offline → local delete only), `TestDeleteForMeLastMessage` (preview falls back; all deleted → empty preview), `TestDeleteForMeFromOtherDevice` (event hook, LID chat canonicalised, unknown message ignored), store `TestDeleteMessages` (cascade of entities/reactions/receipts/pins, chunking with 1 200 IDs, last message repoint, unknown IDs).
- [ ] **Step 2:** Implement.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/ ./internal/store/` ≥ 95 % each.
- [ ] **Step 4:** Report. Controller commits `feat(backend): reply, react, pin, delete for me and delete for everyone`.

---

### Task 4: Backend — per-recipient receipts, all-read ticks and message info

**Depends on:** Task 0 (receipt/history hooks, roster). **Runs in parallel with:** Tasks 3, 5–11.

**Files:** create `internal/backend/actions_receipts.go`, `actions_msginfo.go`, `internal/store/receipts.go`; tests `actions_receipts_test.go`, `actions_msginfo_test.go`, `internal/store/receipts_test.go`.

**Interfaces:**
`internal/store/receipts.go`:
```go
type Receipt struct {
	MessageID, RecipientJID string
	Status                  model.MessageStatus // Delivered, Read or Played
	At                      time.Time
}
// UpsertReceipts records recipient's status for the listed messages of a chat; a row only advances
// (Delivered < Read < Played; equal status keeps the earlier time). Messages that are not stored are skipped.
// Returns the IDs whose row changed.
func (s *Store) UpsertReceipts(chatJID string, ids []string, recipientJID string, st model.MessageStatus, at time.Time) ([]string, error)
func (s *Store) Receipts(chatJID, id string) ([]Receipt, error) // newest first
type ReceiptCount struct{ Delivered, Read, Played int } // recipients at ≥ that status (Read counts Played too)
func (s *Store) ReceiptCounts(chatJID string, ids []string) (map[string]ReceiptCount, error)
func (s *Store) OwnMessagesBelow(chatJID string, st model.MessageStatus, limit int) ([]string, error) // newest own IDs with status < st
```
`actions_receipts.go`:
```go
// receiptHook "receipts": Delivered/Read/Played receipts for our messages (not ReadSelf, not IsFromMe, not
// ServerError — those keep the default path). recipient = canon(v.Sender) non-AD. UpsertReceipts, then one
// EventReceipt{ChatID, MessageIDs: changed, SenderID: recipient, NewStatus, At: v.Timestamp} when anything changed.
// Direct chats: advanceStatus(chat, ids, st). Groups: aggregate below. Returns true (default path skipped).
func (b *Backend) onReceipt(v *events.Receipt) bool
// aggregateStatus is the group tick rule (pure): expected = members − 1 (we are not a recipient).
// Played when Played ≥ expected; Read when Read ≥ expected; Delivered when Delivered ≥ expected; else Sent.
// expected ≤ 0 (roster unknown) → M2 rule: any delivered/read/played → Delivered.
func aggregateStatus(c store.ReceiptCount, expected int) model.MessageStatus
// Without a cached roster the M2 rule applies and refreshRosterAsync runs; when it returns,
// recomputeGroupTicks re-applies the rule to up to 200 own messages below Read in that chat.
func (b *Backend) recomputeGroupTicks(chatID string)
// historyHook "receipts": WebMessageInfo.UserReceipt of our own history messages → UpsertReceipts
// (PlayedTimestamp → Played, ReadTimestamp → Read, ReceiptTimestamp → Delivered; quiet, no events).
```
`actions_msginfo.go`:
```go
// MessageInfoOf: ErrNotFound; not ours or a notice → ErrNotAllowed. Group: members from roster(ctx, chat,
// rosterMaxAge) except us (fetch failure → cached roster → recipients with receipts only), each with its receipt
// (none → Status Sent), names via displayName, plus recipients that have receipts but left the group.
// Direct: one entry for the peer (D3). DeliveredAt/ReadAt/PlayedAt from the single row (D6).
// Recipients sorted by Status desc, then newest time, then Name.
func (b *Backend) MessageInfoOf(ctx context.Context, chatID, messageID string) (model.MessageInfo, error)
```
The `receiptStatusIn` cap is no longer reached for Delivered/Read/Played (the hook handles them); keep the function for ServerError and document it as the fallback.

- [ ] **Step 1: Failing tests:** store `TestUpsertReceiptsAdvanceOnly` (played → read ignored, same status keeps earliest time, unstored message skipped, FK cascade on delete, LID→PN merge carries rows via ON UPDATE CASCADE), `TestReceiptCounts`, `TestOwnMessagesBelow`; backend `TestAggregateStatus` (table incl. expected 0/1, played only for voice), `TestGroupAggregateAllRead` (6 members: ticks Sent → Delivered only after 5 delivered → Read only after 5 read; duplicates; read before delivered; EventReceipt per receipt; EventMessageStatus only on change), `TestAggregateWithoutRoster` (M2 rule first, roster arrives → recompute to Read), `TestDirectReceipts` (peer row + status), `TestServerErrorKeepsDefault`, `TestHistoryUserReceipts`, `TestMessageInfoGroup` (members, left member, unknown statuses, names, sort), `TestMessageInfoDirect`, `TestMessageInfoErrors` (not ours, notice, unknown, closed, ctx cancelled, roster failure fallback).
- [ ] **Step 2:** Implement.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/ ./internal/store/` ≥ 95 %.
- [ ] **Step 4:** Report. Controller commits `feat(backend): per-recipient receipts, all-read group ticks and message info`.

---

### Task 5: Backend — quotes, `@lid` mentions, history reactions/poll votes, enrichers

**Depends on:** Task 0. **Runs in parallel with:** Tasks 3, 4, 6–11.

**Files:** create `internal/backend/actions_quote.go`, `actions_mentions.go`, `actions_history.go`, `enrich_quote.go`, `enrich_reactions.go`, `enrich_linkpreview.go`, `internal/store/replyctx.go`, `internal/store/m3batch.go` (D4); tests for each.

**Interfaces:**
`internal/store/replyctx.go` / `m3batch.go`:
```go
type ReplyContext struct {
	Kind model.MessageKind
	Text string // plain text, ≤ 1024 bytes cut on a rune boundary
}
func (s *Store) SetReplyContext(chatJID, id string, rc ReplyContext) error // writes messages.reply_to_kind/reply_to_text
func (s *Store) ReplyContexts(chatJID string, ids []string) (map[string]ReplyContext, error)
func (s *Store) MessagesByID(chatJID string, ids []string) (map[string]model.Message, error) // with entities; chunked
func (s *Store) LinkPreviewsFor(chatJID string, ids []string) (map[string]LinkPreview, error)
```
Backend:
```go
// saveHook "replyctx": for a stored message with ReplyToID, contextInfoOf(content).QuotedMessage →
// quotedSnippet → SetReplyContext. Covers live, history and our own sends.
func contextInfoOf(msg *waE2E.Message) *waE2E.ContextInfo       // every content type that carries one; nil otherwise
func quotedSnippet(q *waE2E.Message) (store.ReplyContext, bool)   // kind + plain text (textfmt.Parse of the markup, entities dropped)

// enricher "quote": msgs with ReplyToID → MessagesByID; found → Quote{MessageID, SenderID, FromMe, Kind (KindDeleted
// when revoked), Text, Entities, FileName, ThumbPath: ThumbnailPath for image/video/sticker}; not found →
// Quote{Missing: true, SenderID: ReplyToSender, FromMe: ReplyToSender == own JID, Kind/Text from ReplyContexts}.
// enricher "reactions": ReactionsFor → &ReactionSet{Items} (FromMe = sender is us); messages without reactions keep nil.
// enricher "linkpreview": LinkPreviewsFor → &LinkPreview{URL, Title, Description, ThumbPath (embedded thumbnail
// written with writeCacheFile), HasPoster: embedded || (DirectPath != "" && MediaKey present)}.

// mention resolver: "@<digits>" tokens (same boundary rules as mentionJIDs) → for groups, roster(ctx, chat, rosterMaxAge)
// (failure → cached roster → none): LIDUsers[digits] → "<digits>@lid", member PN with those digits → PN JID,
// else "<digits>@s.whatsapp.net" (M2 behaviour). Direct chats: PN as before. Pure core:
func resolveMentions(markup string, lidUsers map[string]string) []string

// historyHook "aux": per WebMessageInfo of the conversation (canonical chat):
//   Reactions → AddReaction(chat, msgID, reactor, emoji) (reactor: own JID when Key.FromMe, else canon(Key.Participant)
//   in groups / the chat in direct chats; "" emoji and unstored targets skipped; newest SenderTimestampMS wins per reactor);
//   PollUpdates → Vote.SelectedOptions (SHA-256 of option names) matched against store.Poll options →
//   UpsertPollVote / DeletePollVote (empty selection), at = SenderTimestampMS. Quiet (no events).
```
- [ ] **Step 1: Failing tests:** store `TestReplyContext` (round trip, 4 KiB text cut at rune boundary, unknown message), `TestMessagesByID`, `TestLinkPreviewsFor` (chunking 1 200 IDs); backend `TestContextInfoOf` (every content type), `TestQuotedSnippet` (text, extended text with markup, image caption/no caption, video, audio, document name, sticker, poll, contact, location, unknown, nil), `TestReplyContextSavedLiveHistorySend`, `TestQuoteMissingUsesReplyContext`, `TestQuoteEnricher` (found, revoked, own, thumbnail kinds, missing without context), `TestReactionsEnricher` (nil when none; FromMe), `TestLinkPreviewEnricher` (embedded thumb, poster reference only, none), `TestResolveMentions` (LID member, PN member, unknown digits → PN, digits glued to letters ignored, duplicates, 10 000 tokens), `TestMentionResolverRosterFallback` (offline → cached → PN), `TestHistoryReactions` (group/direct/own reactor, removal, unstored target, two reactions from one reactor → newest), `TestHistoryPollVotes` (hash match, unknown hash ignored, empty → delete, missing poll skipped).
- [ ] **Step 2:** Implement.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/ ./internal/store/` ≥ 95 %.
- [ ] **Step 4:** Report. Controller commits `feat(backend): quoted replies, LID mentions, history reactions and poll votes`.

---

### Task 6: Fake — M3 behaviour and extra fixtures

**Depends on:** Task 0, C2. **Runs in parallel with:** Tasks 3–5, 7–11.

**Files:** modify (M3-owned after C) `internal/fake/actions.go`, `internal/fake/fixtures_m3.go`; tests `actions_test.go`, `fixtures_m3_test.go`.

**Interfaces / behaviour:**
- Exported fixtures added to the C2 set: `M3MsgPinNotice` (KindPinNotice in `M3GroupID` for `M3MsgPinnedB`), `M3MarkedUnreadID` (direct chat, `MarkedUnread`, `Unread == 0`), `M3LIDMemberJID` (LID-only member of `M3GroupID`, no name), `M3MsgReceiptsDirect` (own read message in `M3DirectID`), `M3MsgOwnOtherGroup` (someone else's recent message in `M3GroupID`; self is admin there, so admin revoke works).
- `RevokeWindow` 60 h (D5); others' messages revocable only in groups where the fake's self is admin (D7); `Revoke` on a notice → `ErrNotAllowed`.
- `PinMessage` stores a pin notice row and emits `EventNewMessage` + `EventPinsChanged`; `DeleteForMe` emits `EventMessageRemoved` and updates the chat preview; `React` emits `EventReaction`.
- `MessageInfoOf` direct → one peer entry (D3).
- Test hook `func (b *Backend) SimulateReceipt(chatID, messageID, recipientJID string, st model.MessageStatus)` → `EventReceipt`, then the all-read aggregate (same rule as Task 4, duplicated and table-tested) → `EventMessageStatus` on change.
- `GroupMembers(M3GroupID)` includes `M3LIDMemberJID`; `SendTextWith` mentioning `@<lid digits>` yields a Mention entity with the LID JID.
- `default` scenario unchanged (`TestDefaultScenarioUnchanged`).

- [ ] **Step 1: Failing tests:** `TestFakeRevokeRules`, `TestFakePinNotice`, `TestFakeDeleteForMePreview`, `TestFakeMessageInfoDirect`, `TestSimulateReceiptAggregate`, `TestFakeLIDMention`, `TestM3FixturesDeterministic`, plus closed-backend and cancelled-ctx cases for each.
- [ ] **Step 2:** Implement. **Step 3:** `go test -race -cover ./internal/fake/` ≥ 95 %; `--fake m3 --screenshot` loads. **Step 4:** Report. Controller commits `feat(fake): M3 actions, receipts and fixtures`.

---

### Task 7: UI — message menu core (copy, info, delete), delete dialog, message info panel

**Depends on:** Task 0, Task 2, C3. **Runs in parallel with:** Tasks 3–6, 8–11.

**Files:** create `internal/ui/gtk/messagemenu_actions.go`, `messagemenu_delete.go`, `messagemenu_icons.go`, `msginfo_panel.go`, `css/message-features-menu.css`, `css/message-features-msginfo.css`; tests `messagemenu_test.go` (pure), `messagemenu_gtk_test.go`, `msginfo_gtk_test.go`.

**Interfaces / behaviour** (React `MessageMenu.tsx`: w-56 popover, rounded-xl, rows px-4 py-2.5 with an 18 px icon; Delete/Info follow WhatsApp Web):
- `registerMessageAction` × 3 in `init()`: `copy` (Order 20, Visible: `m.Text != ""` and not deleted/notice; copies `m.Text` — plain text like React — to the display clipboard), `info` (Order 50, Visible `view.CanInfo`; opens the side panel), `delete` (Order 60, `Danger`, Visible: not a notice and not Pending; opens the dialog).
- Admin status (D7): `func selfIsAdmin(h *Host, chat model.Chat, done func(bool))` — group chats only; type-asserts `h.Backend().(model.GroupService)`, calls `GroupDetails(ctx, chat.ID)` off the main thread (5 s timeout), caches per chat in `h.Ext("m3.admin")` for 10 min, `false` when unsupported or on error.
- Delete dialog (`messagemenu_delete.go`): modal `gtk.Window` transient for the main window, title "Delete message?", buttons right-aligned in WhatsApp Web order: "Delete for everyone" (only when `view.CanRevoke(m, chat, admin, now)`; for others' messages the label is the same, the dialog body reads "Delete message from <name>?"), "Delete for me", "Cancel". Escape = Cancel; default focus Cancel. Actions call `MessageActions.Revoke` / `DeleteForMe` off-thread; `ErrExpired` → toast "You can no longer delete this message for everyone"; `ErrNotAllowed` → "You can't delete this message for everyone"; other errors → "Couldn't delete message". The timeline changes only through the backend events (no optimistic removal).
- Message info panel (`msginfo_panel.go`): `h.OpenSidePanel(SidePanel{ID: "msginfo", Title: i18n.T("Message info")})`; body = a bubble-styled preview of the message (text via the shared rich-text renderer, time + ticks) then `view.ReceiptSections` (section header with tick icon, rows: 40 px avatar, name, `view.ReceiptTime`); direct chats: "Read" and "Delivered" rows with times. Loads `MessageInfoOf` off-thread with a spinner; refreshes (300 ms debounce) on `EventReceipt` / `EventMessageStatus` for that message via `registerEventHandler`; closes when the message is removed or deleted for everyone.
- Pure helpers (≥ 95 %): `func deleteChoices(m model.Message, chat model.Chat, admin bool, now time.Time) (everyone, forMe bool)`, `func deleteErrorText(err error) string`, `func infoNeedsRefresh(ev model.Event, chatID, msgID string) bool`.
- Screenshot actions: `m3-menu` (menu open on `M3MsgOwnRecent`), `m3-delete` (dialog for `M3MsgOwnRecent`), `m3-msginfo` (`M3MsgReceipts`), `m3-msginfo-direct` (`M3MsgReceiptsDirect`, Task 12).

- [ ] **Step 1: Failing tests:** `TestDeleteChoices` (own fresh/old, others' admin/non-admin, notice, pending), `TestDeleteErrorText`, `TestInfoNeedsRefresh`, `TestSelfIsAdminCache` (unsupported backend → false; error → false; cached; non-group → false without a call); display: `TestMenuEntriesOrder` (with stub registrations of the other tasks' IDs: reply, copy, react, pin, info, delete), `TestCopyToClipboard`, `TestDeleteDialogButtons` (own recent: 3 buttons; own old: 2; admin on others': 3), `TestDeleteDialogEscape`, `TestMessageInfoPanel` (group sections, direct rows, refresh on EventReceipt, closes on removal, chat switch closes).
- [ ] **Step 2:** Implement. **Step 3:** non-race `go test ./internal/ui/gtk/`; screenshots `m3-menu-{light,dark}.png`, `m3-delete-dialog-light.png`, `m3-msginfo-group-{light,dark}.png`. **Step 4:** Report. Controller commits `feat(ui): message menu with copy, delete and message info`.

---

### Task 8: UI — quoted messages, reply bar, jump to message

**Depends on:** Task 0, Task 2, C3. **Runs in parallel with:** Tasks 3–7, 9–11.

**Files:** create `internal/ui/gtk/quote_part.go`, `quote_replybar.go`, `quote_actions.go`, `css/message-features-quote.css`; tests `quote_test.go`, `quote_gtk_test.go`.

**Interfaces / behaviour** (React `QuotedMessage.tsx`, `ChatInput.tsx` reply preview, `ChatDetail.tsx` handleQuotedClick):
- Bubble part `registerBubblePart(BubblePartSpec{ID: "quote", Slot: SlotQuote, New: newQuotePart})`: shows when `m.Quote != nil`; box `bg black/5` (dark `black/25`), radius 8, 4 px left border in `view.SenderColor(q.SenderID)` or `view.QuoteSelfColor` for us; name line (11 px semibold, same colour; fixed 16 px height); snippet `view.QuoteSnippet` with entities when present, 2 lines, ellipsized; 48 px thumbnail on the right when `ThumbPath != ""`. Click / Enter → `h.JumpToMessage(chat.ID, q.MessageID, done)`; `done(false)` → toast "Message not available".
- Reply bar accessory `registerComposerAccessory(ComposerAccessorySpec{ID: "reply", Slot: ComposerAbove, New: newReplyBar})`, implementing `ComposerAccessory` and `SendOptionSource`: React card (rounded-xl, border, `#242626` dark), sender label coloured, snippet 2 lines, close button (tooltip "Cancel reply"). `SendOptions(chatID)` → `{QuotedID}` while replying in that chat; `Sent` and `SetChat` clear it (React clears on chat switch).
- `func startReply(h *Host, chat model.Chat, m model.Message)` — the only entry point that sets the reply (used by the action and tests).
- `registerMessageAction(MessageAction{ID: "reply", Order: 10, DoubleClick: true, Visible: view.CanReply, Activate: startReply → focus composer})`.
- `registerShortcut(Shortcut{ID: "reply-cancel", Trigger: "Escape", Activate: clears an active reply, returns false when none})` (C3 dispatch order puts panels/popovers first, as in React's Escape chain).
- Pure helpers: `func quoteAccent(q model.Quote) string`, `func replyLabel(q model.Quote, name view.NameFunc) string`.
- Screenshot actions: `m3-reply` (reply bar on `M3MsgQuoteTarget`, timeline showing `M3MsgReply` and `M3MsgReplyMissing`), `m3-jump` (after jumping from `M3MsgReply`, captured inside the highlight).

- [ ] **Step 1: Failing tests:** `TestQuoteAccent`, `TestReplyLabel`; display: `TestQuotePartBind` (own, other, missing with snippet, missing without, deleted original, thumbnail; recycled row rebinds to a message without quote → hidden), `TestQuoteClickJumps` (found → highlight; not found → toast), `TestJumpNotFound` (fake backend with 25 pages → toast after the C3 limit, no stuck spinner), `TestReplyBarLifecycle` (start, send uses `SendTextWith` with QuotedID, success clears, failure keeps, chat switch clears, Escape clears, double-click beside bubble starts reply).
- [ ] **Step 2:** Implement. **Step 3:** non-race GTK tests; screenshots `m3-quote-reply-{light,dark}.png`, `m3-quote-jump-light.png`. **Step 4:** Report. Controller commits `feat(ui): quoted replies, reply bar and jump to message`.

---

### Task 9: UI — reactions pill, reactor list, live reaction events

**Depends on:** Task 0, Task 2, C3. **Runs in parallel with:** Tasks 3–8, 10, 11.

**Files:** create `internal/ui/gtk/reactions_part.go`, `reactions_details.go`, `reactions_events.go`, `css/message-features-reactions.css`; tests `reactions_test.go`, `reactions_gtk_test.go`.

**Interfaces / behaviour** (React `Reactions.tsx`):
- `registerBubblePart(BubblePartSpec{ID: "reactions", Slot: SlotOverhang, New: newReactionsPart})`: shown when `view.GroupReactions(m.Reactions)` is non-empty; white (dark `dark-tertiary`) pill, rounded, shadow, `view.PillLabel` items, aligned right for own bubbles and left otherwise; click / Enter opens the details popover.
- Details popover (`reactions_details.go`): 320 px wide, max height 60 % of the window, sticky header "Reactions" + message text (2 lines); per group: emoji + count header, then rows (32 px avatar via the existing avatar loader, name from `h.Name`, "You" for us, fallback `+<digits>`/`~<digits>`). Escape / outside click / scroll closes. Names and avatars resolve off-thread; rows update in place.
- `registerEventHandler(model.EventReaction, "reactions", …)`: `h.UpdateMessage(ev.ChatID, ev.MessageIDs[0], func(m) { m.Reactions = view.ApplyReaction(m.Reactions, ev.SenderID, ev.Emoji, ev.SenderID == h.SelfJID()); return m })`; an open details popover for that message rebuilds.
- Pure helpers: `func reactorLabel(jid string, self bool, name string, known bool) string`, `func detailsMaxHeight(windowH int) int`.
- Screenshot actions: `m3-reactions` (details on `M3MsgReacted`), `m3-reactions-many` (`M3MsgReactedMany`, scrolled list).

- [ ] **Step 1: Failing tests:** `TestReactorLabel`, `TestDetailsMaxHeight`; display: `TestReactionPillBind` (counts, own alignment, recycled row without reactions hides, dark), `TestReactionEventUpdates` (add, replace, remove last → hidden, unknown message ignored, own echo after optimistic set → single entry), `TestReactionDetails` (groups, "You", 20 reactors scroll, closes on Escape, rebuilds on event).
- [ ] **Step 2:** Implement. **Step 3:** non-race GTK tests; screenshots `m3-reactions-{light,dark}.png`, `m3-reactions-many-light.png`. **Step 4:** Report. Controller commits `feat(ui): reaction pills and reactor list`.

---

### Task 10: UI — emoji tray, composer emoji button, reaction picker and quick react

**Depends on:** Task 0, Task 1, Task 2, C3. **Runs in parallel with:** Tasks 3–9, 11.

**Files:** create `internal/ui/gtk/emoji_tray.go`, `emoji_grid.go`, `emoji_state.go`, `emoji_button.go`, `emoji_reactpicker.go`, `emoji_icons.go`, `css/message-features-emoji.css`; tests `emoji_ui_test.go` (pure), `emoji_gtk_test.go`.

**Interfaces / behaviour** (React `EmojiPickerLazy.tsx` + `emojiPicker.css`, emoji-picker-react look):
```go
// emojiTray is the full picker: search row (34 px entry, radius 8, 36 px left padding with a search icon,
// placeholder "Search emoji") + skin-tone button; a virtualised gtk.ListView of emoji.Layout rows
// (sticky-looking 28 px category labels at 13 px, 40 px emoji rows, columns = width / 40);
// "No emoji found" empty state; a bottom category nav (24 px icons, active #00a884 with a 3 px underline,
// inactive #8696a0) that scrolls to emoji.CategoryRow and follows the scroll via emoji.CategoryAt.
type emojiTray struct{ /* unexported */ }
func newEmojiTray(h *Host, onPick func(seq string)) *emojiTray
func (t *emojiTray) Root() gtk.Widgetter
func (t *emojiTray) Reset() // clears search, scrolls to the top
// emoji_state.go: the shared emoji.State (recents + tone) per Host via h.Ext("m3.emoji"); loaded once off the main
// thread from <config dir>/emoji_state.json; every pick → State.Use → saved off-thread (coalesced 1 s).
func emojiState(h *Host) *emojiStateHolder
// emoji_button.go: composer accessory {ID: "emoji", Slot: ComposerLeft} replacing the decorative icon; toggles a
// popover above the composer (width = composer width ≤ 560 px, viewport 300 px); a pick inserts via
// h.ComposerInsert and closes the popover (React closes on pick).
// emoji_reactpicker.go: reaction picker popover anchored to the bubble — row of emoji.QuickReactions (the current own
// reaction highlighted) + "+" expanding to a 420 px emojiTray; pick → view.ToggleReaction(mine, picked).
func openReactionPicker(h *Host, anchor gtk.Widgetter, chat model.Chat, m model.Message)
```
- Reacting: optimistic `h.UpdateMessage` with `view.ApplyReaction`, then `MessageActions.React` off-thread; on error the previous `Reactions` pointer is restored (only if unchanged since) and a toast "Couldn't send reaction" shows. Without `MessageActions` the picker is not offered.
- Registrations: `registerMessageAction(MessageAction{ID: "react", Order: 30, Visible: view.CanReact, Activate: openReactionPicker})`; `registerBubblePart(BubblePartSpec{ID: "quickreact", Slot: SlotSide, New: …})` — the 🙂 hover button beside the bubble (left of own, right of received), opening the reaction picker.
- Skin tone button: a circle in the current tone; click expands the six tones inline; choice persisted; applies to toneable emojis in the grid, search results and quick picks of toneable emojis.
- Keyboard: arrow keys move in the grid, Enter picks, typing focuses search, Escape closes the popover.
- Pure helpers: `func trayColumns(width int) int` (min 6, max 12), `func reactionPickerChoice(mine, picked string) string`.
- Screenshot actions: `m3-emoji`, `m3-emoji-search` (query "heart"), `m3-emoji-tones` (tone row open), `m3-react` (quick bar on `M3MsgReacted`), `m3-react-full` (expanded).

- [ ] **Step 1: Failing tests:** `TestTrayColumns`, `TestReactionPickerChoice`, `TestEmojiStateLoadOnce` (temp config dir; corrupt file → defaults; save coalesced; 0600); display: `TestEmojiTrayOpenCost` (first open < 50 ms, ListView rows created ≪ emoji count), `TestEmojiSearch` (filters, empty state, clear restores), `TestEmojiNavFollowsScroll`, `TestSkinTone` (tone applied, persisted), `TestComposerEmojiInsert` (insert at caret, popover closes, recents updated), `TestQuickReact` (hover button visible on hover only; pick sends; same emoji removes), `TestReactRollback` (backend error restores previous set + toast; a newer event is not overwritten), `TestNoMessageActionsNoPicker`.
- [ ] **Step 2:** Implement. **Step 3:** non-race GTK tests; idle CPU after closing the tray < 0.3 s / 5 s; screenshots `m3-emoji-tray-{light,dark}.png`, `m3-emoji-search-light.png`, `m3-emoji-tones-light.png`, `m3-reaction-picker-{light,dark}.png`, `m3-reaction-picker-full-light.png`. **Step 4:** Report. Controller commits `feat(ui): emoji tray, reaction picker and quick react`.

---

### Task 11: UI — pinned banner, pin action, pin notice rows, link previews

**Depends on:** Task 0, Task 2, C3. **Runs in parallel with:** Tasks 3–10.

**Files:** create `internal/ui/gtk/pinbanner.go`, `pinbanner_state.go`, `pinbanner_actions.go`, `linkpreview_part.go`, `css/message-features-pins.css`, `css/message-features-linkpreview.css`; tests `pinbanner_test.go`, `pinbanner_gtk_test.go`, `linkpreview_test.go`, `linkpreview_gtk_test.go`.

**Interfaces / behaviour** (React `ChatDetail.tsx` banner, `LinkPreview.tsx`):
- `pinbanner_state.go`: per-Host cache `h.Ext("m3.pins")` of `[]model.PinnedMessage` per chat, loaded with `ListPinned` off-thread on chat open and on `EventPinsChanged` (`registerEventHandler`); `func pinnedIDs(h *Host, chatID string) map[string]bool`.
- `registerChatBanner(ChatBannerSpec{ID: "pins", New: newPinBanner})`: hidden without pins; pin icon (React path, `#1b9a58` / dark `#21c063`), `view.PinnedPreview` of the newest pin (1 line), count when > 1; click cycles newest-first (`pinCycle`) and `h.JumpToMessage`s each target (toast "Message not available" when not found).
- `registerMessageAction(MessageAction{ID: "pin", Order: 40, Visible: view.CanPin, Label "Pin"/"Unpin" by pinnedIDs})` → `MessageActions.PinMessage` off-thread; error toast "Couldn't pin message". (The label is computed when the menu opens; C3's `MessageAction.Label` is static — use two actions `pin`/`unpin` at Order 40 with complementary `Visible` instead.)
- `registerNotice(NoticeSpec{Kind: model.KindPinNotice, Text: view.PinNoticeText(m, m.FromMe, name), Activate: jump to m.ReplyToID})`.
- Link preview part `registerBubblePart(BubblePartSpec{ID: "linkpreview", Slot: SlotBelowText, New: newLinkPreviewPart})`: shown when `m.LinkPreview != nil`; card max 288 px, `black/10` (dark `black/25`), radius 8; image area fixed 160 px when `ThumbPath != "" || HasPoster`; title (2 lines, 14 px medium), description (2 lines, 12 px, 70 %), domain (10 px uppercase, 50 %); click / Enter opens the URL with the app's existing link opener. Lazy poster: bound ≥ 200 ms with `ThumbPath == "" && HasPoster` → `model.LinkPreviewer.LinkPreviewImagePath` off-thread (one request per message in flight; results cached in an LRU of 48 paths); success → `h.UpdateMessage` with a new `LinkPreview` pointer carrying `ThumbPath`.
- Pure helpers: `func previewDomain(rawURL string) string` (host without `www.`, "" on parse failure), `func pinCycle(pins []model.PinnedMessage, step int) (model.PinnedMessage, int)`, `func posterWanted(lp *model.LinkPreview) bool`.
- Screenshot actions: `m3-pins` (none needed; `--select M3GroupID`), `m3-linkpreview` (`--select` the chat holding `M3MsgLink`/`M3MsgLinkNoThumb`).

- [ ] **Step 1: Failing tests:** `TestPreviewDomain` (www, IDN, port, no scheme, garbage, 8 KiB URL), `TestPinCycle` (1, 3 pins, wrap), `TestPosterWanted`; display: `TestPinBanner` (hidden → shown on EventPinsChanged, count, cycles and jumps, chat switch reloads), `TestPinActionLabel` (pin vs unpin visible), `TestPinNoticeRow` (text "You pinned a message"/name, click jumps), `TestLinkPreviewPart` (title/description/domain, image area reserved, poster fetched once after 200 ms, row unbound before 200 ms → no fetch, fetch error leaves placeholder, click opens).
- [ ] **Step 2:** Implement. **Step 3:** non-race GTK tests; screenshots `m3-pins-{light,dark}.png`, `m3-linkpreview-{light,dark}.png`. **Step 4:** Report. Controller commits `feat(ui): pinned messages banner, pin notices and link previews`.

---

### Task 12: Integration, gallery and user verification guide

**Depends on:** Tasks 0–11 merged.

**Files:** create `internal/backend/actions_assert.go` (`var _ model.MessageActions = (*Backend)(nil)`), `docs/verification/m3-checklist.md`; fixes found during integration (in the owning task's files).

- [ ] **Step 1:** `go vet ./... && go test -race ./...` plus non-race `go test ./internal/ui/gtk/ ./cmd/`; coverage table (emoji, view, store, backend, fake, gtk pure helpers ≥ 95 %); idle CPU on a chat with pins, quotes, reactions and link previews < 0.3 s / 5 s; `--fake default` screenshots identical to M2.
- [ ] **Step 2:** Full gallery (light + dark) from `--fake m3`: every screenshot named in Tasks 7–11 plus those needing Task 6 fixtures — `m3-pin-notice-{light,dark}.png`, `m3-marked-unread-{light,dark}.png` (chat list with dot and count side by side), `m3-msginfo-direct-light.png`, `m3-mention-lid-light.png` (mention popup listing the LID member), `m3-group-ticks-light.png` (`M3MsgReceipts` after `SimulateReceipt` to all-read).
- [ ] **Step 3:** Check every Review Focus item and record evidence (test name + result).
- [ ] **Step 4:** Write `docs/verification/m3-checklist.md` — steps for the user with a real account and expected results: reply (incl. to a very old message), jump to quoted/pinned message, react/unreact (and from the phone), pin/unpin (banner, "pinned a message" row on both devices), delete for me (gone on the phone too), delete for everyone (own, as group admin on others' messages, after 60 h refused), message info in a group and a direct chat, group ticks blue only after everyone read, emoji tray (search, tones, recents after restart), link previews with posters, `@` mention of a member without a phone number, a chat marked unread on the phone shows a dot, history after re-pairing shows old reactions, poll votes and receipts.
- [ ] **Step 5:** Report. Controller commits `docs: milestone 3 verification checklist` (and `chore(backend): assert MessageActions` with Step 1).

---

## Appendix A — React references per task

| Task | React (`git show 6709253:frontend/src/...`) |
|---|---|
| 7 | `components/chat/MessageMenu.tsx` (menu look, positioning), WhatsApp Web for delete/info |
| 8 | `components/chat/QuotedMessage.tsx`, `ChatInput.tsx` (`renderReplyPreview`), `screens/ChatDetail.tsx` (`handleQuotedClick`, Escape chain) |
| 9 | `components/chat/Reactions.tsx`, `MessageItem.tsx` (pill placement, `mb-3` reserve) |
| 10 | `components/chat/EmojiPickerLazy.tsx`, `emojiPicker.css`, `MessageItem.tsx` (hover 🙂, `sendReaction` toggle), `ChatInput.tsx` (emoji button, picker above input) |
| 11 | `screens/ChatDetail.tsx` (pinned banner, cycling), `components/chat/LinkPreview.tsx` |

## Appendix B — fixtures used by screenshots

C2: `M3DirectID`, `M3GroupID`, `M3MsgQuoteTarget`, `M3MsgReply`, `M3MsgReplyMissing`, `M3MsgReacted`, `M3MsgReactedMany`, `M3MsgLink`, `M3MsgLinkNoThumb`, `M3MsgPinnedA`, `M3MsgPinnedB`, `M3MsgOwnRecent`, `M3MsgOwnOld`, `M3MsgReceipts`. Task 6: `M3MsgPinNotice`, `M3MarkedUnreadID`, `M3LIDMemberJID`, `M3MsgReceiptsDirect`, `M3MsgOwnOtherGroup`.
