package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/backend"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

// hintAt writes a renderer hint file holding r and returns its path.
func hintAt(t *testing.T, r string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), rendererHintFile)
	if err := os.WriteFile(p, []byte(r+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// GDK_DISABLE=gl,vulkan only when Cairo is known to draw the run; the user's
// GDK_DISABLE and GPU renderers are never overridden.
func TestApplyGLDisable(t *testing.T) {
	cairoHint, glHint := hintAt(t, "cairo"), hintAt(t, "gl")
	missing := filepath.Join(t.TempDir(), "none")
	for _, c := range []struct {
		name string
		env  map[string]string
		opts gtkui.Options
		hint string
		want bool
	}{
		{"user cairo", map[string]string{envRenderer: "cairo"}, gtkui.Options{}, "", true},
		{"user cairo, auto flag ignored", map[string]string{envRenderer: "cairo"}, gtkui.Options{AutoRenderer: true}, glHint, true},
		{"user gl", map[string]string{envRenderer: "gl"}, gtkui.Options{}, cairoHint, false},
		{"user vulkan", map[string]string{envRenderer: "vulkan"}, gtkui.Options{}, "", false},
		{"user ngl", map[string]string{envRenderer: "ngl"}, gtkui.Options{}, "", false},
		{"user empty renderer: GTK's default", map[string]string{envRenderer: ""}, gtkui.Options{AutoRenderer: true}, cairoHint, false},
		{"Cairo in other case: GSK matches ignoring case", map[string]string{envRenderer: "Cairo"}, gtkui.Options{}, "", true},
		{"CAIRO", map[string]string{envRenderer: "CAIRO"}, gtkui.Options{AutoRenderer: true}, glHint, true},
		{"cairo with spaces", map[string]string{envRenderer: " cairo"}, gtkui.Options{}, "", false},
		{"user GDK_DISABLE kept", map[string]string{envRenderer: "cairo", gtkui.EnvGDKDisable: "vulkan"}, gtkui.Options{}, "", false},
		{"user empty GDK_DISABLE kept", map[string]string{envRenderer: "cairo", gtkui.EnvGDKDisable: ""}, gtkui.Options{}, "", false},
		{"auto, last pick cairo", nil, gtkui.Options{AutoRenderer: true}, cairoHint, true},
		{"auto, last pick gl", nil, gtkui.Options{AutoRenderer: true}, glHint, false},
		{"auto, no hint file", nil, gtkui.Options{AutoRenderer: true}, missing, false},
		{"auto, no hint (fake run)", nil, gtkui.Options{AutoRenderer: true}, "", false},
		{"auto, window too wide for cairo", nil, gtkui.Options{AutoRenderer: true, Width: 2000, Height: 800}, cairoHint, false},
		{"auto, window too tall for cairo", nil, gtkui.Options{AutoRenderer: true, Width: 1280, Height: 1300}, cairoHint, false},
		{"auto, window at the bound", nil, gtkui.Options{AutoRenderer: true, Width: 1920, Height: 1200}, cairoHint, true},
		{"not auto, nothing set: GTK's default", nil, gtkui.Options{}, cairoHint, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{}
			for k, v := range c.env {
				env[k] = v
			}
			lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
			setenv := func(k, v string) error { env[k] = v; return nil }
			var logged []string
			debugf := func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
			opts := c.opts
			applyGLDisable(&opts, c.hint, lookup, setenv, debugf)
			if opts.RendererHint != c.hint {
				t.Fatalf("RendererHint = %q, want %q", opts.RendererHint, c.hint)
			}
			if !c.want {
				if opts.GLDisabled || len(opts.InitEnv) != 0 || len(logged) != 0 {
					t.Fatalf("applied: opts %+v, logged %q", opts, logged)
				}
				if v, ok := env[gtkui.EnvGDKDisable]; ok && v != c.env[gtkui.EnvGDKDisable] {
					t.Fatalf("GDK_DISABLE changed to %q", v)
				}
				return
			}
			if env[gtkui.EnvGDKDisable] != gtkui.GDKDisableGPU || !opts.GLDisabled || !slices.Equal(opts.InitEnv, []string{gtkui.EnvGDKDisable}) {
				t.Fatalf("not applied: env %v opts %+v", env, opts)
			}
			if len(logged) != 1 || !strings.Contains(logged[0], "GDK_DISABLE=gl,vulkan") {
				t.Fatalf("logged %q, want one line", logged)
			}
		})
	}
}

// A failing setenv leaves GL on (and says so at debug level).
func TestApplyGLDisableSetenvFails(t *testing.T) {
	var logged []string
	opts := gtkui.Options{}
	applyGLDisable(&opts, "", func(k string) (string, bool) {
		if k == envRenderer {
			return "cairo", true
		}
		return "", false
	}, func(string, string) error { return errors.New("read-only") },
		func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) })
	if opts.GLDisabled || len(opts.InitEnv) != 0 || len(logged) != 1 || !strings.Contains(logged[0], "read-only") {
		t.Fatalf("opts %+v logged %q", opts, logged)
	}
}

