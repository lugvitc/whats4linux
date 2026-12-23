package gtkui

// gallery_strip_layout.go: the row of media previews on the chat info
// page as a GtkCustomLayout written in C (gotk4 cannot subclass
// GtkLayoutManager, see chatlayout.go). Its tiles are squares that share
// the row equally: as large as the gallery's tiles where the panel has
// the room, smaller where it has not. With a fixed side, three tiles and
// the paddings around them needed 412 px, so a group's info panel was
// 13 px wider than a contact's 400 px (and 41 px at the largest UI scale)
// and the chat beside it changed width from chat to chat.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_STRIP_GAP_KEY "w4l-strip-gap"
// #define W4L_STRIP_MIN_KEY "w4l-strip-min"
// #define W4L_STRIP_MAX_KEY "w4l-strip-max"
//
// static GtkSizeRequestMode w4l_strip_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* The side of each of n square tiles sharing width px with gap px
//  * between two: an equal share, at least min and at most max. */
// static int w4l_strip_side(int width, int n, int gap, int min, int max) {
// 	if (n <= 0) return 0;
// 	if (gap < 0) gap = 0;
// 	if (min < 0) min = 0;
// 	if (max < min) max = min;
// 	gint64 side = ((gint64)width - (gint64)(n - 1) * gap) / n;
// 	if (side > max) side = max;
// 	if (side < min) side = min;
// 	return (int)side;
// }
//
// /* The width n tiles of that side take. */
// static int w4l_strip_width(int n, int gap, int side) {
// 	if (n <= 0) return 0;
// 	if (gap < 0) gap = 0;
// 	if (side < 0) side = 0;
// 	gint64 w = (gint64)n * side + (gint64)(n - 1) * gap;
// 	return w > G_MAXINT ? G_MAXINT : (int)w;
// }
//
// /* The strip's places: one per child, shown or not (a chat with one
//  * media keeps a tile of the usual size), and whether any child shows. */
// static int w4l_strip_slots(GtkWidget *w, gboolean *any) {
// 	int n = 0;
// 	*any = FALSE;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		n++;
// 		if (gtk_widget_should_layout(c)) *any = TRUE;
// 	}
// 	return n;
// }
//
// static void w4l_strip_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GObject *obj = G_OBJECT(w);
// 	int gap = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_GAP_KEY));
// 	int smin = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_MIN_KEY));
// 	int smax = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_MAX_KEY));
// 	gboolean any;
// 	int n = w4l_strip_slots(w, &any);
// 	*min = *nat = 0;
// 	if (!any) return;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		*min = w4l_strip_width(n, gap, smin);
// 		*nat = w4l_strip_width(n, gap, smax);
// 		if (*nat < *min) *nat = *min;
// 		return;
// 	}
// 	if (for_size < 0) {
// 		/* Any width: the tiles are between their smallest and largest. */
// 		*min = smin;
// 		*nat = smax > smin ? smax : smin;
// 		return;
// 	}
// 	*min = *nat = w4l_strip_side(for_size, n, gap, smin, smax);
// }
//
// static void w4l_strip_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GObject *obj = G_OBJECT(w);
// 	int gap = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_GAP_KEY));
// 	int smin = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_MIN_KEY));
// 	int smax = GPOINTER_TO_INT(g_object_get_data(obj, W4L_STRIP_MAX_KEY));
// 	gboolean any;
// 	int n = w4l_strip_slots(w, &any);
// 	if (!any) return;
// 	if (gap < 0) gap = 0;
// 	int side = w4l_strip_side(width, n, gap, smin, smax);
// 	gboolean rtl = gtk_widget_get_direction(w) == GTK_TEXT_DIR_RTL;
// 	int x = 0;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		if (gtk_widget_should_layout(c)) {
// 			GtkAllocation a = { rtl ? width - x - side : x, 0, side, side };
// 			gtk_widget_size_allocate(c, &a, -1);
// 		}
// 		x += side + gap;
// 	}
// }
//
// static void w4l_set_strip_layout(uintptr_t p, int gap, int min, int max) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	GObject *obj = G_OBJECT(w);
// 	g_object_set_data(obj, W4L_STRIP_GAP_KEY, GINT_TO_POINTER(gap));
// 	g_object_set_data(obj, W4L_STRIP_MIN_KEY, GINT_TO_POINTER(min));
// 	g_object_set_data(obj, W4L_STRIP_MAX_KEY, GINT_TO_POINTER(max));
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_strip_mode, w4l_strip_measure, w4l_strip_allocate));
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// galleryStripTileMin is the smallest preview tile of the info page's
// strip: small enough that the strip never decides the panel's width.
const galleryStripTileMin = 48

// galleryStripSide is w4l_strip_side: the side of each of n square tiles
// sharing width px with gap px between two, at least minSide and at most
// maxSide.
func galleryStripSide(width, n, gap, minSide, maxSide int) int {
	return int(C.w4l_strip_side(C.int(width), C.int(n), C.int(gap), C.int(minSide), C.int(maxSide)))
}

// galleryStripWidth is w4l_strip_width: the width n tiles of that side
// take with gap px between two.
func galleryStripWidth(n, gap, side int) int {
	return int(C.w4l_strip_width(C.int(n), C.int(gap), C.int(side)))
}

// newGalleryStrip is the box of the info page's media previews: every
// child appended to it is a square tile, galleryTileSide px where the
// row has room for all of them and an equal share of it (never under
// galleryStripTileMin) where it has not. Children must have a minimum
// size of at most galleryStripTileMin.
func newGalleryStrip() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_strip_layout(chatWidgetPtr(b), C.int(galleryTileGap), C.int(galleryStripTileMin), C.int(galleryTileSide))
	runtime.KeepAlive(b)
	return b
}
