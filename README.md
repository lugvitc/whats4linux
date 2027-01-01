<p align="center">
  <img src="build/appicon.png" width="80" height="80" alt="">
</p>

<h1 align="center">Whats4Linux</h1>

<p align="center">
  <strong>Native messaging and calls for Linux and Windows. macOS is coming soon.</strong><br>
  Built with Go and GTK 4. No browser required.
</p>

<p align="center">
  <a href="#download"><strong>Download v0.1.0 (Beta)</strong></a> &nbsp;·&nbsp;
  <a href="#screenshot-catalogue">Screenshots</a> &nbsp;·&nbsp;
  <a href="#try-it-without-a-phone">Try the demo</a> &nbsp;·&nbsp;
  <a href="GUIDE.md#building-from-source">Build from source</a> &nbsp;·&nbsp;
  <a href="CONTRIBUTING.md">Contribute</a>
</p>

<a href=".github/screenshots/group-chat.png">
  <img src=".github/screenshots/group-chat.png" width="100%" alt="Whats4Linux in dark mode with a pinned reminder, reactions, a quoted reply and an @mention in the Project Phoenix group">
</a>

<p align="center"><em>Real app, fictional chats.</em> &nbsp; <a href="#screenshot-catalogue">Browse the full screenshot catalogue ↓</a></p>

## Download

