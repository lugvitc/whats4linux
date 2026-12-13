# Wave 3: Edit, Forward, Star (QA finding #6)

Goal: the message menu gains Edit (own recent messages), Forward and
Star/Unstar, end to end (model, backend, store, fake, GTK), behaving like
WhatsApp. Commits: edit; schema v6 (store + convert: stars table,
view-once flag, forwarding score); forward; star.

## Shared

- `model.ServerClock` (optional): `ServerNow() time.Time`, the backend's
  server-time estimate (`serverNow`, local work only). The UI's edit window
  uses it, falling back to the UI clock.
- `model.Message` gains `ForwardingScore int` (0 = unknown) and `Starred bool`
  (and `ViewOnce bool`, see Forward). `timelineMsgEqual` compares them.

## 1. Edit

- `view.EditWindow = 15 * time.Minute`; `view.CanEdit(m, chat, now)`: own,
  sent (not pending/failed), not deleted, not a notice, not forwarded, chat
  direct or group, kind text (non-blank) or image/video/document with a
  caption, `now - At < EditWindow` (a future `At` from clock skew is inside
  the window).
- `model.MessageEditor.EditMessage(ctx, chatID, messageID, markup) (Message, error)`.
  Backend: validates (`ErrInvalid` blank / too long, `ErrNotAllowed` per
  CanEdit rules, `ErrExpired` after whatsmeow's 20 min server limit by
  `serverNow`, so an edit started inside the UI's 15 min can still be
  saved), stores the new text optimistically (`store.EditMessage`),
  publishes `EventMessageUpdate`, sends `EditedMessage{ProtocolMessage
  MESSAGE_EDIT}` whose content is a Conversation/ExtendedText (mentions) or
  the stored media message with the new caption; on failure restores the
  previous text/entities/edited flag (`store.RestoreText`), publishes again
  and returns the error.
- Fake: same rules, `EventMessageUpdate`, `FailEdits` switch for tests.
- GTK: "Edit" action (order 15, pencil icon); composer accessory "edit"
  (banner above the input with "Edit message" + original snippet + close),
  prefilled with `textfmt.Format(text, entities)`. A send interceptor (prio
  before attachments) saves the edit off the main thread; success clears
  the composer and the banner, failure keeps both and toasts. Escape and
  the close button cancel (restoring the composer text that was there
  before the edit started). Starting an edit drops an active reply; a chat
  switch, or the message being deleted, ends the edit.

## 2. Forward

- `model.MaxForwardChats = 5`, `model.ForwardedManyScore = 5`;
  `view.CanForward(m)`: not deleted/notice/unsent/view-once; kinds text,
  image, video, audio, document, sticker (polls, contacts, locations and
  unsupported are not forwardable here).
