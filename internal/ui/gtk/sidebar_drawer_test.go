package gtkui

import (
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
