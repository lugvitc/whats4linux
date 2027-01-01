package gtkui

// call_grid.go: how the call's window lays out its pictures. Every picture
// keeps its shape (a phone's portrait, a shared screen), has as much room as the
// others and its name under it. The number of columns is the one that makes the
// pictures largest, so it follows the window's shape and theirs; a last row that
// is not full is in the middle. (GtkCustomLayout in C, see chatlayout.go.)

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_GRID_W_KEY "w4l-grid-w"
// #define W4L_GRID_H_KEY "w4l-grid-h"
// #define W4L_GRID_GAP 8
// #define W4L_GRID_NAME_GAP 4
// #define W4L_GRID_NAME_WIDTH 120
// #define W4L_GRID_MAX 9
//
// /* The size of a vw x vh picture in a width x height box, its shape kept. */
// static void w4l_grid_fit(int vw, int vh, int width, int height, int *w, int *h) {
// 	*w = width;
// 	*h = (int)(((gint64)width * vh + vw / 2) / vw);
// 	if (*h > height) {
// 		*h = height;
// 		*w = (int)(((gint64)height * vw + vh / 2) / vh);
// 	}
// 	*w = MAX(*w, 1);
// 	*h = MAX(*h, 1);
// }
//
// /* The room for each picture when n of them are in cols columns. */
// static void w4l_grid_cell(int n, int cols, int width, int height, int name, int *w, int *h) {
// 	int rows = (n + cols - 1) / cols;
// 	*w = (width - W4L_GRID_GAP * (cols - 1)) / cols;
// 	*h = (height - W4L_GRID_GAP * (rows - 1)) / rows - name;
// }
//
// /* The number of columns that shows most of n pictures of these sizes, whose
//  * names are name px high (1 when there is no room for any). */
// static int w4l_grid_columns(const int *vw, const int *vh, int n, int width, int height, int name) {
// 	gint64 most = 0;
// 	int best = 1;
// 	for (int cols = 1; cols <= n; cols++) {
// 		int cw, ch;
// 		gint64 area = 0;
// 		w4l_grid_cell(n, cols, width, height, name, &cw, &ch);
// 		if (cw <= 0 || ch <= 0) continue;
// 		for (int i = 0; i < n; i++) {
// 			int w, h;
// 			w4l_grid_fit(vw[i], vh[i], cw, ch, &w, &h);
// 			area += (gint64)w * h;
// 		}
// 		if (area > most) {
// 			most = area;
// 			best = cols;
// 		}
// 	}
// 	return best;
// }
//
// static int w4l_grid_get(GtkWidget *w, const char *key, int otherwise) {
// 	int v = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), key));
// 	return v > 0 ? v : otherwise;
// }
//
// /* The grid takes what it is given (its size request is the least). */
// static void w4l_grid_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	*min = *nat = 0;
// }
//
// /* Shows c in a (its smallest size, in the middle of a, when that is larger). */
// static void w4l_grid_place(GtkWidget *c, GtkAllocation a, gboolean room) {
// 	int mw = 0, mh = 0;
// 	gtk_widget_measure(c, GTK_ORIENTATION_HORIZONTAL, -1, &mw, NULL, NULL, NULL);
// 	gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, MAX(a.width, mw), &mh, NULL, NULL, NULL);
// 	room = room && mw <= a.width && mh <= a.height;
// 	if (gtk_widget_get_child_visible(c) != room) gtk_widget_set_child_visible(c, room);
// 	a.width = MAX(a.width, mw);
// 	a.height = MAX(a.height, mh);
// 	gtk_widget_size_allocate(c, &a, -1);
// }
//
// /* The children are a picture and its name, by turns. */
// static void w4l_grid_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *pic[W4L_GRID_MAX], *name[W4L_GRID_MAX];
// 	int vw[W4L_GRID_MAX], vh[W4L_GRID_MAX], n = 0, line = 0, cw, ch;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c && n < W4L_GRID_MAX; c = gtk_widget_get_next_sibling(c), n++) {
// 		int nat = 0;
// 		pic[n] = c;
// 		name[n] = c = gtk_widget_get_next_sibling(c);
// 		vw[n] = w4l_grid_get(pic[n], W4L_GRID_W_KEY, 4); /* 4:3 until there is one */
// 		vh[n] = w4l_grid_get(pic[n], W4L_GRID_H_KEY, 3);
// 		gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, -1, NULL, &nat, NULL, NULL);
// 		line = MAX(line, nat);
// 	}
// 	if (n == 0) return;
// 	int under = line + W4L_GRID_NAME_GAP;
// 	int cols = w4l_grid_columns(vw, vh, n, width, height, under);
// 	int rows = (n + cols - 1) / cols, pw[W4L_GRID_MAX] = {0}, ph[W4L_GRID_MAX] = {0}, widest = 0, tallest = 0;
// 	w4l_grid_cell(n, cols, width, height, under, &cw, &ch);
// 	gboolean room = cw > 0 && ch > 0;
// 	for (int i = 0; room && i < n; i++) {
// 		w4l_grid_fit(vw[i], vh[i], cw, ch, &pw[i], &ph[i]);
// 		widest = MAX(widest, pw[i]);
// 		tallest = MAX(tallest, ph[i]);
// 	}
// 	/* Close together in the middle, but with room for the names. */
// 	cw = MIN(cw, MAX(widest, W4L_GRID_NAME_WIDTH));
// 	ch = tallest;
// 	int step = ch + under + W4L_GRID_GAP, above = (height - rows * step + W4L_GRID_GAP) / 2;
// 	for (int i = 0; i < n; i++) {
// 		int row = i / cols, in_row = MIN(cols, n - row * cols);
// 		int left = (width - in_row * cw - (in_row - 1) * W4L_GRID_GAP) / 2 + (i % cols) * (cw + W4L_GRID_GAP);
// 		int top = above + row * step + (ch - ph[i]) / 2;
// 		w4l_grid_place(pic[i], (GtkAllocation){ left + (cw - pw[i]) / 2, top, pw[i], ph[i] }, room);
// 		w4l_grid_place(name[i], (GtkAllocation){ left, top + ph[i] + W4L_GRID_NAME_GAP, MAX(cw, 0), line }, room);
// 	}
// }
//
// static void w4l_grid_set_layout(uintptr_t p) {
// 	gtk_widget_set_layout_manager(GTK_WIDGET((gpointer)p),
// 		gtk_custom_layout_new(NULL, w4l_grid_measure, w4l_grid_allocate));
// }
//
// static void w4l_grid_set_shape(uintptr_t p, int w, int h) {
// 	GtkWidget *tile = GTK_WIDGET((gpointer)p);
// 	if (w4l_grid_get(tile, W4L_GRID_W_KEY, 0) == w && w4l_grid_get(tile, W4L_GRID_H_KEY, 0) == h) return;
// 	g_object_set_data(G_OBJECT(tile), W4L_GRID_W_KEY, GINT_TO_POINTER(w));
// 	g_object_set_data(G_OBJECT(tile), W4L_GRID_H_KEY, GINT_TO_POINTER(h));
// 	gtk_widget_queue_resize(tile);
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// callGridMax is how many pictures the grid has room for.
const callGridMax = int(C.W4L_GRID_MAX)

// newCallGrid is the area of the pictures; its children are a picture and its
// name, by turns, callGridMax pairs at most.
func newCallGrid() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	C.w4l_grid_set_layout(chatWidgetPtr(b))
	runtime.KeepAlive(b)
	return b
}

// setCallGridShape tells the grid the size of the picture in tile (0, 0: it has
// none).
func setCallGridShape(tile gtk.Widgetter, w, h int) {
	C.w4l_grid_set_shape(chatWidgetPtr(tile), C.int(w), C.int(h))
	runtime.KeepAlive(tile)
}

// callGridColumns is the number of columns for pictures of these sizes (up to
// callGridMax) in a w×h area, with names name px high.
func callGridColumns(sizes [][2]int, w, h, name int) int {
	var vw, vh [callGridMax]C.int
	n := min(len(sizes), callGridMax)
	for i, s := range sizes[:n] {
		vw[i], vh[i] = C.int(s[0]), C.int(s[1])
	}
	return int(C.w4l_grid_columns(&vw[0], &vh[0], C.int(n), C.int(w), C.int(h), C.int(name)))
}
