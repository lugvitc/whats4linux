# Experimental native UI (GTK4) — design

Date: 2026-12-11 · Branch: `experimental-native` · Status: approved (approach 1, scope "usable core")

## Intent

The Wails/WebKitGTK frontend feels heavy. Build an **experimental native GTK4 UI** that
looks like the current React UI, so its weight and feel can be compared against the
webview build. It ships **alongside** the Wails UI, never replacing it in this phase.

Development is **UI-first**: the GTK UI is built and iterated against a **fake backend**
that implements the same interface the real `api.Api` will later satisfy through an
adapter. Wiring the real backend is a later phase and should be an adapter, not a rewrite.

## Goals (this phase)

1. A runnable binary `cmd/native-mock` showing the native UI on fake data.
2. Screens, visually matching the current UI (colors, spacing, bubble shapes, avatars):
   - Login screen with a QR code and pairing instructions.
   - Main window: resizable sidebar (chat list) + chat pane, empty state when no chat open.
   - Chat list: avatar (image or colored initials), name, last-message time, preview with
     group sender prefix, unread badge, pinned and muted icons, local search filter.
   - Chat view: header (avatar, name, subtitle), virtualized message history with date
     separators, sent/received bubbles with grouping (first-in-group tail corner),
     time + delivery ticks, wallpaper tile; load older messages on scroll to top.
   - Composer: multi-line input, Enter sends, Shift+Enter newline, send button.
   - Light and dark theme, following the system preference, toggle at runtime.
3. Live incoming messages from the fake backend (timer) update chat list order, previews,
   unread badges, and the open chat.
4. Developer speed: CSS loaded from file with **live reload** on save (`--css-dev`), and a
   **screenshot mode** that renders a given scenario to PNG and exits (used for progress
   checkpoints and visual smoke tests).

## Non-goals (this phase)

- Real WhatsApp connection (adapter to `api.Api` is phase 2).
- Media (images, video, audio, documents, stickers), polls, reactions, replies/quotes,
  link previews, business cards, calls, communities, status, settings screens, tray.
  These render as a one-line placeholder bubble (e.g. "📷 Photo") where the data says so.
- Rich text formatting (WhatsApp `*bold*` etc.). Text is shown plain (Pango-escaped).
- Packaging (AppImage/Nix) and CI integration of the native build.

## Anti-goals

- Must not change or slow down the existing Wails build: default `go build ./...`,
  `go test ./...`, `wails build` and CI must not compile GTK4 bindings.
- The UI package must not import whatsmeow, Wails, sqlite or `api` — otherwise the fake
  build stops being fast and the boundary leaks.
- Not a pixel-perfect clone at any cost: where GTK CSS can't express something cheaply
  (e.g. CSS filters, complex shadows), pick the closest simple equivalent.

## Constraints

- Linux, GTK 4 (4.24 locally) via `github.com/diamondburned/gotk4/pkg` v0.4.1 (cgo).
  First gotk4 compile is slow (measured ~9.5 min cold); cached afterwards (rebuild <1 s for
  a trivial change). Keep GTK out of the pure-Go test loop.
- All native code lives in a **separate Go module `native/`** (module
  `github.com/lugvitc/whats4linux/native`), mirroring the existing `systray/` module with a
  `replace github.com/lugvitc/whats4linux => ../` directive. The root `go.mod` is untouched,
  so `go build ./...`, CI, `wails build` and the Nix `vendorHash` are unaffected. Phase 2
  can import the public `api` package through that replace; nothing under the root
  `internal/` is importable from `native/` (Go rule), and nothing needs to be. *(Builder
  check: root-module + vendorHash bump and go.work were rejected — my call.)*
- GTK is single-threaded: backend events arrive on goroutines and must be marshalled to
  the main loop with `glib.IdleAdd`.
- User rule: unit tests with ≥95% coverage for the code written. Applies to all pure-Go
  packages (model, view-model/formatting logic, fake backend). GTK widget code is covered
  by screenshot smoke tests instead (needs a display; skipped when none) — this is a
  deliberate exception, recorded here.
- Conventional commits; commit as work completes.

## Approaches considered

| Approach | Trade-off | Decision |
|---|---|---|
| **UI-first against a `Backend` interface + fake implementation** | Look and behaviour settle fast with no login/network; real backend later is an adapter. Cost: maintaining fixtures. | **Chosen** |
| Throwaway mockup, then rebuild properly | Fastest first screenshot; UI built twice. | Rejected |
| Backend-first, then UI | No fakes; every visual tweak needs a logged-in session. | Rejected |

