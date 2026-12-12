package gtkui

import (
	"strings"
	"testing"
)

func TestHostExt(t *testing.T) {
	h := &Host{}
	calls := 0
	mk := func() any { calls++; return &calls }
	a := h.Ext("m3.pins", mk)
	b := h.Ext("m3.pins", mk)
	if a != b || calls != 1 {
		t.Fatalf("same key gave %p %p after %d makes", a, b, calls)
	}
	if h.Ext("m3.emoji", func() any { return "other" }) != "other" {
		t.Fatal("second key")
	}
	// mk nil: no creation; an existing value is still returned.
	if h.Ext("missing", nil) != nil || h.Ext("m3.pins", nil) != a {
		t.Fatal("nil mk")
	}
	// A stored nil is kept (mk not called again).
	n := 0
	h.Ext("nil", func() any { n++; return nil })
	h.Ext("nil", func() any { n++; return nil })
	if n != 1 {
		t.Fatalf("nil value re-made %d times", n)
	}
	// Logout drops everything; the next call makes a fresh value.
	h.resetExt()
	if h.Ext("m3.pins", nil) != nil {
		t.Fatal("state survived reset")
	}
	h.Ext("m3.pins", mk)
	if calls != 2 {
		t.Fatalf("not re-made after reset: %d", calls)
	}
	// A nil Host keeps nothing.
	var nh *Host
	if nh.Ext("k", nil) != nil || nh.Ext("k", func() any { return 7 }) != 7 {
		t.Fatal("nil host")
	}
	nh.resetExt()
}

func TestHostExtTyped(t *testing.T) {
	h := &Host{}
	type pins struct{ ids []string }
	p := hostExt(h, "m3.pins", func() *pins { return &pins{} })
	p.ids = append(p.ids, "x")
	if got := hostExt(h, "m3.pins", func() *pins { t.Fatal("re-made"); return nil }); len(got.ids) != 1 {
		t.Fatalf("typed value %+v", got)
	}
	// An interface T whose mk returned nil is its zero value.
	if v := hostExt(h, "err", func() error { return nil }); v != nil {
		t.Fatalf("nil interface: %v", v)
	}
	mustPanic(t, "holds", func() { hostExt(h, "m3.pins", func() int { return 1 }) })
	mustPanic(t, "nil mk", func() { hostExt[int](h, "k", nil) })
}

// The marked-unread dot is 10 px, green #25d366 (dark #21c063).
func TestUnreadDotCSS(t *testing.T) {
	css, err := embeddedCSS("/assets")
	if err != nil {
		t.Fatal(err)
	}
	light := ".unread-dot {\n  min-width: 10px;\n  min-height: 10px;\n  border-radius: 9999px;\n  background-color: #25d366;\n}"
	dark := ".dark .unread-dot {\n  background-color: #21c063;\n}"
	for _, want := range []string{light, dark} {
		if !strings.Contains(css, want) {
			t.Errorf("stylesheet lacks %q", want)
		}
	}
}
