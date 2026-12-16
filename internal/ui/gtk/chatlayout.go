package gtkui

// chatlayout.go: two small GtkCustomLayout managers written in C, because
// gotk4 (v0.3.1, v0.4.1) has no constructor for GtkCustomLayout and GTK CSS has no
// percentage widths or floats.
//
//  - row layout: the first child (a message's content) is at most a
//    fraction of the row width plus a per-row fixed extra (margins, avatar
//    column), and is placed by its halign. Copies the web UI's
//    "max-w-[85%] lg:max-w-[65%]" bubble: 85% while the window is narrower
//    than Tailwind's lg breakpoint (1024px), else 65%.
//  - bubble body layout: child 1 is the text label, child 2 the footer
//    (time + ticks). The footer floats into the last text line when it fits,
//    else it gets its own line. Copies the web UI's "float-right" timestamp.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_BUBBLE_FRACTION_WIDE 0.65
// #define W4L_BUBBLE_FRACTION_NARROW 0.85
// #define W4L_LG_BREAKPOINT 1024
// #define W4L_FOOTER_GAP 8
// #define W4L_FOOTER_DROP 0
// #define W4L_EXTRA_KEY "w4l-row-extra"
// #define W4L_SWIPE_KEY "w4l-row-swipe"
//
// static GtkSizeRequestMode w4l_hfw_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* Bubble width fraction for a window this wide (<= 0: unknown → wide). */
// static double w4l_bubble_fraction(int window_width) {
// 	if (window_width > 0 && window_width < W4L_LG_BREAKPOINT) return W4L_BUBBLE_FRACTION_NARROW;
// 	return W4L_BUBBLE_FRACTION_WIDE;
// }
//
// /* Width of the window holding w; before the first allocation its default
//  * width; 0 when unknown. */
// static int w4l_window_width(GtkWidget *w) {
// 	GtkRoot *root = gtk_widget_get_root(w);
// 	if (root == NULL || !GTK_IS_WINDOW(root)) return 0;
// 	int width = gtk_widget_get_width(GTK_WIDGET(root));
// 	if (width <= 0) gtk_window_get_default_size(GTK_WINDOW(root), &width, NULL);
// 	return width;
// }
//
// static int w4l_row_child_width(GtkWidget *row, GtkWidget *child, int width) {
// 	int cmin = 0, cnat = 0;
// 	gtk_widget_measure(child, GTK_ORIENTATION_HORIZONTAL, -1, &cmin, &cnat, NULL, NULL);
// 	/* Keep captions and quoted text within the reserved photo width. */
// 	if (gtk_widget_has_css_class(row, "photo-row")) return cmin;
// 	int extra = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(row), W4L_EXTRA_KEY));
// 	/* Polls prefer a consistent card width, subject to the normal row cap. */
// 	if (gtk_widget_has_css_class(row, "poll-row")) cnat = 336 + extra;
// 	int cap = (int)(width * w4l_bubble_fraction(w4l_window_width(row))) + extra;
// 	int cw = cnat < cap ? cnat : cap;
// 	if (cw > width) cw = width;
// 	if (cw < cmin) cw = cmin;
// 	return cw;
// }
//
// static void w4l_row_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *child = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	if (child == NULL || !gtk_widget_should_layout(child)) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		gtk_widget_measure(child, o, -1, min, nat, NULL, NULL);
// 		return;
// 	}
// 	int cw = for_size < 0 ? -1 : w4l_row_child_width(w, child, for_size);
// 	gtk_widget_measure(child, o, cw, min, nat, NULL, NULL);
// }
//
// static void w4l_row_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *child = gtk_widget_get_first_child(w);
// 	if (child == NULL || !gtk_widget_should_layout(child)) return;
// 	int cw = w4l_row_child_width(w, child, width);
// 	int x = 0;
// 	GtkAlign align = gtk_widget_get_halign(child);
// 	if (align == GTK_ALIGN_FILL && gtk_widget_has_css_class(w, "poll-row")) {
// 		if (gtk_widget_has_css_class(w, "announcement")) align = GTK_ALIGN_CENTER;
// 		else if (gtk_widget_has_css_class(w, "poll-out")) align = GTK_ALIGN_END;
// 	}
// 	switch (align) {
// 	case GTK_ALIGN_END: x = width - cw; break;
// 	case GTK_ALIGN_CENTER: x = (width - cw) / 2; break;
// 	default: break;
// 	}
// 	// Swiping moves the content without changing the row's measurements.
// 	int dx = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_SWIPE_KEY));
// 	GtkAllocation a = { x + dx, 0, cw, height };
// 	gtk_widget_size_allocate(child, &a, -1);
// 	GtkWidget *arrow = gtk_widget_get_next_sibling(child);
// 	if (arrow && gtk_widget_should_layout(arrow)) {
// 		int size = 32;
// 		int center = x + dx / 2 + (dx < 0 ? cw : 0);
// 		GtkAllocation icon = { center - size/2, (height-size)/2, size, size };
// 		gtk_widget_size_allocate(arrow, &icon, -1);
// 	}
// }
//
// static void w4l_set_row_swipe(uintptr_t widget_ptr, int dx) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	g_object_set_data(G_OBJECT(w), W4L_SWIPE_KEY, GINT_TO_POINTER(dx));
// 	gtk_widget_queue_allocate(w);
// }
//
// /* Width in px of the last line of label's text laid out at width px
//  * (-1 = unwrapped). */
// static int w4l_last_line_width(GtkWidget *label, int width) {
// 	PangoLayout *l = pango_layout_copy(gtk_label_get_layout(GTK_LABEL(label)));
// 	pango_layout_set_width(l, width < 0 ? -1 : width * PANGO_SCALE);
// 	int n = pango_layout_get_line_count(l);
// 	int w = 0;
// 	if (n > 0) {
// 		PangoRectangle logical;
// 		pango_layout_line_get_pixel_extents(pango_layout_get_line_readonly(l, n - 1), NULL, &logical);
// 		w = logical.width;
// 	}
// 	g_object_unref(l);
// 	return w;
// }
//
// static gboolean w4l_body_children(GtkWidget *w, GtkWidget **label, GtkWidget **footer) {
// 	*label = gtk_widget_get_first_child(w);
// 	*footer = *label ? gtk_widget_get_next_sibling(*label) : NULL;
// 	return *label != NULL && *footer != NULL && GTK_IS_LABEL(*label);
// }
//
// /* Height of the body at width and whether the footer floats on the last
//  * text line. */
// static int w4l_body_height(GtkWidget *label, GtkWidget *footer, int width,
// 		int *label_h, int *footer_w, int *footer_h, gboolean *floats) {
// 	int fmin, fnat, fhmin, fhnat, lmin, lnat;
// 	gtk_widget_measure(footer, GTK_ORIENTATION_HORIZONTAL, -1, &fmin, &fnat, NULL, NULL);
// 	gtk_widget_measure(footer, GTK_ORIENTATION_VERTICAL, fnat, &fhmin, &fhnat, NULL, NULL);
// 	gtk_widget_measure(label, GTK_ORIENTATION_VERTICAL, width, &lmin, &lnat, NULL, NULL);
// 	*label_h = lnat;
// 	*footer_w = fnat;
// 	*footer_h = fhnat;
// 	*floats = width < 0 || w4l_last_line_width(label, width) + W4L_FOOTER_GAP + fnat <= width;
// 	if (*floats) {
// 		int h = lnat + W4L_FOOTER_DROP;
// 		return h > fhnat ? h : fhnat;
// 	}
// 	return lnat + fhnat;
// }
//
// static void w4l_body_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *label, *footer;
// 	*min = *nat = 0;
// 	if (!w4l_body_children(w, &label, &footer)) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		int lmin, lnat, fmin, fnat;
// 		gtk_widget_measure(label, o, -1, &lmin, &lnat, NULL, NULL);
// 		gtk_widget_measure(footer, o, -1, &fmin, &fnat, NULL, NULL);
// 		*min = lmin > fnat ? lmin : fnat;
// 		int last = w4l_last_line_width(label, -1) + W4L_FOOTER_GAP + fnat;
// 		*nat = lnat > last ? lnat : last;
// 		if (*nat < *min) *nat = *min;
// 		return;
// 	}
// 	int width = for_size;
// 	if (width < 0) {
// 		int m, n;
// 		w4l_body_measure(w, GTK_ORIENTATION_HORIZONTAL, -1, &m, &n, NULL, NULL);
// 		width = n;
// 	}
// 	int lh, fw, fh;
// 	gboolean floats;
// 	*min = *nat = w4l_body_height(label, footer, width, &lh, &fw, &fh, &floats);
// }
//
// static void w4l_body_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *label, *footer;
// 	if (!w4l_body_children(w, &label, &footer)) return;
// 	int lh, fw, fh;
// 	gboolean floats;
// 	w4l_body_height(label, footer, width, &lh, &fw, &fh, &floats);
// 	if (fw > width) fw = width;
// 	GtkAllocation la = { 0, 0, width, lh };
// 	GtkAllocation fa = { width - fw, height - fh, fw, fh };
// 	gtk_widget_size_allocate(label, &la, -1);
// 	gtk_widget_size_allocate(footer, &fa, -1);
// }
//
// static void w4l_set_row_layout(uintptr_t widget_ptr, int extra) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	g_object_set_data(G_OBJECT(w), W4L_EXTRA_KEY, GINT_TO_POINTER(extra));
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_hfw_mode, w4l_row_measure, w4l_row_allocate));
// }
//
// static void w4l_set_row_extra(uintptr_t widget_ptr, int extra) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	if (GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_EXTRA_KEY)) == extra) return;
// 	g_object_set_data(G_OBJECT(w), W4L_EXTRA_KEY, GINT_TO_POINTER(extra));
// 	gtk_widget_queue_resize(w);
// }
//
// static void w4l_set_body_layout(uintptr_t widget_ptr) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_hfw_mode, w4l_body_measure, w4l_body_allocate));
// }
import "C"

