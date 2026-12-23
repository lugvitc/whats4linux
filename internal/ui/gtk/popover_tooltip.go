package gtkui

// A tooltip that is showing when a popover opens blocks the app for good
// on Wayland (seen on Hyprland; the protocol trace is in the commit).
//
// When a popover takes the grab GDK tells the popover's surface that the
// pointer entered it, and at every pointer event GTK makes its one
// tooltip window a child of the surface the event came to
// (gtk_tooltip_set_surface). A tooltip that is showing is thereby
// presented again right there: as a popup whose parent is the popover,
// before the popover has drawn its first frame. The compositor does not
// answer for a popup whose parent has no content yet, GDK waits for that
// answer inside the main loop, and so the popover can never draw.
//
// GTK hides a tooltip (and drops a pending one) at a button or key
// press, so a popover the user opens never meets one. A popover opened
// without a press can: a test or a screenshot state opening a menu or a
// drop-down, the retry after a refused popup. If the compositor's
// pointer rests on a widget with a tooltip then, the tooltip is up, or
// comes up half a second later, while the popover is still opening
// (TestSettingsDropdownPopupScales hung that way whenever the machine
// was slow enough).
//
// So from the moment a popover is mapped (GTK handles the events of its
// grab only after that) until its first layout, which the same frame
// paints, no tooltip is showing: the one that is up is hidden, and one
// that comes up meanwhile is hidden again before the next event is
// handled. Later the pointer shows it again as usual.
//
// Every popover has to be caught, also the ones GTK builds itself (a
// drop-down's list, the context menu of a text field), and at once: a
// drop-down's list takes the keyboard focus only after its first layout.
// So this is an emission hook on the widgets' "map" signal, in C: it
// runs for every widget that is mapped and must cost nothing for the
// ones that are not popovers. GTK offers no way to ask for its tooltip
// window either: it is a child of the widget it last belonged to and is
// found by its CSS name (walking the tree through gotk4 would wrap every
// widget in a Go object).

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// /* The popover that is opening, until its first layout (a weak pointer). */
// static GtkWidget *w4l_opening;
//
// static gboolean w4l_popover_opening(void) {
// 	GtkWidget *p = w4l_opening, *child;
// 	if (p == NULL)
// 		return FALSE;
// 	child = gtk_popover_get_child(GTK_POPOVER(p));
// 	if (gtk_widget_get_mapped(p) &&
// 	    (gtk_widget_get_width(p) <= 0 || gtk_widget_get_height(p) <= 0 ||
// 	     (child != NULL && gtk_widget_get_width(child) <= 0)))
// 		return TRUE;
// 	g_object_remove_weak_pointer(G_OBJECT(p), (gpointer *)&w4l_opening);
// 	w4l_opening = NULL;
// 	return FALSE;
// }
//
// static GtkWidget *w4l_find_tooltip(GtkWidget *root) {
// 	for (GtkWidget *c = gtk_widget_get_first_child(root); c != NULL; c = gtk_widget_get_next_sibling(c)) {
// 		GtkWidget *found;
// 		if (g_strcmp0(gtk_widget_get_css_name(c), "tooltip") == 0)
// 			return c;
// 		if ((found = w4l_find_tooltip(c)) != NULL)
// 			return found;
// 	}
// 	return NULL;
// }
//
// static gboolean w4l_hide_tooltip_idle(gpointer tip) {
// 	if (w4l_popover_opening())
// 		gtk_widget_set_visible(GTK_WIDGET(tip), FALSE);
// 	return G_SOURCE_REMOVE;
// }
//
// /* A tooltip came up while a popover is opening: hide it before the
//  * next event (events are handled at the default priority). */
// static void w4l_tooltip_mapped(GtkWidget *tip, gpointer data) {
// 	if (w4l_popover_opening())
// 		g_idle_add_full(G_PRIORITY_HIGH, w4l_hide_tooltip_idle, g_object_ref(tip), g_object_unref);
// }
//
// /* The popover p was mapped: no tooltip shows until its first layout. */
// static void w4l_popover_opens(GtkWidget *p) {
// 	GtkRoot *root = gtk_widget_get_root(p);
// 	GtkWidget *tip = root != NULL ? w4l_find_tooltip(GTK_WIDGET(root)) : NULL;
// 	if (w4l_opening != NULL)
// 		g_object_remove_weak_pointer(G_OBJECT(w4l_opening), (gpointer *)&w4l_opening);
// 	w4l_opening = p;
// 	g_object_add_weak_pointer(G_OBJECT(w4l_opening), (gpointer *)&w4l_opening);
// 	if (tip == NULL)
// 		return;
// 	if (g_object_get_data(G_OBJECT(tip), "w4l-watched") == NULL) {
// 		g_object_set_data(G_OBJECT(tip), "w4l-watched", GINT_TO_POINTER(1));
// 		g_signal_connect_after(tip, "map", G_CALLBACK(w4l_tooltip_mapped), NULL);
// 	}
// 	if (gtk_widget_get_mapped(tip))
// 		gtk_widget_set_visible(tip, FALSE);
// }
//
// static gboolean w4l_widget_mapped(GSignalInvocationHint *hint, guint n, const GValue *values, gpointer data) {
// 	GObject *widget = n > 0 ? g_value_get_object(&values[0]) : NULL;
// 	if (widget != NULL && GTK_IS_POPOVER(widget))
// 		w4l_popover_opens(GTK_WIDGET(widget));
// 	return TRUE; /* stay installed */
// }
//
// /* Installed once for the process: the hook is not bound to a window. */
// static void w4l_watch_popovers(void) {
// 	static gsize installed;
// 	if (g_once_init_enter(&installed)) {
// 		g_signal_add_emission_hook(g_signal_lookup("map", GTK_TYPE_WIDGET), 0, w4l_widget_mapped, NULL, NULL);
// 		g_once_init_leave(&installed, 1);
// 	}
// }
import "C"

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// noTooltipUnderOpeningPopovers keeps tooltips from showing while a
// popover opens, in every window of the process from now on. It is not
// an extension hook: a window whose extensions were replaced (as tests
// do) needs it as much. Main thread, after GTK is initialised.
func noTooltipUnderOpeningPopovers() {
	C.w4l_watch_popovers()
}

// popoverLaidOut reports whether p and its content have their sizes: p
// has had its first layout, and the frame of that layout has painted it.
func popoverLaidOut(p *gtk.Popover) bool {
	if p.Width() <= 0 || p.Height() <= 0 {
		return false
	}
	c := p.Child()
	return c == nil || gtk.BaseWidget(c).Width() > 0
}
