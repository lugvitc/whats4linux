# Port: business chats and community announcements (master #133)

Source: `origin/master` 3bee2d1 (squash of 5 commits; d69f18d is prettier
only). Target: native GTK app, branch `experimental-native` at f992125
(gotk4 v0.4.1, GTK 4.22, store schema v6). Plan only; nothing implemented.
"V" = verified by reading the file at that line; "I" = inferred.

## 1. Behaviour spec of #133 (what users see)

### 1.1 Chat-message previews and grouping
- Chat-list subtitle is plain, single-line text: markup and links are
  flattened (`ChatListPreview` strips tags, joins whitespace).
- Media previews get a label, with the caption after it:
  `📷 Photo: cap`, `🎥 Video: cap`, `🎞 GIF` (gif_playback video),
  `🎥 Video note` (PTV), `🎵 Audio`, `📄 <file name> · cap` (else
  `📄 Document`), `Sticker` (with a sticker glyph), `📊 <question>`.
- A business card previews as `title body footer` flattened; a business
  *response* (button/list/template/native-flow reply) previews as the
  selected text.
- Timeline grouping: a day separator always starts a new run (even same
  sender across midnight); the first bubble of a run has the tail corner,
  the *last* bubble of a run gets a small bottom corner (`rounded-b?-sm`).
- Link preview moved *above* the text, keyboard-activatable (Enter/Space),
  opens only `http(s)` URLs with a host, has an aria label.

### 1.2 Business message cards and interactive replies
- Buttons, list, template (hydrated or four-row; template wrapping an
  interactive message), and interactive/native-flow messages render as a
  card: optional header media (image/video/document), bold title, body
  (WhatsApp markup, links), muted footer, then one button per action.
  List rows are grouped under their section titles with a description.
