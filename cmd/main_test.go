package cmd

import (
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// parseFlags runs args (without the program name) through the root flags
// and gtkConfigFrom, like the root action does.
func parseFlags(args []string) (gtkConfig, error) {
	var cfg gtkConfig
	var cfgErr error
	ran := false
	app := &cli.App{
		Name:      "t",
		Flags:     gtkFlags(),
		Writer:    io.Discard,
		ErrWriter: io.Discard,
		HideHelp:  true,
		OnUsageError: func(_ *cli.Context, err error, _ bool) error {
			return err
		},
		Action: func(ctx *cli.Context) error {
			ran = true
			cfg, cfgErr = gtkConfigFrom(ctx)
			return nil
		},
	}
	if err := app.Run(append([]string{"t"}, args...)); err != nil {
		return cfg, err
	}
	if !ran {
		return cfg, errors.New("action not run")
	}
	return cfg, cfgErr
}

func TestParseSize(t *testing.T) {
	good := map[string][2]int{
		"1280x800":  {1280, 800},
		"1x1":       {1, 1},
		"8192x8192": {8192, 8192},
		"900X600":   {900, 600},
	}
	for in, want := range good {
		w, h, err := parseSize(in)
		if err != nil || w != want[0] || h != want[1] {
			t.Errorf("parseSize(%q)=%d,%d,%v want %v", in, w, h, err, want)
		}
	}
	for _, bad := range []string{
		"", "bad", "0x5", "5x0", "-1x2", "2x-1", "99999x99999", "8193x10", "10x8193",
		"1280", "1280x", "x800", "1280x800x2", " 1280x800", "12a0x800", "+5x5",
		"99999999999999999999x1",
	} {
		if _, _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) want error", bad)
		}
	}
}

func TestStartInTrayFlag(t *testing.T) {
	cfg, err := parseFlags([]string{"--start-in-tray"})
	if err != nil || !cfg.opts.StartInTray {
		t.Fatalf("start in tray: %v, %v", cfg.opts.StartInTray, err)
	}
	cfg, err = parseFlags(nil)
	if err != nil || cfg.opts.StartInTray {
		t.Fatalf("normal launch: %v, %v", cfg.opts.StartInTray, err)
	}
}