Whats4Linux is an **independent, open-source** desktop app that connects to the WhatsApp service.
[**v0.1.0**](https://github.com/lugvitc/whats4linux/releases/tag/v0.1.0) is the first release, a beta. Its notes list what is
not there yet. For the newest changes, take a [nightly build](https://github.com/lugvitc/whats4linux/releases/tag/nightly).

| Platform | Download | First run |
| --- | --- | --- |
| Linux · x86-64 | [**AppImage**](https://github.com/lugvitc/whats4linux/releases/latest/download/Whats4Linux-Linux-x86_64.AppImage) | Make the file executable and open it. GTK, FFmpeg and the tray helper are bundled. |
| Arch Linux · x86-64 | AUR: [**whats4linux-bin**](https://aur.archlinux.org/packages/whats4linux-bin) or [**whats4linux**](https://aur.archlinux.org/packages/whats4linux) | Run `yay -S whats4linux-bin` for the prebuilt package, or `yay -S whats4linux` to build it from source. |
| Fedora 45 · x86-64 | [**COPR**](https://copr.fedorainfracloud.org/coprs/celestix/whats4linux/) or [**RPM**](https://github.com/lugvitc/whats4linux/releases/latest/download/Whats4Linux-Fedora-x86_64.rpm) | Enable [RPM Fusion Free](https://rpmfusion.org/Configuration) for FFmpeg, then run `sudo dnf copr enable celestix/whats4linux` and `sudo dnf install whats4linux`. |
| Debian forky · x86-64 | [**DEB**](https://github.com/lugvitc/whats4linux/releases/latest/download/Whats4Linux-Debian-amd64.deb) | Run `sudo apt install ./Whats4Linux-Debian-amd64.deb`. On Ubuntu and Debian 13, use the AppImage. |
| Windows · x64 | [**Windows installer**](https://github.com/lugvitc/whats4linux/releases/latest/download/Whats4Linux-Setup-x64.exe) or [**Windows ZIP**](https://github.com/lugvitc/whats4linux/releases/latest/download/Whats4Linux-Windows-x64.zip) | Run the installer for a per-user install, or extract the whole ZIP and run `bin/Whats4Linux.exe`. The executables are unsigned. |
| macOS · Apple Silicon | **Coming soon** | — |

The AppImage and the Windows installer can update themselves: open **Settings → Help and feedback**.
The app asks GitHub once a day whether there is a new version; you can switch that off there. An
AppImage update downloads only the parts that changed. The other packages are updated by your
package manager. In v0.1.0 this is not there yet, so update from it by hand once.

**Upgrading from the old Linux client?** Back up your data first. The first launch
[removes legacy databases and caches](GUIDE.md#first-launch-and-data-migration).

To use your account, open **Linked devices → Link a device** in WhatsApp on your phone
and scan the QR code on your desktop.

[Installation help](GUIDE.md#download-a-desktop-build) · [SHA-256 checksums](https://github.com/lugvitc/whats4linux/releases/latest/download/SHA256SUMS) · [All releases](https://github.com/lugvitc/whats4linux/releases)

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
  <img src=".github/screenshots/emoji.png" width="100%" alt="Searching for heart emoji in the light theme while chatting with Nadia">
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
  <img src=".github/screenshots/media.png" width="100%" alt="A chat with Leo showing a video preview, a voice note, an audio clip, PDF attachments and a reply to a photo">
</a>

### Make a call

Place and answer voice and [video calls](GUIDE.md#voice-and-video-calls) with one
person or [a group](GUIDE.md#group-calls), or start a group's
[voice chat](GUIDE.md#voice-chats). Add people to a running call, share your
[screen](GUIDE.md#sharing-your-screen), or send a [link](GUIDE.md#call-links)
to join. Mute yourself and pick the microphone, speaker and camera during the
call. Your camera is on only when you ask for it, and you see what it shows.

<a href=".github/screenshots/calls.png">
  <img src=".github/screenshots/calls.png" width="100%" alt="The Calls tab with a favourite contact, recent and missed calls, and options to start a call or dial a number">
</a>

## Built for the desktop

Follow channels, browse Status updates and run group polls.
[Explore more chat features](GUIDE.md#chat-features).

- **Native UI.** [GTK 4](https://www.gtk.org/) draws the interface. Go connects directly to WhatsApp through [whatsmeow](https://github.com/tulir/whatsmeow). No Electron or embedded browser.
- **Local storage.** Chat history lives in SQLite on your computer. Whats4Linux has no telemetry or analytics.
- **Desktop controls.** Switch themes, adjust text size and manage [notifications](GUIDE.md#settings). Keep the app in the system tray on Linux and Windows.

[Architecture](GUIDE.md#architecture) · [Rendering and memory benchmarks](GUIDE.md#rendering-and-memory) · [Desktop guide](GUIDE.md)

## Screenshot catalogue

Open a section to explore a workflow, then click any screenshot for the full-size view.
All screens use [demo data](GUIDE.md#demo-chats-and-screenshots), including the QR code and simulated calls.

<details>
<summary><strong>Getting started and chatting</strong> · Linking a phone, mentions, replies and read receipts</summary>

[![The linked-device sign-in screen with a demo QR code](.github/screenshots/login.png)](.github/screenshots/login.png)

[![Choosing someone to mention from the family group member list](.github/screenshots/mentions.png)](.github/screenshots/mentions.png)

[![Replying to a specific message in a chat with link previews](.github/screenshots/reply.png)](.github/screenshots/reply.png)

[![Message info showing who read the message and who received it](.github/screenshots/message-info.png)](.github/screenshots/message-info.png)

</details>

<details>
<summary><strong>Forwarding and sharing</strong> · Select messages, choose recipients, preview photos and share contacts</summary>

[![Two messages selected in a conversation with the selection toolbar open](.github/screenshots/selection.png)](.github/screenshots/selection.png)

[![Choosing multiple recipients in the forwarding dialog](.github/screenshots/forwarding.png)](.github/screenshots/forwarding.png)

[![A photo ready to send with a caption field and attachment strip](.github/screenshots/attachment.png)](.github/screenshots/attachment.png)

[![Searching the contact list to share a contact card](.github/screenshots/contact-share.png)](.github/screenshots/contact-share.png)

</details>

<details>
<summary><strong>Media</strong> · Shared photos, links, documents and the image viewer</summary>

[![The shared media grid beside a group conversation, with tabs for links and documents](.github/screenshots/gallery.png)](.github/screenshots/gallery.png)

[![A photo open in the full-window viewer with its caption and navigation controls](.github/screenshots/lightbox.png)](.github/screenshots/lightbox.png)

</details>

<details>
<summary><strong>Groups and polls</strong> · Member search, permissions, admin roles and voting</summary>

[![Group info for Neighbourhood Watch with its description, actions and members](.github/screenshots/group-info.png)](.github/screenshots/group-info.png)

[![Searching the group directory with admin badges beside member names](.github/screenshots/members.png)](.github/screenshots/members.png)

<p align="center">
  <a href=".github/screenshots/permissions.png"><img src=".github/screenshots/permissions.png" width="44%" alt="Group permissions for posting, editing group info, adding members and approving requests"></a>
  <a href=".github/screenshots/admins.png"><img src=".github/screenshots/admins.png" width="51%" alt="Editing group admins with removable selections, member search and checkboxes"></a>
</p>

[![Creating a poll with answer choices and multiple voting options](.github/screenshots/create-poll.png)](.github/screenshots/create-poll.png)

[![A group poll with voters listed by answer in the side panel](.github/screenshots/poll-results.png)](.github/screenshots/poll-results.png)

</details>

<details>
<summary><strong>Channels and Status</strong> · Discover channels, manage a channel and watch updates</summary>

[![Followed channels and suggested channels in the light theme](.github/screenshots/channels.png)](.github/screenshots/channels.png)

[![A channel owner's view with channel info, sharing and settings](.github/screenshots/channel-info.png)](.github/screenshots/channel-info.png)

[![The Status tab with recent updates from contacts](.github/screenshots/status.png)](.github/screenshots/status.png)

[![A photo status with playback controls, a reply field and quick reactions](.github/screenshots/status-viewer.png)](.github/screenshots/status-viewer.png)

</details>

<details>
<summary><strong>Voice and video calls</strong> · Dial a number, choose audio devices and call a group</summary>

[![The dial pad with voice and video call buttons](.github/screenshots/dialler.png)](.github/screenshots/dialler.png)

[![Choosing a microphone and speaker for an incoming call](.github/screenshots/call-devices.png)](.github/screenshots/call-devices.png)

[![Selecting group members to invite to a call](.github/screenshots/group-call-picker.png)](.github/screenshots/group-call-picker.png)

[![A group call with four simulated video feeds beside the chat](.github/screenshots/group-video.png)](.github/screenshots/group-video.png)

</details>

<details>
<summary><strong>Profile and settings</strong> · Edit your profile, manage privacy and notifications, and find shortcuts</summary>

[![Editing the profile photo, About text and display name](.github/screenshots/profile.png)](.github/screenshots/profile.png)

[![Privacy settings for last seen, profile picture, read receipts and disappearing messages](.github/screenshots/privacy.png)](.github/screenshots/privacy.png)

[![Notification settings for messages, groups and calls](.github/screenshots/notifications.png)](.github/screenshots/notifications.png)

[![Keyboard shortcuts for chat navigation and message actions](.github/screenshots/shortcuts.png)](.github/screenshots/shortcuts.png)

</details>

## Help shape Whats4Linux

If Whats4Linux earns a spot on your desktop, **star the repo** to help others find it.
[Report a bug or suggest a feature](https://github.com/lugvitc/whats4linux/issues/new), [send a pull request](CONTRIBUTING.md)
or [report a security issue privately](SECURITY.md).

## Contributors

Thank you to everyone who has contributed to Whats4Linux.

<p align="center">
  <a href="https://github.com/lugvitc/whats4linux/graphs/contributors">
    <img src="https://img.shields.io/github/contributors/lugvitc/whats4linux?label=Contributors&amp;color=14804a" alt="GitHub contributor count">
  </a>
</p>
<p align="center">
  <a href="https://github.com/lugvitc/whats4linux/graphs/contributors">
    <img src="https://contrib.rocks/image?repo=lugvitc/whats4linux&amp;columns=14" alt="Whats4Linux contributors on GitHub">
  </a>
</p>

---

Whats4Linux is independent of WhatsApp and Meta. Neither company sponsors or
endorses this project. Use it at your own risk.

[GNU Affero General Public License v3.0](LICENSE)
