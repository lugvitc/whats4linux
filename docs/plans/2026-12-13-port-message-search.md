# Port: in-chat message search with sender and date filters (master #134)

Source: `origin/master` b7f619b "feat: add message search with sender and
date filters (#134)". Target: `experimental-native` at f992125 (gotk4 v0.4.1,
GTK 4.22, store schema v6). Plan only; nothing implemented yet.

Legend: (V) = verified by reading the file at the cited line on f992125 or
in `git show b7f619b`.

## 1. Behaviour of #134 as users see it

Entry and layout
- A magnifier button in the chat header ("Search messages") toggles a right
  side panel (360 px) titled "Search messages" with a close button. Opening
  search closes chat info and the other way round (V ChatDetail.tsx diff
  `onSearchClick`/`onInfoClick`). The search field gets focus on open;
  Escape in it closes the panel (V ChatSearch.tsx `onKeyDown`).
- Row above the field: a calendar button ("Choose date range") and a person
  button ("Filter by sender", green while a sender is set). The field has a
  clear (x) button while non-empty.
- Active filters show as chips under the field: "From <name>" (click reopens
  the picker, x clears) and a date chip "<from> – <through>" / "From <d>" /
  "Through <d>" (click reopens calendar, x clears).

What is searched (V internal/store/search.go)
- Only locally stored messages of the open chat; no server search.
- Term is trimmed and Unicode case-folded (`cases.Fold`); match is a plain
  substring on the *visible* text (old store kept HTML markup, so tags and
  link hrefs are stripped first; `hello-world.example` inside an `<a href>`
  must not match). Media captions are message text, so they match.
- Empty term + any filter = list every message matching the filters (media
  without text show "Media message").
- No term and no filter = no query, empty list, no "No messages found".
- Sender "me" = `is_from_me = 1` (stable even if the own JID changed);
  another sender = `is_from_me = 0 AND sender_jid IN (sender + aliases)`.
- Date range: local calendar days, `[from 00:00, through+1 day 00:00)`; open
  ended on either side. `from > through` (or negative stamps) = no results
  (UI shows nothing).
- Newest first (`timestamp DESC, id DESC`), capped at 100; at exactly 100 a
  footer says "Showing the first 100 results. Narrow your search to find
  more."
- 300 ms debounce; a newer query cancels the previous one (backend context
  cancel + generation counter in api/search.go; UI `cancelled` flag).
- Snippet: whole visible text if <= 240 runes, else a 240-rune window
  starting 60 runes before the match with "…" on cut sides; offsets are
  rune-based and survive case folding that changes length (Ⱥ, K, İ).

Sender picker (V SenderPicker.tsx, api/search.go)
- "Messages from" popover with its own "Search people" field (matches label
  case-insensitively or the raw JID), "Anyone" row (only when the people
  query is empty), "You" row, then senders with avatar/initial, check mark
  on the selected one; 40 rows max, "Search to find more people" below;
  "No people found" when empty; Escape closes only the popover.
- Sender list = distinct authors in the chat's stored history, most recent
  activity first, own messages as "me".
- Aliases: every stored sender is canonicalised (device suffix dropped,
  LID -> PN when whatsmeow knows the mapping); list entries are deduped by
  canonical JID, and a search for a canonical sender also matches every
  stored raw JID that canonicalises to it (`12345:7@s…`, `98765@lid`).
- Labels: contact full name > push name > short; unknown LID = "Unknown
  contact"; else formatted phone.

Date range calendar (V DateRangeCalendar.tsx)
- Two toggles "From" / "Through" showing the chosen dates ("Any date").
  Picking a start moves to "end" mode and clears an end earlier than it;
  picking the end closes the popover. Future days disabled, next-month
  disabled at the current month, days before start disabled in end mode.
  Range days tinted, today outlined, "Clear dates" and "Done".

Results and jump (V ChatDetail.tsx `handleSearchSelect`, message_window.go)
- Each result: localized date-time + snippet (3 lines). Click loads a
  *window* of local history around the hit (25 older + hit + 25 newer) in
  place of the timeline, scrolls it centred, highlights 1.8 s.
