package gtkui

// status_card_layout.go: the place of the status viewer's card as a
// GtkCustomLayout written in C (gotk4 cannot subclass GtkLayoutManager,
// see chatlayout.go). The card is a portrait (548:865) as high as the
// viewer, like a phone's screen. In a short window that made it too
// narrow for its own controls (243 px in a 400 px high window): the reply
// row reached out of the card, where it is cut off. The card is now never
// narrower than its header and footer need, and never wider than the
// window.
//
// The reply field is laid out here too. Typing a reply hides the quick
// reactions so that the text gets their room; the field asks for the
// room of both all the same, or the card, which is as wide as its footer
// needs, would change width with the first character typed.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_STORY_RATIO_W 548
// #define W4L_STORY_RATIO_H 865
// #define W4L_STORY_RULERS 2
//
// static const char *w4l_story_ruler_keys[W4L_STORY_RULERS] = { "w4l-story-ruler-0", "w4l-story-ruler-1" };
//
// static GtkSizeRequestMode w4l_story_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_CONSTANT_SIZE;
// }
//
// /* The card's size in a box width x height px: as high as the box and
//  * 548:865 as wide; in a box too narrow for that, as wide as the box and
//  * as high as the ratio gives. A card narrower than need (what its
//  * controls take) is widened to it, as far as the box goes. */
// static void w4l_story_card(int width, int height, int need, int *cw, int *ch) {
// 	if (width < 0) width = 0;
// 	if (height < 0) height = 0;
// 	gint64 w = ((gint64)height * W4L_STORY_RATIO_W + W4L_STORY_RATIO_H / 2) / W4L_STORY_RATIO_H;
// 	gint64 h = height;
// 	if (w > width) {
// 		w = width;
// 		h = ((gint64)width * W4L_STORY_RATIO_H + W4L_STORY_RATIO_W / 2) / W4L_STORY_RATIO_W;
// 		if (h > height) h = height;
// 	}
// 	if (w < need) w = need < width ? need : width;
// 	*cw = (int)w;
// 	*ch = (int)h;
// }
//
// /* The widest minimum of the shown rulers: the rows inside the card
//  * that must not be cut off. They lie over the card (GtkOverlay), so the
//  * card's own minimum does not count them. */
// static int w4l_story_need(GtkWidget *w) {
// 	int need = 0;
// 	for (int i = 0; i < W4L_STORY_RULERS; i++) {
// 		GtkWidget *r = g_object_get_data(G_OBJECT(w), w4l_story_ruler_keys[i]);
// 		if (!r || !gtk_widget_get_visible(r)) continue;
// 		int m = 0;
// 		gtk_widget_measure(r, GTK_ORIENTATION_HORIZONTAL, -1, &m, NULL, NULL, NULL);
// 		if (m > need) need = m;
// 	}
// 	return need;
// }
//
// static void w4l_story_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *card = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	/* The viewer is a full page: the card takes what the window has. */
// 	if (card && gtk_widget_should_layout(card)) gtk_widget_measure(card, o, -1, min, nat, NULL, NULL);
// }
//
// static void w4l_story_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *card = gtk_widget_get_first_child(w);
// 	if (!card || !gtk_widget_should_layout(card)) return;
// 	int cw, ch;
// 	w4l_story_card(width, height, w4l_story_need(w), &cw, &ch);
// 	GtkAllocation a = { (width - cw) / 2, (height - ch) / 2, cw, ch };
// 	gtk_widget_size_allocate(card, &a, -1);
// }
//
// static void w4l_set_story_layout(uintptr_t p) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_story_mode, w4l_story_measure, w4l_story_allocate));
// }
//
// static void w4l_set_story_ruler(uintptr_t p, int i, uintptr_t ruler) {
// 	if (i < 0 || i >= W4L_STORY_RULERS) return;
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	g_object_set_data_full(G_OBJECT(w), w4l_story_ruler_keys[i], g_object_ref((gpointer)ruler), g_object_unref);
// 	gtk_widget_queue_allocate(w);
// }
//
// /* The reply field's entry (first child) and tail (second child: the
//  * quick reactions); NULL for one that is missing or hidden. The tail
//  * counts while it is merely out of the layout (child visibility). */
// static GtkWidget *w4l_reply_children(GtkWidget *w, GtkWidget **tail) {
// 	GtkWidget *entry = gtk_widget_get_first_child(w);
// 	*tail = entry ? gtk_widget_get_next_sibling(entry) : NULL;
// 	if (*tail && !gtk_widget_get_visible(*tail)) *tail = NULL;
// 	if (entry && !gtk_widget_get_visible(entry)) entry = NULL;
// 	return entry;
// }
//
// /* The width the entry gets in a field width px wide beside a tail tail
//  * px wide, shown or not: all of it without the tail. */
// static int w4l_reply_entry_width(int width, int tail, gboolean tail_shown) {
// 	if (width < 0) width = 0;
// 	if (!tail_shown || tail <= 0) return width;
// 	return tail < width ? width - tail : 0;
// }
//
// static void w4l_reply_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *tail, *entry = w4l_reply_children(w, &tail);
// 	GtkWidget *kids[2] = { entry, tail };
// 	*min = *nat = 0;
// 	for (int i = 0; i < 2; i++) {
// 		if (!kids[i]) continue;
// 		int m = 0, n = 0;
// 		gtk_widget_measure(kids[i], o, -1, &m, &n, NULL, NULL);
// 		if (o == GTK_ORIENTATION_HORIZONTAL) {
// 			*min += m;
// 			*nat += n;
// 		} else {
// 			if (m > *min) *min = m;
// 			if (n > *nat) *nat = n;
// 		}
// 	}
// }
//
// static void w4l_reply_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *tail, *entry = w4l_reply_children(w, &tail);
// 	gboolean rtl = gtk_widget_get_direction(w) == GTK_TEXT_DIR_RTL;
// 	gboolean shown = tail && gtk_widget_get_child_visible(tail);
// 	int tw = 0;
// 	if (tail) gtk_widget_measure(tail, GTK_ORIENTATION_HORIZONTAL, -1, &tw, NULL, NULL, NULL);
// 	if (tw > width) tw = width;
// 	int ew = w4l_reply_entry_width(width, tw, shown);
// 	if (shown) {
// 		GtkAllocation a = { rtl ? 0 : width - tw, 0, tw, height };
// 		gtk_widget_size_allocate(tail, &a, -1);
// 	}
// 	if (entry && gtk_widget_get_child_visible(entry)) {
// 		GtkAllocation a = { rtl ? width - ew : 0, 0, ew, height };
// 		gtk_widget_size_allocate(entry, &a, -1);
// 	}
// }
//
// static void w4l_set_reply_layout(uintptr_t p) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_story_mode, w4l_reply_measure, w4l_reply_allocate));
// }
//
// /* Takes the field's tail out of the layout or back into it; the field's
//  * own size does not change. */
// static void w4l_reply_show_tail(uintptr_t p, gboolean shown) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	GtkWidget *entry = gtk_widget_get_first_child(w);
// 	GtkWidget *tail = entry ? gtk_widget_get_next_sibling(entry) : NULL;
// 	if (!tail || gtk_widget_get_child_visible(tail) == shown) return;
// 	gtk_widget_set_child_visible(tail, shown);
// 	gtk_widget_queue_allocate(w);
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// storyCardSize is w4l_story_card: the size of the status card in a box
// width×height px, at least need px wide where the box has the room.
func storyCardSize(width, height, need int) (w, h int) {
	var cw, ch C.int
	C.w4l_story_card(C.int(width), C.int(height), C.int(need), &cw, &ch)
	return int(cw), int(ch)
}