- Action kinds: `reply` (quick reply, list row, single_select row),
  `url` (cta_url / template URL button), `call` (cta_call / call button),
  `copy` (cta_copy code), `unsupported` (anything else, disabled, "Use
  WhatsApp on your phone"). A template with no hydrated body shows "Open
  this business message on your phone." An interactive message without a
  native flow gets one unsupported action.
- Clicking a reply button sends the matching response message
  (ButtonsResponse / TemplateButtonReply / ListResponse SINGLE_SELECT /
  InteractiveResponse NativeFlow `quick_reply` or `single_select`, params
  JSON `{id, display_text}` or `{id, title, description}`, version 3), quoting
  the card. Status line "Working…", "Sent: <label>", or an error (alert).
  URL opens in the browser; call opens `tel:`; copy puts the code on the
  clipboard ("Copied").
- Header document is downloadable ("Download <name>").

### 1.3 Community announcements and group navigation
- Community details are shown cached-first (`GetCachedCommunityDetails`,
  store only), then replaced by the network answer; 5 s timeout -> error.
- Linked groups split into "Groups you're in · N" and "Groups you can join ·
  N"; unjoined rows are disabled ("Not joined") and cannot be opened.
- A Community info page (avatar, name, "Community · N groups", tabs
  Community / Announcements). Community tab: description, created date,
  groups list. Announcements tab: up to 4 recent cached images, a mute
  toggle for the announcement group, "Only community admins can send
  announcements. Members can react to posts."
- From a sub-group's info: a "Community · View groups" row opens it; for a
  community parent or the announcement group, info opens it directly
  (announcement -> Announcements tab).
- Announcement timeline: bubbles centred, each received bubble has an
  avatar + sender name header; no side click zones; no Reply; reactions
  allowed. Header subtitle "Announcements"; composer replaced by "Only
  community admins can send messages" unless we are an admin.
- Group description is rendered with markup and links (`group_topic_html`).

### 1.4 Security fixes ("secure business replies and community chats")
Attacks/abuse prevented:
1. **Spoofed reply action**: the UI sends only `(quotedMessageId, index,
   actionID)`; the backend re-decodes the *stored* card and requires
   `kind == reply`, `ID == actionID`, non-empty label, index in range. A
   compromised/buggy UI cannot make us send arbitrary IDs/labels.
2. **Cross-chat replies**: the card is looked up by `(chat, id)`; a card id
   from another chat is rejected (test "accepted wrong chat").
3. **Replying to our own card** -> error; **revoked card** -> card row
   deleted on revoke, reply refused, card hidden.
4. **Edit hijack**: an edit (`UpdateMessageContent`) must match original
   chat *and* sender; an edit never attaches actions to a plain message and
   an edit to plain text drops obsolete actions.
5. **Unsafe actions**: URL buttons need `http/https` + host (no
   `javascript:`), call needs `^\+?[\d ()-]+$`, reply without ID ->
   unsupported; body/title/footer HTML-escaped (XSS).
6. **Quote sanitizing**: the quoted copy of the card drops
   `MessageContextInfo` and every inner `ContextInfo` (no leaking the card's
   own quote chain, message secret, mentions, forwarding info).
7. **Sending into chats we may not send to**: every send/reaction/pin/poll
   vote passes `SendRequestExtra{CheckPermissions: true}` (whatsmeow refuses
   non-reaction/poll/comment sends to read-only groups unless admin,
   client.go:232-243 of whatsmeow V); unjoined community groups cannot be
   opened; reactions are only stored locally after the send succeeds.
8. `LEFT JOIN message_media ... AND m.has_media`: a stale media row no
   longer resurfaces on a revoked message.

### 1.5 Preserve LID names, sanitize business quotes
- Name fallback: push name, else **business name** (`contactPushName`) in
  contacts, profile, mentions, chat list.
- Group participants: look up by phone number when known; if no name, the
  contact stored under the **LID**, then the participant's `DisplayName`;
  a participant/owner lookup failure no longer fails the whole group info.
- Self detection in groups considers PN and LID forms.
- Quote sanitizing: see 1.4 (6).

### 1.6 Old tests' edge cases (to port)
- `TestBusinessPersistenceReplyAndRevoke`: list card stored; survives
  paging; reply carries row ID and StanzaID; wrong chat rejected; action
  index 7 rejected; revoke hides card and refuses reply.
- `TestBusinessTemplateActions`: `javascript:` URL -> unsupported; quick
  reply keeps ID and `Index=2`; `<script>` escaped; ViewOnce-wrapped card
  still decoded.
- `TestBusinessMediaAndNativeReply`: interactive image header becomes the
  message's image (640 px); single_select reply name + params `"id":"annual"`;
  quote has no MessageContextInfo / inner ContextInfo; edit to plain text
  drops the card.
- `TestBusinessEditRequiresOriginalChatAndSender`: edit from another chat or
  sender rejected; a valid edit carrying a card does not add actions.
- `TestBusinessMessageFormatting`: bold, link with `&` escaped, script
  escaped, for buttons/list/template.
- `TestUnwrapCommunityAnnouncementMessage`: GroupMentionedMessage wrapper.

## 2. Gap table

| Behaviour | Native | Evidence |
|---|---|---|
| Plain single-line chat preview | Done | V view/richtext.go:292-310 `singleLine`, `textStyleOnly` |
| Media label + caption in preview | Partial: no file name, no GIF, no video note | V richtext.go:297 `Placeholder(c.LastKind, "")`; store/chats.go:225-231 selects no media columns; view/text.go:8-37 |
| Business card / response preview text | Done (text rows) | V convert_extra.go:126-150 `moreMarkup`; tests convert_extra_test.go:204-245 |
| Day separator breaks runs | Done | V view/rows.go:27-29, :51-52 |
| Last-in-group corner | Missing (computed, not styled) | V bubble.go:266-269 sets only `first`; rows.go:52 computes LastInGroup |
| Link preview safety/a11y | Done (button, OpenableLink); position below text (kept) | V linkpreview_part.go:76, :335; richtext.go:371-383; view/link.go:14-27 |
| Card body/title/footer text | Partial: buttons drop header+footer when ContentText set; four-row template via `Format` oneof and `InteractiveMessageTemplate` -> Unsupported | V convert.go:415-425 `specialMarkup`; convert_extra.go:126-150 |
| Card header media | Missing | V convert.go:330-334 (`imageOf(msg)` top level only); default branch :365-372 |
| Card action buttons | Missing (no model/store/UI) | V grep "Business" in model/store/view/ui: only IsBusiness flags |
| Sending interactive replies | Missing | V no response builders in backend |
| Displaying incoming responses + quote | Done | V convert_extra.go:135-143; convert_extra_test.go:318-345 |
| Wrapper unwrap (GroupMentioned, AssociatedChild) | Done | V convert.go:81-99 (line 88-89) |
| Edit only by original sender, same chat | Done | V backend/handler.go:101-108 `sameAuthor`; store keyed `(chat_jid,id)` schema.go:20-28 |
| Edit drops card / revoke drops card | N/A yet (needed with cards) | V store/messages.go:218-242, :248-268 |
| Quote sanitizing for normal replies | Done by construction (minimal rebuild) | V backend/messages.go:476-491, :492+ `quotedMessage` |
| CheckPermissions on sends | Missing | V every `SendRequestExtra{}` (messages.go:270, :551, poll.go:134, actions_messages.go:185,:242, actions_pins.go:75, actions_edit.go:107); sendMutated messages.go:215-222 |
| Composer lock for announcement groups | Done (generic "Only admins can send messages.") | V composer_lock.go:49-57, :60-70 |
| Reply hidden when chat is locked | Missing | V view/msgactions.go:45-54 ignores lock; quote_actions.go:170-174 |
| Reactions allowed in locked announcement | Done today, but would break if CanReply gains the lock | V msgactions.go:57-59 `CanReact` calls `CanReply` |
| Announcement centred layout | Missing | V bubble.go:263-300 (no IsDefaultSub branch) |
| Community home: announcement + groups | Done | V communities_home.go:255-283 |
| Joined / can-join split, unjoined disabled | Missing | V model/capabilities_community.go:15-18 (no IsJoined); backend/community.go:117-163; communities_home.go:347, :355-363 opens any row |
| Cached-first community load | Partial: store only when offline or GetSubGroups fails | V backend/community.go:131-162 |
| Community info page with tabs | Partial: home page = Community tab; Announcements tab covered by the announcement group's own info (mute, media) | V communities_home.go:16-19; gallery.go:30; chatinfo.go (mute) |
| "Community · View groups" in sub-group info | Missing | V chatinfo_model.go:26-42; no section with ParentJID |
| Info for parent / announcement opens community | Missing (parents have no info) | V chatinfo_model.go:37-39 |
| Group description with markup/links | Missing (plain SetText) | V chatinfo_group.go:43-46 |
| Business-name fallback in contacts/members | Partial: chat names yes, Contact/members/ContactName no | V chats.go:17-28 has BusinessName; contacts.go:24-33, :49-59 and contactname.go:15-31 don't |
| LID contact + DisplayName fallback for members | Missing | V group_service.go:78-83, :213-221 (canonical PN only) |
| Self as PN or LID in groups | Done | V group_service.go:29-35, :139-142 |
| Group owner/participant lookup failure non-fatal | Done (I) | I toGroupInfo is pure, no lookup errors (group_service.go:112-165) |

## 3. Design (native style)

### 3.1 Model (internal/model/business.go, new)
```go
type CardFormat int  // CardButtons, CardTemplate, CardList, CardInteractive
type CardActionKind int // ActionUnsupported, ActionReply, ActionURL, ActionCall, ActionCopy
type CardAction struct {
    Kind  CardActionKind
    Label, ID, Value, Description, Section string // Value: URL / phone / code
    Index uint32 // template button index
    Flow  string // native flow name: "", "quick_reply", "single_select"
}
type BusinessCard struct { Format CardFormat; Footer string; Actions []CardAction }
const MaxCardActions = 32; MaxCardField = 1024 // bytes, enforced at convert
type BusinessReplier interface { // optional capability
    SendBusinessReply(ctx context.Context, chatID, messageID string, action int, actionID string) (Message, error)
}
```
`Message.Card *BusinessCard` (aux, immutable pointer; `timelineMsgEqual`
compares it). Title is not a card field: convert puts it into `Text` as a
bold first line (entity), so search, copy, preview and quotes see it.
`CommunityGroup.IsJoined bool`; optional `CommunityCache.CachedCommunityInfo(ctx, jid)`.

### 3.2 Backend
- `convert_business.go`: `businessCard(msg) (text, ents, footer, *store.BusinessCard, header mediaSource)`
  - unwraps template -> `InteractiveMessageTemplate`, `HydratedTemplate`
    else `GetHydratedFourRowTemplate()`; buttons header text + ContentText +
    footer; list sections/rows; native flow JSON (`json.Unmarshal` into a
    bounded struct; invalid JSON -> unsupported action, never an error).
  - sanitization at decode: URL via `view.OpenableLink` semantics (move the
    check to a shared helper or duplicate with a test pinning parity),
    phone `^\+?[0-9 ()-]{3,32}$`, reply without ID/label -> unsupported,
    every string `validUTF8` and capped, at most `MaxCardActions`.
  - header media fills `c.media` + Kind image/video/document so the media
    pipeline (download, gallery, lightbox) works unchanged.
- `converted.card`; saved next to polls (handler.go:211-213).
- `enrich_business.go` (pattern of enrich_poll.go): one `BusinessCardsFor`
  per batch; skips deleted messages.
- `actions_business.go` `SendBusinessReply`: validate IDs (`maxJIDLen`,
  `actionID` <= 256 B) -> `ErrInvalid`; load message by `(chat, id)` ->
  `ErrNotFound` (wrong chat); `FromMe` or `Deleted` -> `ErrNotAllowed`; card
  missing, index out of range, kind != reply, ID mismatch, empty label ->
  `ErrInvalid`. Build the response for the card's format; ContextInfo =
  `StanzaID`, `Participant = targetParticipant(...)` (LID-aware, as
  quotedContext messages.go:476-491), `QuotedMessage` = a card of the same
  format **rebuilt from the stored fields** (no ContextInfo,
  no MessageContextInfo: sanitized by construction). Send through
  `sendAndStore` (pending echo, status, retime) as KindText with the label
  and ReplyToID. In-flight guard keyed `(chat,id)` rejects a second
  concurrent reply (`ErrNotAllowed`), a cheap rate limit against double
  clicks / AT repeats.
- `sendMutated` sets `extra.CheckPermissions = true` for every send;
  `whatsmeow.ErrNoPermissionInGroup` -> `model.ErrNotAllowed` (wrapped).
- Names: `contactFor` sets `PushName = BusinessName` when empty;
  `ContactName` inherits it. `toGroupInfo` name callback gains the
  participant: name(PN) -> contact under `p.LID` -> `p.DisplayName`.
- Communities: `CommunityGroup.IsJoined` = group JID in the joined set
  (kept in memory from `syncGroups`' `GetJoinedGroups`, updated by join /
  leave group events; fallback: stored chat row with ParentJID and no
  "left" flag). `CachedCommunityInfo` = the store branch of
  `CommunityDetails` (community.go:150-162) extracted, IsJoined=true.
- Privacy: logs carry chat/message IDs and error classes only; never card
  text, labels, action IDs, URLs, phone numbers or codes.

### 3.3 Store (schema v7)
Migration 7 (append to `migrations`, schema.go:119+):
```sql
CREATE TABLE business_cards (
  chat_jid TEXT NOT NULL, message_id TEXT NOT NULL,
  format INTEGER NOT NULL, footer TEXT NOT NULL DEFAULT '',
  actions_json TEXT NOT NULL,
  PRIMARY KEY (chat_jid, message_id),
  FOREIGN KEY (chat_jid, message_id) REFERENCES messages(chat_jid, id)
    ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;
```
`schemaVersion = 7`. API: `SaveBusinessCard(chat, id, BusinessCard)`
(`ErrMessageNotFound` if no message), `BusinessCard(chat, id)`,
`BusinessCardsFor(chat, ids)`. `MarkDeleted` and `EditMessage` delete the
card row in the same transaction. LID->PN merge relies on the cascade (test
it, merge.go:87-95 handles only entities/stars by hand). JSON is
structured data (no raw protobuf: no media keys or context chains stored
twice). Chat-list preview: `scanChats` LEFT JOINs `message_media` for
`file_name`, `gif_playback` (no schema change); `model.Chat` gains
`LastFileName`, `LastGIF`.

### 3.4 GTK
- `business_card.go`: bubble part `SlotBelowText`, Order 5 (before link
  preview 10), all kinds, binds only when `m.Card != nil` and not deleted
  (bubbleparts.go:71-77). Contents: footer (muted label), section headers,
  one `gtk.Button` per action (label + optional description line), a status
  label. Reply buttons insensitive when `FromMe`, the chat is send-locked,
  or the backend lacks `BusinessReplier`. URL -> `openLink` (OpenableLink
  guard); copy -> `gdk.Clipboard.SetText` + toast; call -> per decision Q2;
  unsupported -> insensitive + "Use WhatsApp on your phone". Busy state per
  `(chat,id)` in Host ext (like pollState), call off the main thread with a
  timeout; result announced (`Announce`, like settings_customcss_editor.go:465-469).
- All labels use `SetText` (no Pango markup from remote text).
- A11y: card box label "Business message actions"; each button
  `AccessiblePropertyLabel` = "Reply: <label>" / "Open link: <host>" /
  "Copy code" / "Call <number>"; `AccessiblePropertyDescription` = row
  description + section; insensitive ones describe "Use WhatsApp on your
  phone". Keyboard: buttons are in the focus chain of the bubble.
- Announcement layout: `bubble.go` when `chat.IsDefaultSub`: centre the
  bubble, show avatar+name header in every received bubble, hide the
  avatar column; `.bubble.last` class from `LastInGroup` for everyone.
  Composer lock text "Only community admins can send messages." when the
  chat `IsDefaultSub`.
- `view.CanReply(m, chat, locked bool)`; `CanReact` no longer calls
  CanReply (reactions stay allowed in a locked announcement group);
  `replyVisible` reads `sendLockOf(h)`.
- Community home: two sections with counts, unjoined rows insensitive with
  subtitle "Not joined" and description for AT; cached-then-live load
  (live result wins; a late cached result after live is dropped by gen).
- Info section `community` (Order 15, `registerInfoSection`) for chats with
  `ParentJID`: community avatar, name, "Community · View groups" button ->
  `returnToCommunity`. For an announcement group the profile section adds
  "Only community admins can send announcements. Members can react to posts."
- Group description: `view.RichText` of `textfmt.Parse(topic)` with link
  entities, rendered like bubble text (clickable via openLink).

## 4. Tasks (TDD; each: failing test -> code -> `go test ./...` on touched pkgs + callers)

Legend: [P] can run in its own worktree in parallel; [S] overlaps the
parallel in-chat search port (see docs/plans/2026-12-13-port-message-search.md:
it edits chatctl.go, chatview.go, headerslots, new store files; no schema bump).

**A. Previews and grouping**
1. [P] Preview labels. Files: model/model.go, store/chats.go, view/richtext.go,
   view/chats.go. Tests: `TestScanChatsLastMediaFields`,
   `TestPreviewDocumentFileName`, `TestPreviewGIF`,
   `TestApplyNewMessageKeepsFileName`, `TestPreviewCaptionSeparators`.
2. [P][S] Last-in-group class. Files: ui/gtk/bubble.go, css/chat.css.
   Tests: `TestBubbleLastInGroupClass` (gtk), `TestBreakSystemGroupsLast`.

**B. Business cards (display)**
3. [P] Model types + validation. Files: model/business.go(+_test),
   ui/gtk timelineMsgEqual. Tests: `TestCardActionKinds`, `TestCardEqual`.
4. Convert (after 3). Files: backend/convert_business.go(+_test), convert.go.
   Tests: `TestConvertButtonsCard` (header+body+footer, title bold entity),
   `TestConvertTemplateFourRowAndInteractiveTemplate`,
   `TestConvertListSections`, `TestConvertNativeFlowButtons`
   (quick_reply, single_select rows, cta_url/call/copy, unknown, bad JSON,
   empty label), `TestConvertCardUnsafeURL` (javascript:, no host, file:),
   `TestConvertCardHeaderMedia` (image 640x480, video, document),
   `TestConvertCardWrapped` (ViewOnce, GroupMentioned), `TestConvertCardCaps`
   (>32 actions, oversized fields, invalid UTF-8), `TestConvertTemplateNoBody`.
5. [P] Store v7 (after 3). Files: store/schema.go, store/business.go(+_test),
   store/messages.go, store/migrate_test.go, testdata. Tests:
   `TestMigrateV6ToV7`, `TestMigrateV7StrayTableFails`,
   `TestSaveBusinessCardRoundTrip`, `TestBusinessCardsForBatchWrongChat`,
   `TestMarkDeletedDropsCard`, `TestEditDropsCard`, `TestMergeChatMovesCard`,
   `TestDeleteMessagesCascadesCard`.
6. Save + enrich + fake (after 4,5). Files: backend/handler.go,
   backend/enrich_business.go(+_test), fake/business.go, fake/fixtures_*.go.
   Tests: `TestSaveNewStoresCard`, `TestEnrichCardsOneQuery`,
   `TestEnrichSkipsDeleted`, `TestHistoryCardStored`, `TestFakeCardFixtures`.
7. GTK card part (after 6). Files: ui/gtk/business_card.go(+_gtk_test,
   _test), css/business.css. Tests: `TestCardPartBindsOnlyWithCard`,
   `TestCardSectionsAndDescriptions`, `TestCardUnsupportedInsensitive`,
   `TestCardURLUsesOpenGuard`, `TestCardCopyCode`, `TestCardA11yNames`
   (AT-SPI probe), `TestCardRebindRecycledRow`, `TestCardNoMarkupInjection`.

**C. Interactive replies (needs decision Q1)**
8. Backend reply (after 5,6). Files: backend/actions_business.go(+_test).
   Tests: `TestBusinessReplyButtons|Template|List|NativeQuick|NativeSelect`,
   `TestBusinessReplyWrongChat`, `TestBusinessReplyIndexOutOfRange`,
   `TestBusinessReplyIDMismatch`, `TestBusinessReplyOwnCard`,
   `TestBusinessReplyRevoked`, `TestBusinessReplyEditedToPlain`,
   `TestBusinessReplyQuoteSanitized`, `TestBusinessReplyLIDParticipant`,
   `TestBusinessReplyConcurrentRejected`, `TestBusinessReplyOversizedID`,
   `TestBusinessReplyNoContentInLogs`.
9. [P after 3] Fake replier. Files: fake/business.go. Tests: parity table
   shared with task 8 (`TestFakeBusinessReplyParity`).
10. GTK wiring (after 7,8 or 9). Files: ui/gtk/business_card.go. Tests:
   `TestCardReplySendsOnce`, `TestCardReplyErrorAnnounced`,
   `TestCardReplyDisabledWhenLocked`, `TestCardReplyDisabledFromMe`.

**D. Communities**
11. [P] IsJoined. Files: model/capabilities_community.go,
    backend/community*.go, backend/groups.go, fake/communities.go,
    fake fixtures. Tests: `TestCommunityDetailsJoinedFlags`,
    `TestJoinedSetFollowsLeave`, `TestFakeCommunityUnjoined`.
12. Home sections (after 11). Files: ui/gtk/communities_home.go,
    communities_model.go. Tests: `TestCommunityHomeJoinedSections`,
    `TestUnjoinedRowNotOpenable`, `TestCommunityRowA11yDescription`.
13. [P] Cached-first load. Files: backend/community.go(+_test),
    model/capabilities_community.go, ui/gtk/communities_home.go.
    Tests: `TestCachedCommunityInfoStoreOnly`, `TestHomeCachedThenLive`,
    `TestHomeLateCachedIgnored`, `TestHomeLiveFailsKeepsCached`.
14. [P] Community info section. Files: ui/gtk/chatinfo_community.go(+tests).
    Tests: `TestCommunitySectionOnlyForSubgroups`,
    `TestCommunitySectionOpensHome`, `TestAnnouncementNoteShown`.
15. [S] Announcement layout. Files: ui/gtk/bubble.go, css/chat.css,
    composer_lock.go. Tests: `TestAnnouncementBubblesCentred`,
    `TestAnnouncementSenderHeaderEveryBubble`, `TestAnnouncementLockText`.
16. [P] Group description rich text. Files: ui/gtk/chatinfo_group.go,
    view helpers. Tests: `TestTopicLinksClickable`, `TestTopicMarkupPlain`.

**E. Security**
17. [P] CheckPermissions. Files: backend/messages.go, errors mapping.
    Tests: `TestSendSetsCheckPermissions` (fake client records extra),
    `TestNoPermissionMapsToNotAllowed`, `TestReactionAndVoteStillSent`.
18. [P] Reply vs lock. Files: view/msgactions.go(+_test), ui/gtk/quote_actions.go.
    Tests: `TestCanReplyLocked`, `TestCanReactInLockedAnnouncement`,
    `TestReplyMenuHiddenAdminsOnly` (gtk).

**F. Names**
19. [P] Business-name fallback. Files: backend/contacts.go, contactname.go.
    Tests: `TestContactForBusinessOnly`, `TestContactNameBusinessOnly`,
    update group_contact_test.go:78 expectations.
20. [P] LID/DisplayName member names. Files: backend/group_service.go(+_test).
    Tests: `TestMemberNameFromLIDContact`, `TestMemberNameDisplayNameFallback`,
    `TestMemberNamePrefersPNContact`.

Parallel waves: W1 = 1, 2, 3, 11, 13, 14, 16, 17, 18, 19, 20 (all [P]);
W2 = 4, 5, 9, 12, 15; W3 = 6, 8; W4 = 7, 10. Run the full suite on the
merged tree after each cherry-pick (memory: parallel-merge-testing).
Overlap with search port: tasks 2 and 15 (bubble.go; search edits
chatctl.go/chatview.go, low textual overlap), 5 (store/messages.go
MarkDeleted/EditMessage; search adds new files only). Land 15 after the
search port's chatctl changes or rebase carefully.

## 5. Risks / open questions (user decisions)

1. **Send interactive replies at all?** (Q1) Option A: display-only cards
   (tasks 1-7, 11-20; reply buttons disabled "Use WhatsApp on your phone").
   Option B: full replies (+8-10) with the guards above. Recommend B:
   it is what master ships and the guards make it safe; risk is that bots
   treat unofficial clients' responses differently.
2. **Call buttons** (Q2): Linux desktops rarely handle `tel:`. Recommend:
   copy the number to the clipboard + toast instead of launching a URI
   (no new scheme handed to the launcher).
3. **Quote fidelity**: master quoted the stored raw protobuf (context
   stripped); this plan rebuilds the quoted card from stored fields (no raw
   blobs stored). A business may render the quote slightly differently;
   StanzaID routing is unaffected. Ask if raw payload storage is preferred.
4. **"Joined" source of truth**: stored chat rows outlive leaving a group;
   using the in-memory joined set means "Groups you're in" is accurate only
   after a group sync (first connect). Joining unjoined groups stays out
   of scope (master cannot either).
5. **Schema v7 ordering**: this port takes v7. The search plan is LIKE-only
   today, but its FTS5 follow-up would also need a bump; whichever lands
   second renumbers. Video-note preview (`🎥 Video note`) needs a stored PTV
   flag: deferred unless folded into v7 (decide now to avoid a v8).

## 6. User decisions (2026-12-13)

1. Interactive replies: **send them** (option B, tasks 8-10 in scope).
2. Call buttons: **copy the number** to the clipboard + toast; never launch `tel:`.
3. Quoted card: rebuild from stored fields (plan default; no raw protobuf storage).
4. Schema v7: **include the video-note (PTV) flag** in the same bump, and show
   `🎥 Video note` in chat-list previews. The search port takes no schema bump.
