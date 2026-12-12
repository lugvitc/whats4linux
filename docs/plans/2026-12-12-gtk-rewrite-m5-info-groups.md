# GTK Rewrite — Milestone 5: Chat info and groups — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Everything the web app's chat-info and group surfaces promise works for real: the chat info side panel for contacts (large avatar, name, number, About, business badge, mute, media/links/docs gallery, block/unblock, report) and groups (subject, description, created-by line, members with admin badges + search, exit group, report), the Communities tab (list, community home with announcements and linked groups), the Channels tab (followed newsletters), the Status tab with a story viewer (text/image/video, progress, auto-advance, keyboard), group-admin "delete for everyone" of other members' messages (M1 `TODO(M5)`), and live consumption of `EventGroupUpdate`, `EventBlockChanged`, `EventStatusUpdate`.

**Architecture:** M5 only **adds files** on top of the contracts (`docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md`, tasks C1–C3). Backend: each capability (`GroupService`, `ContactInfoService`, `Blocker`, `MediaGallery`, `CommunityService`, `StatusService`) gets its own file with `var _ model.X = (*Backend)(nil)`; whatsmeow methods the shared `waClient` seam lacks are reached through a **file-local sub-interface asserted on the client** (`client.(waGroupClient)`; `waAdapter` embeds `*whatsmeow.Client`, so production satisfies it; tests wrap `*fakeWA`), so `client.go` is never edited. Live whatsmeow events reach M5 code through the backend event-hook registry requested in Decision 1. Cross-capability use inside M5 (e.g. `ContactDetails` asking `Blocker`) goes through `any(b).(model.Blocker)` so every task compiles alone. UI: the side panel (`Host.OpenSidePanel`), header action `"info"` + title activation, chat banner, sidebar tabs (`communities`, `channels`, `status`), content pages (community home / welcome), a full page (story viewer), event handlers and screenshot actions — all through the C3 registries. Pure logic lives in `internal/view/{members,status}.go` and `*_model.go` files in `internal/ui/gtk`.

**Tech Stack:** as M1/M2/C (Go 1.26.5, gotk4 v0.3.1 / GTK ≥ 4.14, whatsmeow `v0.0.0-20261127144454-3fe87b230cba`, sqlite). GtkVideo + GtkMediaFile (GStreamer) for video statuses; `gtk.UriLauncher` / `gtk.FileLauncher` (GTK 4.10) for links and documents.

**Spec:** `docs/specs/2026-12-11-gtk-rewrite-design.md` (approved; "Parity means working behaviour": exit group, block/unblock, report contact/group). Controller brief: `.superpowers/sdd/m3-6-parallel-brief.md`. Contracts: `docs/plans/2026-12-12-gtk-rewrite-m3-6-contracts.md` (code **only** against its types, interfaces, registries and `Host`). Prior format: `docs/plans/2026-12-12-gtk-rewrite-m2-core-messaging.md`. React reference: `git show 6709253:frontend/src/components/chat/{ChatInfo,Communities,Status}.tsx`, `screens/ChatScreen.tsx` (tabs, community home, story viewer mount), `screens/ChatDetail.tsx` (info toggle, Escape), `components/chat/ChatHeader.tsx` (title click + info icon), `assets/svgs/chat_info_icons.tsx` (icons).

## Global Constraints

- All M1/M2/contracts Global Constraints apply: one module; gotk4 v0.3.1, GTK ≥ 4.14; no Wails/WebKit/HTML/base64; GTK calls on the main thread only; backend I/O (disk and network) never on the main thread — goroutine + `Context.Post`; UI and fake never import `internal/backend` or whatsmeow; no schema change (gallery is a query on existing tables/indexes); conventional commits, no AI attribution; the controller commits per task.
- **Ownership (brief + contracts addendum):** M5 creates only: backend `group_*.go`, `block_*.go`, `community_service.go`, `status_service.go`; store `gallery*.go`; view `members.go`, `status.go`; ui `chatinfo*.go`, `members*.go`, `gallery*.go`, `communities*.go`, `channels*.go`, `status*.go`; css `info*.css`; fake `info.go`, `communities.go`, `status.go`, `fixtures_m5.go` (edit only if a fixture is missing — report it). **Addendum requested (Decision 6):** M5 also edits the pre-existing, otherwise unowned `internal/backend/groups.go` (one call in `syncGroups`), and splits CSS into `info.css`, `info-gallery.css`, `info-communities.css`, `info-status.css` so parallel UI tasks never share a file.
- Never edit shared files (`internal/model/*`, `backend/{enrich,messages,handler,capabilities,client,backend,session}.go`, `fake/{fake,scenarios}.go`, `ui/gtk/{app,bubble,chatview,chatctl,composer,sidebar,chatmenu,context,host,registry,avatar,chatrow,…C3 files}.go`). Calling their unexported helpers from M5 files is fine (`b.op`, `b.loggedIn`, `b.st()`, `b.canon`, `b.publish`, `b.publishChatUpdate`, `b.storeGroup`, `b.contactFor`, `b.startBackground`, `b.enrich`, `NewAvatar`, `newIcon`, `decodeAvatar`, `squareCrop`, `rgbaTexture`, `newChatRow`, `chatActions`). A needed contract change → NEEDS_CONTEXT to the controller.
- React parity (React wins; stubs must work — user decision 1A). React shows **no** add/remove-member or promote/demote actions and **no** community "join group" action → out of scope (Decision 4). React's "Disappearing messages · Off" row is a stub with no contract → hidden until Decision 5.
- Pure Go (`internal/view`, `internal/store`, `internal/backend`, `*_model.go` + other non-widget helpers in `internal/ui/gtk`) ≥ 95 % statement coverage with edge cases: empty/nil, oversized input (10 KB names/queries, 1024-member groups, 10 000 gallery rows), unknown/invalid JIDs (`""`, direct vs group vs newsletter vs `status@broadcast`, LID unmapped, garbage), cancelled contexts, closed backend, offline client, multibyte text (emoji, Devanagari, Arabic, Turkish İ/ı). GTK widgets: display smoke tests `//go:build !race`, skip without a display (see `sidebar_gtk_test.go`); tests use `isolateExtensions(t)` (C3) before registering anything.
- Every async UI load is cancellable (per-panel/page `context.WithCancel`, cancelled in `OnClose`/`Hidden`) and generation-checked so a late result never lands in a reused widget; thumbnail/avatar hydration uses ≤ 4 workers (React pattern). Idle CPU with the M5 surfaces closed is unchanged (< 0.3 s / 5 s); the story timer runs only while the viewer is visible and unpaused.
- Strings through `i18n.T`/`Tf`/`N`. Icons from React SVG paths as `iconDef{24, "<d>"}`.
- The real binary may be run only to reach the QR page. Do not commit; report to the controller.

## Decisions for the controller (contract gaps — need a ruling before or during Wave A)

