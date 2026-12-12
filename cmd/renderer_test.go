package cmd

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/urfave/cli"

	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

func TestApplyDefaultRenderer(t *testing.T) {
	for _, c := range []struct {
		name   string
		env    map[string]string
		setErr error
		want   string // value after; "<unset>" = still unset
		err    bool
	}{
		{"unset gets the default", nil, nil, defaultRenderer, false},
		{"user renderer kept", map[string]string{envRenderer: "vulkan"}, nil, "vulkan", false},
		{"cairo kept", map[string]string{envRenderer: "cairo"}, nil, "cairo", false},
		{"empty means GTK's own choice", map[string]string{envRenderer: ""}, nil, "", false},
		{"set failure reported", nil, errors.New("no env"), "<unset>", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{}
			for k, v := range c.env {
				env[k] = v
			}
			lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
			set := func(k, v string) error {
				if c.setErr != nil {
					return c.setErr
				}
				env[k] = v
				return nil
			}
			didSet, err := applyDefaultRenderer(lookup, set)
			if (err != nil) != c.err {
				t.Fatalf("err %v", err)
			}
			if wantSet := c.want == defaultRenderer && c.env == nil; didSet != wantSet {
				t.Fatalf("set = %v, want %v", didSet, wantSet)
			}
			got, ok := env[envRenderer]
			if !ok {
				got = "<unset>"
			}
			if got != c.want {
				t.Fatalf("%s = %q, want %q", envRenderer, got, c.want)
			}
		})
	}
	if defaultRenderer == "" {
		t.Fatalf("default renderer %q", defaultRenderer)
	}
}

// The root action applies the default before any UI starts, and a failure
// to set it does not stop the app.
func TestRunAppliesRenderer(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(envRenderer, "")
	if err := os.Unsetenv(envRenderer); err != nil {
		t.Fatal(err)
	}
	var seen string
	runs := stubFakeUI(t, 0)
	prevRun := runFakeUI
	runFakeUI = func(b model.Backend, opts gtkui.Options) int {
		seen = os.Getenv(envRenderer)
		return prevRun(b, opts)
	}
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	if seen != defaultRenderer || len(*runs) != 1 {
		t.Fatalf("renderer at UI start %q, runs %d", seen, len(*runs))
	}
	// The UI is told to unset it again (children must not inherit it).
	if te := (*runs)[0].TransientEnv; len(te) != 1 || te[0] != envRenderer {
		t.Fatalf("transient env %v", te)
	}
	// A renderer the user chose is theirs: not transient.
	t.Setenv(envRenderer, "vulkan")
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	if te := (*runs)[1].TransientEnv; len(te) != 0 || seen != "vulkan" {
		t.Fatalf("user renderer: transient env %v, seen %q", te, seen)
	}

	if err := os.Unsetenv(envRenderer); err != nil {
		t.Fatal(err)
	}
	prevErr := cli.ErrWriter
	cli.ErrWriter = io.Discard
	t.Cleanup(func() { cli.ErrWriter = prevErr })
	prevSet := setEnv
	setEnv = func(string, string) error { return errors.New("read-only env") }
	t.Cleanup(func() { setEnv = prevSet })
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	if len(*runs) != 3 || len((*runs)[2].TransientEnv) != 0 {
		t.Fatalf("UI not started after a renderer error, or transient env set: %+v", *runs)
	}
}
