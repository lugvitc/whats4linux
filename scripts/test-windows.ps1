# Exercise the extracted package without a development GTK on PATH.
$ErrorActionPreference = 'Stop'
$exe = (Resolve-Path build/bin/Whats4Linux/bin/Whats4Linux.exe).Path
& ./build/bin/Whats4Linux/bin/ffmpeg.exe -version
if ($LASTEXITCODE -ne 0) { throw 'Bundled FFmpeg failed to start' }
Set-Location $env:RUNNER_TEMP

Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class DesktopCheck {
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    public static extern IntPtr FindWindow(string cls, string title);
    [DllImport("user32.dll")]
    public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
    [DllImport("user32.dll")]
    public static extern int GetWindowLong(IntPtr hwnd, int index);
    [DllImport("dwmapi.dll")]
    public static extern int DwmGetWindowAttribute(IntPtr hwnd, uint attribute, out uint value, uint size);
    [DllImport("user32.dll")]
    public static extern bool ShowWindowAsync(IntPtr hwnd, int cmd);
    [DllImport("user32.dll")]
    public static extern bool IsIconic(IntPtr hwnd);
    [DllImport("user32.dll")]
    public static extern bool PostMessage(IntPtr hwnd, uint msg, IntPtr wp, IntPtr lp);
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)]
    public static extern IntPtr LoadLibraryEx(string file, IntPtr reserved, uint flags);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    public static extern IntPtr LoadImage(IntPtr module, IntPtr name, uint type, int cx, int cy, uint flags);
}
'@

# The app icon and the two other looks of the tray icon (trayicon.Styles).
$module = [DesktopCheck]::LoadLibraryEx($exe, [IntPtr]::Zero, 2) # LOAD_LIBRARY_AS_DATAFILE
if ($module -eq [IntPtr]::Zero) { throw 'Cannot read the resources of the executable' }
foreach ($id in 1..3) {
    if ([DesktopCheck]::LoadImage($module, [IntPtr]$id, 1, 16, 16, 0) -eq [IntPtr]::Zero) { throw "Missing icon $id" }
}

$app = Start-Process -FilePath $exe -ArgumentList '--fake','default','--theme','dark' -PassThru -RedirectStandardError desktop.log
try {
    for ($i=0; $i -lt 120 -and !$app.HasExited; $i++) {
        Start-Sleep -Milliseconds 250
        $app.Refresh()
        $window = $app.MainWindowHandle
        $tray = [DesktopCheck]::FindWindow('Whats4LinuxTray', $null)
        if ($window -ne [IntPtr]::Zero -and $tray -ne [IntPtr]::Zero) { break }
    }
    if ($window -eq [IntPtr]::Zero -or $tray -eq [IntPtr]::Zero) { throw 'Missing Windows app or tray window' }
    [uint32]$owner = 0
    [void][DesktopCheck]::GetWindowThreadProcessId($tray, [ref]$owner)
    if ($owner -ne $app.Id) { throw 'Unexpected tray process' }
    # GWL_STYLE includes the native WS_CAPTION.
    if (([DesktopCheck]::GetWindowLong($window, -16) -band 0xc00000) -ne 0xc00000) {
        throw 'Missing Windows title bar'
    }
    # DWMWA_CAPTION_COLOR is a COLORREF (0x00BBGGRR). Older hosts may
    # support dark frames without exposing per-window caption colors.
    [uint32]$caption = 0
    if ([DesktopCheck]::DwmGetWindowAttribute($window, 35, [ref]$caption, 4) -eq 0) {
        if ($caption -ne 0x171716) { throw "Unexpected dark title bar color $caption" }
        Write-Host 'Verified native dark title bar'
    } else {
        Write-Host 'Caption color readback unavailable on this host'
    }
    # Minimize via the window system, then deliver a left-click notification
    # to our own Shell_NotifyIcon callback and verify GTK restores the app.
    [void][DesktopCheck]::ShowWindowAsync($window, 6)
    for ($i=0; $i -lt 40 -and ![DesktopCheck]::IsIconic($window); $i++) {
        Start-Sleep -Milliseconds 100
    }
    if (![DesktopCheck]::IsIconic($window)) { throw 'Window did not minimize' }
    [void][DesktopCheck]::PostMessage($tray, 0x8001, [IntPtr]1, [IntPtr]0x202)
    for ($i=0; $i -lt 80 -and [DesktopCheck]::IsIconic($window); $i++) {
        Start-Sleep -Milliseconds 100
    }
    if ([DesktopCheck]::IsIconic($window)) { throw 'Tray did not restore the window' }
} finally {
    if (!$app.HasExited) { $app.Kill(); $app.WaitForExit() }
    Get-Content desktop.log
}

foreach ($state in 'chat','m3-emoji') {
    $params = @('--fake','default','--screenshot',"$state.png",'--select','alice@s.whatsapp.net')
    if ($state -ne 'chat') { $params += @('--show',$state) }
    $app = Start-Process -FilePath $exe -ArgumentList $params -PassThru -RedirectStandardError "$state.log"
    if (!$app.WaitForExit(60000)) {
        $app.Kill()
        throw "Timed out launching $state"
    }
    Get-Content "$state.log"
    if ($app.ExitCode -ne 0 -or !(Get-Item "$state.png").Length) {
        throw "Windows smoke test failed for $state with exit code $($app.ExitCode)"
    }
}
