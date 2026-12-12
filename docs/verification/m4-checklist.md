# Milestone 4 verification checklist (real account)

Milestone 4 ("media") is checked here with a real WhatsApp account, because
the automated tests run only against the fake backend. Work through the
sections in order. Tick a box when what you see matches **Expected**. When
something does not match, write down the step number, what you saw and the
time. Then run the app again with `LOG_LEVEL=DEBUG` and keep the log.
**Privacy:** DEBUG logs contain phone numbers, chat IDs and file names.
Check the log before you share it.

## What you need

- This build: `./scripts/build.sh`, then `./build/bin/whats4linux` (the tray
  helper `whats4linux_tray` must sit next to the binary). Pair it as in the
  M2 checklist, section 1.
- Your phone with WhatsApp (account **A**) and a contact **B** who can send
  you media: photos (landscape, portrait and a very small one), a static
  and an animated sticker, a GIF, a video (MP4/H.264), a voice note, an
  audio file (MP3), a PDF, an `.odt` or `.docx`, a `.zip`, a `.txt`, and
  files the app must not open: an `.sh` script, a `.desktop` file and a
  `.exe` (rename any file; content does not matter).
- A group **G** (B can be in it) and, for section 10, a chat with old
  media (a year or more) that the server no longer keeps.
- On your computer: a picture file, a short MP4 video, an MP3, a PDF, a
  WebP image (for the sticker toggle), a folder, a 0-byte file
  (`touch empty.txt`) and a file over 100 MB
  (`fallocate -l 101M big.bin`).
