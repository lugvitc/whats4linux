package gtkui

// sidepanel_layout.go: the content area (chat view + side panel) as a
// GtkCustomLayout written in C (gotk4 cannot subclass GtkLayoutManager,
// see chatlayout.go). WhatsApp Web's drawer: when the area is wide enough
// for the chat's minimum width plus the panel, the panel sits right of the
// chat at its requested width (SidePanel.Width, never its natural width);
// otherwise it covers the whole chat, and the chat is hidden (child
// visibility off: unmapped, so nothing behind the panel takes focus or is
// read by screen readers). The area never asks for more than the wider of
// the two minimums, so the window never has to grow past the screen or
// tile to show the panel (real account: a ~975 px window clipped the
// group info panel). While the panel slides in or out it is drawn over
// the content, which keeps its width until the slide ends (w4l_side_plan).

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// #define W4L_SIDE_OVERLAY_KEY "w4l-side-overlay"
//
// /* Splits width between the content (minimum cmin) and a panel pmin wide
//  * (shown or not): the content's width, the panel's x and width, and
//  * whether the panel covers the content (then it takes the whole width
//  * and the content is hidden). */
// static void w4l_side_split(int width, int cmin, int pmin, gboolean shown,
// 		int *cw, int *px, int *pw, gboolean *overlay) {
// 	if (width < 0) width = 0;
// 	*overlay = FALSE;
// 	*px = width;
// 	*pw = 0;
// 	*cw = width;
// 	if (!shown) return;
// 	int w = pmin > 0 ? pmin : 0;
// 	if (width - w >= cmin) {
// 		*pw = w;
// 		*px = width - w;
// 		*cw = width - w;
// 	} else {
// 		*overlay = TRUE;
// 		*pw = width;
// 		*px = 0;
// 	}
// }
//
// /* While the panel slides (not fully open) the content keeps the whole
//  * width under it: the panel moves in from the right edge at its final
//  * width (revealed 0..1 of it showing), so the content is laid out once
//  * when the panel has opened and once when it starts to close, never on
//  * every frame of the slide (each new width re-wrapped every message). */
// static void w4l_side_plan(int width, int cmin, int pmin, gboolean shown, gboolean settled,
// 		double revealed, int *cw, int *px, int *pw, gboolean *overlay) {
// 	w4l_side_split(width, cmin, pmin, shown, cw, px, pw, overlay);
// 	if (!shown || settled) return;
// 	if (revealed < 0) revealed = 0;
// 	if (revealed > 1) revealed = 1;
// 	int aw = (int)(*pw * revealed + 0.5);
// 	*overlay = FALSE;
// 	*cw = width < 0 ? 0 : width;
// 	*pw = aw;
// 	*px = *cw - aw;
// }
//
// static GtkSizeRequestMode w4l_side_mode(GtkWidget *w) {
// 	return GTK_SIZE_REQUEST_HEIGHT_FOR_WIDTH;
// }
//
// /* The content (first child) and the panel (second child, NULL when
//  * missing or hidden), their minimum widths, whether the panel is fully
//  * open and how much of it shows. The panel's minimum is its final width
//  * (its revealer's child's): the revealer's own shrinks with the slide. */
// static GtkWidget *w4l_side_children(GtkWidget *w, GtkWidget **panel, int *cmin, int *pmin,
// 		gboolean *settled, double *revealed) {
// 	GtkWidget *content = gtk_widget_get_first_child(w);
// 	*panel = content ? gtk_widget_get_next_sibling(content) : NULL;
// 	*cmin = *pmin = 0;
// 	*settled = TRUE;
// 	*revealed = 1;
// 	if (*panel && !gtk_widget_should_layout(*panel)) *panel = NULL;
// 	/* get_visible, not should_layout: a covered content is child-hidden
// 	 * but still decides whether the next layout covers it. */
// 	if (content && !gtk_widget_get_visible(content)) content = NULL;
// 	if (content) gtk_widget_measure(content, GTK_ORIENTATION_HORIZONTAL, -1, cmin, NULL, NULL, NULL);
// 	if (!*panel) return content;
// 	int now = 0;
// 	gtk_widget_measure(*panel, GTK_ORIENTATION_HORIZONTAL, -1, &now, NULL, NULL, NULL);
// 	*pmin = now;
// 	if (GTK_IS_REVEALER(*panel)) {
// 		GtkRevealer *r = GTK_REVEALER(*panel);
// 		GtkWidget *child = gtk_revealer_get_child(r);
// 		if (child && gtk_widget_get_visible(child))
// 			gtk_widget_measure(child, GTK_ORIENTATION_HORIZONTAL, -1, pmin, NULL, NULL, NULL);
// 		*settled = gtk_revealer_get_reveal_child(r) && gtk_revealer_get_child_revealed(r);
// 		*revealed = *pmin > 0 ? (double)now / *pmin : 1;
// 	}
// 	return content;
// }
//
// static void w4l_side_measure(GtkWidget *w, GtkOrientation o, int for_size,
// 		int *min, int *nat, int *min_base, int *nat_base) {
// 	GtkWidget *panel;
// 	int cmin, pmin;
// 	gboolean settled;
// 	double revealed;
// 	GtkWidget *content = w4l_side_children(w, &panel, &cmin, &pmin, &settled, &revealed);
// 	*min = *nat = 0;
// 	if (o == GTK_ORIENTATION_HORIZONTAL) {
// 		int cnat = 0;
// 		if (content) gtk_widget_measure(content, o, -1, NULL, &cnat, NULL, NULL);
// 		*min = cmin > pmin ? cmin : pmin;
// 		*nat = cnat + pmin;
// 		if (*nat < *min) *nat = *min;
// 		return;
// 	}
// 	int cw = for_size, pw = pmin, px;
// 	gboolean overlay = FALSE;
// 	if (for_size >= 0) w4l_side_plan(for_size, cmin, pmin, panel != NULL, settled, revealed, &cw, &px, &pw, &overlay);
// 	int m, n;
// 	if (content) {
// 		gtk_widget_measure(content, o, overlay && panel ? -1 : cw, &m, &n, NULL, NULL);
// 		*min = m;
// 		*nat = n;
// 	}
// 	if (panel) {
// 		gtk_widget_measure(panel, o, pw, &m, &n, NULL, NULL);
// 		if (m > *min) *min = m;
// 		if (n > *nat) *nat = n;
// 	}
// }
//
// static void w4l_side_allocate(GtkWidget *w, int width, int height, int baseline) {
// 	GtkWidget *panel;
// 	int cmin, pmin, cw, px, pw;
// 	gboolean overlay, settled;
// 	double revealed;
// 	GtkWidget *content = w4l_side_children(w, &panel, &cmin, &pmin, &settled, &revealed);
// 	w4l_side_plan(width, cmin, pmin, panel != NULL, settled, revealed, &cw, &px, &pw, &overlay);
// 	g_object_set_data(G_OBJECT(w), W4L_SIDE_OVERLAY_KEY, GINT_TO_POINTER(overlay));
// 	if (content) {
// 		if (gtk_widget_get_child_visible(content) == overlay) gtk_widget_set_child_visible(content, !overlay);
// 		if (!overlay) {
// 			GtkAllocation a = { 0, 0, cw, height };
// 			gtk_widget_size_allocate(content, &a, -1);
// 		}
// 	}
// 	if (panel) {
// 		GtkAllocation a = { px, 0, pw, height };
// 		gtk_widget_size_allocate(panel, &a, -1);
// 	}
// }
//
// static void w4l_set_side_layout(uintptr_t p) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)p);
// 	gtk_widget_set_layout_manager(w, gtk_custom_layout_new(w4l_side_mode, w4l_side_measure, w4l_side_allocate));
// }
//
// static int w4l_side_overlaid(uintptr_t p) {
// 	return GPOINTER_TO_INT(g_object_get_data(G_OBJECT((gpointer)p), W4L_SIDE_OVERLAY_KEY));
// }
import "C"

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// sideSplit is w4l_side_split: how width px is shared by content of
// minimum width cmin and a panel pmin wide (shown or not).
type sideSplit struct {
	ContentW, PanelX, PanelW int
	Overlay                  bool
}