- The window pages both ways: older with the normal cursor (which may ask
  the phone for history), newer with a new after-cursor page (50). Paging
  starts only after the user scrolls (no auto-load from the initial
  position). `has_older` is also true when nothing older is stored (so the
  phone can be asked).
- While in a window: live messages for messages not loaded are ignored, the
  list does not follow the bottom, the "scroll down" button becomes "Return
  to latest messages" and reloads the newest page; sending first returns to
  latest (draft restored if that fails); the composer is disabled while a
  jump is loading. Errors: "Search failed. Try again." / "Could not open
  that message."
- Store fixes shipped with it: cursor `(timestamp, id) < (?, ?)`; a
  zero-timestamp cursor with an ID now pages (old code treated ts 0 as
  "latest").

Edge cases the old tests pin (V search_test.go, message_window_test.go,
api/search_test.go)
- `TestSearchMessagesFiltersVisibleTextChatAndDate`: other chat excluded;
  markup decoded (`&amp;`); hidden link URL not matched; date-only list
  includes media; "me" filter; through-only filter; sender order by recency.
- `TestSearchSnippetUsesUnicodeCharacterOffsets`, `TestVisibleMessageText
  SeparatesListItems`, `TestSearchMessagesIncludesSenderAliases`,
  `TestCanonicalSearchSenderRemovesDeviceSuffix`.
- `TestMessagesAfterUsesTimestampAndIDCursor` (ties in one second),
  `TestMessageWindowLoadsTargetWithoutPagingFromLatest` (200 rows in one
  second, window 75..125), `TestMessageWindowAtZeroTimestampKeepsOlderPaging`.

## 2. Gap table (native f992125)

| Behaviour | Native today | Evidence |
|---|---|---|
| Chat-list search | Present, different feature: filters chats by *name* only, case-insensitive (`strings.ToLower`), archived matches appended and tagged | V internal/view/chats.go:30-44, internal/ui/gtk/chatlist.go:303-325, sidebar.go:344-368 |
| Search field a11y (SearchBox role, name) | Present, reusable | V a11y_nav.go:44-55 `newSearchText`/`setSearchHint` |
| Message text search (store/backend/model) | **Missing**: no search API in model/backend/store/fake | V grep `SearchMessages\|MessageSearch` = none; model/backend.go:21-28 has only FetchMessages/SendText |
| FTS index | **None**; no `sqlite_fts5` build tag | V store/schema.go (no FTS), package.nix/flake (no tag) |
| Plain text storage | Better than master: `messages.text` is plain text, markup in `message_entities`; no HTML stripping needed | V schema.go:21-31, store/messages.go:88 `replaceEntities`, convert.go:325-348 (captions in text) |
| Sender canonical form | Mostly done at write: `canon()` = LID->PN + ToNonAD; later-known LIDs rewritten by `RewriteSender` | V backend/canonical.go:24-35, convert.go:192, store/sender.go:15-53 |
| Sender list / aliases API | **Missing** | V no distinct-sender query in store |
| Contact names off main thread | Present: `model.ContactNamer`, backend `displayName` | V model/contactnamer.go:10, backend/messages.go:94 |
| Header button slot | Present: `registerHeaderAction` (call 10, info 20) | V headerslots.go:15-22, chatinfo.go:37, call_hooks.go:30 |
| Side panel (one at a time, Escape, width) | Present | V sidepanel.go:12-17, :68 |
| Popovers without ghost grabs | Present: `showPopover`/`guardPopover` | V popover_guard.go:56, :79 |
| Date picker | **Missing** (no GtkCalendar used; binding exists) | V grep calendar in ui/gtk; gotk4 gtk.go:33237 `NewCalendar` |
| Jump to message + highlight | Present but **pages older from latest only**, 20 pages x 50 = 1000 msgs max | V chatctl.go:17, :31, :909-952; host.go:180-199; chatview.go:35 (1.5 s), :538-562 |
| Window around a message | **Missing** (no MessagesAround / after-cursor query) | V store/messages.go:395-459 before-cursor only |
| Paging newer / detached timeline | **Missing**: controller assumes the newest page is loaded; `refresh`/`mergeNewest` restart from newest; live messages always appended | V chatctl.go:253-297, :299-325, :713-786 |
| "Return to latest" button | **Missing** (no scroll-down button at all) | V grep in chatview*.go |
| Close overlaid panel before jump | Present | V lightbox_goto.go:25-36 |
| Ctrl+F | **Missing** (no binding conflicts) | V grep `<Control>f` none |
| i18n of new strings | Required: literal msgids, lint test | V i18n/catalog_lint_test.go:21-31 |

