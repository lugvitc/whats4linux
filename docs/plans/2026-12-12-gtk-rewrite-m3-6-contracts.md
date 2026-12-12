# GTK Rewrite — Contracts for M3–M6 — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Land every shared type, capability interface, fake implementation, backend hook and UI extension point that milestones M3 (message features), M4 (media), M5 (info & groups) and M6 (polls, contact share, calls, settings) need, so the four milestones can then run in parallel worktrees and only **add** files. This task ships no product features: contracts, fakes with fixtures, and extension points with tests.

**Architecture:** Three layers of seams. (1) `internal/model`: message aux data (`Quote`, `Media`, `Poll`, …) hangs off `model.Message` as immutable pointers; new events are appended; each feature area gets an optional capability interface in its own `capabilities_<area>.go` that the UI type-asserts (as with `TimedMuter` today). (2) `internal/backend`: an enricher registry fills the aux pointers on every message path (paging, live, send) so milestone backends add an enricher in their own file instead of editing `FetchMessages`. (3) `internal/ui/gtk`: a `Host` facade plus init-time registries (bubble parts, message actions, header actions, chat banners, composer accessories, side panel, full-window and content pages, sidebar tabs/menu/footer, shortcuts, event handlers, startup hooks, screenshot actions). Shared files (`app.go`, `bubble.go`, `chatview.go`, `chatctl.go`, `composer.go`, `sidebar.go`, model, fake core) are edited here once and then frozen for M3–M6.

**Tech Stack:** as M1/M2 (Go 1.26.5, gotk4 v0.3.1 / GTK ≥ 4.14, whatsmeow, sqlite). New pure-Go package `internal/i18n` (no dependencies).

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved). Controller brief: `.superpowers/sdd/m3-6-parallel-brief.md`. Prior plans: `docs/plans/2026-12-11-gtk-rewrite-m1-foundation.md`, `docs/plans/2026-12-12-gtk-rewrite-m2-core-messaging.md`. React reference: `git show 6709253:frontend/src/...` (files named per task).

## Global Constraints

- All M1/M2 Global Constraints apply: one module; gotk4 v0.3.1, GTK ≥ 4.14 (our cgo/CSS ≤ 4.14); no Wails/WebKit/HTML/base64; GTK calls on the main thread only; backend I/O never on the main thread; UI and fake never import `internal/backend` or whatsmeow; no AI attribution in commits; conventional commits.
- **No schema change.** `internal/store/schema.go` is not touched. Anything that would need DDL is listed under "Decisions for the controller" and is designed so either answer fits the contract.
- **Append only:** `MessageKind`, `EventType`, `ChatKind`, `MessageStatus` constants and existing struct fields keep their order and meaning; new fields/constants go at the end.
- **Immutability of aux data:** a value reached through a `model.Message` aux pointer (`Quote`, `Media`, `Poll`, `Contact`, `LinkPreview`, `Reactions`) is never mutated after it is attached; a change attaches a new pointer. The timeline uses pointer identity to decide what to rebind.
- Pure Go (`internal/model`, `internal/i18n`, `internal/view` changes, `internal/fake`, `internal/backend` changes, pure helpers in `internal/ui/gtk`) ≥ 95 % statement coverage with edge cases (empty/nil, oversized input, unknown IDs, cancelled contexts, closed backend). GTK widget code is covered by display smoke tests (`//go:build !race`, see `sidebar_gtk_test.go`).
- Contracts only: no milestone feature UI (no message menu entries, no media widgets, no panels with content). Built-in defaults keep today's M2 look pixel-identical when no extension is registered (screenshot regression: `m2-*` shots from M2 Task 8 unchanged).
- The real binary may be run only to reach the QR page.
- Do not commit until the task's last step; the controller commits per task (no AI attribution).

## Decisions for the controller (flagged, not decided)

1. **Per-recipient receipts (message info, M3).** `read_receipts` was dropped by the spec; `messages.status` is aggregate only. `MessageActions.MessageInfoOf` can be served (a) from an in-memory per-session map fed by receipts (info is empty after restart), or (b) from a new table `message_receipts(chat_jid, message_id, recipient_jid, status, at, PRIMARY KEY(chat_jid, message_id, recipient_jid), FK … ON DELETE CASCADE ON UPDATE CASCADE)` — a schema change needing user approval. The contract (`MessageInfo`, `EventReceipt`) is identical either way.
2. **Quote of a message not stored locally (M3).** React renders the `quotedMessage` embedded in `ContextInfo`; the schema keeps only `reply_to_id`/`reply_to_sender`. Without DDL the quote shows `Quote.Missing = true` ("Original message not available"-style) for history we never synced. Parity-exact alternative: columns `messages.reply_to_kind INTEGER`, `messages.reply_to_text TEXT` (schema change).
3. **Backend implementations are milestone work.** This plan reads the brief's "Backend implements each in its own new file" as: the milestone that owns an area writes `internal/backend/<area>_*.go` with `var _ model.X = (*Backend)(nil)`; C writes only the model contracts, fakes, the enricher hook and assertions for interfaces the backend already satisfies (`LinkPreviewer`, `ChannelLister`). Confirm.
4. **Ownership addendum** (proposal, see table below): fake capability files and fixtures, new store query files, `internal/i18n` catalogs and backend file names per milestone.
5. **Settings defaults that differ from React's saved defaults** because React never honoured them: `EnterIsSend = true` (React saves `false` but always sends on Enter) and `MinimizeToTray = false` (M2 ruling: closing quits). C3 wires the composer and the close handler to these prefs with these defaults; M6 only flips the values.
6. **Language changes apply on restart** (widgets are not relabelled live). C3 wraps every user-visible string in the shared UI files with `i18n.T`; M6 adds catalogs.

## Review Focus

1. A recycled timeline row that showed an image with a quote and reactions, rebound to a plain text message (and back) — no stale parts visible, no leaked handlers; C3 test `TestBubblePartsRecycle`.
2. An edit event (`EventMessageUpdate` with a `Message` lacking aux data) for a message with reactions and a quote — aux data survives the merge; C1 test `TestMergeUpdateKeepsAux`.
3. A milestone extension panicking inside an event handler or bubble `Bind` — the UI logs and keeps running, other handlers still run; C3 test `TestExtensionPanicContained`.
4. Registration after the window is built, duplicate IDs, two content parts claiming one `MessageKind` — fail loudly at init (panic with the ID), never silently; C3 tests `TestRegistryDuplicates`, `TestRegistryFrozen`.
5. Fake scenarios `m3`…`m6` deterministic for a seed (fixtures, generated media files byte-identical across runs) and every fake capability honours ctx cancellation and `Close`; C2 tests `TestScenarioDeterministic`, `TestCapabilitiesClosed`.

## File ownership after C (addendum to the brief)

