# Milestone 3 verification checklist (real account)

Milestone 3 ("message features") adds the message menu (reply, copy, react,
pin, message info, delete), quoted replies, reactions, the emoji tray, link
previews, pinned messages, group ticks, `@` mentions of members without a
phone number and the "marked as unread" dot. The automated tests only use
the fake backend, so check these steps with a real WhatsApp account. Work
through the sections in order and tick a box when what you see matches
**Expected**.

If something does not match, write down the step number, what you saw and
the time. Then run the app again with `LOG_LEVEL=DEBUG` and keep the log.
**Privacy:** DEBUG logs contain phone numbers and chat IDs (and some
message metadata). Check the log before you share it, and remove numbers
you do not want to pass on.

## What you need

- This build: `./scripts/build.sh`, then `./build/bin/whats4linux`, already
  paired with your account (**A**). The M2 checklist covers pairing.
- Your phone with WhatsApp, logged in as A. Its own linked-devices list
  includes this app.
- A contact **B** (a second phone or a friend) who can reply, react and read
  your messages while you watch.
- A group **G** where you are an **admin**, with at least three other
  members, including B. One of them should have joined through an invite
  link and not have their phone number shared with you. That makes them a
  member "without a phone number" (a LID-only member). Most large or
  community groups have such members.
- A second group **H** where you are **not** an admin and which allows
  only admins to send (Group settings → Send messages → Only admins). It is
  optional and used in section 12.
- A link that shows a preview with an image when sent from the phone (for
  example a news article or a YouTube video).
- A message in some chat that is older than 2 days 12 hours (60 h) and was
  sent by you (section 7.4).

How to open the message menu: hover a message and click the small chevron
in its top-right corner, or right-click the bubble, or focus the message
text and press Menu / Shift+F10. Double-clicking a bubble starts a reply.

## 1. Reply and quoted messages

- [ ] **1.1 Reply.** In B's chat, double-click one of B's messages (or
  choose **Reply** in its menu). Type "reply test" and press Enter.
  **Expected:** a card shows above the input with B's name and the
  quoted text, plus a close (×) button. After sending, the card is gone,
  and your bubble shows the quote (green bar, B's name, the text) above
  "reply test". On the phone the reply shows the same quote.
- [ ] **1.2 Cancel a reply.** Start a reply, then press Escape (or click ×).
  **Expected:** the card goes away and the next message is sent without
  a quote.
- [ ] **1.3 Reply to a very old message.** Scroll far up (several pages) in
  a chat with long history, reply to a message there and send it.
  **Expected:** the reply is sent with its quote. On the phone tapping the
  quote jumps to the original.
- [ ] **1.4 Jump to the quoted message.** Click the quote of a reply whose
  original is far above (or one made in 1.3 after scrolling back down).
  **Expected:** the timeline scrolls to the original, loading older pages
  if needed, and highlights it for about 1.5 s. No spinner is left behind.
- [ ] **1.5 Quote of a message the app never stored.** Ask B to reply on
  their phone to a message older than this app's history (for example one
  from before you paired).
  **Expected:** the quote shows the original's text (or "📷 Photo" etc.)
  from the reply itself. Clicking it shows the toast "Message not
  available".
- [ ] **1.6 Reply in a group.** In G, reply to a message of a member and
  send it.
  **Expected:** on every member's phone the reply quotes the right message
  and the right sender. This also works in groups that use hidden numbers
  (LID-addressed). Tapping the quote on the phone jumps to the original.
- [ ] **1.7 Names arrive late.** Right after starting the app, open a group
  whose replies quote members you have never chatted with.
  **Expected:** a quote may briefly show "+<number>". Once the contact's
  name is known it changes to the name without scrolling. The same goes
  for "X pinned a message" rows.

## 2. Copy

- [ ] **2.1** Choose **Copy** on a message with *bold* text, a link and an
  `@` mention, then paste it into a text editor.
  **Expected:** the pasted text is the message as shown: no `*` markers,
  and the mention reads "@Name".

## 3. Reactions

- [ ] **3.1 React.** Hover one of B's messages and click the 🙂 button
  beside the bubble (or choose **React** in the menu). Pick 👍.
  **Expected:** a pill "👍" appears under the bubble at once. On the phone
  the reaction shows too.
- [ ] **3.2 Change and remove.** React with ❤️ on the same message, then
  open the picker again and click ❤️ (your current reaction is
  highlighted).
  **Expected:** 👍 becomes ❤️ (one entry for you, no flicker). Clicking ❤️
  again removes it and the pill disappears. The phone shows the same.
