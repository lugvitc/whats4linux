package gtkui

// call_video.go: the picture of the other side in the call card.
//
//   - The area has the picture's shape: as wide as the card for a
//     landscape picture, as high as callVideoMaxHeight for a portrait one,
//     so nothing is stretched, cut off or surrounded by bars. In a window
//     too low for that the picture gives way: its minimum height is
//     nothing, so a call never raises the window's minimum size for it.
//     (GtkCustomLayout in C, see chatlayout.go.)
//   - A frame becomes a texture owned by GTK alone. A texture made through
//     gotk4 lives until Go's garbage collector has run twice, and the
//     collector sees 24 bytes, not 4 MB: at 30 frames a second about 70
//     pictures (270 MB) were held, 40 of them after the call had ended.
//   - In a group call the pictures of up to callTilesMax people lie side by
//     side in equal tiles, cut to fill them, and together get no more height
//     than one picture; a single one keeps its shape.
//   - Frames are averaged down to about the size shown while they are
//     copied: the Cairo renderer scales what it gets on every repaint.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <string.h>
// #include <gtk/gtk.h>
//
// #define W4L_VIDEO_W_KEY "w4l-video-w"
// #define W4L_VIDEO_H_KEY "w4l-video-h"
// #define W4L_VIDEO_MAX_KEY "w4l-video-max"
// #define W4L_VIDEO_OWN_KEY "w4l-video-own"
// #define W4L_VIDEO_REDUCE_MAX 16
// #define W4L_VIDEO_MIN 24
//
// static int w4l_video_get(GtkWidget *w, const char *key) {
// 	return GPOINTER_TO_INT(g_object_get_data(G_OBJECT(w), key));
// }
//
// /* The size of a vw x vh picture in a width x height box, at most max px
//  * high (<= 0: no limit) and with its shape kept. */
// static void w4l_video_fit(int vw, int vh, int width, int height, int max, int *w, int *h) {
// 	*w = *h = 0;
// 	if (vw <= 0 || vh <= 0 || width <= 0 || height <= 0) return;
// 	if (max > 0 && height > max) height = max;
// 	if ((gint64)width * vh <= (gint64)height * vw) {
// 		*w = width;
// 		*h = (int)(((gint64)width * vh + vw / 2) / vw);
// 	} else {
// 		*h = height;
// 		*w = (int)(((gint64)height * vw + vh / 2) / vh);
// 	}
// 	if (*w < 1) *w = 1;
// 	if (*h < 1) *h = 1;
// }
//
// static GtkSizeRequestMode w4l_video_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* The children are the picture and the note shown while there is none. Then
//  * there is room for our own beside it (call_own.go), as far as there is any. */
// static void w4l_video_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *pic = gtk_widget_get_first_child(w);
// 	*min = *nat = 0;
// 	if (pic && gtk_widget_should_layout(pic) && o == GTK_ORIENTATION_VERTICAL) {
// 		int max = w4l_video_get(w, W4L_VIDEO_MAX_KEY), pw;
// 		w4l_video_fit(w4l_video_get(w, W4L_VIDEO_W_KEY), w4l_video_get(w, W4L_VIDEO_H_KEY),
// 			for_size < 0 ? G_MAXINT / 2 : for_size, G_MAXINT / 2, max, &pw, nat);
// 		return;
// 	}
// 	for (GtkWidget *c = pic ? gtk_widget_get_next_sibling(pic) : NULL; c; c = gtk_widget_get_next_sibling(c)) {
// 		int m = 0, n = 0;
// 		if (!gtk_widget_should_layout(c)) continue;
// 		gtk_widget_measure(c, o, for_size, &m, &n, NULL, NULL);
// 		if (m > *min) *min = m;
// 		if (n > *nat) *nat = n;
// 	}
// 	if (o == GTK_ORIENTATION_VERTICAL) *nat = MAX(*nat, w4l_video_get(w, W4L_VIDEO_OWN_KEY));
// }
//
// static void w4l_video_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c)) {
// 		if (!gtk_widget_should_layout(c)) continue;
// 		GtkAllocation a = { 0, 0, width, height };
// 		if (c == gtk_widget_get_first_child(w)) {
// 			w4l_video_fit(w4l_video_get(w, W4L_VIDEO_W_KEY), w4l_video_get(w, W4L_VIDEO_H_KEY),
// 				width, height, w4l_video_get(w, W4L_VIDEO_MAX_KEY), &a.width, &a.height);
// 			a.x = (width - a.width) / 2;
// 			a.y = (height - a.height) / 2;
// 			gboolean room = a.height >= W4L_VIDEO_MIN;
// 			if (gtk_widget_get_child_visible(c) != room) gtk_widget_set_child_visible(c, room);
// 		}
// 		gtk_widget_size_allocate(c, &a, -1);
// 	}
// }
//
// static void w4l_video_set_layout(uintptr_t p) {
// 	gtk_widget_set_layout_manager(GTK_WIDGET((gpointer)p),
// 		gtk_custom_layout_new(w4l_video_mode, w4l_video_measure, w4l_video_allocate));
// }
//
// /* The tiles of a group call: one keeps its picture's shape (its size is on
//  * the tile, and the most of its height if it is ours), more share two columns,
//  * more than four three; a last row that is not full is in the middle. */
// static int w4l_tiles_columns(int n) { return n > 4 ? 3 : 2; }
// static int w4l_tiles_rows(int n) { return (n + w4l_tiles_columns(n) - 1) / w4l_tiles_columns(n); }
// #define W4L_TILE_GAP 4
//
// static int w4l_tiles_count(GtkWidget *w, GtkWidget **first) {
// 	int n = 0;
// 	for (GtkWidget *c = gtk_widget_get_first_child(w); c; c = gtk_widget_get_next_sibling(c))
// 		if (gtk_widget_should_layout(c) && n++ == 0) *first = c;
// 	return n;
// }
//
// /* The size of each of n tiles in a width x height area. */
// static void w4l_tiles_size(GtkWidget *w, GtkWidget *first, int n, int width, int height, int *tw, int *th) {
// 	int max = w4l_video_get(w, W4L_VIDEO_MAX_KEY), cols = w4l_tiles_columns(n), rows = w4l_tiles_rows(n);
// 	if (max > 0 && height > max) height = max;
// 	if (n == 1) {
// 		int vw = w4l_video_get(first, W4L_VIDEO_W_KEY), vh = w4l_video_get(first, W4L_VIDEO_H_KEY);
// 		int ours = w4l_video_get(first, W4L_VIDEO_MAX_KEY);
// 		if (ours > 0 && height > ours) height = ours;
// 		if (vw <= 0 || vh <= 0) { vw = 16; vh = 9; } /* no picture yet */
// 		w4l_video_fit(vw, vh, width, height, 0, tw, th);
// 		return;
// 	}
// 	*tw = MAX((width - W4L_TILE_GAP * (cols - 1)) / cols, 0);
// 	*th = CLAMP((height - W4L_TILE_GAP * (rows - 1)) / rows, 0, *tw);
// }
//
// static void w4l_tiles_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *first = NULL;
// 	int n = w4l_tiles_count(w, &first), tw, th, rows = w4l_tiles_rows(n);
// 	*min = *nat = 0;
// 	if (n == 0 || o == GTK_ORIENTATION_HORIZONTAL) return;
// 	w4l_tiles_size(w, first, n, for_size < 0 ? G_MAXINT / 2 : for_size, G_MAXINT / 2, &tw, &th);
// 	*nat = rows * th + (rows - 1) * W4L_TILE_GAP;
// }
//
// static void w4l_tiles_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *first = NULL;
// 	int n = w4l_tiles_count(w, &first), tw, th, i = 0, cols = w4l_tiles_columns(n), rows = w4l_tiles_rows(n);
// 	if (n == 0) return;
// 	w4l_tiles_size(w, first, n, width, height, &tw, &th);
// 	int top = (height - rows * th - (rows - 1) * W4L_TILE_GAP) / 2;
// 	for (GtkWidget *c = first; c; c = gtk_widget_get_next_sibling(c)) {
// 		if (!gtk_widget_should_layout(c)) continue;
// 		int mw = 0, mh = 0, in_row = MIN(cols, n - i / cols * cols);
// 		gtk_widget_measure(c, GTK_ORIENTATION_HORIZONTAL, -1, &mw, NULL, NULL, NULL);
// 		gtk_widget_measure(c, GTK_ORIENTATION_VERTICAL, -1, &mh, NULL, NULL, NULL);
// 		gboolean room = tw >= mw && th >= MAX(mh, W4L_VIDEO_MIN);
// 		if (gtk_widget_get_child_visible(c) != room) gtk_widget_set_child_visible(c, room);
// 		GtkAllocation a = { (width - in_row * tw - (in_row - 1) * W4L_TILE_GAP) / 2 + (i % cols) * (tw + W4L_TILE_GAP),
// 			top + (i / cols) * (th + W4L_TILE_GAP), MAX(tw, mw), MAX(th, mh) };
// 		gtk_widget_size_allocate(c, &a, -1);
// 		i++;
// 	}
// }
//
// static void w4l_tiles_set_layout(uintptr_t p) {
// 	gtk_widget_set_layout_manager(GTK_WIDGET((gpointer)p),
// 		gtk_custom_layout_new(w4l_video_mode, w4l_tiles_measure, w4l_tiles_allocate));
// }
//
// static void w4l_video_set(uintptr_t p, const char *key, int v) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	if (w4l_video_get(w, key) == v) return;
// 	g_object_set_data(G_OBJECT(w), key, GINT_TO_POINTER(v));
// 	gtk_widget_queue_resize(w);
// }
// static void w4l_video_set_size(uintptr_t p, int w, int h) {
// 	w4l_video_set(p, W4L_VIDEO_W_KEY, w);
// 	w4l_video_set(p, W4L_VIDEO_H_KEY, h);
// }
// static void w4l_video_set_max(uintptr_t p, int max) { w4l_video_set(p, W4L_VIDEO_MAX_KEY, max); }
// static void w4l_video_set_own(uintptr_t p, int height) { w4l_video_set(p, W4L_VIDEO_OWN_KEY, height); }
//
// /* Adds the n source pixels of every output pixel of one row to its sums:
//  * red and blue in the halves of rb, green in g. */
// static inline void w4l_video_sum(const guint32 *restrict s, guint32 *restrict rb, guint32 *restrict g, int ow, int n) {
// 	for (int x = 0; x < ow; x++) {
// 		guint32 a = 0, b = 0;
// 		for (int i = 0; i < n; i++, s++) {
// 			guint32 p = GUINT32_FROM_LE(*s);
// 			a += p & 0xff00ff;
// 			b += (p >> 8) & 0xff;
// 		}
// 		rb[x] += a;
// 		g[x] += b;
// 	}
// }
//
// /* The w x h RGBA picture src, each n x n pixels averaged into one (n up to
//  * W4L_VIDEO_REDUCE_MAX: the sums have 16 bits), as a texture, left and right
//  * swapped if it is mirrored. The pixels are opaque: their alpha is ignored. */
// static GdkTexture *w4l_video_texture(const void *src, int w, int h, int n, gboolean mirrored) {
// 	int ow = w / n, oh = h / n;
// 	guint32 *out = g_malloc_n((gsize)ow * oh, 4);
// 	if (n == 1) {
// 		memcpy(out, src, (gsize)w * h * 4);
// 	} else {
// 		/* dividing by the area, rounded: a multiplication in 16.16 */
// 		guint32 area = (guint32)n * n, inv = (65536 + area / 2) / area, half = 32768;
// 		guint32 *rb = g_new(guint32, (gsize)ow * 2), *g = rb + ow, *d = out;
// 		for (int y = 0; y < oh; y++) {
// 			memset(rb, 0, sizeof(guint32) * ow * 2);
// 			for (int j = 0; j < n; j++)
// 				w4l_video_sum((const guint32 *)src + (gsize)(y * n + j) * w, rb, g, ow, n);
// 			for (int x = 0; x < ow; x++)
// 				*d++ = GUINT32_TO_LE(((rb[x] & 0xffff) * inv + half) >> 16 | (g[x] * inv + half) >> 16 << 8 |
// 					((rb[x] >> 16) * inv + half) >> 16 << 16 | 0xff000000u);
// 		}
// 		g_free(rb);
// 	}
// 	for (int y = 0; mirrored && y < oh; y++)
// 		for (guint32 *a = out + (gsize)y * ow, *b = a + ow - 1; a < b; a++, b--) {
// 			guint32 p = *a;
// 			*a = *b;
// 			*b = p;
// 		}
// 	GBytes *bytes = g_bytes_new_take(out, (gsize)ow * oh * 4);
// 	GdkTexture *tex = gdk_memory_texture_new(ow, oh, GDK_MEMORY_R8G8B8X8, bytes, (gsize)ow * 4);
// 	g_bytes_unref(bytes);
// 	return tex;
// }
//
// static void w4l_video_show(uintptr_t pic, const void *src, int w, int h, int n, gboolean mirrored) {
// 	GdkTexture *tex = w4l_video_texture(src, w, h, n, mirrored);
// 	gtk_picture_set_paintable(GTK_PICTURE((gpointer)pic), GDK_PAINTABLE(tex));
// 	g_object_unref(tex);
// }
import "C"