func TestParseFlags(t *testing.T) {
	cfg, err := parseFlags([]string{"--theme", "dark", "--size", "900x600", "--screenshot", "o.png", "--select", "c1", "--page", "main", "--incoming", "3s", "--seed", "7", "--fake", "empty", "--css-dev", "dir"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.opts.Theme != "dark" || cfg.opts.Width != 900 || cfg.opts.Height != 600 ||
		cfg.opts.Screenshot != "o.png" || cfg.opts.SelectChat != "c1" || cfg.opts.Page != "main" ||
		cfg.opts.CSSDevDir != "dir" || cfg.scenario != "empty" || cfg.seed != 7 {
		t.Fatalf("unexpected cfg %+v", cfg)
	}
	if cfg.incoming != 0 {
		t.Fatalf("incoming must be forced to 0 in screenshot mode, got %v", cfg.incoming)
	}

	cfg, err = parseFlags([]string{"--fake=default", "--incoming=2s"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.scenario != "default" || cfg.incoming != 2*time.Second {
		t.Fatalf("unexpected cfg %+v", cfg)
	}

	cfg, err = parseFlags(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.scenario != "" || cfg.seed != 1 || cfg.incoming != 8*time.Second ||
		cfg.opts.Width != 1280 || cfg.opts.Height != 800 || cfg.opts.Theme != "system" ||
		cfg.opts.Page != "" || cfg.opts.Screenshot != "" {
		t.Fatalf("bad defaults %+v", cfg)
	}

	for _, bad := range [][]string{
		{"--size", "0x0"}, {"--size", ""}, {"--theme", "blue"},
		{"--page", "settings"}, {"--incoming", "-1s"}, {"--incoming", "soon"},
		{"--seed", "x"}, {"--nope"}, {"extra-arg"}, {"--fake", "default", "extra"},
		{"--size", strings.Repeat("9", 4096) + "x1"},
		{"--show", "menu"}, {"--show", "nope", "--screenshot", "o.png"},
	} {
		if _, err := parseFlags(bad); err == nil {
			t.Errorf("parseFlags(%v) want error", bad)
		}
	}
}

func TestRootAppHasGTKFlags(t *testing.T) {
	app := GetApp(BuildArgs{Version: "1", BuildType: "test"})
	names := map[string]bool{}
	for _, f := range app.Flags {
		names[f.GetName()] = true
	}
	for _, want := range []string{flagFake, flagTheme, flagCSSDev, flagScreenshot, flagSize, flagSelect, flagPage, flagIncoming, flagSeed, flagShow} {
		if !names[want] {
			t.Errorf("root app lacks --%s", want)
		}
	}
}

// runRoot runs the root app in-process without letting urfave/cli exit the
// test binary, and returns the action's error.
func runRoot(t *testing.T, args ...string) error {
	t.Helper()
	app := GetApp(BuildArgs{Version: "1", BuildType: "test"})
	app.Writer, app.ErrWriter = io.Discard, io.Discard
	app.ExitErrHandler = func(*cli.Context, error) {}
	return app.Run(append([]string{"t"}, args...))
}

func TestRootWithoutFakeRunsReal(t *testing.T) {
	var got []gtkConfig
	prev := startReal
	startReal = func(cfg gtkConfig) int { got = append(got, cfg); return 0 }
	t.Cleanup(func() { startReal = prev })

	if err := runRoot(t); err != nil {
		t.Fatalf("root without --fake = %v", err)
	}
	if err := runRoot(t, "--theme", "dark", "--size", "900x600"); err != nil {
		t.Fatalf("root with flags = %v", err)
	}
	if len(got) != 2 || got[1].opts.Theme != "dark" || got[1].opts.Width != 900 || got[1].scenario != "" {
		t.Fatalf("real runs = %+v", got)
	}
	// A failing real run becomes the process exit code.
	startReal = func(gtkConfig) int { return 1 }
	var ec cli.ExitCoder
	if err := runRoot(t); !errors.As(err, &ec) || ec.ExitCode() != 1 {
		t.Fatalf("failing real run = %v", err)
	}
}

func TestRootBadFlagIsUsageError(t *testing.T) {
	for _, args := range [][]string{{"--theme", "blue"}, {"--size", "0x0"}, {"stray"}} {
		err := runRoot(t, args...)
		var ec cli.ExitCoder
		if !errors.As(err, &ec) || ec.ExitCode() != exitUsage {
			t.Errorf("root %v = %v, want exit %d", args, err, exitUsage)
		}
	}
}

func TestExitErr(t *testing.T) {
	if exitErr(0) != nil {
		t.Fatal("exitErr(0) must be nil")
	}
	var ec cli.ExitCoder
	if !errors.As(exitErr(3), &ec) || ec.ExitCode() != 3 {
		t.Fatalf("exitErr(3) = %v", exitErr(3))
	}
}

func TestRunFakeUnknownScenario(t *testing.T) {
	prev := cli.ErrWriter
	cli.ErrWriter = io.Discard
	defer func() { cli.ErrWriter = prev }()
	if code := runFake(gtkConfig{scenario: "nope", seed: 1}); code != exitUsage {
		t.Fatalf("runFake(unknown) = %d, want %d", code, exitUsage)
	}
}

func TestNewFakeBackend(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache) // fake avatars go under the cache dir
	b, err := newFakeBackend("default", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-b.Events():
		if ev.Type != model.EventStatus || ev.Status != model.LoginLoggedIn {
			t.Fatalf("first event %+v, want LoggedIn", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no LoggedIn event")
	}
	chats, err := b.ListChats(ctx)
	if err != nil || len(chats) == 0 {
		t.Fatalf("ListChats: %v %d", err, len(chats))
	}
	msgs, err := b.FetchMessages(ctx, fake.AliceChatID, 50, nil)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("FetchMessages: %v %d", err, len(msgs))
	}
	if p, err := b.AvatarPath(ctx, fake.AliceChatID); err != nil ||
		!strings.HasPrefix(p, filepath.Join(cache, "whats4linux", "fake", "default")) {
		t.Fatalf("fake avatar %q %v not under the cache dir", p, err)
	}
	empty, err := newFakeBackend("empty", 1, 0)
	if err != nil {
		t.Fatalf("empty scenario: %v", err)
	}
	empty.Close()
	if _, err := newFakeBackend("nope", 1, 0); err == nil {
		t.Fatal("unknown scenario must error")
	}
}

// TestScreenshotSmoke builds the root binary and takes light and dark
// screenshots against the fake backend.
func TestScreenshotSmoke(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		t.Skip("no display")
	}
	if testing.Short() {
		t.Skip("short mode")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "w4l")
	build := exec.Command("go", "build", "-o", bin, "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			out := filepath.Join(dir, theme+".png")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "--fake", "default", "--screenshot", out, "--size", "900x600", "--theme", theme)
			cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+filepath.Join(dir, "cache"))
			if log, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run: %v\n%s", err, log)
			}
			img := decodePNG(t, out)
			b := img.Bounds()
			if b.Dx()*600 != b.Dy()*900 || b.Dx()%900 != 0 {
				t.Fatalf("bounds %v, want 900x600 (or an integer multiple)", b)
			}
			if singleColor(img) {
				t.Fatal("image is a single color")
			}
		})
	}
	t.Run("bad-flag", func(t *testing.T) {
		cmd := exec.Command(bin, "--fake", "default", "--theme", "blue")
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != exitUsage {
			t.Fatalf("want exit %d, got %v\n%s", exitUsage, err, out)
		}
		if !strings.Contains(string(out), "invalid --theme") {
			t.Fatalf("missing error message:\n%s", out)
		}
	})
	t.Run("unknown-scenario", func(t *testing.T) {
		cmd := exec.Command(bin, "--fake", "nope")
		out, err := cmd.CombinedOutput()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != exitUsage {
			t.Fatalf("want exit %d, got %v\n%s", exitUsage, err, out)
		}
	})
}

func decodePNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func singleColor(img image.Image) bool {
	b := img.Bounds()
	r0, g0, b0, a0 := img.At(b.Min.X, b.Min.Y).RGBA()
	for y := b.Min.Y; y < b.Max.Y; y += 3 {
		for x := b.Min.X; x < b.Max.X; x += 3 {
			r, g, bb, a := img.At(x, y).RGBA()
			if r != r0 || g != g0 || bb != b0 || a != a0 {
				return false
			}
		}
	}
	return true
}
