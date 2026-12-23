# Windows packaging

The Windows build produces one staged runtime and, from it, two downloads:

| Output | Built by | Use |
| --- | --- | --- |
| `build/bin/Whats4Linux-Windows-x64.zip` | `scripts/build-windows.sh` stages the tree; CI zips it with `7z a -tzip ../Whats4Linux-Windows-x64.zip .` from `build/bin/Whats4Linux` | Portable: extract and run `bin/Whats4Linux.exe` |
| `build/bin/Whats4Linux-Setup-x64.exe` | `scripts/build-installer.ps1` | Per-user installer with shortcuts and an uninstaller |

## The staged runtime

`scripts/build-windows.sh` (MSYS2 UCRT64 shell, Windows Go toolchain) writes
`build/bin/Whats4Linux/` with a normal GTK prefix layout:

```
Whats4Linux/
  LICENSE
  bin/     Whats4Linux.exe, ffmpeg.exe (when available), every redistributed DLL
  lib/     girepository, gtk-4.0, gdk-pixbuf, gio modules, gstreamer plugins
  libexec/ gstreamer plugin scanner
  share/   icons, glib schemas (compiled), licenses
```

The executable discovers its runtime relative to `bin/`, so the whole tree
must stay together. The installer ships it as-is; it is not a single-exe
installer.

## Building the installer

Prerequisites:

1. A staged runtime at `build/bin/Whats4Linux` (see above).
2. NSIS (`makensis`): `choco install nsis` or `winget install NSIS.NSIS`.
3. Go, for `scripts/windows-icon.go` (it generates a multi-resolution `.ico`
   from `build/appicon.png`, the same icon the executable embeds).

From the repository root:

```powershell
./scripts/build-installer.ps1
```

Optional parameters: `-Version` (shown in the UI and Add/Remove Programs;
non-numeric parts are dropped for the numeric file version), `-PayloadDir`,
`-OutFile`.

The script runs `packaging/windows/installer.nsi` with `makensis`, passing the
payload, output, icon and version as `/D` defines. The `.nsi` defaults work
when called directly, too:

```powershell
makensis packaging/windows/installer.nsi
```

## What the installer does

- Per-user install in `%LOCALAPPDATA%\Programs\Whats4Linux`; no UAC prompt.
- Another folder is accepted only when it is new, empty or holds an earlier
  Whats4Linux installation (`bin\Whats4Linux.exe`). An upgrade replaces
  `bin`, `lib`, `libexec` and `share` there and the uninstaller removes the
  whole folder, so it must not hold anything else.
- Start Menu shortcut (and an optional desktop shortcut) pointing at
  `bin\Whats4Linux.exe`.
- Add/Remove Programs entry under `HKCU`. The uninstaller also removes
  `HKCU\Software\Classes\AppUserModelId\Whats4Linux`, which the app writes
  when it shows its first notification.
- Uninstaller that removes the install directory and then asks, with an
  explicit warning, whether to also delete the account data:
  - `%APPDATA%\whats4linux` (session, messages, settings)
  - `%LOCALAPPDATA%\whats4linux` (media and thumbnail cache)

  Answering No keeps the data for a future reinstall.

Silent install and uninstall (`/S`) are supported. A silent uninstall never
deletes account data and skips both prompts (close-the-app warning and the
data question); remove `%APPDATA%\whats4linux` and
`%LOCALAPPDATA%\whats4linux` yourself if that is what you want.

The installer is unsigned, like the portable executable. Windows SmartScreen
may warn on first run. The payload is x64: native on x64 Windows, emulated on
Windows 11 ARM64.

## CI

`.github/workflows/build.yaml` builds the installer on the `windows` job after
the portable runtime, installs NSIS with Chocolatey, and uploads
`Whats4Linux-Setup-x64.exe` as an artifact. `.github/workflows/release.yaml`
verifies the PE magic, includes it in `SHA256SUMS`, and attaches it to the
release.
