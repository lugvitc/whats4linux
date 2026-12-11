# Experimental Native GTK4 UI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A runnable GTK4 UI (`native/cmd/native-mock`) that looks like the current React UI, driven by a deterministic fake backend behind the `model.Backend` interface the real API will later satisfy.

**Architecture:** Separate Go module `native/` (like `systray/`). Pure-Go packages `model` (types + `Backend`), `view` (formatting/derivation logic) and `fake` (scenario backend) carry all logic and ≥95% coverage. `gtkui` holds thin GTK4 widgets styled by embedded CSS (live-reload in dev), plus a screenshot mode used for checkpoints and smoke tests.

**Tech Stack:** Go 1.26.5, `github.com/diamondburned/gotk4/pkg` v0.4.1 (GTK 4.24 locally), `github.com/skip2/go-qrcode` for the QR image, stdlib `image/png`.

**Spec:** `docs/specs/2026-12-11-native-gtk-ui-design.md`

## Global Constraints

- Everything new lives under `native/` with its own `go.mod` (`module github.com/lugvitc/whats4linux/native`, `go 1.26.5`). The root `go.mod`/`go.sum`, `package.nix`, CI and the Wails app must not change.
- `native/model`, `native/view`, `native/fake` must not import GTK, whatsmeow, Wails, sqlite or the root module. `native/gtkui` must not import whatsmeow/Wails/sqlite/root module.
- `go test -cover ./model/... ./view/... ./fake/...` (from `native/`) ≥ 95% per package.
- GTK calls only on the main thread; backend events are marshalled with `glib.IdleAdd`.
- Colors/tokens are copied from `frontend/src/style.css` `@theme` and component classes (spec "Look" section). Avatar palettes copied verbatim from `frontend/src/lib/utils.ts` `AVATAR_COLORS_LIGHT/DARK` + `colorIndex`.
- Commit messages: conventional commits, **no Claude/AI attribution of any kind**.
- First gotk4 build is ~10 min cold; the build cache in `$(go env GOCACHE)` is already warm for v0.4.1. Never `go clean -cache`.

## Review Focus

1. Emoji / multi-byte names and texts (initials, sorting, filter) — must not split runes or panic; tests in Task 3.
2. Very long unbroken text (500-char URL) in a bubble or chat preview — must wrap/ellipsize, never widen the window; fixture in Task 4, screenshot assertion in Task 8.
3. Day boundaries and DST for separators and "Yesterday" labels — computed in the local zone from calendar days, not 24h subtraction; tests in Task 3.
4. Paging older history in a 5,000-message chat — no duplicates/gaps when merging pages, newest-last order preserved; `MergeOlder` test in Task 3, fake paging test in Task 4.
5. Events arriving for a chat not in the list, or after the window started closing — new chat is inserted; posting after quit is a no-op; tests in Task 3 (`ApplyNewMessage`) and Task 2 (`post` after shutdown).

---

## Waves (parallelism)

| Wave | Tasks (parallel within a wave) | Checkpoint shown to user |
|---|---|---|
| 1 | Task 1 | — |
| 2 | Task 2, Task 3, Task 4 | CP1: app shell light/dark |
| 3 | Task 5, Task 6, Task 7 | CP2 chat list, CP3 chat view, CP4 login |
| 4 | Task 8 | CP5: integrated scenarios |

Wave 2–3 tasks run in separate git worktrees and touch disjoint files; stubs created in Task 2 are the only files Wave 3 tasks replace.

---

### Task 1: Module + model package

**Files:**
- Create: `native/go.mod`, `native/model/model.go`, `native/model/backend.go`, `native/model/model_test.go`

**Interfaces:**
- Produces (exact):