- **GStreamer** for playback (GTK's media backend):
  - Arch: `gstreamer`, `gst-plugins-base`, `gst-plugins-good`,
    `gst-libav` (GTK's GStreamer media backend is built into `gtk4`).
  - Debian/Ubuntu: `libgtk-4-media-gstreamer`, `gstreamer1.0-plugins-base`,
    `gstreamer1.0-plugins-good`, `gstreamer1.0-libav`.
  - Fedora: `gstreamer1-plugins-base`, `gstreamer1-plugins-good`,
    `gstreamer1-plugin-libav` (or `gstreamer1-plugin-openh264` plus
    `gstreamer1-plugins-bad-free` for H.264).
  - **`gst-libav` (or another H.264/AAC decoder) is required in practice:**
    almost every WhatsApp video and many audio files are H.264/AAC. Without
    it voice notes (Ogg/Opus) still play, but videos and AAC audio show
    "This media can't be played here" with an "Open externally" button.
    Packaging (M7) must make it a hard dependency of the package.
- Optional: a clean data directory, as in the M2 checklist:
  `XDG_CONFIG_HOME=/tmp/w4l/config XDG_CACHE_HOME=/tmp/w4l/cache ./build/bin/whats4linux`.
  The cache folder below is then `/tmp/w4l/cache/whats4linux`, otherwise
  `~/.cache/whats4linux`.

## 1. Receiving and viewing images

- [ ] **1.1 Thumbnail first.** B sends a landscape photo while the chat is
  open. **Expected:** the bubble appears at its final size at once (no
  jump), shows a blurred preview, and within about a second the sharp
  picture replaces it. The bubble does not change size when it does.
- [ ] **1.2 Portrait and tiny.** B sends a portrait photo and a very small
  one (e.g. 16×16). **Expected:** the portrait bubble is at most 400 px
  high, the tiny one is widened to the minimum bubble width and not blurry
  upscaled beyond its box; nothing overlaps the caption.
- [ ] **1.3 Caption.** B sends a photo with a caption containing *bold* and
  a link. **Expected:** the caption sits below the picture, formatted, the
  link clickable.
- [ ] **1.4 Lightbox.** Click the photo. **Expected:** a full-window viewer
  opens over the app: the picture fitted, the caption at the bottom, a
  close (×) and a save button. Esc closes it and focus returns to where it
  was (e.g. the message box).
- [ ] **1.5 Zoom.** In the viewer click the picture, then press `+`, `-`,
  `0`; Ctrl+scroll; on a touchpad pinch; drag the zoomed picture.
  **Expected:** a click toggles fit / 1.5×; `+`/`-` zoom in steps up to
  4×, `0` fits again; Ctrl+scroll and pinch zoom around the pointer; drag
  pans; the picture never zooms past 4× or below fit.
- [ ] **1.6 Arrows.** With several images, videos and GIFs in the chat,
  press ← and → (or the side buttons). **Expected:** ← goes to older
  media, → to newer, across all media of the chat (older pages load as
  needed); at the ends the button hides. Clicking the dark area around the
  picture closes the viewer.
- [ ] **1.7 Hover download.** Hover a photo bubble and click the download
  button in its top-right corner. **Expected:** the file is saved to your
  Downloads folder and a toast reads "Downloaded: <name>".

## 2. Stickers

- [ ] **2.1 Static sticker.** B sends a static sticker. **Expected:** it
  shows without a bubble background, about 195 px, transparent corners.
- [ ] **2.2 Animated sticker.** B sends an animated sticker. **Expected:**
  it plays three times (or fewer if the file says so), then rests on its
  first frame. A click plays it again three times.
- [ ] **2.3 Many stickers.** Scroll to a stretch with more than four
  animated stickers on screen. **Expected:** at most four animate at once,
  the others show their first frame; scrolling one away lets another start.

## 3. GIFs

- [ ] **3.1 GIF plays three times.** B sends a GIF (WhatsApp sends it as a
  muted MP4). **Expected:** it downloads by itself, plays muted three times
  and rests on its first frame. A click (or Enter/Space when focused)
  replays it.
- [ ] **3.2 Only visible GIFs play.** With more than three GIFs in the chat,
  scroll slowly. **Expected:** at most three GIFs play at once and only
  those you can see; one scrolled out of view stops, one scrolled in starts
  (if it has not played its three loops yet).
- [ ] **3.3 GIF in the viewer.** Click a GIF. **Expected:** the viewer plays
  it in a loop, muted. Hide the window to the tray and show it again: the
  GIF pauses while hidden and goes on when shown (check `top`: no CPU while
  hidden). Minimising the window pauses it too where the compositor
  reports the window as suspended (xdg-shell "suspended"; not every
  compositor sends it). Opening settings or another full page over a chat
  stops its inline GIFs; closing it lets them finish their loops.

## 4. Videos

- [ ] **4.1 Placeholder.** B sends a video. **Expected:** a square bubble
  with the thumbnail, a play button and the duration in the corner.
- [ ] **4.2 Play in the viewer.** Click it. **Expected:** the video
  downloads (a spinner, or a ring with the percentage), then plays in the
  viewer with GTK's controls (play/pause, seek bar, volume); Space toggles
  play; dragging the seek bar seeks.
- [ ] **4.3 Close while playing.** Press Esc while it plays. **Expected:**
  the sound stops at once; `top` shows the app back near 0 % CPU within a
  couple of seconds.
- [ ] **4.4 No decoder.** (Only if you can uninstall `gst-libav` for a
  moment.) **Expected:** "This media can't be played here" and "Open
  externally", which opens your desktop's video player.

## 5. Voice notes and audio

- [ ] **5.1 Voice note.** B sends a voice note. **Expected:** a pill with a
  microphone, play button, seek bar and the time. Play: it plays, the time
  counts; at the end it returns to 0:00.
- [ ] **5.2 Seek.** Drag the seek bar while playing, and click on it.
  **Expected:** playback jumps once to where you released or clicked.
- [ ] **5.3 Single active player.** Play the voice note, then an audio file,
  then a video in the viewer. **Expected:** starting one pauses the one
  before; only one ever plays.
- [ ] **5.4 Hide to tray.** Play a voice note and close the window to the
  tray. **Expected:** playback pauses.

## 6. Documents

- [ ] **6.1 Document card.** B sends a PDF. **Expected:** a card with a red
  file tile showing "PDF", the file name (shortened in the middle when
  long, full name in the tooltip) and "Document · PDF" (the size is known
  only after the download), and a round download button.
- [ ] **6.2 Download and size.** Click the download button. **Expected:** a
  ring with the percentage (or a spinner), then the size, e.g. "1.2 MB ·
  PDF"; the file is in Downloads; toast "Downloaded: <name>".
- [ ] **6.3 Name clash.** Download the same document again. **Expected:** a
  "File already exists. Save as…" dialog opens instead of overwriting.
- [ ] **6.4 Open.** Click the card itself for the PDF, the `.odt`/`.docx`,
  the `.zip` and the `.txt`. **Expected:** each opens in your desktop's
  default application.
- [ ] **6.5 Risky types are saved instead.** Click the `.sh`, `.desktop` and
  `.exe` documents. **Expected:** nothing is run or opened; each is saved
  to Downloads and a toast reads "Saved instead of opening <name>".
- [ ] **6.6 Disguised file.** B renames a shell script or an HTML file to
  `notes.pdf` and sends it. **Expected:** clicking it saves it instead of
  opening it ("Saved instead of opening …").
- [ ] **6.7 Save as.** Right-click any media message → "Save as…".
  **Expected:** the save dialog always opens with the suggested name; the
  file is written where you chose.
- [ ] **6.8 Gallery.** Open the chat info → Media / Docs tabs; click a
  document there. **Expected:** the same rules as 6.4–6.5 apply.

## 7. Downloads: progress, cancel, retry

- [ ] **7.1 Cancel.** Start downloading a large video or document and click
  the spinner/ring. **Expected:** the download stops and the download
  button comes back; nothing half-written stays in the cache's `media`
  folder for long (temporary `.part-*` files are removed).
- [ ] **7.2 Offline retry.** Turn the network off, click a download.
  **Expected:** the retry button appears; clicking it while still offline
  toasts "You're offline". Turn the network on and click retry: it
  downloads.
- [ ] **7.3 Fast scrolling.** Scroll quickly through a chat with hundreds
  of photos. **Expected:** no freeze, bubbles keep their size, pictures
  fill in as you stop. Memory is **not** expected to stay flat yet: it
  grows with every picture decoded (see Known issues). Note the RSS in
  `top` before and after a few passes for the record.

## 8. Sending media

For each: open B's chat, use the attach button (paperclip) → "Photos &
videos" or "Document", type a caption in the message box, press Enter.

- [ ] **8.1 Photo with a caption.** **Expected:** a preview card above the
  message box shows the picture; Send is enabled even without text. On
  Enter the card shows "Sending…", then the photo appears in the chat with
  the caption; B receives it with the caption.
- [ ] **8.2 Video, audio, document.** Send the MP4, the MP3 and the PDF the
  same way. **Expected:** each arrives on B's phone as video, audio and
  document (the document with its file name). For the MP3 the typed text
  arrives as a separate message (audio has no caption).
- [ ] **8.3 As a reply.** Reply to a message (swipe/Reply), attach a photo,
  send. **Expected:** the photo is sent as a reply (quote shown on both
  sides).
- [ ] **8.4 Remove.** Stage a file, click the red × on the card.
  **Expected:** the card disappears; Send is disabled again with an empty
  text. Screen readers announce the × as "Remove file".
- [ ] **8.5 Paste a screenshot.** Take a screenshot to the clipboard
  (e.g. Print or `grim -g "$(slurp)" - | wl-copy`), click into the message
  box, Ctrl+V. **Expected:** the screenshot is staged as "Pasted image"
  (the text is not pasted); sending it works. Copying a file in the file
  manager and pasting stages the file; copying a web link pastes the link
  as text.
- [ ] **8.6 Drag and drop.** Drag a file from the file manager onto the
  chat. **Expected:** a dashed green outline while dragging; dropping
  stages the file. Dragging two files stages the first and toasts "Only
  one file can be attached at a time". Dropping a folder toasts "Folders
  can't be sent".
- [ ] **8.7 Limits.** Attach the 0-byte file and the 101 MB file.
  **Expected:** "The file is empty" and "Files larger than 100 MB can't be
  sent"; nothing is staged.
- [ ] **8.8 WebP as sticker.** Attach the WebP image. **Expected:** the card
  offers "Send as sticker"; after clicking it, sending delivers a sticker
  (no caption; typed text follows as its own message).
- [ ] **8.9 Offline failure keeps the attachment.** Turn the network off,
  stage a photo, type a caption, press Enter. **Expected:** the toast
  "You're offline" (or "Message not sent" if the failure is not a lost
  connection); the card and the caption stay so you
  can send again once online.
- [ ] **8.10 Channels.** Open a channel you follow. **Expected:** no attach
  button, and pasting or dropping a picture does nothing.
- [ ] **8.11 Switching chats.** Stage a file in B's chat, switch to another
  chat and back. **Expected:** the staged file is gone (nothing is sent).

## 9. Hide, logout and idle

- [ ] **9.1 Idle CPU.** Open a chat with GIFs and animated stickers, wait
  until they rested (about 15 s), then watch `top` for 30 s. **Expected:**
  the app stays at 0–1 % CPU. Same with the viewer open on a photo.
- [ ] **9.2 Logout during an upload.** Paste a large screenshot (this
  creates a `paste-*.png` temp file in the cache's `outbox` folder), send
  it and log out while it uploads. **Expected:** the app returns to the
  QR page without errors; once the upload has ended the `paste-*` file is
  gone from `outbox` (it is never deleted while the upload still reads
  it).

## 10. Expired media

- [ ] **10.1 Old history.** Scroll to media from a year or more ago and
  click download. **Expected:** "Media expired" in the bubble (a click
  toasts "Media expired"); the app does not keep retrying.

## 11. Cache folder sizes

- [ ] **11.1 After use.** After the steps above, check the cache folder
  (`du -sh ~/.cache/whats4linux/*`). **Expected:** `media` (videos, audio,
  documents) stays at or under about 1 GB and `thumbs` under about 64 MB
  once the app has run a few minutes (files used in the last 10 minutes are
  kept); `images` is the picture cache; `outbox` holds no `paste-*` file
  older than 24 hours (older ones are purged at start).

## Notes for packaging and CI (M7)

- **MIME database.** The open guard asks GIO what a downloaded file is
  (`shared-mime-info`). Its tests skip without a usable database; CI must
  install `shared-mime-info` and run with `W4L_REQUIRE_MIMEDB=1`, which
  turns the skip into a failure.
- **Flatpak.** Inside a Flatpak the app sees the runtime's
  `shared-mime-info`, while the desktop portal that opens the file uses
  the host's. Both must agree on the inert types (PDF, office documents,
  archives, plain text, images, audio, video); the guard additionally
  refuses SVG/XML/HTML, playlists, PostScript/EPS and Windows metafiles by
  name, whatever either database calls them. Re-run section 6 in the
  Flatpak build.
- **GStreamer.** See "What you need": `gst-libav` (or an equivalent
  H.264/AAC decoder) must be a hard dependency.

## Known issues (deferred)

- **Memory grows while scrolling media (gotk4 v0.3.1).** Every GObject the
  Go side creates and later drops is never freed with gotk4 v0.3.1: its
  object box is made weak but the box's finalizer never runs, so the
  toggle reference is never removed and the object is never finalized.
  Each decoded picture is a new `GdkMemoryTexture`, so the pixels of
  every texture the cache evicted stay in memory: scrolling a
  300-picture chat top↔bottom three times took the app from ~176 MiB to
  ~2 GiB RSS (1.08 GB of it decoded pixels), while the texture cache
  itself held 32.7 MiB. GTK frees such textures correctly (checked from
  C); a standalone test against gotk4 v0.4.1 (standard `weak` package in
  its object registry) frees 20/20, v0.3.1 0/20. Fix path: upgrade gotk4
  to v0.4.1 in its own task and run every suite (preferred); or create and
  release textures through cgo (does not help other objects). Reproduce
  with `W4L_M4_BENCH=1 go test ./internal/ui/gtk/ -run 'TestM4TextureRelease|TestM4ScrollCost' -v`.
  Deferred by the user.
- **Frame cost while flinging a chat full of pictures.** 23–52 ms of CPU
  per frame (cairo, 300 pictures, 300 px per frame) against 8.6 ms for the
  M2 text-chat bench measured in the same session: the plan's target (M2
  + 20 %) is not met. Part of it is likely texture churn from the leak
  above; deferred with it and to be measured again after any gotk4 change.
