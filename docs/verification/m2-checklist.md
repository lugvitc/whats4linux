# Milestone 2 verification checklist (real account)

Milestone 2 ("core messaging") is checked here with a real WhatsApp account,
because the automated tests run only against the fake backend. Work through
the sections in order. Tick a box when what you see matches **Expected**.
When something does not match, write down the step number, what you saw and
the time. Then run the app again with `LOG_LEVEL=DEBUG` and keep the log.
**Privacy:** DEBUG logs contain phone numbers and chat IDs (and some
message metadata). Check the log before you share it, and remove numbers
you do not want to pass on.

## What you need

- This build: `./scripts/build.sh`, then `./build/bin/whats4linux` (the tray
  helper `whats4linux_tray` must sit next to the binary).
- Your phone with WhatsApp (account **A**).
- A second person or phone (contact **B**) who can send you messages, edit
  and delete them, and type.
- A group with at least two other members who can type at the same time
  (**G**). B can be one of them.
- Optional: a clean data directory, so the old app's data is not touched:
  `XDG_CONFIG_HOME=/tmp/w4l/config XDG_CACHE_HOME=/tmp/w4l/cache ./build/bin/whats4linux`.
  Without it, the first start removes the old app's `messages.db`,
  `session.wa`, `app.db` and WebKit caches (your settings files are kept).

Notes: in this milestone the app has no menu for editing or deleting your
own messages, sends no media, and has no settings page. These come in
later milestones.

## 1. Pairing

- [ ] **1.1 First start.** Start the app.
  **Expected:** the login page shows a spinner with "Loading QR…", then a QR
  code with "Waiting for scan". There is no error text.
- [ ] **1.2 Scan.** On the phone open Linked devices → Link a device, then
  scan the code.
  **Expected:** the main page opens and shows your chats, newest first,
  with pinned chats on top. Your avatar is in the top-right of the chat
  list. If you have archived chats, an "Archived" entry with their count
  sits above the list.
- [ ] **1.3 History sync.** Open a chat right after pairing.
  **Expected:** a slim "Syncing chat history… N%" row with a progress bar
  sits under the chat header. It goes away at 100% or after a minute
  without progress. Messages from history raise **no** notifications.
- [ ] **1.4 QR expiry (optional).** Log out (section 10), then wait on the QR
  page without scanning until the codes run out (several minutes).
  **Expected:** "QR code expired" in red, with a "Try again" button.
  Clicking it shows a fresh QR.

## 2. Second launch

- [ ] **2.1** While the app is running, start `./build/bin/whats4linux`
  again from a terminal.
  **Expected:** no second window opens. The existing window comes to the
  front (if it was hidden to the tray, it reappears). The second command
  exits at once. Caveat: some compositors refuse to move focus to an
  already running app (focus-stealing prevention, e.g. GNOME on Wayland):
  there the window may only be marked as wanting attention ("is ready")
  instead of coming to the front. That counts as a pass.

## 3. Receiving messages

- [ ] **3.1 Formatting.** B sends `*bold* _italic_ ~strike~ ```mono``` and https://example.com`.
  **Expected:** the bubble shows bold, italic, strikethrough and monospace
  text. The link is underlined, and clicking it opens your browser. The
  chat moves to the top of the list (below pinned chats). Its preview shows
  the formatted text and the time. The unread badge counts the message
  unless the chat is open.
- [ ] **3.2 Mentions.** In group G, someone sends a message that mentions
  you and another member (`@name`).
  **Expected:** the mentions show as `@Name` in the mention colour, not as
  phone numbers. A name the app learns later replaces a number in place.
- [ ] **3.3 Ordering.** Several messages arrive quickly in G (two or more
  people sending at once).
  **Expected:** they show in send order, with no duplicates and no jumps.
  A day separator ("Today") appears once. Caveat: WhatsApp timestamps
  have one-second resolution, so messages sent within the same second may
  be shuffled among themselves until the ordering fix lands (a stored
  arrival sequence; then same-second messages show in arrival order).