| Milestone | Backend (new files only) | Fake (owned after C) | Store (new query files only) | Other |
|---|---|---|---|---|
| M3 | `actions_messages.go` (MessageActions), `linkpreview_*.go`, enrichers `enrich_quote.go`, `enrich_reactions.go`, `enrich_linkpreview.go` | `fake/actions.go`, `fake/fixtures_m3.go` | `store/delete.go`, `store/receipts*.go` (only after decision 1) | `internal/emoji` |
| M4 | `media_service.go`, `upload_*.go`, `thumbs_*.go`, `enrich_media.go` | `fake/media.go`, `fake/mediagen.go`, `fake/fixtures_m4.go` | `store/media_*.go` | — |
| M5 | `group_service.go`, `group_contact.go`, `group_gallery.go`, `block_*.go`, `community_service.go`, `status_service.go` | `fake/info.go`, `fake/communities.go`, `fake/status.go`, `fake/fixtures_m5.go` | `store/gallery*.go` | — |
| M6 | `poll_service.go`, `enrich_poll.go`, `contacts_share.go`, `enrich_contact.go`, `calls_service.go`, `settings_service.go`, `privacy_*.go`, `autostart*.go` | `fake/polls.go`, `fake/contactshare.go`, `fake/calls.go`, `fake/settings.go`, `fake/fixtures_m6.go` | — | `internal/i18n/catalog_*.go` |

Shared after C (edit only via NEEDS_CONTEXT to the controller): `internal/model/*`, `internal/i18n/i18n.go`, `internal/view/{rows,richtext,text}.go`, `internal/backend/{enrich,messages,handler,capabilities}.go`, `internal/fake/{fake,scenarios}.go`, `internal/ui/gtk/{app,bubble,chatview,chatctl,composer,sidebar,chatmenu,context,host,registry,…C3 files}.go`, `internal/ui/gtk/css/extensions.css`, `cmd/gtk.go`.

---

## Waves

| Wave | Tasks |
|---|---|
| A | Task C1 (model, i18n, view merge rules, backend enricher hook) |
| B | Task C2 (fake implementations + scenarios) ‖ Task C3 (UI extension points) — disjoint files (`internal/fake` vs `internal/ui/gtk` + `cmd`) |

---

### Task C1: Model contracts, capability interfaces, i18n, merge rules, backend enricher hook

**Files:**
- Modify `internal/model/model.go` (append `Message` fields, `EventType` values, `Event` fields), `internal/model/capabilities.go` (append `Member.IsSuperAdmin`).
- Create `internal/model/aux.go`, `internal/model/errors.go`, `internal/model/capabilities_messages.go`, `capabilities_media.go`, `capabilities_info.go`, `capabilities_community.go`, `capabilities_status.go`, `capabilities_poll.go`, `capabilities_contactshare.go`, `capabilities_calls.go`, `capabilities_settings.go`; tests `aux_test.go`, `settings_test.go`, `capabilities_test.go`.
- Create `internal/i18n/i18n.go`, `internal/i18n/i18n_test.go`.
- Modify `internal/view/rows.go` (`mergeUpdate`), `internal/view/richtext.go` (`CaptionRichWithNames`); tests.
- Create `internal/backend/enrich.go`, `internal/backend/enrich_test.go`; modify `internal/backend/messages.go` (`FetchMessages`, `SendText`, `Send`), `internal/backend/handler.go` (before publishing `EventNewMessage`), `internal/backend/capabilities.go` (assertions).

**Interfaces** (exact; comments state semantics the implementer must document in godoc):

`internal/model/model.go` — appended to `Message` (after `Deleted`):
```go
	// Aux data, filled by the backend (enrichers) and the fake. nil = not
	// loaded / none; values are immutable once attached (replace the
	// pointer to change them). view.mergeUpdate keeps the old pointer when
	// an update carries nil.
	Quote       *Quote       // ReplyToID != ""
	Media       *Media       // image/video/audio/document/sticker
	Poll        *Poll        // KindPoll
	Contact     *ContactCard // KindContact
	LinkPreview *LinkPreview // text with a preview card
	Reactions   *ReactionSet // nil = none loaded; empty Items = none
```
Appended `EventType` values (after `EventNotify`, in this order):
```go
	EventMessageRemoved  // ChatID, MessageIDs: deleted for me; the rows disappear
	EventReceipt         // ChatID, MessageIDs, SenderID = recipient, NewStatus, At (per recipient)
	EventMediaProgress   // ChatID, MessageIDs[0], Media: download state/progress/path changed
	EventGroupUpdate     // ChatID: group/community metadata or members changed; Group set when known
	EventBlockChanged    // JID, Enabled = blocked
	EventStatusUpdate    // Message: a new status update (ChatID == StatusBroadcastJID)
	EventSettingsChanged // Settings: saved settings changed (any source)
```
Appended `Event` fields: `At time.Time`, `Media *Media`, `Group *GroupInfo`, `Settings *Settings`.
`capabilities.go`: `Member` gains `IsSuperAdmin bool // group creator/owner` (after `IsAdmin`).

`internal/model/aux.go`:
```go
type Quote struct {
	MessageID string
	SenderID  string // canonical JID of the quoted sender; "" = unknown
	FromMe    bool
	Kind      MessageKind
	Text      string   // plain text or caption of the quoted message
	Entities  []Entity // formatting of Text
	FileName  string
	ThumbPath string // cached thumbnail of quoted image/video/sticker; "" = none
	Missing   bool   // the quoted message is not stored locally
}
type Reaction struct {
	SenderID string // canonical JID
	Emoji    string // never ""
	FromMe   bool
}
type ReactionSet struct{ Items []Reaction } // one per sender, in arrival order
type LinkPreview struct {
	URL, Title, Description string
	ThumbPath               string // cached poster; "" = none or not fetched (LinkPreviewer)
}
type MediaState int // append only
const (
	MediaRemote      MediaState = iota // on the server, not downloaded
	MediaDownloading                   // Progress is valid
	MediaReady                         // LocalPath is set
	MediaFailed                        // last download failed; retry allowed
	MediaExpired                       // gone from the server; no retry
)
type Media struct {
	Mime          string
	Width, Height int
	Size          int64         // bytes; 0 = unknown (not stored)
	Duration      time.Duration // audio/video; 0 = unknown (not stored)
	FileName      string        // documents
	GIF           bool          // video shown as a looping GIF
	Voice         bool          // voice note; false when unknown (not stored)
	ThumbPath     string        // cached thumbnail file; "" = none yet
	LocalPath     string        // set iff State == MediaReady
	State         MediaState
	Progress      int // 0..100, meaningful while MediaDownloading
}
type Poll struct {
	Question        string
	Options         []string
	SelectableCount int // 0 = any number, 1 = single choice, n = up to n
	Votes           []PollVote
}
type PollVote struct {
	VoterID string    // canonical JID
	Options []string  // selected option names; empty = vote withdrawn
	At      time.Time
	FromMe  bool
}
type ContactCard struct {
	DisplayName string // card title (single name or array title)
	Contacts    []SharedContact
}
type SharedContact struct {
	Name, Phone string
	JID         string // "<digits>@s.whatsapp.net" when the vCard has a waid; else ""
}
// AuxSame reports whether m and o carry the same aux pointers (identity).
func (m Message) AuxSame(o Message) bool
```

