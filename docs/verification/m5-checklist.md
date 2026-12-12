# Milestone 5 verification checklist (real account)

Milestone 5 ("chat info and groups") is checked here with a real WhatsApp
account, because the automated tests run only against the fake backend.
Work through the sections in order. Tick a box when what you see matches
**Expected**. When something does not match, write down the step number,
what you saw and the time. Then run the app again with `LOG_LEVEL=DEBUG` and
keep the log. **Privacy:** DEBUG logs contain phone numbers and chat IDs (and
some message metadata). Check the log before you share it, and remove
numbers you do not want to pass on.

## What you need

- This build: `./scripts/build.sh`, then `./build/bin/whats4linux`, paired
  as in the milestone 2 checklist (`docs/verification/m2-checklist.md`, 1.1–1.2).
- Your phone with WhatsApp (account **A**).
- A second account **B** (a second phone, or a friend) who is a contact of
  A, posts a status update, and can block or remove you when asked.
- A **business** contact you have chatted with (any shop or service on
  WhatsApp Business) — for the business badge.
- A test group **G** that A administers, with B as a member and some photos,
  links and documents sent in it. A second test group **G2** created by B
  where A is a normal member (B must be able to remove A).
- Optional: a community A belongs to (with an announcement group and at
  least one other group), and a few followed channels.
- Optional: a clean data directory, so nothing of another account is
  touched: `XDG_CONFIG_HOME=/tmp/w4l/config XDG_CACHE_HOME=/tmp/w4l/cache ./build/bin/whats4linux`.

Not in this milestone (by the React-parity rulings): adding, removing,
promoting or demoting group members, and joining a community group you are
not in. Reporting a chat is **not supported** (WhatsApp has no public API
for it): the Report rows explain that and point you to the phone.

## 1. Contact info