// stubEnv routes lookupEnv/setEnv through a map for one test.
func stubEnv(t *testing.T, env map[string]string) {
	t.Helper()
	prevLookup, prevSet := lookupEnv, setEnv
	t.Cleanup(func() { lookupEnv, setEnv = prevLookup, prevSet })
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	setEnv = func(k, v string) error { env[k] = v; return nil }
}

// A fake run with GSK_RENDERER=cairo turns GL off; it has no hint file.
func TestRunFakeDisablesGLUnderCairo(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	env := map[string]string{envRenderer: "cairo"}
	stubEnv(t, env)
	runs := stubFakeUI(t, 0)
	if code := runFake(gtkConfig{scenario: "empty", seed: 1}); code != 0 {
		t.Fatalf("code %d", code)
	}
	o := (*runs)[0]
	if !o.GLDisabled || o.RendererHint != "" || !slices.Equal(o.InitEnv, []string{gtkui.EnvGDKDisable}) || env[gtkui.EnvGDKDisable] != gtkui.GDKDisableGPU {
		t.Fatalf("opts %+v env %v", o, env)
	}
	// Auto (no GSK_RENDERER): no guess without a hint, GL stays on.
	delete(env, envRenderer)
	delete(env, gtkui.EnvGDKDisable)
	if code := runFake(gtkConfig{scenario: "empty", seed: 1, opts: gtkui.Options{AutoRenderer: true}}); code != 0 {
		t.Fatalf("code %d", code)
	}
	if o := (*runs)[1]; o.GLDisabled || len(o.InitEnv) != 0 {
		t.Fatalf("auto fake run: opts %+v", o)
	}
	if _, set := env[gtkui.EnvGDKDisable]; set {
		t.Fatal("GDK_DISABLE set for an auto fake run")
	}
}

// The real run guesses from <cache>/whats4linux/renderer_hint, after the
// saved renderer preference.
func TestStartRealDisablesGL(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	orig := misc.ConfigDir
	t.Cleanup(func() { misc.ConfigDir = orig })
	misc.ConfigDir = t.TempDir()
	runs := stubSeams(t, 0)
	newBackend = func(backend.Options) (model.Backend, error) { return nil, errors.New("no backend in tests") }
	hint := filepath.Join(cache, misc.APP_NAME, rendererHintFile)
	if err := os.MkdirAll(filepath.Dir(hint), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hint, []byte("cairo"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	stubEnv(t, env)
	startReal(gtkConfig{opts: gtkui.Options{AutoRenderer: true}})
	o := (*runs)[0]
	if o.RendererHint != hint || !o.GLDisabled || env[gtkui.EnvGDKDisable] != gtkui.GDKDisableGPU {
		t.Fatalf("opts %+v env %v", o, env)
	}
	// The saved preference "gl" beats the hint: GL stays on.
	if err := os.WriteFile(filepath.Join(misc.ConfigDir, "app_settings.json"), []byte(`{"renderer":"gl"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	clear(env)
	startReal(gtkConfig{opts: gtkui.Options{AutoRenderer: true}})
	if o := (*runs)[1]; o.GLDisabled || env[envRenderer] != "gl" {
		t.Fatalf("pref gl: opts %+v env %v", o, env)
	}
	if _, set := env[gtkui.EnvGDKDisable]; set {
		t.Fatal("GDK_DISABLE set with the GL renderer preferred")
	}
}
