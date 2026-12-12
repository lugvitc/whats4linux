package cmd

import (
	"os"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

// L8: the UI picks the renderer (Auto) only when the user did not set
// GSK_RENDERER; any value, even "", is the user's choice.
func TestAutoRenderer(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"unset: auto", nil, true},
		{"user renderer kept", map[string]string{envRenderer: "vulkan"}, false},
		{"cairo kept", map[string]string{envRenderer: "cairo"}, false},
		{"empty means GTK's own choice", map[string]string{envRenderer: ""}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			lookup := func(k string) (string, bool) { v, ok := c.env[k]; return v, ok }
			if got := autoRenderer(lookup); got != c.want {
				t.Fatalf("auto = %v, want %v", got, c.want)
			}
		})
	}
}

// The root action asks the UI for the automatic renderer when
// GSK_RENDERER is unset and sets nothing in the environment itself.
func TestRunAppliesRenderer(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv(envRenderer, "")
	if err := os.Unsetenv(envRenderer); err != nil {
		t.Fatal(err)
	}
	var seen string
	var seenSet bool
	runs := stubFakeUI(t, 0)
	prevRun := runFakeUI
	runFakeUI = func(b model.Backend, opts gtkui.Options) int {
		seen, seenSet = os.LookupEnv(envRenderer)
		return prevRun(b, opts)
	}
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	if seenSet || len(*runs) != 1 || !(*runs)[0].AutoRenderer || len((*runs)[0].TransientEnv) != 0 {
		t.Fatalf("auto: env %q (set %v), runs %+v", seen, seenSet, *runs)
	}
	// A renderer the user chose is theirs.
	t.Setenv(envRenderer, "vulkan")
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	if (*runs)[1].AutoRenderer || seen != "vulkan" {
		t.Fatalf("user renderer: %+v, seen %q", (*runs)[1], seen)
	}
}
