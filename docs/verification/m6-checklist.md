# Milestone 6 verification checklist (real account)

Milestone 6 ("polls, contact sharing, calls, settings") is checked here with
a real WhatsApp account, because the automated tests run only against the
fake backend. Work through the sections in order. Tick a box when what you
see matches **Expected**. When something does not match, write down the
step number, what you saw and the time. Then run the app again with
`LOG_LEVEL=DEBUG` and keep the log. **Privacy:** DEBUG logs contain phone
numbers and chat IDs (and some message metadata). Check the log before you
share it, and remove numbers you do not want to pass on.

## What you need

- This build: `./scripts/build.sh`, then `./build/bin/whats4linux` (the tray
  helper `whats4linux_tray` must sit next to the binary), already paired
  with your account **A** (see the M2 checklist, section 1).
- Your phone with WhatsApp (account **A**).
- A second person or phone (contact **B**) who can vote, receive a contact,
  call you and take your call.
- A group **G** with you, B and at least one more member who can vote.
- A microphone and speakers or a headset; ideally a second output (for
  example a Bluetooth headset) to switch to mid-call.
- A desktop session you can log out of and back into (for start at login).
- Optional: a clean data directory:
  `XDG_CONFIG_HOME=/tmp/w4l/config XDG_CACHE_HOME=/tmp/w4l/cache ./build/bin/whats4linux`.

Known limits of this milestone (not bugs): spell checking is not offered;
the language list shows English only; "Disable link previews" is stored but
the app never makes link previews anyway; Start at login does not work
inside Flatpak; do-not-disturb silences sounds only on GNOME.

## 1. Polls

- [ ] **1.1 Create a poll here.** Open G, click the attach button (paper
  clip) → **Poll**. Type a question and three options, leave "Allow
  multiple answers" off, click **Send poll**.
  **Expected:** the dialog closes; the poll card appears at the bottom of
  G with the question, three options with empty bars and "Select one".
  The phone shows the same poll in G.
- [ ] **1.2 Validation.** Open the poll dialog again. Try to send with an
  empty question, with only one option, and with two identical options.
  Add options until the add button disappears.
  **Expected:** the send button stays disabled (or the dialog says
  "Check the question and the options" / "Options must be different");
  at most 12 options can be added. Escape or a click on the dimmed
  background closes the dialog; the chat below did not change.
- [ ] **1.3 Vote from the phone.** On the phone (A) and on B's phone, vote
  for different options.
  **Expected:** within a few seconds the card's tallies and bars update
  without reopening the chat; your own vote shows your option as
  selected.
- [ ] **1.4 Vote here.** Click another option on the card.
  **Expected:** the options are inert until the vote is sent, then the
  selection moves and the tallies change; the phone shows your new vote.
  Click quickly on two options in a row: the final selection is the last
  one you could click, and it matches the phone.
- [ ] **1.5 Multi-choice.** B creates a poll in G with "Allow multiple
  answers" on. Select two options here, then deselect one.
  **Expected:** both selections show (check marks), then one; the phone
  shows the same votes. A single-choice poll never shows two selections.
- [ ] **1.6 Votes panel.** Click **View votes** on a card with votes (or
  right-click the message → **View votes**).
  **Expected:** a side panel lists each option, most votes first, with
  the voters (names, "You" for you) and vote times, and "N of M members
  voted". A vote cast on a phone while the panel is open updates it. The
  panel closes when you switch chats.
- [ ] **1.7 Offline.** Disconnect the network, then vote.
  **Expected:** the card says "You're offline"; the selection goes back
  to what is stored. Reconnect: voting works again.

## 2. Contact sharing

- [ ] **2.1 Share a contact.** In a chat with B: attach → **Contact**.
  Search for a contact, click it.
  **Expected:** the dialog closes, a contact card (avatar initials, name,
  phone number) appears in the chat. On B's phone a contact card shows
  with a working **Message** button that opens a chat with that contact.
- [ ] **2.2 Receive cards.** B sends you one contact, then several at
  once.
  **Expected:** one card per message: a single contact shows its name and
  number; several show the first one and "+N more". **Copy number** copies
  the number and shows "Number copied". Names with brackets or emoji show
  letter initials ("Ravi (Driver)" → "RD").
- [ ] **2.3 No number.** Share a contact without a phone number (if you
  have one).
  **Expected:** "This contact has no phone number"; nothing is sent.