## 3. Design for native

### 3.1 Model (new file internal/model/capabilities_search.go)

```go
type SearchQuery struct {
    ChatID string
    Term   string    // trimmed by the backend; "" = filters only
    Sender string    // "" anyone, SenderSelf ("me"), else canonical JID
    From   time.Time // zero = open; inclusive
    Before time.Time // zero = open; exclusive
    Limit  int       // clamped 1..MaxSearchResults (100)
}
const SenderSelf = "me"; const MaxSearchResults = 100
type SearchSender struct { JID, Name string; Self bool }

// MessageSearcher: disk I/O only, never on the GTK main thread.
type MessageSearcher interface {
    SearchMessages(ctx context.Context, q SearchQuery) ([]Message, error) // newest first
    SearchSenders(ctx context.Context, chatID string) ([]SearchSender, error)
}
// MessageWindower: history around a message and after a cursor.
type MessageWindower interface {
    MessagesAround(ctx context.Context, chatID, id string, radius int) (msgs []Message, hasOlder, hasNewer bool, err error)
    MessagesAfter(ctx context.Context, chatID string, limit int, after Cursor) (msgs []Message, hasNewer bool, err error)
}
```
Two capabilities because the window is useful without search (quote, pin,
starred jumps past 1000 messages; see task 9). Results are full
`model.Message`s (entities, SenderName filled) so the UI builds snippets and
labels with existing view helpers; the store does not build snippets.

### 3.2 Store (new internal/store/msgsearch.go, internal/store/window.go)

- `SearchMessages(ctx, chatJID, term string, senders []string, self bool,
  from, before int64, limit int) ([]model.Message, error)`.
  LIKE vs FTS: **no FTS**. Schema v7 + FTS5 needs a cgo build tag across
  nix/AppImage/CI (CI is on hold), triggers on insert/edit/delete/merge and
  a backfill; search is scoped to one chat and served by `messages_cursor`
  (chat_jid, ts DESC, id DESC). SQLite `LIKE` folds ASCII only, so match in
  Go like master: SQL selects `id, text` of the chat with
  `visibleRow`, `deleted = 0`, `kind <> KindPinNotice`, `text <> ''` (only
  when term != ""), sender/self and ts bounds, ordered `ts DESC, seq DESC,
  id DESC`; rows are folded with `cases.Fold()` and matched with
  `strings.Contains`, checking `ctx.Err()` per row and stopping at limit;
  then one `SELECT messageCols ... id IN (...)` + `loadEntities` for the
  hits. Term > 256 runes is rejected (UI caps too).
- `MessageSenders(chatJID string) ([]string, error)`: `CASE WHEN from_me
  THEN 'me' ELSE sender_jid END`, visible, non-notice rows, grouped, ordered
  by `MAX(ts) DESC`.
- `MessagesAfter(chatJID string, limit int, after model.Cursor)`: mirror of
  `beforeClause` (`afterClause`, same seq semantics), ascending, limit+1 to
  report hasNewer, clamped 1..200, visible rows only.
- `MessagesAround(chatJID, id string, radius int)`: `Message(id)` (ErrNotFound
  passes through; a hidden target is ErrNotFound), `Messages(radius+1,
  &CursorOf(target))` for older, `MessagesAfter(radius, ...)`; hasOlder =
  older page full or empty (phone may have more, master rule); radius clamped
  1..50, default 25.

### 3.3 Backend (internal/backend/actions_search.go)