func sidePanelSplit(width, cmin, pmin int, shown bool) sideSplit {
	var cw, px, pw C.int
	var ov C.gboolean
	C.w4l_side_split(C.int(width), C.int(cmin), C.int(pmin), cBool(shown), &cw, &px, &pw, &ov)
	return sideSplit{ContentW: int(cw), PanelX: int(px), PanelW: int(pw), Overlay: ov != 0}
}

// sidePanelPlan is w4l_side_plan: sidePanelSplit while the panel is
// fully open (settled); while it slides, the content keeps the whole
// width and the panel shows revealed (0..1) of its final width at the
// right edge, over the content.
func sidePanelPlan(width, cmin, pmin int, shown, settled bool, revealed float64) sideSplit {
	var cw, px, pw C.int
	var ov C.gboolean
	C.w4l_side_plan(C.int(width), C.int(cmin), C.int(pmin), cBool(shown), cBool(settled), C.double(revealed), &cw, &px, &pw, &ov)
	return sideSplit{ContentW: int(cw), PanelX: int(px), PanelW: int(pw), Overlay: ov != 0}
}

func cBool(b bool) C.gboolean {
	if b {
		return 1
	}
	return 0
}

// newSidePanelArea lays content and the side panel host's revealer out as
// described above (content first: the panel is drawn and picked on top).
func newSidePanelArea(content gtk.Widgetter, p *sidePanelHost) *gtk.Box {
	area := gtk.NewBox(gtk.OrientationHorizontal, 0)
	area.AddCSSClass("content-area")
	C.w4l_set_side_layout(chatWidgetPtr(area))
	area.Append(content)
	area.Append(p.revealer)
	p.area = area
	gtk.BaseWidget(content).ConnectUnmap(func() { p.coveredContent(content) })
	gtk.BaseWidget(content).ConnectMap(func() { p.uncoveredContent(content) })
	p.markCover(content)
	return area
}

