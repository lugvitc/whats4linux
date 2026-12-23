package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// TestSettingsRowsDeclared: every searchable row has a title and an ID of
// its own (two rows may read the same), and the Reconnector decides whether
// Advanced has a session section.
func TestSettingsRowsDeclared(t *testing.T) {
	setTestIsolateScreens(t, true)
	advancedRegisterScreen()
	for _, c := range []struct {
		b    model.Backend
		want bool
	}{{nil, false}, {setSearchReconnector{}, true}} {
		h := &Host{c: &Context{Backend: c.b}}
		seen, session := map[string]bool{}, false
		for _, s := range settingsScreens.specs {
			if s.Rows == nil {
				continue
			}
			for _, r := range s.Rows(h) {
				if r.New == nil {
					t.Errorf("%s: row %q builds nothing", s.ID, r.ID)
				}
				if r.ID == "" {
					continue // body text
				}
				key := s.ID + ":" + r.ID
				if r.Title == "" || seen[key] {
					t.Errorf("%s: title %q, seen before %v", key, r.Title, seen[key])
				}
				seen[key] = true
				session = session || key == "advanced:session"
			}
		}
		if len(seen) < 25 || session != c.want {
			t.Errorf("%d rows, session section %v, want %v", len(seen), session, c.want)
		}
	}
}

// setSearchReconnector is a backend that can reconnect.
type setSearchReconnector struct {
	model.Backend
	model.Reconnector
}
