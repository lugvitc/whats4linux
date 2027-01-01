package updater

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDetectInstalled(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "Whats4Linux.exe")
	if got := detectInstalled(exe); got.Method != NoMethod {
		t.Errorf("unpacked from the ZIP: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "uninstall.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := detectInstalled(exe); got.Method != Setup || got.Path != exe {
		t.Errorf("installed: %+v", got)
	}
	if got := Detect(); got.Method != NoMethod {
		t.Errorf("the test program: %+v", got)
	}
	if err := (&Client{}).Restart("x"); err == nil {
		t.Error("ran a Setup without an installation")
	}
	damaged := filepath.Join(dir, "setup.exe")
	if err := os.WriteFile(damaged, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Client{Target: Target{Method: Setup, Path: exe}, sum: "another"}
	if err := c.Restart(damaged); !errors.Is(err, ErrChecksum) {
		t.Errorf("a Setup that changed after the download: %v", err)
	}
}

// noteSource is a program that notes its arguments and what it was told, and
// ends with the code in FAKE_CODE if it is the Setup.
const noteSource = `package main

import (
	"fmt"
	"os"
	"strconv"
)

func main() {
	f, err := os.OpenFile(os.Getenv("RAN"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	fmt.Fprintf(f, "%s %q updated=%s restored=%s wait=%s\n", name, os.Args[1:], os.Getenv("W4L_UPDATED"), os.Getenv("W4L_UPDATE_RESTORED"), os.Getenv("W4L_WAIT_PID"))
	f.Close()
	if name == "setup" {
		code, _ := strconv.Atoi(os.Getenv("FAKE_CODE"))
		os.Exit(code)
	}
}
`

func build(t *testing.T, name, out string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "main.go")
	if err := errors.Join(os.MkdirAll(filepath.Dir(out), 0o755), os.WriteFile(src, []byte(noteSource+"\nconst name = \""+name+"\"\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", out, src)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, msg)
	}
}

// The real script, a Setup and a program of our own: it waits for the running
// program, and the program starts again whatever the Setup did.
func TestRestartAfterSetup(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "It's & a $home")
	setup, app := filepath.Join(dir, "updates", "Setup x64.exe"), filepath.Join(dir, "bin", "Whats4Linux.exe")
	build(t, "setup", setup)
	build(t, "app", app)
	for code, want := range map[string][]string{
		"0": {`setup ["/S"] updated=- restored= wait=`, `app [] updated=- restored= wait=`},
		"2": {`setup ["/S"] updated=- restored= wait=`, `app [] updated= restored=1 wait=`},
	} {
		ran := filepath.Join(t.TempDir(), "ran")
		t.Setenv("RAN", ran)
		t.Setenv("FAKE_CODE", code)
		running := exec.Command("powershell.exe", "-NoProfile", "-Command", "Start-Sleep 60")
		if err := running.Start(); err != nil {
			t.Fatal(err)
		}
		cmd := restartCommand(running.Process.Pid, setup, app)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		if _, err := os.Stat(ran); err == nil {
			t.Error("the Setup ran while the program was open")
		}
		running.Process.Kill()
		running.Wait()
		if err := cmd.Wait(); err != nil {
			t.Errorf("Setup ends with %s: %v", code, err)
		}
		var got []string
		for range 100 { // the program is not waited for
			raw, _ := os.ReadFile(ran)
			if got = strings.Split(strings.TrimSpace(string(raw)), "\n"); len(got) >= len(want) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		for i := range want {
			if i >= len(got) || !strings.HasPrefix(got[i], want[i]) {
				t.Errorf("Setup ends with %s: ran %q, want %q", code, got, want)
				break
			}
		}
	}
}

// A program that hangs while it ends still uses its files: no Setup.
func TestNoSetupWhileRunning(t *testing.T) {
	dir, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	setup, app := filepath.Join(dir, "setup.exe"), filepath.Join(dir, "app.exe")
	build(t, "setup", setup)
	build(t, "app", app)
	t.Setenv("RAN", ran)
	before := endWithin
	endWithin = 2 * time.Second
	t.Cleanup(func() { endWithin = before })
	running := exec.Command("powershell.exe", "-NoProfile", "-Command", "Start-Sleep 60")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	defer running.Wait()
	defer running.Process.Kill()
	if out, err := restartCommand(running.Process.Pid, setup, app).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var got string
	for range 100 {
		raw, _ := os.ReadFile(ran)
		if got = string(raw); strings.Contains(got, "\n") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.HasPrefix(got, "app [] updated= restored=1 wait=") {
		t.Errorf("ran %q", got)
	}
}
