# Contributing to Whats4Linux

Thank you for your interest in contributing to **Whats4Linux**!  
Contributions of all kinds are welcome — code, documentation, bug reports, and performance improvements.

This document outlines how to get started and what we expect from contributors.

---

## 📌 Before You Start

- Please **search existing issues** before opening a new one.
- For **major changes or new features**, open an issue first to discuss the proposal.
- Keep changes **focused and minimal** — smaller PRs are easier to review.

---

## 🛠 Development Setup

### Prerequisites

- Go **1.26+**
- GTK **4.22+** development files and `pkg-config` (Arch: `gtk4`; Debian/Ubuntu:
  `libgtk-4-dev`; Fedora: `gtk4-devel`). GTK 4.22 ships with Arch, Fedora 44+
  and Ubuntu 26.04+; Ubuntu 24.04 and Debian 13 are too old.
- libjpeg(-turbo) development files (Arch: `libjpeg-turbo`; Debian/Ubuntu:
  `libjpeg-dev`; Fedora: `libjpeg-turbo-devel`)
- For the tray helper (`systray/`): `libayatana-appindicator3-dev` (or your
  distribution's equivalent)

The first build compiles the gotk4 bindings and takes several minutes.

---

### Clone the Repository

```bash
git clone https://github.com/lugvitc/whats4linux.git
cd whats4linux
```

### Build and run

```bash
./scripts/build.sh                      # build/bin/whats4linux + tray helper
./build/bin/whats4linux                 # real account (QR login)
./scripts/run.sh --fake default         # build, then run on demo data
```

`--fake <scenario>` runs the UI against an in-memory backend, no account
needed (`default`, `empty`, `huge`, `login`, `login-timeout`, `offline`,
`live`). `--css-dev <dir>` live-reloads the CSS from a directory.

**Notes**
- Do not pair a personal account to test unfinished changes; the fake
  backend covers most UI work.
- `GSK_RENDERER` overrides automatic renderer selection. See
  [Rendering and memory](GUIDE.md#rendering-and-memory) for benchmarks and trade-offs.

---
## 🧠 Project Structure Overview

```
|
├── cmd/            # command line, backend selection, renderer default
├── internal/
│   ├── backend/    # whatsmeow client, events, notifications rules
│   ├── store/      # SQLite storage (messages, chats)
│   ├── model/      # types shared by the backend and the UI
│   ├── view/       # GTK-free UI logic (sorting, rows, previews)
│   ├── textfmt/    # WhatsApp formatting and mentions
│   ├── fake/       # in-memory backend for demos and tests
│   └── ui/gtk/     # GTK 4 widgets (gotk4)
├── shared/socket/  # IPC with the tray helper
├── shared/trayicon/ # the looks of the tray icon
├── systray/        # tray helper (separate binary)
├── packaging/      # AppImage
├── build/appicon.svg # the app icon
└── main.go         # entry point
```

### App icon

`build/appicon.svg` is the source of the app icon on every system. After
changing it, make both pictures again:

```bash
rsvg-convert -w 512 -h 512 build/appicon.svg -o build/appicon.png
cp build/appicon.png packaging/AppImage/AppDir/usr/share/hicolor/512x512/apps/net.lugvitc.whats4linux.png
```

The tray helper carries the icon too, so `trayVendorHash` in `package.nix`
changes with it: `nix flake check` prints the new value.

The one-colour tray icons come from `shared/trayicon/icon.svg`.

### Structure Guidelines

- **Business logic lives in the backend and in `internal/view`**, not in
  widget code; widgets render what they are given.
- GTK calls happen on the GTK main thread only; network and database I/O
  never do.
- Cache in one place (the backend), not in both the backend and the UI.
- Prefer streaming or pagination over loading large datasets.
- Platform-specific behavior should be handled in the backend wherever possible.

---

## 🧩 Code Guidelines

### **Go**
- Prefer clear, explicit code over clever abstractions
- Follow Go idioms and best practices
- Optimize for read-heavy workloads (chat history)
- Be mindful of memory allocations in hot paths

### **UI (GTK)**
- Use `appName` (**Whats4Linux**) for the desktop app. Reserve **WhatsApp**
  for references to the service, its protocol or the phone app.
- Keep widgets small; put testable logic in `internal/view` or GTK-free
  helpers
- Recycle rows (`GtkListView`) for long lists; avoid rebuilding widgets
- Be mindful of redraws: idle CPU must stay near zero

### **General solutions**

Solve the whole kind of problem, not only the case in front of you. Another
language, platform, theme or file type should need new data, not new code.

- **No code for a single value.** Do not name or write a function for one
  language, one chat, one distribution or one device. Pass the value in, or look
  it up in a table or registry.
- **Use what is there.** Most things already have one place: texts in
  `internal/i18n`, settings in `model.Settings`, parts of the window in the
  registries of `internal/ui/gtk/registry.go`. Extend that place instead of adding
  a second way beside it.
- **Ask the owner.** Read a value from the part that owns it. The language is the
  app's setting, for example, not the locale of the system.
- **Think of the second case.** If it would need a copy of your function, one more
  parameter or one more `if`, make the first one general.
- **General is not speculative.** Do not add options, interfaces or layers that
  nothing uses yet.

```go
// Wrong: works for one language, and each further one changes every call.
func tr(en, fr string) string {
	if isFrenchLocale() {
		return fr
	}
	return en
}
label := tr("Quit", "Quitter")

// Right: works for every language that has a catalog.
label := i18n.T("Quit")
```

### **Translations**

- Every new text the user sees goes through `i18n.T`, `i18n.Tf` or `i18n.N`.
  A text with a number that can be one uses `i18n.N`, so every language can have
  a singular.
- Names of days and months come from `view.WeekdayName`, `view.MonthName` and
  `view.MonthAbbr`; dates and times from `view.Date` and `view.Clock`.
- A language is one file, `internal/i18n/catalog_<tag>.go`. The rules are in
  `internal/i18n/catalog_doc.go`. Apart from tests and data files such as the
  desktop entry, adding a language changes no other file. The tests check every
  catalog, so a new one needs no test of its own. It may be incomplete: a missing
  text shows in English. This lists what each language lacks:
  `go test -v -run TestCatalogLint ./internal/i18n`
- If a text cannot be translated yet, make it translatable for all languages, in
  a commit of its own.
- Programs that the app starts, such as the tray helper, follow the language of
  the app. The app gives them the translated texts; they hold no translations and
  do not read the locale of the system.

---

## 🧪 Testing & Validation

Before submitting a pull request, ensure:
- `go vet ./...` and `go test -race ./...` pass
- The code is formatted with the Go version in `go.mod`, as CI does. Another
  version can format the same file differently:
  `GOTOOLCHAIN=go$(go list -m -f '{{.GoVersion}}') go fmt ./...`
- `go test ./internal/ui/gtk/` passes on a desktop session (GTK display
  tests skip without a display and are excluded from `-race` builds)
- Basic flows work as expected (`--fake default`, `--fake live`):
    - Application startup
    - Chat list loading
    - Message pagination
- No unnecessary debug logs are left behind

New code comes with unit tests.

### Profiling memory and CPU

Two environment variables help investigate memory:

- `W4L_PPROF=127.0.0.1:6060` (off by default) serves Go's `net/http/pprof`
  on that address. It listens on loopback only (`localhost`, `127.0.0.0/8`
  or `[::1]`; any other address is refused) and answers only requests
  addressed to a loopback name, which stops DNS-rebinding web pages. The
  profiles show goroutine stacks, allocation sites and the command line
  (not message contents), but any program of yours can read them while it
  is on; the app logs a warning. For example:

  ```bash
  W4L_PPROF=127.0.0.1:6060 whats4linux
  go tool pprof -sample_index=inuse_space http://127.0.0.1:6060/debug/pprof/heap
  go tool pprof -sample_index=alloc_space http://127.0.0.1:6060/debug/pprof/heap
  ```
- `GOMEMLIMIT=400MiB` is the Go runtime's own soft memory limit
  (`runtime/debug.SetMemoryLimit`). It bounds the Go heap only, not GTK's C
  memory.

The offline memory bench (fake backend, generated 12 MP photos; no real
account) is `W4L_MEM_BENCH=1 go test ./internal/ui/gtk/ -run TestMemProfile -v
-timeout 30m`; it logs RSS and Go heap per stage and, with
`W4L_MEM_BENCH_OUT=dir`, writes heap profiles there.

---

## 📦 Commits & Pull Requests

### ***Commit Messages***

Use clear, conventional commit-style messages:
```
<type>(<scope>): <short summary>

feat: add media cache eviction logic
fix: resolve message ordering bug
docs: update contributing guidelines
refactor: simplify chat list rendering
chore: update dependencies
```

### ***Pull Requests***

- Keep PRs focused on a single logical change
- Clearly explain what was changed and why
- Reference related issues when applicable
- Avoid unrelated formatting or refactors

---

## 🔐 Security Considerations

- Do not log sensitive user data
- Do not weaken encryption or protocol handling
- Do not expose internal APIs unnecessarily
- Report security issues privately (see SECURITY.md)

---

## ⚠️ What Not to Do

- Do not introduce Electron, Chromium, or Node-based runtimes
- Do not add analytics or telemetry
- Do not rely on WhatsApp Web or browser automation
- Do not introduce web views or heavy UI frameworks without prior discussion

---
