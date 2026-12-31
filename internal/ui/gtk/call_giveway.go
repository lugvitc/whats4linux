package gtkui

// Parts of the call card that give way in a low window, as its pictures do: they
// must never raise the window's smallest size, nor push Hang up out of it.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static GtkSizeRequestMode w4l_giveway_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// static void w4l_giveway_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *c = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	if (!c || !gtk_widget_should_layout(c)) return;
// 	gtk_widget_measure(c, o, for_size, min, nat, NULL, NULL);
// 	if (o == GTK_ORIENTATION_VERTICAL) *min = 0;
// }
//
// static void w4l_giveway_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *c = gtk_widget_get_first_child(w);
// 	int need = 0;
// 	if (!c || !gtk_widget_should_layout(c)) return;
// 	gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, width, &need, NULL, NULL, NULL);
// 	if (gtk_widget_get_child_visible(c) != (height >= need)) gtk_widget_set_child_visible(c, height >= need);
// 	gtk_widget_allocate(c, width, MAX(height, need), -1, NULL);
// }
//
// static void w4l_giveway_set_layout(uintptr_t p) {
// 	gtk_widget_set_layout_manager(GTK_WIDGET((gpointer)p),
// 		gtk_custom_layout_new(w4l_giveway_mode, w4l_giveway_measure, w4l_giveway_allocate));
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// newCallGiveWay is child, or nothing where there is no height for it.
func newCallGiveWay(child gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	C.w4l_giveway_set_layout(chatWidgetPtr(b))
	runtime.KeepAlive(b)
	b.Append(child)
	return b
}
