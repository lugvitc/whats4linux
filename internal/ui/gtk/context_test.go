package gtkui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/lugvitc/whats4linux/internal/model"
)

// queuePoster returns a poster whose scheduler queues work instead of
// running it, plus a func that drains the queue (simulating the main loop).
func queuePoster() (*poster, func()) {
	var mu sync.Mutex
	var queue []func()
	p := newPoster(func(f func()) {
		mu.Lock()
		queue = append(queue, f)
		mu.Unlock()
	})
	drain := func() {
		mu.Lock()
		q := queue
		queue = nil
		mu.Unlock()
		for _, f := range q {
			f()
		}
	}
	return p, drain
}

func TestPostRunsBeforeShutdown(t *testing.T) {
	p, drain := queuePoster()
	called := 0
	p.post(func() { called++ })
	drain()
	if called != 1 {
		t.Fatalf("called %d times, want 1", called)
	}
}

func TestPostAfterShutdownIsNoop(t *testing.T) {
	p, drain := queuePoster()
	called := false
	p.shutdown()
	p.post(func() { called = true })
	drain()
	if called {
		t.Fatal("f ran after shutdown")
	}
}

func TestPostQueuedThenShutdownIsDropped(t *testing.T) {
	p, drain := queuePoster()
	called := false
	p.post(func() { called = true })
	p.shutdown()
	drain()
	if called {
		t.Fatal("f queued before shutdown ran after shutdown")
	}
}

func TestPostNilFuncIgnored(t *testing.T) {
	p, drain := queuePoster()
	p.post(nil)
	drain() // must not panic
}

func TestShutdownIdempotentAndConcurrent(t *testing.T) {
	p, drain := queuePoster()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); p.post(func() {}) }()
		go func() { defer wg.Done(); p.shutdown() }()
	}
	wg.Wait()
	drain()
	p.shutdown()
}

func TestCSSConcatOrderAndAssets(t *testing.T) {
	fsys := fstest.MapFS{
		"sidebar.css":  {Data: []byte("/* sidebar */")},
		"base.css":     {Data: []byte("a { background: url(\"@ASSETS@/x.png\"); }")},
		"login.css":    {Data: []byte("/* login @ASSETS@ */")},
		"chat.css":     {Data: []byte("/* chat */")},
		"notes.txt":    {Data: []byte("not css")},
		"dir.css/x.go": {Data: []byte("nested")},
	}
	got, err := buildCSS(fsys, "/cache/assets")
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"background", "/* chat */", "/* login", "/* sidebar */"}
	last := -1
	for _, s := range order {
		i := strings.Index(got, s)
		if i < 0 {
			t.Fatalf("missing %q in %q", s, got)
		}
		if i <= last {
			t.Fatalf("%q out of order in %q", s, got)
		}
		last = i
	}
	if strings.Contains(got, "@ASSETS@") {
		t.Fatalf("placeholder not replaced: %q", got)
	}
	if !strings.Contains(got, `url("/cache/assets/x.png")`) || !strings.Contains(got, "login /cache/assets */") {
		t.Fatalf("assets dir not substituted: %q", got)
	}
	if strings.Contains(got, "not css") || strings.Contains(got, "nested") {
		t.Fatalf("non-css content included: %q", got)
	}
}

func TestCSSNoFilesIsError(t *testing.T) {
	if _, err := buildCSS(fstest.MapFS{"a.txt": {Data: []byte("x")}}, "/a"); err == nil {
		t.Fatal("want error for directory without css")
	}
}

func TestCSSUnreadableDirIsError(t *testing.T) {
	if _, err := buildCSS(os.DirFS(filepath.Join(t.TempDir(), "missing")), "/a"); err == nil {
		t.Fatal("want error for missing directory")
	}
}

