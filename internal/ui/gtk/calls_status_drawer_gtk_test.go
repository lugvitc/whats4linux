//go:build !race

package gtkui

import (
	"context"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// stackMotion describes a drawer stack's page and transition, for failf.
func stackMotion(st *gtk.Stack, page string, typ gtk.StackTransitionType, ms uint) string {
	if st.VisibleChildName() == page && st.TransitionType() == typ && (typ == gtk.StackTransitionTypeNone || st.TransitionDuration() == ms) {
		return ""
	}
	return st.VisibleChildName() + " " + st.TransitionType().String()
}

// The Calls picker opens as a drawer over the log and slides back out to
// the left; a hidden tab comes back on its log without a slide.
func TestCallsTabDrawer(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := logTestBackend{callTestBackend: newCallTestBackend()}
	over, under := gtk.StackTransitionTypeOverRight, gtk.StackTransitionTypeUnderLeft
	var tab *callsTab
	runUISteps(t, b, Options{}, steps(stepLoaded, stepTab(callsTabID),
		uiStep{"drawer", func(u *ui) bool {
			tab = visibleCalls(u.c.host())
			if tab.root.VisibleChildName() != callsHomePage {
				failf("calls opened on %s", tab.root.VisibleChildName())
			}
			if !gtk.BaseWidget(tab.root.ChildByName(callsPick)).HasCSSClass(drawerPageClass) {
				failf("the picker slides over the log without a background")
			}
			tab.setMode(callsNew)
			if m := stackMotion(tab.root, callsPick, over, motionPage); m != "" {
				failf("new call: %s", m)
			}
			u.sidebar.search.SetText("jam") // stays on the picker
			if m := stackMotion(tab.root, callsPick, over, motionPage); m != "" {
				failf("typing: %s", m)
			}
			tab.setMode(callsHome)
			if m := stackMotion(tab.root, callsHomePage, under, motionExit(motionPage)); m != "" {
				failf("back: %s", m)
			}
			// A search from the log opens the picker, clearing it goes back.
			u.sidebar.search.SetText("12")
			if m := stackMotion(tab.root, callsPick, over, motionPage); m != "" {
				failf("search: %s", m)
			}
			u.sidebar.search.SetText("")
			if m := stackMotion(tab.root, callsHomePage, under, motionExit(motionPage)); m != "" {
				failf("search cleared: %s", m)
			}
			tab.setMode(callsAdd)
			return true
		}},
		stepTab(tabChats),
		uiStep{"hidden", func(u *ui) bool {
			if m := stackMotion(tab.root, callsHomePage, gtk.StackTransitionTypeNone, 0); m != "" || tab.root.TransitionRunning() {
				failf("hidden calls tab: %s", m)
			}
			return true
		}},
		stepTab(callsTabID),
		uiStep{"shown again", func(u *ui) bool {
			if tab.root.VisibleChildName() != callsHomePage || tab.root.TransitionRunning() {
				failf("calls came back sliding on %s", tab.root.VisibleChildName())
			}
			return true
		}},
	)...)
}

// Status privacy opens as a drawer over the list and slides back out to
// the left; hiding the tab returns to the list at once.
func TestStatusPrivacyDrawer(t *testing.T) {
	testUI(t)
	stub := &statusStub{sidebarBackend: newSidebarBackend(), updates: func(context.Context) ([]model.StatusGroup, error) { return nil, nil }}
	h, _ := loneHost(stub)
	tab := newStatusTab(h)
	over, under := gtk.StackTransitionTypeOverRight, gtk.StackTransitionTypeUnderLeft
	check := func(what, page string, typ gtk.StackTransitionType, ms uint) {
		t.Helper()
		if m := stackMotion(tab.stack, page, typ, ms); m != "" {
			t.Fatalf("%s: %s", what, m)
		}
	}
	if tab.stack.VisibleChildName() != statusListPage {
		t.Fatal("status opened off its list")
	}
	if !tab.privacy.HasCSSClass(drawerPageClass) || !sameObject(tab.stack.ChildByName(statusPrivacyPage), tab.privacy) {
		t.Fatal("the privacy page slides over the list without a background")
	}
	tab.showPrivacy()
	check("privacy", statusPrivacyPage, over, motionPage)
	if !tab.back.Visible() {
		t.Fatal("no back button on the privacy page")
	}
	tab.showPrivacy() // reopened: no new slide, the page is rebuilt
	check("privacy again", statusPrivacyPage, over, motionPage)
	tab.showList()
	check("back", statusListPage, under, motionExit(motionPage))
	tab.showList()
	check("list again", statusListPage, under, motionExit(motionPage))
	tab.showPrivacy()
	tab.hideHome()
	check("hidden", statusListPage, gtk.StackTransitionTypeNone, 0)
	if tab.back.Visible() {
		t.Fatal("back button left after hiding")
	}
}
