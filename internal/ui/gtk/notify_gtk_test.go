// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"os"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Variables set only to configure GTK are unset once the first window is
// realized (not before), so launched apps do not inherit them.
func TestScrubEnvAfterRealize(t *testing.T) {
	testUI(t)
	const probe = "W4L_TEST_TRANSIENT"
	t.Setenv(probe, "x")
	t.Setenv(envNotifyBackend, notifyFallbackBackend)
	app := gtk.NewApplication(AppID+".scrub", gio.ApplicationNonUnique)
	if err := app.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	u := &ui{app: app, window: gtk.NewApplicationWindow(app),
		opts: Options{TransientEnv: []string{probe, envNotifyBackend}}}
	defer u.window.Destroy()
	u.scrubEnv()
	if os.Getenv(probe) != "x" || os.Getenv(envNotifyBackend) == "" {
		t.Fatal("unset before the window was realized")
	}
	u.window.Realize()
	if _, ok := os.LookupEnv(probe); ok {
		t.Fatal("transient variable kept after realize")
	}
	if _, ok := os.LookupEnv(envNotifyBackend); ok {
		t.Fatal("notification backend variable kept after realize")
	}
	if u.opts.TransientEnv != nil {
		t.Fatal("transient list not cleared")
	}
	// Nothing transient: a no-op.
	t.Setenv(probe, "y")
	u.scrubEnv()
	if os.Getenv(probe) != "y" {
		t.Fatal("unrelated variable unset")
	}
}
