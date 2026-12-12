package misc

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/shared/socket"
)

func TestSystrayCommand(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	exe := func() (string, error) { return "/opt/w4l/whats4linux", nil }
	const sock = "/tmp/whats4linux-abc/whats4linux.sock"

	cmd, err := systrayCommand(env(nil), exe, sock)
	if err != nil || cmd.Path != "/opt/w4l/whats4linux_tray" {
		t.Fatalf("next to the executable: %v %v", cmd, err)
	}
	if !slices.Contains(cmd.Env, socket.EnvPath+"="+sock) {
		t.Fatalf("socket path not passed: %v", cmd.Env)
	}
	cmd, err = systrayCommand(env(map[string]string{"APPDIR": "/app"}), exe, sock)
	if err != nil || cmd.Path != filepath.Join("/app", "usr", "bin", "whats4linux_tray") {
		t.Fatalf("AppImage: %v %v", cmd, err)
	}
	if _, err := systrayCommand(env(nil), func() (string, error) { return "", errors.New("no exe") }, sock); err == nil {
		t.Fatal("executable error swallowed")
	}
}

// A missing helper binary is an error, not a crash.
func TestStartSystrayMissingHelper(t *testing.T) {
	t.Setenv("APPDIR", t.TempDir())
	if err := StartSystray(); err == nil {
		t.Fatal("missing helper started")
	}
}