```go
package model

type ChatKind int
const ( ChatDirect ChatKind = iota; ChatGroup )

type MessageStatus int
const ( StatusPending MessageStatus = iota; StatusSent; StatusDelivered; StatusRead )

type MessageKind int
const ( KindText MessageKind = iota; KindImage; KindVideo; KindAudio; KindDocument; KindSticker; KindPoll; KindLocation; KindContact; KindDeleted; KindUnsupported )

type Chat struct {
    ID, Name string
    Kind ChatKind
    LastMessage string        // plain text; caption or "" for media
    LastKind    MessageKind
    LastSender  string        // display name of group sender; "" for direct chats
    LastFromMe  bool
    LastStatus  MessageStatus
    LastAt      time.Time
    Unread      int
    Pinned, Muted, Archived bool
}

type Message struct {
    ID, ChatID           string
    SenderID, SenderName string
    FromMe               bool
    At                   time.Time
    Kind                 MessageKind
    Text                 string // plain text or caption
    FileName             string
    Status               MessageStatus
    Edited, Forwarded    bool
}

type Cursor struct { At time.Time; ID string }
func CursorOf(m Message) Cursor

type Profile struct { JID, Name string }

type LoginStatus string
const ( LoginQR LoginStatus = "qr"; LoginLoggedIn LoginStatus = "logged_in"; LoginLoggedOut LoginStatus = "logged_out"; LoginTimeout LoginStatus = "timeout" )

type EventType int
const ( EventQR EventType = iota; EventStatus; EventNewMessage; EventChatListRefresh; EventMessageStatus; EventChatMuted )

type Event struct {
    Type       EventType
    QR         string
    Status     LoginStatus
    Message    *Message
    ChatID     string
    MessageIDs []string
    NewStatus  MessageStatus
    Muted      bool
}

type Backend interface {
    Login(ctx context.Context) error
    Self(ctx context.Context) (Profile, error)
    ListChats(ctx context.Context) ([]Chat, error)
    // FetchMessages returns up to limit messages strictly older than before
    // (nil = latest), ordered oldest→newest.
    FetchMessages(ctx context.Context, chatID string, limit int, before *Cursor) ([]Message, error)
    SendText(ctx context.Context, chatID, text string) (Message, error)
    MarkRead(ctx context.Context, chatID string, messageIDs []string) error
    AvatarPath(ctx context.Context, jid string) (string, error) // "" → draw initials
    Events() <-chan Event
    Close() error
}

func (c Cursor) Before(other Cursor) bool // true if c sorts strictly before other: At, then ID
```

- [ ] **Step 1:** `cd native && go mod init github.com/lugvitc/whats4linux/native`, set `go 1.26.5`; `go get github.com/diamondburned/gotk4/pkg@v0.4.1 github.com/skip2/go-qrcode@latest` (gtk deps resolve when gtkui imports them; keep go.mod tidy at the end of each task).
- [ ] **Step 2: Write failing tests** `TestCursorOf` (copies At/ID), `TestCursorBefore` (earlier time → true; equal time, smaller ID → true; equal both → false; later → false), `TestMessageStatusOrder` (`StatusPending < StatusSent < StatusDelivered < StatusRead`).
- [ ] **Step 3:** Run `go test ./model/...` → FAIL (undefined).
- [ ] **Step 4:** Implement types above.
- [ ] **Step 5:** `go test -cover ./model/...` → PASS, 100%. `cd .. && go build ./... && git diff --stat go.mod` → root unchanged.
- [ ] **Step 6: Commit** `feat(native): add native UI module and model types`

---

### Task 2: GTK app shell, CSS pipeline, screenshot mode, mock binary

**Files:**
- Create: `native/gtkui/app.go` (Run, event loop, routing), `native/gtkui/context.go` (Context, post), `native/gtkui/theme.go`, `native/gtkui/css.go`, `native/gtkui/screenshot.go`, `native/gtkui/assets.go` + `native/gtkui/assets/bg-chat-tile.png`, `bg-chat-tile-dark.png` (copied from `frontend/src/assets/images/`), `native/gtkui/css/base.css`, `css/sidebar.css`, `css/chat.css`, `css/login.css` (last three: one comment line each — owned by Tasks 5–7)
- Create stubs (replaced in Wave 3): `native/gtkui/sidebar.go`, `native/gtkui/chatview.go`, `native/gtkui/login.go` — each a placeholder `gtk.Label` inside the real struct/method signatures below
- Create: `native/cmd/native-mock/main.go`, `native/cmd/native-mock/main_test.go`, `native/gtkui/context_test.go`