1. **Backend event hooks (blocking for B1–B3 live paths).** `handler.go` is shared and M5 must (a) see `*events.GroupInfo`, `*events.JoinedGroup`, `*events.Blocklist` and status `*events.Message` to publish `EventGroupUpdate`/`EventBlockChanged`/`EventStatusUpdate`, and (b) accept revokes from group admins (`apply()` rejects any non-author revoke — M1 `TODO(M5)`). Proposed C addendum, new shared file `internal/backend/hooks.go` + two call sites in `handler.go`:
   ```go
   // eventHook sees every whatsmeow event of the current session after the
   // built-in handling, on whatsmeow's goroutine: local I/O only (network via
   // b.startBackground). Hooks run in name order; a panic is recovered and logged.
   type eventHook func(b *Backend, evt any)
   func registerEventHook(name string, f eventHook) // init only; panics on dup/empty/nil
   // revokeAuthorizer: may senderID revoke targetID (authored by someone else) in chatID?
   // Local data only; any true wins.
   type revokeAuthorizer func(b *Backend, chatID, targetID, senderID string) bool
   func registerRevokeAuthorizer(name string, f revokeAuthorizer)
   // handleSessionEvent: b.runEventHooks(evt) after the switch (also for default).
   // apply(): `!sameAuthor(...) && !(c.op == opRevoke && b.revokeAuthorized(m.ChatID, c.target, m.SenderID))`.
   ```
   **Fallback if C cannot take it:** Task B0 (Wave A0, alone) creates the identical API as M5-owned `internal/backend/group_hooks.go` plus the two call sites in `handler.go`; B1–B3 move one wave later. Either way B1–B3 code is identical.