## 3. Calls

- [ ] **3.1 Call the phone.** Open the chat with B and click the phone
  button in the header.
  **Expected:** the call card at the bottom of the chat list shows
  "Calling" / "Ringing" with **Hang up**; B's phone rings. The microphone
  indicator of your desktop lights up only now (you placed the call).
- [ ] **3.2 Answered.** B answers.
  **Expected:** the card shows "Active" and a running duration; you hear
  each other.
- [ ] **3.3 Switch devices mid-call.** Open the device list (chevron on
  the call card); pick another output, then another input.
  **Expected:** the picked row is checked at once; audio moves to the new
  device within a second or two; the other side still hears you.
- [ ] **3.4 Hang up here.** Click **Hang up**.
  **Expected:** B's call ends; the card shows "Ended" briefly, then hides.
- [ ] **3.5 Be called, window focused.** B calls you while the app is in
  front.
  **Expected:** the call card shows "Incoming call" with **Answer** and
  **Reject**; a ring plays (unless call sounds are off). No desktop
  notification (the window is focused). The microphone is **not** in use
  while it rings, even if you pick devices in the list.
- [ ] **3.6 Reject.** Click **Reject**.
  **Expected:** the ring stops at once; B sees the call declined; the card
  hides.
- [ ] **3.7 Be called, window hidden.** Close the window to the tray (or
  minimise it), then let B call.
  **Expected:** a desktop notification "Incoming call from B" with
  **Answer** and **Decline**, and the ring.
- [ ] **3.8 Answer from the notification.** Click **Answer** in the
  notification.
  **Expected:** the window comes to the front, the card shows "Active",
  the ring has stopped and the notification is gone. A device you picked
  while it rang is the one in use.
- [ ] **3.9 Hung up by the other side.** B hangs up.
  **Expected:** the card shows "Ended", then hides; no ring keeps playing,
  no notification is left.
- [ ] **3.10 Busy.** While a call is active, click the phone button in
  another chat.
  **Expected:** "A call is already in progress"; no second call.
- [ ] **3.11 Groups and yourself.** Open a group and your own chat.
  **Expected:** no phone button (group calls and calling yourself are not
  offered).

## 4. Settings

Open Settings from the ⋮ menu above the chat list (or Alt+S / Ctrl+,).
After each step, close and reopen Settings: the switch must keep its new
position (it is saved at once).

- [ ] **4.1 Read receipts.** Privacy → turn **Read Receipts** off.
  **Expected:** on the phone, Settings → Privacy shows read receipts off
  (within a few seconds). B's messages you read no longer get blue ticks
  on B's side. Turn it on again: the phone follows.
- [ ] **4.2 Changed on the phone.** On the phone, change read receipts.
  **Expected:** the switch here follows without reopening Settings.
- [ ] **4.3 Block unknown accounts.** Privacy → **Block Unknown Account
  Messages** on.
  **Expected:** the phone's privacy setting for unknown accounts follows.
  If your account does not have the feature, the switch flips back and a
  toast explains that it is not available for this account.
- [ ] **4.4 Offline save.** Disconnect the network and flip read receipts.
  **Expected:** the switch flips back with "You're offline — try again
  when connected"; other settings are unchanged.
- [ ] **4.5 Start at login.** General → **Start Whatsapp at login** on.
  Log out of the desktop session and back in.
  **Expected:** the app starts by itself.
  `~/.config/autostart/net.lugvitc.whats4linux.desktop` exists and
  contains `X-Whats4Linux-Autostart=true`. Turn it off: the file is gone,
  and nothing else in that directory changed. With a binary started by
  `go run`, the switch flips back with "Not supported on this system".
- [ ] **4.6 Close to tray.** General → **Minimize to system tray** on;
  close the window.
  **Expected:** the app keeps running in the tray; new messages still
  notify. Off: closing the window quits.
- [ ] **4.7 Enter is send.** Chats → **Enter is send** off.
  **Expected:** Enter inserts a new line, Ctrl+Enter sends. On: Enter
  sends, Shift+Enter inserts a line.
- [ ] **4.8 Emoji replacement.** Chats → **Replace text with emojis** on;
  type `:)` and a space, then `ok :)` and Enter.
  **Expected:** `:)` becomes 🙂 after the space; the message is sent as
  "ok 🙂". Ctrl+Z right after a replacement brings the smiley back.
  Shift+Enter (with Enter is send on) does not replace.