**Interfaces:**
- Consumes: `model.*` (Task 1). Uses `fake.New` (Task 4) only in `cmd/native-mock`; until Task 4 lands, the cmd compiles against `fake` once merged — implement cmd last in this task and, if `fake` is not merged yet, use a 10-line in-file stub backend behind the same flags (delete on merge).
- Produces (exact):

```go
package gtkui

type Options struct {
    Theme      string        // "system" | "light" | "dark"
    CSSDevDir  string        // "" = embedded CSS; else load dir/*.css and live-reload
    Screenshot string        // "" = interactive; else write PNG and exit
    Width, Height int        // default 1280x800
    SelectChat string        // open this chat ID after chats load
    Page       string        // "" (auto) | "login" | "main"
}
func Run(b model.Backend, opts Options) int // returns process exit code

type Context struct {
    Ctx     context.Context
    Backend model.Backend
    Now     func() time.Time
    Dark    func() bool
    Post    func(f func())           // run f on GTK main loop; no-op after shutdown
}

// Components (stubs in this task, real in Wave 3). All methods main-thread only.
type Sidebar struct { Root gtk.Widgetter; OnSelect func(chat model.Chat) }
func NewSidebar(c *Context) *Sidebar
func (s *Sidebar) SetChats(chats []model.Chat)
func (s *Sidebar) Apply(ev model.Event)        // NewMessage, MessageStatus, ChatMuted, ChatListRefresh
func (s *Sidebar) Select(chatID string)

type ChatView struct { Root gtk.Widgetter }
func NewChatView(c *Context) *ChatView
func (v *ChatView) Open(chat model.Chat)
func (v *ChatView) Apply(ev model.Event)        // NewMessage, MessageStatus for the open chat
func (v *ChatView) ChatID() string

type LoginView struct { Root gtk.Widgetter }
func NewLoginView(c *Context) *LoginView
func (l *LoginView) SetQR(code string)
func (l *LoginView) SetStatus(s model.LoginStatus)
```

Window layout: `gtk.ApplicationWindow` (app id `net.lugvitc.whats4linux.native`) → `gtk.Stack` pages `login` / `main`. `main` = `gtk.Paned` (start: sidebar root, width 380, min 300, shrink=false; end: `gtk.Stack` pages `empty` / `chat`). Empty state copies `ChatScreen.tsx` empty-state text. Window gets CSS class `dark` when dark.

Routing in `app.go`: goroutine ranges `b.Events()` and `Post`s each event: QR/Status → login view (LoggedIn switches to `main` and loads chats); NewMessage/MessageStatus/ChatMuted/ChatListRefresh → `sidebar.Apply`, and to `chatView.Apply` when `ev.ChatID`/`ev.Message.ChatID == chatView.ChatID()`. `ChatListRefresh` re-calls `ListChats`. Sidebar `OnSelect` → `chatView.Open` + switch to `chat` page.

Theme: `system` reads `gtk.Settings` `gtk-interface-color-scheme` (prefer-dark → dark) and follows `notify::gtk-interface-color-scheme`; Ctrl+Shift+D toggles; class `dark` on the window + `gtk-application-prefer-dark-theme`.

CSS: concatenate `css/*.css` in name order (`base, chat, login, sidebar`), replace `@ASSETS@` with the directory where `assets.go` writes the embedded PNGs (`$XDG_CACHE_HOME/whats4linux-native/assets`, created 0700), load into one `gtk.CSSProvider` at `gtk.STYLE_PROVIDER_PRIORITY_APPLICATION`. Dev dir: same, from disk, `gio.File.MonitorDirectory` → reload 100 ms after the last change; parse errors logged (provider `parsing-error` signal), app keeps the last good CSS.

`base.css` defines window background, fonts (system UI, 14px), the `.dark` overrides scaffold, and color tokens as `@define-color` names matching the spec (`accent #21c063`, `muted #8696a0`, `light_secondary #f0f2f5`, `dark_bg #0c0c0c`, `dark_secondary #111111`, `sent_bg #d9fdd3`, `sent_bg_dark #144d37`, `recv_bg #ffffff`, `recv_bg_dark #242626`, `wallpaper #efeae2`, `wallpaper_dark #0a0a0a`, `badge_text #0a1014`).

