// GTK display test of the wording of the Settings screens (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// settingsProperWords keep their capital inside a sentence: names and
// keys. Words in capitals throughout (CSS, GNU) and words with a digit
// (Whats4Linux) need no entry.
var settingsProperWords = []string{"WhatsApp", "Enter", "Ctrl", "Cairo", "OpenGL", "HiDPI", "KiB", "I"}

// titleCaseWords lists the words of text that are capitalised although
// they neither start a sentence nor are a name: the mark of a label in
// Title Case among labels in sentence case.
func titleCaseWords(text string) []string {
	var out []string
	start := true
	for _, word := range strings.Fields(text) {
		w := strings.TrimFunc(word, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
		first, _ := utf8.DecodeRuneInString(w)
		if !start && unicode.IsUpper(first) && w != strings.ToUpper(w) &&
			!strings.ContainsFunc(w, unicode.IsDigit) && !slices.Contains(settingsProperWords, w) {
			out = append(out, w)
		}
		last, _ := utf8.DecodeLastRuneInString(word)
		start = strings.ContainsRune(".?!:…", last)
	}
	return out
}

func TestTitleCaseWords(t *testing.T) {
	for text, want := range map[string][]string{
		"Font size":                                        nil,
		"Font Size":                                        {"Size"},
		"Block Unknown Account Messages":                   {"Unknown", "Account", "Messages"},
		"How to Delete my account":                         {"Delete"},
		"Start Whats4Linux at login":                       nil,
		"Open WhatsApp on your phone":                      nil,
		"Open Whatsapp on your phone":                      {"Whatsapp"},
		"Save custom CSS":                                  nil,
		"Use Ctrl + / - to increase or decrease font size": nil,
		"Licensed under the GNU AGPL v3":                   nil,
		"Whats4Linux 1.2.3":                                nil,
		"Read receipts are off. Read receipts are always sent in groups": nil,
		"Safe mode: The saved custom CSS is not applied":                 nil,
		"Automatic (Cairo on small screens, OpenGL on HiDPI)":            nil,
		"Reply to selection (Experimental)":                              {"Experimental"},
		"":                                                               nil,
		"   ":                                                            nil,
		"…":                                                              nil,
		"Ünïcode Wörds Ärе counted":                                      {"Wörds", "Ärе"},
	} {
		if got := titleCaseWords(text); !slices.Equal(got, want) {
			t.Errorf("titleCaseWords(%q) = %q, want %q", text, got, want)
		}
	}
}

// TestSettingsLabelsReadAlike: on every Settings screen WhatsApp is
// spelled "WhatsApp" and the labels are in sentence case ("Read
// receipts", not "Read Receipts"), as most of them always were.
func TestSettingsLabelsReadAlike(t *testing.T) {
	misspelt := regexp.MustCompile(`(?i)whats\s?app`)
	seen := map[string]bool{}
	var problems []string
	settingsLayoutRun(t, "1280x800", 100, func(u *ui, p *settingsPage, state string) {
		var walk func(w *gtk.Widget)
		walk = func(w *gtk.Widget) {
			if !w.Visible() || w.HasCSSClass("shortcut-key") || w.HasCSSClass("settings-profile") {
				return // key caps and the account's own name are not labels of ours
			}
			if _, ok := w.Cast().(*gtk.DropDown); ok {
				return // the chosen value ("100% (Default)", a language's name), not a label
			}
			if l, ok := w.Cast().(*gtk.Label); ok {
				text := l.Text()
				if seen[text] {
					return
				}
				seen[text] = true
				for _, m := range misspelt.FindAllString(text, -1) {
					if m != "WhatsApp" {
						problems = append(problems, state+": "+m+" in "+text)
					}
				}
				if text == strings.ToUpper(text) {
					return // a heading set in capitals
				}
				if words := titleCaseWords(text); len(words) > 0 {
					problems = append(problems, state+": Title Case ("+strings.Join(words, ", ")+") in: "+text)
				}
			}
			for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(gtk.BaseWidget(c))
			}
		}
		walk(gtk.BaseWidget(p.root))
	})
	if len(seen) < 60 {
		t.Errorf("only %d labels seen", len(seen))
	}
	for _, p := range problems {
		t.Error(p)
	}
}
