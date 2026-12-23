// Scenes of the chat area at a window size and UI scale, for the layout
// tests of the message column, the composer bars and the scaled widgets.
// TestChatScaleShots writes them as PNGs into $W4L_CHAT_SHOTS (skipped
// without it):
//
//	W4L_CHAT_SHOTS=/tmp/shots go test ./internal/ui/gtk/ -run TestChatScaleShots
//
// W4L_CHAT_SHOTS_ONLY narrows the run to the scenes whose name contains it.

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// chatScene is the real UI on a fake scenario at a fixed window size and
// UI scale, with one chat open.
type chatScene struct {
	scenario string // fake scenario
	chat     string // chat to open ("" = none)
	w, h     int    // window size
	percent  int    // UI scale (0 = 100)
	dark     bool
}

func (sc chatScene) String() string {
	theme := "light"
	if sc.dark {
		theme = "dark"
	}
	return fmt.Sprintf("%s-%dx%d-%d-%s", sc.scenario, sc.w, sc.h, sc.scale(), theme)
}

func (sc chatScene) scale() int {
	if sc.percent == 0 {
		return 100
	}
	return sc.percent
}

// sceneBackend is the fake backend of scenario.
func sceneBackend(t *testing.T, scenario string) *fake.Backend {
	t.Helper()
	fb, err := fake.New(fake.Options{Scenario: scenario, Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	return fb
}

// layerPx is the whole pixels GTK lays an n px length of the app CSS out at
// under the UI-scale layer of percent (n > 1).
func layerPx(n, percent int) int {
	return int(math.Round(float64(n*percent)/50) / 2)
}

// stepUIScale sets the UI scale to percent the way the Font size setting
// does and waits until the app is restyled: the chat header is "min-height:
// 40px; padding: 12px …" with a 1 px border in the app CSS, so its minimum
// height tells which layer the widgets resolved.
func stepUIScale(percent int) []uiStep {
	return []uiStep{
		{fmt.Sprintf("scale %d%%", percent), func(u *ui) bool {
			if uiScalePercent != percent {
				applyFontScale(u.c.host(), percent)
			}
			return true
		}},
		{fmt.Sprintf("restyled at %d%%", percent), func(u *ui) bool {
			header := gtk.BaseWidget(u.chatView.avatar.Root).Parent()
			return minOf(header, gtk.OrientationVertical, -1) == 40*percent/100+2*layerPx(12, percent)+1
		}},
	}
}

// runChatScene runs the real UI as sc describes and then more. The window
// has exactly sc's size unless the UI's minimum is larger.
func runChatScene(t *testing.T, sc chatScene, more ...uiStep) {
	t.Helper()
	t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sc.w, sc.h))
	theme := "light"
	if sc.dark {
		theme = "dark"
	}
	all := steps(patient(stepLoaded, 3), stepUIScale(sc.scale()))
	if sc.chat != "" {
		all = append(all, stepOpenSlow(sc.chat)...)
	}
	// The window follows the scale's minimum size over the next frames.
	all = append(all, uiStep{"window sized", func(u *ui) bool {
		return u.window.Width() >= sc.w && u.window.Width() == gtk.BaseWidget(u.surface).Width()
	}})
	runUISteps(t, sceneBackend(t, sc.scenario), Options{Theme: theme}, append(all, more...)...)
}

// shotsDir is $W4L_CHAT_SHOTS, the directory tests write their renders to,
// made if it is missing; "" when it is not set (stepShot then writes
// nothing).
func shotsDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("W4L_CHAT_SHOTS")
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// shotsDirOrTemp is shotsDir for a test that reads its render back: a
// directory of the test's own when $W4L_CHAT_SHOTS is not set.
func shotsDirOrTemp(t *testing.T) string {
	t.Helper()
	if dir := shotsDir(t); dir != "" {
		return dir
	}
	return t.TempDir()
}

// stepShot writes the window to dir/name.png (no-op without dir).
func stepShot(dir, name string) uiStep {
	return uiStep{"shot " + name, func(u *ui) bool {
		if dir == "" {
			return true
		}
		s := gtk.BaseWidget(u.surface)
		if err := saveWidgetPNG(u.surface, s.Width(), s.Height(), filepath.Join(dir, name+".png")); err != nil {
			failf("%s: %v", name, err)
		}
		return true
	}}
}

// stepSettled waits a few frames of the 20 ms step clock, for layout that
// follows a change on later frames.
func stepSettled(frames int) uiStep {
	n := 0
	return uiStep{"settled", func(*ui) bool { n++; return n > frames }}
}

// stepOpenInfo opens the info panel of the open chat.
var stepOpenInfo = uiStep{"open info", func(u *ui) bool {
	chat, _ := u.c.Host().OpenChat()
	toggleChatInfo(u.c.Host(), chat)
	return true
}}

// stepScrollTop scrolls the open chat to the oldest loaded message.
var stepScrollTop = uiStep{"scroll to the top", func(u *ui) bool {
	adj := u.chatView.adj
	adj.SetValue(adj.Lower())
	return true
}}

// stepDraft types a 19-line draft and leaves the caret at its start or at
// its end.
func stepDraft(end bool) []uiStep {
	return []uiStep{
		{"draft", func(u *ui) bool {
			u.chatView.input.setText(strings.TrimSuffix(strings.Repeat("a line of the draft\n", 19), "\n"))
			return true
		}},
		stepSettled(5),
		{"caret", func(u *ui) bool {
			k := u.chatView.input
			it := k.buf.StartIter()
			if end {
				it = k.buf.EndIter()
			}
			k.buf.PlaceCursor(it)
			k.view.ScrollMarkOnscreen(k.buf.GetInsert())
			return true
		}},
	}
}