// windowOf is the window holding w (nil when none). The app's window is
// a GtkApplicationWindow: gotk4 casts it to *gtk.ApplicationWindow, not
// *gtk.Window.
func windowOf(w gtk.Widgetter) *gtk.Window {
	root := gtk.BaseWidget(w).Root()
	if root == nil {
		return nil
	}
	switch win := root.Cast().(type) {
	case *gtk.Window:
		return win
	case *gtk.ApplicationWindow:
		return &win.Window
	}
	return nil
}

// sameObject reports whether a and b are the same GObject.
func sameObject(a, b gtk.Widgetter) bool {
	return a != nil && b != nil && coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}

// coveredContent moves the keyboard focus from the content into the open
// panel when the panel covers it (the content is unmapped): GTK would put
// it on any focusable widget (often the sidebar search), and the chat
// could not tell that from the user's choice when it shows again. It runs
// in the content's unmap, while the focus is still on the unmapped widget.
// Only a real cover counts (overlaid): hiding the whole window with the
// panel beside the chat (minimize to tray) unmaps the content too.
func (p *sidePanelHost) coveredContent(content gtk.Widgetter) {
	p.prevFocus, p.coverFocus = nil, nil
	if p.cur == nil || !p.overlaid() || !p.root.Mapped() {
		return
	}
	win := windowOf(content)
	if win == nil {
		return
	}
	f := win.Focus()
	if f == nil || !gtk.BaseWidget(f).IsAncestor(content) {
		return
	}
	if p.root.ChildFocus(gtk.DirTabForward) {
		p.prevFocus, p.coverFocus = f, win.Focus()
	}
}

// uncoveredContent gives the focus a cover moved into the panel back to
// where it was when the content shows again beside the still open panel
// (the window widened), unless the user moved it since. A panel that
// closed leaves its focus on hidden widgets: the chat takes it back
// (chatview_map.go).
func (p *sidePanelHost) uncoveredContent(content gtk.Widgetter) {
	prev, moved := p.prevFocus, p.coverFocus
	p.prevFocus, p.coverFocus = nil, nil
	win := windowOf(content)
	if prev == nil || win == nil || !sameObject(win.Focus(), moved) {
		return
	}
	if pw := gtk.BaseWidget(prev); pw.Mapped() && pw.IsAncestor(content) {
		pw.GrabFocus()
	}
}

// overlaid reports whether the open panel covers the chat (the last
// layout was too narrow for both side by side).
func (p *sidePanelHost) overlaid() bool {
	return p != nil && p.area != nil && p.cur != nil && C.w4l_side_overlaid(chatWidgetPtr(p.area)) != 0
}
