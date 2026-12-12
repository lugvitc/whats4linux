# GTK Rewrite — Milestone 6: Polls, contact sharing, calls, settings — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Everything React's `PollCard`, `PollDialog`, `PollVotesSidebar`, `ContactShareDialog`, `CallOverlay`, `SettingsScreen` (+ `settingscreens/*`) and `ComponentColorSelector` promise works for real in the GTK app: voting with live tallies, creating polls, the votes side panel, sharing a contact as a vCard, placing/answering/rejecting/hanging up voice calls with mic/speaker pickers and an incoming-call notification, and a settings page whose every switch has an effect (language, font size, start at login, close to tray, Enter-to-send, theme, notifications and sounds, notification previews, read receipts, block unknown senders, security notifications, custom CSS, theme colours, renderer, log out).

**Architecture:** M6 only **adds** files and plugs them into the extension points the contracts task (C1–C3) lands: capability interfaces in `internal/model/capabilities_{poll,contactshare,calls,settings}.go`, backend enrichers (`registerEnricher`), UI registries (`registerBubblePart`, `registerMessageAction`, `registerHeaderAction`, `registerSidebarFooter`, `registerSidebarMenuItem`, `registerShortcut`, `registerEventHandler`, `registerStartup`, `registerScreenshotAction`, `registerComposerAccessory`) and the `Host` facade (`OpenSidePanel`, `ShowPage`, `UpdateMessage`, `Prefs`/`ApplyPrefs`/`OnPrefsChanged`, `SetCSSLayer`). The backend implements `PollService`, `ContactShare`, `CallService` and `SettingsService` in new `internal/backend` files; preferences persist in `app_settings.json` through a new race-free accessor in `internal/settings`. Settings that act before the window exists (language, saved theme, GSK renderer) are read by `cmd` from `app_settings.json` before GTK starts.

**Tech Stack:** as M1/M2/C (Go 1.26.5, gotk4 v0.3.1 / GTK ≥ 4.14, whatsmeow, sqlite, malgo via `internal/voip`, `internal/i18n`). Sounds play through `GtkMediaFile` (GTK's GStreamer media backend, already a runtime dependency for M4) from WAV files synthesised in pure Go; no new Go modules.

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved; "Parity means working behaviour" list). Controller brief: `.superpowers/sdd/m3-6-parallel-brief.md`. Contracts: `docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md` (types and registries used verbatim below). Prior plans: M1, M2. React reference: `git show 6709253:frontend/src/<path>` (named per task).

**Depends on:** C1, C2, C3 merged, plus the controller's answers to "Decisions for the controller" below (G1–G4 change what C provides; each task says what it does under either answer).

## Global Constraints

- All M1/M2/C Global Constraints apply: one module; gotk4 v0.3.1, GTK ≥ 4.14 (our cgo/CSS ≤ 4.14; newer GTK only behind runtime checks); no Wails/WebKit/HTML/base64; GTK calls on the main thread only (`h.Context().Post` to get back onto it); backend/disk/network I/O never on the main thread; UI and fake never import `internal/backend` or whatsmeow; no AI attribution in commits; conventional commits; no schema change (M6 needs none).
- **Ownership:** M6 creates only files matching its patterns (brief + contracts addendum + G4): backend `poll_*.go`, `enrich_poll.go`, `contacts_share*.go`, `enrich_contact.go`, `calls_*.go`, `settings_*.go`, `privacy_*.go`, `autostart*.go`; fake `polls.go`, `contactshare.go`, `calls.go`, `settings.go`, `fixtures_m6.go`; UI `poll*.go`, `contactshare*.go`, `call*.go`, `settings*.go`, `theme_selector*.go`; CSS `poll.css`, `call.css`, `settings.css`, `contactshare.css` (G4); view `poll.go`, `settings.go`; `internal/i18n/catalog_*.go`. Shared files are never edited; a needed contract change is reported as NEEDS_CONTEXT.
- **Parallel worktrees in one package:** tasks of a wave share Go packages. Every identifier a task adds (types, funcs, vars, test helpers, CSS classes) is either named in this plan or carries the task's prefix, so merges never clash: T1 `poll`/`contact`/`vcard`/`audio` (backend), T2 `settingsSvc`/`privacy`/`autostart`, T3 `poll`, T4 `contactShare`/`contactCard`, T5 `call`/`sound`, T6 `settings`, T7 `themeSel`/`customCSS`, T8 `notifyPref`/`emojiReplace`/`boot`. Test helpers: backend `m6pTest…` (T1), `m6sTest…` (T2), `m6hTest…` (T8); UI `pollTest…`, `csTest…`, `callTest…`, `setTest…`, `advTest…`, `prefTest…`.
- Registry IDs are fixed here (Appendix A); a duplicate panics at init, so never invent new ones without updating Appendix A.
- Every user-visible string goes through `i18n.T` / `i18n.Tf` / `i18n.N` with a **string literal** msgid (English text).
- React parity rule: React wins on look and wording; where React only stubs (settings that were only saved, Help, Log out screen, security-notifications toggle, link previews toggle), the GTK version must work. React-only web concepts stay dropped (custom JS, ease editor).
- Coverage: pure Go ≥ 95 % statements with edge cases — `internal/backend`, `internal/fake`, `internal/view`, `internal/i18n`, `internal/settings`, `cmd` (package totals stay ≥ 95 %), and each pure helper file in `internal/ui/gtk` listed per task (report per-function coverage). GTK widgets: display smoke tests (`//go:build !race`, skip without a display, `isolateExtensions(t)` when a test registers).
- Fixtures: use the C2 IDs (`M6GroupID`, `M6MsgPollSingle`, `M6MsgPollMulti`, `M6MsgPollNoVotes`, `M6MsgContact`, `M6MsgContacts`, `M6CallPeerID`; scenarios `m6`, `m6-call`). Fake files are edited only by their owner task (T1: polls/contactshare/calls/fixtures_m6; T2: settings); UI tasks report fixture gaps as NEEDS_CONTEXT.
- Screenshots: build once (`go build -o "$BIN" .`), then `"$BIN" --fake m6 --theme light|dark --size 1280x800 [--select <jid>] [--show <action>] --screenshot "$SHOTS/<name>.png"` with `SHOTS` = the scratchpad (not committed). Names `m6-<what>-<light|dark>.png`.
- The real binary may be run only to reach the QR page. Do not commit until the task's last step; the controller commits per task.

## Review Focus

1. Clicking poll options quickly while a vote is in flight, while another member's vote arrives for the same poll — buttons are inert during the send, the final selection and tallies equal the stored poll, no stale optimistic state after a rebind or row recycle; T3 test `TestPollVoteInFlightRebind`.
2. A settings save that fails half-way (privacy change while offline; read-only config dir; autostart dir is a symlink) — the switch reverts, a toast explains, `app_settings.json` is byte-identical to before, other fields are not lost; T2 `TestSaveSettingsPrivacyOfflineKeepsFile`, `TestAutostartRefusesSymlink`; T6 `TestPrefsSaveFailureReverts`.
3. `start at login` from a plain binary, an AppImage (`$APPIMAGE`), Flatpak and a `go run` temp binary, with spaces/quotes/`%` in the path — a valid Desktop Entry `Exec`, or a clear refusal for temp binaries; disabling removes only our file; T2 `TestAutostartExec`, `TestDesktopEntryQuoting`.
4. An incoming call while the window is hidden, answered from the notification, then hung up by the peer — ring stops at once, the notification is withdrawn, the overlay shows "Active" then hides after the call ends, no ring loop survives; T5 `TestCallNotifyLifecycle`, `TestRingStopsOnStateChange`.
5. Custom CSS that fails to parse, exceeds 1 MiB or hides the whole window — the previous layer stays, the error is shown, and `WHATS4LINUX_SAFE_CSS=1` starts without it; T7 `TestCustomCSSParseErrorKeepsLayer`, `TestSafeCSSEnv`.

## Decisions for the controller (flagged, not decided)

- **G1 — Attach menu entries (blocks the poll and contact dialogs).** React opens `PollDialog` and `ContactShareDialog` from the composer's attach menu ("📷 Photos & videos", "📄 Document", "📊 Poll", "👤 Contact" — `ChatInput.tsx`). C3 gives the attach *button* slot to M4 (`attach*.go`) but no way for M6 to add menu items. Proposal (C3 amendment in `composerslots.go`):
  ```go
  type AttachMenuItem struct {
  	ID, Label string // Label is a msgid; rendered with i18n.T
  	Icon      *iconDef
  	Order     int // M4: "media" 10, "document" 20; M6: "poll" 30, "contact" 40
  	Visible   func(h *Host, chat model.Chat) bool // nil = always
  	Activate  func(h *Host, chat model.Chat)
  }
  func registerAttachMenuItem(it AttachMenuItem)
  func attachMenuItems(h *Host, chat model.Chat) []AttachMenuItem // pure filter + order; M4's attach button renders these
  ```
  Without it, T3/T4 still build and test their dialogs (screenshot actions open them) but users cannot reach them.
- **G2 — `model.Settings` fields M6 needs that C1 does not have** (append to `capabilities_settings.go`, `Validate`, `DefaultSettings`, C2 fake):
  `Renderer string // "" = app default (cairo); "cairo" | "gl" | "ngl" | "vulkan"; applies on restart; GSK_RENDERER overrides` and `SecurityNotifications bool // default false (React's toggle)`; plus an optional capability `type Reconnector interface{ Reconnect(ctx context.Context) error }` for React Advanced's "Re-initialize connection". Without them: the renderer row, the security-notifications toggle and the re-initialize button are hidden (reported), everything else unchanged.