2. **Outgoing admin revoke is M3's `Revoke`.** No contract change, but M3 must: for a `!FromMe` message in a group, call `any(b).(model.GroupService)` → `GroupDetails(ctx, chatID).SelfIsAdmin` (served from B1's cache, no network within 60 s) else `ErrNotAllowed`; send `BuildRevoke(chat, originalSender, id)` (original sender, not us); and its delete dialog offers "Delete for everyone" when `Msg.FromMe || SelfIsAdmin` (same assertion on `Host.Backend()`). The C2 fake must apply the same rule for `M5GroupID` (self is admin there). Please forward to the M3 planner/implementers.
3. **Report has no whatsmeow API.** Options: (a) `ReportChat` sends WhatsApp Web's undocumented `spam` IQ (`spam_list` with the last ≤ 5 incoming messages, flow account/group report) via `DangerousInternals().SendIQ` — works like the web, reverse-engineered, small ban risk if malformed; (b) `ReportChat` returns `model.ErrUnsupported`; the dialog still performs the ticked "Also block contact"/"Also exit group" and the toast says reporting is unavailable. **Recommended: (a)** with the node shape pinned by a golden test, falling back to (b) behaviour on any IQ error. B2 implements whichever is ruled; the UI (U1) handles both.
4. **Out of scope by React parity:** member add/remove/promote/demote, community "join available group" (React has neither; `CommunityGroup` has no joined flag and whatsmeow has no join-sub-group call). Confirm; otherwise a contract addition (`CommunityGroup.Joined`, `JoinCommunityGroup`) and a follow-up task.
5. **Disappearing messages row.** React renders "Disappearing messages · Off" as a stub. Under 1A it must be real or absent. Recommended: contract addition `GroupInfo.DisappearingTimer`, `ContactInfo.DisappearingTimer time.Duration` + `type DisappearingSetter interface{ SetDisappearingTimer(ctx, chatID string, d time.Duration) error }` (whatsmeow `SetDisappearingTimer`; 24 h / 7 d / 90 d / off) and a follow-up task M5-F1. Until ruled, the row is hidden.
6. **Ownership addendum:** M5 edits `internal/backend/groups.go` (`syncGroups` fills the admin cache from `GetJoinedGroups` participants) and owns `css/info-gallery.css`, `css/info-communities.css`, `css/info-status.css` besides `info.css`.
7. **`Host.SelectChat` must open chats that are not in the sidebar list** (community sub-groups with no messages, channels — `listed()` excludes newsletters — and a member's direct chat from the members list): fall back to `Backend.Chat`-style lookup (via an optional `interface{ Chat(ctx, id) (model.Chat, error) }`, which `*backend.Backend` and the fake have) or a synthetic `model.Chat{ID, Kind}`. Please confirm C3 implements it this way; U1/U3 depend on it.
8. **Convention for M3/M4/M6 (FYI):** reach extra whatsmeow methods through file-local sub-interfaces asserted on `waClient` (as here) so nobody edits `client.go`.

## Review Focus

1. Admin revoke both ways: an admin's revoke of another member's message is applied (incoming) only when the sender is a cached admin; a cold cache defers to a background admin check that applies it exactly once; non-admin revokes stay rejected; direct chats unaffected — B1 `TestRevokeAuthorizer`, `TestRevokeDeferredApplyOnce`.
2. Leaving a group / being removed / logging out while the info panel is open — panel switches to the "no longer a participant" state, banner appears, no stale admin data across sessions — B1 `TestLeaveGroup`, `TestGroupEventSelfRemoved`, `TestAdminCachePerSession`; U1 `TestChatInfoLeaveFlow`.
3. Block/unblock from the panel, from the phone (blocklist event, including `modify` refetch) and LID/PN duplicates — one `EventBlockChanged` per real change, banner and panel agree — B2 `TestBlocklistHookModifyDiff`, U1 `TestBlockedBannerFollowsEvents`.
4. Story viewer: auto-advance, video waits for `ended`, keyboard (Esc/←/→/Space), media still loading does not advance, closing stops all timers (idle CPU) — view `TestStoryPlayer*`, U4 `TestStatusViewerTimersStop`.
5. Gallery paging under churn: rapid tab switches and panel close while pages/thumbnails load — no stale rows, ≤ 4 concurrent thumbnail jobs, deleted messages disappear — store `TestGalleryMessages*`, U2 `TestGalleryPagerStaleGen`, `TestGalleryCloseCancels`.

## File ownership (this milestone)

| Task | Creates (and its tests) | Edits |
|---|---|---|
| B0 (only under Decision 1 fallback) | `backend/group_hooks.go` | `backend/handler.go` (2 call sites) |
| B1 | `backend/group_service.go`, `group_contact.go`, `group_admins.go`, `group_events.go`, `group_waclient.go` | `backend/groups.go` (Decision 6) |
| B2 | `backend/block_service.go`, `block_report.go`, `block_events.go` | — |
| B3 | `store/gallery.go`, `backend/group_gallery.go`, `backend/community_service.go`, `backend/status_service.go` | — |
| U1 | `ui/gtk/chatinfo.go`, `chatinfo_nav.go`, `chatinfo_contact.go`, `chatinfo_group.go`, `chatinfo_actions.go`, `chatinfo_dialog.go`, `chatinfo_banner.go`, `chatinfo_icons.go`, `chatinfo_model.go`, `members.go`, `members_page.go`, `css/info.css`; `view/members.go` | — |
| U2 | `ui/gtk/gallery.go`, `gallery_page.go`, `gallery_tiles.go`, `gallery_model.go`, `css/info-gallery.css` | — |
| U3 | `ui/gtk/communities.go`, `communities_home.go`, `communities_welcome.go`, `communities_avatar.go`, `communities_model.go`, `channels.go`, `channels_model.go`, `css/info-communities.css` | — |
| U4 | `ui/gtk/status.go`, `status_viewer.go`, `status_progress.go`, `status_model.go`, `css/info-status.css`; `view/status.go` | — |
| I | `docs/verification/m5-checklist.md` | `README.md` (fake scenario list, M5 section); fixes in M5 files only |

---

## Waves

| Wave | Tasks (parallel within a wave; one worktree each; disjoint files) |
|---|---|
| A0 | Task B0 — only if Decision 1 lands in M5 instead of C |
| A | Task B1 (groups, contacts, admin cache, admin revoke) ‖ Task B2 (block, report) ‖ Task B3 (gallery store/backend, communities, status backend) ‖ Task U1 (chat info panel, members, banner) ‖ Task U3 (communities + channels tabs) ‖ Task U4 (status tab + story viewer) |
| B | Task U2 (gallery section and pages — registers into U1's `registerInfoSection`) |
| C | Task I (integration, screenshots, checklist) |

UI tasks run against the C2 fakes (`--fake m5`, fixture IDs `M5GroupID`, `M5ContactID`, `M5BlockedID`, `M5CommunityID`, `M5ChannelIDs`, `M5StatusIDs`), so they do not wait for B1–B3. Screenshots: `./whats4linux --fake m5 --theme {light,dark} --size 1280x800 --screenshot "$SHOTS/<name>-<theme>.png" [--select <jid>] --show <name>` (`--show` = C3 screenshot action; `$SHOTS` is a scratch dir, PNGs are not committed).

---

### Task B0 (fallback only): backend event hooks

**Files:** create `internal/backend/group_hooks.go`, `group_hooks_test.go`; modify `internal/backend/handler.go` (exactly the two call sites of Decision 1).

- [ ] **Step 1: Failing tests:** `TestRegisterEventHookPanics` (dup, empty, nil), `TestEventHooksOrderAndPanic` (name order, a panicking hook is logged and the next still runs, runs for an event the switch ignores), `TestRevokeAuthorizerConsulted` (non-author revoke rejected with no authorizer, applied when one returns true, authorizers never asked for edits or own revokes), `TestHooksSkipEndedSession` (no hook runs for a closed/replaced session). Test helper `withEventHook(t, name, f)` / `withRevokeAuthorizer(t, name, f)` (remove in `t.Cleanup`).
- [ ] **Step 2:** Implement exactly the Decision 1 API; `go test -race ./internal/backend/` green, coverage ≥ 95 %.
- [ ] **Step 3:** Report. Controller commits `feat(backend): event and revoke hooks for group features`.

---

### Task B1: Groups, contact info, admin cache, admin revoke (backend)

**Depends on:** C1 (+ Decision 1 hooks; until they exist write the hook registrations and test them through `withEventHook`/`withRevokeAuthorizer`).

**Files:** create `internal/backend/group_waclient.go`, `group_service.go`, `group_contact.go`, `group_admins.go`, `group_events.go` and `group_service_test.go`, `group_contact_test.go`, `group_admins_test.go`, `group_events_test.go`, `group_fakeclient_test.go`; modify `internal/backend/groups.go` (`syncGroups`: one `b.admins().setFromInfo(...)` call per joined group).

**Interfaces:**
```go
// group_waclient.go
type waGroupClient interface { // asserted on waClient; waAdapter satisfies it via *whatsmeow.Client
	LeaveGroup(ctx context.Context, jid types.JID) error
	GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
}
func groupClient(c waClient) (waGroupClient, error) // model.ErrUnsupported when c lacks it

// group_service.go
var _ model.GroupService = (*Backend)(nil)
const groupDetailsTTL = 60 * time.Second
func (b *Backend) GroupDetails(ctx context.Context, chatID string) (model.GroupInfo, error)
func (b *Backend) LeaveGroup(ctx context.Context, chatID string) error
func toGroupInfo(gi *types.GroupInfo, self selfIDs, canon func(types.JID) types.JID, name func(types.JID) model.Member) model.GroupInfo // pure
func sortGroupMembers(ms []model.Member) []model.Member // copy: super admins, admins, then folded name (unnamed last, by phone, then JID)
type selfIDs struct{ PN, LID types.JID }

// group_contact.go
var _ model.ContactInfoService = (*Backend)(nil)
const aboutTTL = 10 * time.Minute
func (b *Backend) ContactDetails(ctx context.Context, jid string) (model.ContactInfo, error)

// group_admins.go — per session (keyed by *session in a package sync.Map; entries of closed sessions purged on access)
type adminCache struct{ /* mu; groups map[chatID]adminEntry{admins map[jid]bool; selfMember bool; at time.Time}; details map[chatID]cachedDetails */ }
func (b *Backend) admins() *adminCache
func (c *adminCache) setFromInfo(chatID string, info model.GroupInfo, at time.Time)
func (c *adminCache) isAdmin(chatID, jid string) (admin, known bool)
func (c *adminCache) applyChange(chatID string, promote, demote, join, leave []string, self string)
func (c *adminCache) details(chatID string, now time.Time) (model.GroupInfo, bool) // fresh within TTL
func (c *adminCache) invalidate(chatID string)

// group_events.go
func init() { registerEventHook("group", groupEventHook); registerRevokeAuthorizer("group-admin", adminMayRevoke) }
func groupEventHook(b *Backend, evt any)                         // *events.GroupInfo, *events.JoinedGroup
func adminMayRevoke(b *Backend, chatID, targetID, senderID string) bool
```

Behaviour:
- `GroupDetails`: `b.op`; `ErrInvalid` (wrapped with detail) unless `chatID` parses as a `@g.us` JID; fresh cache → return it (no network); else `GetGroupInfo` → `toGroupInfo` (participant JID: `PhoneNumber` when the JID is a LID and PN is known, else `b.canon`; `Name` from `contactFor(...).DisplayName()` with phone/JID-only names → `""` as in `modelMembers`; `IsSuperAdmin`; `OwnerJID` = `OwnerPN` when set; `ParticipantCount` falls back to `len(Members)`; `SelfIsAdmin`/`SelfIsMember` by PN or LID; `ParentJID`/`IsParent`/`IsDefaultSub`; names/topic through `validUTF8`); `whatsmeow.ErrNotInGroup` → `GroupInfo{JID, Name: stored name, SelfIsMember: false}` + nil error; `ErrGroupNotFound` → `model.ErrNotFound`; offline (`b.offline(err)`) → stale cached value if any (nil error) else the error. Stores the name via `storeGroup` when it changed and caches the result.
- `LeaveGroup`: validate; `groupClient(...).LeaveGroup`; on success mark `SelfIsMember=false, SelfIsAdmin=false` in the cache, publish `EventGroupUpdate{ChatID, Group: &info}` then `b.publishChatUpdate(chatID)`; on error no events, error returned as is.
- `ContactDetails`: `ErrInvalid` for non-user JIDs (groups, newsletters, broadcast, empty, garbage, > 1 KB); `Name` = full/first name, `PushName`, `Phone` (`formatPhone`), `IsBusiness` (store, OR `VerifiedName != nil` from `GetUserInfo`), `About` = `UserInfo.Status` cached per JID for `aboutTTL` (fetch failure or offline → `About ""`, no error); `Blocked` via `any(b).(model.Blocker)` → `IsBlocked` (absent or error → false). `AboutAt` stays zero (whatsmeow exposes no time).
- Admin cache is filled by `syncGroups` (participants of `GetJoinedGroups`), `GroupDetails`, and `groupEventHook` (`Promote`/`Demote`/`Join`/`Leave`, canonicalised; self in `Leave` → not a member). `groupEventHook` also: name change → `storeGroup` + `publishChatUpdate`; any change → `invalidate` details + publish `EventGroupUpdate{ChatID, Group: nil}`; `JoinedGroup` → `storeGroup`, `setFromInfo`, `EventGroupUpdate` + `EventChatListRefresh`.
- `adminMayRevoke`: false for non-group chats; cached admin (or super admin) → true; known non-admin → false; unknown → false and, once per (chat, target), `b.startBackground` fetches `GroupDetails`; if the sender is an admin and the target is stored and not yet deleted, `st().MarkDeleted` + publish `EventMessageDeleted{ChatID, MessageIDs: [target]}`.

- [ ] **Step 1: Failing tests** (fake `waClient` = `*fakeWA` wrapped by `groupFakeWA` in `group_fakeclient_test.go` adding `LeaveGroup`/`GetUserInfo` recorders; installed with `setClient`): `TestToGroupInfo` (LID with/without PN, owner PN, self PN vs LID, super admin, count fallback, invalid UTF-8, 1024 members), `TestSortGroupMembers` (emoji/Devanagari/Turkish names, unnamed, stable), `TestGroupDetailsCached` (no network within TTL, refetch after, invalidated by hook), `TestGroupDetailsNotInGroup`, `TestGroupDetailsNotFound`, `TestGroupDetailsInvalidJID` (table incl. 10 KB), `TestGroupDetailsOffline` (stale cache vs none), `TestGroupDetailsCtxAndClosed`, `TestGroupDetailsStoresRename`, `TestLeaveGroup` (events in order with payload), `TestLeaveGroupErrors` (offline, non-group, network error, client without `waGroupClient` → `ErrUnsupported`), `TestContactDetails` (names, phone, about, business both sources, blocked with/without `Blocker`, unmapped LID), `TestContactDetailsAboutCache` (one fetch per TTL; failure → "" no error), `TestContactDetailsInvalid`, `TestGroupEventHookMetadata`, `TestGroupEventHookParticipants`, `TestGroupEventSelfRemoved`, `TestJoinedGroupHook`, `TestAdminCachePerSession` (logout → new session → empty cache; closed sessions purged), `TestSyncGroupsFillsAdmins`, `TestRevokeAuthorizer` (admin, super admin, non-admin, direct chat, unknown), `TestRevokeDeferredApplyOnce` (cold cache → background check → exactly one `MarkDeleted` + one event; non-admin → nothing; target already deleted/missing → nothing), `TestGroupConcurrent` (-race: details/leave/hook in parallel).
- [ ] **Step 2:** Implement; godoc on every exported method (threading, events that follow, error meanings).
- [ ] **Step 3:** `go vet ./... && go test -race -cover ./internal/backend/` → ≥ 95 % (list the new files' coverage).
- [ ] **Step 4:** Report. Controller commits `feat(backend): group details, contact info and admin revoke`.

---

### Task B2: Block, unblock and report (backend)

**Depends on:** C1 (+ Decision 1 hooks, Decision 3 ruling).

**Files:** create `internal/backend/block_service.go`, `block_report.go`, `block_events.go`, tests `block_service_test.go`, `block_report_test.go`, `block_events_test.go`, `block_fakeclient_test.go`.

**Interfaces:**
```go
// block_service.go
var _ model.Blocker = (*Backend)(nil)
type waBlockClient interface {
	GetBlocklist(ctx context.Context, dhash string) (*types.Blocklist, error)
	UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error)
}
func (b *Backend) SetBlocked(ctx context.Context, jid string, blocked bool) error
func (b *Backend) IsBlocked(ctx context.Context, jid string) (bool, error)
func blockSet(bl *types.Blocklist, canon func(types.JID) types.JID) (set map[string]bool, dhash string) // pure; PN and LID of an item both map to the canonical JID
type blockCache struct{ /* per session like adminCache: mu, loaded, dhash, set */ }
func (b *Backend) blocks() *blockCache

// block_report.go
func (b *Backend) ReportChat(ctx context.Context, chatID string) error
func reportNode(chat types.JID, flow string, msgs []model.Message) waBinary.Node // pure (Decision 3a only)
var sendReportIQ = func(c waClient, ctx context.Context, node waBinary.Node) error // seam; production asserts waAdapter → DangerousInternals().SendIQ

// block_events.go
func init() { registerEventHook("blocklist", blocklistHook) } // *events.Blocklist
```

Behaviour: `IsBlocked` loads the list once per session (`GetBlocklist(ctx, "")`), afterwards answers from the cache (no network); offline before the first load → error. `SetBlocked` validates (user JIDs only; own JID → `ErrInvalid`), no-op success when already in that state (no network, no event), else `UpdateBlocklist` with the cached dhash; the returned list replaces the cache; publishes `EventBlockChanged{JID: canonical, Enabled: blocked}`. `blocklistHook`: explicit `Changes` → update cache + one event per actual change; `Action == modify` or a dhash mismatch → `startBackground` refetch, diff, events for changed JIDs only. `ReportChat` per Decision 3: (a) last ≤ 5 incoming stored messages of the chat → `reportNode` (direct → account report flow, group → group report flow) → `sendReportIQ`; any IQ error is wrapped and returned; (b) `model.ErrUnsupported`. Validation: `ErrInvalid` for newsletters/broadcast/garbage; `ErrNotFound` for unknown chats.

- [ ] **Step 1: Failing tests:** `TestBlockSet` (PN+LID item, inactive item, unmapped LID, nil list), `TestIsBlockedLoadsOnce` (-race, concurrent first calls → one fetch), `TestIsBlockedOffline`, `TestSetBlocked` (block, unblock, already-blocked no-op without network or event, event payload), `TestSetBlockedInvalid` (group, newsletter, own JID, "", 10 KB), `TestSetBlockedErrorKeepsCache`, `TestBlocklistHookChanges`, `TestBlocklistHookModifyDiff`, `TestBlockCachePerSession`, `TestReportChat` (3a: golden node for direct and group, ≤ 5 incoming messages only, IQ error surfaces; 3b: `ErrUnsupported`), `TestReportChatInvalid`, ctx-cancel and closed-backend cases for every method.
- [ ] **Step 2:** Implement.
- [ ] **Step 3:** `go test -race -cover ./internal/backend/` ≥ 95 %.
- [ ] **Step 4:** Report. Controller commits `feat(backend): block, unblock and report`.

---

### Task B3: Gallery query, communities and status (backend + store)

**Depends on:** C1 (+ Decision 1 hook for the status event).

**Files:** create `internal/store/gallery.go`, `gallery_test.go`; `internal/backend/group_gallery.go`, `community_service.go`, `status_service.go` and `group_gallery_test.go`, `community_service_test.go`, `status_service_test.go`.

**Interfaces:**
```go
// store/gallery.go
// GalleryMessages pages a chat's non-deleted messages whose kind is in kinds,
// or (links) that carry a URL entity, strictly before `before` (nil = newest),
// ordered newest→oldest, with entities. limit clamped to 1..200 like Messages.
func (s *Store) GalleryMessages(chatJID string, kinds []model.MessageKind, links bool, limit int, before *model.Cursor) ([]model.Message, error)

// backend/group_gallery.go
var _ model.MediaGallery = (*Backend)(nil)
func galleryKinds(k model.GalleryKind) (kinds []model.MessageKind, links bool, err error) // Media → Image+Video; Docs → Document; Links → links; else ErrInvalid
func (b *Backend) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error)

// backend/community_service.go
var _ model.CommunityService = (*Backend)(nil)
func (b *Backend) ListCommunities(ctx context.Context) ([]model.Community, error)           // Communities() mapped
func (b *Backend) CommunityInfo(ctx context.Context, communityJID string) (model.CommunityDetails, error) // CommunityDetails() mapped; bad JID → ErrInvalid

// backend/status_service.go
var _ model.StatusService = (*Backend)(nil)
const statusWindow = 24 * time.Hour
func (b *Backend) StatusUpdates(ctx context.Context) ([]model.StatusGroup, error)
func groupStatuses(msgs []model.Message, now time.Time, name func(jid string) string) []model.StatusGroup // pure
func init() { registerEventHook("status", statusHook) } // incoming *events.Message in status@broadcast
```

Behaviour: `ChatGallery` → store query, sender names filled like `FetchMessages`, then `b.enrich(chatID, msgs)` (M4's media enricher attaches `Media` when merged; absent → nil, the UI copes). `StatusUpdates` pages `st().Messages(model.StatusBroadcastJID, 200, cursor)` until a page reaches past `now − statusWindow` (≤ 10 pages), enriches, then `groupStatuses`: excludes own, deleted, `KindUnsupported`, older than the window (`At` exactly 24 h old is excluded); groups by `SenderID`; updates oldest→newest; groups newest `LastAt` first; `Name` = display name or `+digits`. `statusHook`: for a stored, not-own message in `status@broadcast` publishes `EventStatusUpdate{ChatID: StatusBroadcastJID, Message: &enriched}` (nothing for own, revokes, or messages the built-in handler did not store).

- [ ] **Step 1: Failing tests:** store `TestGalleryMessagesKinds`, `TestGalleryMessagesLinks` (URL entity yes, mention/bold no, deleted no), `TestGalleryMessagesCursor` (same-second IDs, exact boundary), `TestGalleryMessagesLimitClamp` (0, −1, 10 000), `TestGalleryMessagesIsolation` (other chats, unknown chat → empty), `TestGalleryMessagesLarge` (10 000 rows: page walk returns each exactly once); backend `TestChatGallery` (enrich called — test enricher via `withEnricher`, invalid kind, ctx, closed), `TestListCommunities`, `TestCommunityInfo` (mapping incl. announcement pointer independence, invalid JID, offline fallback), `TestGroupStatuses` (table: window boundary, own/deleted/unsupported excluded, ordering, names, empty), `TestStatusUpdatesPaging` (stops past window, page cap), `TestStatusHook` (incoming → one event; own/revoke/unstored/non-status → none).
- [ ] **Step 2:** Implement (query uses `messages_cursor`; the links filter is an `EXISTS` on `message_entities` with `type = URL`; no DDL).
- [ ] **Step 3:** `go test -race -cover ./internal/store/ ./internal/backend/` ≥ 95 % each; `EXPLAIN QUERY PLAN` of the media query uses `messages_cursor` (paste in report).
- [ ] **Step 4:** Report. Controller commits `feat(backend): chat gallery, communities and status updates`.

---

### Task U1: Chat info panel, members, block/exit/report, notice banner

**Depends on:** C1–C3 (fakes + registries). **Runs in parallel with:** B1–B3, U3, U4.

**Files:** create `internal/view/members.go`, `members_test.go`; `internal/ui/gtk/chatinfo.go`, `chatinfo_nav.go`, `chatinfo_contact.go`, `chatinfo_group.go`, `chatinfo_actions.go`, `chatinfo_dialog.go`, `chatinfo_banner.go`, `chatinfo_icons.go`, `chatinfo_model.go`, `members.go`, `members_page.go`, `css/info.css`; tests `chatinfo_model_test.go`, `chatinfo_nav_test.go`, `chatinfo_gtk_test.go`, `members_gtk_test.go`, `chatinfo_banner_gtk_test.go`, `chatinfo_shots_gtk_test.go`.

**Interfaces:**
```go
// internal/view/members.go
const MembersPreview = 10 // React MAX_VISIBLE
func SortMembers(ms []model.Member, selfJID string) []model.Member   // copy: self, super admins, admins, then folded name; unnamed by phone, then JID
func FilterMembers(ms []model.Member, query string) []model.Member   // fold(): word prefix, then substring; digits match phone/JID user ("+90 555" ~ "90555"); "" → all
func MemberTitle(m model.Member, selfJID string) string              // "You" | Name | Phone | "+"+JIDUser
func MemberSubtitle(m model.Member, selfJID string) string           // Phone when the title is a name; else ""
func MemberBadge(m model.Member) string                              // "Group admin" for IsAdmin || IsSuperAdmin
func PreviewMembers(ms []model.Member, showAll bool) (shown []model.Member, more int)
func ParticipantsLabel(n int) string                                 // "Group · 14 participants" (i18n.N)
func MembersCountLabel(n int) string                                 // "14 members"
func GroupCreatedLabel(owner string, at time.Time) string            // "Group created by Alice, on 2 January 2026 at 10:04"; owner "" → "Group created on …"; zero at → ""

// internal/ui/gtk/chatinfo_nav.go — M5-internal registry for panel sections (U2 registers the gallery)
type infoNav interface {
	Push(title string, body gtk.Widgetter, onPop func()) // sub-page with an in-body back row
	Pop()
}
type infoSection interface {
	Root() gtk.Widgetter
	Refresh()  // group/contact info reloaded
	Close()    // panel closed: cancel work, drop references
}
type infoSectionSpec struct {
	ID    string
	Order int // built-ins: profile 0, about/description 10, media slot 20, mute 30, members 40, actions 50
	New   func(h *Host, chat model.Chat, nav infoNav) infoSection
}
func registerInfoSection(s infoSectionSpec) // init only; panics on dup/empty/nil; frozen with the C3 registry (use its freeze hook)

// internal/ui/gtk/chatinfo.go
const chatInfoPanelID = "chatinfo"
func init() // registerHeaderAction(HeaderAction{ID: "info", Order: 20, Icon: iconChatInfo, Tooltip: i18n.T("Chat info"), Visible: hasChatInfo, Activate: toggleChatInfo});
            // registerHeaderTitleActivate(toggleChatInfo); registerChatBanner({ID: "chatinfo-notice", Order: 50, New: newInfoBanner});
            // registerEventHandler for EventGroupUpdate, EventBlockChanged, EventChatMuted, EventChatUpdate, EventPictureUpdate; registerScreenshotAction (list below)
func hasChatInfo(chat model.Chat) bool          // ChatDirect, ChatGroup (incl. community sub-groups); not newsletter/broadcast/community parent
func toggleChatInfo(h *Host, chat model.Chat)   // open, or close when chatinfo is already open for this chat (React toggle)
type chatInfoPanel struct{ /* host, chat, ctx/cancel, gen, stack (infoNav), sections, mute switch, … */ }
func openChatInfo(h *Host, chat model.Chat) *chatInfoPanel // Host.OpenSidePanel(SidePanel{ID: chatInfoPanelID, Title: "Contact info"|"Group info", Body, OnClose})

// chatinfo_model.go (pure)
type infoKind int // infoContact, infoGroup
func infoKindOf(chat model.Chat) (infoKind, bool)
func infoTitle(k infoKind) string                                    // "Contact info" | "Group info"
func contactDisplayName(ci model.ContactInfo, fallback string) string // Name, "~ "+PushName, fallback, Phone
func aboutText(ci model.ContactInfo) string                          // About or "No about info" (React)
func blockLabel(name string, blocked bool) string                    // "Block Alice" | "Unblock Alice"
func reportLabel(k infoKind) string                                  // "Report contact" | "Report group"
type infoState struct{ blocked, left map[string]bool }               // main-thread cache shared by panel and banner
func (s *infoState) apply(ev model.Event) (chatID string, changed bool) // EventBlockChanged / EventGroupUpdate(Group.SelfIsMember)

// chatinfo_dialog.go
type confirmSpec struct{ Title, Body, Confirm, Check string; Danger bool } // Check "" = no checkbox
func showConfirm(h *Host, s confirmSpec, done func(ok, checked bool)) // modal, transient for Host.Window(); Escape = cancel; Enter = confirm

// members.go / members_page.go
type membersSection struct{ /* preview list (≤ MembersPreview rows), header "N members" + search button, "View all (N more)" */ }
func newMembersPage(h *Host, ms []model.Member, selfJID string, focusSearch bool) gtk.Widgetter // GtkSearchEntry + GtkListView (virtualised, 1024 members)
```

Layout and behaviour (React `ChatInfo.tsx`; side panel width 400): loading spinner until the first result; profile block (128 px `NewAvatar`, name, phone for contacts / `ParticipantsLabel` for groups); group description + `GroupCreatedLabel` (owner name via `Host.Name`); contact About (`aboutText`), Phone, "Business account" line when `IsBusiness`; media section slot (filled by U2's registered section, absent → React's "Media, links and docs / No media available" block); "Mute notifications" row with a switch (on = mute forever via the `chatActions` assertion `ToggleChatMute`, optimistic, rollback + toast on error, synced from `EventChatMuted`/`EventChatUpdate`); members section (groups: count header, preview rows with avatar 40 px, title/subtitle, "Group admin" pill; "View all (N more)" and the search button push `newMembersPage`; activating a member other than self → `Host.SelectChat(member.JID)` — Decision 7); red action rows: contacts "Block X"/"Unblock X" + "Report contact"; groups "Exit group" (only while `SelfIsMember`) + "Report group". Dialog texts: block "Block {name}?" / "Blocked contacts will no longer be able to call you or send you messages."; unblock "Unblock {name}?"; exit "Exit "{name}"?" / "Only group admins will be notified that you left the group."; report "Report {name}?" / "The last 5 messages will be sent to WhatsApp." with checkbox "Also block contact" / "Also exit group". All calls off-thread; success/failure toasts; `ErrUnsupported` from `ReportChat` → toast "Reporting isn't available" and still performs the ticked block/exit (Decision 3). Missing capability on the backend → the dependent rows are hidden. Load errors → inline "Couldn't load info" + Retry. `EventGroupUpdate` for the open chat → reload (use `ev.Group` when set); self no longer a member → actions switch to the left state. `OnClose` cancels the panel context and closes sections. Banner (`chatinfo_banner.go`, React gap like WhatsApp Web): direct chat blocked → "You blocked this contact." + "Unblock" button; group left → "You can't send messages to this group because you're no longer a participant."; state from `IsBlocked` (off-thread on `SetChat`) and `infoState`.

Screenshot actions (`registerScreenshotAction`): `m5-info-contact` (select `M5ContactID`, open panel), `m5-info-group` (`M5GroupID`), `m5-info-members` (`M5GroupID`, members page, search "a"), `m5-info-blocked` (`M5BlockedID`: banner + panel), `m5-info-exit-dialog`, `m5-info-report-dialog`; `done` fires after the panel's first load completes.

- [ ] **Step 1: Failing pure tests:** `TestSortMembers`, `TestFilterMembers` (emoji/Devanagari/Arabic/Turkish, digits with spaces/plus, 10 KB query, empty), `TestMemberLabels`, `TestPreviewMembers` (0, 10, 11, 1024), `TestGroupLabels` (singular/plural, zero time, empty owner), `TestInfoKindOf` (every ChatKind), `TestContactDisplayName`, `TestInfoStateApply`, `TestRegisterInfoSectionPanics`, `TestInfoSectionOrder`.
- [ ] **Step 2: Failing display tests** (C2 fake `m5`): `TestChatInfoContact` (all rows present, About text, business line, Escape closes), `TestChatInfoGroup` (14 members: preview 10 + "View all (4 more)", admins first, self "You"), `TestChatInfoToggle` (header icon and title toggle; switching chats closes it), `TestMembersPageSearch`, `TestChatInfoMuteRollback` (recorder backend fails → switch reverts, toast), `TestChatInfoBlockFlow`, `TestChatInfoLeaveFlow` (confirm → `LeaveGroup` → left state + banner), `TestChatInfoReportUnsupported`, `TestBlockedBannerFollowsEvents`, `TestChatInfoMissingCapabilities` (backend without `GroupService`/`Blocker`: no crash, rows hidden), `TestChatInfoLateResultIgnored` (close + reopen other chat before load returns), `TestChatInfoShots` (writes `$W4L_SHOTS_DIR`).
- [ ] **Step 3:** Implement; CSS in `info.css` (`.side-panel` body sections, red action rows, admin pill: React colours `bg-green-100 text-green-800` / dark `#C8ECC5` on `green-900/30`), light + dark.
- [ ] **Step 4:** `go test -race -cover ./internal/view/` (≥ 95 %), `go test ./internal/ui/gtk/` (non-race, display), pure helpers ≥ 95 % (list); screenshots `m5-info-contact`, `m5-info-group`, `m5-info-members`, `m5-info-blocked`, `m5-info-exit-dialog`, `m5-info-report-dialog` (light + dark).
- [ ] **Step 5:** Report. Controller commits `feat(ui): chat info panel with members, block, report and exit`.

---

### Task U2: Media, links and docs gallery

**Depends on:** U1 (`registerInfoSection`, `infoNav`), C1–C3. **Wave B.**

**Files:** create `internal/ui/gtk/gallery.go`, `gallery_page.go`, `gallery_tiles.go`, `gallery_model.go`, `css/info-gallery.css`; tests `gallery_model_test.go`, `gallery_gtk_test.go`, `gallery_shots_gtk_test.go`.

**Interfaces:**
```go
// gallery_model.go (pure)
const galleryPageSize = 60
type gallerySection struct{ Label string; Items []model.Message }
func galleryMonthLabel(t, now time.Time) string                      // "This month" | "January" | "January 2025"
func groupGalleryByMonth(msgs []model.Message, now time.Time) []gallerySection // input newest→oldest
func galleryLink(m model.Message) (url, host string, ok bool)        // first URL entity (Data, else text slice) via view.OpenableLink
func galleryDocSubtitle(m model.Message) string                      // "PDF · 1.2 MB · 2 Jan 2026"; unknown size/ext omitted
type galleryPager struct{ /* items, ids set, done, loading, gen */ }
func (p *galleryPager) next() (before *model.Cursor, gen int, ok bool) // ok=false while loading or done
func (p *galleryPager) loaded(gen int, page []model.Message, limit int) []model.Message // stale gen ignored; dedupe; done when short page
func (p *galleryPager) failed(gen int)
func (p *galleryPager) remove(ids []string) bool                     // EventMessageDeleted/Removed
func (p *galleryPager) reset()

// gallery.go
func init() // registerInfoSection(infoSectionSpec{ID: "gallery", Order: 20, New: newGallerySection}); registerEventHandler(EventMessageDeleted/EventMessageRemoved/EventNewMessage, "gallery", …); screenshot actions
func newGallerySection(h *Host, chat model.Chat, nav infoNav) infoSection // header row "Media, links and docs" + strip of the 3 newest media thumbnails (WhatsApp) or "No media available"
// gallery_page.go
func newGalleryPage(h *Host, chat model.Chat, start model.GalleryKind) *galleryPage // tabs Media | Links | Docs (pill toggles), one pager + list per tab, loads on first show, infinite scroll at 80 %
```

Behaviour: backend without `model.MediaGallery` → section not shown. Media tab: 3-column square grid per month section; thumbnail = `Msg.Media.ThumbPath`, else `MediaService.MediaThumbnail` (≤ 4 workers, cancelled on close), else kind icon; video tiles show a play glyph + duration when known. Activating a media tile → `Host.JumpToMessage(chatID, id)` (the M4 bubble opens the lightbox); links → `gtk.UriLauncher` after `view.OpenableLink`; docs → `MediaService.FetchMedia` then `gtk.FileLauncher` (no `MediaService` → toast "Download not available"). Empty tab texts: "No media", "No links", "No documents". Errors → inline Retry.

Screenshot actions: `m5-gallery-preview` (group info with the strip), `m5-gallery-media`, `m5-gallery-links`, `m5-gallery-docs` (all on `M5GroupID`: 12 media, 5 links, 4 docs).

- [ ] **Step 1: Failing pure tests:** `TestGalleryMonthLabel` (month/year boundaries, future timestamp, local zone), `TestGroupGalleryByMonth`, `TestGalleryLink` (Data vs text, javascript:/file: rejected, IDN host, no URL), `TestGalleryDocSubtitle`, `TestGalleryPager` (paging to done, dedupe, `TestGalleryPagerStaleGen`, failure then retry, remove, reset).
- [ ] **Step 2: Failing display tests:** `TestGallerySectionPreview` (3 thumbs; none → "No media available"; no capability → absent), `TestGalleryTabsLoad` (each tab pages to the fixture counts), `TestGalleryCloseCancels` (close during load: no rows added after, workers ≤ 4), `TestGalleryDeleteRemovesTile`, `TestGalleryBackRow` (back returns to the info page), `TestGalleryShots`.
- [ ] **Step 3:** Implement + `info-gallery.css` (light/dark).
- [ ] **Step 4:** tests as above; pure helpers ≥ 95 %; screenshots `m5-gallery-preview`, `m5-gallery-media`, `m5-gallery-links`, `m5-gallery-docs` (light + dark).
- [ ] **Step 5:** Report. Controller commits `feat(ui): media, links and docs gallery`.

---

### Task U3: Communities and Channels tabs

**Depends on:** C1–C3 (+ Decision 7 for opening unlisted chats). **Runs in parallel with:** Wave A.

**Files:** create `internal/ui/gtk/communities.go`, `communities_home.go`, `communities_welcome.go`, `communities_avatar.go`, `communities_model.go`, `channels.go`, `channels_model.go`, `css/info-communities.css`; tests `communities_model_test.go`, `channels_model_test.go`, `communities_gtk_test.go`, `channels_gtk_test.go`, `communities_shots_gtk_test.go`.

**Interfaces:**
```go
// communities_model.go (pure)
func filterCommunities(cs []model.Community, q string) []model.Community // case-insensitive substring (React), folded
func communitySubtitle(c model.Community) string                         // "3 groups" | "1 group" | "Community"
func communityMembersLabel(n int) string                                 // "1,234 members" | "1 member" | "" (0)
func communityHeroSubtitle(d model.CommunityDetails) string              // Topic | "Community · N members" | "Community · Groups"
func communityGroupsHeader(n int) string                                 // "Groups" | "Groups · 3"
func communityEmptyText(d model.CommunityDetails) string                 // "No groups in this community yet." | "No other groups linked." | ""

// channels_model.go (pure)
func channelRows(chats []model.Chat, q string) []model.Chat              // view.FilterChats, then LastAt desc, name, ID

// communities.go
func init() // registerSidebarTab(SidebarTabSpec{ID: "communities", Label: "Communities", Order: 10, SearchPlaceholder: "Search communities", New: newCommunitiesTab});
            // registerEventHandler(EventChatListRefresh / EventGroupUpdate / EventPictureUpdate, "communities", …); screenshot actions
type communitiesTab struct{ /* list, states loading|error+Retry|empty+Refresh, selected JID, gen */ } // implements SidebarTab
// communities_home.go
func showCommunityHome(h *Host, c model.Community)  // Host.ShowContent(ContentPage{ID: "community-home", …}): top bar (back, 40 px square avatar, name, members), hero (80 px avatar, name, subtitle), "ANNOUNCEMENTS" row ("Only admins can send messages"), "GROUPS · N" rows; row → Host.SelectChat(jid)
// communities_welcome.go
func showCommunitiesWelcome(h *Host)                // ContentPage{ID: "communities-welcome"} while the tab is shown and nothing is selected
// communities_avatar.go
type squareAvatar struct{ /* DrawingArea, rounded square (radius 22/12/10 for 80/48/40 px), texture from AvatarPath or people glyph on view.AvatarColor */ }
func newSquareAvatar(h *Host, jid, name string, size int) *squareAvatar
// channels.go
func init() // registerSidebarTab({ID: "channels", Label: "Channels", Order: 20, SearchPlaceholder: "Search channels", New: newChannelsTab}); handlers EventChatUpdate/EventNewMessage/EventChatListRefresh for newsletter chats
type channelsTab struct{ /* ListBox of newChatRow rows; empty "No channels yet." */ } // row → Host.SelectChat(id)
```

Behaviour (React `Communities.tsx`, `ChatScreen.tsx`): tab `Shown()` loads (off-thread) and shows the welcome content page; selecting a community shows the home (Escape or back → welcome, React); `Hidden()` closes this tab's content pages and cancels loads; `Filter(term)` filters live. Backend without `CommunityService`/`ChannelLister` → the tab shows "Not available" (still registered, so the strip matches React). Avatars hydrate with ≤ 4 workers. Live: `EventGroupUpdate` for a shown community/sub-group → reload home; `EventChatListRefresh` → reload list (coalesced 500 ms).

Screenshot actions: `m5-communities` (tab + welcome), `m5-community-home` (`M5CommunityID`), `m5-channels`.

- [ ] **Step 1: Failing pure tests:** `TestFilterCommunities`, `TestCommunityLabels` (0/1/many, thousands separator, empty topic), `TestCommunityEmptyText`, `TestChannelRows`.
- [ ] **Step 2: Failing display tests:** `TestSidebarTabsM5` (strip shows Chats/Communities/Channels/Status in React order once U3+U4 tabs are registered — with only U3's in this worktree: Chats/Communities/Channels), `TestCommunitiesTabStates` (loading, error → Retry, empty → Refresh, list), `TestCommunityHome` (announcement + 3 groups, open group calls `SelectChat`), `TestCommunitiesSearch`, `TestChannelsTab` (3 channels, search, open), `TestCommunitiesHiddenCancels`, `TestCommunitiesShots`.
- [ ] **Step 3:** Implement + `info-communities.css` (pill/hero/section header colours from React: `#008069` / dark `#21c063`).
- [ ] **Step 4:** tests; pure helpers ≥ 95 %; screenshots `m5-communities`, `m5-community-home`, `m5-channels` (light + dark).
- [ ] **Step 5:** Report. Controller commits `feat(ui): communities and channels tabs`.

---

### Task U4: Status tab and story viewer

**Depends on:** C1–C3. **Runs in parallel with:** Wave A.

**Files:** create `internal/view/status.go`, `status_test.go`; `internal/ui/gtk/status.go`, `status_viewer.go`, `status_progress.go`, `status_model.go`, `css/info-status.css`; tests `status_model_test.go`, `status_gtk_test.go`, `status_viewer_gtk_test.go`, `status_shots_gtk_test.go`.

**Interfaces:**
```go
// internal/view/status.go
const StoryDuration = 5 * time.Second // React STORY_MS
type StoryKind int // StoryText, StoryImage, StoryVideo, StoryUnsupported
func StoryKindOf(m model.Message) StoryKind
type StoryPlayer struct{ /* n, idx, elapsed, paused, loading, video, videoFrac, done */ }
func NewStoryPlayer(n int) *StoryPlayer        // n ≤ 0 → Done immediately
func (p *StoryPlayer) Index() int
func (p *StoryPlayer) Done() bool
func (p *StoryPlayer) Tick(dt time.Duration) bool // advances unless paused/loading/video; at StoryDuration → next; past last → Done; reports change
func (p *StoryPlayer) Next()                       // last → Done
func (p *StoryPlayer) Prev()                       // first → restart current
func (p *StoryPlayer) SetPaused(on bool)
func (p *StoryPlayer) SetLoading(on bool)
func (p *StoryPlayer) SetVideo(on bool)            // current item is a video: progress from SetVideoProgress, advance on Next (ended)
func (p *StoryPlayer) SetVideoProgress(f float64)  // clamped 0..1
func (p *StoryPlayer) Fraction(i int) float64      // 1 before idx, 0 after, current fraction
func StatusCountLabel(n int) string                // "1 update" | "3 updates" (React)
func PruneStatuses(gs []model.StatusGroup, now time.Time) []model.StatusGroup // drop updates ≥ 24 h old and empty groups

// internal/ui/gtk/status_model.go (pure)
func mergeStatusEvent(gs []model.StatusGroup, m model.Message, name string) []model.StatusGroup // new update appended to its group (created if new), group moves first; duplicate ID ignored
func storyCaption(m model.Message) (text string, spans []view.AttrSpan) // view.CaptionRichWithNames

// status.go
func init() // registerSidebarTab(SidebarTabSpec{ID: "status", Label: "Status", Order: 30, SearchPlaceholder: "", New: newStatusTab});
            // registerEventHandler(EventStatusUpdate, …) and EventNewMessage with ChatID == model.StatusBroadcastJID (robust to either source); screenshot actions
type statusTab struct{ /* list rows: 48 px avatar with green ring, name, StatusCountLabel; "Loading status…", "No recent status updates" */ }
// status_viewer.go
func openStoryViewer(h *Host, g model.StatusGroup) // Host.ShowPage(FullPage{ID: "status-viewer", …}); black page; progress bars; name + close (×); prev/next click zones (left/right third); keys Esc, ←, →, Space (pause)
// status_progress.go
type storyBars struct{ /* one DrawingArea painting n segments from StoryPlayer.Fraction */ }
```

Behaviour (React `Status.tsx`): text → centred rich caption (24 px, white on black); image → `Media.LocalPath` when ready, else `MediaService.FetchMedia` (spinner; `SetLoading(true)` until shown; failure → "Couldn't load this update" and the timer runs); video → `gtk.NewMediaFileForFilename` in a `gtk.Video` (autoplay, no controls), progress from the stream timestamp, `ended` → `Next()`; caption overlaid at the bottom for media. Tick: `glib.TimeoutAdd(50 ms)` only while the page is visible and the player is not done/paused; removed on close. `Done()` → `ClosePage`. Backend without `StatusService` → tab shows "Not available". Live: new updates merged into the list (`mergeStatusEvent`), list pruned every minute only while the tab is shown. No read receipts for statuses (React sends none; privacy settings are M6).

Screenshot actions: `m5-status-list`, `m5-status-text` (first sender of `M5StatusIDs`, paused at 40 %), `m5-status-image` (paused at 40 %, media loaded).

- [ ] **Step 1: Failing pure tests:** `TestStoryKindOf`, `TestStoryPlayerAdvance` (ticks across items, done after last), `TestStoryPlayerPauseLoadingVideo`, `TestStoryPlayerPrevNext` (bounds), `TestStoryPlayerFraction`, `TestStoryPlayerEmpty` (n = 0, 1), `TestStatusCountLabel`, `TestPruneStatuses` (boundary, empty), `TestMergeStatusEvent` (new sender, existing sender moves first, duplicate ignored).
- [ ] **Step 2: Failing display tests:** `TestStatusTab` (3 senders, counts, empty and loading states, live event adds), `TestStatusViewerKeys` (Esc closes, →/← move, Space pauses), `TestStatusViewerAutoAdvance` (fake clock-driven ticks: two-item group closes after both), `TestStatusViewerTimersStop` (after close no timeout source remains), `TestStatusViewerMediaFailure`, `TestStatusShots`.
- [ ] **Step 3:** Implement + `info-status.css`.
- [ ] **Step 4:** `go test -race -cover ./internal/view/` ≥ 95 %; display tests; pure helpers ≥ 95 %; idle CPU with the viewer closed unchanged; screenshots `m5-status-list`, `m5-status-text`, `m5-status-image` (light + dark).
- [ ] **Step 5:** Report. Controller commits `feat(ui): status tab and story viewer`.

---

### Task I: Integration, checkpoint and user verification guide

**Depends on:** all M5 tasks merged (and M3's admin-revoke path, Decision 2, when M3 has landed).

**Files:** fixes in M5-owned files only; `README.md` (add `m5` to fake scenarios, M5 features), create `docs/verification/m5-checklist.md`.

- [ ] **Step 1:** `go vet ./... && go test -race ./...` + non-race `go test ./internal/ui/gtk/ ./cmd/`; coverage: `internal/backend`, `internal/store`, `internal/view` ≥ 95 %; list M5 pure UI helpers with coverage; idle CPU (chat page with the info panel open and closed, status tab shown) < 0.3 s / 5 s; `--fake default` screenshots unchanged from M2 except the tab strip (React parity, expected).
- [ ] **Step 2:** Cross-check against React: every `ChatInfo.tsx`/`Communities.tsx`/`Status.tsx`/`ChatScreen.tsx` element is present or listed under Decisions 4/5 with the ruling.
- [ ] **Step 3:** Screenshot gallery (light + dark) for the checkpoint: all actions from U1–U4 plus `--fake m5` main window with the four-tab strip.
- [ ] **Step 4:** Write `docs/verification/m5-checklist.md` — steps the user performs with a real account and expected results: contact info (About matches the phone, business badge), group info (description, created line, admins first, search a member, "View all"), mute from the panel reflected in the chat list and on the phone, gallery tabs match the phone's "Media, links and docs", block/unblock round trip (phone shows blocked; banner), blocking from the phone updates the desktop, report (per Decision 3), exit a test group (phone shows "You left"), being removed by an admin, admin deleting another member's message for everyone (both directions, with a second account), communities list + home + opening an announcement group, channels list and opening a channel, status list + viewer (text, image, video, keyboard).
- [ ] **Step 5: Commit** `docs: milestone 5 verification checklist`.

---

## Appendix A — capability → task → React source

| Capability / surface | Task | React (`git show 6709253:frontend/src/...`) |
|---|---|---|
| `GroupService`, `ContactInfoService`, admin cache, admin revoke | B1 | `components/chat/ChatInfo.tsx` (`GetGroupInfo`, `GetProfile`) |
| `Blocker` (block, unblock, report) | B2 | `ChatInfo.tsx` (Block / Report buttons, stubs) |
| `MediaGallery`, `CommunityService`, `StatusService` | B3 | `ChatInfo.tsx` (media stub), `Communities.tsx`, `Status.tsx` |
| Chat info panel, members, dialogs, banner | U1 | `ChatInfo.tsx`, `ChatHeader.tsx`, `screens/ChatDetail.tsx`, `assets/svgs/chat_info_icons.tsx` |
| Gallery section and pages | U2 | `ChatInfo.tsx` ("Media, links and docs") |
| Communities and Channels tabs | U3 | `Communities.tsx`, `screens/ChatScreen.tsx` (tabs, `GetChannelList`, community home) |
| Status tab and viewer | U4 | `Status.tsx`, `screens/ChatScreen.tsx` (`StoryViewer` mount) |

## Appendix B — events consumed

| Event | Producer | Consumers |
|---|---|---|
| `EventGroupUpdate` | B1 hook, `LeaveGroup`, `JoinedGroup` | C3 built-in (sidebar row), U1 panel + banner, U3 home/list |
| `EventBlockChanged` | B2 `SetBlocked`, blocklist hook | U1 panel + banner |
| `EventStatusUpdate` | B3 status hook | U4 tab (also `EventNewMessage` in `status@broadcast`) |
| `EventMessageDeleted` | built-in + B1 deferred admin revoke | timeline (built-in), U2 gallery |
| `EventChatMuted` / `EventChatUpdate` | existing | U1 mute switch, U3 channels |