`internal/model/errors.go`:
```go
var (
	ErrUnsupported = errors.New("not supported")       // backend/protocol cannot do it
	ErrNotAllowed  = errors.New("not allowed")          // e.g. revoke someone else's message, non-admin action
	ErrExpired     = errors.New("time limit passed")    // e.g. revoke window, expired media
	ErrNotFound    = errors.New("not found")            // unknown chat/message/contact
	ErrInvalid     = errors.New("invalid input")        // validation failures (wrap with detail)
)
```

`internal/model/capabilities_messages.go` (implemented by M3):
```go
type SendOptions struct {
	QuotedID string // message being replied to; "" = none
}
func (o SendOptions) IsZero() bool
type PinnedMessage struct {
	MessageID string
	SenderID  string    // who pinned it
	PinnedAt  time.Time
	ExpiresAt time.Time // zero = never
	Kind      MessageKind
	Text      string
	Entities  []Entity
}
type RecipientStatus struct {
	JID, Name                      string
	Status                         MessageStatus
	DeliveredAt, ReadAt, PlayedAt time.Time // zero = not yet / unknown
}
type MessageInfo struct {
	ChatID, MessageID string
	SentAt            time.Time
	Status            MessageStatus     // aggregate (messages.status)
	Recipients        []RecipientStatus // groups: one per member except us; direct: nil
}
// MessageActions: reply, react, pin, delete, info. All perform disk and/or
// network I/O; never call on the GTK main thread.
type MessageActions interface {
	// SendTextWith is SendText with options; the echo/result carries ReplyToID and Quote.
	SendTextWith(ctx context.Context, chatID, markup string, opts SendOptions) (Message, error)
	// React sets our reaction; "" removes it. EventReaction follows.
	React(ctx context.Context, chatID, messageID, emoji string) error
	// PinMessage pins (7 days, WhatsApp default) or unpins for everyone. EventPinsChanged follows.
	PinMessage(ctx context.Context, chatID, messageID string, pin bool) error
	// ListPinned returns active pins, oldest pin first.
	ListPinned(ctx context.Context, chatID string) ([]PinnedMessage, error)
	// DeleteForMe removes messages locally (and syncs to our devices). EventMessageRemoved follows.
	DeleteForMe(ctx context.Context, chatID string, messageIDs []string) error
	// Revoke deletes for everyone: ErrNotAllowed (not ours / not admin), ErrExpired (window passed).
	// EventMessageDeleted follows.
	Revoke(ctx context.Context, chatID, messageID string) error
	// MessageInfoOf reports delivery state; ErrNotAllowed for messages not from us.
	MessageInfoOf(ctx context.Context, chatID, messageID string) (MessageInfo, error)
}
// LinkPreviewer downloads a preview poster when only a reference was shipped.
// *backend.Backend already implements it (media.go).
type LinkPreviewer interface {
	LinkPreviewImagePath(ctx context.Context, chatID, messageID string) (string, error)
}
```

`internal/model/capabilities_media.go` (M4):
```go
type Attachment struct {
	Kind     MessageKind // KindImage, KindVideo, KindAudio, KindDocument, KindSticker
	Path     string      // local file to upload
	Mime     string      // "" = detect from content
	FileName string      // documents; "" = base name of Path
	Caption  string      // WhatsApp markup; ignored for audio and stickers
	Voice    bool        // KindAudio: send as a voice note
	GIF      bool        // KindVideo: play as GIF
}
type MediaService interface {
	// FetchMedia downloads (or returns the cached) file; progress arrives as
	// EventMediaProgress. The returned Media has State MediaReady or an error
	// (ErrExpired when the server no longer has it). Cancel via ctx.
	FetchMedia(ctx context.Context, chatID, messageID string) (Media, error)
	// MediaThumbnail returns the cached thumbnail path, creating it from the
	// embedded preview if needed; "" when the message has none.
	MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error)
	// SaveMediaAs copies the downloaded file to destPath (downloading first).
	SaveMediaAs(ctx context.Context, chatID, messageID, destPath string) error
	// MediaFileName suggests a file name for "Save as" (sanitised, with extension).
	MediaFileName(ctx context.Context, chatID, messageID string) (string, error)
	// SendMedia uploads and sends; EventNewMessage echoes the pending message.
	SendMedia(ctx context.Context, chatID string, att Attachment, opts SendOptions) (Message, error)
}
```

`internal/model/capabilities_info.go` (M5):
```go
type GroupInfo struct {
	JID, Name, Topic string
	OwnerJID         string
	CreatedAt        time.Time
	Locked           bool // only admins edit info
	Announce         bool // only admins send
	ParentJID        string
	IsParent         bool
	IsDefaultSub     bool
	ParticipantCount int
	Members          []Member // admins first, then by name (see Member)
	SelfIsAdmin      bool
	SelfIsMember     bool // false after leaving
}
type ContactInfo struct {
	JID, Phone       string
	Name, PushName   string
	About            string    // "" = none / hidden
	AboutAt          time.Time
	IsBusiness       bool
	Blocked          bool
}
type GroupService interface {
	GroupDetails(ctx context.Context, chatID string) (GroupInfo, error) // network
	LeaveGroup(ctx context.Context, chatID string) error               // EventGroupUpdate + EventChatUpdate follow
}
type ContactInfoService interface {
	ContactDetails(ctx context.Context, jid string) (ContactInfo, error) // may use network for About
}
type Blocker interface {
	SetBlocked(ctx context.Context, jid string, blocked bool) error // EventBlockChanged follows
	IsBlocked(ctx context.Context, jid string) (bool, error)
	ReportChat(ctx context.Context, chatID string) error // ErrUnsupported if the protocol offers no way
}
type GalleryKind int
const (
	GalleryMedia GalleryKind = iota // images, videos, GIFs
	GalleryLinks                    // messages with URL entities
	GalleryDocs                     // documents
)
type MediaGallery interface {
	// ChatGallery pages a chat's media/links/docs newest→oldest, strictly before `before` (nil = newest).
	ChatGallery(ctx context.Context, chatID string, kind GalleryKind, limit int, before *Cursor) ([]Message, error)
}
```

`internal/model/capabilities_community.go` (M5):
```go
type Community struct {
	JID, Name  string
	GroupCount int // linked groups known locally
}
type CommunityGroup struct {
	JID, Name      string
	IsAnnouncement bool
}
type CommunityDetails struct {
	JID, Name, Topic string
	CreatedAt        time.Time
	MemberCount      int
	Announcement     *CommunityGroup
	Groups           []CommunityGroup
}
type CommunityService interface {
	ListCommunities(ctx context.Context) ([]Community, error)
	CommunityInfo(ctx context.Context, communityJID string) (CommunityDetails, error)
}
// ChannelLister lists followed channels as chats (Kind ChatNewsletter).
// *backend.Backend already implements it (chats.go).
type ChannelLister interface {
	ListChannels(ctx context.Context) ([]Chat, error)
}
```