Screenshot: when `opts.Screenshot != ""`: present window at Width×Height, wait for `opts.SelectChat` open (if set) and 3 frame-clock ticks + 250 ms idle, render the window via `gtk.NewWidgetPaintable` → `Snapshot` → `Native().Renderer().RenderTexture` → `Texture.SaveToPNG(path)`, quit with 0 (1 on any error).

`cmd/native-mock` flags: `--scenario` (default `default`), `--theme`, `--css-dev`, `--screenshot`, `--size WxH`, `--select`, `--page`, `--incoming` (duration, default `8s`; forced `0` in screenshot mode), `--seed` (default 1).

- [ ] **Step 1: Failing tests** in `gtkui/context_test.go` (pure, no display): `TestPostAfterShutdownIsNoop` (a `poster` with `shutdown()` called drops f without calling it), `TestCSSConcatOrderAndAssets` (`buildCSS(fs, assetsDir)` returns files in name order with `@ASSETS@` replaced), `TestParseSize` (`"1280x800"` → 1280,800; `"bad"`, `"0x5"`, `"-1x2"`, `"99999x99999"` → error; max 8192 per side). In `cmd/native-mock/main_test.go`: `TestScreenshotSmoke` — skip unless `WAYLAND_DISPLAY` or `DISPLAY` set; builds the binary once (`go build -o $TMP/nm .`), runs `--screenshot out.png --size 900x600 --theme light` and `--theme dark`; asserts exit 0, PNG decodes, bounds 900×600 (allow ×scale factor: width/height divisible by 900/600 ratio), and that the image is not a single color.
- [ ] **Step 2:** `go test ./gtkui/ -run 'Post|CSS|Size'` → FAIL.
- [ ] **Step 3:** Implement `context.go` (`poster` with mutex + shutdown flag wrapping `glib.IdleAdd`), `css.go` (`buildCSS(fsys fs.FS, assetsDir string) (string, error)`, `parseSize(string) (int, int, error)` — put `parseSize` in `cmd/native-mock` if preferred, test follows it), `theme.go`, `assets.go`, `screenshot.go`, `app.go`, stubs, CSS scaffold, cmd.
- [ ] **Step 4:** `go vet ./... && go test ./gtkui/ ./cmd/...` → PASS (smoke test runs here; display exists).
- [ ] **Step 5:** Manual check: `go run ./cmd/native-mock --page main --screenshot /tmp/claude-1000/s/271145318452/scratchpad/shots/cp1-light.png --theme light` and `--theme dark` → files exist; window shows sidebar placeholder + empty state.
- [ ] **Step 6: Commit** `feat(native): GTK4 app shell with live CSS and screenshot mode`

---

### Task 3: view package (pure formatting & derivation logic)

**Files:**
- Create: `native/view/time.go`, `native/view/rows.go`, `native/view/avatar.go`, `native/view/chats.go`, `native/view/text.go` + `_test.go` for each

**Interfaces:**
- Consumes: `model.*`.
- Produces (exact):

