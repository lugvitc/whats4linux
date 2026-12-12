package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

func bootTestWrite(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "app_settings.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadBootPrefs(t *testing.T) {
	for _, c := range []struct {
		name, content, want string
	}{
		{"cairo", `{"renderer":"cairo","theme":"dark"}`, "cairo"},
		{"gl", `{"renderer":"gl"}`, "gl"},
		{"vulkan", `{"renderer":"vulkan"}`, "vulkan"},
		{"auto", `{"renderer":"auto"}`, "auto"},
		{"unknown", `{"renderer":"metal"}`, ""},
		{"ngl dropped", `{"renderer":"ngl"}`, ""},
		{"case matters", `{"renderer":"GL"}`, ""},
		{"wrong type", `{"renderer":3}`, ""},
		{"null", `{"renderer":null}`, ""},
		{"missing", `{"theme":"dark"}`, ""},
		{"bad JSON", `{"renderer":`, ""},
		{"not an object", `["gl"]`, ""},
		{"empty file", ``, ""},
		{"padded value", `{"renderer":" gl"}`, ""},
		{"invalid UTF-8", "{\"renderer\":\"g\xffl\"}", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := readBootPrefs(bootTestWrite(t, c.content)); got.Renderer != c.want {
				t.Fatalf("renderer %q, want %q", got.Renderer, c.want)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if got := readBootPrefs(filepath.Join(t.TempDir(), "none.json")); got != (bootPrefs{}) {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("symlink refused", func(t *testing.T) {
		target := bootTestWrite(t, `{"renderer":"gl"}`)
		link := filepath.Join(t.TempDir(), "app_settings.json")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if got := readBootPrefs(link); got.Renderer != "" {
			t.Fatalf("followed a symlink: %+v", got)
		}
	})
	t.Run("directory", func(t *testing.T) {
		if got := readBootPrefs(t.TempDir()); got.Renderer != "" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("fifo", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "fifo")
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Skip(err)
		}
		if got := readBootPrefs(p); got.Renderer != "" { // must not block either
			t.Fatalf("%+v", got)
		}
	})
	t.Run("2 MiB", func(t *testing.T) {
		big := `{"renderer":"gl","pad":"` + strings.Repeat("x", 2<<20) + `"}`
		if got := readBootPrefs(bootTestWrite(t, big)); got.Renderer != "" {
			t.Fatalf("read an oversized file: %+v", got)
		}
	})
	t.Run("exactly at the limit", func(t *testing.T) {
		head := `{"renderer":"gl","pad":"`
		body := head + strings.Repeat("x", bootPrefsMax-len(head)-2) + `"}`
		if len(body) != bootPrefsMax {
			t.Fatalf("len %d", len(body))
		}
		if got := readBootPrefs(bootTestWrite(t, body)); got.Renderer != "gl" {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		p := bootTestWrite(t, `{"renderer":"gl"}`)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		if os.Geteuid() == 0 {
			t.Skip("root reads anything")
		}
		if got := readBootPrefs(p); got.Renderer != "" {
			t.Fatalf("%+v", got)
		}
	})
}

func TestApplyDefaultRendererPreferred(t *testing.T) {
	type res struct {
		auto bool
		env  map[string]string
		tr   []string
	}
	for _, c := range []struct {
		name      string
		env       map[string]string
		preferred string
		failSet   bool
		want      res
	}{
		{"empty: auto", nil, "", false, res{true, map[string]string{}, nil}},
		{"auto", nil, "auto", false, res{true, map[string]string{}, nil}},
		{"cairo", nil, "cairo", false, res{false, map[string]string{envRenderer: "cairo"}, []string{envRenderer}}},
		{"gl", nil, "gl", false, res{false, map[string]string{envRenderer: "gl"}, []string{envRenderer}}},
		{"vulkan", nil, "vulkan", false, res{false, map[string]string{envRenderer: "vulkan"}, []string{envRenderer}}},
		{"unknown value is auto", nil, "metal", false, res{true, map[string]string{}, nil}},
		{"env set wins", map[string]string{envRenderer: "ngl"}, "cairo", false, res{false, map[string]string{envRenderer: "ngl"}, nil}},
		{"empty env is the user's", map[string]string{envRenderer: ""}, "gl", false, res{false, map[string]string{envRenderer: ""}, nil}},
		{"setenv fails: auto", nil, "gl", true, res{true, map[string]string{}, nil}},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{}
			for k, v := range c.env {
				env[k] = v
			}
			lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
			setenv := func(k, v string) error {
				if c.failSet {
					return syscall.EINVAL
				}
				env[k] = v
				return nil
			}
			opts := gtkui.Options{AutoRenderer: !c.want.auto} // must be overwritten
			applyDefaultRenderer(&opts, c.preferred, lookup, setenv)
			got := res{opts.AutoRenderer, env, opts.TransientEnv}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// The real run reads the saved renderer from <ConfigDir>/app_settings.json.
func TestBootRealOptions(t *testing.T) {
	orig := misc.ConfigDir
	t.Cleanup(func() { misc.ConfigDir = orig })
	misc.ConfigDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(misc.ConfigDir, "app_settings.json"), []byte(`{"renderer":"cairo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	prevLookup, prevSet := lookupEnv, setEnv
	t.Cleanup(func() { lookupEnv, setEnv = prevLookup, prevSet })
	env := map[string]string{}
	lookupEnv = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	setEnv = func(k, v string) error { env[k] = v; return nil }
	cfg := gtkConfig{opts: gtkui.Options{AutoRenderer: true}}
	bootRealOptions(&cfg)
	if cfg.opts.AutoRenderer || env[envRenderer] != "cairo" || !reflect.DeepEqual(cfg.opts.TransientEnv, []string{envRenderer}) {
		t.Fatalf("opts %+v env %v", cfg.opts, env)
	}
	// No file: the UI picks.
	misc.ConfigDir = t.TempDir()
	env = map[string]string{}
	cfg = gtkConfig{}
	bootRealOptions(&cfg)
	if !cfg.opts.AutoRenderer || len(env) != 0 {
		t.Fatalf("opts %+v env %v", cfg.opts, env)
	}
}
