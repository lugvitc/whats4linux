# Whats4Linux desktop guide

[Back to the README](README.md) · [Downloads](#download-a-desktop-build) · [Build from source](#building-from-source) · [Demo mode](#demo-chats-and-screenshots) · [Linux integration](#linux-desktop-integration) · [Chat features](#chat-features) · [Settings](#settings) · [Rendering and memory](#rendering-and-memory) · [Development](#development-and-verification) · [Releases](#running-builds-and-releases)

## Download a desktop build

The [nightly release](https://github.com/lugvitc/whats4linux/releases/tag/nightly)
build starts daily at **02:00 UTC**. Packages are published after Linux and
Windows pass their checks. [Versioned releases](https://github.com/lugvitc/whats4linux/releases)
use the same packaging steps. Each release includes a `SHA256SUMS` file.

- **Linux x86-64** — Download `Whats4Linux-Linux-x86_64.AppImage`. Make it
  executable with `chmod +x Whats4Linux-Linux-x86_64.AppImage`, then run
  `./Whats4Linux-Linux-x86_64.AppImage`. If FUSE is unavailable, use
  `APPIMAGE_EXTRACT_AND_RUN=1 ./Whats4Linux-Linux-x86_64.AppImage`.
  The AppImage includes GTK, the tray helper, FFmpeg, GStreamer plugins,
  fonts, icons, a dynamic loader and its libraries. It targets baseline
  x86-64. CI launches it on Ubuntu 20.04 userspace with a virtual display.
  You still need a compatible Linux kernel, a graphical session and working
  host audio and graphics drivers.
- **Native Linux packages** — Releases also include a Debian `.deb`, a Fedora
  `.rpm` and an Arch `.pkg.tar.zst` for x86-64. The Fedora package needs
  RPM Fusion Free for FFmpeg. Nightlies use package versions such as
  `0nightly.2026.12.29-1` so a stable release installs as an upgrade. The
  app keeps the dated build identifier shown by `whats4linux version`.
- **Windows x64** — Run `Whats4Linux-Setup-x64.exe` for a per-user install
  with a Start Menu shortcut and an uninstaller (Settings → Apps), or extract
  `Whats4Linux-Windows-x64.zip` into a folder and run `bin/Whats4Linux.exe`.
  Keep the whole extracted folder together (`bin`, `lib`, `libexec` and
  `share`): the executable finds its GTK runtime relative to `bin`. GTK and
  FFmpeg are included. The executables are unsigned. On Windows 11 ARM64 the
  x64 build runs under emulation.
- **macOS on Apple Silicon** — Coming soon.

Link your phone using the QR code. On Windows, configuration and chat
databases live under `%APPDATA%\whats4linux`. Windows uses native title bars and a
notification area icon. Click the icon to restore the window or right-click
for Show, Hide and Quit. Enable **Settings → General → Minimize to system
tray** to keep the app running when you close the window. The separate
tray helper and start-at-login option are Linux-only. Media playback depends on GTK's media
backend and codecs. Voice notes require FFmpeg with libopus, animated GIFs FFmpeg
with libx264 or libopenh264 (without it a GIF is sent as a picture).
Allow microphone access for recording and calls, and
camera access for video calls.

## Building from source

### Building on Windows

Install Windows Go (see `go.mod` for the minimum version) and MSYS2.
In the MSYS2 **UCRT64** shell, from the repository root, run

```bash
export PATH="$PATH:/c/Program Files/Go/bin"
pacman -S --needed mingw-w64-ucrt-x86_64-{gcc,pkgconf,gtk4,gobject-introspection,libjpeg-turbo,adwaita-icon-theme,gst-plugins-good,gst-libav,ffmpeg}
./scripts/build.sh
./build/bin/Whats4Linux/bin/Whats4Linux.exe --fake default
```

To also build the installer, install NSIS (`choco install nsis` or
`winget install NSIS.NSIS`) and run from a Windows PowerShell prompt:

```powershell
./scripts/build-installer.ps1
```

The result is `build/bin/Whats4Linux-Setup-x64.exe`; see
[`packaging/windows/README.md`](packaging/windows/README.md) for details.

### Building on macOS

**The macOS release is coming soon.** Automated macOS builds are paused.
Developers can still build locally on Apple Silicon.

From the repository root, with the Xcode Command Line Tools installed, run

```bash
brew install go pkgconf gtk4 gobject-introspection jpeg-turbo adwaita-icon-theme ffmpeg
./scripts/build.sh
open build/bin/Whats4Linux.app
```

The build writes a local ZIP alongside the ad-hoc signed app. The executable
links to your Homebrew installation. Configuration and chat databases live
under `~/Library/Application Support/whats4linux`. Use `./scripts/run.sh --fake default`
to build and open sample chats without an account.

### Building on Linux

To reproduce the AppImage, use a clean Debian forky amd64 container with
Go installed. Run `./scripts/install-linux-deps.sh` as root inside the
container, then `./scripts/build-appimage.sh` from the checkout. The
result is `build/bin/Whats4Linux-Linux-x86_64.AppImage`.

For a native build, install Go, `pkg-config` and the development packages for
**GTK 4.22 or newer** and **libjpeg**. The tray helper also needs GTK 3 and
Ayatana AppIndicator.

| Distribution | App | Tray helper |
| --- | --- | --- |
| Debian / Ubuntu | `libgtk-4-dev libjpeg-dev` | `libgtk-3-dev libayatana-appindicator3-dev` |
| Fedora | `gtk4-devel libjpeg-turbo-devel` | `gtk3-devel libayatana-appindicator-gtk3-devel` |
| Arch | `gtk4 libjpeg-turbo` | `gtk3 libayatana-appindicator` |

Check your GTK version with `pkg-config --modversion gtk4`. On distributions
with an older GTK, including Ubuntu 24.04 and Debian 13, use the AppImage.

The app uses libjpeg's DCT scaling to decode photos at display size. Video
calls need FFmpeg on `PATH`; voice calls do not. For outgoing video thumbnails
and very large non-JPEG image previews, FFmpeg needs the `fd` protocol. You can
still send those files without FFmpeg.

The first build compiles the gotk4 bindings and can take several minutes.

```bash
git clone https://github.com/lugvitc/whats4linux
cd whats4linux
./scripts/build.sh          # build/bin/whats4linux and the tray helper
./build/bin/whats4linux
```

To build just the app, run `go build -o whats4linux .`. The Linux tray icon
requires the `whats4linux_tray` helper alongside the binary.

For a white icon on a dark panel, quit the app completely and start it with
`WHATS4LINUX_TRAY_ICON=symbolic whats4linux`. This changes only the tray
icon. It does not follow the panel colour automatically. Start the app
without the variable to restore the standard colour icon.

### First launch and data migration

Scan the QR code from WhatsApp on your phone under **Linked devices → Link a device**.
Launching a second instance brings the open window to the front. Log out
from the ⋮ menu above the chat list. Logs go to stderr. Set `LOG_LEVEL=DEBUG`
or `"debug": true` in `settings.json` for more detail.

Data lives in `$XDG_CONFIG_HOME/whats4linux/` (`session.db`, `data.db`,
`app_settings.json`, `settings.json`, `custom.css`) and the cache in
`$XDG_CACHE_HOME/whats4linux/`. On its first start this version deletes the
old app's `messages.db`, `session.wa` and `app.db` (and their `-wal`/`-shm`
files), its image index (`idxdb`), its WebKit caches and the cached images
that the new database does not reference. Your settings files are kept.
Symlinks are never followed or removed.

## Demo chats and screenshots

Run these examples from the directory containing the binary. Replace
`./whats4linux` with the path to your executable or AppImage.

```bash
./whats4linux --theme dark                 # system | light | dark
./whats4linux --fake default               # demo data, no account needed
./whats4linux --fake live                  # demo data with typing, edits, history sync
./whats4linux --fake default --screenshot out.png --size 1280x800 \
    --select alice@s.whatsapp.net          # render one frame to a PNG
./whats4linux --help
```

Choose a scenario with `--fake`. Add `--screenshot` to save a PNG and
`--show` to open a particular view before the capture.

| Scenario | What opens |
| --- | --- |
| `default`, `empty`, `huge` | Sample chats, an empty account or a 5,000-message conversation |
| `login`, `login-timeout`, `offline` | Login and connection states |
| `live` | A simulation with typing, edits and history sync |
| `m3` | Group conversations with replies, mentions and reactions |
| `m4` | Photos, videos, voice notes and documents |
| `m5` | Groups, communities, channels and statuses |
| `m6`, `m6-call`, `m6-video-call` | Polls, contact cards, settings and a test call. The other two start with an incoming voice or video call. |
| `m6-group-call`, `m6-group-video-call` | The same with an incoming group call |
| `m6-voice-chat` | The same with an invitation to a voice chat |
| `m6-call-links` | `m6` with a chat full of call links: some work, some are declined, expired or full |

### Refresh the README screenshots

To regenerate the highlights and the [screenshot catalogue](README.md#screenshot-catalogue),
run these commands from the repository root on Linux with a graphical display.

```bash
./scripts/build.sh
./scripts/readme-screenshots.sh
```

The script uses the demo scenarios and GTK screenshot tests. It replaces the PNGs
in `.github/screenshots/` only after every capture succeeds. Review the images
before committing them. To use a virtual display with Xvfb and D-Bus, run

```bash
GDK_BACKEND=x11 dbus-run-session -- xvfb-run -a -s "-screen 0 1920x1200x24" ./scripts/readme-screenshots.sh
```

### Capture a single view

Each `capture_demo` line in [the script](scripts/readme-screenshots.sh) lists the filename,
scenario, theme, window size and optional arguments for one capture. For example,
to reproduce the main screenshot from the repository root, run

```bash
./build/bin/whats4linux --fake m3 --theme dark --select 120363025550030001@g.us \
  --size 1280x810 --screenshot group-chat.png
```

For the emoji picker, run the GTK screenshot test and use `m3-emoji-search-light.png`
from its output.

```bash
W4L_SHOTS_DIR="$(mktemp -d)" go test ./internal/ui/gtk/ -run '^TestEmojiShots$' -count=1 -v
```

Other `m5` views include `m5-info-group`, `m5-info-channel` and `m5-status-list`.
The `m6` scenarios support `poll-dialog`, `poll-votes`, `contact-share`, `call-devices`,
`call-active`, `settings`, `settings-general`, `settings-account`,
`settings-security`, `settings-privacy`, `settings-chats`,
`settings-notifications`, `settings-shortcuts`, `settings-help`,
`settings-logout`, `settings-advanced`, `settings-colors`,
`settings-search` and `settings-zoom-130`.

```bash
./whats4linux --fake m6 --theme dark --show poll-votes --screenshot votes.png
./whats4linux --fake m6-call --show call-devices --screenshot devices.png
```

## Linux desktop integration

Plasma and other Wayland desktops match the window to
`net.lugvitc.whats4linux.desktop`. The AppImage and standalone Linux builds
install a launcher under `$XDG_DATA_HOME/applications` and an icon under
`$XDG_DATA_HOME/icons/hicolor/512x512/apps` on first launch. If
`XDG_DATA_HOME` is unset or relative, both use `~/.local/share`.

Moving the executable updates the launcher the next time you open the app.
Custom launchers, edited icons and desktop caches are left alone. Native
packages provide their own launcher. Temporary builds, fake sessions and
screenshots skip installation. Set `WHATS4LINUX_NO_DESKTOP_INTEGRATION=1`
to disable automatic installation and updates.

### Notifications

New messages raise a desktop notification (GNotification) unless the chat is
muted or archived, the message is your own (sent from another device), it is
history being synced, the window is focused on that very chat, or
notifications are switched off (tray menu). Clicking it opens the chat.
Notifications appear without an installed `.desktop` file. When
`net.lugvitc.whats4linux.desktop` is not installed, the app talks to
`org.freedesktop.Notifications` directly (GLib's `freedesktop` backend), which
every notification daemon serves. Set `GNOTIFICATION_BACKEND` (`gtk`,
`portal`, `freedesktop`) to override.

## Chat features

- **Keep chats organized.** Pin a conversation, archive it or mute it for
  eight hours, a week or indefinitely. Scroll back to load older messages.
  When local history runs out, the app asks your linked phone for more.
- **Follow a conversation.** Use mentions, formatting, links, polls and
  reactions in chats. See typing indicators, edits, deletions and receipts
  as they arrive. A Connecting… banner indicates a lost connection.
- **Manage a group.** Open chat info to search members, see admins,
  set disappearing messages or leave. Admins can delete other members'
  messages for everyone. Contact info includes blocking and unblocking.
  Reporting chats is unsupported.
- **Discover channels.** Open Channels to search your followed channels.
  Choose **Explore channels** to browse by region and category or search
  the public directory. Open a result to preview its posts. Choose **Follow**
  to add it to your list or use the channel menu to unfollow. To start your
  own channel, choose **+** and then **Create channel**.
- **Read channel updates.** Click a channel name for the full follower
  count. Use the bell to mute a channel you follow. Choose **Select updates**
  from the channel menu to star, forward or download selected updates.
- **Manage your channel.** Open **Channel info** to change the name, photo
  or description. **Channel settings** lets you choose which reactions
  followers can send. Use **Share channel link** to copy the link, display
  a QR code or choose recipients. **Add to status** opens a draft for review.
- **Browse updates.** View text, photo and video updates in Status. Viewed
  updates stay grey after a restart. Status view receipts
  follow your read receipt setting.

### Forward several messages

Choose **Forward** on a message to select it, or open the chat menu and
choose **Select messages**. You can also start by dragging vertically in
the empty space beside a bubble, or by holding **Ctrl** (**⌘** on macOS)
while clicking a message.

Click to toggle individual messages. Drag across rows or **Shift-click**
to select a range. Drag from a checked row to clear a range. The bottom
bar also lets you star, download or delete selected messages.

Choose the **Forward** arrow, then search by name or phone number. Click
or drag across recipients and review their names before pressing **Send**.
Messages go in conversation order to up to five chats. If any message has
been forwarded many times, you can choose one chat. **Esc** closes the
picker and keeps the selection. Press **Esc** again to return to the chat.

### Work with a conversation

Open the ⋮ menu in a chat to mute notifications for a set time, change the
chat colour, add it to favourites or update a synced custom list. Chat
colours and favourite overrides stay on this device. **Close chat** keeps
your draft. In a group, **Add member** checks your permissions before
opening the contact picker.

**Export chat** saves the available local history as a text file without
media. **Clear chat** asks for confirmation and lets you keep starred
messages. It clears local history and cached attachments on this device.
Chat lock and app lock are unavailable in the desktop client.

Open a person's profile from a group to **Message** that person directly
or start a **Voice** or **Video** call on supported builds.

### Message an unsaved number

Open **New chat** and select the keypad in the top right. Enter the phone
number, including the country code for international numbers, and choose
**Start chat**. You can also paste a number into chat search and choose
**Chat with this number**. Opening the chat saves no contact and sends no message.

In a direct chat, the header shows **online** or **last seen** when WhatsApp
shares that information. Typing and recording take priority. **Contact info**
lists groups you have in common from the latest synced membership data.

### Create and manage a group

Choose **New chat → New group** or **⋮ → New group**. Select members, choose
**Next**, then enter a name and optionally choose a photo. Review **Group
permissions** before choosing **Create group**.

Open **Group info** by clicking the conversation title. When allowed, use the
pencil buttons to edit the group name or description, and the photo button
to change or remove its picture. Use **Add member** to select more contacts.

Admins can manage who edits group settings, sends messages and adds members
under **Group permissions**. Turn on **Approve new members** to review join
requests under **Pending members**. Use the menu beside a member to promote,
demote or remove them. **Invite via link** shows a QR code and a copyable link.
Resetting the link invalidates both the previous link and its QR code.

### Voice and video calls

Call from the header of a direct chat, or choose a contact, a number or a past
call in **Calls**. Calling back from a video call makes a video call.
The card below the chat list shows the other person's video and has the
buttons for the microphone, your camera and hanging up. Its arrow opens the
list of microphones and speakers.

Your camera turns on when you

- place a video call, once it connects,
- answer a call that rings as a video call, or
- choose **Turn camera on** during a call. In a voice call the other person
  is asked to switch to video first.

It never turns on because the other person switches to video: you see them,
and your camera stays off until you turn it on. While it is on, the card says
**Your camera is on**, also above Settings and other full pages.
**Turn camera off** or hanging up releases the camera.

You see what your camera shows in a corner of the other person's picture, or
as a tile of your own in a group call. It is mirrored for you only: the others
see you the right way round.

The list under the card's arrow also has your cameras if there is more than
one. **Open in window** shows the pictures of a video call in a window of their
own, which can fill the screen.

If no microphone works, the call goes on: you hear the others, and the card
says that they can't hear you. Plug one in and choose it from the list to be
heard. When the headset you chose is unplugged, the call goes on with the
system's microphone and speaker. Choose the headset again once it is back.

The card also says when the connection is weak, when no sound arrives, and who
is muted or has put the call on hold. If you miss a call, a notification tells
you. One from a single person offers to call back.

When somebody calls you during a call, they are shown above it and hear it ring
as usual. **End call & answer** takes their call, **Decline** turns it down.
Otherwise it keeps ringing, here and on your phone. In a group call the button
says **Leave & answer**, because the others go on without you. If the first call
only rings too, it says **Answer**, and the first call keeps ringing.

A group call that comes in during a call does not ring here. A notification
says **Answer on your phone**.

Whats4Linux takes the sound of your speakers out of what the microphone hears.
Start it with `W4L_ECHO_CANCEL=0` if your sound server does that already.

Video needs FFmpeg on `PATH`. Without it, or if the camera cannot be used, the
card says so and the call goes on. On Linux, `W4L_CAMERA_DEVICE=/dev/video2`
picks another camera. It is then the only one: the card has no list of cameras.

### Sharing your screen

Press **Share screen** in the card of a connected call. On Linux your desktop
asks what to show, a window or a whole screen; if it has no such dialog, and on
Windows, Whats4Linux asks before it shows the whole screen. In a voice call the
other person is asked to switch to video first. A group voice call has no
pictures, so nothing can be shared there.

The others see your screen in place of your camera, up to 1280×720. All the
while the card says **Others in the call can see your screen**, also above
Settings and other full pages. **Stop sharing your screen**, your desktop's own
control or hanging up ends it, and your camera is on again if it was before.

On Wayland this needs the desktop portal and the PipeWire plugin for GStreamer
(`gst-plugin-pipewire` on Arch Linux, `gstreamer1.0-pipewire` and
`gstreamer1.0-tools` on Debian and Ubuntu, `pipewire-gstreamer` on Fedora). The
AppImage uses the ones that are installed on your computer.

### Voice chats

Press **Voice chat** in the header of a group to start one. Nobody's phone
rings: the members see it in the group and join when they like. The card says
how many are in it. It stays open for an hour while you are alone.

When you leave and others are still in it, it goes on. The bar in the group's
chat brings you back, and so does **Voice chat** in the header. The bar goes
away when the voice chat is over. WhatsApp does not always tell: then it goes
away after an hour, or when you press **Join**.

When somebody else starts a voice chat, you get a notification without a
ringtone, or none in a muted group, and a bar in the group's chat. Press
**Join** on either of them. If WhatsApp does not let you in from here, the app
says so: join on your phone then, or ask somebody in the voice chat to invite
you.

### Group calls

A group call rings the people you choose. Press the camera button in the header
of a group, select them and press **Voice call** or **Video call**. A call can
ring up to 31 people. When a group call comes in, the card names the group and
who is calling.

During the call the card shows up to four people's pictures. The line below
them says who is in the call; click it to see everybody and who is still being
rung. If nobody else is left in a group call you placed or joined, it ends after
a minute. A voice chat and a call with a link stay open for an hour.

WhatsApp may let only your phone answer a group call. The app then says
**Answer on your phone** and does not ring. Otherwise your phone rings along
until you answer or decline here.

**Add people** on the card brings more people into a running call, also into
one between two. **Ring again** in the list of people calls somebody who did
not come. In a group call you can raise your hand, and in every call send a
reaction that the others see for a moment.

### Call links

Choose **Calls → New call link** for a link with which anybody can join a call.
Send it in a chat or copy it. Click a call link in a message, or **Join call**,
to see whose it is before you join. You choose whether your camera goes on.

Somebody in the call may have to let you in first: the card says
**Waiting to be let in**, and your microphone stays closed until then. If
others ask to join your call, the card shows who they are with **Let in** and
**Decline**.

### Reply to part of a message

Turn on **Settings → Chats → Reply to selection (experimental)**.
Select part of a message or caption, right-click and choose **Reply to selection**.
Click the quote to jump to the original. WhatsApp Web may display the entire
message even when you send an excerpt.

### Send a sticker

Open **Emoji → Stickers** to choose a static or animated WebP from your
history or from recent and favourite stickers synced by WhatsApp. Click the
star to update favourites on this desktop. To use a local WebP, choose
**+** and select **Send as sticker** in the preview.

### Join a community group

Open **Communities → View all** or pick the community in a group's header
or **Group info**. Under **Groups you can join**, choose a group to join
or request approval. Reopen a pending request to cancel it.

Open an invite in a chat or choose **Join via link** under **New chat** or
**Communities** to paste a link or code. Preview the group before confirming.
The chat opens once membership is confirmed.

## Settings

Open Settings from the ⋮ menu above the chat list, with `Alt+S` or with
`Ctrl+,`. Changes take effect immediately unless a restart is indicated.
On Linux, settings are stored in `$XDG_CONFIG_HOME/whats4linux/app_settings.json`.
If a change cannot be saved, the switch reverts and the app shows an error.

Choose the profile picture at the bottom of the sidebar or the profile
card in Settings to change your name, About or profile photo. You can
preview a new picture before saving, remove the current one or copy your
phone number. Manage reserved usernames on your phone.

- **General** includes language, font size, start at login, close to tray,
  theme and [renderer](#rendering-and-memory). Change text size with
  `Ctrl++` and `Ctrl+-`, reset with `Ctrl+0` and switch themes with
  `Ctrl+Shift+D`. Until you choose a language, the app uses the one of your
  system if it is translated. Restart to apply language or renderer
  changes. The `GSK_RENDERER` environment variable
  overrides the saved renderer.
- **Account** lets you turn on notifications when a contact's security code changes.
- **Privacy** controls who can see your last seen, online status, profile
  picture and About, who can add you to groups and whether to silence
  unknown callers. You can also manage read receipts, unblock contacts,
  block unknown account messages and set a timer for new chats. The
  linked device can show your Status audience. Use your phone to edit
  it, change individual exceptions or check the current default timer.
- **Chats** controls Enter to send, emoji replacement, [partial replies](#reply-to-part-of-a-message)
  and link previews. The app saves the link preview setting but does not
  generate outgoing previews. Spell checking is unavailable.
- **Notifications** controls message, reaction, status reaction and call
  alerts, previews and sounds. Choose the **Call ringtone** and the
  **Message sound** from the list, or pick **Your own file**: a WAV, OGG,
  Opus, MP3, FLAC, M4A or AAC file of up to 10 MB, which the app copies to
  `~/.config/whats4linux/sounds`. A message plays its first 10 seconds. If
  the file can't be played, you hear the classic sound. Disable previews to
  display “New message” in place of the text. GNOME's Do Not Disturb also
  silences sounds. Other desktops may hide banners while sounds still play.
- **Advanced** includes theme colours, custom CSS and **Reload customizations**.
  **Re-initialize connection** disconnects and reconnects without deleting data.
- Settings also provides **Keyboard shortcuts**, **Help** and **Log out**.

**Start at login** writes the XDG autostart entry
`$XDG_CONFIG_HOME/autostart/net.lugvitc.whats4linux.desktop` (default
`~/.config/autostart/`), marked with `X-Whats4Linux-Autostart=true`.
Switching it off removes only that file. An entry with the same name that
the app did not write is left alone and the switch reports an error.
Its `Exec` line is the running binary (or `$APPIMAGE` for the AppImage,
`flatpak run net.lugvitc.whats4linux` inside Flatpak), quoted per the
Desktop Entry spec. Temporary binaries (`go run`, anything under `$TMPDIR`
or `/tmp`) are refused, since they are gone at the next login. Inside
Flatpak the entry is written to the sandbox's config directory, which the
desktop does not read. Start at login does not work there yet (it needs
the Background portal).

**Custom CSS** (Settings → Advanced) is a GTK stylesheet applied on top of
the app's own, saved in `$XDG_CONFIG_HOME/whats4linux/custom.css` (at most
1 MiB). `@import` and `url()` pointing at files or the network are refused
(only `data:` URLs are allowed), because GTK would read them while it
parses, on the UI thread. A stylesheet that fails to parse keeps the
previous one in effect and shows the error. If a stylesheet makes the
window unusable, start once with

```bash
WHATS4LINUX_SAFE_CSS=1 whats4linux
```

(also `true`, `yes`, `on`) to start without it, then fix or revert it in
Settings → Advanced, or delete `custom.css`.

## Rendering and memory

If scrolling stutters or uses a lot of CPU, try the GL renderer.

```bash
GSK_RENDERER=gl whats4linux
```

With **Auto**, Whats4Linux picks Cairo (software rendering) when every monitor
uses scale 1, each is at most 1920×1200 and the window fits those dimensions.
It picks GL for larger windows or HiDPI displays. Setting `GSK_RENDERER`
overrides Auto. An empty value leaves the choice to GTK.

The measurements below are from two runs with a fake chat open at 1280×800
on GTK 4.24, Wayland and NVIDIA hardware after 30 seconds idle. Memory use
varies with hardware, drivers and chat contents.

| `GSK_RENDERER` | RSS | PSS |
|---|---|---|
| empty (GTK chose Vulkan) | 323 / 325 MB | 203 / 206 MB |
| `vulkan` | 324 / 320 MB | 204 / 201 MB |
| `gl` (Auto on HiDPI or large screens) | 363 / 359 MB | 194 / 190 MB |
| `ngl` (alias of `gl` since GTK 4.18) | 428 / 368 MB | 259 / 198 MB |
| `cairo` (Auto on scale-1 screens) | **148 / 146 MB** | **113 / 111 MB** |

The open chat used 0.01–0.02 seconds of CPU time per five seconds at idle.
The QR page used zero. To measure scrolling, the test moved through a
5,000-message fake chat for five seconds at 20 pixels per frame on a
144 Hz monitor at 1280×800 and scale 1.

| `GSK_RENDERER` | CPU for 5 s of scrolling | frames drawn |
|---|---|---|
| `cairo` (Auto on scale-1 screens) | 4.8–5.1 s (one core busy) | 627–669 |
| `vulkan` | 2.0–2.2 s | 480–658 |
| `gl` | 1.0 s | 670 |

Run the scrolling benchmark with your choice of renderer.

```bash
W4L_SCROLL_BENCH=1 GSK_RENDERER=gl go test ./internal/ui/gtk/ -run TestScrollBench -v
```

When the app expects Cairo at startup, it sets `GDK_DISABLE=gl,vulkan`
during GTK initialization to avoid loading GPU drivers for media playback.
It preserves any user override and removes its own setting before launching
other programs. Auto remembers its last choice in
`$XDG_CACHE_HOME/whats4linux/renderer_hint`. If you switch from a smaller
screen to a HiDPI display, Auto may need a second launch to switch to GL.

Cairo's CPU cost grows with pixel count. A scale of 2 quadruples the pixels.
On a scale-1 screen, GL or Vulkan can also improve scrolling at the cost
of roughly 150–200 MB more resident memory in these measurements.

## Architecture

```mermaid
flowchart LR
    UI["GTK 4 UI (Go, gotk4)"] -->|typed events / calls| Go[Native Go Backend]
    Go -->|Multi-Device Protocol| WA[WhatsApp Servers]
    Go --> DB["(SQLite)"]
    Go --> Media[Media Cache]
```

The UI and the backend run in one process. The backend publishes typed
events (new message, edit, delete, typing, receipts, chat changes). The UI
applies them on the GTK main thread and never does network or database I/O
there.

## Development and verification

```bash
go vet ./...
go test -race ./...                 # GTK display tests are skipped under -race
go test ./internal/ui/gtk/          # GTK display tests (need a Wayland/X11 display)
```

- GTK display tests open real windows and skip without a display. They are
  excluded from `-race` builds because gotk4's object map trips the race
  detector's pointer checks.
- `W4L_SHOTS_DIR=<dir> go test ./internal/ui/gtk/ -run TestSidebarShots`
  writes a screenshot gallery of interactive states (menus, mention popup).
- `--css-dev <dir>` loads the CSS from a directory and live-reloads it.

## Running builds and releases

Maintainers can use **Run workflow** on either Actions page.

- [Build](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml)
  lets you choose a branch and build for Linux, Windows or both. Download the
  packages from the run's Artifacts section while signed in to GitHub.
  Pull requests and pushes to `master` also run the checks.
- **Nix** — Pull requests, pushes to `master` and manual Linux or all-platform
  builds evaluate the flake for x86-64 and ARM64 Linux. On x86-64,
  `nix flake check` builds the app and tray, runs the Go tests and checks
  the installed version. Use `nix build` for the default package.
- [Release](https://github.com/lugvitc/whats4linux/actions/workflows/release.yaml)
  builds Linux and Windows packages from the selected ref. Leave the tag as
  `nightly` to refresh the rolling prerelease, or enter a new tag such as
  `v1.2.3` for a stable release or `v1.2.3-rc.1` for a prerelease.
  Select **Dry run** to test packaging and checksums without publishing
  or moving any tags.

### Fedora COPR

After the Release workflow publishes a stable tag such as `v0.1.0`, it
asks [celestix/whats4linux](https://copr.fedorainfracloud.org/coprs/celestix/whats4linux/)
to rebuild the source RPM for Fedora 45 x86_64. The repository stays empty
until the first successful build. Nightlies, prereleases, dry runs and
ordinary pushes do not submit builds.

The Actions secret `COPR_RELEASE_WEBHOOK` holds the project's custom
webhook URL. Keep personal COPR credentials local. The webhook receives
only the tag and SHA-256 checksum. COPR fetches the source RPM from the
published GitHub release and checks it before building. Check the
[COPR build log](https://copr.fedorainfracloud.org/coprs/celestix/whats4linux/builds/)
for the result. If submission fails, rerun the failed Actions job.

COPR stores its own copy of the source script. After changing
`packaging/fedora/copr-source.sh`, a project maintainer can sync it with
the following command.

```bash
copr-cli edit-package-custom celestix/whats4linux --name whats4linux \
  --script packaging/fedora/copr-source.sh --script-chroot fedora-45-x86_64 \
  --script-builddeps 'bash curl cpio rpm coreutils' --script-resultdir sources \
  --webhook-rebuild on
```