- [ ] **3.4 Scroll position.** Scroll up in a long chat, then have B send a
  message.
  **Expected:** the view does not jump down. Scroll back down: the new
  message is there. Scrolling to the top loads older messages without the
  view jumping.

## 4. Sending messages

- [ ] **4.1 Text with formatting.** In B's chat, type
  `*bold* and _italic_` and press Enter.
  **Expected:** the input clears. The bubble appears at the bottom with a
  clock, then one grey tick (sent), then two grey ticks (delivered), then
  two blue ticks once B reads it. On B's phone the text shows bold and
  italic. Shift+Enter adds a new line instead of sending.
- [ ] **4.2 Mention autocomplete.** In group G, type `Hi @`.
  **Expected:** a list of the group members (not you) opens above the
  caret. Members without a name show their number. Typing letters filters
  the list. Up and Down move the selection, Enter or Tab picks, and Escape
  closes the list. The pick inserts `@<number>`.
- [ ] **4.3 Mention delivered.** Send the message from 4.2.
  **Expected:** your bubble shows `@Name`. On the phones the mention is
  highlighted, and the mentioned member gets a mention notification.
- [ ] **4.4 Long and emoji text.** Send a long paragraph with emoji and
  non-Latin text.
  **Expected:** the text arrives intact on the phone, and the bubble wraps
  without overflowing.
- [ ] **4.5 Group ticks.** Send a message in group G.
  **Expected:** a clock, then grey ticks. In this milestone group messages
  stay grey (delivered) even after members read them: per-member read
  receipts come in a later milestone (M3).

## 5. Edits and deletions

- [ ] **5.1 Edit from the phone.** On your phone, edit a message you sent
  (from the phone or from this app) in an open chat.
  **Expected:** the bubble's text changes in place and shows "Edited"
  before the time. The chat list preview updates if it was the last
  message.
- [ ] **5.2 Delete from the phone.** On your phone, delete a message you sent
  for everyone.
  **Expected:** the bubble shows "🚫 This message was deleted" in italics,
  without "Edited". If it was the last message, the chat list preview
  changes the same way.
- [ ] **5.3 Edit and delete by B.** B edits one of their messages and
  deletes another for everyone, both in an open chat and in a closed one.
  **Expected:** the same as 5.1 and 5.2. In the closed chat you see the
  change when you open it. If a notification for the deleted message is
  still on screen, it is withdrawn.

## 6. Typing and read receipts

- [ ] **6.1 Typing in a direct chat.** B starts typing.
  **Expected:** the header line under B's name reads "typing…" in green. It
  goes away when B sends, or within about 12 seconds after B stops. While
  B records a voice message it reads "recording audio…" instead.
- [ ] **6.2 Typing in a group.** Two members of G type at the same time.
  **Expected:** the header reads "<Name> and <Name> are typing…" with the
  right names ("<Name> is typing…" for one, "3 people are typing…" for
  three or more). Each
  name drops out within about 12 seconds after that person stops. Your own
  typing on your phone is never shown.
- [ ] **6.3 Your typing.** Type in B's chat here without sending.
  **Expected:** B's phone shows that you are typing. It stops after you
  send, clear the input, switch chats, or pause.
- [ ] **6.4 Read receipts.** Read receipts are on, on both phones. B sends
  you 3 messages while this chat is closed. Then open the chat with the
  window focused.
  **Expected:** on B's phone the messages turn to blue ticks within about
  a second. Repeat with the window unfocused (for example on another
  workspace): no blue ticks until you focus the window with the chat open.
- [ ] **6.5 Unread counts.** B sends messages to a chat that is not open.
  **Expected:** the badge counts them (99+ above 99). Opening the chat
  clears it. Reading the chat on the phone clears it here too, with read
  receipts on or off.