func TestEmbeddedCSSBuilds(t *testing.T) {
	got, err := embeddedCSS("/assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{
		"@define-color accent #21c063;", "@define-color accent_light #1daa61;", "@define-color muted #8696a0;",
		"@define-color panel_dark #161717;", "@define-color canvas_dark #1d1e1e;",
		"@define-color sheet_dark #242525;", "@define-color dark_tertiary #2e2f2f;",
		"@define-color light_secondary #f0f2f5;", "@define-color dark_bg @panel_dark;",
		"@define-color dark_secondary @canvas_dark;", "@define-color sent_bg #d9fdd3;",
		"@define-color sent_bg_dark #144d37;", "@define-color recv_bg #ffffff;",
		"@define-color recv_bg_dark #242626;", "@define-color wallpaper #efeae2;",
		"@define-color wallpaper_dark #161717;", "@define-color badge_text #0a1014;",
	} {
		if !strings.Contains(got, tok) {
			t.Errorf("base.css missing %q", tok)
		}
	}
}

func TestWriteAssets(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "assets")
	for i := 0; i < 2; i++ { // second run exercises the "already up to date" path
		if err := writeAssets(dir); err != nil {
			t.Fatal(err)
		}
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v, want 0700", st.Mode().Perm())
	}
	for _, name := range []string{"bg-chat-tile.png", "bg-chat-tile-dark.png"} {
		want, _ := assetFS.ReadFile("assets/" + name)
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if len(want) == 0 || string(got) != string(want) {
			t.Fatalf("%s content mismatch", name)
		}
	}
	// A stale file is rewritten.
	stale := filepath.Join(dir, "bg-chat-tile.png")
	if err := os.WriteFile(stale, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAssets(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(stale); string(got) == "stale" {
		t.Fatal("stale asset not rewritten")
	}
}

func TestWriteAssetsErrorOnFileInPlace(t *testing.T) {
	base := t.TempDir()
	blocker := filepath.Join(base, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAssets(filepath.Join(blocker, "assets")); err == nil {
		t.Fatal("want error when parent is a file")
	}
}

func TestAssetsDirUsesXDGCache(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", tmp)
	got, err := assetsDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(tmp, "whats4linux", "assets"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestResolveDark(t *testing.T) {
	cases := []struct {
		mode   string
		scheme int
		want   bool
	}{
		{"light", schemeDark, false},
		{"dark", schemeLight, true},
		{"system", schemeDark, true},
		{"system", schemeLight, false},
		{"system", schemeDefault, false},
		{"system", schemeUnsupported, false},
		{"", schemeDark, true},
		{"bogus", schemeDark, true},
	}
	for _, c := range cases {
		if got := resolveDark(c.mode, c.scheme); got != c.want {
			t.Errorf("resolveDark(%q,%d)=%v want %v", c.mode, c.scheme, got, c.want)
		}
	}
}

func TestValidTheme(t *testing.T) {
	for _, ok := range []string{"", "system", "light", "dark"} {
		if !ValidTheme(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"Dark", "blue", " light"} {
		if ValidTheme(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestPageForEvent(t *testing.T) {
	cases := []struct {
		forced, current string
		ev              string
		want            string
	}{
		{"", "login", "logged_in", "main"},
		{"", "main", "logged_out", "login"},
		{"", "main", "timeout", "main"},
		{"", "login", "qr", "login"},
		{"", "main", "error", "login"},
		{"", "main", "connecting", "main"},
		{"", "main", "disconnected", "main"},
		{"", "login", "connected", "login"},
		{"login", "login", "logged_in", "login"},
		{"main", "main", "logged_out", "main"},
	}
	for _, c := range cases {
		if got := pageAfterStatus(c.forced, c.current, model.LoginStatus(c.ev)); got != c.want {
			t.Errorf("pageAfterStatus(%q,%q,%q)=%q want %q", c.forced, c.current, c.ev, got, c.want)
		}
	}
}

func TestEventChatID(t *testing.T) {
	m := &model.Message{ChatID: "m"}
	if got := eventChatID(model.Event{ChatID: "e", Message: m}); got != "m" {
		t.Fatalf("message chat id: got %q", got)
	}
	if got := eventChatID(model.Event{ChatID: "e"}); got != "e" {
		t.Fatalf("event chat id: got %q", got)
	}
	if got := eventChatID(model.Event{}); got != "" {
		t.Fatalf("empty: got %q", got)
	}
}

func TestOptionsDefaultsAndValidPage(t *testing.T) {
	o := Options{}.withDefaults()
	if o.Theme != "system" || o.Width != 1280 || o.Height != 800 {
		t.Fatalf("defaults %+v", o)
	}
	o = Options{Theme: "dark", Width: 10, Height: 20}.withDefaults()
	if o.Theme != "dark" || o.Width != 10 || o.Height != 20 {
		t.Fatalf("overrode explicit values %+v", o)
	}
	for _, p := range []string{"", "login", "main"} {
		if !ValidPage(p) {
			t.Errorf("%q should be valid", p)
		}
	}
	if ValidPage("chat") {
		t.Error("chat should be invalid")
	}
}

func TestSplitLines(t *testing.T) {
	if got := splitLines(""); got != nil {
		t.Fatalf("empty: %v", got)
	}
	if got := splitLines("\n"); got != nil {
		t.Fatalf("newline only: %v", got)
	}
	got := splitLines("1:2: a\n3:4: b\n")
	if len(got) != 2 || got[0] != "1:2: a" || got[1] != "3:4: b" {
		t.Fatalf("got %q", got)
	}
}

func TestDirURI(t *testing.T) {
	cases := map[string]string{
		"/home/u/.cache/whats4linux-native/assets": "file:///home/u/.cache/whats4linux-native/assets",
		"/tmp/with space/a#b":                      "file:///tmp/with%20space/a%23b",
	}
	for in, want := range cases {
		if got := dirURI(in); got != want {
			t.Errorf("dirURI(%q)=%q want %q", in, got, want)
		}
	}
}

func TestLatestRunsNewest(t *testing.T) {
	var l latest
	var mu sync.Mutex
	var ran []int
	block := make(chan struct{})
	started := make(chan struct{})
	l.run(func() { close(started); <-block; mu.Lock(); ran = append(ran, 1); mu.Unlock() })
	<-started
	// While 1 runs, 2 and 3 are submitted: 2 is superseded and skipped.
	done := make(chan struct{})
	l.run(func() { mu.Lock(); ran = append(ran, 2); mu.Unlock() })
	l.run(func() { mu.Lock(); ran = append(ran, 3); mu.Unlock(); close(done) })
	close(block)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("newest call never ran")
	}
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 2 || ran[0] != 1 || ran[1] != 3 {
		t.Fatalf("ran %v, want [1 3]", ran)
	}
}

func TestContextOptionalHooks(t *testing.T) {
	var nilCtx *Context
	nilCtx.setActiveChat("x") // no panic
	nilCtx.toast("x")
	(&Context{}).toast("x")
	(&Context{Backend: &stubBackend{}}).setActiveChat("x") // backend without the hook
	var got []string
	(&Context{Toast: func(s string) { got = append(got, s) }}).toast("hi")
	if len(got) != 1 || got[0] != "hi" {
		t.Fatalf("toast = %v", got)
	}
}

func TestAppFlags(t *testing.T) {
	if appFlags(Options{}) != gio.ApplicationNonUnique {
		t.Fatal("default run must not be unique (fake mode, tests)")
	}
	if appFlags(Options{Unique: true}) != gio.ApplicationDefaultFlags {
		t.Fatal("Unique run must register as the single instance")
	}
	if appFlags(Options{Unique: true, Screenshot: "x.png"}) != gio.ApplicationNonUnique {
		t.Fatal("screenshot runs must never hand over to a running instance")
	}
	if AppID != "net.lugvitc.whats4linux" {
		t.Fatalf("AppID = %q", AppID)
	}
}
