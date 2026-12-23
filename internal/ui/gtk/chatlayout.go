package gtkui

// chatlayout.go: two small GtkCustomLayout managers written in C, because
// gotk4 (v0.3.1, v0.4.1) has no constructor for GtkCustomLayout and GTK CSS has no
// percentage widths or floats.
//
//  - row layout: the first child (a message's content) is at most a
//    fraction of the row width plus a per-row fixed extra (margins, avatar
//    column), and is placed by its halign. Copies the web UI's
//    "max-w-[85%] lg:max-w-[65%]" bubble: 85% while the window is narrower
//    than Tailwind's lg breakpoint (1024px at 100% UI scale), else 65%.
//    Content that cannot get as narrow as the row (a 330 px photo with its
//    margins and avatar column in a 400 px chat) is drawn scaled down to
//    the row's width, so a row never makes the list wider than the chat.
//  - bubble side layout: the bubble column and the hover side slot (quick
//    react). The slot is left out while the two do not fit side by side.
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
// #define W4L_POLL_WIDTH 336
// #define W4L_EXTRA_KEY "w4l-row-extra"
// #define W4L_SWIPE_KEY "w4l-row-swipe"
// #define W4L_SCALE_KEY "w4l-row-scale"
// #define W4L_SIDE_KEY "w4l-row-side"
// #define W4L_SIDE_CLASS "bubble-slot-side"
//
// static GtkSizeRequestMode w4l_hfw_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* Bubble width fraction for a window this wide (<= 0: unknown → wide) at
//  * a UI scale of percent (<= 0: 100). The breakpoint is in px of the
//  * unscaled UI: at 150% a window shows what one two thirds as wide shows
//  * at 100%, so it is narrow up to 1536 px. */
// static double w4l_bubble_fraction(int window_width, int percent) {
// 	if (percent <= 0) percent = 100;
// 	if (window_width > 0 && (gint64)window_width * 100 < (gint64)W4L_LG_BREAKPOINT * percent)
// 		return W4L_BUBBLE_FRACTION_NARROW;
// 	return W4L_BUBBLE_FRACTION_WIDE;
// }
//
// /* The UI scale of row in percent (w4l_set_row_scale; 100 when unset). */
// static int w4l_row_scale(GtkWidget *row) {
// 	int percent = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(row), W4L_SCALE_KEY));
// 	return percent > 0 ? percent : 100;
// }
//
// /* Width the hover side slot of row takes beside the bubble (0: none). */
// static int w4l_row_side_width(GtkWidget *row) {
// 	GtkWidget *side = g_object_get_data(G_OBJECT(row), W4L_SIDE_KEY);
// 	int min = 0;
// 	if (side && gtk_widget_get_visible(side))
// 		gtk_widget_measure(side, GTK_ORIENTATION_HORIZONTAL, -1, &min, NULL, NULL, NULL);
// 	return min;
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
// /* Width of the content of row in a row width px wide. A result above
//  * width is the content's minimum: it does not fit and is scaled down
//  * (w4l_row_fit). */
// static int w4l_row_child_width(GtkWidget *row, GtkWidget *child, int width) {
// 	int cmin = 0, cnat = 0;
// 	gtk_widget_measure(child, GTK_ORIENTATION_HORIZONTAL, -1, &cmin, &cnat, NULL, NULL);
// 	/* Keep captions and quoted text within the reserved photo width. The
// 	 * side slot is not part of the minimum: it comes on top while it fits. */
// 	if (gtk_widget_has_css_class(row, "photo-row")) {
// 		int cw = cmin + w4l_row_side_width(row);
// 		return cw > width ? cmin : cw;
// 	}
// 	int extra = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(row), W4L_EXTRA_KEY));
// 	int percent = w4l_row_scale(row);
// 	/* Polls prefer a consistent card width, subject to the normal row cap. */
// 	if (gtk_widget_has_css_class(row, "poll-row")) cnat = (W4L_POLL_WIDTH * percent + 50) / 100 + extra;
// 	int cap = (int)(width * w4l_bubble_fraction(w4l_window_width(row), percent)) + extra;
// 	int cw = cnat < cap ? cnat : cap;
// 	if (cw > width) cw = width;
// 	if (cw < cmin) cw = cmin;
// 	return cw;
// }
//
// /* Factor that fits content cw px wide into a row width px wide (1: it
//  * fits as it is). */
// static double w4l_row_fit(int cw, int width) {
// 	if (cw <= width || cw <= 0) return 1;
// 	return (double)(width > 1 ? width : 1) / cw;
// }
//
// /* Height (rounded up) of content h px high once it is drawn at
//  * w4l_row_fit(cw, width). */
// static int w4l_row_fit_height(int h, int cw, int width) {
// 	if (cw <= width || cw <= 0) return h;
// 	if (width < 1) width = 1;
// 	return (int)(((gint64)h * width + cw - 1) / cw);
// }
//
// static void w4l_row_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *child = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	if (child == NULL || !gtk_widget_should_layout(child)) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		gtk_widget_measure(child, o, -1, min, nat, NULL, NULL);
// 		/* Content wider than the row is scaled down, so no content sets
// 		 * the row's (and with it the list's) minimum width. */
// 		*min = 0;
// 		return;
// 	}
// 	int cw = for_size < 0 ? -1 : w4l_row_child_width(w, child, for_size);
// 	gtk_widget_measure(child, o, cw, min, nat, NULL, NULL);
// 	if (for_size >= 0 && cw > for_size) {
// 		*min = w4l_row_fit_height(*min, cw, for_size);
// 		*nat = w4l_row_fit_height(*nat, cw, for_size);
// 	}
// }
//
// static void w4l_row_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *child = gtk_widget_get_first_child(w);
// 	if (child == NULL || !gtk_widget_should_layout(child)) return;
// 	int cw = w4l_row_child_width(w, child, width);
// 	double s = w4l_row_fit(cw, width);
// 	int shown = cw > width ? width : cw; /* width the content covers */
// 	int x = 0;
// 	GtkAlign align = gtk_widget_get_halign(child);
// 	if (align == GTK_ALIGN_FILL && gtk_widget_has_css_class(w, "poll-row")) {
// 		if (gtk_widget_has_css_class(w, "announcement")) align = GTK_ALIGN_CENTER;
// 		else if (gtk_widget_has_css_class(w, "poll-out")) align = GTK_ALIGN_END;
// 	}
// 	switch (align) {
// 	case GTK_ALIGN_END: x = width - shown; break;
// 	case GTK_ALIGN_CENTER: x = (width - shown) / 2; break;
// 	default: break;
// 	}
// 	// Swiping moves the content without changing the row's measurements.
// 	int dx = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_SWIPE_KEY));
// 	if (s < 1) {
// 		/* Too wide for the row: laid out at its minimum width and drawn
// 		 * scaled down to the row's. */
// 		int chmin = 0;
// 		gtk_widget_measure(child, GTK_ORIENTATION_VERTICAL, cw, &chmin, NULL, NULL, NULL);
// 		int ch = (int)(height / s);
// 		if (ch < chmin) ch = chmin;
// 		graphene_point_t at = GRAPHENE_POINT_INIT(x + dx, 0);
// 		gtk_widget_allocate(child, cw, ch, -1, gsk_transform_scale(gsk_transform_translate(NULL, &at), s, s));
// 	} else {
// 		GtkAllocation a = { x + dx, 0, cw, height };
// 		gtk_widget_size_allocate(child, &a, -1);
// 	}
// 	GtkWidget *arrow = gtk_widget_get_next_sibling(child);
// 	if (arrow && gtk_widget_should_layout(arrow)) {
// 		int size = 32;
// 		int center = x + dx / 2 + (dx < 0 ? shown : 0);
// 		GtkAllocation icon = { center - size/2, (height-size)/2, size, size };
// 		gtk_widget_size_allocate(arrow, &icon, -1);
// 	}
// }
//
// /* The bubble column and the visible side slot of a bubble side box (either
//  * may be NULL), and whether the slot comes first. */
// static void w4l_bside_children(GtkWidget *w, GtkWidget **col, GtkWidget **side, gboolean *side_first) {
// 	*col = *side = NULL;
// 	*side_first = FALSE;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		if (gtk_widget_has_css_class(c, W4L_SIDE_CLASS)) {
// 			/* get_visible, not should_layout: a slot left out below is
// 			 * child-hidden and must come back with the room. */
// 			if (gtk_widget_get_visible(c)) {
// 				*side = c;
// 				*side_first = *col == NULL;
// 			}
// 		} else if (*col == NULL && gtk_widget_should_layout(c)) {
// 			*col = c;
// 		}
// 	}
// }
//
// /* Splits width between the column and the side slot: the slot's width (0
//  * when it is left out because the column needs the room) and the
//  * column's. width < 0: unconstrained. */
// static void w4l_bside_split(GtkWidget *col, GtkWidget *side, int width, int *cw, int *sw) {
// 	int cmin = 0, cnat = 0;
// 	*sw = 0;
// 	gtk_widget_measure(col, GTK_ORIENTATION_HORIZONTAL, -1, &cmin, &cnat, NULL, NULL);
// 	if (side) gtk_widget_measure(side, GTK_ORIENTATION_HORIZONTAL, -1, sw, NULL, NULL, NULL);
// 	if (width < 0) {
// 		*cw = -1;
// 		return;
// 	}
// 	if (width - *sw < cmin) *sw = 0;
// 	*cw = width - *sw;
// 	/* Like a box: only a column that expands (a poll) takes spare room. */
// 	if (*cw > cnat && !gtk_widget_compute_expand(col, GTK_ORIENTATION_HORIZONTAL)) *cw = cnat;
// 	if (*cw < cmin) *cw = cmin;
// }
//
// static void w4l_bside_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *col, *side;
// 	gboolean side_first;
// 	*min = *nat = 0;
// 	w4l_bside_children(w, &col, &side, &side_first);
// 	if (col == NULL) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		/* The slot adds to the natural width only: the minimum is the
// 		 * column's, so the slot never makes a row wider than its chat. */
// 		int sw = 0;
// 		gtk_widget_measure(col, o, -1, min, nat, NULL, NULL);
// 		if (side) gtk_widget_measure(side, o, -1, &sw, NULL, NULL, NULL);
// 		*nat += sw;
// 		return;
// 	}
// 	int cw, sw;
// 	w4l_bside_split(col, side, for_size, &cw, &sw);
// 	gtk_widget_measure(col, o, cw, min, nat, NULL, NULL);
// 	if (side && (sw > 0 || for_size < 0)) {
// 		int smin = 0, snat = 0;
// 		gtk_widget_measure(side, o, -1, &smin, &snat, NULL, NULL);
// 		if (smin > *min) *min = smin;
// 		if (snat > *nat) *nat = snat;
// 	}
// }
//
// static void w4l_bside_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *col, *side;
// 	gboolean side_first;
// 	w4l_bside_children(w, &col, &side, &side_first);
// 	if (col == NULL) return;
// 	int cw, sw;
// 	w4l_bside_split(col, side, width, &cw, &sw);
// 	if (side) gtk_widget_set_child_visible(side, sw > 0);
// 	/* The column stays at the slot's side of the box (the row places the
// 	 * box at the chat's edge on the other side). */
// 	GtkAllocation ca = { side_first ? width - cw : 0, 0, cw, height };
// 	gtk_widget_size_allocate(col, &ca, -1);
// 	if (side && sw > 0) {
// 		GtkAllocation sa = { side_first ? width - cw - sw : cw, 0, sw, height };
// 		gtk_widget_size_allocate(side, &sa, -1);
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
// static void w4l_set_row_scale(uintptr_t widget_ptr, int percent) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	if (GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), W4L_SCALE_KEY)) == percent) return;
// 	g_object_set_data(G_OBJECT(w), W4L_SCALE_KEY, GINT_TO_POINTER(percent));
// 	gtk_widget_queue_resize(w);
// }
//
// /* side is a descendant of the row: the row outlives it. */
// static void w4l_set_row_side(uintptr_t widget_ptr, uintptr_t side_ptr) {
// 	g_object_set_data(G_OBJECT((gpointer)widget_ptr), W4L_SIDE_KEY, (gpointer)side_ptr);
// }
//
// static void w4l_set_bside_layout(uintptr_t widget_ptr) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)widget_ptr);
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_hfw_mode, w4l_bside_measure, w4l_bside_allocate));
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
// space (margins, avatar column) not counted against the 65% cap. The row
// follows the UI scale (the cap's breakpoint and the poll card width).
func newRowContainer(extra int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_row_layout(chatWidgetPtr(b), C.int(extra))
	runtime.KeepAlive(b)
	followUIScale(b, func(percent int) {
		C.w4l_set_row_scale(chatWidgetPtr(b), C.int(percent))
		runtime.KeepAlive(b)
	})
	return b
}

