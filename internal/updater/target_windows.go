package updater

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Detect returns the installation this process runs from.
func Detect() Target {
	exe, err := os.Executable()
	if err != nil {
		return Target{}
	}
	return detectInstalled(exe)
}

// detectInstalled looks for the uninstaller: the Setup puts the program into
// bin and uninstall.exe beside that, the ZIP has none.
func detectInstalled(exe string) Target {
	if fi, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(exe)), "uninstall.exe")); err != nil || !fi.Mode().IsRegular() {
		return Target{}
	}
	return Target{Method: Setup, Path: exe}
}

// restartScript waits for this process to end (its files are in use until
// then; without that, the Setup does not run), runs the Setup silently and starts the program again, also after a
// failed Setup. Paths arrive in variables: they are never parsed as code.
const restartScript = `$ErrorActionPreference = 'Stop'
Wait-Process -Id ([int]$env:W4L_WAIT_PID) -Timeout ([int]$env:W4L_WAIT_SECONDS) -ErrorAction SilentlyContinue
$app = $env:W4L_APP
$env:` + envUpdated + ` = '-'
try {
  if (Get-Process -Id ([int]$env:W4L_WAIT_PID) -ErrorAction SilentlyContinue) { throw 'still running' }
  $setup = Start-Process -FilePath $env:W4L_SETUP -ArgumentList '/S' -Wait -PassThru
  if ($setup.ExitCode -ne 0) { throw 'setup failed' }
} catch {
  $env:` + envUpdated + ` = $null
  $env:` + envRestored + ` = '1'
}
$env:W4L_WAIT_PID = $null; $env:W4L_WAIT_SECONDS = $null; $env:W4L_APP = $null; $env:W4L_SETUP = $null
Start-Process -FilePath $app
`

const createNoWindow = 0x08000000

// endWithin is how long the program may take to end (a seam for tests).
var endWithin = time.Minute

func restartCommand(pid int, setup, app string) *exec.Cmd {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", restartScript)
	cmd.Env = append(os.Environ(), "W4L_WAIT_PID="+strconv.Itoa(pid),
		"W4L_WAIT_SECONDS="+strconv.Itoa(int(endWithin.Seconds())), "W4L_SETUP="+setup, "W4L_APP="+app)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}

// Restart arranges that the Setup in file runs when this process ends, and
// the program starts again after it.
func (c *Client) Restart(file string) error {
	if c.Target.Method != Setup {
		return errors.New("updater: this installation has no Setup")
	}
	if err := checkFile(file, c.sum); err != nil {
		return err
	}
	cmd := restartCommand(os.Getpid(), file, c.Target.Path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	return cmd.Process.Release()
}