```go
package view

// time.go — all calendar math in t.Location() via year/month/day, DST-safe.
func ChatTimeLabel(t, now time.Time) string   // today "15:04"; yesterday "Yesterday"; else "2/1/2006" (D/M/YYYY, no padding); zero t → ""
func MessageTime(t time.Time) string          // "15:04"
func DaySeparatorLabel(day, now time.Time) string // "Today", "Yesterday", weekday name if <7 days ago, else "2/1/2006"
func SameDay(a, b time.Time) bool

// rows.go
type RowKind int
const ( RowSeparator RowKind = iota; RowMessage )
type Row struct {
    Kind RowKind
    Key  string           // "d_YYYY-MM-DD" or "m_<id>"
    Label string          // separator label
    Msg  *model.Message
    FirstInGroup, LastInGroup bool
}
// BuildRows inserts a separator before the first message of each local day;
// a group is consecutive messages with equal FromMe and SenderID on the same day.
func BuildRows(msgs []model.Message, now time.Time) []Row
// MergeOlder prepends older (oldest→newest) to cur, dropping IDs already in cur; returns a new slice.
func MergeOlder(cur, older []model.Message) []model.Message
// AppendNew appends m unless its ID exists (then replaces in place in the returned copy).
func AppendNew(cur []model.Message, m model.Message) []model.Message
func UpdateStatus(cur []model.Message, ids []string, st model.MessageStatus) []model.Message // never downgrades

// avatar.go — port of frontend/src/lib/utils.ts getAvatarColor/colorIndex (copy palettes verbatim).
func AvatarColor(id string, dark bool) string // "#rrggbb"
func Initials(name string) string             // first rune of first two words, upper-cased; emoji-safe; "" → "?"

// chats.go — never mutate inputs.
func SortChats(chats []model.Chat) []model.Chat               // pinned first, then LastAt desc; stable
func FilterChats(chats []model.Chat, query string) []model.Chat // case-insensitive (unicode) substring of Name; "" → all
func ApplyNewMessage(chats []model.Chat, m model.Message, openChatID string, chatName string) []model.Chat
//   updates LastMessage/LastKind/LastSender/LastFromMe/LastStatus/LastAt, Unread++ unless m.FromMe or m.ChatID==openChatID,
//   inserts a new Chat{ID:m.ChatID, Name:chatName, Kind: group if ChatID ends "@g.us"} when absent, returns SortChats(result)
func ApplyStatus(chats []model.Chat, chatID string, st model.MessageStatus) []model.Chat // LastStatus only when LastFromMe, never downgrade
func ApplyMuted(chats []model.Chat, chatID string, muted bool) []model.Chat
func ClearUnread(chats []model.Chat, chatID string) []model.Chat

// text.go
func Placeholder(kind model.MessageKind, fileName string) string
//   Image "📷 Photo", Video "🎥 Video", Audio "🎵 Audio", Document "📄 "+fileName or "📄 Document",
//   Sticker "Sticker", Poll "📊 Poll", Location "📍 Location", Contact "👤 Contact",
//   Deleted "🚫 This message was deleted", Unsupported "Unsupported message", Text ""
func PreviewText(c model.Chat) string   // Placeholder(+": "+caption when both) or LastMessage; newlines → spaces; prefixed "<LastSender>: " for groups when !LastFromMe and LastSender != ""
func BubbleText(m model.Message) string // Text for KindText; Placeholder(+"\n"+caption) otherwise
```

- [ ] **Step 1: Failing tests** (table-driven, fixed `time.FixedZone` and `time.LoadLocation("Europe/Berlin")` for DST):
  - `TestChatTimeLabel`: zero → ""; same day 09:05 → "09:05"; previous calendar day 23:59 with now 00:01 → "Yesterday"; 2026-03-29 (DST day, Berlin) previous-day logic correct; 2026-01-05 → "5/1/2026".
  - `TestDaySeparatorLabel`: today, yesterday, 3 days ago → weekday ("Monday"…), 8 days ago → "D/M/YYYY".
  - `TestBuildRows`: empty → nil; 3 msgs same sender same day → 1 separator + 3 rows, flags F/–/L; sender change splits groups; day change inserts separator and breaks group; FromMe vs not splits; keys unique.
  - `TestMergeOlder`: dedupe overlapping IDs, order preserved, inputs unmodified (compare against copies).
  - `TestAppendNewAndUpdateStatus`: duplicate ID replaces; status never downgrades (read → sent stays read).
  - `TestAvatarColor`: matches 3 golden values computed from the TS implementation (compute them by running the TS function with `node -e` against the copied palette and hash — record results in the test); light vs dark differ.
  - `TestInitials`: "Alice Bob" → "AB"; "alice" → "A"; "  " → "?"; "😀 Party" → "😀P"; "Ünal Çelik" → "ÜÇ"; "Ⱥlpha" (lowercase-length change) works.
  - `TestSortChats`: pinned first; within groups LastAt desc; stable for ties; input unchanged.
  - `TestFilterChats`: "" → all; "ali" matches "ALIce"; "ÇEL" matches "çelik"; no match → empty non-nil slice.
  - `TestApplyNewMessage`: existing chat updated + moved to top among unpinned; Unread not incremented for open chat or FromMe; unknown chat inserted with name and group kind for "@g.us".
  - `TestApplyStatusMutedClearUnread`: as specified.
  - `TestPlaceholderPreviewBubble`: each kind's string; caption combination "📷 Photo: sunset"; group prefix "Bob: hi"; multi-line text collapsed to one line.