// setRowSide tells a row container which of its descendants is the hover
// side slot: a photo row reserves the slot's width beside the photo while
// both fit.
func setRowSide(row *gtk.Box, side gtk.Widgetter) {
	C.w4l_set_row_side(chatWidgetPtr(row), chatWidgetPtr(side))
	runtime.KeepAlive(row)
	runtime.KeepAlive(side)
}

// newBubbleSideBox returns a container for a bubble column and its hover
// side slot (the child with the "bubble-slot-side" class), in either order.
// The slot takes its width beside the column while both fit and is left
// out (not shown) while the column needs the whole width.
func newBubbleSideBox() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_bside_layout(chatWidgetPtr(b))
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
// width at 100% UI scale (exposed for tests; the layout calls the C function
// directly).
func bubbleFraction(windowWidth int) float64 { return bubbleFractionAt(windowWidth, 100) }

// bubbleFractionAt is bubbleFraction at a UI scale of percent.
func bubbleFractionAt(windowWidth, percent int) float64 {
	return float64(C.w4l_bubble_fraction(C.int(windowWidth), C.int(percent)))
}

// rowFit is the factor a row width px wide draws content cw px wide at (1
// when it fits; exposed for tests).
func rowFit(cw, width int) float64 { return float64(C.w4l_row_fit(C.int(cw), C.int(width))) }

// newBubbleBody returns a container for exactly two children appended in
// order: the text *gtk.Label, then the footer. The footer floats into the
// label's last line when there is room.
func newBubbleBody() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_body_layout(chatWidgetPtr(b))
	runtime.KeepAlive(b)
	return b
}
