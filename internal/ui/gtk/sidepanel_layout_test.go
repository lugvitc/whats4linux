package gtkui

import "testing"

func TestSidePanelSplit(t *testing.T) {
	for _, c := range []struct {
		name              string
		width, cmin, pmin int
		shown             bool
		want              sideSplit
	}{
		{"hidden", 975, 400, 400, false, sideSplit{975, 975, 0, false}},
		{"side by side", 1000, 400, 400, true, sideSplit{600, 600, 400, false}},
		{"exactly both", 800, 400, 400, true, sideSplit{400, 400, 400, false}},
		{"975 px window (595 px area) covers the chat", 595, 400, 400, true, sideSplit{595, 0, 595, true}},
		{"one px short covers the chat", 799, 400, 400, true, sideSplit{799, 0, 799, true}},
		{"narrower than the panel", 300, 400, 400, true, sideSplit{300, 0, 300, true}},
		{"zero", 0, 400, 400, true, sideSplit{0, 0, 0, true}},
		{"negative", -10, 400, 400, true, sideSplit{0, 0, 0, true}},
		{"custom panel width", 1000, 400, 320, true, sideSplit{680, 680, 320, false}},
		{"no content minimum", 500, 0, 400, true, sideSplit{100, 100, 400, false}},
		{"no panel minimum", 500, 400, 0, true, sideSplit{500, 500, 0, false}},
	} {
		got := sidePanelSplit(c.width, c.cmin, c.pmin, c.shown)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.PanelX+got.PanelW > max(c.width, 0) || got.ContentW > max(c.width, 0) {
			t.Errorf("%s: clipped %+v", c.name, got)
		}
	}
	var nilHost *sidePanelHost
	if nilHost.overlaid() {
		t.Fatal("nil host overlaid")
	}
}
