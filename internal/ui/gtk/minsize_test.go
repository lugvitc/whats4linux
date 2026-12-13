package gtkui

import "testing"

func TestFitToMonitors(t *testing.T) {
	for _, tc := range []struct {
		name         string
		w, h         int
		mons         []monitorInfo
		wantW, wantH int
	}{
		{"no monitors", 1280, 800, nil, 1280, 800},
		{"fits", 1280, 800, []monitorInfo{{scale: 1, width: 1920, height: 1080}}, 1280, 800},
		{"laptop", 1280, 800, []monitorInfo{{scale: 1, width: 1366, height: 768}}, 1280, 768},
		{"both sides", 1280, 800, []monitorInfo{{scale: 2, width: 1024, height: 600}}, 1024, 600},
		{"smallest wins", 1280, 800, []monitorInfo{{width: 2560, height: 1440}, {width: 1280, height: 720}}, 1280, 720},
		{"unknown geometry ignored", 1280, 800, []monitorInfo{{width: 0, height: 0}, {width: -1, height: 700}}, 1280, 700},
		{"exact", 1366, 768, []monitorInfo{{width: 1366, height: 768}}, 1366, 768},
	} {
		if w, h := fitToMonitors(tc.w, tc.h, tc.mons); w != tc.wantW || h != tc.wantH {
			t.Errorf("%s: %dx%d, want %dx%d", tc.name, w, h, tc.wantW, tc.wantH)
		}
	}
}
