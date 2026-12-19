<#
.SYNOPSIS
Builds the per-user Windows installer (NSIS) from the staged GTK runtime.

.DESCRIPTION
Expects the runtime produced by scripts/build-windows.sh (MSYS2 UCRT64) at
build/bin/Whats4Linux: bin/Whats4Linux.exe plus lib/, share/ and LICENSE.
Generates the installer icon from build/appicon.png with the same generator
the executable uses (scripts/windows-icon.go), then runs makensis on
packaging/windows/installer.nsi.

Requires NSIS (makensis). Install it with: choco install nsis
or: winget install NSIS.NSIS

.PARAMETER Version
Version shown in the installer and in Add/Remove Programs. Non-numeric parts
are dropped for the numeric file version (e.g. v0.0.123 -> 0.0.123.0).

.PARAMETER PayloadDir
Staged runtime directory. Defaults to build/bin/Whats4Linux.

.PARAMETER OutFile
Installer output path. Defaults to build/bin/Whats4Linux-Setup-x64.exe.
#>
[CmdletBinding()]
param(
    [string]$Version = '1.0.0',
    [string]$PayloadDir,
    [string]$OutFile
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

if (-not $PayloadDir) { $PayloadDir = Join-Path $root 'build\bin\Whats4Linux' }
if (-not $OutFile) { $OutFile = Join-Path $root 'build\bin\Whats4Linux-Setup-x64.exe' }

$exe = Join-Path $PayloadDir 'bin\Whats4Linux.exe'
if (-not (Test-Path -LiteralPath $exe -PathType Leaf)) {
    throw "Windows payload not found: $exe. Run scripts/build-windows.sh from an MSYS2 UCRT64 shell first."
}

$makensis = Get-Command makensis -ErrorAction SilentlyContinue |
    Select-Object -First 1 -ExpandProperty Source
if (-not $makensis) {
    foreach ($candidate in @(
            "${env:ProgramFiles(x86)}\NSIS\makensis.exe",
            "$env:ProgramFiles\NSIS\makensis.exe")) {
        if ($candidate -and (Test-Path -LiteralPath $candidate)) {
            $makensis = $candidate
            break
        }
    }
}
if (-not $makensis) {
    throw 'makensis not found. Install NSIS: choco install nsis (or winget install NSIS.NSIS).'
}

# Same multi-resolution icon generator the executable embeds.
$icon = Join-Path $root 'build\appicon.ico'
Push-Location $root
try {
    & go run scripts/windows-icon.go $icon
    if ($LASTEXITCODE -ne 0) { throw "windows-icon.go failed with exit code $LASTEXITCODE" }
}
finally {
    Pop-Location
}

# VIProductVersion needs exactly four numeric components, each a 16-bit field.
$parts = @($Version -split '[^0-9]+' | Where-Object { $_ -ne '' })
if ($parts.Count -eq 0) { throw "Version '$Version' has no numeric component." }
while ($parts.Count -lt 4) { $parts += '0' }
$numericParts = $parts[0..3]
foreach ($part in $numericParts) {
    if ([uint64]$part -gt 65535) {
        throw "Version component '$part' exceeds 65535; VIProductVersion holds four 16-bit fields."
    }
}
$numericVersion = $numericParts -join '.'

$outDir = Split-Path -Parent $OutFile
if ($outDir -and -not (Test-Path -LiteralPath $outDir)) {
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
}

& $makensis `
    "/DPAYLOAD_DIR=$PayloadDir" `
    "/DOUT_FILE=$OutFile" `
    "/DAPP_ICON=$icon" `
    "/DAPP_VERSION=$numericVersion" `
    "/DDISPLAY_VERSION=$Version" `
    (Join-Path $root 'packaging\windows\installer.nsi')
if ($LASTEXITCODE -ne 0) { throw "makensis failed with exit code $LASTEXITCODE" }

if (-not (Test-Path -LiteralPath $OutFile -PathType Leaf)) {
    throw "makensis did not produce $OutFile"
}
Write-Host "Installer built at $OutFile"
