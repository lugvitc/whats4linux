package gtkui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWillUseCairo(t *testing.T) {
	auto := Options{AutoRenderer: true, Width: 1280, Height: 800}
	for _, c := range []struct {
		name string
		env  map[string]string
		opts Options
		hint string
		want bool
	}{
		{"GSK_RENDERER=cairo", map[string]string{envGSKRenderer: "cairo"}, Options{}, "", true},
		{"GSK_RENDERER=cairo beats a gl hint", map[string]string{envGSKRenderer: "cairo"}, auto, rendererGL, true},
		{"GSK_RENDERER=gl", map[string]string{envGSKRenderer: "gl"}, auto, rendererCairo, false},
		{"GSK_RENDERER=vulkan", map[string]string{envGSKRenderer: "vulkan"}, auto, rendererCairo, false},
		{"GSK_RENDERER empty", map[string]string{envGSKRenderer: ""}, auto, rendererCairo, false},
		{"GSK_RENDERER=CAIRO", map[string]string{envGSKRenderer: "CAIRO"}, auto, rendererGL, true},
		{"GSK_RENDERER=Cairo", map[string]string{envGSKRenderer: "Cairo"}, Options{}, "", true},
		{"GSK_RENDERER=cairo2", map[string]string{envGSKRenderer: "cairo2"}, auto, rendererCairo, false},
		{"auto, cairo hint", nil, auto, rendererCairo, true},
		{"auto, gl hint", nil, auto, rendererGL, false},
		{"auto, no hint", nil, auto, "", false},
		{"auto, junk hint", nil, auto, "cairo!", false},
		{"auto, default size (0x0)", nil, Options{AutoRenderer: true}, rendererCairo, true},
		{"auto, window too wide", nil, Options{AutoRenderer: true, Width: autoMaxWidth + 1, Height: 800}, rendererCairo, false},
		{"auto, window too tall", nil, Options{AutoRenderer: true, Width: 1280, Height: autoMaxHeight + 1}, rendererCairo, false},
		{"not auto", nil, Options{Width: 1280, Height: 800}, rendererCairo, false},
	} {
		lookup := func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }
		if got := c.opts.WillUseCairo(lookup, c.hint); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRendererHintReadWrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "renderer_hint")
	if ReadRendererHint(p) != "" || ReadRendererHint("") != "" {
		t.Fatal("missing hint read as a renderer")
	}
	for _, r := range []string{rendererCairo, rendererGL} {
		if err := writeRendererHint(p, r); err != nil {
			t.Fatal(err)
		}
		if got := ReadRendererHint(p); got != r {
			t.Fatalf("read %q after writing %q", got, r)
		}
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("hint mode %v, %v", fi.Mode(), err)
	}
	if fi, err := os.Stat(filepath.Dir(p)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("hint dir mode %v, %v", fi.Mode(), err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("temp files left: %v", ents)
	}

	put := func(name, content string) string {
		q := filepath.Join(dir, name)
		if err := os.WriteFile(q, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return q
	}
	for name, content := range map[string]string{
		"spaces": "  cairo \n",
		"bare":   "gl",
	} {
		if ReadRendererHint(put(name, content)) == "" {
			t.Errorf("%s: %q not read", name, content)
		}
	}
	for name, content := range map[string]string{
		"empty":     "",
		"vulkan":    "vulkan",
		"upper":     "CAIRO",
		"two words": "cairo gl",
		"too large": strings.Repeat(" ", rendererHintMx) + "cairo",
		"binary":    "\x00cairo",
	} {
		if got := ReadRendererHint(put(name, content)); got != "" {
			t.Errorf("%s: %q read as %q", name, content, got)
		}
	}
	// Symlinks and non-regular files are not followed.
	target := put("target", "cairo")
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if ReadRendererHint(link) != "" {
		t.Fatal("symlinked hint followed")
	}
	if ReadRendererHint(dir) != "" {
		t.Fatal("directory read as a hint")
	}
	// Unreadable.
	locked := put("locked", "cairo")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 && ReadRendererHint(locked) != "" {
		t.Fatal("unreadable hint read")
	}
}

func TestWriteRendererHintErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The directory cannot be made (a file is in the way).
	if err := writeRendererHint(filepath.Join(file, "renderer_hint"), rendererGL); err == nil {
		t.Fatal("wrote under a file")
	}
	// The rename fails (a directory holds the name): no temp file is left.
	target := filepath.Join(dir, "hintdir")
	if err := os.MkdirAll(filepath.Join(target, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRendererHint(target, rendererGL); err == nil {
		t.Fatal("renamed over a directory")
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("temp file %s left behind", e.Name())
		}
	}
	// The directory is not writable: CreateTemp fails.
	ro := filepath.Join(dir, "ro")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := writeRendererHint(filepath.Join(ro, "renderer_hint"), rendererGL); err == nil {
			t.Fatal("wrote into a read-only directory")
		}
	}
}