`internal/model/capabilities_status.go` (M5):
```go
const StatusBroadcastJID = "status@broadcast"
type StatusGroup struct {
	SenderID, Name string
	Updates        []Message // oldest→newest, last 24 h; Media set for media updates
	LastAt         time.Time
}
type StatusService interface {
	// StatusUpdates groups the last 24 h of status updates by sender, newest group first.
	StatusUpdates(ctx context.Context) ([]StatusGroup, error)
}
```

`internal/model/capabilities_poll.go` (M6):
```go
type NewPoll struct {
	Question        string
	Options         []string // 2..12 unique non-empty options
	SelectableCount int      // 1 = single choice, 0 = any number
}
func (p NewPoll) Validate() error // wraps ErrInvalid; limits: question ≤ 255 runes, option ≤ 100 runes
type PollService interface {
	SendPoll(ctx context.Context, chatID string, p NewPoll) (Message, error)
	// SendPollVote replaces our vote (empty = withdraw). *backend.Backend has this exact method.
	SendPollVote(ctx context.Context, chatID, pollID string, selected []string) error
	PollDetails(ctx context.Context, chatID, pollID string) (Poll, error)
}
```

`internal/model/capabilities_contactshare.go` (M6):
```go
type Contact struct {
	JID, Phone         string
	FullName, PushName string
	IsBusiness         bool
}
func (c Contact) DisplayName() string // FullName, then PushName, then Phone, then JID user part
type ContactShare interface {
	ShareableContacts(ctx context.Context) ([]Contact, error) // address book, sorted by DisplayName
	SendContactCard(ctx context.Context, chatID string, c Contact) (Message, error)
}
```

`internal/model/capabilities_calls.go` (M6):
```go
const ( // Call.State values (voip phase names)
	CallStateIdle        = "idle"
	CallStateCalling     = "calling"
	CallStateRinging     = "ringing"
	CallStateConnecting  = "connecting"
	CallStateActive      = "active"
	CallStateEnded       = "ended"
	CallStateWaitingRoom = "waiting_room"
)
const (
	CallIncoming = "incoming" // Call.Direction
	CallOutgoing = "outgoing"
)
type AudioDevice struct {
	ID, Name string
	Default  bool
}
type AudioDevices struct {
	Inputs, Outputs   []AudioDevice
	InputID, OutputID string // selected; "" = system default
}
// CallService: *backend.Backend already has every method except ListAudioDevices.
type CallService interface {
	PlaceCall(ctx context.Context, target string) error
	AnswerCall() error
	RejectCall() error
	HangUp() error
	CurrentCall() Call
	ListAudioDevices(ctx context.Context) (AudioDevices, error)
	SetAudioInput(id string) error
	SetAudioOutput(id string) error
}
```

`internal/model/capabilities_settings.go` (M6):
```go
type ThemeColors map[string]map[string]string // React THEME: group → label → "#rrggbb" or "#rrggbbaa"; treat as immutable
type Settings struct {
	Theme       string // "system" | "light" | "dark"
	ThemeColors ThemeColors // nil = built-in palette
	// Privacy
	ReadReceipts, BlockUnknown, DisableLinkPreviews bool
	// Notifications
	MessageNotifications, ShowPreviews, ShowReactionNotifications, StatusReactions bool
	CallNotifications, IncomingCallSounds, IncomingSounds, OutgoingSounds        bool
	// General
	StartAtLogin, MinimizeToTray bool
	Language                     string // BCP 47 tag, "en" default
	FontScale                    int    // percent: 80, 90, 100, 110, 120, 130
	// Chats
	SpellCheck, ReplaceTextWithEmojis, EnterIsSend bool
}
const MaxCustomCSS = 1 << 20 // bytes
var FontScales = []int{80, 90, 100, 110, 120, 130}
func DefaultSettings() Settings // React defaults except decision 5 (EnterIsSend true, MinimizeToTray false), Theme "system"
func (s Settings) Validate() error // wraps ErrInvalid: theme, font scale, language ≤ 35 bytes [A-Za-z0-9-], colours "#rgb/#rrggbb/#rrggbbaa", ≤ 64 groups × 64 labels
type SettingsService interface {
	LoadSettings(ctx context.Context) (Settings, error)
	SaveSettings(ctx context.Context, s Settings) error // validates, persists, applies effects; EventSettingsChanged follows
	CustomCSS(ctx context.Context) (string, error)
	SetCustomCSS(ctx context.Context, css string) error // ErrInvalid when > MaxCustomCSS
}
```

`internal/i18n/i18n.go`:
```go
type Language struct{ Tag, Name string } // Name in its own language
func T(msgid string) string                      // msgid is the English text; missing → msgid
func Tf(msgid string, args ...any) string        // fmt.Sprintf(T(msgid), args...)
func N(singular, plural string, n int) string    // English plural rule unless the catalog has "singular\x00plural"
func Register(tag, name string, catalog map[string]string) // init-time; panics on duplicate tag or empty tag
func SetLanguage(tag string) error               // ErrUnknownLanguage keeps the current one
func Current() string
func Languages() []Language                       // "en" first, then by tag
var ErrUnknownLanguage = errors.New("i18n: unknown language")
```
Safe for concurrent use (current catalog behind `atomic.Pointer`); "en" is built in with an empty catalog.

`internal/view`:
```go
// rows.go: mergeUpdate also keeps old's aux pointers where m's are nil.
// richtext.go:
func CaptionRichWithNames(m model.Message, name NameFunc) (text string, spans []AttrSpan) // like BubbleRichWithNames without the placeholder
```

`internal/backend/enrich.go`:
```go
// enricher attaches aux data to freshly read messages of one chat (store
// reads only, no network). It may set aux fields on the elements of msgs,
// which the caller owns and has not published yet. Errors are logged by the
// enricher and leave the field nil.
type enricher func(b *Backend, chatID string, msgs []model.Message)
func registerEnricher(name string, f enricher) // init() only; panics on duplicate/empty name or nil f
func (b *Backend) enrich(chatID string, msgs []model.Message) // runs all enrichers in name order; recovers and logs a panicking enricher
```
Called by: `FetchMessages` (after `fillSenderNames`), `SendText`/`Send` results, and `handler.go` before an `EventNewMessage` is published (live and history), on a copy. Not called for `EventMessageUpdate` (merge keeps aux).