- `SearchMessages`: `b.op(ctx)`, `actionChat` validation, `Sender` -> alias
  set: list stored senders, keep those whose `b.canon(parseJID(x))` equals
  the requested canonical JID (covers LIDs stored before the mapping was
  learnt and any legacy device-suffixed rows); `fillSenderNames`, no
  `enrich` (results only need text/kind/filename).
- `SearchSenders`: stored senders -> canonical, dedup keeping first (most
  recent), names via `displayName`; "me" first-class (`Self: true`).
- `MessagesAround` / `MessagesAfter`: store calls + `fillSenderNames` +
  `enrich` (media, reactions, previews) exactly like FetchMessages; no phone
  request for newer pages (local history is always the newest part).
- Privacy: never log term, text or snippets; errors are returned with chat
  JID only (`b.log.Warnf("search %s: %v", chat, err)` where err comes from
  SQL, which does not echo bound args).

### 3.4 Fake (internal/fake/search.go)

Same semantics over `b.msgs` (fake.go:67, sorted by At, ID): fold match,
filters, newest first, aliases via a test map; `FailSearch` switch.

### 3.5 View (internal/view/search.go)

- `SearchSnippet(text, term string, max int) string` (rune-safe port of
  `searchSnippet`, one line via `cleanLine`); `SearchResultText(m)` = text
  or `kindSnippet` placeholder; `DayBounds(from, through civil date,
  loc) (time.Time, time.Time)` using `time.Date(y, m, d+1, 0,0,0,0, loc)`
  (DST safe); `DateRangeLabel(from, through)` ("From x", "Through y",
  "x – y"); `FilterSenders(list, query, max=40)`.

### 3.6 Timeline: detached window in chatController (chatctl.go)

New state: `hasNewer, loadingNewer bool` (detached == hasNewer) and a new
`rowUpdate` `updWindow` (no follow, `settled=false` until `reveal`).
- `showWindow(id, done)`: end jump, `k.window++` (drops in-flight older
  pages), fetch `MessagesAround`; on result replace `k.msgs`, set
  `hasMore=hasOlder`, `hasNewer`, `publish(updWindow)`, `reveal("m_"+id)`.
- `loadNewer()`: after-cursor of last msg, `MergeNewer` (new view helper
  or `MergeMessages`), clears detached when `!hasNewer`. ChatView.scrolled
  calls `maybeLoadNewer` near the bottom (only after a user scroll: the
  `settled` gate already exists).
- `apply(EventNewMessage)` while detached: do not append; `markUnread(id)`
  for incoming so the receipt goes out when the row is later shown.
- `refresh()` while detached: set `refreshAgain`, run it on return.
- `returnToLatest()`: `k.window++`, `loaded=false`, refetch newest page via
  the `firstPage` path; guard `seedUnread` with `!k.seeded` (chatctl.go:538
  re-seeds today and would mark already-read rows unread).
- Send while detached: `sendWith` calls `returnToLatest` first; the echo
  (`updSent`) lands after the new first page (firstPage merges live msgs).
- A floating "Return to latest messages" button over the timeline, visible
  while detached or more than a screen from the bottom (tooltip + a11y name).

### 3.7 UI widgets (internal/ui/gtk/msgsearch*.go)

- Header action `{ID: "search", Order: 15, Icon: iconSearch, Tooltip:
  "Search messages"}`, hidden for status@broadcast. Shortcut `<Control>f`
  opens/focuses it when a chat is open. Toggle: same action closes it.
