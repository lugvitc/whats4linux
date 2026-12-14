// Excluded from -race builds; see sidebar_gtk_test.go for why.

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// dumpTree renders a widget tree as indented lines: GType, CSS classes,
// visibility and label text (what decides the look of a static tree).
func dumpTree(w gtk.Widgetter) string {
	var b strings.Builder
	var walk func(w *gtk.Widget, depth int)
	walk = func(w *gtk.Widget, depth int) {
		fmt.Fprintf(&b, "%s%s", strings.Repeat("  ", depth), w.Type().Name())
		if cls := slices.Sorted(slices.Values(w.CSSClasses())); len(cls) > 0 { // order-independent
			fmt.Fprintf(&b, " .%s", strings.Join(cls, "."))
		}
		if !w.Visible() {
			b.WriteString(" [hidden]")
		}
		if l, ok := w.Cast().(*gtk.Label); ok && l.Text() != "" {
			fmt.Fprintf(&b, " %q", l.Text())
		}
		b.WriteString("\n")
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c), depth+1)
		}
	}
	walk(gtk.BaseWidget(w), 0)
	return b.String()
}

// m2Trees dumps the sidebar, the chat header and the composer of a UI
// with no extensions registered, with a direct chat open.
func m2Trees(t *testing.T) string {
	t.Helper()
	c := &Context{
		Ctx:     context.Background(),
		Backend: newSidebarBackend(),
		Now:     func() time.Time { return chatT0 },
		Dark:    func() bool { return false },
		Post:    func(func()) {},
	}
	s := NewSidebar(c)
	v := NewChatView(c)
	v.Open(model.Chat{ID: "alice@s.whatsapp.net", Name: "Alice"})
	header := gtk.BaseWidget(v.Root).FirstChild()
	return "== sidebar\n" + dumpTree(s.Root) +
		"== header\n" + dumpTree(header) +
		"== composer\n" + dumpTree(v.input.root)
}

// TestM2LookUnchanged: without registrations the header, composer and
// sidebar widget trees equal M2's (testdata/m2-trees.golden, dumped at
// the M2 commit). W4L_UPDATE_GOLDEN=1 rewrites the file.
func TestM2LookUnchanged(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	got := m2Trees(t)
	path := filepath.Join("testdata", "m2-trees.golden")
	if os.Getenv("W4L_UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("widget trees changed:\n--- got\n%s\n--- want\n%s", got, want)
	}
}
