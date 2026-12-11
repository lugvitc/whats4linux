# GTK Rewrite — Milestone 2: Core messaging — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Day-to-day text messaging works on the real backend: reliable login/logout, live chat list (pin/archive/mute, archived view, persisted unread), chat view with live edits/deletes/typing/ticks/read receipts, composer with @mention autocomplete, native notifications, tray, and a lighter renderer.

**Architecture:** Backend work happens behind a new `waClient` seam (interface over the whatsmeow client) so network paths are unit-testable. UI work consumes the typed events the backend already publishes (`EventChatUpdate`, `EventMessageUpdate`, `EventMessageDeleted`, `EventTyping`, `EventHistorySync`, `EventPictureUpdate`). UI tasks touch disjoint files and run in parallel with backend tasks.

**Tech Stack:** as M1 (Go 1.26.5, gotk4 v0.3.1, whatsmeow, sqlite); GNotification via GtkApplication for notifications.

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved). M1 ledger with deferred items: `.superpowers/archive/m1/progress.md`.

## Global Constraints

- All M1 Global Constraints still apply (`docs/plans/2026-12-11-gtk-rewrite-m1-foundation.md`): one module, gotk4 v0.3.1/GTK ≥ 4.14, no Wails/WebKit/HTML/base64, GTK main thread only for GTK, backend I/O never on the main thread, no AI attribution, no schema change without asking the user.
- Ruling R5 (M1 final review): `internal/backend`, `cmd`, `internal/settings`, `shared/socket` reach ≥ 95% statement coverage in this milestone (user's global rule); GTK widget code stays covered by display smoke tests.
- React parity rule: where a spec line and the current React UI differ, React wins; where React only stubs a feature, it must actually work (user decision 1A).
- Closing the main window quits the app (matches the old app — `HideWindowOnClose` was never set).
- The real binary may be run only to reach the QR page; never pair an account. End-to-end checks with a paired account are done by the user at the milestone checkpoint.

## Review Focus

1. Network drops mid-session (Wi-Fi off/on, laptop resume) — status shows "Connecting…", messages sent meanwhile end Failed or Sent, UI recovers without restart; Task 2 test `TestReconnectAfterDisconnect`.
2. Logging out and in again in one process — no stale chats/messages/avatars from the previous account, fresh QR; Task 2 test `TestLogoutWipesAndRestartsQR`.
3. A busy group (many messages/sec, typing from several members) — timeline stays ordered, typing indicator names the right people and expires; Task 4 tests `TestTypingExpiry`, `TestBurstOrdering`.
4. Notifications while the app is focused on another chat, for muted/archived chats, and for own messages from another device — only the right ones notify; Task 6 test `TestNotifyRules`.
5. `@` autocomplete with names containing emoji/non-Latin text and members without push names — correct JID inserted, no crash; Task 5 test `TestMentionCandidates`.

---

## Waves

| Wave | Tasks (parallel within wave; worktrees for UI tasks) |
|---|---|
| A | Task 1 (backend seam + coverage) ‖ Task 3 (chat list UI) ‖ Task 4 (chat view UI) ‖ Task 5 (composer UI) |
| B | Task 2 (login/session lifecycle, backend + login view) |
| C | Task 6 (notifications, tray, renderer) ‖ Task 7 (ordering + leftovers, backend) |
| D | Task 8 (integration, checkpoint, user verification guide) |

---

### Task 1: whatsmeow client seam and backend coverage ≥ 95%

**Files:** Create `internal/backend/client.go` (interface `waClient` with exactly the `*whatsmeow.Client` methods the backend calls, plus an adapter), `internal/backend/fakeclient_test.go`; modify backend files to call through `b.wa waClient`; tests across `internal/backend`, `cmd`, `internal/settings`, `shared/socket`.

**Interfaces:** Produces `type waClient interface{ ... }` (method set = whatever the backend uses; list it in the report) and `newBackendWithClient(opts Options, c waClient) (*Backend, error)` for tests. No behaviour change.

- [ ] **Step 1:** Introduce the seam (mechanical); `go test -race ./...` stays green.
- [ ] **Step 2:** Add tests for previously uncovered paths: `FetchMessages` (local page, short page → on-demand history request/response/timeout/ctx cancel), `Logout`, send paths, group/community fetches, receipts, contacts, avatars, calls glue. `cmd` (flag parsing, real/fake startup error paths), `settings`, `shared/socket` likewise.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/ ./cmd/ ./internal/settings/ ./shared/socket/` → each ≥ 95%.
- [ ] **Step 4: Commit** `test(backend): whatsmeow client seam and full coverage`

### Task 2: Login and session lifecycle

**Files:** `internal/backend/auth.go`, `backend.go`, `datadir.go`; `internal/model/model.go` (append LoginStatus values); `internal/ui/gtk/login.go`, `app.go` (status routing only); fake updated.

**Interfaces:**
- `model.LoginStatus` append: `LoginConnecting = "connecting"`, `LoginConnected = "connected"`, `LoginDisconnected = "disconnected"`, `LoginError = "error"` (keep existing values).
- Backend: a paired device is treated as logged in immediately (UI goes to the main page with local chats) while connecting in the background with exponential backoff (1 s → 60 s cap, reset on success); publishes `EventStatus` Connecting/Connected/Disconnected. QR flow: on QR timeout publish `LoginTimeout`; `Login` called again restarts a fresh QR flow. `Logout(ctx)`: unlink (best effort if offline), stop client, close store, delete `session.db*`, `data.db*` and the cache dir contents (never follow symlinks), reopen empty store + new client, publish `EventLoggedOut` → UI shows QR.
- UI: login page — spinner only while waiting for a QR; terminal states (timeout, error) show a message + "Try again" button calling `Login`; main window header shows a slim "Connecting…"/"Waiting for network" banner on Connecting/Disconnected (React has none — this is the WhatsApp Web behaviour the app promises; mark as React-gap ruling in report).

- [ ] **Step 1: Failing tests** (fake waClient): `TestPairedOfflineStartShowsLocalChats`, `TestReconnectAfterDisconnect` (backoff sequence, reset), `TestQRTimeoutThenRetry`, `TestLogoutWipesAndRestartsQR` (files removed, new store empty, QR flow starts, no old chats from ListChats), `TestLogoutWhileOffline`.
- [ ] **Step 2:** Implement backend + fake; UI login view states + banner.
- [ ] **Step 3:** `go test -race ./...`; backend coverage ≥ 95%; screenshots `m2-login-timeout-{light,dark}.png`, `m2-connecting-banner-light.png` (fake scenario flags added to `fake` to simulate: `--scenario login-timeout`, `--scenario offline`).
- [ ] **Step 4: Commit** `feat: reliable login, reconnect and full logout`

### Task 3: Chat list — live updates, actions, archived view, unread seeding

**Files:** `internal/ui/gtk/sidebar.go`, `chatrow.go`, `chatlist.go`, `css/sidebar.css`; new `internal/ui/gtk/chatmenu.go`; `internal/view/chats.go` (pure helpers). (Unread seeding from history sync is backend work → Task 7, to avoid colliding with Task 1.)

**Interfaces:** Consumes `EventChatUpdate` (Chat with new pin/archive/mute/name/unread), `EventPictureUpdate` (JID → re-request avatar), backend `ToggleChatPin/ToggleChatArchive/ToggleChatMute(ctx, chatID, bool)`; produces `view.ApplyChatUpdate(chats []model.Chat, c model.Chat) []model.Chat`.

- [ ] **Step 1: Failing tests:** `TestApplyChatUpdate` (pin moves to top, archive hides from main list and shows in archived list, mute flag, name change, unread), `TestArchivedListSort`.
- [ ] **Step 2:** Implement: row context menu (right-click and keyboard Menu key / Shift+F10): Pin/Unpin, Archive/Unarchive, Mute (8 hours, 1 week, Always)/Unmute — all backend calls off-thread, optimistic UI with rollback on error; "Archived" entry at the top of the list (React: `ChatScreen.tsx` archived button) opening the archived chat list with back navigation; avatar refresh on `EventPictureUpdate`.
- [ ] **Step 3:** `go test -race ./internal/view/...`, non-race `go test ./internal/ui/gtk/`; screenshots `m2-chatmenu-light.png`, `m2-archived-dark.png`.
- [ ] **Step 4: Commit** `feat(ui): live chat list with pin, archive, mute and archived view`

### Task 4: Chat view — edits, deletes, typing, read receipts, history progress, mentions, links

**Files:** `internal/ui/gtk/chatview.go`, `chatctl.go`, `bubble.go`, `richtext.go`, `css/chat.css`; `internal/view/typing.go` (new, pure); `internal/view/richtext.go` (mention display names hook).

**Interfaces:** Consumes `EventMessageUpdate` (edited Message), `EventMessageDeleted` (ChatID, MessageIDs), `EventTyping` (ChatID, SenderID, Typing), `EventHistorySync` (Progress), backend `MarkRead(ctx, chatID, ids)`, `Contact(ctx, jid)`; produces `view.TypingState` with `Apply(ev, now) / Text(names func(jid) string, now) string` (expires after 6 s without refresh; "typing…" for direct, "Alice is typing…", "Alice and Bob are typing…", "3 people are typing…" for groups) and `view.RichTextWithNames(text, ents, name func(jid string) (string, bool))` (mention spans show "@Name" when known, else "@digits").

- [ ] **Step 1: Failing tests:** `TestTypingExpiry`, `TestTypingText`, `TestBurstOrdering` (100 incoming messages with same-second timestamps arrive out of order → timeline order by (ts, id) matches store paging order), `TestRichTextWithNames` (offsets adjusted correctly when names differ in length, multi-byte names), controller tests for edit/delete events and MarkRead batching (IDs of messages visible while window focused; debounced 500 ms; only unread incoming).
- [ ] **Step 2:** Implement: header subtitle shows typing text (React shows none for presence — WhatsApp Web shows it; React-gap ruling); history-sync progress row at the top while `EventHistorySync` progress < 100; on `EventChatListRefresh` the open chat re-fetches its newest page and merges (fixes dropped-event gap); links keyboard-activatable (focusable link spans or a "Open link" key path); mentions show names.
- [ ] **Step 3:** tests as above + non-race GTK tests; screenshots `m2-typing-group-light.png`, `m2-edited-deleted-dark.png`.
- [ ] **Step 4: Commit** `feat(ui): live edits, deletes, typing, read receipts and named mentions`

### Task 5: Composer — @mention autocomplete and presence

**Files:** `internal/ui/gtk/composer.go`, new `internal/ui/gtk/mentionpopup.go`, `css/chat.css` (composer section only — coordinate by appending a clearly delimited block); `internal/view/mentions.go` (new, pure).

**Interfaces:** Consumes backend `GroupInfo(ctx, groupJID)` (participants with JIDs + names), `SendChatPresence(ctx, chatID, state, media)`; produces `view.MentionCandidates(members []view.Member, query string, limit int) []view.Member` (case-insensitive prefix on any word of the name, then substring; then number match; stable; limit 8) and `view.InsertMention(text string, cursor int, member view.Member) (newText string, newCursor int)` (replaces the `@query` token with `@<digits> `).

- [ ] **Step 1: Failing tests:** `TestMentionCandidates` (emoji/Devanagari/Turkish names, no push name → number, self excluded), `TestInsertMention` (cursor in middle, multi-byte before cursor).
- [ ] **Step 2:** Implement popup (GtkPopover anchored at the caret, Up/Down/Enter/Tab/Escape), group members loaded once per open chat off-thread; presence: send `composing` on first keystroke, `paused` after 3 s idle or on send/chat switch (throttled).
- [ ] **Step 3:** tests + screenshot `m2-mention-popup-light.png`.
- [ ] **Step 4: Commit** `feat(ui): mention autocomplete and typing presence`

### Task 6: Native notifications, tray, renderer and memory

**Files:** `internal/backend/notifications.go` (rules), `internal/ui/gtk/app.go` (GNotification wiring), `internal/ui/gtk/portal.go` (no-autostart session bus + sender filter), `shared/socket` + `internal/backend` `StartTray` race, `cmd` renderer selection.

**Interfaces:** Backend publishes `EventNotify{ChatID, MessageID, Title, Body}` (new EventType appended) instead of calling beeep directly; UI sends it as a `GNotification` (default action `app.open-chat` with the chat ID → presents the window and opens the chat). Rules (pure `notifyRule(msg, chat, focused, activeChat) bool`): not own, not archived, not muted (MutedUntil in future), not when the window is focused AND the chat is open, not history, settings toggle on.

- [ ] **Step 1: Failing tests:** `TestNotifyRules` (table), `TestStartTrayNoRace` (listener ready before helper starts), portal test with no session bus does not spawn dbus-launch.
- [ ] **Step 2:** Implement; remove beeep if no longer used.
- [ ] **Step 3: Renderer/memory:** measure RSS (main process) idle on a chat for GSK renderers `ngl`, `gl`, `vulkan`, `cairo` (fake mode, 30 s); pick the default with the best RSS that renders correctly (screenshot each) — apply it only when `GSK_RENDERER` is unset; record numbers in the report and README.
- [ ] **Step 4: Commit** `feat: native notifications, tray hardening and lighter rendering`

### Task 7: Ordering, timestamps and M1 leftovers (backend)

**Files:** `internal/backend/*`, `internal/store/*` (no DDL).

- [ ] **Step 1:** Sent messages use the server timestamp from the send response (update the stored ts after ack).
- [ ] **Step 2 (only if the user approves millisecond timestamps — ask the controller):** store `messages.ts` in milliseconds end-to-end (store, cursor, backend conversion from whatsmeow times, fake); DDL unchanged; tests for same-second ordering.
- [ ] **Step 3:** M1 leftovers: orphan history edit must not bump chat preview/order when older than the chat's last activity; `sameAuthor` accepts edits from the peer in direct chats when the stored sender is PN and the edit arrives as an unmapped LID; refresh-storm guard (pending refresh coalesced with a minimum 500 ms interval); socket last-resort path not predictable (`/tmp/whats4linux-<uid>-<random>` created exclusively, or refuse); `app_settings.json`/`custom.css` written 0600.
- [ ] **Step 3b:** History-sync unread seeding: `Conversation.UnreadCount` → `chats.unread_count` (only when the chat isn't archived/muted-forever per WhatsApp semantics: archived chats keep their count but are not shown in the main list); test `TestHistorySeedsUnread`.
- [ ] **Step 4:** Tests per item; `go test -race ./...`; commit `fix(backend): server timestamps and M1 leftovers`.

### Task 8: Integration, checkpoint and user verification guide

**Files:** any fixes; `README.md` (run/verify section; remove stale Wails text), `docs/verification/m2-checklist.md` (new).

- [ ] **Step 1:** Full `go vet ./... && go test -race ./...` + non-race GTK tests; idle CPU (QR page, chat page) < 0.3 s / 5 s; RSS recorded.
- [ ] **Step 2:** Screenshot gallery for the checkpoint (light + dark): chat list with archived entry, chat menu, typing, edited/deleted, mention popup, connecting banner, login timeout.
- [ ] **Step 3:** Write `docs/verification/m2-checklist.md`: the steps the user performs with a real account (pair, receive/send, edits/deletes from phone, typing, notifications, logout/login, offline/online) with expected results.
- [ ] **Step 4: Commit** `docs: milestone 2 verification checklist`
