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

func TestSidePanelPlan(t *testing.T) {
	for _, c := range []struct {
		name              string
		width, cmin, pmin int
		shown, settled    bool
		revealed          float64
		want              sideSplit
	}{
		{"hidden", 1000, 400, 400, false, false, 0, sideSplit{1000, 1000, 0, false}},
		{"open beside", 1000, 400, 400, true, true, 1, sideSplit{600, 600, 400, false}},
		{"open over", 700, 400, 400, true, true, 1, sideSplit{700, 0, 700, true}},
		{"sliding beside: chat keeps its width", 1000, 400, 400, true, false, 0.5, sideSplit{1000, 800, 200, false}},
		{"sliding over: chat shown under the panel", 700, 400, 400, true, false, 0.5, sideSplit{700, 350, 350, false}},
		{"slide start", 1000, 400, 400, true, false, 0, sideSplit{1000, 1000, 0, false}},
		{"slide end not settled yet", 1000, 400, 400, true, false, 1, sideSplit{1000, 600, 400, false}},
		{"revealed above 1 clamps", 1000, 400, 400, true, false, 3, sideSplit{1000, 600, 400, false}},
		{"revealed below 0 clamps", 1000, 400, 400, true, false, -1, sideSplit{1000, 1000, 0, false}},
		{"rounds", 1000, 400, 333, true, false, 0.5, sideSplit{1000, 833, 167, false}},
		{"negative width", -5, 400, 400, true, false, 0.5, sideSplit{0, 0, 0, false}},
		{"hidden ignores settled", 900, 400, 400, false, true, 1, sideSplit{900, 900, 0, false}},
	} {
		got := sidePanelPlan(c.width, c.cmin, c.pmin, c.shown, c.settled, c.revealed)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.PanelX+got.PanelW > max(c.width, 0) || got.PanelX < 0 {
			t.Errorf("%s: off the area %+v", c.name, got)
		}
	}
}