- [ ] **6.6 Open chat, window unfocused.** Open B's chat, then focus another
  app. B sends a message.
  **Expected:** a notification appears and B's chat gets a badge (a
  message counts as seen only with the window focused **and** the chat
  open). Focus the window again: the notification goes away at once, and
  the badge clears within about a second (when the read receipt is sent).

## 7. Notifications

Before you start, make sure "Notifications" in the tray menu is checked.

- [ ] **7.1 Window unfocused.** Focus another app. B sends a message.
  **Expected:** a desktop notification shows B's name, the text and B's
  avatar. Clicking it brings the window up with B's chat open.
- [ ] **7.2 Focused on another chat.** The window is focused with chat X
  open. B (not X) sends a message.
  **Expected:** a notification appears.
- [ ] **7.3 Focused on that chat.** The window is focused with B's chat
  open. B sends a message.
  **Expected:** no notification. The message just appears.
- [ ] **7.4 Muted chat.** Mute B's chat (section 8), then have B send a
  message.
  **Expected:** no notification. The badge still counts it.
- [ ] **7.5 Archived chat.** Archive a chat, then have its contact send a
  message.
  **Expected:** no notification. Note: WhatsApp's own "keep chats
  archived" setting decides whether the chat moves back to the main list.
- [ ] **7.6 Your own messages.** Send a message from your phone.
  **Expected:** no notification here. The message appears in the chat as
  yours, with ticks.
- [ ] **7.7 Read elsewhere.** Leave a notification on screen, then read
  that chat on the phone.
  **Expected:** the notification is withdrawn (unless that chat is the one
  open here).
- [ ] **7.8 Switched off.** Uncheck "Notifications" in the tray menu, then
  have B send a message.
  **Expected:** no notification. Check the box again afterwards.

## 8. Pin, archive, mute

Right-click a chat (or press the Menu key / Shift+F10 on a focused row).

- [ ] **8.1 Pin.** Choose "Pin chat".
  **Expected:** the chat moves to the top with a pin icon right away. The
  phone shows it pinned within seconds. "Unpin chat" undoes it on both.
  Offline, the change still shows here at once and reaches the phone after
  the app reconnects (the last change per chat wins). Only a failure to
  save it on this computer puts it back and shows "Couldn't update the pin.
  Try again."
- [ ] **8.2 Archive.** Choose "Archive chat".
  **Expected:** the chat leaves the main list, and the "Archived" count goes
  up by one. Clicking "Archived" shows the archived list with a back arrow
  (Escape also goes back). The phone shows the chat archived.
  "Unarchive chat" brings it back. When the last archived chat is
  unarchived, the archived list closes by itself.
- [ ] **8.3 Changes from the phone.** Pin, archive and mute a chat on the
  phone.
  **Expected:** the chat list here follows within seconds.
- [ ] **8.4 Timed mute.** Choose Mute notifications → 8 hours.
  **Expected:** a bell icon appears next to the time. The phone shows the
  chat muted for 8 hours. The menu now offers "Unmute notifications".
  (Expiry is tested automatically. To see it here, mute for 8 hours from
  the phone shortly before it ends, or leave the app open.) When the mute
  ends, the bell disappears without restarting the app.
- [ ] **8.5 Mute always, unmute.** Choose Mute notifications → Always, then
  Unmute notifications.
  **Expected:** the bell appears, then goes away. The phone follows both
  changes.

## 9. Connection loss

- [ ] **9.1 Offline.** With the app on the main page, turn off Wi-Fi or
  unplug the network.
  **Expected:** within about a minute an amber strip across the top reads
  "Connecting…" or "Waiting for network…". The chat list and the open chat
  stay usable for reading.
- [ ] **9.2 Send while offline.** Send a message while offline.
  **Expected:** the bubble shows a clock. It ends either sent (ticks once
  the network is back) or failed (a red mark with the tooltip "Not sent"),
  never stuck forever.
