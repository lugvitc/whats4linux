package gtkui

import (
	"fmt"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A hint drawn over a text box goes as soon as an input method shows
// something there, not only when the text is typed.
func checkHint(v *gtk.TextView, hint *gtk.Label) error {
	preedit := func(s string) { coreglib.InternObject(v).Emit("preedit-changed", s) }
	for _, step := range []struct {
		name  string
		do    func()
		shown bool
	}{
		{"empty", func() { v.Buffer().SetText("") }, true},
		{"composing", func() { preedit("´") }, false},
		{"given up", func() { preedit("") }, true},
		{"typed", func() { preedit("´"); preedit(""); v.Buffer().InsertAtCursor("á") }, false},
		{"composing after text", func() { preedit("´") }, false},
		{"text gone, still composing", func() { v.Buffer().SetText("") }, false},
		{"empty again", func() { preedit("") }, true},
		{"only a space", func() { v.Buffer().SetText(" ") }, false},
		{"emptied", func() { v.Buffer().SetText("") }, true},
	} {
		if step.do(); hint.Visible() != step.shown {
			return fmt.Errorf("%s: hint shown %v", step.name, !step.shown)
		}
	}
	return nil
}

func TestComposerHint(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	k := newComposer(&Context{})
	if err := checkHint(k.view, k.placeholder); err != nil {
		t.Fatal(err)
	}
}

func TestStatusHint(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	runUISteps(t, newM5(t), Options{}, steps(patient(stepLoaded, 3),
		uiStep{"open status", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return tab != nil
		}},
		uiStep{"open the editor", func(u *ui) bool {
			if !tab.loaded {
				return false
			}
			tab.compose(nil)
			return tab.editor != nil
		}},
		uiStep{"hint", func(u *ui) bool {
			if err := checkHint(tab.editor.input, tab.editor.hint); err != nil {
				failf("%v", err)
			}
			return true
		}},
		uiStep{"close", func(u *ui) bool { tab.editor.close(); return true }},
	)...)
}