- [ ] **1.1 Open.** Open a chat with B. Click the ⓘ "Chat info" button in the
  chat header (or the chat name).
  **Expected:** a 400 px panel slides in on the right titled "Contact info",
  with a large avatar, B's name, the phone number, "About" with B's about
  text (the same text the phone shows under B's profile, or "No about
  info"), "Media, links and docs", "Mute notifications", "Disappearing
  messages", "Block …" and "Report contact".
- [ ] **1.2 Close.** Click the × at the top-left of the panel, then reopen it
  and press Escape.
  **Expected:** both close the panel. Clicking ⓘ while it is open also
  closes it.
- [ ] **1.3 Business badge.** Open the business contact's info.
  **Expected:** a "Business account" line under the name; About shows the
  business description the phone shows.

## 2. Group info

- [ ] **2.1 Open.** Open G, then its info.
  **Expected:** title "Group info"; the subject; "Group · N participants"
  (N matches the phone); the description; the line "Group created by X, on
  D at T" matching the phone's group info.
- [ ] **2.2 Members.** Look at the "N members" section.
  **Expected:** owner and admins first with a "Group admin" pill, then the
  rest by name; your own row reads "You". At most 10 rows, then
  "View all (K more)".
- [ ] **2.3 View all and search.** Click "View all (…)". Type part of a
  member's name in "Search members", then a part of a phone number, then
  something nobody matches.
  **Expected:** a sub-page with a ← back row under the panel header (the
  header still shows ×; the two never look alike). The list filters as you
  type; nothing matching shows "No members found". ← (or Escape) returns to
  the info page; × closes the whole panel.
- [ ] **2.4 Member chat.** Click B's row.
  **Expected:** the direct chat with B opens (even if you never messaged B).

## 3. Mute and disappearing messages from the panel

- [ ] **3.1 Mute.** In G's info, switch "Mute notifications" on.
  **Expected:** the chat list shows the mute icon on G at once; on the
  phone, G shows as muted within a few seconds. Switch it off: both clear.
- [ ] **3.2 Mute from the phone.** Mute G on the phone.
  **Expected:** the switch in the open panel turns on by itself.
- [ ] **3.3 Disappearing messages.** Click "Disappearing messages", pick
  24 hours, then Off.
  **Expected:** the row shows the choice; the phone shows the system message
  "You turned on disappearing messages…" / "…turned off…". Changing it on the
  phone updates the row. In G2 (where only admins may change it, if B locked
  the group settings) the change is refused with a toast.

## 4. Media, links and docs

- [ ] **4.1 Tabs.** In G's info, click "Media, links and docs".
  **Expected:** three tabs Media / Links / Docs, grouped by month ("This
  month", then month names), showing the same items as the phone's "Media,
  links and docs" for G. Thumbnails appear progressively; scrolling to the
  end loads older items.
- [ ] **4.2 Open.** Click a photo, a link and a document.
  **Expected:** the photo opens in the viewer (← → move through the
  gallery); the link opens in the browser; the document downloads (progress
  shown) and opens in its default app after the usual safety check.
- [ ] **4.3 Deleted.** Delete one of the photos for everyone (from the
  phone), with the gallery open.
  **Expected:** it disappears from the Media tab.

## 5. Block, unblock and report

- [ ] **5.1 Block from the panel.** In B's info click "Block B", confirm.
  **Expected:** a toast confirms; the row becomes "Unblock B"; a banner "You
  blocked this contact." appears above the composer; on the phone B is in
  Settings → Privacy → Blocked contacts. B's status updates disappear from
  the Status tab.
- [ ] **5.2 Unblock.** Click "Unblock B", confirm.
  **Expected:** the banner goes; the phone no longer lists B as blocked.
- [ ] **5.3 Block from the phone.** Block B on the phone (with B's chat and
  info panel open on the desktop), then unblock.
  **Expected:** within a few seconds the desktop banner and the panel row
  follow each change, once each (no flicker, no duplicate toasts).
- [ ] **5.4 Report.** Click "Report contact" (and in G, "Report group").
  **Expected:** a dialog "Reporting isn't available" explaining that the
  chat must be reported from the phone. Nothing is blocked or left unless
  you do it yourself.

## 6. Leaving and being removed

- [ ] **6.1 Exit.** In G2's info click "Exit group" and confirm ("Only group
  admins will be notified that you left the group.").
  **Expected:** the phone shows "You left" in G2; the desktop panel switches
  to the no-longer-a-participant state and the chat shows "You can't send
  messages to this group because you're no longer a participant."
- [ ] **6.2 Removed by an admin.** Ask B to add you back to G2, then to remove
  you, while G2 and its info panel are open on the desktop.
  **Expected:** the same banner and panel state appear by themselves within a
  few seconds; no member list of G2 is shown any more.
- [ ] **6.3 Logout.** With an info panel open, log out from the ⋮ menu, pair
  again.
  **Expected:** the panel closes on logout; nothing of the old session shows
  after pairing again.

## 7. Admin "delete for everyone"

- [ ] **7.1 Outgoing.** In G (A is admin), right-click a message B sent →
  Delete.
  **Expected:** the dialog offers "Delete for everyone" (also for messages
  of others, because you are an admin). Choose it: the message becomes
  "This message was deleted" on the desktop, on the phone and on B's phone.
- [ ] **7.2 Not admin.** In G2 (A is not admin), right-click B's message →
  Delete.
  **Expected:** only "Delete for me" is offered.
- [ ] **7.3 Incoming.** Ask B to make a third member an admin of G, and that
  admin to delete for everyone a message A sent.
  **Expected:** the message turns into "This message was deleted" on the
  desktop too (also when the desktop was offline at the time and catches up
  later). A non-admin cannot delete someone else's message (WhatsApp does not
  offer it), so nothing else ever disappears.

## 8. Communities

- [ ] **8.1 List.** Click the "Communities" tab above the chat list.
  **Expected:** your communities with a square avatar, name and "N groups";
  the right side shows the Communities welcome page. "Search communities"
  filters the list. With no communities: "You're not in any communities yet."
- [ ] **8.2 Home.** Click a community.
  **Expected:** its home: name and member count at the top, a large avatar,
  "Announcements — Only admins can send messages", then "Groups · N" with the
  community's groups you are in (the same as the phone's community page).
