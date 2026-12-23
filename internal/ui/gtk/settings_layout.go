package gtkui

// settings_layout.go: two GtkCustomLayout managers for the Settings
// screens, written in C because gotk4 cannot subclass GtkLayoutManager
// (see chatlayout.go) and GTK CSS has neither max-width nor a layout that
// reflows.
//
//  - clamp: the only child is at most a given width and stays at the start
//    edge. A Settings screen in a very wide window keeps the width it has
//    in the default window instead of stretching every row across it.
//  - reflow: the children are columns with a divider between each two.
//    They sit side by side, sharing the width equally, while every column
//    has room for its minimum; in a narrower box they are stacked. The
//    colour editor's three columns needed 531 px (666 px with a component
//    picked) whatever the window's width, so in a small window half of the
//    screen was cut off.
//
// A full page lies over the window (pages.go): it never raises the
// window's minimum size, so what does not fit is cut off, not scrolled.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <string.h>
// #include <gtk/gtk.h>
//
// #define W4L_CLAMP_MAX_KEY "w4l-clamp-max"
// #define W4L_REFLOW_GAP_KEY "w4l-reflow-gap"
// #define W4L_REFLOW_DIVIDER "reflow-divider"
// #define W4L_REFLOW_LINE 1
// #define W4L_REFLOW_MAX 8
//
// static GtkSizeRequestMode w4l_settings_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* The width of a clamped child in a box width px wide: at most max
//  * (<= 0: no limit), never under the child's minimum cmin. */
// static int w4l_clamp_width(int width, int max, int cmin) {
// 	int w = width;
// 	if (max > 0 && w > max) w = max;
// 	if (w < cmin) w = cmin;
// 	return w;
// }
//
// /* The clamp's child (NULL when missing or hidden), the limit and the
//  * child's minimum width. */
// static GtkWidget *w4l_clamp_child(GtkWidget *w, int *max, int *cmin) {
// 	GtkWidget *child = gtk_widget_get_first_child(w);
// 	*max = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_CLAMP_MAX_KEY));
// 	*cmin = 0;
// 	if (child && !gtk_widget_should_layout(child)) child = NULL;
// 	if (child) gtk_widget_measure(child, GTK_ORIENTATION_HORIZONTAL, -1, cmin, NULL, NULL, NULL);
// 	return child;
// }
//
// static void w4l_clamp_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	int max, cmin;
// 	GtkWidget *child = w4l_clamp_child(w, &max, &cmin);
// 	*min = *nat = 0;
// 	if (!child) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		gtk_widget_measure(child, o, -1, min, nat, NULL, NULL);
// 		*nat = w4l_clamp_width(*nat, max, *min);
// 		return;
// 	}
// 	gtk_widget_measure(child, o, for_size < 0 ? -1 : w4l_clamp_width(for_size, max, cmin), min, nat, NULL, NULL);
// }
//
// static void w4l_clamp_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	int max, cmin;
// 	GtkWidget *child = w4l_clamp_child(w, &max, &cmin);
// 	if (!child) return;
// 	int cw = w4l_clamp_width(width, max, cmin);
// 	int x = gtk_widget_get_direction(w) == GTK_TEXT_DIR_RTL ? width - cw : 0;
// 	GtkAllocation a = { x, 0, cw, height };
// 	gtk_widget_size_allocate(child, &a, -1);
// }
//
// static void w4l_set_clamp_layout(uintptr_t p, int max) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	g_object_set_data(G_OBJECT(w), W4L_CLAMP_MAX_KEY, GINT_TO_POINTER(max));
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_settings_mode, w4l_clamp_measure, w4l_clamp_allocate));
// }
//
// static void w4l_set_clamp_max(uintptr_t p, int max) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	if (GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_CLAMP_MAX_KEY)) == max) return;
// 	g_object_set_data(G_OBJECT(w), W4L_CLAMP_MAX_KEY, GINT_TO_POINTER(max));
// 	gtk_widget_queue_resize(w);
// }
//
// /* The width n columns need side by side: each an equal share that holds
//  * the widest minimum cmin, the gap to both neighbours and a divider. */
// static int w4l_reflow_row_width(int n, int cmin, int gap) {
// 	if (n <= 0) return 0;
// 	if (cmin < 0) cmin = 0;
// 	if (gap < 0) gap = 0;
// 	gint64 need = (gint64)n * ((gint64)cmin + 2 * (gint64)gap + W4L_REFLOW_LINE);
// 	return need > G_MAXINT ? G_MAXINT : (int)need;
// }
//
// /* Whether n columns sit side by side in width px (< 0: not known yet,
//  * measured at the natural width, which is the row's). */
// static gboolean w4l_reflow_in_row(int width, int n, int cmin, int gap) {
// 	return n > 0 && (width < 0 || width >= w4l_reflow_row_width(n, cmin, gap));
// }
//
// /* Column i of n side by side in width px: its x and width. The columns
//  * share the width equally; a divider sits at the start of every share
//  * but the first, the gap on both sides of it. */
// static void w4l_reflow_slot(int width, int n, int i, int gap, int *x, int *w) {
// 	int x0 = (int)((gint64)width * i / n), x1 = (int)((gint64)width * (i + 1) / n);
// 	if (i > 0) x0 += W4L_REFLOW_LINE + gap;
// 	if (i < n - 1) x1 -= gap;
// 	*x = x0;
// 	*w = x1 > x0 ? x1 - x0 : 0;
// }
//
// typedef struct {
// 	GtkWidget *cols[W4L_REFLOW_MAX], *divs[W4L_REFLOW_MAX];
// 	int n, nd, gap, cmin, cnat;
// } W4lReflow;
//
// /* The shown columns and the dividers of w in order, the gap, and the
//  * widest minimum and natural width of a column. Dividers count whether
//  * or not the last layout had a place for them (child visibility). */
// static void w4l_reflow_read(GtkWidget *w, W4lReflow *r) {
// 	memset(r, 0, sizeof *r);
// 	r->gap = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_REFLOW_GAP_KEY));
// 	if (r->gap < 0) r->gap = 0;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		if (gtk_widget_has_css_class(c, W4L_REFLOW_DIVIDER)) {
// 			if (gtk_widget_get_visible(c) && r->nd < W4L_REFLOW_MAX) r->divs[r->nd++] = c;
// 			continue;
// 		}
// 		if (!gtk_widget_should_layout(c) || r->n == W4L_REFLOW_MAX) continue;
// 		int m = 0, n = 0;
// 		gtk_widget_measure(c, GTK_ORIENTATION_HORIZONTAL, -1, &m, &n, NULL, NULL);
// 		if (m > r->cmin) r->cmin = m;
// 		if (n > r->cnat) r->cnat = n;
// 		r->cols[r->n++] = c;
// 	}
// }
//
// static void w4l_reflow_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	W4lReflow r;
// 	w4l_reflow_read(w, &r);
// 	*min = *nat = 0;
// 	if (r.n == 0) return;
// 	int between = (r.n - 1) * (2 * r.gap + W4L_REFLOW_LINE);
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		*min = r.cmin;
// 		*nat = w4l_reflow_row_width(r.n, r.cnat, r.gap);
// 		if (*nat < *min) *nat = *min;
// 		return;
// 	}
// 	gboolean row = w4l_reflow_in_row(for_size, r.n, r.cmin, r.gap);
// 	for (int i = 0; i < r.n; i++) {
// 		int cw = for_size, x, m = 0, n = 0;
// 		if (row && for_size >= 0) w4l_reflow_slot(for_size, r.n, i, r.gap, &x, &cw);
// 		gtk_widget_measure(r.cols[i], o, cw, &m, &n, NULL, NULL);
// 		if (!row) {
// 			*min += m;
// 			*nat += n;
// 			continue;
// 		}
// 		if (m > *min) *min = m;
// 		if (n > *nat) *nat = n;
// 	}
// 	if (!row) {
// 		*min += between;
// 		*nat += between;
// 	}
// }
//
// static void w4l_reflow_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	W4lReflow r;
// 	w4l_reflow_read(w, &r);
// 	/* A divider with no column after it (a column is hidden) has no place. */
// 	for (int i = 0; i < r.nd; i++) {
// 		gboolean used = i < r.n - 1;
// 		if (gtk_widget_get_child_visible(r.divs[i]) != used) gtk_widget_set_child_visible(r.divs[i], used);
// 	}
// 	if (r.nd > r.n - 1) r.nd = r.n > 0 ? r.n - 1 : 0;
// 	if (r.n == 0) return;
// 	gboolean rtl = gtk_widget_get_direction(w) == GTK_TEXT_DIR_RTL;
// 	if (w4l_reflow_in_row(width, r.n, r.cmin, r.gap)) {
// 		for (int i = 0; i < r.n; i++) {
// 			int x, cw;
// 			w4l_reflow_slot(width, r.n, i, r.gap, &x, &cw);
// 			GtkAllocation a = { rtl ? width - x - cw : x, 0, cw, height };
// 			gtk_widget_size_allocate(r.cols[i], &a, -1);
// 			if (i > 0 && i - 1 < r.nd) {
// 				int dx = (int)((gint64)width * i / r.n);
// 				GtkAllocation d = { rtl ? width - dx - W4L_REFLOW_LINE : dx, 0, W4L_REFLOW_LINE, height };
// 				gtk_widget_size_allocate(r.divs[i - 1], &d, -1);
// 			}
// 		}
// 	} else {
// 		GtkRequestedSize sizes[W4L_REFLOW_MAX];
// 		int extra = height - (r.n - 1) * (2 * r.gap + W4L_REFLOW_LINE);
// 		for (int i = 0; i < r.n; i++) {
// 			sizes[i].data = r.cols[i];
// 			gtk_widget_measure(r.cols[i], GTK_ORIENTATION_VERTICAL, width,
// 				&sizes[i].minimum_size, &sizes[i].natural_size, NULL, NULL);
// 			extra -= sizes[i].minimum_size;
// 		}
// 		if (extra > 0) extra = gtk_distribute_natural_allocation(extra, r.n, sizes);
// 		if (extra > 0) sizes[r.n - 1].minimum_size += extra;
// 		int y = 0;
// 		for (int i = 0; i < r.n; i++) {
// 			if (i > 0) {
// 				y += r.gap;
// 				if (i - 1 < r.nd) {
// 					GtkAllocation d = { 0, y, width, W4L_REFLOW_LINE };
// 					gtk_widget_size_allocate(r.divs[i - 1], &d, -1);
// 				}
// 				y += W4L_REFLOW_LINE + r.gap;
// 			}
// 			GtkAllocation a = { 0, y, width, sizes[i].minimum_size };
// 			gtk_widget_size_allocate(r.cols[i], &a, -1);
// 			y += sizes[i].minimum_size;
// 		}
// 	}
// }
//
// static void w4l_set_reflow_layout(uintptr_t p, int gap) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	g_object_set_data(G_OBJECT(w), W4L_REFLOW_GAP_KEY, GINT_TO_POINTER(gap));
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_settings_mode, w4l_reflow_measure, w4l_reflow_allocate));
// }
//
// static void w4l_set_reflow_gap(uintptr_t p, int gap) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	if (GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_REFLOW_GAP_KEY)) == gap) return;
// 	g_object_set_data(G_OBJECT(w), W4L_REFLOW_GAP_KEY, GINT_TO_POINTER(gap));
// 	gtk_widget_queue_resize(w);
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// reflowDividerClass marks the dividers of reflow columns (the layout
// tells them from the columns by it).
const reflowDividerClass = "reflow-divider"