- [ ] **4.9 Theme.** General → Theme light, dark, system; then
  Ctrl+Shift+D.
  **Expected:** the window switches at once; Ctrl+Shift+D toggles and the
  Theme setting follows.
- [ ] **4.10 Font size.** General → Font Size 130 %, then Ctrl+-, Ctrl++
  and Ctrl+0 (the steps are 80–130 %).
  **Expected:** text in the chat list, chat and composer grows and shrinks;
  Ctrl+0 returns to 100 %. The setting survives a restart.
- [ ] **4.11 Renderer.** General → Renderer **Cairo**; restart.
  **Expected:** a toast says it applies after a restart. After the
  restart the app runs on Cairo (`GSK_DEBUG=renderer` prints it, or
  memory use drops as in the README table). With `GSK_RENDERER=gl` in the
  environment, GL is used whatever the setting says. Set it back to Auto.
- [ ] **4.12 Notifications.** Notifications → message notifications off,
  then on; previews off.
  **Expected:** off: no banners for new messages (sounds follow their own
  switch). Previews off: banners say "New message" with no text. The tray
  menu's notification toggle and this switch stay in sync.
- [ ] **4.13 Reactions.** **Show reaction notifications** on; B reacts to one
  of your messages. **Status reactions** on; B reacts to your status.
  **Expected:** a notification for each ("New reaction" when previews are
  off). Off: none.
- [ ] **4.14 Sounds.** Incoming and outgoing sounds on.
  **Expected:** a short sound for an incoming message (at most one per
  second) and when your message, poll or contact card is sent. With
  GNOME's do-not-disturb on, no sound.
- [ ] **4.15 Security-code notification.** Account → Security notifications →
  **Show security notifications on this computer** on; ask B to
  reinstall WhatsApp or re-link (their security code changes).
  **Expected:** a notification that B's security code changed (not for
  muted or archived chats).
- [ ] **4.16 Custom CSS.** Advanced → Custom CSS: type
  `.chat-list { background-color: #ffe; }`.
  **Expected:** the change shows live while typing. **Save**, restart:
  still there. Type `@import url("x.css");` or `* { color: }`: an error
  shows with line and column, Save is refused and the saved sheet stays
  in effect. **Revert** puts the saved text back.
- [ ] **4.17 Safe mode.** Save `* { opacity: 0; }` (press Escape to undo
  the preview if the window vanishes) — or write it into
  `~/.config/whats4linux/custom.css` — then start with
  `WHATS4LINUX_SAFE_CSS=1`.
  **Expected:** the app starts without the custom CSS and says so in a
  toast; Advanced shows the saved sheet as not applied. Fix it, save,
  restart without the variable.
- [ ] **4.18 Theme colours.** Advanced → Theme colours: pick a group
  (for example Chat Bubble), change a colour.
  **Expected:** a live preview; a contrast warning for hard-to-read
  pairs; **Save** keeps it after a restart, **Reset** restores the
  default. Switching light/dark shows that theme's colour names.
- [ ] **4.19 Reload Customizations.** Edit `custom.css` in a text editor,
  then Advanced → **Reload Customizations**.
  **Expected:** "Custom CSS reloaded from disk" and the change shows.
- [ ] **4.20 Re-initialize connection.** Advanced → **Re-initialize
  connection** → confirm.
  **Expected:** "Reconnecting…", the connecting banner briefly, then
  messages flow again. You stay logged in; chats and settings are kept.
- [ ] **4.21 Help and shortcuts.** Open Help and Keyboard shortcuts.
  **Expected:** the shortcuts listed work (Alt+S / Ctrl+, opens Settings,
  Escape closes it, the zoom keys, Ctrl+Shift+D).
- [ ] **4.22 Log out from Settings.** Log out → confirm.
  **Expected:** the same "Log out?" question as the ⋮ menu; confirming
  shows the QR page, Settings is closed, the phone no longer lists the
  device. Cancelling keeps you logged in.

## 5. Wrap-up

- [ ] **5.1 Idle.** Leave the app idle on the chat page, then on the
  Settings page, for a minute (`top -p $(pgrep whats4linux)`).
  **Expected:** CPU near 0 %. During an active call a 1 Hz duration
  update runs; nothing else.
- [ ] **5.2 Restart.** Quit and start again.
  **Expected:** every setting changed above is as you left it.