import (
	"runtime"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

func chatWidgetPtr(w gtk.Widgetter) C.uintptr_t {
	return C.uintptr_t(coreglib.InternObject(w).Native())
}

// newRowContainer lays out a chat bubble row and an optional swipe arrow.
// extra is fixed horizontal
// space (margins, avatar column) not counted against the 65% cap.
func newRowContainer(extra int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_row_layout(chatWidgetPtr(b), C.int(extra))
	runtime.KeepAlive(b)
	return b
}

// setRowExtra changes a row container's fixed extra width.
func setRowExtra(row *gtk.Box, extra int) {
	C.w4l_set_row_extra(chatWidgetPtr(row), C.int(extra))
	runtime.KeepAlive(row)
}

func setRowSwipe(row *gtk.Box, dx int) {
	C.w4l_set_row_swipe(chatWidgetPtr(row), C.int(dx))
	runtime.KeepAlive(row)
}

// bubbleFraction is the bubble max-width fraction for a window of the given
// width (exposed for tests; the layout calls the C function directly).
func bubbleFraction(windowWidth int) float64 {
	return float64(C.w4l_bubble_fraction(C.int(windowWidth)))
}

// newBubbleBody returns a container for exactly two children appended in
// order: the text *gtk.Label, then the footer. The footer floats into the
// label's last line when there is room.
func newBubbleBody() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_body_layout(chatWidgetPtr(b))
	runtime.KeepAlive(b)
	return b
}
