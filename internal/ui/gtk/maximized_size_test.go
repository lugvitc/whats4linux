package gtkui

import "testing"

// The default size of a maximized window is the size it is laid out with,
// wherever that comes from; a restored one gets the size it had back.
func TestMaximizedSize(t *testing.T) {
	type step struct {
		name string
		// Either the maximized state changed or the window was laid out.
		state  *bool
		layout windowSize
		want   windowSize // the default size afterwards
	}
	yes, no := true, false
	start := windowSize{1280, 800}
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"maximize and restore", []step{
			{"first layout", nil, start, start},
			{"maximized", &yes, windowSize{}, start}, // its size is not known yet
			{"laid out", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"again", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"restored", &no, windowSize{}, start},
			{"laid out restored", nil, start, start},
		}},
		{"a layout before the resize", []step{
			{"maximized", &yes, windowSize{}, start},
			{"old size", nil, start, start},
			{"new size", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"restored", &no, windowSize{}, start},
		}},
		{"moved to another monitor", []step{
			{"maximized", &yes, windowSize{}, start},
			{"wide", nil, windowSize{2560, 1369}, windowSize{2560, 1369}},
			{"portrait", nil, windowSize{1080, 1849}, windowSize{1080, 1849}},
			{"smaller than the start size", nil, windowSize{1024, 697}, windowSize{1024, 697}},
			{"restored", &no, windowSize{}, start},
		}},
		{"minimized from maximized and back", []step{
			{"maximized", &yes, windowSize{}, start},
			{"laid out", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"minimized", &no, windowSize{}, start},
			{"back", &yes, windowSize{}, start},
			{"laid out as before", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"restored", &no, windowSize{}, start},
		}},
		{"repeated and empty reports", []step{
			{"not maximized", &no, windowSize{}, start},
			{"maximized", &yes, windowSize{}, start},
			{"laid out", nil, windowSize{1920, 1009}, windowSize{1920, 1009}},
			{"maximized again", &yes, windowSize{}, windowSize{1920, 1009}},
			{"no width", nil, windowSize{0, 1009}, windowSize{1920, 1009}},
			{"no height", nil, windowSize{1920, -1}, windowSize{1920, 1009}},
			{"restored", &no, windowSize{}, start},
			{"restored again", &no, windowSize{}, start},
		}},
	} {
		var m maximizedSize
		def := start
		for _, s := range tc.steps {
			var set windowSize
			var ok bool
			if s.state != nil {
				set, ok = m.changed(*s.state, def)
			} else {
				set, ok = m.laidOut(s.layout, def)
			}
			if ok && set == def {
				t.Errorf("%s, %s: sets the default size it already has (a relayout for nothing)", tc.name, s.name)
			}
			if ok {
				def = set
			}
			if def != s.want {
				t.Errorf("%s, %s: default size %v, want %v", tc.name, s.name, def, s.want)
			}
		}
	}

	// The size to go back to is the user's, not the one the window started with.
	var m maximizedSize
	resized := windowSize{1500, 900}
	m.changed(true, start)
	m.changed(false, start)
	m.changed(true, resized)
	if got, ok := m.changed(false, windowSize{1920, 1009}); !ok || got != resized {
		t.Fatalf("restored to %v (%v), want %v", got, ok, resized)
	}
}