import (
	"runtime"
	"unsafe"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// callVideoMaxHeight is the height of the tallest picture shown (at 100 %):
// a phone's portrait video leaves half of a normal window to the chats.
const callVideoMaxHeight = 280

// callVideoMinHeight is the lowest picture shown: a window that leaves it
// less (the device lists are open in a small one) shows none.
const callVideoMinHeight = int(C.W4L_VIDEO_MIN)

// newCallVideoBox is the picture's area: the picture, then a note.
func newCallVideoBox(pic *gtk.Picture, note *gtk.Label) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	C.w4l_video_set_layout(chatWidgetPtr(b))
	b.Append(pic)
	b.Append(note)
	followUIScale(b, func(percent int) {
		C.w4l_video_set_max(chatWidgetPtr(b), C.int(scaleSize(callVideoMaxHeight, percent)))
		runtime.KeepAlive(b)
	})
	return b
}

// newCallTileBox is the area of a group call's pictures; its children are the
// tiles.
func newCallTileBox() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	C.w4l_tiles_set_layout(chatWidgetPtr(b))
	followUIScale(b, func(percent int) {
		C.w4l_video_set_max(chatWidgetPtr(b), C.int(scaleSize(callVideoMaxHeight, percent)))
		runtime.KeepAlive(b)
	})
	return b
}