- **G3 — Backend raw-event hook.** Three React toggles need whatsmeow events the shared `handler.go` drops: privacy changed on the phone (`*events.PrivacySettings`), security code changes (`*events.IdentityChange`), reactions to our messages and statuses (`*events.Message` with `ReactionMessage`, "Show reaction notifications", "Status reactions"). Proposal (C1 amendment, mirrors `registerEnricher`): `func registerEventHook(name string, f func(b *Backend, evt any))` (init only; panics on dup/empty/nil) and `handleSessionEvent` calls every hook in name order after its built-in switch, recovering and logging a panic. Without it: privacy is refreshed only when Settings opens, and the reaction, status-reaction and security-notification toggles are hidden (reported).
- **G4 — Ownership grants** (files no other milestone claims; each with its existing test files): `internal/backend/notifications.go` (preview privacy, sound/notification split, settings event on the tray toggle), `internal/ui/gtk/notify.go` (incoming sound, banner gate), new `internal/settings/snapshot.go` (locked copy/update accessors — `GetSettings` returns the live map without a lock), new `cmd/prefs_boot.go` plus small edits to `cmd/run.go` and `cmd/renderer.go` (boot language, saved theme, renderer pref), new `internal/ui/gtk/css/contactshare.css`.
- **Reported, no decision needed:** (a) spell check is **hidden** — `gspell` is GTK3-only and `libspelling` (GTK4) only attaches to a `GtkSourceBuffer` (needs GtkSourceView 5 plus cgo bindings gotk4 v0.3.1 lacks), while the composer is a plain `GtkTextView`; (b) the language list shows only languages with catalogs — English now; React's list named Spanish and French without translations; (c) "Disable link previews": this app never generates previews for links it sends, so the switch is persisted and documents that; M3 must keep honouring `Prefs().DisableLinkPreviews` if it ever generates them; (d) "Block unknown account messages" maps to whatsmeow privacy category `defense` (`on_standard`/`off`) — T2 verifies against whatsmeow's history/WhatsApp Web strings and reports if it is `messages` instead; (e) React has no wallpaper or archive settings, so none are added; (f) polls and contact cards sent from the dialogs do not play the outgoing sound (only composer sends do, via the T8 accessory).

## File ownership (M6)

| Task | Backend / other Go (create unless noted) | UI (`internal/ui/gtk`) | CSS | View / i18n / fake |
|---|---|---|---|---|
| T1 | `poll_service.go`, `enrich_poll.go`, `contacts_share.go`, `enrich_contact.go`, `calls_service.go` + tests | — | — | fake `polls.go`, `contactshare.go`, `calls.go`, `fixtures_m6.go` (modify) |
| T2 | `settings_service.go`, `settings_store.go`, `privacy_settings.go`, `autostart.go`, `settings_reconnect.go` (G2), modify `notifications.go` (G4); `internal/settings/snapshot.go` (G4) + tests | — | — | fake `settings.go` (modify) |
| T3 | — | `poll_card.go`, `poll_dialog.go`, `poll_votes.go`, `poll_hooks.go` + tests | `poll.css` | `internal/view/poll.go` |
| T4 | — | `contactshare_dialog.go`, `contactshare_card.go`, `contactshare_filter.go`, `contactshare_hooks.go` + tests | `contactshare.css` | — |
| T5 | — | `call_overlay.go`, `call_devices.go`, `call_header.go`, `call_notify.go`, `call_sound.go`, `call_state.go`, `call_hooks.go` + tests | `call.css` | — |
| T6 | — | `settings_page.go`, `settings_widgets.go`, `settings_general.go`, `settings_chats.go`, `settings_notifications.go`, `settings_privacy.go`, `settings_account.go`, `settings_help.go`, `settings_logout.go`, `settings_shortcuts.go`, `settings_prefs.go`, `settings_fontscale.go`, `settings_hooks.go` + tests | `settings.css` | `internal/view/settings.go`, `internal/i18n/catalog_doc.go`, `catalog_lint_test.go` |
| T7 | — | `settings_advanced.go`, `settings_customcss.go`, `theme_selector.go`, `theme_selector_css.go` + tests | `settings.css` (append; T6 done) | — |
| T8 | backend `settings_hooks.go` (G3), modify `notifications.go` (after T2); `cmd/prefs_boot.go`, modify `cmd/run.go`, `cmd/renderer.go` (G4) | `settings_sounds.go`, `settings_emoji.go`, `settings_emoji_table.go`, modify `notify.go` (G4) + tests | — | — |
| T9 | fixes only | fixes only | — | `README.md`, `docs/verification/m6-checklist.md` |

---

## Waves

| Wave | Tasks (parallel within a wave, one worktree each) |
|---|---|
| A | T1 (backend: polls, contact share, calls) ‖ T2 (backend: settings, privacy, autostart) ‖ T3 (UI: polls) ‖ T4 (UI: contact share) ‖ T5 (UI: calls + sound player) ‖ T6 (UI: settings page, screens, prefs, font scale) |
| B | T7 (UI: Advanced — custom CSS, theme colours, re-initialize) ‖ T8 (notification prefs, sounds, emoji replacement, boot prefs, event-hook features) |
| C | T9 (integration, screenshots, checklist) |

Wave A tasks touch disjoint files; T1 and T2 share `internal/backend` (and T3–T6 share `internal/ui/gtk`) only through new, prefixed files. Wave B starts from the merged wave A: T7 needs T6's settings screen registry; T8 needs T5's sound player and T2's `notifications.go`/`snapshot.go`. UI tasks code against the C fakes, so wave A UI does not wait for T1/T2.

---
### Task T1: Backend — PollService, ContactShare, CallService

**Files:** Create `internal/backend/poll_service.go`, `enrich_poll.go`, `contacts_share.go`, `enrich_contact.go`, `calls_service.go`; tests `poll_service_test.go`, `enrich_poll_test.go`, `contacts_share_test.go`, `enrich_contact_test.go`, `calls_service_test.go`. Modify (only if a C2 behaviour is missing) `internal/fake/polls.go`, `contactshare.go`, `calls.go`, `fixtures_m6.go`. Read-only: `poll.go` (`SendPollVote`, `handlePollVote`), `messages.go` (`Send`, `sendAndStore`, `OutPoll`), `contacts.go` (`Contacts`), `calls.go`, `internal/voip`, `internal/store/polls.go`.

**Interfaces** (exact):
```go
// poll_service.go
var _ model.PollService = (*Backend)(nil)
// SendPoll validates p (model.ErrInvalid, no network on failure) and sends it
// through Send(OutPoll); the result carries Poll (enriched). Network + disk.
func (b *Backend) SendPoll(ctx context.Context, chatID string, p model.NewPoll) (model.Message, error)
// PollDetails reads the stored poll with every vote (withdrawn votes have
// empty Options). Unknown poll → model.ErrNotFound (wrapped). Disk only.
func (b *Backend) PollDetails(ctx context.Context, chatID, pollID string) (model.Poll, error)
func pollFromStore(p store.Poll, ownJID string) model.Poll // pure: Question=Name, VoterID canonical, FromMe = VoterID == ownJID, At = UpdatedAt; copies slices

// enrich_poll.go
func init() { registerEnricher("poll", enrichPolls) }
func enrichPolls(b *Backend, chatID string, msgs []model.Message) // KindPoll && Poll == nil → one PollsFor query for the batch

// contacts_share.go
var _ model.ContactShare = (*Backend)(nil)
// ShareableContacts: address-book contacts with a phone number (Contacts),
// deduplicated by JID, sorted by fold-cased DisplayName then JID.
func (b *Backend) ShareableContacts(ctx context.Context) ([]model.Contact, error)
// SendContactCard sends one vCard 3.0 (pending first, like Send); result has Kind
// KindContact, Text "<name>\n+<digits>" (what convert produces) and Contact set.
func (b *Backend) SendContactCard(ctx context.Context, chatID string, c model.Contact) (model.Message, error)
func contactDigits(c model.Contact) (string, error) // JID user of a PN JID, else digits of Phone; 5..15 digits else model.ErrInvalid
func vcardEscape(s string) string                   // RFC 6350 §3.4: \ → \\, , → \,, ; → \;, CR/LF → \n
func buildVCard(name, digits string) string          // BEGIN:VCARD/VERSION:3.0/N:;<name>;;;/FN:<name>/TEL;type=CELL;type=VOICE;waid=<d>:+<d>/END:VCARD, CRLF-free "\n"
func sortShareContacts(cs []model.Contact)

// enrich_contact.go
func init() { registerEnricher("contact", enrichContacts) }
func enrichContacts(b *Backend, chatID string, msgs []model.Message) // KindContact && Contact == nil
// parseContactText rebuilds a card from the stored text (convert.contactLines:
// a name line, then an optional TEL line, per contact). A line is a phone when
// it matches ^\+?[0-9][0-9 ().-]{3,}$; a phone without a preceding name uses
// the phone as Name; JID = "<digits>@s.whatsapp.net" for 5..15 digits.
// DisplayName = first contact's Name. Empty text → zero card.
func parseContactText(text string) model.ContactCard

// calls_service.go
var _ model.CallService = (*Backend)(nil)
var listAudioDevices = voip.ListAudioDevices // seam (malgo) for tests
// ListAudioDevices lists inputs/outputs (the voip manager's when attached, so
// InputID/OutputID are the selected ones). Honours ctx while malgo enumerates
// (runs in a goroutine; ctx.Done → ctx.Err()). Audio I/O; never on the main thread.
func (b *Backend) ListAudioDevices(ctx context.Context) (model.AudioDevices, error)
func audioDevicesFrom(d voip.AudioDevices) model.AudioDevices // pure; keeps order; the voip "Default" entry stays ID "" Default true
```
Notes: `SendPollVote`, `PlaceCall`, `AnswerCall`, `RejectCall`, `HangUp`, `CurrentCall`, `SetAudioInput`, `SetAudioOutput` already exist with the interface's signatures (verify; compile assertion proves it). `SendPollVote` publishes `EventMessageUpdate` without `Message` — the UI re-reads with `PollDetails` (T3); `poll.go` is not edited. The existing `SendContact` (unescaped vCard) is left alone; report it as a follow-up.

