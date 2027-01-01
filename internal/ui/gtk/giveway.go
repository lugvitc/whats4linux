package gtkui

// giveway.go: parts of the window that give way to others when there is no room
// for all. The chat list does so beside a call card: what one needs in a call
// matters more than the last chats that a very low window shows. On the card
// itself the further buttons do, as its pictures do: they never raise the
// window's smallest size, nor push Hang up out of it.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_GIVES_KEY "w4l-gives"
// #define W4L_WHOLE_KEY "w4l-whole"
// #define W4L_LINES_KEY "w4l-lines"
//
// static GtkSizeRequestMode w4l_giveway_mode(GtkWidget *w) {
// 	GtkWidget *c = gtk_widget_get_first_child(w);
// 	return c ? gtk_widget_get_request_mode(c) : GTK_SIZE_REQUEST_CONSTANT_SIZE;
// }
//
// static void w4l_giveway_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *c = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	if (!c || !gtk_widget_should_layout(c)) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL && for_size >= 0) { /* a height it may not have */
// 		int need = 0;
// 		gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, -1, &need, NULL, NULL, NULL);
// 		for_size = MAX(for_size, need);
// 	}
// 	gtk_widget_measure(c, o, for_size, min, nat, NULL, NULL);
// 	if (o == GTK_ORIENTATION_VERTICAL && g_object_get_data(G_OBJECT(w), W4L_GIVES_KEY)) *min = 0;
// }
//
// /* The child never gets less than it needs: what does not fit is cut off, or
//  * not shown at all if the child, or each line in it, is shown whole or not. */
// static void w4l_giveway_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *c = gtk_widget_get_first_child(w);
// 	int need = 0;
// 	if (!c || !gtk_widget_should_layout(c)) return;
// 	gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, width, &need, NULL, NULL, NULL);
// 	gboolean room = height >= need || !g_object_get_data(G_OBJECT(w), W4L_WHOLE_KEY);
// 	if (gtk_widget_get_child_visible(c) != room) gtk_widget_set_child_visible(c, room);
// 	GtkAllocation a = { 0, 0, width, MAX(height, need) };
// 	gtk_widget_size_allocate(c, &a, -1);
// 	if (!g_object_get_data(G_OBJECT(w), W4L_LINES_KEY)) return;
// 	for (GtkWidget *l = gtk_widget_get_first_child(c); l; l = gtk_widget_get_next_sibling(l)) {
// 		graphene_rect_t r;
// 		room = height >= need || (gtk_widget_compute_bounds(l, w, &r) && r.origin.y + r.size.height <= height);
// 		if (gtk_widget_get_child_visible(l) != room) gtk_widget_set_child_visible(l, room);
// 	}
// }
//
// static void w4l_giveway_whole(uintptr_t p, gboolean lines) {
// 	g_object_set_data(G_OBJECT((gpointer)p), lines ? W4L_LINES_KEY : W4L_WHOLE_KEY, GINT_TO_POINTER(1));
// }
//
// static void w4l_giveway_set_layout(uintptr_t p) {
// 	gtk_widget_set_layout_manager(GTK_WIDGET((gpointer)p),
// 		gtk_custom_layout_new(w4l_giveway_mode, w4l_giveway_measure, w4l_giveway_allocate));
// }
//
// static void w4l_giveway_set(uintptr_t p, gboolean on) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	if ((g_object_get_data(G_OBJECT(w), W4L_GIVES_KEY) != NULL) == !!on) return;
// 	g_object_set_data(G_OBJECT(w), W4L_GIVES_KEY, on ? GINT_TO_POINTER(1) : NULL);
// 	gtk_widget_queue_resize(w);
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// newGiveWay wraps child, which gives way once setGivesWay says so.
func newGiveWay(child gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.SetOverflow(gtk.OverflowHidden)
	b.SetVExpand(true)
	C.w4l_giveway_set_layout(chatWidgetPtr(b))
	b.Append(child)
	return b
}

// setGivesWay lets b, made by newGiveWay, get as low as nothing, or no lower
// than its child needs.
func setGivesWay(b *gtk.Box, on bool) {
	v := C.gboolean(0)
	if on {
		v = 1
	}
	C.w4l_giveway_set(chatWidgetPtr(b), v)
	runtime.KeepAlive(b)
}

// newWholeOrNothing is child, or nothing where there is no height for all of it.
func newWholeOrNothing(child gtk.Widgetter) *gtk.Box { return newWhole(child, 0) }

// newWholeLines is child, a column, without the last ones in it for which there
// is no height.
func newWholeLines(child gtk.Widgetter) *gtk.Box { return newWhole(child, 1) }

func newWhole(child gtk.Widgetter, lines C.gboolean) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	C.w4l_giveway_set_layout(chatWidgetPtr(b))
	C.w4l_giveway_whole(chatWidgetPtr(b), lines)
	setGivesWay(b, true)
	b.Append(child)
	return b
}