// setCallVideoOwn keeps room in the area box for our own picture, height px
// high (0: none), while there is no other.
func setCallVideoOwn(box *gtk.Box, height int) {
	C.w4l_video_set_own(chatWidgetPtr(box), C.int(height))
	runtime.KeepAlive(box)
}

// limitCallTile keeps the height of tile at callOwnHeight when it is the only one.
func limitCallTile(tile *gtk.Overlay) {
	followUIScale(tile, func(percent int) {
		C.w4l_video_set_max(chatWidgetPtr(tile), C.int(scaleSize(callOwnHeight, percent)))
		runtime.KeepAlive(tile)
	})
}

// showTileFrame shows frame f (valid) in pic, which fills tile. Main thread.
func showTileFrame(tile *gtk.Overlay, pic *gtk.Picture, f model.VideoFrame, mirrored bool) {
	C.w4l_video_set_size(chatWidgetPtr(tile), C.int(f.Width), C.int(f.Height))
	w, h := callCover(f.Width, f.Height, tile.Width(), tile.Height())
	setCallTexture(pic, f, callVideoReduce(f.Width, f.Height, w*tile.ScaleFactor(), h*tile.ScaleFactor()), mirrored)
	runtime.KeepAlive(tile)
}

// callCover is the size at which a w×h picture fills a box, cut off at two
// sides (0, 0 for a box without a size).
func callCover(w, h, boxW, boxH int) (int, int) {
	if boxW <= 0 || boxH <= 0 {
		return 0, 0
	}
	if w*boxH > h*boxW {
		return (w*boxH + h - 1) / h, boxH
	}
	return boxW, (h*boxW + w - 1) / w
}

