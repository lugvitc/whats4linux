package gtkui

import (
	"strconv"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The popup list of a settings dropdown: every row is its label and a
// check mark that shows on the row of the dropdown's selected entry, as
// in the "Messages from" picker of message search. (GTK's own list
// factory has such a mark; a custom one loses it. The row's selected
// state cannot stand in for it: in this list it follows the pointer.)

// settingsPickPrefix starts the widget name of a row's check mark; the
// row's position follows. The mark finds its dropdown through its
// ancestors, so the factory holds no reference to the dropdown that
// owns it.
const settingsPickPrefix = "pick-"

// settingsPickFactory renders a string item as a wrapping label with the
// check mark (the dropdown popup).
func settingsPickFactory() *gtk.SignalListItemFactory {
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(obj *coreglib.Object) {
		item := listItem(obj)
		if item == nil {
			return
		}
		l := gtk.NewLabel("")
		l.SetXAlign(0)
		l.SetWrap(true)
		l.SetMaxWidthChars(48)
		l.SetHExpand(true)
		check := newIcon(iconPollCheck, 16, "pick-check") // no taller than the text: the row keeps its height
		check.SetOpacity(0)
		// The rows stay bound while the popup is closed: the mark is
		// set again each time the popup shows it.
		check.Connect("map", settingsPickMark)
		row := gtk.NewBox(gtk.OrientationHorizontal, 12)
		row.Append(l)
		row.Append(check)
		item.SetChild(row)
	})
	f.ConnectBind(func(obj *coreglib.Object) {
		item := listItem(obj)
		if item == nil || item.Child() == nil {
			return
		}
		row := gtk.BaseWidget(item.Child())
		l, _ := row.FirstChild().(*gtk.Label)
		check := row.LastChild()
		so := stringObject(item.Item())
		if l == nil || check == nil || so == nil {
			return
		}
		l.SetText(so.String())
		gtk.BaseWidget(check).SetName(settingsPickPrefix + strconv.FormatUint(uint64(item.Position()), 10))
		settingsPickMark(check)
	})
	return f
}

// settingsPickMark shows the check mark w when its row is the selected
// entry of the dropdown it is in, and hides it otherwise (keeping its
// room, so the rows do not change width).
func settingsPickMark(w gtk.Widgetter) {
	bw := gtk.BaseWidget(w)
	dd, _ := bw.Ancestor(gtk.GTypeDropDown).(*gtk.DropDown)
	pos, err := strconv.ParseUint(strings.TrimPrefix(bw.Name(), settingsPickPrefix), 10, 32)
	if dd != nil && err == nil && uint(pos) == dd.Selected() {
		bw.SetOpacity(1)
		return
	}
	bw.SetOpacity(0)
}