- SidePanel `{ID: "message-search", Title: "Search messages", Width: 360}`
  body: filter row (calendar `gtk.MenuButton`/Button + sender Button, each
  with tooltip + `settingsA11yLabelC`), field = `newSearchText()` +
  `setSearchHint("Search in chat")`, max length 256, clear button; chips
  (`gtk.Box` of buttons, each with "Clear sender filter"/"Clear date
  filter"); status label ("Searching…", "No messages found", "Search failed.
  Try again.", cap footer); results `gtk.ListBox` with
  `atActivatableListBox` (a11y_nav.go:64), rows = time label
  (`view.ChatTimeLabel` + `MessageTime`) + 3-line snippet; activation ->
  close overlaid panel (like lightbox_goto.go:29) -> `showWindow`; failure
  toast "Could not open that message".
- Debounce: `schedule(300ms)`; each query gets a `context.WithCancel`,
  previous cancelled; stale generations dropped in the Post callback.
  Panel `OnClose` cancels and stops timers; chat switch closes the panel
  (side panel host already does).
- Sender picker: `guardPopover(gtk.NewPopover())` + `showPopover`, its own
  `newSearchText` ("Search people"), ListBox (`atActivatableListBox`) rows
  Anyone / You / senders with `avatar` widget, check icon with a11y
  "Selected"; Escape handled by the popover (closes only it).
- Date popover: From/Through `gtk.ToggleButton` group + `gtk.Calendar`
  (no range mode: `MarkDay` the in-range days of the shown month, re-mark on
  `prev/next-month`; a future day or one before From in Through mode is
  ignored with a beep-free no-op and the toggle stays), "Clear dates",
  "Done".
- Accessibility: search box role, every icon button named, result rows
  expose "time, snippet" via the label; status changes are announced with
  `gtk_accessible_announce` through a small cgo helper (gotk4 v0.4.1 has no
  binding; settings_a11y.go:37 shows the cgo pattern). Keyboard: Tab order
  field -> filters -> results; Down from the field focuses the first result;
  Enter activates; Escape closes popover, then panel.
- Strings: all literal msgids through `i18n.T/Tf/N`.

## 4. Tasks (TDD: test first, red, then code; each a commit)

1. Store search. Files: store/msgsearch.go, store/msgsearch_test.go. Tests:
   `TestSearchMessagesFoldsUnicode` (Ⱥ/K/İ, ß), `TestSearchMessagesChatAndDate
   Bounds` (from inclusive, before exclusive, through-only, from-only),
   `TestSearchMessagesSelfAndSenders` (me, alias list), `TestSearchMessages
   SkipsHiddenDeletedNotices`, `TestSearchMessagesEmptyTermListsMedia`,
   `TestSearchMessagesNoQueryNoRows`, `TestSearchMessagesInvalidRange`,
   `TestSearchMessagesLimitAndOrder` (ties by seq), `TestSearchMessages
   Cancelled`, `TestSearchMessagesLongTerm` (257 runes rejected),
   `TestSearchMessagesLikeMetachars` (`%`, `_`, `\` literal),
   `TestMessageSendersOrderAndSelf`.
2. Store window. Files: store/window.go, store/window_test.go. Tests:
   `TestMessagesAfterCursorTiesAndSeq`, `TestMessagesAfterHidesHidden`,
   `TestMessagesAroundCentresTarget` (200 rows in one second),
   `TestMessagesAroundEdges` (first/last/zero ts), `TestMessagesAround
   MissingOrHidden` (ErrNotFound), `TestMessagesAroundRadiusClamp`.
3. Model + view helpers. Files: model/capabilities_search.go,
   view/search.go(+_test). Tests: `TestSearchSnippetUnicodeOffsets`,
   `TestSearchSnippetShortAndEllipsis`, `TestDayBoundsDST`,
   `TestDateRangeLabel`, `TestFilterSendersCap`.
4. Backend. Files: backend/actions_search.go(+_test). Tests:
   `TestSearchMessagesSenderAliases` (LID + PN + device rows),
   `TestSearchSendersCanonicalDedup`, `TestSearchInvalidChat`,
   `TestMessagesAroundEnriched`, `TestSearchClosedBackend`,
   `TestSearchNoTextInLogs` (captured logger never contains term/text).
5. Fake. Files: fake/search.go(+_test): parity tests reusing task-1 tables.
6. Controller window. Files: ui/gtk/chatctl.go, chatctl_window_test.go
   (recorder surface, no GTK). Tests: `TestShowWindowReplacesTimeline`,
   `TestWindowDropsStaleOlderPage`, `TestLoadNewerClearsDetached`,
   `TestLiveMessageWhileDetachedMarkedUnreadNotShown`,
   `TestRefreshDeferredWhileDetached`, `TestReturnToLatestKeepsReadState`,
   `TestSendWhileDetachedReturnsFirst`, `TestNewJumpSupersedesWindow`.
7. ChatView: `updWindow`, `maybeLoadNewer`, return-to-latest button. Tests
   (`*_gtk_test.go`): `TestWindowRevealsAndHighlights`,
   `TestScrollDownLoadsNewer`, `TestReturnToLatestButton` (visible only when
   detached/away; a11y name).
8. Search panel UI. Files: ui/gtk/msgsearch.go, msgsearch_sender.go,
   msgsearch_dates.go, icons. Tests (`msgsearch_gtk_test.go`):
   `TestSearchHeaderButtonTogglesPanel`, `TestSearchCtrlF`,
   `TestSearchDebounceAndCancel`, `TestSearchResultsAndCapFooter`,
   `TestSearchNoResultsAndError`, `TestSearchResultJumps`,
   `TestSenderPickerFilterAndSelect`, `TestDateRangeRules` (future, end <
   start, clear), `TestSearchEscapeOrder` (popover, then panel; not reply/
   edit), `TestSearchA11yRolesAndNames` (AT-SPI probe as in
   a11y_nav_gtk_test.go), `TestSearchPanelReleasedOnClose` (no leaked
   windows/providers, see GTK test leak memory).
9. Optional: `continueJump` falls back to `showWindow` when the backend is a
   `MessageWindower` and the target is not in the first page (quotes, pins,
   starred beyond 1000 messages). Test `TestJumpFallsBackToWindow`.

Estimate: 9 tasks (8 required), ~45 tests. Verification per task:
`go test ./internal/<pkg>/...` plus the caller packages (memory: run caller
tests), `go vet`, i18n lint test, coverage >= 95 % on new files.

Merge note (master -> experimental-native). Native deleted the Wails tree
(5673c1c), so:
- modify/delete conflicts: api/api.go, api/message.go, frontend/src/** (all
  7 files), internal/query/messages.go, internal/store/message.go -> keep
  deleted.
- **silent adds that break the build**: api/search.go, api/search_test.go,
  internal/store/search.go, search_test.go, message_window.go,
  message_window_test.go merge cleanly but reference `MessageStore`,
  `DecodedMessage`, `query.*`. Delete them in the merge commit. To keep a
  later merge from colliding with native files of the same name, name the
  native files store/msgsearch.go and store/window.go (not search.go or
  message_window.go).
- go.mod: master promotes `golang.org/x/net v0.63.0` and `golang.org/x/text
  v0.44.0` from indirect to direct (for `x/net/html` and `x/text/cases`).
  Native already has x/net direct (go.mod:18, used by linkdisplay.go idna)
  and x/text v0.44.0 indirect (go.mod:48). Native needs x/text direct only
  (cases.Fold), no html. Resolve the conflict by taking native's file and
  running `go mod tidy`; no new module download.

## 5. Risks / open questions

1. Full-chat scan cost: Go-side folding reads every text row of a chat per
   keystroke (debounced). Fine up to ~100k rows; if real accounts show lag,
   follow up with FTS5 (needs build tag + schema v7, user approval).
2. Mentions are stored as `@<digits>` with a JID entity, so searching a
   mentioned person's name does not match (master had the same limit).
   Also index display names into the match? Decision needed.
3. Scope parity: master searched text only. Include document file names and
   poll questions (cheap: `mm.file_name`, `polls.name`)? Recommend yes.
4. The detached-window controller change is the risky part (read receipts,
   refresh, pin-to-bottom, unread seeding). It should land behind full
   controller tests before any UI work.
5. Announcing status changes needs a cgo `gtk_accessible_announce` helper;
   if Orca ignores it on GTK 4.22, fall back to a live-region-like label
   with `AccessibleRoleStatus`.

## 6. User decisions (2026-12-13)

Search matches message text and captions **plus**:
- document file names (`message_media.file_name`),
- poll questions and option texts,
- mentioned names: a term also matches a message that mentions a contact whose
  current display name (contact name / push name / business name, LID-aware)
  matches the term. Resolve matching JIDs first, then match the stored
  `@<digits>` mention entities; never store resolved names in the DB.
Stay LIKE/Go-fold based (no FTS, no schema bump).