- [ ] **3.3 From the phone.** On the phone, react to a message that is
  loaded in the app, then change that reaction, then remove it.
  **Expected:** the app follows each change within a few seconds. You
  never appear twice in the pill.
- [ ] **3.4 Others react.** Ask B to react to one of your messages.
  **Expected:** B's reaction appears live under your bubble.
- [ ] **3.5 Reactor list.** In G, click a pill with several reactions.
  **Expected:** a list shows who reacted with what. "You" is first, with
  "Click to remove" under it. Names that were unknown resolve in place.
  Clicking your row removes your reaction.
- [ ] **3.6 Manual check: scrolling the reactor list.** Open a reactor list
  with more entries than fit (or make the window small) and scroll it with
  the mouse wheel.
  **Expected:** the list scrolls and **stays open**. Scrolling the
  timeline outside the list closes it.
- [ ] **3.7 Manual check: double-click in the reactor list.** Double-click
  a row of the reactor list.
  **Expected:** nothing is replied to (no reply card appears above the
  input).
- [ ] **3.8 Offline.** Turn off the network, wait until the app shows it
  is disconnected, then react to a message.
  **Expected:** the toast "You're offline — try again when connected"
  shows and the pill goes back to what it was. The same toast shows for
  **Pin**/**Unpin** and for **Delete for everyone** while offline (other
  failures show "Couldn't send reaction", "Couldn't pin message" or
  "Couldn't delete message"). Turn the network back on.

## 4. Emoji tray

- [ ] **4.1 Open.** Click the 🙂 icon left of the input.
  **Expected:** the emoji tray opens above the input quickly (no visible
  delay) with categories and a search field.
- [ ] **4.2 Search.** Type "heart".
  **Expected:** only heart emojis show. Clearing the search brings the
  categories back. A nonsense word shows "No emoji found".
- [ ] **4.3 Insert.** Put the cursor in the middle of some typed text and
  pick an emoji.
  **Expected:** the emoji is inserted at the cursor and the tray closes.
- [ ] **4.4 Skin tones.** Open the tone button (a coloured circle) and pick
  a darker tone.
  **Expected:** hands and people in the grid and in search results use
  that tone.
- [ ] **4.5 Recents and tone after restart.** Pick two emojis, quit the app
  (tray menu → Quit) and start it again.
  **Expected:** the two emojis are first under recents, and the tone from
  4.4 is still selected.
- [ ] **4.6 Keyboard.** With the tray open, use the arrow keys, Enter and
  Escape.
  **Expected:** arrows move the selection, Enter inserts, Escape closes
  the tray.

## 5. Pin and unpin

- [ ] **5.1 Pin.** In G, choose **Pin** on a message.
  **Expected:** a banner with a pin icon and the message text shows under
  the chat header. A centred row "You pinned a message" appears in the
  timeline. On the phone the message is pinned and the same row shows.
- [ ] **5.2 Several pins.** Pin two more messages.
  **Expected:** the banner shows the newest pin and the count "3". Each
  click on the banner jumps to the next pin (newest first) and highlights
  it.
- [ ] **5.3 Fourth pin.** Pin a fourth message.
  **Expected:** as on the phone, only three pins stay. The oldest one is
  dropped.
- [ ] **5.4 Pin from the phone.** Pin a message in G on the phone.
  **Expected:** the banner and a "You pinned a message" row appear in the
  app. When B pins one, the row reads "B pinned a message".
- [ ] **5.5 Jump from the notice.** Click a "… pinned a message" row.
  **Expected:** the timeline jumps to the pinned message.
- [ ] **5.6 Unpin.** Choose **Unpin** on a pinned message (the menu shows
  Unpin instead of Pin).
  **Expected:** it disappears from the banner. With no pins left the
  banner hides. The phone shows it unpinned.

## 6. Delete for me

- [ ] **6.1** Choose **Delete** on any message, then **Delete for me**.
  **Expected:** the message disappears from the app. On the phone (and
  any other linked device) it is gone as well.
- [ ] **6.2 Last message.** Delete-for-me the newest message of a chat.
  **Expected:** the chat list preview falls back to the previous message.
- [ ] **6.3 From the phone.** On the phone, delete a message for yourself.
  **Expected:** it disappears from the app too.

## 7. Delete for everyone

- [ ] **7.1 Own message.** Send a message to B, then **Delete** →
  **Delete for everyone**.
  **Expected:** it becomes "This message was deleted" in the app and on
  B's phone.
- [ ] **7.2 As group admin.** In G (you are admin), open the menu on a
  message of another member and choose **Delete** → **Delete for
  everyone**.
  **Expected:** the option is offered. The message is deleted for
  everyone; members' phones show that an admin deleted it.
- [ ] **7.3 Not an admin.** In H (or any group where you are not admin),
  open **Delete** on someone else's message.
  **Expected:** only **Delete for me** is offered.
- [ ] **7.4 After 60 hours.** Open **Delete** on your own message that is
  older than 2 days 12 hours.
  **Expected:** **Delete for everyone** is not offered (or is refused with
  "You can no longer delete this message for everyone"). **Delete for
  me** still works.
- [ ] **7.5 From the phone.** Delete one of your messages for everyone on
  the phone.
  **Expected:** the app shows "This message was deleted" in its place.

## 8. Message info and group ticks

- [ ] **8.1 Group.** In G, send a message, then choose **Message info**.
  **Expected:** a side panel lists members under "Read by", "Delivered
  to" and "Sent to", with avatars and times. It updates live as members
  read the message.
- [ ] **8.2 Direct chat.** Choose **Message info** on a message you sent to
  B.
  **Expected:** "Read" and "Delivered" rows with times (only "Delivered"
  until B reads it).
- [ ] **8.3 Group ticks.** Send a message in G and watch its ticks while
  members open the chat one by one.
  **Expected:** one grey tick when sent; two grey ticks only when **every**
  member has received it; blue only when **every** member has read it.
  Ticks never go back (for example from blue to grey) and the result is
  the same after restarting the app.
- [ ] **8.4 Member left.** Send a message in G, then have a member who has
  not read it leave the group.
  **Expected:** the message can still turn blue once all remaining members
  have read it.

## 9. Link previews

- [ ] **9.1 From the phone.** Send the preview link from step "What you
  need" from the phone to B.
  **Expected:** the app shows a card under the text: image area (it fills
  in shortly if the image is downloaded), title (up to 2 lines),
  description and the domain in small capitals.
- [ ] **9.2 Open.** Click the card (or focus it and press Enter).
  **Expected:** the link opens in your browser.
- [ ] **9.3 No image.** A preview without an image shows no grey image
  area.

## 10. Mentions

- [ ] **10.1 Member without a phone number.** In G type `@` and the first
  letters of the LID-only member's name (or scroll the list).
  **Expected:** the member is suggested (with their name, or "Unknown"
  when WhatsApp gives none). Pick them and send.
  On the phone, the message shows a working mention of that member, and
  the member gets a mention notification.
- [ ] **10.2 Phone-number member.** Mention a member with a saved contact.
  **Expected:** the bubble shows "@Name"; the phone shows the mention.
- [ ] **10.3 Chat list preview.** Have someone mention you or another
  member in a group's newest message.
  **Expected:** the chat list preview shows "@Name", not "@<digits>"
  (names that are looked up appear a moment later).

## 11. Marked as unread

- [ ] **11.1** On the phone, long-press a read chat → **Mark as unread**.
  **Expected:** within seconds the app's chat list shows a small green dot
  (no number) on that chat, and its time turns green.
- [ ] **11.2** Open that chat in the app.
  **Expected:** the dot disappears, and on the phone the chat is no longer
  marked unread.

## 12. Chats you cannot write to

- [ ] **12.1 Blocked contact.** Block a contact (chat info → Block, or on
  the phone) and open the chat.
  **Expected:** a line above the input reads "You blocked this contact.
  Unblock them to send a message." and the input row is greyed out (you
  cannot type or send). After unblocking, the line goes away and you can
  write again without reopening the chat.
- [ ] **12.2 Group you left.** Leave a test group (or open one you left
  earlier).
  **Expected:** "You can't send messages to this group because you're no
  longer a member." and a greyed-out input.
- [ ] **12.3 Only admins send.** Open H.
  **Expected:** "Only admins can send messages." and a greyed-out input.
  When an admin turns the setting off, the input works again.

## 13. History after re-pairing

- [ ] **13.1** Log out of the app (menu → Log out), pair again and let the
  history sync finish.
  **Expected:** old messages come back with their reactions (pills), poll
  votes (vote counts) and, for your own messages, delivered/read ticks and
  message info. A reaction made live after the sync is never replaced by
  an older one from history.

## Known limits

- A member who joined a group **after** your message was sent may keep that
  message at two grey ticks (WhatsApp uses the member list at send time;
  the app only knows it when the group's member list was already loaded).
- The reply card and the attachment preview are two separate cards when
  both are open.
- **Delete for me** while offline removes the message in the app, but it is
  not synced to the phone or other devices later.
- The emoji tray shows English names; search works on English keywords.