- `model.MessageForwarder.ForwardMessage(ctx, chatID, messageID, toChatIDs)
  ([]Message, error)`: 1..5 unique chats (`ErrInvalid`); a message already
  "forwarded many times" goes to one chat at a time (WhatsApp's rule).
  Backend rebuilds the content from the store: text as markup, media with
  its stored media key / direct path / hashes / thumbnail (no re-upload).
  ContextInfo.IsForwarded + ForwardingScore = old score + 1, except for our
  own never-forwarded messages (WhatsApp does not label those). Each target
  goes through the normal send path (pending echo, status). Partial failure
  returns the sent ones and a joined error.
- Store: `messages.forwarded` keeps the forwarding score (0 = not
  forwarded, 1 = forwarded with unknown/first score); no schema change.
- Bubble label "Forwarded" / "Forwarded many times" (score >= 5), for
  received forwards too.
- GTK: "Forward" action (order 25); dialog with search over chats
  (backend ListChats), check rows, max 5 (further rows disabled, a hint),
  selected-name summary, Send button; sends off the main thread, toast on
  error.

## 3. Star

- Schema v6 (forward-only): `starred_messages(chat_jid, message_id,
  starred_at)` keyed by message with no foreign key (an app-state star may
  arrive before history sync stores its message), index on starred_at;
  `messages.view_once INTEGER DEFAULT 0`. Message reads LEFT JOIN the star
  table; delete-for-me / chat merges carry or drop the rows.
- `model.MessageStarrer`: `StarMessage(ctx, chatID, messageID, star)`,
  `StarredMessages(ctx, chatID /* "" = all */)`. Backend: local first,
  `EventMessageUpdate` with the stored message, then the `star` app-state
  mutation (index `star, chat, id, fromMe, participant|"0"`, version 2)
  through the existing queued app-state flow. Incoming `events.Star`
  (live and full sync) applies to the store; unknown messages are recorded
  and show once the message is stored.
- GTK: "Star"/"Unstar" action (order 35); star icon in the bubble footer;
  "Starred messages" row in chat info (per chat) and a sidebar menu item
  (all chats) opening a list page; clicking an entry jumps to the message
  (`jumpToMediaMessage`).

## Tests

TDD per layer: view rules (window boundary at exactly 15 min, skew,
kinds), backend with the fake client (edit success/failure/revert,
expired, forward 0/1/5/6 chats, media vs text, score, star twice, incoming
star unknown message, full sync), store (v5 -> v6 migration keeps data,
idempotent reopen, star round trip, delete/merge), fake, GTK (menu
visibility, edit banner flow, forward dialog limits, starred page).

## Review fixes (REQUEST CHANGES on 995ecad..23ca5e9)

- Edit outcome: the old text is restored only when the send provably never
  left (`sendNeverLeft`: not ErrMessageTimedOut, a context error or a
  DisconnectedError, which whatsmeow returns after the stanza was
  written). Unknown outcomes keep the new text and return
  `model.ErrUnconfirmed` (UI: edit ends, toast "Your edit may not have
  reached everyone"). `store.RestoreText` reverts only while the text still
  is the optimistic one, so a phone edit that arrived meanwhile wins. The
  UI edit save has no own deadline (whatsmeow's send timeout, like normal
  sends); `ErrExpired` cancels edit mode with its toast.
- Forward media: schema v6 also adds `message_media.media_key_timestamp`
  (v6 had not shipped). Media whose key (else message) is >= 14 days old
  is re-uploaded before forwarding (local cache when the hash matches,
  else whatsmeow Download), once for all targets; a CDN 403/404/410 is
  `model.ErrExpired` ("Media expired"). Dialog send deadline 5 minutes.
- Forwarded mentions use the JID the text's digits name (LID digits from
  LID-addressed groups are sent as `<digits>@lid`).
- ForwardMessage returns every stored copy (failed ones as StatusFailed);
  the dialog closes once any copy was stored (no per-message retry exists
  yet: failed copies show "Not sent").
- Revoking a message deletes its star row locally (no mutation), and a
  replayed star does not star a revoked message. Known limit noted at
  `onStar`: a full app-state sync cannot clear stars removed elsewhere.

## Review fixes, round 2 (REQUEST CHANGES on 3dbf680..387f159)

- Forward re-upload: media declared larger than `maxUploadBytes` (100 MB,
  the send limit) is refused up front with `model.ErrTooLarge` (toast
  "File too large to forward"). The plaintext is no longer held in memory:
  a cached file is used only when it matches the row's 32-byte plaintext
  hash (streamed hash; rows without one are always downloaded), else the
  shared media download (`joinDownload`/`fetchToCache`: deduped with the
  bubble and other forwards, temp file, size limit) fills the cache, so a
  later forward or view is a cache hit. The file is streamed to
  `UploadReader` (optional `readerUploader`, like attachments) with an
  encryption temp file in `<cache>/media` removed afterwards; uploaded
  bytes must hash to the row's hash. A row with a URL but no direct path,
  `ErrNoURLPresent` and media found expired this session are
  `model.ErrExpired`.
- Edit save: the UI deadline is back (`editSaveTimeout`, 3 min); a save
  cut short is an unknown outcome (new text kept, "may not have reached
  everyone").
- Edit outcome table (comment at `sendNeverLeft`): `ErrNotConnected`
  (first write and the post-reconnect re-send cannot be told apart),
  `socket.ErrSocketClosed` and net/io/syscall write errors are unknown,
  not "never left". An unknown outcome is re-sent once (idempotent):
  at once when connected, else on the next connection; only while the
  stored text is still ours, the message is not deleted and the edit
  window is open. A new edit, a revoke, delete-for-me or Logout cancels
  it (queued or in flight). Logs carry IDs only.
- Forwarded LID mentions: the text's digits are sent as `<digits>@lid`
  only when the LID store maps that LID to the entity's phone number;
  otherwise the entity's JID is kept.