- [ ] **Step 1: Failing tests** (fake `waClient`, `m6pTest…` helpers): `TestSendPollValidates` (1 option, 13, duplicate, empty question, 256-rune question → `ErrInvalid`, no `SendMessage` call), `TestSendPollStoresAndEnriches` (stored poll row, result `Poll` options/selectable, pending echo then sent), `TestSendPollSingleVsMulti` (SelectableCount 1 / 0 reach `BuildPollCreation`), `TestPollDetails` (votes incl. withdrawn, FromMe, unknown → `errors.Is(err, model.ErrNotFound)`, closed backend, cancelled ctx), `TestPollFromStoreCopies`, `TestEnrichPollsBatch` (one query for N polls, non-poll untouched, existing pointer kept, store error leaves nil), `TestShareableContacts` (non-PN skipped, dedupe, sort with emoji/Devanagari/Arabic/no name → phone, not logged in → error), `TestContactDigits` (PN JID, LID with phone, LID without phone → `ErrInvalid`, 4 and 16 digits), `TestVCardEscape` (`\ , ;` CR LF, multibyte untouched), `TestSendContactCard` (vCard bytes, Text format, Contact aux, name with newline/semicolon, ctx cancel), `TestParseContactText` (single, three cards, card without phone, phone-only line, blank lines, 64 KiB text), `TestEnrichContacts`, `TestListAudioDevices` (seam returns lists; manager selection; seam error; ctx cancelled while enumerating returns promptly; closed backend), `TestAudioDevicesFrom`, `TestCallServiceAssertion`.
- [ ] **Step 2:** Implement. Map store `ErrNotFound` to `model.ErrNotFound` with `%w`. `SendContactCard` reuses `sendAndStore` and then `b.enrich(chatID, msgs)` on the result. Godoc on every exported method (threading, events that follow, errors).
- [ ] **Step 3:** Fake parity check: run the same table against `*fake.Backend` where meaningful (`SendPoll` validation, `PollDetails` unknown ID, `SendContactCard` result shape); fix `internal/fake/{polls,contactshare,calls}.go` if they differ from the backend contract (fake `SendPollVote` emits `EventMessageUpdate` with the new `Message` per C2 — keep).
- [ ] **Step 4:** `go vet ./... && go test -race -cover ./internal/backend/ ./internal/fake/` → both ≥ 95 %; `go test -race ./...` green.
- [ ] **Step 5:** Report (method list, coverage, fake changes, `SendContact` follow-up). Controller commits `feat(backend): polls, contact cards and audio devices capabilities`.

### Task T2: Backend — SettingsService, privacy, autostart, notification prefs

**Files:** Create `internal/backend/settings_service.go`, `settings_store.go`, `privacy_settings.go`, `autostart.go`, `settings_reconnect.go` (only with G2); tests `settings_service_test.go`, `settings_store_test.go`, `privacy_settings_test.go`, `autostart_test.go`, `settings_reconnect_test.go`. Modify `internal/backend/notifications.go` (G4). Create `internal/settings/snapshot.go`, `snapshot_test.go` (G4). Modify `internal/fake/settings.go` only to match the contract below (no file I/O in the fake).

**Interfaces** (exact):
```go
// internal/settings/snapshot.go (G4)
func Snapshot() map[string]any                  // locked shallow copy of app_settings.json data (nil-safe, never the live map)
func Update(f func(m map[string]any)) error      // locked copy-on-write: f edits a copy; persisted atomically (writeLocked); memory unchanged on error; keeps notifications_enabled unless f sets it
func ShowPreviews() bool                         // cached like GetNotificationsEnabled (atomic; default true); refreshed by LoadSettings/SaveSettings/Update from key "showPreviews"
func ReadCustomCSS() (string, error)             // custom.css; missing → "", nil; refuses a symlink (ErrSymlink)
func WriteCustomCSS(css string) error            // temp file + fsync + rename, 0600, refuses a symlinked target
var ErrSymlink = errors.New("settings: refusing to follow a symlink")

// settings_store.go (pure)
const ( // app_settings.json keys (React names where React had the setting)
	keyTheme = "theme"; keyThemeColors = "themeColors"; keyReadReceipts = "readReceipts"; keyBlockUnknown = "blockUnknown"
	keyDisableLinkPreviews = "disableLinkPreviews"; keyShowPreviews = "showPreviews"; keyShowReactionNotifications = "showReactionNotifications"
	keyStatusReactions = "statusReactions"; keyCallNotifications = "callNotifications"; keyIncomingCallSounds = "incomingCallSounds"
	keyIncomingSounds = "incomingSounds"; keyOutgoingSounds = "outgoingSounds"; keyStartAtLogin = "startAtLogin"
	keyMinimizeToTray = "minimizeToTray"; keyLanguage = "language"; keyFontScale = "fontScale"; keySpellCheck = "spellCheck"
	keyReplaceTextWithEmojis = "replaceTextWithEmojis"; keyEnterIsSend = "enterIsSend"
	keyRenderer = "renderer"; keySecurityNotifications = "securityNotifications" // G2
)
// settingsFromMap decodes with per-field fallback to model.DefaultSettings():
// wrong JSON types, out-of-range values and invalid colours fall back field by
// field (a hand-edited file never fails a load). MessageNotifications is NOT
// read here (the notifications_enabled switch owns it).
func settingsFromMap(m map[string]any) model.Settings
// settingsToMap returns a copy of base with s's fields written (unknown keys
// kept; notifications_enabled untouched). ThemeColors nil → key deleted.
func settingsToMap(base map[string]any, s model.Settings) map[string]any

// privacy_settings.go
type privacyClient interface { // satisfied by waAdapter via the embedded *whatsmeow.Client
	TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error)
	SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error)
}
type privacyState struct{ ReadReceipts, BlockUnknown bool }
func privacyFrom(p types.PrivacySettings) (st privacyState, known bool) // ReadReceipts: all→true, none→false; BlockUnknown: defense on_standard→true, off→false; undefined → known=false
// fetchPrivacy asks the server (ignoreCache=true, ≤ 5 s). ErrNotReady when not
// logged in or offline; model.ErrUnsupported when the client lacks privacyClient.
func (b *Backend) fetchPrivacy(ctx context.Context) (privacyState, error)
// applyPrivacy sends only the changed categories (read receipts first). On a
// failure the already-applied category is rolled back best effort and the error returned.
func (b *Backend) applyPrivacy(ctx context.Context, old, next privacyState) error

// autostart.go
const desktopID = "net.lugvitc.whats4linux" // == gtkui.AppID (test reads packaging/…/net.lugvitc.whats4linux.desktop)
type autostart struct {
	dir    string                  // $XDG_CONFIG_HOME/autostart (absolute) or ~/.config/autostart
	exe    func() (string, error)  // os.Executable
	getenv func(string) string
}
func newAutostart(getenv func(string) string, exe func() (string, error)) autostart
func (a autostart) Path() string
func (a autostart) Enabled() bool        // a regular file (not a symlink) carrying "X-Whats4Linux-Autostart=true"
func (a autostart) Set(on bool) error    // on: MkdirAll 0755, temp+rename 0644, refuses symlinked dir/target; off: removes only our file; idempotent
// autostartExec: $APPIMAGE (absolute, exists) wins; inside Flatpak (/.flatpak-info or FLATPAK_ID) → "flatpak run net.lugvitc.whats4linux";
// else EvalSymlinks(os.Executable()); a binary under os.TempDir() or a Go build cache ("go-build") → model.ErrUnsupported.
func autostartExec(getenv func(string) string, exe func() (string, error), exists func(string) bool) (string, error)
func quoteExecArg(s string) string // Desktop Entry spec: quote when reserved chars, escape " ` $ \ inside quotes, then % → %%, then string-escape \ → \\
func desktopEntry(exec string) string // [Desktop Entry] Type=Application, Name=Whats4Linux, Exec, Icon=net.lugvitc.whats4linux, Terminal=false, X-GNOME-Autostart-enabled=true, X-Whats4Linux-Autostart=true

// settings_service.go
var _ model.SettingsService = (*Backend)(nil)
var settingsSvcMu sync.Mutex // serialises Save/Load-with-sync (process-wide, like the settings package)
var newAutostartFn = func() autostart { return newAutostart(os.Getenv, os.Executable) } // seam
// LoadSettings: file values (settingsFromMap(settings.Snapshot())), MessageNotifications = switch,
// StartAtLogin = autostart.Enabled(), privacy from the server when logged in and online
// (fetchPrivacy; on success a differing value is persisted and EventSettingsChanged published;
// on failure the stored values are returned without error). Works before login.
func (b *Backend) LoadSettings(ctx context.Context) (model.Settings, error)
// SaveSettings: Validate (ErrInvalid) → diff against the stored settings → privacy
// (applyPrivacy; error → nothing persisted) → autostart (error → privacy rolled back, nothing persisted)
// → notifications switch (SetNotificationsEnabled when MessageNotifications changed) → settings.Update
// → EventSettingsChanged{Settings: &copy}. ctx cancellation before persisting aborts cleanly.
func (b *Backend) SaveSettings(ctx context.Context, s model.Settings) error
func (b *Backend) CustomCSS(ctx context.Context) (string, error)        // ReadCustomCSS
func (b *Backend) SetCustomCSS(ctx context.Context, css string) error  // > model.MaxCustomCSS → ErrInvalid; WriteCustomCSS
// localSettings is LoadSettings without network (used after the tray toggle).
func (b *Backend) localSettings() model.Settings
// publishSettings publishes EventSettingsChanged with a fresh copy.
func (b *Backend) publishSettings(s model.Settings)

// settings_reconnect.go (G2)
var _ model.Reconnector = (*Backend)(nil)
// Reconnect drops the WhatsApp connection and lets the connection supervisor
// redial at once (backoff reset). ErrNotReady when not logged in. Network.
func (b *Backend) Reconnect(ctx context.Context) error
```
`notifications.go` changes (G4): `notificationFor` uses `i18n.T("New message")` as the body when `!settings.ShowPreviews()` (title unchanged); `SetNotificationsEnabled` additionally calls `b.publishSettings(b.localSettings())` so a tray toggle updates an open Settings page. No change to `notifyRule` in this task (the sound/banner split is T8).

- [ ] **Step 1: Failing tests** (`m6sTest…` helpers; temp `misc.ConfigDir` + `settings.LoadSettings`; test-local `privacyWA` type embedding `*fakeWA` adding the two privacy methods): settings pkg `TestSnapshotIsCopy`, `TestUpdateCopyOnWriteAndPersist` (write failure leaves memory/file), `TestUpdateKeepsNotificationSwitch`, `TestShowPreviewsCached`, `TestCustomCSSSymlinkRefused`, `TestWriteCustomCSSAtomic0600`, `-race TestSnapshotConcurrent` (Snapshot vs SetNotificationsEnabled vs Update); backend `TestSettingsMapRoundTrip`, `TestSettingsFromMapFallbacks` (wrong types, fontScale 85, theme "blue", colour "#12345", 65 groups, language with space, renderer "metal", missing keys, nil map), `TestSettingsToMapKeepsUnknown`, `TestPrivacyFrom`, `TestApplyPrivacyOnlyChanged`, `TestApplyPrivacyRollback`, `TestLoadSettingsOfflineUsesFile`, `TestLoadSettingsSyncsServer` (differs → persisted + event), `TestLoadSettingsBeforeLogin`, `TestSaveSettingsValidates`, `TestSaveSettingsPrivacyOfflineKeepsFile` (bytes identical), `TestSaveSettingsAutostartFailureRollsBackPrivacy`, `TestSaveSettingsNotificationSwitch` (tray state message sent, `EventNotificationsToggled` + `EventSettingsChanged`), `TestSaveSettingsEventCopy` (mutating the event's ThemeColors does not change stored), `TestSaveSettingsCancelled`, `TestCustomCSSLimit` (MaxCustomCSS and +1), `TestAutostartExec` (plain, symlinked binary, `$APPIMAGE`, relative `$APPIMAGE` ignored, Flatpak, temp dir, go-build cache), `TestDesktopEntryQuoting` (space, `"`, `` ` ``, `$`, `\`, `%`, unicode), `TestAutostartSetEnabled` (on/off/idempotent, foreign file with same name not removed), `TestAutostartRefusesSymlink` (target and dir), `TestDesktopIDMatchesPackaging`, `TestNotificationPreviewPrivacy`, `TestTrayTogglePublishesSettings`, `TestReconnect` (G2; offline, logged out, supervisor redials once).
- [ ] **Step 2:** Verify the `BlockUnknown` mapping: read whatsmeow's git history for `PrivacySettingTypeDefense` / `Messages` and WhatsApp Web's label for each; use `defense` unless evidence says `messages`; put the evidence in the report and a godoc comment.
- [ ] **Step 3:** Implement. Fake (`internal/fake/settings.go`): ensure `SaveSettings` validates, stores a deep copy (ThemeColors), emits `EventSettingsChanged`, `SetCustomCSS` enforces `MaxCustomCSS`, `Reconnect` (G2) emits `EventStatus` Connecting → Connected.
- [ ] **Step 4:** `go vet ./... && go test -race -cover ./internal/backend/ ./internal/settings/ ./internal/fake/` → each ≥ 95 %; `go test -race ./...` green.
- [ ] **Step 5:** Report (key list, privacy evidence, coverage). Controller commits `feat(backend): settings service with privacy, autostart and preview privacy`.