- [ ] **8.3 Open a group and go back.** Click a group, then press Escape.
  **Expected:** the group's chat opens (the sidebar switches to Chats and
  shows it). Escape takes you back to that community's home on the
  Communities tab. Escape again shows the welcome page. Escape inside an
  open info panel or with a reply quoted first closes that, then the next
  Escape goes back. After opening any other chat, Escape no longer jumps to
  the community.
- [ ] **8.4 Announcements.** Open the announcement group from the home.
  **Expected:** its messages show, the same as on the phone; Escape returns
  to the community home.

## 9. Channels

- [ ] **9.1 List.** Click the "Channels" tab.
  **Expected:** the channels you follow, like chat rows; "Search channels"
  filters. With none: "No channels yet." and Refresh.
- [ ] **9.2 Open and back.** Click a channel, then press Escape.
  **Expected:** the channel's posts open (the sidebar switches to Chats);
  Escape returns to the Channels tab with the channel still open on the
  right.

## 10. Status

- [ ] **10.1 List.** Click the "Status" tab.
  **Expected:** one row per contact who posted in the last 24 hours, newest
  first, avatar with a green ring and "1 update" / "N updates". Your own
  statuses are not listed (as in WhatsApp's "Recent updates").
- [ ] **10.2 Viewer.** Click a row.
  **Expected:** a full-window black viewer with progress bars at the top, the
  name and ×. Text updates show centred; images load (spinner first);
  videos play and the next update follows when the video ends. Each update
  stays 5 s, then the next; after the last the viewer closes.
- [ ] **10.3 Keyboard and mouse.** Use → / ← / Space / Escape, and click the
  left and right third of the picture.
  **Expected:** next / previous / pause-resume / close; left third previous,
  right third next. While the viewer is open, zoom and theme shortcuts do
  nothing (the viewer is modal); they work again after closing it.
- [ ] **10.4 Seen state and receipts.** View all of B's updates, close the
  viewer.
  **Expected:** B's ring turns grey. With Settings → Privacy → Read receipts
  **on**, B's phone lists you under "Viewed by"; with it **off**, it does
  not (WhatsApp's own behaviour). Only updates that were actually shown
  count (an image still loading does not).
- [ ] **10.5 Across a restart.** Quit the app completely (close the window
  and quit from the tray icon, if it is enabled) and start it again.
  **Expected:** B's ring is still grey; a new update from B turns it green
  again. Updates older than 24 hours are gone.
- [ ] **10.6 Read-receipt setting after logout.** With read receipts on, log
  out, then pair a different account whose read receipts are **off**, and
  view a status before the settings page has loaded.
  **Expected:** the poster never sees the new account under "Viewed by"
  (the old account's setting is forgotten at logout; until the new account's
  value is known, receipts are sent as "read-self").

## 11. Idle and leftovers

- [ ] **11.1 Idle CPU.** Leave the app idle for a minute on a chat with the
  info panel open, then with it closed, then on the Status tab.
  **Expected:** CPU stays near 0 % (e.g. `top -p $(pgrep -f build/bin/whats4linux)`);
  no timers run while the story viewer is closed.

## Known limitations

Accepted:

- Reporting chats is not supported (no WhatsApp API); the dialog says so.
- No member management, no joining community groups (React parity).
- While the story viewer is open, window shortcuts (zoom, theme) do
  nothing (the viewer is modal).

Known differences from the React app (decided: not planned):

- Escape with nothing open does not close the open chat.
- Switching sidebar tabs keeps the open chat.
- A community without groups shows "Community" instead of its topic in the
  list (the model has no topic there).
- Chat-list rows show no community name or community avatar.
- Member rows show no "~" prefix for push names.
- The ⓘ info button is hidden for channels, broadcast lists and community
  parent groups.
