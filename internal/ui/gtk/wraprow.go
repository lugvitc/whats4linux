package gtkui

// wraprow.go: a row of buttons that goes on in further lines where it is too
// narrow for all of them.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_WRAP_GAP "w4l-wrap-gap"
//
// static GtkSizeRequestMode w4l_wrap_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* How many children are shown, and the size that all of them get. */
// static int w4l_wrap_cells(GtkWidget *w, int *width, int *height) {
// 	int n = 0;
// 	*width = *height = 0;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		int cw = 0, ch = 0;
// 		if (!gtk_widget_should_layout(c)) continue;
// 		gtk_widget_measure(c, GTK_ORIENTATION_HORIZONTAL, -1, &cw, NULL, NULL, NULL);
// 		gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, -1, &ch, NULL, NULL, NULL);
// 		*width = MAX(*width, cw);
// 		*height = MAX(*height, ch);
// 		n++;
// 	}
// 	return n;
// }
//
// /* How many lines n cells need: they are filled evenly, 3 and 2 rather than 4
//  * and 1. */
// static int w4l_wrap_lines(int n, int cell, int gap, int width) {
// 	int fit = width < 0 ? n : MAX(1, (width + gap) / MAX(1, cell + gap));
// 	return n ? (n + fit - 1) / fit : 0;
// }
//
// static void w4l_wrap_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	int cw, ch, n = w4l_wrap_cells(w, &cw, &ch);
// 	int gap = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_WRAP_GAP));
// 	*min = *nat = 0;
// 	if (!n) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		*min = cw;
// 		*nat = n * cw + (n - 1) * gap;
// 		return;
// 	}
// 	int lines = w4l_wrap_lines(n, cw, gap, for_size);
// 	*min = *nat = lines * ch + (lines - 1) * gap;
// }
//
// static void w4l_wrap_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	int cw, ch, n = w4l_wrap_cells(w, &cw, &ch), i = 0;
// 	int gap = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_WRAP_GAP));
// 	int lines = w4l_wrap_lines(n, cw, gap, width);
// 	gboolean rtl = gtk_widget_get_direction(w) == GTK_TEXT_DIR_RTL;
// 	if (!n) return;
// 	int most = (n + lines - 1) / lines;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		if (!gtk_widget_should_layout(c)) continue;
// 		int line = i / most, at = i % most, here = MIN(most, n - line * most);
// 		int start = (width - here * cw - (here - 1) * gap) / 2;
// 		if (rtl) at = here - 1 - at;
// 		GtkAllocation a = { start + at * (cw + gap), line * (ch + gap), cw, ch };
// 		gtk_widget_size_allocate(c, &a, -1);
// 		i++;
// 	}
// }
//
// static void w4l_wrap_set(uintptr_t p, int gap) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	g_object_set_data(G_OBJECT(w), W4L_WRAP_GAP, GINT_TO_POINTER(gap));
// 	gtk_widget_set_layout_manager(w,
// 		gtk_custom_layout_new(w4l_wrap_mode, w4l_wrap_measure, w4l_wrap_allocate));
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// newWrapRow is an empty row whose children, all given the size of the largest,
// are gap px apart in as many centred lines as they need.
func newWrapRow(gap int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_wrap_set(chatWidgetPtr(b), C.int(gap))
	runtime.KeepAlive(b)
	return b
}