### Task T3: UI — poll card, create-poll dialog, poll votes panel

**React:** `components/chat/PollCard.tsx`, `PollDialog.tsx`, `PollVotesSidebar.tsx`, attach menu in `ChatInput.tsx`.

**Files:** Create `internal/view/poll.go`, `internal/view/poll_test.go`; `internal/ui/gtk/poll_card.go`, `poll_dialog.go`, `poll_votes.go`, `poll_hooks.go`, `poll_test.go` (pure), `poll_gtk_test.go`; `internal/ui/gtk/css/poll.css`.

**Interfaces** (exact):
```go
// internal/view/poll.go (pure; strings via i18n)
type PollTally struct {
	Counts  []int              // per option: valid votes (≥ 1 option) naming it
	Total   int                // voters with ≥ 1 option
	Percent []int              // round(100*count/Total); all 0 when Total == 0
	Voters  [][]model.PollVote // per option, ordered by (At, VoterID)
	Winners []bool             // count == max && max > 0
}
func TallyPoll(p model.Poll) PollTally                 // votes naming unknown options are ignored for that option
func MyPollChoice(p model.Poll) []int                  // option indexes of our (FromMe) vote, ascending; none → nil
// NextPollSelection applies React's toggleOption: single choice (selectable == 1)
// toggles between {i} and {}; multi adds/removes; adding beyond selectable (> 1) → ok=false.
func NextPollSelection(selectable int, current []int, clicked int) (next []int, ok bool)
func PollOrderByCount(counts []int) []int              // option indexes, count desc, stable
func PollSubtitle(selectable int) string               // "Select one" | "Select one or more"
func PollVotesSummary(total, members int) string        // members > 0: "%d of %d members voted"; else total > 0: N("%d vote","%d votes"); else ""
func PollVoteCount(n int) string                        // N("%d vote", "%d votes", n)
func VoteTimeLabel(at, now time.Time) string            // "Today at 15:04" | "Yesterday at 15:04" | "2/1/2006 15:04" (local); zero → ""
// PollDraft builds the poll to send from the dialog fields: trims, drops empty
// options, SelectableCount 0 when multiple else 1, then NewPoll.Validate.
func PollDraft(question string, options []string, multiple bool) (model.NewPoll, error)

// internal/ui/gtk/poll_card.go
type pollPart struct{ /* root, question/subtitle labels, option rows (button, indicator, label, voter avatars ≤ 2, "+N", count, progress bar), error label, "View votes" button; bound msg; sending bool; optimistic []int */ }
func newPollPart(h *Host) BubblePart
func (p *pollPart) Root() gtk.Widgetter
func (p *pollPart) Bind(b BubbleBinding) bool // false when b.Msg.Poll == nil (placeholder text shows)
func (p *pollPart) Unbind()
func pollVoteError(err error) string // pure: ErrNotFound → "This poll is no longer available"; offline/not ready → "You're offline"; else "Couldn't send your vote"

// internal/ui/gtk/poll_votes.go
const pollVotesPanelPrefix = "poll-votes:"
func openPollVotes(h *Host, chat model.Chat, msgID string) // SidePanel{ID: prefix+msgID, Title: i18n.T("Poll details")}
func pollMemberCount(ctx context.Context, b model.Backend, chat model.Chat) int // GroupService.ParticipantCount → GroupMembers len → direct 2 → 0; off-thread only

// internal/ui/gtk/poll_dialog.go
func openPollDialog(h *Host, chat model.Chat) // modal gtk.Window transient for h.Window(); one at a time

// internal/ui/gtk/poll_hooks.go
func refreshPoll(h *Host, ev model.Event) // EventMessageUpdate, Message == nil, loaded message is KindPoll → PollDetails off-thread → h.UpdateMessage(..., m.Poll = &p) and refresh an open votes panel for it
```
Behaviour:
- Card (React `PollCard`): question, subtitle, one row per option (round indicator for single choice, rounded square with check icon for multi; selected row border accent), voter avatars (`NewAvatar`, 22 px, max 2) + "+N", count, progress bar when any vote exists; error line; "View votes" enabled once we have voted. A click computes `NextPollSelection`; ignored while `sending`; optimistic selection shown; `PollService.SendPollVote` off-thread; success → selection stays (the update event brings tallies); failure → selection reverts to `MyPollChoice`, error shown. Rebinding to the same message while sending keeps the optimistic selection; a different message resets state. Keyboard: rows are focusable buttons (Space/Enter vote).
- Votes panel (React `PollVotesSidebar`): question, `PollVotesSummary`, options in `PollOrderByCount` order with "N votes ★" pill (winner style), voter rows (40 px avatar, name — "You" for FromMe, else `h.Name`, else "+digits" — and `VoteTimeLabel`), "No votes yet". Member count fetched off-thread. Refreshes live (refreshPoll) while open; closes when the chat switches (C3 does).
- Dialog (React `PollDialog`): "Create poll", question entry (autofocus, max 255 chars), option entries ("Option N", max 100 chars, × remove when > 2, "+ Add option" while < 12, Enter in the last option adds one), "Allow multiple answers", inline error (only after the user typed: duplicates "Options must be different"), Cancel / "Send poll" (sensitive iff `PollDraft` ok) → "Sending…" → `PollService.SendPoll` off-thread → close on success, error line on failure. Escape closes the dialog only.

Registrations (Appendix A IDs): bubble part `poll` (`SlotContent`, `Kinds: {KindPoll}`, `Caption: CaptionHidden`); message action `poll-results` ("View votes", Order 60, Visible: KindPoll && Poll != nil && we voted or any vote exists); event handler `EventMessageUpdate`/`poll-refresh`; attach item `poll` (G1; Visible when the backend implements `model.PollService` and the chat is not a channel); screenshot actions `poll-dialog` (opens the dialog for `M6GroupID`, fills a question and three options) and `poll-votes` (selects `M6GroupID`, opens the panel for `M6MsgPollSingle`).

- [ ] **Step 1: Failing tests (pure):** `TestTallyPoll` (no votes, withdrawn votes, unknown option names, ties → two winners, percent rounding 1/3), `TestMyPollChoice`, `TestNextPollSelection` (single toggle on/off/switch, multi add/remove, limit 2 reached → ok=false, selectable 0 unlimited, clicked out of range → ok=false), `TestPollOrderByCount` (stable), `TestPollVotesSummary`, `TestVoteTimeLabel` (today, yesterday, older, zero, DST boundary), `TestPollDraft` (trim, empty options dropped, < 2, 13, duplicates after trim, 255/256 runes, multibyte), `TestPollVoteError`, `TestRefreshPollIgnores` (Message set, unknown message, non-poll).
- [ ] **Step 2: Failing display tests:** `TestPollCardBind` (single/multi/no votes fixtures; nil Poll → part hidden), `TestPollVoteInFlightRebind` (recorder backend blocks `SendPollVote`; second click ignored; rebind with an updated Poll keeps optimistic state; failure reverts), `TestPollCardRecycle` (poll ↔ text row), `TestPollVotesPanel` (order, winner pill, "You", live refresh, member count), `TestPollDialogValidation` (send insensitive until valid; add/remove limits; Escape closes only the dialog), `TestPollDialogSend` (SendPoll args, close on success, error stays open).
- [ ] **Step 3:** Implement; CSS in `poll.css` with `poll-` classes, light and dark (`.dark` ancestor), colours from React (accent `#21c063`, winner `#005c4b`).
- [ ] **Step 4:** `go test -race -cover ./internal/view/` (≥ 95 %), non-race `go test ./internal/ui/gtk/ -run 'Poll'`; pure helpers in `poll_*.go` ≥ 95 %. Screenshots: `m6-poll-cards-{light,dark}.png` (`--select <M6GroupID>`), `m6-poll-dialog-light.png` (`--show poll-dialog`), `m6-poll-votes-dark.png` (`--show poll-votes`).
- [ ] **Step 5:** Report. Controller commits `feat(ui): poll cards, create-poll dialog and votes panel`.

### Task T4: UI — contact share dialog and contact card

**React:** `components/chat/ContactShareDialog.tsx` (dialog), attach menu in `ChatInput.tsx`. React showed shared contacts as text; the card follows WhatsApp Web (name, phone, avatar initials) — React-gap ruling, like M2's typing header.

**Files:** Create `internal/ui/gtk/contactshare_dialog.go`, `contactshare_card.go`, `contactshare_filter.go`, `contactshare_hooks.go`, `contactshare_filter_test.go`, `contactshare_gtk_test.go`; `internal/ui/gtk/css/contactshare.css` (G4).

