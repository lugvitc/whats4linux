package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/cmd/common"
	"github.com/lugvitc/whats4linux/internal/backend"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

// stubFakeUI replaces the GTK runner of --fake for one test.
func stubFakeUI(t *testing.T, code int) *[]gtkui.Options {
	t.Helper()
	var runs []gtkui.Options
	prev := runFakeUI
	t.Cleanup(func() { runFakeUI = prev })
	runFakeUI = func(b model.Backend, opts gtkui.Options) int {
		if b == nil {
			t.Error("nil backend")
		}
		runs = append(runs, opts)
		return code
	}
	return &runs
}

func TestRunFakeRunsUI(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	runs := stubFakeUI(t, 0)
	if code := runFake(gtkConfig{scenario: "empty", seed: 1, opts: gtkui.Options{Theme: "dark"}}); code != 0 {
		t.Fatalf("code %d", code)
	}
	if len(*runs) != 1 || (*runs)[0].Theme != "dark" {
		t.Fatalf("runs %+v", *runs)
	}
}

func TestRootWithFakeRunsFake(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	runs := stubFakeUI(t, 0)
	prev := startReal
	startReal = func(gtkConfig) int { t.Error("real backend started with --fake"); return 1 }
	t.Cleanup(func() { startReal = prev })
	if err := runRoot(t, "--fake", "empty", "--theme", "light"); err != nil {
		t.Fatal(err)
	}
	if len(*runs) != 1 || (*runs)[0].Theme != "light" {
		t.Fatalf("runs %+v", *runs)
	}
	stubFakeUI(t, 2)
	var ec cli.ExitCoder
	if err := runRoot(t, "--fake", "empty"); err == nil || !asExit(err, &ec) || ec.ExitCode() != 2 {
		t.Fatalf("failing fake run = %v", err)
	}
}

func TestExecutePassesBuildInfoToUI(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	runs := stubFakeUI(t, 0)
	prev := currentBuildArgs
	t.Cleanup(func() { currentBuildArgs = prev })
	if err := Execute([]string{"w4l", "--fake", "empty"}, BuildArgs{Version: "2026.12.25+42", BuildType: "nightly"}); err != nil {
		t.Fatal(err)
	}
	if len(*runs) != 1 || (*runs)[0].Version != "2026.12.25+42" || (*runs)[0].BuildType != "nightly" {
		t.Fatalf("UI build info: %+v", *runs)
	}
}

func asExit(err error, ec *cli.ExitCoder) bool {
	e, ok := err.(cli.ExitCoder)
	if ok {
		*ec = e
	}
	return ok
}

// startReal resolves the data dirs and runs the real path; the GTK runner
// and the backend are stubbed so nothing touches WhatsApp or the user's
// directories.
func TestStartRealResolvesDirs(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	origCfg := misc.ConfigDir
	misc.ConfigDir = filepath.Join(t.TempDir(), "config")
	t.Cleanup(func() { misc.ConfigDir = origCfg })
	runs := stubSeams(t, 0)
	var opened []string
	newBackend = func(opts backend.Options) (model.Backend, error) {
		opened = append(opened, opts.ConfigDir, opts.CacheDir)
		if opts.Wake == nil {
			t.Error("nobody tells the backend when the computer wakes")
		}
		return fake.New(fake.Options{Scenario: "empty", Seed: 1})
	}
	if code := startReal(gtkConfig{}); code != 0 {
		t.Fatalf("code %d", code)
	}
	if len(*runs) != 1 || !(*runs)[0].Unique {
		t.Fatalf("runs %+v", *runs)
	}
	if len(opened) != 2 || opened[0] != misc.ConfigDir || opened[1] != filepath.Join(cache, misc.APP_NAME) {
		t.Fatalf("opened %v", opened)
	}
}

// Execute wires the build info into the version command.
func TestExecuteVersion(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = stdout }()
	err = Execute([]string{"w4l", "version"}, BuildArgs{Version: "1.2.3", BuildType: "test", Date: "2026-12-12", Commit: "abc123"})
	_ = w.Close()
	os.Stdout = stdout
	out, _ := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"whats4linux 1.2.3-test", "Build: 2026-12-12=abc123"} {
		if !strings.Contains(string(out), want) || !strings.Contains(common.VersionCmdStr, want) {
			t.Fatalf("version output %q lacks %q", out, want)
		}
	}
	if currentBuildArgs.Commit != "abc123" {
		t.Fatalf("build args not stored: %+v", currentBuildArgs)
	}
	// Without commit and date there is no build line.
	r2, w2, _ := os.Pipe()
	os.Stdout = w2
	err = Execute([]string{"w4l", "version"}, BuildArgs{Version: "1", BuildType: "dev"})
	_ = w2.Close()
	os.Stdout = stdout
	_, _ = io.ReadAll(r2)
	if err != nil || strings.Contains(common.VersionCmdStr, "Build:") {
		t.Fatalf("version without build info: %q %v", common.VersionCmdStr, err)
	}
}
