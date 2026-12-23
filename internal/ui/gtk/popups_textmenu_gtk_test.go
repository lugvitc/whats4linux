// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Text fields brought two stock GTK popups into the app: their context
// menu (Cut, Copy, Paste … in the stock frame with 30 px rows) and, from
// its "Insert Emoji" entry or Ctrl+. and Ctrl+;, GTK's own emoji chooser
// instead of the app's picker.

// stockEmojiChooser is GTK's emoji chooser under root (nil = none was
// ever built there).
func stockEmojiChooser(root gtk.Widgetter) gtk.Widgetter {
	return popWalk(root, func(w gtk.Widgetter) bool {
		return coreglib.InternObject(w).Type().Name() == "GtkEmojiChooser"
	})
}

// textFieldCase is a text field of the app and how to bring it up.
type textFieldCase struct {
	name  string
	field func(u *ui) gtk.Widgetter // the field, shown (nil = not yet)
}

func textFieldCases(d **pollDialog) []textFieldCase {
	return []textFieldCase{
		{"sidebar search", func(u *ui) gtk.Widgetter { return u.sidebar.search }},
		{"composer", func(u *ui) gtk.Widgetter { return u.chatView.input.view }},
		{"message search", func(u *ui) gtk.Widgetter {
			if p := searchPanelIn(u); p != nil {
				return p.field
			}
			if openMessageSearch(u.c.Host(), model.Chat{ID: fake.M5GroupID, Kind: model.ChatGroup}) == nil {
				failf("no search panel")
			}
			return nil
		}},
		{"poll question (an entry)", func(u *ui) gtk.Widgetter {
			if *d == nil {
				u.c.Host().CloseSidePanel(msgSearchPanelID)
				*d = pollOpenDialog(u.c.Host(), model.Chat{ID: fake.M5GroupID, Kind: model.ChatGroup})
				return nil
			}
			return (*d).question
		}},
		{"custom CSS editor (a text view)", func(u *ui) gtk.Widgetter {
			if st := customCSSStateOf(u.c.Host()); st.editor != nil {
				return st.editor.view
			}
			(*d).close()
			if _, _, err := advancedOpen(u.c.Host()); err != nil {
				failf("custom CSS editor: %v", err)
			}
			return nil
		}},
	}
}

func TestNoStockEmojiChooser(t *testing.T) {
	var d *pollDialog
	var all []uiStep
	for _, c := range textFieldCases(&d) {
		var target gtk.Widgetter
		var since time.Time
		all = append(all,
			uiStep{c.name + ": focus", func(u *ui) bool {
				f := c.field(u)
				if f == nil || !gtk.BaseWidget(f).Mapped() {
					return false
				}
				gtk.BaseWidget(f).GrabFocus()
				target = u.window.Focus()
				// An entry hands the focus to its text.
				return target != nil && (sameObject(target, f) || gtk.BaseWidget(target).IsAncestor(f))
			}},
			uiStep{c.name + ": insert emoji", func(u *ui) bool {
				// What "Insert Emoji", Ctrl+. and Ctrl+; run.
				gtk.BaseWidget(target).ActivateAction("misc.insert-emoji", nil)
				since = time.Now()
				return true
			}},
			uiStep{c.name + ": no stock chooser", func(u *ui) bool {
				if stockEmojiChooser(u.window) != nil {
					failf("%s: GTK's emoji chooser opened", c.name)
					return true
				}
				return time.Since(since) > 300*time.Millisecond
			}},
		)
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(stepLoaded, stepOpenSlow(fake.M5GroupID), all)...)
}

// menuItemLabels are the labels of the items of a menu popover.
func menuItemLabels(p *gtk.Popover) []string {
	var out []string
	popWalk(p, func(w gtk.Widgetter) bool {
		if gtk.BaseWidget(w).CSSName() == "modelbutton" {
			if s, ok := coreglib.InternObject(w).ObjectProperty("text").(string); ok {
				out = append(out, s)
			}
		}
		return false
	})
	return out
}

func TestTextFieldContextMenuLook(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) {
			dir := t.TempDir()
			bad := &popProblems{}
			defer bad.report(t)
			runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
				stepLoaded,
				uiStep{"focus the search field", func(u *ui) bool {
					u.sidebar.search.SetText("lunch")
					u.sidebar.search.GrabFocus()
					return sameObject(u.window.Focus(), u.sidebar.search)
				}},
				popProbe(t, look.theme+"-text-menu", func(u *ui) *gtk.Popover {
					u.sidebar.search.ActivateAction("menu.popup", nil)
					return popFind(u.sidebar.search, func(p *gtk.Popover) bool { return p.HasCSSClass("menu") })
				}, func(u *ui, p *gtk.Popover) {
					labels := menuItemLabels(p)
					if len(labels) < 4 {
						bad.addf("context menu items: %q", labels)
					}
					for _, l := range labels {
						if strings.Contains(l, "Emoji") {
							bad.addf("the context menu offers %q (GTK's emoji chooser)", l)
						}
					}
					f, err := readPopFrame(p, dir)
					if err != nil {
						bad.addf("context menu: %v", err)
						return
					}
					checkAppFrame(bad, "context menu", f, look.sheet, look.border)
					// Rows as tall as the app's menu rows (stock: 30 px).
					item := popWalk(p, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).CSSName() == "modelbutton" })
					if r, _ := popBoundsIn(item, p); r.Dy() != menuRowHeight {
						bad.addf("context menu row is %d px high, want %d", r.Dy(), menuRowHeight)
					}
					// The text is the menu's, not the stock theme's.
					want := popHex("#111b21")
					if look.theme == "dark" {
						want = popHex("#e9edef")
					}
					rgba := gtk.BaseWidget(item).Color()
					got := color.NRGBA{uint8(rgba.Red()*255 + 0.5), uint8(rgba.Green()*255 + 0.5), uint8(rgba.Blue()*255 + 0.5), 255}
					if !popNear(got, want, 1) {
						bad.addf("context menu text %v, want %v", got, want)
					}
				}),
			)...)
		})
	}
}

// menuRowHeight is the height of a row in every menu of the app.
const menuRowHeight = 42