// callVideoFit is w4l_video_fit: the size of a w×h picture in a box.
func callVideoFit(w, h, boxW, boxH, limit int) (int, int) {
	var ow, oh C.int
	C.w4l_video_fit(C.int(w), C.int(h), C.int(boxW), C.int(boxH), C.int(limit), &ow, &oh)
	return int(ow), int(oh)
}

// callFrameValid reports whether f's data holds its picture (a frame that
// does not would read past its end).
func callFrameValid(f model.VideoFrame) bool {
	const limit = 1 << 14 // far above any camera; keeps the products small
	return f.Width > 0 && f.Height > 0 && f.Width <= limit && f.Height <= limit && len(f.Data) >= f.Width*f.Height*4
}

// callVideoReduce is how many pixels of a w×h frame become one, per side,
// for a picture shown at most shownW×shownH device pixels large: never so
// many that it would have to be enlarged again.
func callVideoReduce(w, h, shownW, shownH int) int {
	if shownW <= 0 || shownH <= 0 {
		return 1
	}
	return min(max(min(w/shownW, h/shownH), 1), C.W4L_VIDEO_REDUCE_MAX)
}

// showCallFrame shows frame f (valid, see callFrameValid) in pic, which
// lies in the area box. f's data is copied, not kept. Main thread.
func showCallFrame(box *gtk.Box, pic *gtk.Picture, f model.VideoFrame) {
	C.w4l_video_set_size(chatWidgetPtr(box), C.int(f.Width), C.int(f.Height))
	limit := scaleSize(callVideoMaxHeight, uiScalePercent)
	n := 1
	if width := box.Width(); width > 0 { // not laid out yet: the first frame keeps its size
		w, h := callVideoFit(f.Width, f.Height, width, limit, limit)
		n = callVideoReduce(f.Width, f.Height, w*box.ScaleFactor(), h*box.ScaleFactor())
	}
	setCallTexture(pic, f, n, false)
	runtime.KeepAlive(box)
}

// setCallTexture shows a copy of f in pic, n×n pixels averaged into one.
func setCallTexture(pic *gtk.Picture, f model.VideoFrame, n int, mirrored bool) {
	swap := C.gboolean(0)
	if mirrored {
		swap = 1
	}
	C.w4l_video_show(chatWidgetPtr(pic), unsafe.Pointer(&f.Data[0]), C.int(f.Width), C.int(f.Height), C.int(n), swap)
	runtime.KeepAlive(f.Data)
	runtime.KeepAlive(pic)
}