- [ ] **Step 1: Failing tests:** `TestAuxSame` (nil/nil, same pointer, equal-but-distinct values → false), `TestSettingsDefaults`, `TestSettingsValidate` (every field: bad theme, font scale 85, language 36 bytes / with space / empty, colour `#12345`, 65 groups, label > 64, huge map; valid edge values), `TestNewPollValidate` (1 option, 13 options, duplicate, empty, 256-rune question, 101-rune option, multibyte at limit), `TestContactDisplayName` (fallback chain, LID JID), `TestSendOptionsIsZero`, `TestEventTypeAppendOnly` (numeric values of existing constants unchanged: `EventNotify == 17`, new ones 18..24), i18n: `TestTDefault`, `TestRegisterSetLanguage`, `TestUnknownLanguage`, `TestN`, `TestConcurrentSetLanguage` (-race), `TestRegisterPanics`; view: `TestMergeUpdateKeepsAux`, `TestMergeUpdateReplacesAux`, `TestCaptionRichWithNames` (media with/without caption, deleted, mention offsets); backend: `TestEnricherOrderAndPanic`, `TestRegisterEnricherPanics`, `TestFetchMessagesEnriched`, `TestLiveMessageEnriched`, `TestSendEnriched` (fake `waClient`, test-only enricher registered and removed via a `t.Cleanup` helper `withEnricher(t, name, f)`).
- [ ] **Step 2:** Implement the model files, `errors.go`, `i18n`, view changes, `enrich.go` and the three call sites; add `var _ model.LinkPreviewer = (*Backend)(nil)` and `var _ model.ChannelLister = (*Backend)(nil)` to `capabilities.go`. Godoc on every exported name (state units, ordering, nil meaning, which event follows, threading).
- [ ] **Step 3:** Verify no method-name clash: `go vet ./...`; a compile-only test in `internal/backend/capabilities_test.go` documents which interfaces `*Backend` satisfies today (`LinkPreviewer`, `ChannelLister`, `GroupMembers`, `TypingSender`, `ContactNamer`, `TimedMuter`). Planned method names (`SendTextWith`, `React`, `PinMessage`, `ListPinned`, `DeleteForMe`, `Revoke`, `MessageInfoOf`, `FetchMedia`, `MediaThumbnail`, `SaveMediaAs`, `MediaFileName`, `SendMedia`, `GroupDetails`, `LeaveGroup`, `ContactDetails`, `SetBlocked`, `IsBlocked`, `ReportChat`, `ChatGallery`, `ListCommunities`, `CommunityInfo`, `StatusUpdates`, `SendPoll`, `PollDetails`, `ShareableContacts`, `SendContactCard`, `ListAudioDevices`, `LoadSettings`, `SaveSettings`, `CustomCSS`, `SetCustomCSS`) must not exist on `*backend.Backend` with another signature — grep and list in the report.
- [ ] **Step 4:** `go test -race -cover ./internal/model/ ./internal/i18n/ ./internal/view/ ./internal/backend/` → model, i18n, view ≥ 95 %; backend stays ≥ 95 %; `go test -race ./...` green.
- [ ] **Step 5:** Report (files, coverage, clash list). Controller commits `feat(model): contracts for message features, media, info, polls, calls and settings`.

---

### Task C2: Fake implementations and scenarios `m3`, `m4`, `m5`, `m6`, `m6-call`

**Depends on:** C1. **Runs in parallel with:** C3.

**Files:**
- Modify `internal/fake/fake.go` (Options, Backend state, `FetchMessages` returns aux, interface assertions), `internal/fake/scenarios.go` (names, dispatch to fixture builders).
- Create `internal/fake/actions.go`, `media.go`, `mediagen.go`, `info.go`, `communities.go`, `status.go`, `polls.go`, `contactshare.go`, `calls.go`, `settings.go`, `fixtures_m3.go`, `fixtures_m4.go`, `fixtures_m5.go`, `fixtures_m6.go`, `testdata/sample.webm` (see Step 2); tests `<file>_test.go` for each.

**Interfaces:**
- `fake.Options` appends `MediaDir string // generated media files; default <user cache dir>/whats4linux/fake/<scenario>/media`.
- `*fake.Backend` implements every C1 interface: `MessageActions`, `LinkPreviewer`, `MediaService`, `GroupService`, `ContactInfoService`, `Blocker`, `MediaGallery`, `CommunityService`, `ChannelLister`, `StatusService`, `PollService`, `ContactShare`, `CallService`, `SettingsService` (one `var _ model.X = (*Backend)(nil)` per file). Test hook: `func (b *Backend) SimulateIncomingCall(peerJID string)` (emits ringing `EventCall`). `Scenarios()` adds `"m3", "m4", "m5", "m6", "m6-call"`.
- Fixture IDs exported for milestone tests (all in the `mN` scenario; each `mN` = default fixtures + milestone chats, newest so they sort on top):
  - m3: `M3DirectID`, `M3GroupID`; messages `M3MsgQuoteTarget`, `M3MsgReply`, `M3MsgReplyMissing`, `M3MsgReacted` (5 reactors, 3 emojis, one ours), `M3MsgReactedMany` (20 reactors), `M3MsgLink` (preview + thumbnail), `M3MsgLinkNoThumb`, `M3MsgPinnedA`, `M3MsgPinnedB`, `M3MsgOwnRecent` (revocable), `M3MsgOwnOld` (outside revoke window → `ErrExpired`), `M3MsgReceipts` (group, 6 recipients: read/delivered/sent/played mix).
  - m4: `M4ChatID`, `M4GroupID`; `M4MsgImage` (landscape, caption with entities), `M4MsgImagePortrait`, `M4MsgImageTiny` (8×8), `M4MsgSticker`, `M4MsgGIF`, `M4MsgVideo`, `M4MsgVoice` (Voice, 0:07), `M4MsgAudio` (file, 3:12), `M4MsgDoc` (PDF), `M4MsgDocLongName`, `M4MsgRemote`, `M4MsgDownloading` (Progress 40), `M4MsgFailed`, `M4MsgExpired`.
  - m5: `M5GroupID` (14 members: owner, 2 admins, self admin, 1 unnamed), `M5ContactID` (About set, business), `M5BlockedID`, `M5CommunityID` (announcement + 3 groups), `M5ChannelIDs []string` (3), status senders `M5StatusIDs []string` (3: text, image, two-item), gallery content in `M5GroupID` (12 media, 5 links, 4 docs).
  - m6: `M6GroupID`, `M6MsgPollSingle` (votes from 4, ours on option 2), `M6MsgPollMulti` (SelectableCount 0), `M6MsgPollNoVotes`, `M6MsgContact` (one card), `M6MsgContacts` (3 cards, one with waid), `M6CallPeerID`; 20 shareable contacts (emoji, Devanagari, Arabic, no name → phone); 2 input + 3 output audio devices; settings with non-default values. `m6-call`: m6 plus an incoming ringing call from `M6CallPeerID` at start.