- [ ] **9.3 Back online.** Turn the network back on.
  **Expected:** the strip disappears at the next reconnect attempt, without
  restarting the app. Attempts back off (1 s, 2 s, 4 s … up to 60 s), and
  the app does not yet notice the network coming back by itself, so after
  a long outage this can take up to a minute. Messages that arrived
  meanwhile show up in order, the chat list catches up, and unread counts
  are right. They raise at most one notification per chat ("N new
  messages"), not one per message. Pin, archive or mute changes made
  offline (8.1) reach the phone.
- [ ] **9.4 Suspend/resume.** Suspend the laptop for a few minutes, then
  resume.
  **Expected:** the same as 9.3.

## 10. Logout and login again

- [ ] **10.1 Log out.** Open a chat and type a draft without sending it.
  Then click ⋮ (top of the chat list) → Log out.
  **Expected:** a dialog asks "Log out?" with Cancel and Log out. Cancel
  (or Escape) changes nothing. After Log out, the strip reads "Logging
  out…" for a moment, and "Log out" is greyed out meanwhile. Then the login page shows a spinner and a new
  QR code. On the phone, this device has gone from Linked devices.
- [ ] **10.2 Nothing left over.** Look around before scanning again.
  **Expected:** no notifications from before stay on screen. Any
  notification for a message that came in during the logout does not
  appear after it.
- [ ] **10.3 Log in again.** Scan the new QR with the same or another
  account.
  **Expected:** the chat list is that account's only. No chat is open, and
  the welcome screen shows on the right. The draft from 10.1 is gone, and
  the history row is hidden. Your avatar is the one of the account you
  just linked. Opening the chat from 10.1 loads its messages fresh.
- [ ] **10.4 Logout while offline (optional).** Go offline and log out.
  **Expected:** after up to about 10 seconds the app wipes its local data
  anyway and goes to the login page. As there is no network for a QR code,
  the page shows an error with a "Try again" button; once you are online,
  clicking it shows a QR. The phone may still list this device under
  Linked devices: remove it there. If instead "Couldn't log out" shows,
  the app must stay logged in and usable.
- [ ] **10.5 Unlinked from the phone.** While the app runs and is online, on
  the phone open Linked devices, tap this device and choose Log out.
  **Expected:** within seconds the app wipes its data and shows the login
  page with a fresh QR, as after 10.1 (no confirmation is asked).
- [ ] **10.6 Start offline.** Quit the app, go offline, and start it again
  (the device is still linked).
  **Expected:** the main page opens with your chats from the last run and
  the amber strip ("Connecting…" / "Waiting for network…"). Going online
  connects as in 9.3, without a QR.
- [ ] **10.7 Session taken over (optional, hard to provoke).** If another
  program takes over this device's session (for example a copy of the
  config directory started on another computer while this app runs):
  **Expected:** this window shows "WhatsApp for Linux was opened with this
  account somewhere else, so it went offline here." with "Try again",
  which reconnects here. It never stays offline silently.

## 11. Window, tray and resources

- [ ] **11.1 Tray.** Use the tray icon's menu: Hide, Open, Quit.
  **Expected:** the window hides and comes back. Quit ends the app and
  removes the tray icon.
- [ ] **11.2 Close.** Close the window with the window manager.
  **Expected:** the app quits (like the previous app).
- [ ] **11.3 Idle cost.** Leave the app idle on an open chat for a minute
  and watch `top -p $(pgrep -x whats4linux)`.
  **Expected:** CPU near 0%. Resident memory about 150 MB with Cairo, which
  the app picks on scale-1 screens up to 1920×1200 (about 320–360 MB with
  GL, which it picks on HiDPI or larger screens, or with
  `GSK_RENDERER=gl`/`vulkan`).
- [ ] **11.4 Scrolling (HiDPI screens).** Scroll quickly through a long
  chat.
  **Expected:** smooth enough (on HiDPI screens the app already uses GL).
  If it stutters, start the app with `GSK_RENDERER=gl` and compare (README,
  "Rendering and memory"), then report which one you prefer.
