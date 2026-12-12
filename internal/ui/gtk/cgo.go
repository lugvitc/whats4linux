package gtkui

// cgo.go holds the small C helpers used where gotk4 bindings (v0.3.1, and
// still v0.4.1) are missing or unsafe: render-node capture (screenshots), CSS parsing-error
// reporting and setting enum-typed properties by name.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <stdlib.h>
// #include <gtk/gtk.h>
//
// static int w4l_save_widget_png(uintptr_t widget_ptr, int w, int h, const char *path) {
// 	GtkWidget *widget = GTK_WIDGET((gpointer)widget_ptr);
// 	GtkNative *native = gtk_widget_get_native(widget);
// 	GskRenderer *renderer = native ? gtk_native_get_renderer(native) : NULL;
// 	if (renderer == NULL) return 1;
// 	GdkPaintable *paintable = gtk_widget_paintable_new(widget);
// 	GtkSnapshot *snapshot = gtk_snapshot_new();
// 	gdk_paintable_snapshot(paintable, GDK_SNAPSHOT(snapshot),
// 		gtk_widget_get_width(widget), gtk_widget_get_height(widget));
// 	GskRenderNode *node = gtk_snapshot_free_to_node(snapshot);
// 	g_object_unref(paintable);
// 	if (node == NULL) return 2;
// 	graphene_rect_t viewport = GRAPHENE_RECT_INIT(0, 0, w, h);
// 	GdkTexture *texture = gsk_renderer_render_texture(renderer, node, &viewport);
// 	gsk_render_node_unref(node);
// 	if (texture == NULL) return 3;
// 	gboolean ok = gdk_texture_save_to_png(texture, path);
// 	g_object_unref(texture);
// 	return ok ? 0 : 4;
// }
//
// /* parsing-error handler: collects "line:col: message" lines, errors and
//  * warnings (GTK_CSS_PARSER_WARNING domain) separately. Done in C because the
//  * gotk4 ConnectParsingError trampoline frees memory it does not own. */
// typedef struct { GString *errors; GString *warnings; } w4l_css_result;
//
// static void w4l_on_parsing_error(GtkCssProvider *p, GtkCssSection *section, const GError *error, gpointer data) {
// 	w4l_css_result *r = data;
// 	const GtkCssLocation *loc = gtk_css_section_get_start_location(section);
// 	GString *dst = error->domain == GTK_CSS_PARSER_WARNING ? r->warnings : r->errors;
// 	g_string_append_printf(dst, "%zu:%zu: %s\n", loc->lines + 1, loc->line_chars + 1, error->message);
// }
//
// static void w4l_css_load(uintptr_t provider_ptr, const char *css, char **errors, char **warnings) {
// 	GtkCssProvider *provider = GTK_CSS_PROVIDER((gpointer)provider_ptr);
// 	w4l_css_result r = { g_string_new(NULL), g_string_new(NULL) };
// 	gulong id = g_signal_connect(provider, "parsing-error", G_CALLBACK(w4l_on_parsing_error), &r);
// 	gtk_css_provider_load_from_string(provider, css);
// 	g_signal_handler_disconnect(provider, id);
// 	*errors = g_string_free(r.errors, FALSE);
// 	*warnings = g_string_free(r.warnings, FALSE);
// }
//
// /* g_object_set for an enum property: a gint GValue (all gotk4 can build
//  * for an enum it has no binding for, or one missing from the running
//  * GTK) is not transformable to an enum GValue, so the generic
//  * SetObjectProperty path fails. */
// static void w4l_set_enum_property(uintptr_t obj_ptr, const char *name, int value) {
// 	g_object_set(G_OBJECT((gpointer)obj_ptr), name, value, NULL);
// }
import "C"

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// saveWidgetPNG renders widget (cropped/padded to w×h logical pixels) into a
// PNG at path. Main thread only; the widget must be realized and allocated.
func saveWidgetPNG(widget gtk.Widgetter, w, h int, path string) error {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	// Pass the GObject address as an integer; C casts it back (keeps vet's
	// unsafe.Pointer rules satisfied). KeepAlive below pins the object.
	ptr := C.uintptr_t(coreglib.InternObject(widget).Native())
	rc := C.w4l_save_widget_png(ptr, C.int(w), C.int(h), cpath)
	runtime.KeepAlive(widget)
	switch rc {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("widget has no renderer (not realized?)")
	case 2:
		return fmt.Errorf("empty render node (widget not mapped?)")
	case 3:
		return fmt.Errorf("render to texture failed")
	default:
		return fmt.Errorf("cannot write %s", path)
	}
}

// loadCSSChecked loads css into provider and returns parse errors and
// warnings as "line:col: message" strings. Main thread only.
func loadCSSChecked(provider *gtk.CSSProvider, css string) (errs, warns []string) {
	ccss := C.CString(css)
	defer C.free(unsafe.Pointer(ccss))
	var cerrs, cwarns *C.char
	C.w4l_css_load(C.uintptr_t(coreglib.InternObject(provider).Native()), ccss, &cerrs, &cwarns)
	runtime.KeepAlive(provider)
	defer C.g_free(C.gpointer(cerrs))
	defer C.g_free(C.gpointer(cwarns))
	return splitLines(C.GoString(cerrs)), splitLines(C.GoString(cwarns))
}

// setEnumProperty sets the enum-typed property name of obj to value. The
// caller must have checked that the property exists. Main thread only.
func setEnumProperty(obj coreglib.Objector, name string, value int) {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	C.w4l_set_enum_property(C.uintptr_t(coreglib.InternObject(obj).Native()), cname, C.int(value))
	runtime.KeepAlive(obj)
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
