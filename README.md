<img width="1100" height="560" alt="gh-poster-chatscreen" src="https://github.com/user-attachments/assets/b9088f8b-b462-4aa5-b7a1-68cf03ad4211" />

![Downloads](https://img.shields.io/github/downloads/lugvitc/whats4linux/total?style=flat-square) ![Contributors](https://img.shields.io/github/contributors/lugvitc/whats4linux?color=dark-green&style=flat-square) ![Issues](https://img.shields.io/github/issues/lugvitc/whats4linux?style=flat-square) ![License](https://img.shields.io/badge/License-AGPL%20v3-blue.svg) [![CI](https://github.com/lugvitc/whats4linux/actions/workflows/format.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/format.yaml) [![Release](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml)


**Whats4Linux** is an unofficial WhatsApp client for Linux with a **native Go backend** and a **native GTK 4 UI**.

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
- Older history is paged in while scrolling; when local history runs out
  the app asks the linked phone for more
- Desktop notifications and a tray icon
- A "Connecting…" banner while the connection is down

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

Prerequisites:

- Go and `pkg-config`;
- the GTK 4 development files (`gtk4`; Debian/Ubuntu `libgtk-4-dev`, Fedora
  `gtk4-devel`, Arch `gtk4`) for the app;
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
`login-timeout`, `offline`, `live`.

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
| `` (empty: GTK's own choice, vulkan here) | 323 / 325 MB | 203 / 206 MB |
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
- Before a release, follow the manual checklist with a real account:
  [`docs/verification/m2-checklist.md`](docs/verification/m2-checklist.md).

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
