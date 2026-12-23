package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// /* The share, in percent, of opaque pixels in the w×h area at (x, y) of
//  * what widget paints itself, its children included (x, y from the
//  * corner of its border box; what lies beneath the widget is not part of
//  * it). -1 when that cannot be told now: no renderer, no allocation, or
//  * nothing painted at all. Done in C: gotk4 cannot hold render nodes. */
// static int w4l_widget_opaque_percent(uintptr_t widget_ptr, float x, float y, float w, float h) {
// 	GtkWidget *widget = GTK_WIDGET((gpointer)widget_ptr);
// 	GtkNative *native = gtk_widget_get_native(widget);
// 	GskRenderer *renderer = native ? gtk_native_get_renderer(native) : NULL;
// 	graphene_rect_t bounds;
// 	if (renderer == NULL || w < 1 || h < 1 || !gtk_widget_get_mapped(widget) ||
// 	    !gtk_widget_compute_bounds(widget, widget, &bounds) ||
// 	    bounds.size.width < 1 || bounds.size.height < 1)
// 		return -1;
// 	GdkPaintable *paintable = gtk_widget_paintable_new(widget);
// 	GtkSnapshot *snapshot = gtk_snapshot_new();
// 	gdk_paintable_snapshot(paintable, GDK_SNAPSHOT(snapshot), bounds.size.width, bounds.size.height);
// 	GskRenderNode *node = gtk_snapshot_free_to_node(snapshot);
// 	g_object_unref(paintable);
// 	if (node == NULL) return -1;
// 	graphene_rect_t viewport = GRAPHENE_RECT_INIT(x, y, w, h);
// 	GdkTexture *texture = gsk_renderer_render_texture(renderer, node, &viewport);
// 	gsk_render_node_unref(node);
// 	if (texture == NULL) return -1;
// 	gsize tw = gdk_texture_get_width(texture), n = tw * gdk_texture_get_height(texture), opaque = 0;
// 	guint32 *px = g_malloc(n * 4); /* CAIRO_FORMAT_ARGB32: alpha in the top byte */
// 	gdk_texture_download(texture, (guchar *)px, tw * 4);
// 	g_object_unref(texture);
// 	for (gsize i = 0; i < n; i++)
// 		if ((px[i] >> 24) >= 230) opaque++;
// 	g_free(px);
// 	return n > 0 ? (int)(opaque * 100 / n) : -1;
// }
import "C"

import (
	"runtime"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// widgetOpaquePercent is the share, in percent, of opaque pixels in the
// w×h area at (x, y) of what widget paints now, its children included
// (x and y from the corner of its border box). What lies beneath the
// widget does not count: a sticker's clear corner is 0, a photo is 100.
// -1 when it cannot be told now (not mapped, a layout pending, nothing
// painted). Main thread only; it renders the area off screen.
func widgetOpaquePercent(widget gtk.Widgetter, x, y, w, h float64) int {
	p := C.w4l_widget_opaque_percent(C.uintptr_t(coreglib.InternObject(widget).Native()),
		C.float(x), C.float(y), C.float(w), C.float(h))
	runtime.KeepAlive(widget)
	return int(p)
}