func TestRememberRenderer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "renderer_hint")
	(&Options{}).rememberRenderer(rendererGL) // no hint file: nothing
	o := &Options{RendererHint: p}
	o.rememberRenderer(rendererCairo)
	if ReadRendererHint(p) != rendererCairo {
		t.Fatal("pick not remembered")
	}
	fi1, _ := os.Stat(p)
	o.rememberRenderer(rendererCairo) // unchanged: not rewritten
	if fi2, _ := os.Stat(p); !os.SameFile(fi1, fi2) {
		t.Fatal("unchanged pick rewritten")
	}
	o.rememberRenderer(rendererGL)
	if ReadRendererHint(p) != rendererGL {
		t.Fatal("changed pick not remembered")
	}
	// A failing write is logged, not fatal.
	bad := &Options{RendererHint: filepath.Join(p, "under-a-file")}
	bad.rememberRenderer(rendererGL)
}

func TestUnsetInitEnv(t *testing.T) {
	var unset []string
	unsetInitEnv([]string{"A", "B"}, func(k string) error {
		unset = append(unset, k)
		if k == "A" {
			return errors.New("nope") // logged; B is still unset
		}
		return nil
	})
	if !slices.Equal(unset, []string{"A", "B"}) {
		t.Fatalf("unset %v", unset)
	}
	unsetInitEnv(nil, func(string) error { t.Fatal("unset with no keys"); return nil })
}

// With GL off for the run (a Cairo guess), the automatic pick stays on
// Cairo even when the screens want GL, and the GL pick is remembered for
// the next start.
func TestApplyAutoRendererGLDisabled(t *testing.T) {
	t.Setenv(envGSKRenderer, "")
	os.Unsetenv(envGSKRenderer)
	hint := filepath.Join(t.TempDir(), "renderer_hint")
	if err := writeRendererHint(hint, rendererCairo); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	set := func(k, v string) error { env[k] = v; return nil }
	hidpi := func() []monitorInfo { return []monitorInfo{{scale: 2, width: 1440, height: 900}} }
	fhd := func() []monitorInfo { return []monitorInfo{{scale: 1, width: 1920, height: 1080}} }

	o := Options{AutoRenderer: true, Width: 1280, Height: 800, GLDisabled: true, RendererHint: hint}
	o.applyAutoRenderer(hidpi, set)
	if env[envGSKRenderer] != rendererCairo || ReadRendererHint(hint) != rendererGL {
		t.Fatalf("GL off, HiDPI: env %v, hint %q", env, ReadRendererHint(hint))
	}
	// GL on (the next start): the pick is used as is.
	o = Options{AutoRenderer: true, Width: 1280, Height: 800, RendererHint: hint}
	o.applyAutoRenderer(hidpi, set)
	if env[envGSKRenderer] != rendererGL {
		t.Fatalf("GL on, HiDPI: env %v", env)
	}
	// Back on a 1080p screen: Cairo, remembered.
	o.applyAutoRenderer(fhd, set)
	if env[envGSKRenderer] != rendererCairo || ReadRendererHint(hint) != rendererCairo {
		t.Fatalf("1080p: env %v hint %q", env, ReadRendererHint(hint))
	}
	// GL off and Cairo wanted: Cairo.
	o = Options{AutoRenderer: true, Width: 1280, Height: 800, GLDisabled: true, RendererHint: hint}
	o.applyAutoRenderer(fhd, set)
	if env[envGSKRenderer] != rendererCairo {
		t.Fatalf("GL off, 1080p: env %v", env)
	}
	// A large window (e.g. a --size screenshot) picks GL for this run but
	// remembers what the screens want, so the next normal start keeps its
	// Cairo guess.
	o = Options{AutoRenderer: true, Width: autoMaxWidth + 1, Height: autoMaxHeight + 1, RendererHint: hint}
	o.applyAutoRenderer(fhd, set)
	if env[envGSKRenderer] != rendererGL || ReadRendererHint(hint) != rendererCairo {
		t.Fatalf("large window: env %v hint %q", env, ReadRendererHint(hint))
	}
	// The user's GSK_RENDERER: nothing is remembered.
	t.Setenv(envGSKRenderer, "vulkan")
	o = Options{AutoRenderer: true, RendererHint: hint}
	o.applyAutoRenderer(hidpi, set)
	if ReadRendererHint(hint) != rendererCairo {
		t.Fatal("hint rewritten under the user's renderer")
	}
}
