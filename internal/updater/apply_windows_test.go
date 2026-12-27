//go:build windows

package updater

import (
	"slices"
	"strings"
	"testing"
)

func TestWindowsInstallerCmdSafe(t *testing.T) {
	tricky := `C:\Users\o'brien (test) & %TEMP%\Whats4Linux-Setup-x64.exe`
	cmd := windowsInstallerCmd(12345, tricky)

	// Command script must be static and never interpolate the path or PID.
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, tricky) || strings.Contains(joined, "12345") {
		t.Fatalf("command args must not interpolate dynamic values: %s", joined)
	}
	if !slices.Contains(cmd.Env, "W4L_WAIT_PID=12345") {
		t.Fatalf("missing W4L_WAIT_PID env var in %v", cmd.Env)
	}
	if !slices.Contains(cmd.Env, "W4L_INSTALLER_PATH="+tricky) {
		t.Fatalf("missing exact W4L_INSTALLER_PATH env var in %v", cmd.Env)
	}
}
