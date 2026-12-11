package main

import (
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/native/fake"
	"github.com/lugvitc/whats4linux/native/model"
)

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

func TestParseFlags(t *testing.T) {
	cfg, err := parseFlags([]string{"--theme", "dark", "--size", "900x600", "--screenshot", "o.png", "--select", "c1", "--page", "main", "--incoming", "3s", "--seed", "7", "--scenario", "empty", "--css-dev", "dir"})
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

	cfg, err = parseFlags(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.scenario != "default" || cfg.seed != 1 || cfg.incoming != 8*time.Second ||
		cfg.opts.Width != 1280 || cfg.opts.Height != 800 || cfg.opts.Theme != "system" {
		t.Fatalf("bad defaults %+v", cfg)
	}

	for _, bad := range [][]string{
		{"--size", "0x0"}, {"--theme", "blue"}, {"--page", "settings"},
		{"--incoming", "-1s"}, {"--nope"}, {"extra-arg"},
	} {
		if _, err := parseFlags(bad); err == nil {
			t.Errorf("parseFlags(%v) want error", bad)
		}
	}
}

func TestNewBackend(t *testing.T) {
	b, err := newBackend("default", 1, 0)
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
	empty, err := newBackend("empty", 1, 0)
	if err != nil {
		t.Fatalf("empty scenario: %v", err)
	}
	empty.Close()
	if _, err := newBackend("nope", 1, 0); err == nil {
		t.Fatal("unknown scenario must error")
	}
}

func TestScreenshotSmoke(t *testing.T) {
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") == "" {
		t.Skip("no display")
	}
	if testing.Short() {
		t.Skip("short mode")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "nm")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			out := filepath.Join(dir, theme+".png")
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "--screenshot", out, "--size", "900x600", "--theme", theme)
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