// newStoryCardBox centres card in the room it gets, sized by
// storyCardSize: never narrower than the widest of rulers (at most two
// rows inside the card that must fit it) while they are shown.
func newStoryCardBox(card gtk.Widgetter, rulers ...gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_story_layout(chatWidgetPtr(b))
	b.Append(card)
	for i, r := range rulers {
		C.w4l_set_story_ruler(chatWidgetPtr(b), C.int(i), chatWidgetPtr(r))
		runtime.KeepAlive(r)
	}
	runtime.KeepAlive(b)
	return b
}

// replyEntryWidth is w4l_reply_entry_width: the width of the reply
// field's entry in a field width px wide whose tail is tail px wide,
// shown or not.
func replyEntryWidth(width, tail int, tailShown bool) int {
	return int(C.w4l_reply_entry_width(C.int(width), C.int(tail), cBool(tailShown)))
}

// newStoryReplyField is the status viewer's reply field: entry and,
// after it, tail (the quick reactions). The field asks for the room of
// both whether or not the tail shows (showStoryReplyTail): hidden, its
// room goes to the entry and the field keeps its size.
func newStoryReplyField(entry, tail gtk.Widgetter) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	C.w4l_set_reply_layout(chatWidgetPtr(b))
	runtime.KeepAlive(b)
	b.Append(entry)
	b.Append(tail)
	return b
}

// showStoryReplyTail shows the tail of a newStoryReplyField or takes it
// out of sight (and of the focus chain); the entry fills the field then.
func showStoryReplyTail(field *gtk.Box, shown bool) {
	C.w4l_reply_show_tail(chatWidgetPtr(field), cBool(shown))
	runtime.KeepAlive(field)
}