- [ ] **Step 2:** `go test ./view/...` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test -cover ./view/...` → PASS, ≥95%.
- [ ] **Step 5: Commit** `feat(native): view logic for chat list, rows and formatting`

---

### Task 4: fake backend + scenarios

**Files:**
- Create: `native/fake/fake.go` (Backend), `native/fake/scenarios.go` (fixtures), `native/fake/avatars.go`, `native/fake/fake_test.go`

**Interfaces:**
- Consumes: `model.*`.
- Produces (exact):

```go
package fake

type Options struct {
    Scenario      string        // "default" | "empty" | "huge" | "login"
    Seed          int64
    Now           func() time.Time // default time.Now
    IncomingEvery time.Duration // 0 = no simulated incoming messages
    StatusStep    time.Duration // delay between sent→delivered→read; default 700ms
    LoginDelay    time.Duration // "login" scenario: time until logged_in; default 6s
    AvatarDir     string        // where generated avatar PNGs go; default os.TempDir()/whats4linux-native-avatars
}
func Scenarios() []string
func New(opts Options) (*Backend, error) // unknown scenario → error listing valid names
// *Backend implements model.Backend.
```

Fixture requirements (`default`): 25 chats, ≥6 groups (IDs `…@g.us`), 3 pinned, 2 muted, 5 with Unread>0 (one with 128), one name of 60 chars, names with emoji and non-Latin scripts (Devanagari, Turkish), one chat whose last message is a 500-char unbroken URL, last messages covering every `MessageKind`; chat `alice@s.whatsapp.net` has ~300 messages over 6 days with groups of consecutive senders, multi-line texts and every status; one group with 5 named senders. Timestamps relative to `Now()` so labels show "Today/Yesterday/weekday/date". `huge`: one chat with 5,000 messages. `empty`: no chats. `login`: like `default` but `Login` emits `EventQR` (code `"2@fake-qr-<n>"`, new code every 20s) then `EventStatus{LoggedIn}` after `LoginDelay`. Other scenarios emit `LoggedIn` immediately from `Login`. 4 chats get generated PNG avatars (solid color + diagonal stripe, 96×96) via `AvatarPath`; others return "".

Behaviour: all methods honor `ctx.Done()`; `FetchMessages` per model contract (limit clamped to 1..200); `SendText` trims, rejects empty or >65536 bytes with error, returns `StatusPending` message (ID `"fake-<n>"`), then emits `EventMessageStatus` sent → delivered → read every `StatusStep`, and appends to the chat; incoming simulation picks a seeded chat every `IncomingEvery` and emits `EventNewMessage`. `MarkRead` sets that chat's Unread to 0. `Events()` channel buffered 256; `Close()` stops goroutines, closes channel, idempotent. Safe for concurrent use (mutex).

- [ ] **Step 1: Failing tests:** `TestScenarios` (list; unknown → error mentions "default"); `TestDefaultFixtureShape` (counts and requirements above, deterministic for same seed: two `New` calls give identical `ListChats`); `TestFetchMessagesPaging` (huge: page 50 latest, then 50 before cursor, no overlap, oldest→newest, exhausts at 5,000 exactly; limit 0 → 1, 10_000 → 200); `TestSendTextLifecycle` (with `StatusStep: time.Millisecond`: pending returned, then three status events in order, message appears in next FetchMessages; empty/whitespace → error; 65537 bytes → error); `TestIncoming` (`IncomingEvery: time.Millisecond` emits NewMessage for existing chat IDs); `TestLoginScenario` (`LoginDelay: 5ms`: QR event then LoggedIn); `TestCtxCancelled` (cancelled ctx → `context.Canceled` from each method); `TestCloseIdempotent` (Close twice no panic; Events channel closed); `TestAvatarPath` (4 chats get existing readable PNG files 96×96, others ""); `TestMarkRead`.
- [ ] **Step 2:** `go test ./fake/...` → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test -race -cover ./fake/...` → PASS, ≥95%.
- [ ] **Step 5: Commit** `feat(native): deterministic fake backend with scenarios`

