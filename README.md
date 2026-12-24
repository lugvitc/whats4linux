<p align="center">
  <img src="build/appicon.png" width="80" height="80" alt="">
</p>

<h1 align="center">Whats4Linux</h1>

<p align="center">
  <strong>A native WhatsApp client for Linux, Windows and macOS.</strong><br>
  Built with Go and GTK 4. No browser required.
</p>

<p align="center">
  <a href="#download"><strong>Download the nightly build</strong></a> &nbsp;·&nbsp;
  <a href="#try-it-without-a-phone">Try the demo</a> &nbsp;·&nbsp;
  <a href="GUIDE.md#building-from-source">Build from source</a> &nbsp;·&nbsp;
  <a href="CONTRIBUTING.md">Contribute</a>
</p>

<a href=".github/screenshots/group-chat.png">
  <img src=".github/screenshots/group-chat.png" width="100%" alt="Whats4Linux in dark mode with a pinned reminder, reactions, a quoted reply and an @mention in the Project Phoenix group">
</a>

<p align="center"><em>Real app, fictional chats. Click any screenshot to see it at full size.</em></p>

## Download

Whats4Linux is an **unofficial, open-source** client in active development.
The [nightly builds](https://github.com/lugvitc/whats4linux/releases/tag/nightly) are prereleases.

| Platform | Download | First run |
| --- | --- | --- |
| Linux · x86-64 | [**AppImage**](https://github.com/lugvitc/whats4linux/releases/download/nightly/Whats4Linux-Linux-x86_64.AppImage) | Make the file executable and open it. GTK, FFmpeg and the tray helper are bundled. |
| Windows · x64 | [**Windows installer**](https://github.com/lugvitc/whats4linux/releases/download/nightly/Whats4Linux-Setup-x64.exe) or [**Windows ZIP**](https://github.com/lugvitc/whats4linux/releases/download/nightly/Whats4Linux-Windows-x64.zip) | Run the installer for a per-user install, or extract the whole ZIP and run `bin/Whats4Linux.exe`. The executables are unsigned. |
| macOS · Apple Silicon | [**macOS ZIP**](https://github.com/lugvitc/whats4linux/releases/download/nightly/Whats4Linux-macOS-arm64.zip) | [Install the Homebrew dependencies](GUIDE.md#download-a-desktop-build), then move the app to Applications. The app is ad-hoc signed and unnotarized. |

**Upgrading from the old Linux client?** Back up your data first. The first launch
[removes legacy databases and caches](GUIDE.md#first-launch-and-data-migration).

To use your account, open **Linked devices → Link a device** in WhatsApp on your phone
and scan the QR code on your desktop.

[Installation help](GUIDE.md#download-a-desktop-build) · [SHA-256 checksums](https://github.com/lugvitc/whats4linux/releases/download/nightly/SHA256SUMS) · [All releases](https://github.com/lugvitc/whats4linux/releases)

## Try it without a phone

Open the Project Phoenix chat from the first screenshot. On Linux, run these
commands in the folder where you downloaded the AppImage.

```bash
chmod +x Whats4Linux-Linux-x86_64.AppImage
./Whats4Linux-Linux-x86_64.AppImage --fake m3 --theme dark --select 120363025550030001@g.us
```

Use `--fake live` to watch simulated typing, edits and history sync.
[Explore the other demo chats](GUIDE.md#demo-chats-and-screenshots).

## Inside the app

### Find the right reply

Search emoji by name, react to a message or open **Stickers** to send a favourite.
For a long message, turn on [Reply to selection](GUIDE.md#reply-to-part-of-a-message)
to quote just the sentence you mean. This is experimental. Other clients may show the full message.

<a href=".github/screenshots/emoji.png">
  <img src=".github/screenshots/emoji.png" width="100%" alt="Light theme with the searchable emoji picker open above the message composer in a conversation with Nadia">
</a>

### Browse a community without losing your place

Keep the conversation open while you check announcements, find a group or
[request to join](GUIDE.md#join-a-community-group). Already have an invite?
Paste it into **New chat → Join via link** to preview the group.

<a href=".github/screenshots/communities.png">
  <img src=".github/screenshots/communities.png" width="100%" alt="Green Valley Residents community with announcements, joined groups and groups accepting requests beside the Neighbourhood Watch chat">
</a>

### Pick up where the conversation left off

Play voice notes, preview videos and download documents in the chat.
Looking for something from last month? Open chat info to browse shared media,
links and documents by month.

<a href=".github/screenshots/media.png">
  <img src=".github/screenshots/media.png" width="100%" alt="A chat with Leo showing a video preview, two voice notes, PDF attachments and a reply to a photo">
</a>

### Make a call

Calls are 1:1 only; group calls are not supported yet.

- Voice calls with mute and audio device selection, plus two-way video
  calls: the local camera is captured and encoded to H.264 with FFmpeg
  (`libx264`) and sent through the call, while inbound H.264 is decoded with
  FFmpeg for display. On Linux the first V4L2 capture node is used (override
  with `W4L_CAMERA_DEVICE=/dev/videoN`). If the camera cannot be opened, the
  call continues with inbound video only. Inbound call video needs `ffmpeg` on
  `PATH`; without it the video pane stays on "Starting video…". An inbound
  audio→video upgrade is accepted automatically and enables the local camera
  so both sides exchange video.

## Built for the desktop

Follow channels, browse Status updates and run group polls.
[Explore more chat features](GUIDE.md#chat-features).

- **Native UI.** [GTK 4](https://www.gtk.org/) draws the interface. Go connects directly to WhatsApp through [whatsmeow](https://github.com/tulir/whatsmeow). No Electron or embedded browser.
- **Local storage.** Chat history lives in SQLite on your computer. Whats4Linux has no telemetry or analytics.
- **Desktop controls.** Switch themes, adjust text size and manage [notifications](GUIDE.md#settings). Keep the app in the system tray on Linux and Windows.

[Architecture](GUIDE.md#architecture) · [Rendering and memory benchmarks](GUIDE.md#rendering-and-memory) · [Desktop guide](GUIDE.md)

## Help shape Whats4Linux

If Whats4Linux earns a spot on your desktop, **star the repo** to help others find it.
[Report a bug or suggest a feature](https://github.com/lugvitc/whats4linux/issues/new), [send a pull request](CONTRIBUTING.md)
or [report a security issue privately](SECURITY.md).

Whats4Linux is independent of WhatsApp and Meta. Neither company sponsors or
endorses this project. Use it at your own risk.

[GNU Affero General Public License v3.0](LICENSE)
