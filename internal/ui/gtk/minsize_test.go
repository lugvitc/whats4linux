package gtkui

import "testing"

func TestFitToMonitors(t *testing.T) {
	// The default size leaves defaultSizeMarginW×defaultSizeMarginH of the
	// target monitor for decorations and panels.
	mw, mh := defaultSizeMarginW, defaultSizeMarginH
	for _, tc := range []struct {
		name         string
		w, h         int
		mons         []monitorInfo
		wantW, wantH int
	}{
		{"no monitors", 1280, 800, nil, 1280, 800},
		{"unknown geometry only", 1280, 800, []monitorInfo{{width: 0, height: 0}, {width: -1, height: 700}}, 1280, 800},
		{"single, fits", 1280, 800, []monitorInfo{{scale: 1, width: 1920, height: 1080}}, 1280, 800},
		{"single laptop", 1280, 800, []monitorInfo{{scale: 1, width: 1366, height: 768}}, 1280, 768 - mh},
		{"single, both sides", 1280, 800, []monitorInfo{{scale: 2, width: 1024, height: 600}}, 1024 - mw, 600 - mh},
		{"exact fit leaves the margin", 1366 - mw, 768 - mh, []monitorInfo{{width: 1366, height: 768}}, 1366 - mw, 768 - mh},
		{"just over the margin", 1366, 768, []monitorInfo{{width: 1366, height: 768}}, 1366 - mw, 768 - mh},
		{"small secondary, big primary", 1280, 800,
			[]monitorInfo{{scale: 2, width: 1920, height: 1080}, {scale: 1, width: 800, height: 480}}, 1280, 800},
		{"small secondary listed first", 1280, 800,
			[]monitorInfo{{width: 800, height: 480}, {width: 3840, height: 2160}}, 1280, 800},
		{"two small screens: the larger", 1280, 800,
			[]monitorInfo{{width: 800, height: 480}, {width: 1024, height: 600}}, 1024 - mw, 600 - mh},
		{"unknown geometry ignored", 1280, 800, []monitorInfo{{width: 0, height: 0}, {width: 1366, height: 768}}, 1280, 768 - mh},
		{"tiny monitor keeps half", 1280, 800, []monitorInfo{{width: 40, height: 60}}, 20, 30},
	} {
		if w, h := fitToMonitors(tc.w, tc.h, tc.mons); w != tc.wantW || h != tc.wantH {
			t.Errorf("%s: %dx%d, want %dx%d", tc.name, w, h, tc.wantW, tc.wantH)
		}
	}
}