---

### Task 5: Sidebar (chat list)

**Files:**
- Modify (replace stub): `native/gtkui/sidebar.go`; Create: `native/gtkui/chatrow.go`, `native/gtkui/avatar.go`; Modify: `native/gtkui/css/sidebar.css`

**Interfaces:**
- Consumes: `Sidebar` API (Task 2), `view.SortChats/FilterChats/ApplyNewMessage/ApplyStatus/ApplyMuted/ClearUnread/PreviewText/ChatTimeLabel/AvatarColor/Initials` (Task 3), `Context.Backend.AvatarPath`.
- Produces: `func NewAvatar(c *Context, id, name string, size int) *Avatar` (`Avatar.Root`, circular, image from `AvatarPath` loaded async via `Post`, else initials on `AvatarColor`) — reused by Tasks 6 and 7.

Look (copy `ChatScreen.tsx`): header 64px (`#f0f2f5` / dark `#0c0c0c`) with "WhatsApp" title 20px bold and self avatar 32px; search pill (`#f0f2f5`… light tertiary / dark `#242626`, fully rounded, placeholder "Search or start a new chat"); rows 72px: avatar 48px, name (medium, ellipsize end), time (12px; green `#1b9a58`/`#21c063` when Unread>0 else muted `#8696a0`), preview (14px muted, ellipsize, single line), pinned icon, muted bell icon, unread badge (min 20px pill, `#21c063`, text `#0a1014`, 12px semibold; 128 shows "128"); hover `#f5f5f5`/dark `#1a1a1a`, selected `#e9edef`-ish light gray / dark `#242626`. Rows in a `gtk.ListView` backed by `gtk.StringList` of chat IDs with a Go map ID→Chat (rebind on change). Selecting calls `OnSelect`, clears unread via `view.ClearUnread` + `Backend.MarkRead`. Search filters live.

- [ ] **Step 1:** Implement; run `go run ./cmd/native-mock --page main --screenshot …/cp2-light.png` and dark.
- [ ] **Step 2:** Inspect screenshots against the spec "Look" list above; fix CSS until matching (use `--css-dev ./gtkui/css` interactively if needed).
- [ ] **Step 3:** `go vet ./... && go test ./...` → PASS.
- [ ] **Step 4: Commit** `feat(native): chat list sidebar`

---

### Task 6: Chat view (header, history, bubbles, composer)

**Files:**
- Modify (replace stub): `native/gtkui/chatview.go`; Create: `native/gtkui/bubble.go`, `native/gtkui/composer.go`; Modify: `native/gtkui/css/chat.css`

**Interfaces:**
- Consumes: `ChatView` API (Task 2), `view.BuildRows/MergeOlder/AppendNew/UpdateStatus/BubbleText/MessageTime` (Task 3), `NewAvatar` (Task 5 — if not merged yet, a local placeholder circle; switch on merge), `Backend.FetchMessages/SendText`.

Behaviour: `Open` loads latest 50 (async, `Post` back), scrolls to bottom. Scrolling within 200px of the top loads 50 older via cursor of the first message, `MergeOlder`, preserving the visible position. Rows = `view.BuildRows`, rendered in a `gtk.ListView` (StringList of row keys + Go map). Incoming `NewMessage` for the open chat → `AppendNew`, auto-scroll only if already at bottom. `MessageStatus` → `UpdateStatus`. Composer: `gtk.TextView` (wrap word-char, 1–6 lines then scroll), placeholder "Type a message", Enter sends, Shift+Enter newline, send button; on send call `SendText` (async), append returned pending message.