Toolkit (decided earlier in conversation): GTK4 via gotk4 styled with GTK CSS — closest to
the current Tailwind look with the least work. Qt/miqt (QML impractical from Go), Gio
(hand-drawn widgets, slowest) and Fyne (can't match the look) were rejected. The stock
libadwaita style is **not** adopted; the WhatsApp-like look is reproduced with CSS. Plain
GTK4 is used (no libadwaita dependency) unless the builder finds a concrete need.

## Architecture

```
native/                       separate Go module (own go.mod/go.sum, like systray/)
  model/                      pure Go: Chat, Message, Profile, Cursor, Event types + Backend interface
  view/                       pure Go: formatting & view logic (time labels, date separators,
                              grouping, initials, avatar color, sorting, search filtering,
                              placeholder text)
  fake/                       pure Go: deterministic fake Backend + scenarios
  gtkui/                      GTK widgets, CSS, screenshot mode
    style.css                 embedded; --css-dev overrides from disk with live reload
  cmd/native-mock/            flags, wires fake backend into gtkui
```

### Backend interface (shape; exact names are the builder's call)

```go
type Backend interface {
    Login(ctx context.Context) error                 // progress reported via Events
    Self(ctx context.Context) (Profile, error)
    ListChats(ctx context.Context) ([]Chat, error)
    FetchMessages(ctx context.Context, chatID string, limit int, before *Cursor) ([]Message, error)
    SendText(ctx context.Context, chatID, text string) (Message, error)
    MarkRead(ctx context.Context, chatID string, messageIDs []string) error
    AvatarPath(ctx context.Context, jid string) (string, error) // "" → initials
    Events() <-chan Event   // QR, Status, NewMessage, ChatListRefresh, MessageStatus, ChatMuted
}
```

Calls made during the builder check (all mine):
- **Delivery status**: `Message.Status` ∈ {pending, sent, delivered, read}; the fake
  exercises all four. The real API today only distinguishes pending vs sent per message
  (`wa:message_receipt` carries chat + status, no message IDs), so phase 2 maps what exists
  and full ticks need backend work later.
- **Unread**: `Chat.Unread int` is a field. The fake seeds it; the phase-2 adapter counts
  per session like `useChatStore.ts` does today.
- **Mute**: `Chat.Muted bool` plus a `ChatMuted` event (real source: `IsChatMuted` +
  `wa:chat_mute_update`).
- **Avatars**: `AvatarPath` returns a file path; the adapter can decode the base64 data URL
  from `GetCachedAvatar` to a cache file.

Otherwise the fields mirror what the real API already provides (`ChatElement`, `DecodedMessage`,
`Contact`, events `wa:qr`, `wa:status`, `wa:new_message`, `wa:chat_list_refresh`,
`wa:message_receipt`) so the phase-2 adapter is a mapping. Paging uses the existing
compound cursor (timestamp, message ID), newest-last ordering.

### Fake backend

Deterministic (seeded) fixtures; scenarios selected with `--scenario`:
`default` (≈25 chats: 1:1 and groups, pinned, muted, unread, long names, emoji,
multi-line text, placeholders for media types, a few hundred messages in one chat spanning
several days), `empty` (no chats), `huge` (one chat with ~5,000 messages, for
virtualization), `login` (starts unpaired and emits a QR, then "logs in" after a delay or a
keypress). Simulated incoming messages on a configurable interval (off in screenshot mode).
`SendText` echoes the message, then emits delivered/read status updates.

### Look (source of truth: current frontend)

Tokens from `frontend/src/style.css` `@theme` and component classes, e.g. accent `#21c063`,
muted text `#8696a0`, light sidebar header `#f0f2f5`, dark bg `#0c0c0c`/`#111111`,
sent bubble `#d9fdd3` / dark `#144d37`, received `#ffffff` / dark `#242626`, wallpaper
`#efeae2` / dark `#0a0a0a` with `bg-chat-tile(-dark).png` at low opacity, bubble radius
12px with a 4px corner on the first bubble of a group, 48px chat-list avatars, 40px header
avatar, unread badge `#21c063` with `#0a1014` text. Avatar fallback colors use the same
hash as `frontend/src/lib/utils.ts`. Font: system UI font (Nunito asset optional).

### Dev tooling

- `cd native && go run ./cmd/native-mock [--scenario=default] [--theme=light|dark|system] [--css-dev=path/style.css] [--select=CHAT_ID]`
- `--screenshot=out.png` (+ `--size=1280x800`): render after the first frame settles,
  write PNG, exit 0. Used to publish progress checkpoints.

## Checkpoints (shown to the user as screenshots, light + dark)

1. App shell: window, split pane, empty state, theme switch.
2. Chat list populated from fake data.
3. Chat view: history, bubbles, separators, composer.
4. Login/QR screen.
5. Integrated: live fake messages, send flow, paging, scenarios `empty`/`huge`.

## Left to the builder

Exact type/field names, widget decomposition, how list rows bind Go data (e.g.
`gtk.StringList` of IDs + Go-side map vs GObject subclassing), QR library choice, how
screenshot rendering is implemented (e.g. `gtk.WidgetPaintable` → renderer → texture
`SaveToPNG`), fixture content, and test layout — within the constraints above.
