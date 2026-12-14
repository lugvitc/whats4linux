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

	cmd, err := systrayCommand(env(nil), exe, sock, nil)
	if err != nil || cmd.Path != "/opt/w4l/whats4linux_tray" {
		t.Fatalf("next to the executable: %v %v", cmd, err)
	}
	if !slices.Contains(cmd.Env, socket.EnvPath+"="+sock) {
		t.Fatalf("socket path not passed: %v", cmd.Env)
	}
	cmd, err = systrayCommand(env(map[string]string{"APPDIR": "/app"}), exe, sock, nil)
	if err != nil || cmd.Path != filepath.Join("/app", "usr", "bin", "whats4linux_tray") {
		t.Fatalf("AppImage: %v %v", cmd, err)
	}
	if _, err := systrayCommand(env(nil), func() (string, error) { return "", errors.New("no exe") }, sock, nil); err == nil {
		t.Fatal("executable error swallowed")
	}
}

// A missing helper binary is an error, not a crash.
func TestStartSystrayMissingHelper(t *testing.T) {
	t.Setenv("APPDIR", t.TempDir())
	if err := StartSystray(nil); err == nil {
		t.Fatal("missing helper started")
	}
}

// The helper runs with the environment it is given (the UI's, without the
// variables the app set only for its own GTK), plus the socket path; nil
// means this process's environment.
func TestSystrayCommandEnv(t *testing.T) {
	exe := func() (string, error) { return "/opt/w4l/whats4linux", nil }
	const sock = "/tmp/s.sock"
	given := []string{"HOME=/home/u", "LANG=C"}
	cmd, err := systrayCommand(func(string) string { return "" }, exe, sock, given)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"HOME=/home/u", "LANG=C", socket.EnvPath + "=" + sock}; !slices.Equal(cmd.Env, want) {
		t.Fatalf("env %v, want %v", cmd.Env, want)
	}
	if !slices.Equal(given, []string{"HOME=/home/u", "LANG=C"}) {
		t.Fatal("given env modified")
	}
	t.Setenv("W4L_SYSTRAY_TEST", "1")
	cmd, err = systrayCommand(func(string) string { return "" }, exe, sock, nil)
	if err != nil || !slices.Contains(cmd.Env, "W4L_SYSTRAY_TEST=1") || cmd.Env[len(cmd.Env)-1] != socket.EnvPath+"="+sock {
		t.Fatalf("inherited env %v %v", cmd.Env, err)
	}
	// An empty (non-nil) environment stays empty but for the socket.
	cmd, _ = systrayCommand(func(string) string { return "" }, exe, sock, []string{})
	if len(cmd.Env) != 1 {
		t.Fatalf("empty env %v", cmd.Env)
	}
}