Behaviour (each operation: honours ctx, returns `ErrClosed` after `Close`, `model.ErrNotFound` for unknown chat/message, emits the event named in the C1 godoc via `emitLocked`, copy-on-write aux pointers):
- actions: React replaces/removes our entry; PinMessage / ListPinned (7-day expiry); DeleteForMe removes rows; Revoke (`ErrNotAllowed` for others' messages in direct chats, `ErrExpired` past 48 h for the fake); MessageInfoOf from fixture recipients (direct → nil recipients); SendTextWith sets `ReplyToID`/`Quote`.
- media: FetchMedia walks Remote → Downloading(0, 40, 80) → Ready on `StatusStep` ticks with `EventMediaProgress`; Failed fixture fails once then succeeds; Expired → `ErrExpired`; SaveMediaAs copies (refuses a destination that is a directory or symlink); SendMedia validates the file exists and kind/mime agree.
- info/community/status/polls/contacts/calls/settings: in-memory state seeded by fixtures; LeaveGroup flips `SelfIsMember` and emits both events; SetBlocked updates `ContactInfo.Blocked`; ReportChat returns nil (fake accepts); polls tally via votes and emit `EventMessageUpdate` with the new `Message`; PlaceCall walks calling → ringing → active; HangUp → ended → idle; SaveSettings validates (`ErrInvalid`) and emits `EventSettingsChanged`.

- [ ] **Step 1: Failing tests** per file, table-driven: happy path, unknown IDs, cancelled ctx, closed backend, event emitted with the right payload, aux pointer replaced (old value untouched), concurrent calls (-race); `TestScenarioDeterministic` (two builds with one seed → equal fixtures and byte-identical generated files), `TestScenarioNames`, `TestMediaFilesGenerated` (PNG decodes with fixture dims, WAV header duration matches, PDF starts with `%PDF-`), `TestCapabilitiesClosed`, `TestDefaultScenarioUnchanged` (default fixtures equal M2's — guards M2 screenshots).
- [ ] **Step 2:** Implement. `mediagen.go` writes deterministic PNGs (gradient + shapes from seed), a sine-wave WAV, and a one-page PDF in pure Go into `MediaDir` (0600 files, 0700 dir, never follows symlinks). Video: commit `internal/fake/testdata/sample.webm` (≤ 64 KB, generated locally with `gst-launch-1.0 videotestsrc num-buffers=30 ! vp8enc ! webmmux ! filesink`; embedded with `//go:embed`); if GStreamer tools are unavailable, report NEEDS_CONTEXT instead of committing a file of unknown origin.
- [ ] **Step 3:** `go test -race -cover ./internal/fake/` → ≥ 95 %. Run `--fake m3|m4|m5|m6|m6-call --screenshot` once each to confirm the scenarios load (screens look like M2 until milestones add UI).
- [ ] **Step 4:** Report (fixture ID list, coverage). Controller commits `feat(fake): capability fakes and m3–m6 scenarios`.

---

### Task C3: UI extension points, Host facade and event routing

**Depends on:** C1. **Runs in parallel with:** C2 (uses a small in-test backend, not the C2 fakes).

**Files:**
- Create `internal/ui/gtk/host.go`, `registry.go`, `bubbleparts.go`, `msgactions.go`, `headerslots.go`, `composerslots.go`, `sidepanel.go`, `pages.go`, `sidebartabs.go`, `eventhooks.go`, `prefs.go`, `css/extensions.css`; tests `registry_test.go`, `extensions_test.go` (shared helper), `host_gtk_test.go`, `bubbleparts_gtk_test.go`, `msgactions_gtk_test.go`, `sidepanel_gtk_test.go`, `pages_gtk_test.go`, `sidebartabs_gtk_test.go`, `composerslots_gtk_test.go`, `eventhooks_test.go`, `prefs_test.go`.
- Modify `app.go` (Host, panel/page hosts, event dispatch, startup hooks, shortcuts, close-to-tray pref, screenshot actions), `bubble.go` (slots, menu triggers), `chatview.go` (header slots, banners, jump/highlight, rebind, chat-area access), `chatctl.go` (`UpdateMessage`, `EventMessageRemoved`, send options, `AuxSame` in `timelineRowEqual`), `composer.go` (accessory slots, `EnterIsSend` pref), `sidebar.go` (tab strip, menu items, footer), `context.go` (`Host`, prefs), `screenshot.go` (`Show` readiness), `cmd/gtk.go` (`--show` flag); wrap user-visible strings of all shared UI files with `i18n.T`.
- File names avoid milestone patterns (`messagemenu_*`, `quote*`, `reactions*`, `emoji*`, `linkpreview*`, `pinbanner*`, `msginfo*`, `media*`, `lightbox*`, `attach*`, `player*`, `chatinfo*`, `members*`, `communities*`, `channels*`, `status*`, `gallery*`, `poll*`, `contactshare*`, `call*`, `settings*`, `theme_selector*`).

**Interfaces** (package `gtkui`; registration functions are unexported, called from `init()` in milestone files; all methods main-thread only):

`registry.go`:
```go
// Registration after newUI froze the registry panics; so do duplicate IDs,
// empty IDs, nil callbacks and two SlotContent parts for one MessageKind.
// Lists are ordered by (Order, ID).
func registerBubblePart(s BubblePartSpec)
func registerMessageAction(a MessageAction)
func registerHeaderAction(a HeaderAction)
func registerHeaderTitleActivate(f func(h *Host, chat model.Chat)) // at most one
func registerChatBanner(s ChatBannerSpec)
func registerComposerAccessory(s ComposerAccessorySpec)
func registerSidebarTab(s SidebarTabSpec)
func registerSidebarMenuItem(it SidebarMenuItem)
func registerSidebarFooter(s SidebarFooterSpec)
func registerShortcut(s Shortcut)
func registerEventHandler(t model.EventType, id string, fn func(h *Host, ev model.Event))
func registerStartup(id string, fn func(h *Host))           // after the window is built and the backend started
func registerScreenshotAction(name string, fn func(h *Host, done func(error)))
```
Test helper in `extensions_test.go` (usable by every milestone's tests): `func isolateExtensions(t testing.TB)` — swaps in an empty, unfrozen registry and restores the previous one in `t.Cleanup`.

`host.go`:
```go
type Host struct{ /* unexported: ui parts; every method is a no-op/zero when its part is absent (unit tests) */ }
func (h *Host) Context() *Context
func (h *Host) Backend() model.Backend
func (h *Host) Window() *gtk.Window
func (h *Host) Toast(text string)
func (h *Host) SelfJID() string                         // "" until known
func (h *Host) Name(jid string) (string, bool)          // cached display name (chatController.nameOf)
// Open chat
func (h *Host) OpenChat() (model.Chat, bool)
func (h *Host) SelectChat(chatID string)                // as if clicked in the chat list
func (h *Host) Message(chatID, id string) (model.Message, bool) // from the loaded window
func (h *Host) UpdateMessage(chatID, id string, f func(model.Message) model.Message) bool // copy-on-write; rebinds the row; false when not loaded
func (h *Host) RefreshOpenChat()                        // re-fetch the newest page and merge
func (h *Host) JumpToMessage(chatID, id string, done func(found bool)) // pages older history (≤ 20 pages), scrolls, highlights 1.5 s
func (h *Host) ChatArea() *gtk.Widget                   // timeline widget (drop targets)
// Composer
func (h *Host) ComposerView() *gtk.TextView             // raw view (paste/drop controllers)
func (h *Host) ComposerInsert(text string)              // at the cursor, then focus
func (h *Host) ComposerFocus()
func (h *Host) SendOptions(chatID string) model.SendOptions // merged from SendOptionSource accessories
func (h *Host) MarkSent(chatID string)                  // tells sources a send with their options succeeded
// Surfaces
func (h *Host) OpenSidePanel(p SidePanel)               // replaces the open one (its OnClose runs)
func (h *Host) CloseSidePanel(id string)                // "" = any
func (h *Host) SidePanelID() string
func (h *Host) ShowPage(p FullPage)                     // full window, above the main page
func (h *Host) ClosePage(id string)
func (h *Host) ShowContent(p ContentPage)               // replaces chat/welcome in the right pane until a chat opens
func (h *Host) CloseContent(id string)
// Appearance and preferences
func (h *Host) Prefs() model.Settings                   // last applied (DefaultSettings until then)
func (h *Host) ApplyPrefs(s model.Settings)             // theme, close-to-tray, Enter-to-send, language (saved for restart); notifies listeners
func (h *Host) OnPrefsChanged(f func(model.Settings)) (stop func())
func (h *Host) SetCSSLayer(name, css string) error      // named user provider above app CSS; "" removes; error = parse failure (old layer kept)
```

`bubbleparts.go`:
```go
type BubbleSlot int
const (
	SlotQuote     BubbleSlot = iota // inside the bubble, after sender/forwarded lines
	SlotContent                     // kind-specific body, above the text (media, poll, contact card)
	SlotBelowText                   // after the text and time (link preview)
	SlotOverhang                    // under the bubble edge (reactions pill)
	SlotSide                        // beside the bubble, visible on row hover (quick react)
)
type CaptionMode int
const (
	CaptionBelow  CaptionMode = iota // text shows m.Text without the kind placeholder
	CaptionHidden                    // text label hidden (poll, contact card)
)
type BubbleBinding struct {
	Host  *Host
	Chat  model.Chat
	Msg   model.Message
	First bool // first bubble of a sender run
	Dark  bool
}
type BubblePart interface {
	Root() gtk.Widgetter
	Bind(b BubbleBinding) bool // false hides the part (SlotContent: falls back to the placeholder text)
	Unbind()                   // row recycled or message changed; drop references
}
type BubblePartSpec struct {
	ID          string
	Slot        BubbleSlot
	Order       int
	Kinds       []model.MessageKind // SlotContent: required; others: nil = every kind
	Caption     CaptionMode         // SlotContent only
	BubbleClass string              // CSS class added to the bubble while bound (e.g. "sticker" = transparent)
	New         func(h *Host) BubblePart // created lazily per recycled row
}
```
Rows create parts on first need and keep them; each bind hides/unbinds parts that do not apply. A deleted message binds no parts.

`msgactions.go`:
```go
type MessageActionCtx struct {
	Host   *Host
	Chat   model.Chat
	Msg    model.Message
	Anchor gtk.Widgetter // the bubble, for popovers
}
type MessageAction struct {
	ID, Label   string
	Icon        *iconDef // nil = none
	Order       int
	Danger      bool // red label (delete)
	DoubleClick bool // also runs on double-click beside the bubble (React reply); at most one
	Visible     func(a MessageActionCtx) bool // nil = always
	Activate    func(a MessageActionCtx)
}
func visibleMessageActions(all []MessageAction, a MessageActionCtx) []MessageAction // pure; tested without display
```
Triggers (C3 builds them in `bubble.go`, inert when no action is visible): hover chevron at the bubble's top-right (React `MessageMenu`), right-click anywhere on the bubble (the selectable text label's extra menu gets the same entries as a section), Menu key / Shift+F10 while the text label has focus. The popover uses the existing `chat-menu` style.

`headerslots.go`:
```go
type HeaderAction struct {
	ID       string // "call" and "info" replace the built-in decorative icons
	Order    int    // built-ins: call 10, info 20
	Icon     iconDef
	Tooltip  string
	Visible  func(chat model.Chat) bool // nil = always
	Activate func(h *Host, chat model.Chat)
}
type ChatBanner interface {
	Root() gtk.Widgetter
	SetChat(chat model.Chat) // chat.ID == "" when the chat view closes
}
type ChatBannerSpec struct {
	ID    string
	Order int
	New   func(h *Host) ChatBanner // shown between the header and the history-sync row
}
```

`composerslots.go`:
```go
type ComposerSlot int
const (
	ComposerLeft   ComposerSlot = iota // in the pill before the text ("emoji" replaces the decorative icon)
	ComposerAttach                     // in the pill after the text ("attach" replaces the decorative icon)
	ComposerAbove                      // bar above the input row (reply bar, attachment preview)
)
type ComposerAccessory interface {
	Root() gtk.Widgetter
	SetChat(chat model.Chat) // chat switched (reset per-chat state); ID "" = closed
}
type SendOptionSource interface { // optional on a ComposerAccessory
	SendOptions(chatID string) model.SendOptions
	Sent(chatID string)
}
type ComposerAccessorySpec struct {
	ID    string
	Slot  ComposerSlot
	Order int
	New   func(h *Host) ComposerAccessory
}
func mergeSendOptions(chatID string, srcs []SendOptionSource) model.SendOptions // pure: first non-empty QuotedID in order
```
Send path (`chatctl.send`): options from `mergeSendOptions`; non-zero options and a backend implementing `model.MessageActions` → `SendTextWith`, else `SendText`; on success every source gets `Sent(chatID)`; on failure nothing is cleared. Enter sends when `Prefs().EnterIsSend`, otherwise Ctrl+Enter sends and Enter inserts a newline.

`sidepanel.go` / `pages.go`:
```go
type SidePanel struct {
	ID, Title string
	Body      gtk.Widgetter
	Width     int    // 0 = 400 px (React ChatInfo/PollVotesSidebar md:w-[400px])
	OnClose   func() // runs once: close button, Escape, replaced, chat switched, logout
}
type FullPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // Escape closes the top page unless the page consumed it
}
type ContentPage struct {
	ID      string
	Body    gtk.Widgetter
	OnClose func() // runs when a chat opens, another content page is shown, or logout
}
```
The side panel host renders the React panel header (back arrow + title, `side-panel` CSS class in `css/extensions.css`) and the body in a scrolled window; it sits right of the chat view inside the content pane.

`sidebartabs.go`:
```go
type SidebarTab interface {
	Root() gtk.Widgetter
	Shown()            // tab selected
	Hidden()
	Filter(term string) // search bar text
}
type SidebarTabSpec struct {
	ID, Label         string // built-in "chats" (Order 0)
	Order             int
	SearchPlaceholder string // "" hides the search bar on this tab
	New               func(h *Host) SidebarTab
}
type SidebarMenuItem struct { // header ⋮ menu; built-in "logout" Order 100
	ID, Label string
	Order     int
	Activate  func(h *Host)
}
type SidebarFooterSpec struct { // bottom of the sidebar (React CallOverlay)
	ID    string
	Order int
	New   func(h *Host) gtk.Widgetter
}
```
The pill tab strip (React `ChatScreen.tsx` chats/communities/channels/status) appears only when ≥ 2 tabs are registered, so M2's look is unchanged until M5.

`eventhooks.go` / `app.go`:
```go
type Shortcut struct {
	ID, Trigger string // GtkShortcutTrigger syntax, e.g. "<Control>plus"
	Activate    func(h *Host) bool
}
func (u *ui) dispatchExtensions(ev model.Event) // after the built-in switch, every event type; recovers + logs per handler
```
Built-in routing added by C3 (not milestone work): `EventMessageRemoved` removes rows from the open chat and refreshes the chat list; `EventGroupUpdate` with a `Chat`-level change refreshes the sidebar row. Everything else new (`EventReaction`, `EventPinsChanged`, `EventReceipt`, `EventMediaProgress`, `EventBlockChanged`, `EventStatusUpdate`, `EventSettingsChanged`, `EventCall`, `EventNotificationsToggled`, aux-only `EventMessageUpdate`) reaches milestones only through `registerEventHandler`.

`gtkui.Options` appends `Show string // screenshot action name ("" = none)`; `cmd/gtk.go` adds `--show <name>`; `ready()` waits for the action's `done` (error → screenshot fails with it; unknown name → usage error listing registered names).

- [ ] **Step 1: Failing tests (pure):** `TestRegistryOrder`, `TestRegistryDuplicates`, `TestRegistryFrozen`, `TestRegistryNilCallbacks`, `TestContentKindConflict`, `TestVisibleMessageActions` (nil Visible, all hidden, DoubleClick uniqueness), `TestMergeSendOptions`, `TestSendPathUsesOptions` (recorder backend with/without `MessageActions`; failure keeps options; success calls `Sent`), `TestTimelineRowEqualAux`, `TestRemovedMessages`, `TestPrefsListeners` (stop func, order), `TestEnterIsSendPref`, `TestExtensionPanicContained`, `TestDispatchAllTypes`.
- [ ] **Step 2: Failing display tests:** `TestBubblePartsRecycle` (image+quote+reactions ↔ text, parts hidden/unbound, BubbleClass removed), `TestCaptionModes`, `TestMessageMenuTriggers` (chevron, right-click, Shift+F10; no actions → no menu), `TestHeaderActionReplacesDefault`, `TestChatBannerLifecycle`, `TestComposerSlots` (defaults present without registrations; replaced by ID), `TestSidePanelLifecycle` (open, replace → OnClose once, Escape, chat switch, logout), `TestFullPageAndContentPage`, `TestSidebarTabsStrip` (1 tab → hidden strip; 4 tabs → pills, search placeholder per tab), `TestSidebarMenuItems`, `TestJumpToMessage` (loaded, needs 3 older pages, not found after limit), `TestUpdateMessageRebinds`, `TestScreenshotAction`, `TestM2LookUnchanged` (no registrations: header, composer, sidebar widget trees equal M2's).
- [ ] **Step 3:** Implement; wrap shared-file strings with `i18n.T`; document every slot with its React source (`MessageItem.tsx`, `MessageMenu.tsx`, `ChatHeader.tsx`, `ChatDetail.tsx` pinned banner, `ChatInput.tsx`, `ChatScreen.tsx` tabs/CallOverlay, `ChatInfo.tsx` panel header, `SettingsScreen.tsx` full page).
- [ ] **Step 4:** `go vet ./... && go test -race ./...` plus non-race `go test ./internal/ui/gtk/ ./cmd/`; pure helpers in `internal/ui/gtk` ≥ 95 % (list functions and their coverage); idle CPU on the chat page unchanged (< 0.3 s / 5 s); `--fake default` screenshots identical to M2 (`m2-*` light/dark, pixel diff 0 or explained).
- [ ] **Step 5:** Report (registry/Host surface, screenshot diff, coverage). Controller commits `feat(ui): extension points for message features, media, panels and settings`.

---

## Appendix A — capability → milestone → backend file

| Interface (model) | Milestone | Backend file(s) to create | Already satisfied by `*Backend` |
|---|---|---|---|
| `MessageActions` | M3 | `actions_messages.go` | no |
| `LinkPreviewer` | M3 | — | yes (`media.go`) |
| `MediaService` | M4 | `media_service.go`, `upload_*.go`, `thumbs_*.go` | no |
| `GroupService`, `ContactInfoService` | M5 | `group_service.go`, `group_contact.go` | no |
| `Blocker` | M5 | `block_service.go` | no |
| `MediaGallery` | M5 | `group_gallery.go` (+ `store/gallery.go`) | no |
| `CommunityService` | M5 | `community_service.go` | no |
| `ChannelLister` | M5 | — | yes (`chats.go`) |
| `StatusService` | M5 | `status_service.go` | no |
| `PollService` | M6 | `poll_service.go` (`SendPollVote` exists in `poll.go`) | partly |
| `ContactShare` | M6 | `contacts_share.go` | no |
| `CallService` | M6 | `calls_service.go` (`ListAudioDevices` only) | all but one method |
| `SettingsService` | M6 | `settings_service.go`, `privacy_*.go`, `autostart*.go` | no |

Aux enrichers (`registerEnricher` in `init()`): `quote` and `reactions` and `linkpreview` (M3), `media` (M4), `poll` and `contact` (M6). Data sources already in the store: `ReactionsFor`, `PinnedMessages`, `LinkPreview`, `MessageWithMedia`/`Images`/`Thumbnail`, `PollsFor`/`PollVotes`, `Message` (quote lookup), `Calls`.

## Appendix B — React references per extension point

| Extension point | React file (`git show 6709253:frontend/src/...`) |
|---|---|
| Bubble slots, double-click reply, hover react | `components/chat/MessageItem.tsx` |
| Message menu | `components/chat/MessageMenu.tsx` |
| Quote / reactions / link preview parts | `QuotedMessage.tsx`, `Reactions.tsx`, `LinkPreview.tsx` |
| Media part, lightbox page | `MediaContent.tsx`, `components/Lightbox.tsx` |
| Header actions, title click | `components/chat/ChatHeader.tsx` |
| Pinned banner, side panels | `screens/ChatDetail.tsx`, `ChatInfo.tsx`, `PollVotesSidebar.tsx` |
| Composer slots | `components/chat/ChatInput.tsx` |
| Sidebar tabs, footer (call), content pages (community home) | `screens/ChatScreen.tsx`, `Communities.tsx`, `CallOverlay.tsx` |
| Full pages (settings, story viewer) | `screens/SettingsScreen.tsx`, `screens/settingscreens/*`, `Status.tsx` |
| Settings model | `store/useAppSettingsStore.ts`, `theme.config.ts` |

## Controller decisions (2026-12-12)
1. **Approved by the user:** new table `message_receipts(chat_jid, message_id, recipient_jid, status, ts)` (PK chat_jid+message_id+recipient_jid, FK to messages ON DELETE/UPDATE CASCADE), and columns `messages.reply_to_kind INTEGER`, `messages.reply_to_text TEXT`. Spec updated. Schema migration via the store's user_version (bump to 2 with an ordered migration step). The store work for these is part of C1.
2. Confirmed: each milestone implements its own backend capability methods in its own new files; C provides contracts, fakes, the enricher hook and the interfaces the backend already satisfies.
3. Accepted: the extra file ownership proposed (fake files per area, new store query files, i18n catalogs).
4. Defaults: Enter sends; closing the window quits (ruling R6, matches the old app) — both remain user-changeable in M6 settings.
5. Language change applies after restart (acceptable).
