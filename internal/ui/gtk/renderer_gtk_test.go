// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import "testing"

// The monitors of the running display feed the Auto renderer.
func TestDisplayMonitorsGTK(t *testing.T) {
	testUI(t)
	for _, m := range displayMonitors() {
		if m.scale <= 0 || m.width <= 0 || m.height <= 0 {
			t.Fatalf("monitor %+v", m)
		}
	}
}
