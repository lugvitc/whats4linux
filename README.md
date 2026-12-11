<img width="1100" height="560" alt="gh-poster-chatscreen" src="https://github.com/user-attachments/assets/b9088f8b-b462-4aa5-b7a1-68cf03ad4211" />

![Downloads](https://img.shields.io/github/downloads/lugvitc/whats4linux/total?style=flat-square) ![Contributors](https://img.shields.io/github/contributors/lugvitc/whats4linux?color=dark-green&style=flat-square) ![Issues](https://img.shields.io/github/issues/lugvitc/whats4linux?style=flat-square) ![License](https://img.shields.io/badge/License-AGPL%20v3-blue.svg) [![CI](https://github.com/lugvitc/whats4linux/actions/workflows/format.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/format.yaml) [![Release](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml/badge.svg)](https://github.com/lugvitc/whats4linux/actions/workflows/build.yaml)


**Whats4Linux** is an unofficial WhatsApp client for Linux with a **native Go backend** and a **lightweight WebKit-based UI**.

It is **not a wrapper around WhatsApp Web**.  
Instead, it directly connects to WhatsApp using the official multi-device protocol via [`whatsmeow`](https://github.com/tulir/whatsmeow).

The goal of Whats4Linux is to provide a **fast, efficient, Linux-first desktop client** without Electron, Chromium, or browser automation.

---

## ✨ Key Highlights

- Uses **WhatsApp’s real multi-device APIs**
- Native **Go backend** for networking, crypto, and storage
- Lightweight UI rendered using **WebKitGTK (via Wails)**
- No Electron, no Node.js, no Chromium
- **Linux-first** in spirit, cross-platform by design.

---

## 🧠 Architecture

Whats4Linux follows a **native-backed, web-rendered** architecture:

```mermaid
flowchart LR
    UI["Web UI (WebKitGTK)"] -->|Wails RPC| Go[Native Go Backend]
    Go -->|Multi-Device Protocol| WA[WhatsApp Servers]
    Go --> DB["(SQLite)"]
    Go --> Media[Media Cache]

```

### What is native?
- WhatsApp protocol implementation
- Encryption & crypto
- Message sync & pagination
- Database access
- Media handling
- IPC between frontend and backend

### What is not native?
- UI widgets (HTML/CSS instead of GTK/Qt)

---

## 🚀 Features

### Messaging
- One-to-one chats
- Group chats
- Initial history sync on pairing. When scrolling past locally stored messages, the app requests older history from the linked phone if available.

### Media & Storage
- Linux-native media cache
- SQLite-backed message storage
- Optimized database configuration for chat workloads

### Performance
- Lower memory usage than Electron clients
- No Chromium overhead
- Minimal JS ↔ Go IPC
- Tuned SQLite queries and cache sizes

### Privacy & Security
- Uses WhatsApp’s official encryption via whatsmeow
- No telemetry
- No analytics
- All data stored locally

### Customisation
- Custom JS, CSS allowed
- Custom Bezier curve editor for UI animations
- Easy to use colour scheme editor

---

## 🐧 Linux-First Design

Whats4Linux is built specifically for Linux:
- Uses WebKitGTK instead of Chromium
- Respects XDG base directories
- Designed for long-running sessions
- Works on both Wayland and X11

### Settings Page
<img width="1014" height="796" alt="gh-settings-promo" src="https://github.com/user-attachments/assets/a94b86c4-f17a-410d-b7eb-435c4ff98088" />

### Login Page
<img width="996" height="643" alt="gh-poster-login" src="https://github.com/user-attachments/assets/7cc0e5e7-421f-4c3b-b52c-4b39a72084e4" />
<!-- TODO: add separate gallery page -->

---

## 🛠 Tech Stack

| Component | Technology |
|--------|-----------|
| Backend | Go |
| WhatsApp API | whatsmeow |
| UI Framework | Wails |
| Web Engine | WebKitGTK |
| Database | SQLite |
| IPC | Wails RPC bindings |

---

## 📦 Building and running

> ⚠️ Project is under active development

Needs Go and the GTK 4 development files (`gtk4`, `pkg-config`); the first build
compiles the gotk4 bindings and takes several minutes.

```bash
git clone https://github.com/lugvitc/whats4linux
cd whats4linux
go build -o whats4linux .
./whats4linux
```

The app starts on the QR page; scan the code from WhatsApp on your phone
(Linked devices → Link a device). It runs as a single instance: starting it
again brings the open window to the front. Logs go to stderr; set
`LOG_LEVEL=DEBUG` (or `"debug": true` in `settings.json`) for more detail.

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
./whats4linux --fake default --screenshot out.png --size 1280x800 \
    --select alice@s.whatsapp.net          # render one frame to a PNG
./whats4linux --help
```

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

When `GSK_RENDERER` is unset the app uses GTK's Cairo (software) renderer: it
draws this UI identically and needs less than half the memory of the GPU
renderers. Idle resident memory of the app with a chat open (fake mode,
1280x800, 30 s idle, GTK 4.24, Wayland, NVIDIA; two runs):

| `GSK_RENDERER` | RSS | PSS |
|---|---|---|
| unset (GTK's choice: vulkan) | 323 / 325 MB | 203 / 206 MB |
| `vulkan` | 324 / 320 MB | 204 / 201 MB |
| `gl` | 363 / 359 MB | 194 / 190 MB |
| `ngl` (alias of `gl` since GTK 4.18) | 428 / 368 MB | 259 / 198 MB |
| `cairo` (default) | **148 / 146 MB** | **113 / 111 MB** |

Cairo costs more CPU while redrawing (a burst of 100 incoming messages in
25 s: about 4 s of CPU against 2 s with Vulkan; idle it is zero). To trade
memory for that, run with `GSK_RENDERER=vulkan` (or `gl`).

## 🧪 Development Notes

- The backend exposes strongly-typed APIs to the frontend via Wails bindings.
- Message pagination is optimized for large chat histories.
- SQLite is tuned using WAL mode and controlled cache sizes for high-throughput reads.
- Media loading is lazy to avoid unnecessary memory usage.
- UI performance is carefully tuned to minimize scroll jank and IPC overhead.
- Designed for long-running sessions without gradual memory bloat.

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
