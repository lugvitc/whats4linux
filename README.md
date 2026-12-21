<img width="1100" height="560" alt="gh-poster-chatscreen" src="https://github.com/user-attachments/assets/b9088f8b-b462-4aa5-b7a1-68cf03ad4211" />

![Downloads](https://img.shields.io/github/downloads/lugvitc/whats4linux/total?style=flat-square) ![Contributors](https://img.shields.io/github/contributors/lugvitc/whats4linux?color=dark-green&style=flat-square) ![Issues](https://img.shields.io/github/issues/lugvitc/whats4linux?style=flat-square) ![License](https://img.shields.io/badge/License-AGPL%20v3-blue.svg) [![CI](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml) [![Release](https://github.com/lugvitc/whats4linux/actions/workflows/release.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/release.yaml)


**Whats4Linux** is an unofficial WhatsApp client for Linux, Windows and macOS with a **native Go backend** and a **native GTK 4 UI**.

It is **not a wrapper around WhatsApp Web**.
Instead, it directly connects to WhatsApp using the official multi-device protocol via [`whatsmeow`](https://github.com/tulir/whatsmeow).

The goal of Whats4Linux is to provide a **fast, efficient, Linux-first desktop client** without Electron, Chromium, a web view or browser automation.

---

## ✨ Key Highlights

- Uses **WhatsApp’s real multi-device APIs**
- Native **Go backend** for networking, crypto, and storage
- Native **GTK 4** widgets (via [gotk4](https://github.com/diamondburned/gotk4)), no HTML or JavaScript
- No Electron, no Node.js, no Chromium, no WebKit
- **Linux-first** in spirit.

---

## 🧠 Architecture

```mermaid
flowchart LR
    UI["GTK 4 UI (Go, gotk4)"] -->|typed events / calls| Go[Native Go Backend]
    Go -->|Multi-Device Protocol| WA[WhatsApp Servers]
    Go --> DB["(SQLite)"]
    Go --> Media[Media Cache]
```

The UI and the backend run in one process. The backend publishes typed
events (new message, edit, delete, typing, receipts, chat changes); the UI
applies them on the GTK main thread and never does network or database I/O
there.

---

## 🚀 Features

The GTK rewrite is in progress. Working today (milestone 2):

- QR login, logout from the header menu, a fresh QR after logging out
- Chat list with live updates: pin, archive (with the archived list), mute
  for 8 hours, 1 week or always, unread counts
- Text chats (one-to-one and groups) with WhatsApp formatting, links and
  @mentions (with autocomplete), live edits and deletions, typing
  indicators, delivery and read ticks, read receipts
- Enable **Settings → Chats → Reply to selection (experimental)** to quote
  part of a message or caption. Select text, right-click and choose **Reply to selection**.
  Whats4Linux shows the excerpt and lets you click it to jump to the original.
  WhatsApp Web may show the full message even when you send only an excerpt.
- Open **Emoji → Stickers** to send a static or animated WebP from chat
  history or from the recent and favorite stickers synced by WhatsApp.
  Click a star to change favorites on this desktop. To send a local WebP,
  choose **+** and select **Send as sticker** in the preview.
- Older history is paged in while scrolling; when local history runs out
  the app asks the linked phone for more
- Desktop notifications where supported, plus a tray icon on Linux and Windows
- A "Connecting…" banner while the connection is down

Chat info and groups (milestone 5):

- Chat info panel (header ⓘ or the chat name): contact About, phone and
  business badge; group subject, description, "created by" line and
  members (admins first, searchable); mute and disappearing messages;
  media, links and docs by month; block/unblock (with a banner), exit
  group, and a notice that reporting chats is not supported
- Group admins can delete other members' messages for everyone; removal,
  leaving and block changes from the phone show up live
- Communities shows announcements and recent groups. Choose **View all** to
  browse a community alongside the current chat, or open it from a group's
  header or **Group info**. Select a group under **Groups you can join**
  to join or request approval. Reopen a pending request to cancel it.
- Open a WhatsApp invite in a chat or choose **Join via link** under
  **New chat** or **Communities** to paste a link or code. Preview the
  group before confirming. Chats open only after membership is confirmed.
 - Channels tab and Status tab with a story viewer (text, images, video, keyboard);
   viewed statuses stay grey across restarts and their "seen" receipts
   follow the read-receipt setting

Calls (1:1 only; group calls are not supported yet):

- Voice calls with mute and audio device selection, plus two-way video
  calls: the local camera is captured and encoded to H.264 with FFmpeg
  (`libx264`) and sent through the call, while inbound H.264 is decoded with
  FFmpeg for display. On Linux the first V4L2 capture node is used (override
  with `W4L_CAMERA_DEVICE=/dev/videoN`). If the camera cannot be opened, the
  call continues with inbound video only. Inbound call video needs `ffmpeg` on
  `PATH`; without it the video pane stays on "Starting video…". An inbound
  audio→video upgrade is accepted automatically and enables the local camera
  so both sides exchange video.

Media, settings and the other features of the previous web-based UI follow
in later milestones.

### Privacy & Security
- Uses WhatsApp’s official encryption via whatsmeow
- No telemetry
- No analytics
- All data stored locally

---

## 📦 Building and running

> ⚠️ Project is under active development

### Download a desktop build

The [nightly release](https://github.com/lugvitc/whats4linux/releases/tag/nightly)
gets a new build every day at **02:00 UTC** after all three platforms pass
their checks. [Versioned releases](https://github.com/lugvitc/whats4linux/releases)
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
- **Windows x64** — Extract `Whats4Linux-Windows-x64.zip` into a folder and
  run `bin/Whats4Linux.exe`. Keep `bin`, `lib` and `share` together. GTK
  and FFmpeg are included. The executable is unsigned.
- **macOS on Apple Silicon** — Install the runtime with
  `brew install gtk4 gobject-introspection jpeg-turbo adwaita-icon-theme`
  under `/opt/homebrew`. Extract `Whats4Linux-macOS-arm64.zip` and move
  `Whats4Linux.app` to Applications. The app is ad-hoc signed without
  notarization. If your Homebrew prefix differs, build locally.

Link your phone using the QR code. Configuration and chat databases live
under `%APPDATA%\whats4linux` on Windows and
`~/Library/Application Support/whats4linux` on macOS. Windows uses native title bars and a
notification area icon. Click the icon to restore the window or right-click
for Show, Hide and Quit. Enable **Settings → General → Minimize to system
tray** to keep the app running when you close the window. The separate
tray helper and start-at-login option are Linux-only. Media playback depends on GTK's media
backend and codecs. Voice notes require FFmpeg with libopus. On macOS use
`brew install ffmpeg`. Allow microphone access for recording and calls.

### Running builds and releases

Maintainers can use **Run workflow** on either Actions page.

- [Build](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml)
  lets you choose a branch and one platform or all three. Download the
  packages from the run's Artifacts section while signed in to GitHub.
  Pull requests and pushes to `master` also run the checks.
- [Release](https://github.com/lugvitc/whats4linux/actions/workflows/release.yaml)
  builds all three platforms from the selected ref. Leave the tag as
  `nightly` to refresh the rolling prerelease, or enter a new tag such as
  `v1.2.3` for a stable release or `v1.2.3-rc.1` for a prerelease.
  Select **Dry run** to test packaging and checksums without publishing
  or moving any tags.

### Building from source

#### Building on Windows

Install Windows Go (see `go.mod` for the minimum version) and MSYS2.
In the MSYS2 **UCRT64** shell, from the repository root, run

```bash
export PATH="$PATH:/c/Program Files/Go/bin"
pacman -S --needed mingw-w64-ucrt-x86_64-{gcc,pkgconf,gtk4,gobject-introspection,libjpeg-turbo,adwaita-icon-theme,gst-plugins-good,gst-libav,ffmpeg}
./scripts/build.sh
./build/bin/Whats4Linux/bin/Whats4Linux.exe --fake default
```

#### Building on macOS

From the repository root, with the Xcode Command Line Tools installed, run

```bash
brew install go pkgconf gtk4 gobject-introspection jpeg-turbo adwaita-icon-theme
./scripts/build.sh
open build/bin/Whats4Linux.app
```

The build also writes a ZIP alongside the app. The bundled executable
links to your Homebrew installation. Use `./scripts/run.sh --fake default`
on either platform to build and open sample chats without an account.

#### Building on Linux

To reproduce the AppImage, use a clean Debian forky amd64 container with
Go installed. Run `./scripts/install-linux-deps.sh` as root inside the
container, then `./scripts/build-appimage.sh` from the checkout. The
result is `build/bin/Whats4Linux-Linux-x86_64.AppImage`.

For a native build, install the following prerequisites.

- Go and `pkg-config`;
- the GTK 4 development files, **GTK 4.22 or newer** (`gtk4`; Debian/Ubuntu
  `libgtk-4-dev`, Fedora `gtk4-devel`, Arch `gtk4`) for the app. Distributions
  that ship GTK 4.22: Arch, Fedora 44+, Ubuntu 26.04+. Ubuntu 24.04 and
  Debian 13 users can use the AppImage with its bundled GTK.
- the libjpeg(-turbo) development files (`libjpeg`; Debian/Ubuntu
  `libjpeg-dev`, Fedora `libjpeg-turbo-devel`, Arch `libjpeg-turbo`): photos
  are decoded at display size with libjpeg's DCT scaling (GTK already links
  the library at run time);
- FFmpeg on `PATH`: required for call video (H.264 decoding and local camera
  encoding via `libx264`) and optional for outgoing video thumbnails and very
  large non-JPEG image previews (those need the `fd` protocol). Voice calls
  work without FFmpeg.
- the GTK 3 and Ayatana AppIndicator development files for the tray helper
  (`whats4linux_tray`): Debian/Ubuntu `libgtk-3-dev libayatana-appindicator3-dev`,
  Fedora `gtk3-devel libayatana-appindicator-gtk3-devel`, Arch `gtk3
  libayatana-appindicator`. Without them `./scripts/build.sh` cannot build
  the helper (the app itself still builds with `go build`).

The first build compiles the gotk4 bindings and takes several minutes.

```bash
git clone https://github.com/lugvitc/whats4linux
cd whats4linux
./scripts/build.sh          # build/bin/whats4linux and the tray helper
./build/bin/whats4linux
```

(`go build -o whats4linux .` builds the app alone; without the
`whats4linux_tray` helper next to the binary there is no tray icon.)

The app starts on the QR page; scan the code from WhatsApp on your phone
(Linked devices → Link a device). It runs as a single instance: starting it
again brings the open window to the front. Log out from the ⋮ menu above
the chat list. Logs go to stderr; set `LOG_LEVEL=DEBUG` (or `"debug": true`
in `settings.json`) for more detail.

Data lives in `$XDG_CONFIG_HOME/whats4linux/` (`session.db`, `data.db`,
`app_settings.json`, `settings.json`, `custom.css`) and the cache in
`$XDG_CACHE_HOME/whats4linux/`. On its first start this version deletes the
old app's `messages.db`, `session.wa` and `app.db` (and their `-wal`/`-shm`
files), its image index (`idxdb`), its WebKit caches and the cached images
that the new database does not reference; your settings files are kept.
Symlinks are never followed or removed.

Useful flags:

```bash
./whats4linux --theme dark                 # system | light | dark
./whats4linux --fake default               # demo data, no account needed
./whats4linux --fake live                  # demo data with typing, edits, history sync
./whats4linux --fake default --screenshot out.png --size 1280x800 \
    --select alice@s.whatsapp.net          # render one frame to a PNG
./whats4linux --help
```

Fake scenarios: `default`, `empty`, `huge` (a 5,000-message chat), `login`,
`login-timeout`, `offline`, `live`, `m5` (groups, communities, channels and
statuses; `--show m5-info-group`, `m5-community-home`, `m5-status-list`, …
render the milestone 5 screens).

Milestone 6 scenarios: `m6` (a group with polls and contact cards, a direct
chat to call, shareable contacts and non-default settings) and `m6-call`
(`m6` with an incoming call ringing at start). With `--screenshot`,
`--show <state>` drives the UI to a registered state first; the M6 states
are `poll-dialog`, `poll-votes`, `contact-share`, `call-devices`,
`call-active`, `settings`, `settings-general`, `settings-account`,
`settings-security`, `settings-privacy`, `settings-chats`,
`settings-notifications`, `settings-shortcuts`, `settings-help`,
`settings-logout`, `settings-advanced`, `settings-colors` and
`settings-zoom-130`:

```bash
./whats4linux --fake m6 --theme dark --show poll-votes --screenshot votes.png
./whats4linux --fake m6-call --show call-devices --screenshot devices.png
```

### Desktop integration

The application ID is `net.lugvitc.whats4linux`. The AppImage ships
`net.lugvitc.whats4linux.desktop` and the icon `net.lugvitc.whats4linux`
(`packaging/AppImage/AppDir`); installing that desktop file lets the desktop
match the window to it (Wayland app ID).

### Notifications

New messages raise a desktop notification (GNotification) unless the chat is
muted or archived, the message is your own (sent from another device), it is
history being synced, the window is focused on that very chat, or
notifications are switched off (tray menu). Clicking it opens the chat.
Notifications appear without an installed `.desktop` file: when
`net.lugvitc.whats4linux.desktop` is not installed, the app talks to
`org.freedesktop.Notifications` directly (GLib's `freedesktop` backend), which
every notification daemon serves. Set `GNOTIFICATION_BACKEND` (`gtk`,
`portal`, `freedesktop`) to override.

### Settings

Open Settings from the ⋮ menu above the chat list, or with Alt+S or
Ctrl+,. Every switch acts at once (no Save button) and is stored in
`$XDG_CONFIG_HOME/whats4linux/app_settings.json`; a change that cannot be
saved (offline, a read-only config directory) flips back with a toast and
leaves the file untouched.

- **General:** language (only languages with a translation are listed:
  English for now), font size (also Ctrl++, Ctrl+- and Ctrl+0), start at
  login, close to tray, theme (also Ctrl+Shift+D), and the **renderer**
  (Auto, Cairo, GL, Vulkan; see "Rendering and memory"). The renderer and
  the language apply after a restart; a `GSK_RENDERER` set in the
  environment always wins over the saved renderer.
- **Account:** security-code notifications (a notification when a
  contact's security code changes).
- **Privacy:** read receipts and "Block unknown account messages" are
  WhatsApp account settings: they need a connection, are sent to WhatsApp
  and stay in sync with changes made on the phone.
- **Chats:** Enter is send, replace text smileys with emojis, disable link
  previews. This app never generates previews for links it sends, so that
  switch is only stored. Spell checking is not offered: GTK 4's spell
  checker (libspelling) needs a GtkSourceView composer, which this app
  does not use.
- **Notifications:** message, reaction, status-reaction and call
  notifications, previews (off: the notification says "New message"
  without the sender's text), incoming, outgoing and call sounds. Sounds
  stay silent while GNOME's do-not-disturb is on; other desktops have no
  common do-not-disturb API, so their notification daemon hides the
  banners but the sound still plays.
- **Advanced:** theme colours, a custom stylesheet, "Reload
  customizations" and "Re-initialize connection" (disconnects and connects
  again; nothing is deleted).
- **Keyboard shortcuts, Help, Log out.**

**Start at login** writes the XDG autostart entry
`$XDG_CONFIG_HOME/autostart/net.lugvitc.whats4linux.desktop` (default
`~/.config/autostart/`), marked with `X-Whats4Linux-Autostart=true`.
Switching it off removes only that file; an entry with the same name that
the app did not write is left alone and the switch reports an error.
Its `Exec` line is the running binary (or `$APPIMAGE` for the AppImage,
`flatpak run net.lugvitc.whats4linux` inside Flatpak), quoted per the
Desktop Entry spec. Temporary binaries (`go run`, anything under `$TMPDIR`
or `/tmp`) are refused, since they are gone at the next login. Inside
Flatpak the entry is written to the sandbox's config directory, which the
desktop does not read: start at login does not work there yet (it needs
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

### Rendering and memory

If scrolling stutters or uses a lot of CPU, start the app with the GL
renderer first:

```bash
GSK_RENDERER=gl whats4linux
```

When `GSK_RENDERER` is unset the app picks a renderer itself (**Auto**): GTK's
Cairo (software) renderer when every monitor is at scale 1 and no larger
than 1920×1200 (and the window fits that too), GL otherwise (HiDPI or large
screens). Cairo draws this UI identically and needs less than half the
memory of the GPU renderers, but its CPU cost grows with the pixel count.
`GSK_RENDERER`, when set (even empty, which means GTK's own choice), always
wins. Idle resident memory of the app with a chat open (fake mode,
1280x800, 30 s idle, GTK 4.24, Wayland, NVIDIA; two runs):

| `GSK_RENDERER` | RSS | PSS |
|---|---|---|
| empty (GTK's own choice: vulkan here) | 323 / 325 MB | 203 / 206 MB |
| `vulkan` | 324 / 320 MB | 204 / 201 MB |
| `gl` (Auto on HiDPI or large screens) | 363 / 359 MB | 194 / 190 MB |
| `ngl` (alias of `gl` since GTK 4.18) | 428 / 368 MB | 259 / 198 MB |
| `cairo` (Auto on scale-1 screens) | **148 / 146 MB** | **113 / 111 MB** |

Idle, every renderer costs next to no CPU (0.01–0.02 s per 5 s on an open
chat; 0 s on the QR page). Redrawing is where Cairo pays: scrolling the
5,000-message fake chat for 5 s (20 px per frame, 1280x800, scale 1, 144 Hz
monitor) took

| `GSK_RENDERER` | CPU for 5 s of scrolling | frames drawn |
|---|---|---|
| `cairo` (Auto on scale-1 screens) | 4.8–5.1 s (one core busy) | 627–669 |
| `vulkan` | 2.0–2.2 s | 480–658 |
| `gl` | 1.0 s | 670 |

(`W4L_SCROLL_BENCH=1 GSK_RENDERER=<renderer> go test ./internal/ui/gtk/ -run TestScrollBench -v`.)

When Cairo draws the window, playing media (GIFs, voice notes, videos)
would still make GTK load the GL or Vulkan drivers, though Cairo gains
nothing from them. So when the renderer is known to be Cairo before GTK
starts (`GSK_RENDERER=cairo`, the Cairo preference, or Auto that picked
Cairo the last time; the pick is remembered in
`$XDG_CACHE_HOME/whats4linux/renderer_hint`) the app starts GTK with
`GDK_DISABLE=gl,vulkan`. It is unset again once GTK has started, so
programs the app launches do not inherit it, and a `GDK_DISABLE` you set
yourself is left alone. If Auto picked Cairo last time but the screens now
call for GL, that run stays on Cairo and the next start uses GL.
Cairo's cost grows with the number of pixels, so on a HiDPI screen (scale 2:
four times the pixels) or a large window it would drop frames while
scrolling; that is why Auto uses GL there. On a scale-1 screen, for smoother
scrolling at the price of roughly 150–200 MB more memory, run with
`GSK_RENDERER=gl` (or `vulkan`).

---

## 🧪 Development and verification

```bash
go vet ./...
go test -race ./...                 # GTK display tests are skipped under -race
go test ./internal/ui/gtk/          # GTK display tests (need a Wayland/X11 display)
```

- GTK display tests open real windows and skip without a display; they are
  excluded from `-race` builds because gotk4's object map trips the race
  detector's pointer checks.
- `W4L_SHOTS_DIR=<dir> go test ./internal/ui/gtk/ -run TestSidebarShots`
  writes a screenshot gallery of interactive states (menus, mention popup).
- `--css-dev <dir>` loads the CSS from a directory and live-reloads it.

---

## Contributing

Contributions are what make the open source community such an amazing place to be learn, inspire, and create. Any contributions you make are **greatly appreciated**.
* If you have suggestions for adding or removing features, feel free to [open an issue](https://github.com/lugvitc/whats4linux/issues/new) to discuss it, or directly create a pull request after you edit the *README.md* file with necessary changes.
* Please make sure you check your spelling and grammar.
* Create individual PR for each suggestion.

---

### Creating A Pull Request

1. Fork the Project
2. Create your Feature Branch (`git checkout -b feature/AmazingFeature`)
3. Commit your Changes (`git commit -m 'Add some AmazingFeature'`)
4. Push to the Branch (`git push origin feature/AmazingFeature`)
5. Open a Pull Request
---

## ⚠️ Disclaimer

Whats4Linux is an **unofficial WhatsApp client** and is **not affiliated with, endorsed by, or connected to WhatsApp or Meta** in any way.

Use at your own risk.

---

## 📜 License

![License: AGPL v3](https://img.shields.io/badge/License-AGPL%20v3-blue.svg)

This project is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**.

You are free to:
- Use the software
- Study and modify the source code
- Redistribute copies
- Distribute modified versions

Under the condition that:
- Any network-deployed modifications must also be released under the same license.

See the `LICENSE` file for full details.

---

## ❤️ Philosophy

> Build native where it matters.  
> Keep the UI lightweight.  
> Respect Linux and its users.

Whats4Linux exists to provide a performant, efficient, and Linux-focused WhatsApp experience without unnecessary abstractions or heavy runtimes.
Your feedback and contributions are highly appreciated!