// clampWidth is w4l_clamp_width: the width of a clamped child in a box
// width px wide, at most limit (<= 0: no limit) and never under the
// child's minimum.
func clampWidth(width, limit, childMin int) int {
	return int(C.w4l_clamp_width(C.int(width), C.int(limit), C.int(childMin)))
}

// reflowRowWidth is w4l_reflow_row_width: the width n columns whose
// widest minimum is colMin need to sit side by side, gap px from the
// dividers between them.
func reflowRowWidth(n, colMin, gap int) int {
	return int(C.w4l_reflow_row_width(C.int(n), C.int(colMin), C.int(gap)))
}

// reflowInRow is w4l_reflow_in_row: whether the columns sit side by side
// in width px (< 0: not known, the natural layout).
func reflowInRow(width, n, colMin, gap int) bool {
	return C.w4l_reflow_in_row(C.int(width), C.int(n), C.int(colMin), C.int(gap)) != 0
}

// reflowSlot is w4l_reflow_slot: the x and width of column i of n side by
// side in width px.
func reflowSlot(width, n, i, gap int) (x, w int) {
	if n <= 0 || i < 0 || i >= n {
		return 0, 0
	}
	var cx, cw C.int
	C.w4l_reflow_slot(C.int(width), C.int(n), C.int(i), C.int(gap), &cx, &cw)
	return int(cx), int(cw)
}

