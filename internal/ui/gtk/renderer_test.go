package gtkui

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// L8: Auto = Cairo only on scale-1 screens no larger than 1920×1200 with a
// window that fits; GL on HiDPI or large screens or windows.
func TestAutoRendererChoice(t *testing.T) {
	fhd := monitorInfo{scale: 1, width: 1920, height: 1080}
	for _, c := range []struct {
		name string
		mons []monitorInfo
		w, h int
		want string
	}{
		{"one 1080p screen", []monitorInfo{fhd}, 1280, 800, rendererCairo},
		{"two scale-1 screens", []monitorInfo{fhd, {scale: 1, width: 1920, height: 1200}}, 1280, 800, rendererCairo},
		{"no monitor known", nil, 1280, 800, rendererCairo},
		{"HiDPI 2x", []monitorInfo{{scale: 2, width: 1440, height: 900}}, 1280, 800, rendererGL},
		{"fractional 1.25", []monitorInfo{{scale: 1.25, width: 1536, height: 864}}, 1280, 800, rendererGL},
		{"one HiDPI among scale-1", []monitorInfo{fhd, {scale: 2, width: 1920, height: 1080}}, 1280, 800, rendererGL},
		{"wide 2560x1440 at scale 1", []monitorInfo{{scale: 1, width: 2560, height: 1440}}, 1280, 800, rendererGL},
		{"tall 1920x1201", []monitorInfo{{scale: 1, width: 1920, height: 1201}}, 1280, 800, rendererGL},
		{"window wider than the bound", []monitorInfo{fhd}, 1921, 800, rendererGL},
		{"window taller than the bound", []monitorInfo{fhd}, 1280, 1201, rendererGL},
		{"window exactly at the bound", []monitorInfo{fhd}, 1920, 1200, rendererCairo},
	} {
		if got := autoRenderer(c.mons, c.w, c.h); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestApplyAutoRenderer(t *testing.T) {
	t.Setenv(envGSKRenderer, "")
	os.Unsetenv(envGSKRenderer)
	env := map[string]string{}
	set := func(k, v string) error { env[k] = v; return nil }
	hidpi := func() []monitorInfo { return []monitorInfo{{scale: 2, width: 1440, height: 900}} }

	// Off: nothing happens.
	o := Options{Width: 1280, Height: 800}
	o.applyAutoRenderer(hidpi, set)
	if len(env) != 0 || len(o.TransientEnv) != 0 {
		t.Fatalf("applied while off: %v %v", env, o.TransientEnv)
	}
	// On: picked and transient.
	o.AutoRenderer = true
	o.applyAutoRenderer(hidpi, set)
	if env[envGSKRenderer] != rendererGL || !slices.Equal(o.TransientEnv, []string{envGSKRenderer}) {
		t.Fatalf("auto: %v %v", env, o.TransientEnv)
	}
	// The user's GSK_RENDERER wins.
	t.Setenv(envGSKRenderer, "vulkan")
	o2 := Options{AutoRenderer: true}
	o2.applyAutoRenderer(hidpi, func(string, string) error { t.Fatal("overrode the user's renderer"); return nil })
	if len(o2.TransientEnv) != 0 {
		t.Fatal("user renderer marked transient")
	}
	// A setenv failure is logged and nothing is marked transient.
	os.Unsetenv(envGSKRenderer)
	o3 := Options{AutoRenderer: true}
	o3.applyAutoRenderer(hidpi, func(string, string) error { return errors.New("read-only") })
	if len(o3.TransientEnv) != 0 {
		t.Fatal("failed setenv marked transient")
	}
}

func TestWaylandCairoRedraw(t *testing.T) {
	for _, tc := range []struct {
		display, renderer string
		override          bool
		want              bool
	}{
		{"GdkWaylandDisplay", "cairo", false, true},
		{"GdkWaylandDisplay", "Cairo", false, true},
		{"GdkWaylandDisplay", "cairo", true, false},
		{"GdkWaylandDisplay", "gl", false, false},
		{"GdkWaylandDisplay", "vulkan", false, false},
		{"GdkWaylandDisplay", "", false, false},
		{"GdkX11Display", "cairo", false, false},
	} {
		opts := Options{TransientEnv: []string{envGSKRenderer}}
		env := map[string]string{envGSKRenderer: tc.renderer}
		if tc.override {
			env[envGSKDebug] = ""
		}
		lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
		opts.configureRedraw(tc.display, lookup, func(k, v string) error { env[k] = v; return nil })
		if (env[envGSKDebug] == "full-redraw") != tc.want || slices.Contains(opts.TransientEnv, envGSKDebug) != tc.want {
			t.Fatalf("case %+v: environment %v, transient %v", tc, env, opts.TransientEnv)
		}
	}
}
