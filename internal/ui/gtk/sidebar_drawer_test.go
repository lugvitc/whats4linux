package gtkui

import (
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func TestDrawerMotion(t *testing.T) {
	over, under, none := gtk.StackTransitionTypeOverRight, gtk.StackTransitionTypeUnderLeft, gtk.StackTransitionTypeNone
	for _, c := range []struct {
		from, to, home string
		typ            gtk.StackTransitionType
		ms             uint
	}{
		{sidebarList, sidebarArchive, sidebarList, over, motionPage},
		{sidebarArchive, sidebarList, sidebarList, under, motionExit(motionPage)},
		{callsHomePage, callsPick, callsHomePage, over, motionPage},
		{callsPick, callsHomePage, callsHomePage, under, motionExit(motionPage)},
		{statusListPage, statusPrivacyPage, statusListPage, over, motionPage},
		{statusPrivacyPage, statusListPage, statusListPage, under, motionExit(motionPage)},
		// Staying put, or nothing shown yet: no animation.
		{sidebarList, sidebarList, sidebarList, none, 0},
		{sidebarArchive, sidebarArchive, sidebarList, none, 0},
		{"", sidebarArchive, sidebarList, none, 0},
		{"", sidebarList, sidebarList, none, 0},
		// A sub-page to another sub-page still opens forwards.
		{"a", "b", "home", over, motionPage},
	} {
		typ, ms := drawerMotion(c.from, c.to, c.home)
		if typ != c.typ || ms != c.ms {
			t.Errorf("drawerMotion(%q, %q, %q) = %v %d, want %v %d", c.from, c.to, c.home, typ, ms, c.typ, c.ms)
		}
	}
	// Going back is faster than coming in.
	if motionExit(motionPage) >= motionPage {
		t.Fatal("exit not shorter than entrance")
	}
}

// A drawer page paints the background of what it slides over: the
// sidebar (Archived, Calls picker, Status privacy) and the side panel
// (chat info sub-pages), in light and dark.
func TestDrawerPageCSS(t *testing.T) {
	sidebar := cssText(t, "sidebar.css")
	base := cssText(t, "base.css")
	ext := cssText(t, "extensions.css")
	bg := func(css, selector string) string {
		t.Helper()
		for _, decl := range strings.Split(cssRuleBody(t, css, selector), ";") {
			if k, v, ok := strings.Cut(decl, ":"); ok && strings.TrimSpace(k) == "background-color" {
				return strings.TrimSpace(v)
			}
		}
		t.Fatalf("%s has no background-color", selector)
		return ""
	}
	color := func(c string) string { // var(--panel) and the sidebar's #ffffff are one color
		if c == "#ffffff" {
			return "var(--panel)"
		}
		return c
	}
	light, dark := bg(sidebar, "."+drawerPageClass), bg(sidebar, ".dark ."+drawerPageClass)
	if light != "var(--panel)" || dark != "var(--dark_bg)" {
		t.Fatalf("drawer page background %q / %q", light, dark)
	}
	for _, under := range []struct{ css, light, dark string }{
		{base, ".sidebar", ".dark .sidebar"},
		{ext, ".side-panel", ".dark .side-panel"},
	} {
		if l, d := color(bg(under.css, under.light)), bg(under.css, under.dark); l != light || d != dark {
			t.Errorf("%s paints %q / %q, drawer pages %q / %q", under.light, l, d, light, dark)
		}
	}
	if !strings.Contains(base, "--panel: #ffffff;") {
		t.Fatal("--panel is no longer the sidebar's #ffffff")
	}
}