// newWidthClamp shows child at most limit px wide (at 100 %: the limit
// follows the UI scale, as the paddings and the text inside do), at the
// start edge of the room it gets.
func newWidthClamp(child gtk.Widgetter, limit int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_clamp_layout(chatWidgetPtr(b), C.int(scaleSize(limit, uiScalePercent)))
	runtime.KeepAlive(b)
	b.Append(child)
	followUIScale(b, func(percent int) {
		C.w4l_set_clamp_max(chatWidgetPtr(b), C.int(scaleSize(limit, percent)))
		runtime.KeepAlive(b)
	})
	return b
}

// newReflowColumns lays cols out side by side, sharing the width equally
// with a divider between each two and gap px (at 100 %) on both sides of
// it, and one under the other in a box too narrow for that.
func newReflowColumns(gap int, cols ...gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_reflow_layout(chatWidgetPtr(b), C.int(scaleSize(gap, uiScalePercent)))
	runtime.KeepAlive(b)
	for i, c := range cols {
		if i > 0 {
			d := gtk.NewBox(gtk.OrientationHorizontal, 0)
			d.AddCSSClass(reflowDividerClass)
			b.Append(d)
		}
		b.Append(c)
	}
	followUIScale(b, func(percent int) {
		C.w4l_set_reflow_gap(chatWidgetPtr(b), C.int(scaleSize(gap, percent)))
		runtime.KeepAlive(b)
	})
	return b
}