Look (copy `MessageItem.tsx`/`ChatDetail.tsx`): header 64px with avatar 40px + name + subtitle ("click here for contact info" style muted text; group: "tap for group info"); wallpaper `#efeae2` / `#0a0a0a` with `@ASSETS@/bg-chat-tile(-dark).png` repeat at low opacity (pre-blend: draw tile on a child overlay with `opacity: 0.075` if CSS cannot set image opacity); date separator pill (white / `#242626`, 12.5px, shadow-sm); bubbles max-width 65% of pane, radius 12px, `border-top-left-radius: 4px` on first-in-group received, `border-top-right-radius: 4px` on first-in-group sent, padding 4px 8px 6px; sent `#d9fdd3`/`#144d37`, received `#ffffff`/`#242626`; group sender name (first-in-group, received, groups only) bold 13px in `AvatarColor(sender,false)`; footer: "edited" + time 11px muted + ticks for FromMe (pending clock, sent ✓, delivered ✓✓ gray, read ✓✓ `#53bdeb`); text label selectable, wrap `WORD_CHAR`; placeholder kinds italic muted. Group spacing: 8px above first-in-group, 2px otherwise.

- [ ] **Step 1:** Implement; screenshot `--select alice@s.whatsapp.net` light/dark → `cp3-*.png`; also a group chat ID from the fixture.
- [ ] **Step 2:** Inspect against look list; fix.
- [ ] **Step 3:** `go vet ./... && go test ./...` → PASS.
- [ ] **Step 4: Commit** `feat(native): chat view with bubbles, history paging and composer`

---

### Task 7: Login view (QR)

**Files:**
- Modify (replace stub): `native/gtkui/login.go`; Create: `native/gtkui/qr.go`, `native/gtkui/qr_test.go`; Modify: `native/gtkui/css/login.css`

**Interfaces:**
- Consumes: `LoginView` API (Task 2).
- Produces: `func qrPNG(code string, size int) ([]byte, error)` (go-qrcode, medium recovery, size clamped 128..1024).

Look (copy `LoginScreen.tsx`): centered card, title, numbered instructions as in the current screen, QR 264px with white quiet zone (stays white in dark theme), spinner "Loading QR…" until first code, "Logged in" transition. QR texture via `gdk.NewTextureFromBytes`.

- [ ] **Step 1: Failing test** `TestQRPNG`: decodes as PNG, size clamped (50 → 128, 5000 → 1024), empty code → error.
- [ ] **Step 2:** `go test ./gtkui/ -run QR` → FAIL; implement `qr.go`; PASS.
- [ ] **Step 3:** Implement view; screenshot `--scenario login --page login` light/dark → `cp4-*.png`; inspect.
- [ ] **Step 4:** `go vet ./... && go test ./...` → PASS.
- [ ] **Step 5: Commit** `feat(native): QR login screen`

---

### Task 8: Integration, live behaviour, scenario smoke tests

**Files:**
- Modify: `native/gtkui/app.go`, `native/cmd/native-mock/main_test.go`, any component files for fixes; Create: `native/README.md` (how to run, flags, CSS live reload, screenshot mode)

- [ ] **Step 1: Extend smoke tests** in `main_test.go`: scenarios × themes: `default` main page, `default --select alice@s.whatsapp.net`, `empty`, `huge --select <huge chat id>`, `login --page login`; each exit 0, valid PNG, not single-colored; for `default --select <long-URL chat>` assert window width unchanged (image width == requested).
- [ ] **Step 2:** Run interactively `go run ./cmd/native-mock --incoming 3s`: verify live message moves chat to top and bumps badge; open chat receives it; send a message → ticks progress pending→read; scroll to top of alice loads older without jump; Ctrl+Shift+D toggles theme; edit `gtkui/css/chat.css` with `--css-dev ./gtkui/css` and see live reload. Fix anything broken.
- [ ] **Step 3:** `go vet ./... && go test -race ./... && go test -cover ./model/... ./view/... ./fake/...` (≥95% each) → PASS. From repo root: `git diff --stat origin/master -- go.mod go.sum package.nix .github` → empty.
- [ ] **Step 4:** Measure: run the mock and the Wails dev build side by side; record RSS (`ps -o rss`) of the native process vs Wails process + WebKit children in README.
- [ ] **Step 5: Commit** `feat(native): wire live events and add scenario smoke tests`
