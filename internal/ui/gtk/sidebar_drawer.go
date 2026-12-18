package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// Sidebar sub-pages (Archived, the Calls contact picker, Status privacy)
// open like WhatsApp Web's side drawers: the sub-page slides in from the
// left over the page it leaves, and going back slides it out to the left,
// uncovering the page underneath.

// drawerPageClass is carried by every page that slides in over another
// page which stays in place (Over/Under transitions: these drawers and
// the chat info sub-pages). The covered page shows through a transparent
// one, so the class paints the panel background it normally sits on
// (css/sidebar.css).
const drawerPageClass = "drawer-page"

// drawerMotion is the transition and duration of a drawer stack moving
// from page from to page to; home is the stack's main page. Staying on a
// page, or a stack that showed no page yet, does not animate.
func drawerMotion(from, to, home string) (gtk.StackTransitionType, uint) {
	switch {
	case from == to || from == "":
		return gtk.StackTransitionTypeNone, 0
	case to == home:
		return gtk.StackTransitionTypeUnderLeft, motionExit(motionPage)
	default:
		return gtk.StackTransitionTypeOverRight, motionPage
	}
}

// showDrawerPage shows page name of stack, sliding like a drawer around
// home. Showing the page already shown leaves the stack (and a transition
// in progress) alone.
func showDrawerPage(stack *gtk.Stack, name, home string) {
	from := stack.VisibleChildName()
	if from == name {
		return
	}
	typ, ms := drawerMotion(from, name, home)
	stack.SetTransitionType(typ)
	stack.SetTransitionDuration(ms)
	stack.SetVisibleChildName(name)
}

// jumpDrawerPage shows page name of stack at once (a tab being hidden or
// a logout: nothing should still be sliding when it is shown again).
func jumpDrawerPage(stack *gtk.Stack, name string) {
	stack.SetTransitionType(gtk.StackTransitionTypeNone)
	stack.SetVisibleChildName(name)
}