// sceneMessage is the newest message of the open chat that ok accepts.
func sceneMessage(u *ui, ok func(model.Message) bool) (model.Message, bool) {
	rows := u.chatView.rows
	for i := len(rows) - 1; i >= 0; i-- {
		if m := rows[i].Msg; m != nil && ok(*m) {
			return *m, true
		}
	}
	return model.Message{}, false
}

func TestChatScaleShots(t *testing.T) {
	dir := shotsDir(t)
	if dir == "" {
		t.Skip("W4L_CHAT_SHOTS not set")
	}
	only := os.Getenv("W4L_CHAT_SHOTS_ONLY")
	shot := func(name string, sc chatScene, more ...uiStep) {
		name = name + "-" + sc.String()
		if !strings.Contains(name, only) {
			return
		}
		t.Run(name, func(t *testing.T) {
			runChatScene(t, sc, append(more, stepSettled(10), stepShot(dir, name))...)
		})
	}
	for _, dark := range []bool{true, false} {
		// The message column from the window minimum up.
		for _, w := range []int{701, 720, 800, 1280} {
			for _, p := range []int{80, 100, 150} {
				shot("column", chatScene{"m3", fake.M3DirectID, w, 600, p, dark})
			}
		}
		shot("column-group", chatScene{"m5", fake.M5GroupID, 701, 700, 100, dark})
		shot("column-info", chatScene{"m5", fake.M5GroupID, 1280, 700, 100, dark}, stepOpenInfo, stepInfoLoaded)
		shot("column-media", chatScene{"m4", fake.M4ChatID, 701, 900, 100, dark})
		shot("column-media", chatScene{"m4", fake.M4ChatID, 701, 900, 150, dark})
		// Bubble caps at a UI scale.
		shot("caps", chatScene{"m3", fake.M3GroupID, 1280, 800, 150, dark})
		shot("caps", chatScene{"m3", fake.M3GroupID, 853, 800, 100, dark})
		shot("caps", chatScene{"m3", fake.M3GroupID, 1280, 800, 80, dark})
		// Go-sized widgets of the sidebar and the chat at the scale's ends.
		for _, p := range []int{80, 100, 150} {
			shot("sweep-media", chatScene{"m4", fake.M4ChatID, 1280, 1000, p, dark})
			shot("sweep-media-top", chatScene{"m4", fake.M4ChatID, 1280, 1000, p, dark}, stepScrollTop)
			shot("sweep-group", chatScene{"m4", fake.M4GroupID, 1280, 1000, p, dark})
			shot("sweep-polls", chatScene{"m6", fake.M6GroupID, 1280, 1000, p, dark})
			shot("sweep-m3", chatScene{"m3", fake.M3GroupID, 1280, 1000, p, dark}, stepScrollTop)
			shot("sweep-status", chatScene{"m5", "", 1280, 800, p, dark}, stepTab(statusTabID), stepSettled(20))
			shot("sweep-chatlist", chatScene{"m5", "", 1280, 1060, p, dark}, stepSettled(20))
			shot("sweep-communities", chatScene{"m5", "", 1280, 800, p, dark}, stepTab(communitiesTabID), stepSettled(20))
			shot("sweep-channels", chatScene{"m5", "", 1280, 800, p, dark}, stepTab(channelsTabID), stepSettled(20))
		}
		// A draft longer than the composer's maximum height, with the
		// caret at the top and at the end.
		for _, p := range []int{100, 150} {
			shot("draft-top", chatScene{"m3", fake.M3GroupID, 1280, 800, p, dark}, stepDraft(false)...)
			shot("draft-end", chatScene{"m3", fake.M3GroupID, 1280, 800, p, dark}, stepDraft(true)...)
		}
		// The info panel: beside the chat, and covering it.
		for _, p := range []int{80, 100, 150} {
			shot("info", chatScene{"m5", fake.M5GroupID, 1280, 800, p, dark}, stepOpenInfo, stepInfoLoaded, stepSettled(40))
		}
	}
}

// The renders directory is made when it is missing: every test that writes
// a render can be the first to run with $W4L_CHAT_SHOTS set.
func TestShotsDirIsCreated(t *testing.T) {
	isDir := func(path string) bool {
		st, err := os.Stat(path)
		return err == nil && st.IsDir()
	}
	t.Setenv("W4L_CHAT_SHOTS", "")
	if got := shotsDir(t); got != "" {
		t.Errorf("shotsDir without the variable = %q", got)
	}
	if got := shotsDirOrTemp(t); !isDir(got) {
		t.Errorf("shotsDirOrTemp without the variable = %q, not a directory", got)
	}
	want := filepath.Join(t.TempDir(), "not", "there", "yet")
	t.Setenv("W4L_CHAT_SHOTS", want)
	if got := shotsDir(t); got != want || !isDir(want) {
		t.Errorf("shotsDir = %q (a directory: %v), want %q made", got, isDir(want), want)
	}
	if got := shotsDirOrTemp(t); got != want {
		t.Errorf("shotsDirOrTemp = %q, want %q", got, want)
	}
	// Made already: no error the second time.
	if got := shotsDir(t); got != want {
		t.Errorf("shotsDir again = %q", got)
	}
}