**Interfaces** (exact):
```go
// contactshare_filter.go (pure)
// filterShareContacts keeps contacts whose fold-cased DisplayName contains the
// fold-cased query; a query of digits (spaces, +, -, () ignored) also matches
// phone digits. Empty/blank query → a copy of all. Never mutates cs.
func filterShareContacts(cs []model.Contact, query string) []model.Contact
func contactCardTitle(card model.ContactCard) string // 0 → "Contact"; 1 → name; n → Tf/N "%s and %d other contact(s)"
func contactShareError(err error) string              // ErrInvalid → "This contact has no phone number"; offline → "You're offline"; else "Couldn't share the contact"

// contactshare_dialog.go
func openContactShareDialog(h *Host, chat model.Chat) // modal; ShareableContacts off-thread; GtkListView (virtualised) of rows

// contactshare_card.go
type contactCardPart struct{ /* rows: Avatar (initials, 40 px), name, phone; "Copy number" button per contact */ }
func newContactCardPart(h *Host) BubblePart
```
Behaviour: dialog "Share contact" with search entry (autofocus), spinner while loading, "Failed to load contacts" / "No contacts found", rows (name + phone, spinner on the row being sent, all rows insensitive while sending); a click → `ContactShare.SendContactCard` off-thread → close on success, error line on failure; Escape closes the dialog only. Card: `Bind` false when `Msg.Contact == nil`; up to 3 contact rows then "+N more"; "Copy number" puts "+digits" on the clipboard and toasts "Number copied".

Registrations: bubble part `contact-card` (`SlotContent`, `Kinds: {KindContact}`, `Caption: CaptionHidden`); attach item `contact` (G1; Visible when the backend implements `model.ContactShare`); screenshot action `contact-share` (opens the dialog for `M6GroupID` and types "a" into the search).

- [ ] **Step 1: Failing tests (pure):** `TestFilterShareContacts` (case folding incl. Turkish İ/ı and German ß, emoji, Devanagari, Arabic, digits query with formatting, no match, blank, input not mutated, 10 000 contacts under 50 ms), `TestContactCardTitle`, `TestContactShareError`.
- [ ] **Step 2: Failing display tests:** `TestContactShareDialogLoad` (spinner → rows; error path), `TestContactShareSearch`, `TestContactShareSend` (args, close on success, error keeps open, double click sends once), `TestContactCardBind` (one card, three cards, nil Contact → hidden, recycle to text).
- [ ] **Step 3:** Implement; `contact-share-` / `contact-card-` CSS classes, light/dark.
- [ ] **Step 4:** non-race `go test ./internal/ui/gtk/ -run 'ContactShare|ContactCard'`; `contactshare_filter.go` ≥ 95 %. Screenshots: `m6-contact-cards-{light,dark}.png` (`--select <M6GroupID>`, scrolled to `M6MsgContacts`), `m6-contact-share-light.png` (`--show contact-share`).
- [ ] **Step 5:** Report. Controller commits `feat(ui): contact sharing and contact cards`.

### Task T5: UI — call overlay, call button, device pickers, incoming-call notification, sound player

**React:** `components/chat/CallOverlay.tsx` (overlay at the bottom of the sidebar, device lists, Answer/Reject/Hang up), `ChatHeader.tsx` (call icon).

**Files:** Create `internal/ui/gtk/call_state.go` (pure), `call_sound.go`, `call_overlay.go`, `call_devices.go`, `call_header.go`, `call_notify.go`, `call_hooks.go`; tests `call_state_test.go`, `call_sound_test.go`, `call_gtk_test.go`; `internal/ui/gtk/css/call.css`.

