package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// Every sidebar tab header has the Chats tab's shape: 40 px round buttons
// with headerIconSize icons, and one look for the tab's "new" action, the
// green disc of New chat (CSS menubutton.new-chat, button.calls-green).

// iconNewPlus is the plus on the "new" disc of a tab that has no
// pictogram of its own (Status, Communities); Chats and Calls draw a
// chat and a phone with a plus on the same disc.
var iconNewPlus = iconDef{24, "M11 5h2v6h6v2h-6v6h-2v-6H5v-2h6Z"}

// headerMenuButton is a menu button of a tab header: class
// "header-button" for a plain round button, "new-chat" for the "new"
// disc. Its icon has the header's size.
func headerMenuButton(icon iconDef, label, class string) *gtk.MenuButton {
	return iconMenuButton(icon, headerIconSize, label, class)
}

// iconMenuButton is a menu button that shows icon at size px, named label
// for the tooltip and assistive technologies.
func iconMenuButton(icon iconDef, size int, label, class string) *gtk.MenuButton {
	b := gtk.NewMenuButton()
	b.SetChild(newIcon(icon, size, ""))
	b.SetAlwaysShowArrow(false)
	b.AddCSSClass(class)
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(label)
	setAccessibleLabel(b, label)
	guardMenuButton(b)
	return b
}