**Interfaces** (exact):
```go
// call_state.go (pure)
func callVisible(c model.Call) bool                     // State != "" && != CallStateIdle
func callRinging(c model.Call) bool                     // Ringing && Direction == CallIncoming
func callStatusText(c model.Call) string                 // ringing incoming → "Incoming call"; else per state: "Calling", "Ringing", "Connecting", "Active", "Ended", "Waiting room"; unknown → state with "_"→" ", capitalised
func callDisplayName(c model.Call, chatName string) string // chatName, c.Name, "+digits" of PeerJID, "Unknown"
type callButton int
const (callAnswer callButton = iota; callReject; callHangUp)
func callButtons(c model.Call) []callButton              // ringing incoming → Answer, Reject; ended/idle → none; else HangUp
type callDeviceRow struct{ ID, Label string; Active bool }
func callDeviceRows(list []model.AudioDevice, selected string) []callDeviceRow // ID "" → "System default"; exactly one Active (selected, else the "" entry)
func callShouldNotify(c model.Call, s model.Settings, windowActive bool) bool // ringing incoming && s.CallNotifications && !windowActive
func callShouldRing(c model.Call, s model.Settings) bool                     // ringing incoming && s.IncomingCallSounds

// call_sound.go (also used by T8)
type soundKind int
const (soundRing soundKind = iota; soundIncoming; soundOutgoing)
func synthTone(k soundKind) []byte // pure, deterministic 16-bit mono 22 050 Hz WAV: ring = two 440/480 Hz bursts (2 s period), incoming = 2-note chime 180 ms, outgoing = single 120 ms blip; ≤ 200 KB
func soundCacheDir() (string, error) // <os.UserCacheDir>/whats4linux/sounds (0700; refuses a symlink)
// soundFile writes the WAV once (temp + rename, 0600, never through a symlink; rewritten when size differs). Off the main thread.
func soundFile(dir string, k soundKind) (string, error)
func playSound(h *Host, k soundKind)                 // main thread; files prepared off-thread on first use; one GtkMediaFile per kind, restarted; media backend error → gdk Display beep once per call
func loopSound(h *Host, k soundKind) (stop func())   // main thread; loops until stop (idempotent)

// call_overlay.go — React CallOverlay
type callOverlay struct{ /* root (hidden when !callVisible), avatar, name, status, chevron, revealer with output+input device lists, buttons; current model.Call */ }
func newCallOverlay(h *Host) gtk.Widgetter
func (o *callOverlay) apply(c model.Call)            // main thread; re-lists devices when InputID/OutputID change while open

// call_devices.go
func loadCallDevices(h *Host, done func(model.AudioDevices, error)) // ListAudioDevices off-thread (5 s timeout), done on main thread
// call_header.go
func placeCall(h *Host, chat model.Chat)              // refuses while a call is visible ("A call is already in progress"); PlaceCall off-thread; error toast "Couldn't start the call"
// call_notify.go
func callNotify(h *Host, c model.Call)                // GNotification id "call:"+c.ID, buttons Answer/Decline (app.call-answer, app.call-reject), default action presents the window; withdrawn when no longer ringing
```
Behaviour: overlay (React look) appears in the sidebar footer for any non-idle call: name (chat name via `h.Name`, else the rules above), status, device chevron (GtkRevealer slide, 300 ms like React's gsap), Output list then Input list with check marks; selecting calls `SetAudioOutput`/`SetAudioInput` off-thread (error toast, selection reverts); buttons per `callButtons` call `AnswerCall`/`RejectCall`/`HangUp` off-thread (insensitive while in flight). `ended` shows "Ended" for 2 s then hides unless a new call started. Header action `call` (Visible: `chat.Kind == ChatDirect` — `HeaderAction.Visible` gets no Host; `placeCall` toasts "Calls aren't available" when the backend lacks `model.CallService`). Ring: `loopSound(soundRing)` while `callShouldRing`; stopped on any other state, on logout and on shutdown. Notification per `callShouldNotify` (window active = `h.Window().IsActive()` and visible). App actions `call-answer`/`call-reject` installed by the startup hook. Startup also reads `CurrentCall()` off-thread (the `m6-call` scenario starts ringing).

Registrations: header action `call` (Order 10, replaces the decorative icon); sidebar footer `call-overlay`; event handlers `EventCall`/`call-overlay`, `EventCall`/`call-notify`, `EventLoggedOut`/`call-reset`; startup `call-state`; screenshot actions `call-devices` (expands the device lists) and `call-active` (answers the `m6-call` ringing call and waits for Active).

- [ ] **Step 1: Failing tests (pure):** `TestCallVisibleRinging`, `TestCallStatusText` (all states, unknown, `waiting_room`), `TestCallDisplayName`, `TestCallButtons`, `TestCallDeviceRows` (selected missing → default active, empty lists), `TestCallShouldNotify`, `TestCallShouldRing`, `TestSynthToneDeterministic` (RIFF header fields, data length = duration × rate × 2, byte-identical across runs, size bound), `TestSoundFile` (writes 0600, rewrites wrong size, refuses symlinked dir/file, concurrent callers).
- [ ] **Step 2: Failing display tests:** `TestCallOverlayStates` (idle hidden; ringing → Answer/Reject; active → Hang up; ended → hides after 2 s with a fake clock seam), `TestCallOverlayDevices` (lists, selection call, error revert), `TestCallHeaderAction` (direct only; busy refusal), `TestCallNotifyLifecycle` (notify when inactive, withdrawn on Active/Ended, actions call Answer/Reject), `TestRingStopsOnStateChange` (sound seam records loop/stop).
- [ ] **Step 3:** Implement; `call-` CSS classes, React colours (answer `#21c063`, reject/hang up `#ea0038`, active device `#d9fdd3`/`#005c4b`).
- [ ] **Step 4:** non-race `go test ./internal/ui/gtk/ -run 'Call|Sound'`; `call_state.go` and the pure parts of `call_sound.go` ≥ 95 %. Screenshots: `--fake m6-call`: `m6-call-ringing-{light,dark}.png`, `m6-call-devices-light.png` (`--show call-devices`), `m6-call-active-dark.png` (`--show call-active`); `--fake m6 --select <M6CallPeerID>`: `m6-call-button-light.png`.
- [ ] **Step 5:** Report (media backend availability on this machine, sound file sizes). Controller commits `feat(ui): voice call overlay, device pickers and call notifications`.

### Task T6: UI — settings page, screens, preference controller, font scale

**React:** `screens/SettingsScreen.tsx`, every file under `screens/settingscreens/` (incl. `account/SecurityNotificationsScreen.tsx`), `components/settings/{SettingButtonDesc,ToggleButton,DropDown,SimpleIconTitle}.tsx`, `assets/svgs/settings_icons.tsx`, `store/useAppSettingsStore.ts`.

**Files:** Create `internal/view/settings.go`, `settings_test.go`; `internal/ui/gtk/settings_page.go`, `settings_widgets.go`, `settings_general.go`, `settings_chats.go`, `settings_notifications.go`, `settings_privacy.go`, `settings_account.go`, `settings_help.go`, `settings_logout.go`, `settings_shortcuts.go`, `settings_prefs.go`, `settings_fontscale.go`, `settings_hooks.go`; tests `settings_test.go` (pure), `settings_prefs_test.go`, `settings_gtk_test.go`; `internal/ui/gtk/css/settings.css`; `internal/i18n/catalog_doc.go`, `internal/i18n/catalog_lint_test.go`.

**Interfaces** (exact):
```go
// internal/view/settings.go (pure)
type SettingsItem struct{ ID, Label, Description string; Danger bool } // Label/Description already translated
func FilterSettingsItems(items []SettingsItem, query string) []SettingsItem // fold-case substring on Label (React)
func NextFontScale(cur, dir int) int    // dir +1/-1 steps through model.FontScales (clamped); 0 → 100; unknown cur → nearest
func FontScaleLabel(p int) string       // "100% (Default)" for 100, else "%d%%"
var ThemeModes = []string{"system", "light", "dark"}
func ThemeModeLabel(mode string) string // "System default" | "Light" | "Dark"
var Renderers = []string{"", "ngl", "gl", "vulkan", "cairo"} // G2
func RendererLabel(id string) string    // "" → "Default (Cairo, lowest memory)"; "ngl" → "OpenGL"; "gl" → "OpenGL (legacy)"; "vulkan" → "Vulkan"; "cairo" → "Cairo"
// ShortcutKeys splits a GtkShortcutTrigger string into key caps per alternative:
// "<Control><Shift>m|<Alt>s" → [["Ctrl","Shift","M"],["Alt","S"]]; "plus" → "+", "minus" → "-", "comma" → ",", "Return" → "Enter", "Escape" → "Esc".
func ShortcutKeys(trigger string) [][]string
func HumanizeID(id string) string       // "zoom-in" → "Zoom in" (fallback label for unknown shortcut IDs)
func PhoneLabel(jid string) string      // "+<digits>" for a PN JID; "" otherwise

// internal/ui/gtk/settings_page.go
const settingsPageID = "settings"
type settingsScreenSpec struct {
	ID                 string   // built-ins: general, account, privacy, chats, notifications, shortcuts, help, logout; T7: advanced
	Label, Description string   // msgids (React text; Advanced: "CSS editor, developer options")
	Icon               iconDef  // React settings_icons paths
	Order              int      // general 10, account 20, privacy 30, chats 40, notifications 50, shortcuts 60, help 70, advanced 80, logout 90
	Danger             bool
	New                func(sc *settingsCtx) gtk.Widgetter // built each time the item is selected
}
type settingsCtx struct {
	Host  *Host
	Prefs *settingsPrefs
	Push  func(title string, body gtk.Widgetter) // nested screen with "Back" (React nestedScreen)
	OnLeave func(f func())                      // cleanup when the screen is left or the page closes
}
func registerSettingsScreen(s settingsScreenSpec) // init only; panics on empty/duplicate ID, nil New, or after the first page open
func openSettings(h *Host)                         // h.ShowPage(FullPage{ID: settingsPageID, ...}); Back arrow / Escape: pop nested, else close

// internal/ui/gtk/settings_widgets.go — React components
func newSettingsToggle(title, desc string, on bool, toggled func(on bool)) *settingsToggle // SettingButtonDesc + ToggleButton (GtkSwitch); SetBusy(bool), Set(on) without firing
func newSettingsDropdown(title string, labels []string, selected int, changed func(i int)) *settingsDropdown // DropDown (GtkDropDown)
func newSettingsLink(icon, title string, activate func()) gtk.Widgetter // SimpleIconTitle (link or nested)
func newSettingsHeading(text string) gtk.Widgetter
func newSettingsKeycaps(keys []string) gtk.Widgetter // "shortcut-key" caps (React SingleShortcut)

// internal/ui/gtk/settings_prefs.go
type settingsPrefs struct{ /* h, svc model.SettingsService (nil → in-session only), saved model.Settings, saving (latest-wins queue), listeners via h.OnPrefsChanged */ }
func settingsPrefsOf(h *Host) *settingsPrefs // one per Host, created by the startup hook
func (p *settingsPrefs) Current() model.Settings
// Update applies f(Current()) immediately (h.ApplyPrefs), then saves off-thread
// (serialised; a newer Update supersedes a queued one). busy(true/false) brackets
// the save. On error: ApplyPrefs(last saved), toast settingsSaveError(err), busy(false).
func (p *settingsPrefs) Update(f func(model.Settings) model.Settings, busy func(bool))
func settingsSaveError(err error) string // ErrInvalid → "That value isn't allowed"; offline → "You're offline — try again when connected"; ErrUnsupported → "Not supported on this system"; else "Couldn't save the setting"
func (p *settingsPrefs) external(s model.Settings) // EventSettingsChanged: becomes saved; applied unless an Update is in flight

// internal/ui/gtk/settings_fontscale.go
// fontScaleCSS scales every "font-size: Npx" declaration of appCSS by percent
// (rounded to 0.5 px), keeping each rule's selector, plus a root rule
// "window, popover, tooltip { font-size: <percent>%; }" for unstyled text.
// percent 100 → "". Pure.
func fontScaleCSS(appCSS string, percent int) string
func applyFontScale(h *Host, percent int) // SetCSSLayer("font-scale", fontScaleCSS(embeddedCSS(""), percent)); the scaled sheet is cached per percent
```
Screens (each a `settingsScreenSpec` in its own file, React text verbatim unless noted):
- **General:** "Start Whatsapp at login" (StartAtLogin), "Minimize to system tray" + React description (MinimizeToTray; default off — ruling R6), "Language" dropdown of `i18n.Languages()` names (change → toast "Restart Whats4Linux to change the language"), "Font Size" dropdown (`FontScaleLabel` of `model.FontScales`), hint "Use Ctrl + / - to increase or decrease font size", "Renderer" dropdown (`RendererLabel`, description "Applies after restart. The GSK_RENDERER environment variable overrides it."; hidden without G2).
- **Chats:** "Theme" dropdown System default/Light/Dark (React had a dark toggle; three-way because the app follows the system — ruling), "Replace text with emojis" (behaviour in T8), "Enter is send" + React description. Spell check hidden (Decisions).
- **Notifications:** React's eight switches in React order: Message notifications (MessageNotifications, the global switch), Show previews, Show reaction notifications*, Status reactions*, Call notifications, Incoming calls, Incoming sounds, Outgoing sounds (*hidden without G3).
- **Privacy:** Read Receipts, Block Unknown Account Messages, Disable Link Previews with React descriptions; the first two show busy while saving (network).
- **Account:** "How to Delete my account" link (opens React's FAQ URL via `openLink`), "Security Notifications" → nested screen (heading, React paragraph, five items, "Learn More" link to `https://www.whatsapp.com/security/?lg=en`, toggle "Show security notifications on this computer" bound to SecurityNotifications — hidden without G2/G3).
- **Keyboard shortcuts:** rows from the C3 shortcut registry (label = `settingsShortcutLabels[id]` or `HumanizeID(id)`, caps = `ShortcutKeys(trigger)`), plus built-ins "Send message" (Enter, or Ctrl+Enter when EnterIsSend is off), "New line" (Shift+Enter / Enter), "Close chat" (Esc); sorted by label. Only shortcuts that exist are listed (React listed WhatsApp's; most never worked).
- **Help and feedback:** links "Help centre" (`https://faq.whatsapp.com/`), "Report a problem" (`https://github.com/lugvitc/whats4linux/issues`), "Privacy policy" (`https://www.whatsapp.com/legal/privacy-policy`), "Source code" (`https://github.com/lugvitc/whats4linux`), then "Whats4Linux <version>" (`debug.ReadBuildInfo` main version, "(devel)" → "development build") and "Licensed under the GNU AGPL v3".
- **Log out** (danger): explanatory text + red "Log out" button → `gtk.AlertDialog` "Log out?" (Cancel / Log out) → close the page and activate `app.logout` (`h.Window().ActivateAction`).
- Page chrome (React `SettingsScreen`): left column 480 px — back arrow + "Settings", search ("Search settings"), profile card (48 px `NewAvatar` of `h.SelfJID()`, `Self(ctx)` name off-thread, `PhoneLabel`), items with icon/label/description, selected highlight, danger red; right pane — big settings icon + "Settings" when nothing is selected, else title + screen in a scrolled window; nested screens show "Back".

Startup and events: startup hook `settings-prefs` loads `LoadSettings` off-thread (≤ 5 s; error → defaults kept, logged) and calls `h.ApplyPrefs`; an `OnPrefsChanged` listener applies the font scale. Event handler `EventSettingsChanged`/`settings-prefs` → `external`. Sidebar menu item `settings` ("Settings", Order 90, Activate `openSettings`). Shortcuts `open-settings` (`<Alt>s|<Control>comma`), `zoom-in` (`<Control>plus|<Control>equal|<Control>KP_Add`), `zoom-out` (`<Control>minus|<Control>KP_Subtract`), `zoom-reset` (`<Control>0|<Control>KP_0`) — zoom steps `NextFontScale` via `Update`. Screenshot actions `settings` and `settings-<id>` for every built-in screen plus `settings-security` (nested).

i18n structure (`internal/i18n/catalog_doc.go`): package doc for adding a language (`catalog_<tag>.go` with `func init() { Register(tag, name, map[string]string{...}) }`, plural keys `"singular\x00plural"`, msgids = English literals). `catalog_lint_test.go`: parses every non-test `.go` file under `internal/ui/gtk` and `internal/view` with `go/ast`; fails when `i18n.T/Tf/N` gets a non-literal msgid, and when a registered non-English catalog holds a key no source uses (stale); logs per-language coverage.

- [ ] **Step 1: Failing tests (pure):** `TestFilterSettingsItems`, `TestNextFontScale` (ends clamp, unknown value), `TestFontScaleLabel`, `TestThemeModeLabel`, `TestRendererLabel`, `TestShortcutKeys` (alternatives, modifiers order, keypad, unknown key name, empty), `TestHumanizeID`, `TestPhoneLabel`, `TestFontScaleCSS` (each px rule scaled, non-px sizes untouched, comments and strings ignored, 100 → "", 130 on the full embedded CSS parses with zero errors via `loadCSSChecked`), `TestSettingsSaveError`, `TestRegisterSettingsScreenPanics`, `TestPrefsUpdateLatestWins` (three quick updates → one in flight + last; earlier errors do not revert a newer value), `TestPrefsSaveFailureReverts`, `TestPrefsExternalDuringSave`, i18n `TestCatalogLint`.
- [ ] **Step 2: Failing display tests:** `TestSettingsPageNav` (open from menu item; search filters; select each screen; nested Back; Escape pops then closes), `TestSettingsToggles` (every toggle writes the right field through a recorder `SettingsService`; privacy busy state), `TestSettingsDropdowns` (language toast, font scale applies a CSS layer, theme applies via `ApplyPrefs`), `TestSettingsShortcutsList` (registered + built-ins, Ctrl+Enter variant), `TestSettingsLogoutConfirm` (cancel does nothing; confirm activates `app.logout`), `TestSettingsExternalChange` (event updates an open toggle without firing it), `TestZoomShortcuts`, `TestSettingsWithoutService` (`SidebarMenuItem` has no `Visible`: the page still opens, changes apply for the session only and the first change toasts "Settings can't be saved").
- [ ] **Step 3:** Implement; `settings-` CSS classes reproducing React's layout and colours (toggle accent `#21c063`, closed `#4a5565`, keycaps per React THEME "Keyboard Shortcut"), light and dark.
- [ ] **Step 4:** `go test -race -cover ./internal/view/ ./internal/i18n/` (≥ 95 %); non-race `go test ./internal/ui/gtk/ -run 'Settings|Zoom|Prefs'`; pure helpers (`settings_fontscale.go`, `settingsSaveError`, prefs queue logic) ≥ 95 %. Screenshots (`--fake m6`): `m6-settings-{light,dark}.png` (`--show settings`), and light shots for `settings-general`, `settings-chats`, `settings-notifications`, `settings-privacy`, `settings-account`, `settings-security`, `settings-shortcuts`, `settings-help`, `settings-logout`; `m6-font-130-light.png` (chat view after `zoom-in` ×3 via a screenshot action `settings-zoom-130`).
- [ ] **Step 5:** Report (screen list, hidden rows and why, coverage). Controller commits `feat(ui): settings page with working general, chats, notifications, privacy and account settings`.

---

### Task T7: UI — Advanced: custom CSS editor, theme colour selector, re-initialize (wave B)

**React:** `screens/settingscreens/AdvancedScreen.tsx`, `components/settings/ComponentColorSelector.tsx`, `theme.config.ts` (`THEME`). Custom JS and the ease editor are dropped (spec non-goals).

**Files:** Create `internal/ui/gtk/settings_advanced.go`, `settings_customcss.go`, `theme_selector.go`, `theme_selector_css.go` (pure); tests `theme_selector_css_test.go`, `settings_customcss_test.go`, `settings_advanced_gtk_test.go`. Append a delimited "Advanced" block to `css/settings.css`.

**Interfaces** (exact):
```go
// theme_selector_css.go (pure)
// themeSelDefaults is React's THEME (groups DropDown, Button, Keyboard Shortcut,
// Chat Bubble; same labels) with values taken from our GTK CSS where the app
// already styles that element (bubble colours from css/base.css), so saving an
// untouched group changes nothing on screen.
func themeSelDefaults() model.ThemeColors // fresh deep copy each call
func themeSelGroups() []string            // React order
func themeSelLabels(group string, dark bool) []string // React filter: dark ↔ label contains "dark"; sorted
var themeSelHex = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
// themeSelCSS emits rules only for labels whose value is valid and differs from
// the default; "dark" labels go under ".dark ". Table themeSelRules maps every
// label → (selector, property) for switches, dropdowns, keycaps and bubbles.
func themeSelCSS(tc model.ThemeColors) string
func themeSelMerge(saved model.ThemeColors, group string, draft map[string]string) model.ThemeColors // copy; invalid hex dropped (React saves only isHex values)
func themeSelGTKColor(hex string) string  // "#rrggbbaa" → "rgba(r,g,b,a)" (GTK 4.14 CSS lacks 8-digit hex)

// theme_selector.go — ComponentColorSelector
func newThemeSelector(sc *settingsCtx) gtk.Widgetter // group dropdown "Select a component"; per label: hex entry + GtkColorDialogButton; live preview (keycap "Ctrl"+"P", two switches, a dropdown, an in/out bubble pair); "Save Settings" / "Reset to Defaults"
// The draft is applied live with SetCSSLayer("theme-colors-draft", …); leaving the screen or the page drops the draft layer.

// settings_customcss.go
const customCSSLayer = "custom"
const envSafeCSS = "WHATS4LINUX_SAFE_CSS" // "1": custom CSS is not applied at startup
func customCSSApply(h *Host, css string) error  // SetCSSLayer(customCSSLayer, css); error = parse failure, previous layer kept
// customCSSDebounce: the editor previews 300 ms after the last keystroke; Save persists
// (SetCustomCSS off-thread) and keeps the preview; Revert/leaving without saving re-applies the saved CSS.

// settings_advanced.go
func init() // registerSettingsScreen{ID: "advanced", Order: 80, ...}; startup "custom-css" (load CustomCSS off-thread unless envSafeCSS, apply; ThemeColors via OnPrefsChanged → SetCSSLayer("theme-colors", themeSelCSS(p.ThemeColors)))
```
Screen layout (React order): colour selector card; "Custom CSS" editor (monospace GtkTextView, placeholder "/* Enter custom CSS here */", status line showing the GTK parse error or "Applied", "Save Custom CSS", "Revert", size counter when > 90 % of `model.MaxCustomCSS`); "Reload Customizations" section ("Reload custom CSS from disk. Useful if you edited the file externally." → `CustomCSS` off-thread, apply, toast); "Session Management" section ("Re-initialize Connection" → `model.Reconnector` off-thread, toast "Reconnecting…"; hidden without G2). Theme colours persist via `settingsPrefs.Update(ThemeColors = themeSelMerge(...))`.

- [ ] **Step 1: Failing tests (pure):** `TestThemeSelDefaultsMatchCSS` (bubble defaults equal the `@define-color` values parsed from `css/base.css`), `TestThemeSelLabels`, `TestThemeSelCSS` (only changed labels, dark scoping, invalid skipped, 8-digit → rgba, output parses with `loadCSSChecked` without errors, nil → ""), `TestThemeSelMerge` (copy-on-write, unknown group/label ignored), `TestThemeSelRulesCoverEveryLabel`, `TestCustomCSSParseErrorKeepsLayer` (display-free seam for SetCSSLayer), `TestSafeCSSEnv`, `TestCustomCSSDebounce` (fake clock).
- [ ] **Step 2: Failing display tests:** `TestThemeSelectorDraftLive` (draft layer applied, leaving drops it, Save persists only valid hex, Reset restores the group's defaults in the draft), `TestCustomCSSEditor` (preview, error status, Save calls SetCustomCSS, Revert, > MaxCustomCSS refused with message), `TestAdvancedReload`, `TestAdvancedReconnect` (G2; hidden without Reconnector).
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** non-race `go test ./internal/ui/gtk/ -run 'ThemeSel|CustomCSS|Advanced'`; `theme_selector_css.go` and the pure parts of `settings_customcss.go` ≥ 95 %. Screenshots: `m6-settings-advanced-{light,dark}.png` (`--show settings-advanced`), `m6-theme-colors-light.png` (`--show settings-colors`: Chat Bubble group selected, sent bubble draft `#ffd6a5`).
- [ ] **Step 5:** Report. Controller commits `feat(ui): custom CSS editor and theme colour selector`.

### Task T8: Notification prefs, sounds, emoji replacement, boot prefs, event-hook features (wave B)

**React:** `NotificationsSettingsScreen.tsx`, `ChatsSettingsScreen.tsx` ("Replace text with emojis"), `GeneralSettingsScreen.tsx` (language), `SecurityNotificationsScreen.tsx`.

**Files:** Modify `internal/backend/notifications.go` (+ `notifications_test.go`) and `internal/ui/gtk/notify.go` (+ `notify_test.go`, `notify_gtk_test.go`) — G4; create `internal/backend/settings_hooks.go`, `settings_hooks_test.go` (G3); create `internal/ui/gtk/settings_sounds.go`, `settings_emoji.go`, `settings_emoji_table.go`, tests `settings_emoji_test.go`, `settings_sounds_gtk_test.go`; create `cmd/prefs_boot.go`, `cmd/prefs_boot_test.go`, modify `cmd/run.go`, `cmd/renderer.go` (+ `renderer_test.go`) — G4.

**Interfaces** (exact):
```go
// internal/backend/notifications.go — banner/sound split
// notifyRule no longer checks the global switch (notifyState.Enabled is kept for
// callers but ignored by the rule); maybeNotify publishes EventNotify with
// Event.Enabled = the switch: the UI shows a banner only when Enabled and plays
// the incoming sound per Settings.IncomingSounds either way.

// internal/backend/settings_hooks.go (G3)
func init() { registerEventHook("settings", settingsEventHook) }
func settingsEventHook(b *Backend, evt any)
// *events.PrivacySettings (ReadReceiptsChanged || DefenseChanged) → stored privacy updated (settings.Update) → publishSettings.
// *events.IdentityChange (!Implicit, SecurityNotifications on) → EventNotify{Enabled: switch} via identityNotification.
// *events.Message with a non-empty ReactionMessage to one of OUR messages, from someone else,
// passing notifyRule for its chat, gated by ShowReactionNotifications (StatusReactions when the
// chat is status@broadcast) → EventNotify via reactionNotification.
func identityNotification(chatID, name string) model.Notification // pure: Title "Security code changed", Body Tf("Your security code with %s changed.", name)
func reactionNotification(chat model.Chat, senderName, emoji, preview string, status, showPreviews bool) model.Notification // pure: status → Tf("%s reacted %s to your status"); else Tf("%s reacted %s to: %s"); !showPreviews → "New reaction"

// internal/ui/gtk/notify.go — banner only when ev.Enabled; sound when Prefs().IncomingSounds (playSound(soundIncoming), at most one per 1 s)
// internal/ui/gtk/settings_sounds.go
type outgoingSound struct{ root *gtk.Box } // hidden ComposerAccessory + SendOptionSource
func newOutgoingSound(h *Host) ComposerAccessory
func (o *outgoingSound) SendOptions(chatID string) model.SendOptions // zero
func (o *outgoingSound) Sent(chatID string)                          // Prefs().OutgoingSounds → playSound(soundOutgoing)

// internal/ui/gtk/settings_emoji_table.go (pure)
var emojiReplaceTable = map[string]string{":)": "🙂", ":-)": "🙂", ":(": "🙁", ":-(": "🙁", ":D": "😀", ":-D": "😀", ";)": "😉", ";-)": "😉",
	":P": "😛", ":-P": "😛", ":p": "😛", ":O": "😮", ":o": "😮", ":*": "😘", ":'(": "😢", ":|": "😐", "<3": "❤️", "</3": "💔", "(y)": "👍", "(n)": "👎"}
// emojiReplaceAt inspects text (UTF-8) with the cursor just after a typed
// separator (space, newline, . , ! ?): when the token before the separator is a
// table key preceded by start-of-text or whitespace, not inside `code`/```pre```
// (odd backtick count on the line) and not part of a URL, it returns the byte
// range of the token and its emoji.
func emojiReplaceAt(text string, cursor int) (start, end int, emoji string, ok bool)
// internal/ui/gtk/settings_emoji.go
func installEmojiReplace(h *Host) // startup: composer buffer "insert-text" (after) → idle → one user action (undo restores the text); only while Prefs().ReplaceTextWithEmojis; re-entrancy guarded

// cmd/prefs_boot.go (G4)
type bootPrefs struct{ Language, Theme, Renderer string } // "" = unset/invalid
func readBootPrefs(path string) bootPrefs // regular file ≤ 1 MiB, never a symlink; JSON keys language/theme/renderer validated like model.Settings.Validate
func applyBootPrefs(p bootPrefs, opts *gtkui.Options, themeFlagSet bool, setLanguage func(string) error) // language first; theme only when --theme was not given
// cmd/renderer.go: applyDefaultRenderer(lookup, set, preferred string) — preferred ("" → defaultRenderer) is set unless GSK_RENDERER is already set.
// cmd/run.go: real mode reads bootPrefs from <misc.ConfigDir>/app_settings.json before applyDefaultRenderer; fake mode passes "" and skips language/theme (deterministic screenshots).
```

- [ ] **Step 1: Failing tests:** backend `TestNotifyRuleIgnoresSwitch` (M2 table updated: the switch no longer blocks), `TestNotifyEventCarriesSwitch`, `TestIdentityNotification`, `TestReactionNotification`, `TestSettingsHookPrivacySync`, `TestSettingsHookIdentity` (implicit ignored, toggle off ignored), `TestSettingsHookReaction` (ours vs others', removal, muted chat, focused open chat, status gate, previews off, own reaction from another device ignored); UI `TestEmojiReplaceAt` (every table entry, start of text, after newline, inside word "abc:)" no, inside backticks no, in "https://x.y/:)" no, multibyte before, cursor at 0, cursor past end), `TestNotifyBannerGate` (Enabled false → no GNotification, sound still), `TestIncomingSoundThrottle`, `TestOutgoingSoundAccessory`, `TestEmojiReplaceUndo` (display); cmd `TestReadBootPrefs` (missing, symlink, 2 MiB, bad JSON, invalid values), `TestApplyBootPrefs` (flag wins, unknown language keeps English), `TestApplyDefaultRendererPreferred` (env set wins; preferred; empty → cairo).
- [ ] **Step 2:** Implement. Without G3, skip `settings_hooks.go` (T6 already hides the toggles). Without G2, `Renderer` is absent: `bootPrefs.Renderer` stays "" (cairo default).
- [ ] **Step 3:** `go test -race -cover ./internal/backend/ ./cmd/` (≥ 95 %), non-race `go test ./internal/ui/gtk/ -run 'Notify|Emoji|Sound'`; `settings_emoji_table.go` ≥ 95 %.
- [ ] **Step 4:** Report. Controller commits `feat: notification previews and sounds, emoji replacement, boot language and renderer preference`.

### Task T9: Integration, checkpoint and user verification guide (wave C)

**Files:** fixes in any M6-owned file; `README.md` (Settings section, `m6`/`m6-call` scenarios, `--show` actions, `WHATS4LINUX_SAFE_CSS`, autostart file location, spell-check note, renderer setting), `docs/verification/m6-checklist.md` (new).

- [ ] **Step 1:** `go vet ./... && go test -race ./...` plus non-race `go test ./internal/ui/gtk/ ./cmd/`; coverage table for `internal/backend`, `internal/fake`, `internal/view`, `internal/i18n`, `internal/settings`, `cmd` and the M6 pure helper files; `TestM2LookUnchanged` (C3) still passes; `--fake default` M2 screenshots unchanged (pixel diff 0 or explained).
- [ ] **Step 2:** Idle CPU < 0.3 s / 5 s with: the chat page, the settings page open, the call overlay showing an active fake call (no running timers or media loops when idle); RSS of the same three states recorded.
- [ ] **Step 3:** Screenshot gallery (Appendix B), light and dark, regenerated from the merged tree and shown to the user.
- [ ] **Step 4:** Write `docs/verification/m6-checklist.md` — steps with a real account and expected results: create a poll here and vote from the phone (tally updates live) and vice versa, multi-choice limits, votes panel; share a contact (phone shows a contact card with a working "Message" button); call the phone and be called (ring, notification while hidden, answer from the notification, switch speaker/mic mid-call, reject, hang up from each side); each settings switch with its observable effect (read receipts off → phone's privacy shows "Read receipts off", block unknown, start at login after re-login to the desktop session, close-to-tray, Enter-to-send, theme, font size + Ctrl +/-/0, renderer after restart, notifications/previews/sounds, reaction and status-reaction notifications, security-code notification, custom CSS live preview/save/safe mode, theme colours, re-initialize, log out from Settings).
- [ ] **Step 5:** Report (open items, hidden settings and why). Controller commits `docs: milestone 6 verification checklist`.

---

## Appendix A — registry IDs (unique; duplicates panic at init)

| Registry | ID → task |
|---|---|
| `registerEnricher` | `poll` → T1, `contact` → T1 |
| `registerEventHook` (G3; registrations are unnamed, run in registration order) | `settingsEventHook` → T8; `privacyEventHook` (`privacy_sync.go`, phone-side privacy changes) → T2 follow-up |
| `registerBubblePart` | `poll` (KindPoll) → T3, `contact-card` (KindContact) → T4 |
| `registerMessageAction` | `poll-results` (Order 60) → T3 |
| `registerAttachMenuItem` (G1) | `poll` (30) → T3, `contact` (40) → T4 |
| `registerHeaderAction` | `call` (Order 10) → T5 |
| `registerSidebarFooter` | `call-overlay` → T5 |
| `registerSidebarMenuItem` | `settings` (Order 90) → T6 |
| `registerShortcut` | `open-settings`, `zoom-in`, `zoom-out`, `zoom-reset` → T6 |
| `registerEventHandler` | `EventMessageUpdate`/`poll-refresh`, `EventLoggedOut`/`poll-reset` → T3; `EventLoggedOut`/`contact-share-reset` → T4; `EventCall`/`call-overlay`, `EventCall`/`call-notify`, `EventLoggedOut`/`call-reset` → T5; `EventSettingsChanged`/`settings-prefs` → T6; `EventMessageStatus`/`outgoing-sound` → T8 (replaces the planned hidden composer accessory, which plain text sends never reach; plays on `StatusSent`, so polls and contact cards make the sound too) |
| `registerStartup` | `call-state` → T5; `settings-prefs` → T6; `custom-css` → T7; `emoji-replace` → T8 |
| `registerSettingsScreen` (T6) | `general` 10, `account` 20, `privacy` 30, `chats` 40, `notifications` 50, `shortcuts` 60, `help` 70, `logout` 90 → T6; `advanced` 80 → T7 |
| `registerScreenshotAction` | `poll-dialog`, `poll-votes` → T3; `contact-share` → T4; `call-devices`, `call-active` → T5; `settings`, `settings-general`, `settings-account`, `settings-security`, `settings-privacy`, `settings-chats`, `settings-notifications`, `settings-shortcuts`, `settings-help`, `settings-logout`, `settings-zoom-130` → T6; `settings-advanced`, `settings-colors` → T7 |
| `SetCSSLayer` names | `font-scale` → T6; `theme-colors`, `theme-colors-draft`, `custom` → T7 |
| GApplication actions | `app.call-answer`, `app.call-reject` → T5 |

## Appendix B — checkpoint screenshots (`--fake m6` unless noted; light + dark at T9)

`m6-poll-cards`, `m6-poll-dialog`, `m6-poll-votes`, `m6-contact-cards`, `m6-contact-share`, `m6-call-button`, `m6-call-ringing` (`m6-call`), `m6-call-devices` (`m6-call`), `m6-call-active` (`m6-call`), `m6-settings`, `m6-settings-general`, `m6-settings-chats`, `m6-settings-notifications`, `m6-settings-privacy`, `m6-settings-account`, `m6-settings-security`, `m6-settings-shortcuts`, `m6-settings-help`, `m6-settings-logout`, `m6-settings-advanced`, `m6-theme-colors`, `m6-font-130`.

## Appendix C — React → native map

| React (`git show 6709253:frontend/src/...`) | Native | Task |
|---|---|---|
| `components/chat/PollCard.tsx` | `poll_card.go` (bubble part) | T3 |
| `components/chat/PollDialog.tsx` | `poll_dialog.go` (modal window) | T3 |
| `components/chat/PollVotesSidebar.tsx` | `poll_votes.go` (side panel) | T3 |
| `components/chat/ContactShareDialog.tsx` | `contactshare_dialog.go` (+ card, React-gap) | T4 |
| `components/chat/CallOverlay.tsx` (+ `useActiveCall`) | `call_overlay.go`, `call_devices.go`, `call_notify.go` | T5 |
| `components/chat/ChatHeader.tsx` call icon | `call_header.go` | T5 |
| `screens/SettingsScreen.tsx` | `settings_page.go` (full page) | T6 |
| `settingscreens/{General,Chats,Notifications,Privacy,Account}…`, `account/SecurityNotificationsScreen.tsx` | `settings_{general,chats,notifications,privacy,account}.go` | T6 |
| `settingscreens/{KeyBoardShortCuts,HelpAndFeedback,LogOut}.tsx` | `settings_{shortcuts,help,logout}.go` | T6 |
| `settingscreens/AdvancedScreen.tsx`, `components/settings/ComponentColorSelector.tsx`, `theme.config.ts` | `settings_advanced.go`, `settings_customcss.go`, `theme_selector*.go` | T7 |
| `store/useAppSettingsStore.ts` | `model.Settings` (C1) + `settings_store.go` (T2) + `settings_prefs.go` (T6) | T2, T6 |
| `components/chat/ChatInput.tsx` attach menu entries | attach items `poll`, `contact` (G1) | T3, T4 |
