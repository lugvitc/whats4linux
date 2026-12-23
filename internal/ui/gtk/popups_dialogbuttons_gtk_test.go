// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// "Cancel" had three looks: a grey filled pill in the delete dialog, an
// outlined green pill in the confirm dialogs and bare green text in the
// poll dialog; "Send poll" was 2 px taller than the confirm dialog's
// button and bolder. The confirm dialog (13 callers) is the reference:
// an outlined secondary button beside a filled primary one, and where
// Cancel is the safe default a filled Cancel beside an outlined
// destructive button. The delete dialog is of the second kind. An
// outline is at least 3:1 against the dialog's sheet (the reference's
// own was the divider colour, 1.3:1).

// buttonLook is what a dialog button measures and paints.
type buttonLook struct {
	height       int
	fill, edge   color.NRGBA // main colour inside, the top border half way along
	text         color.NRGBA
	weight, size int // of the label's font (Pango)
}

func (b buttonLook) String() string {
	return fmt.Sprintf("%d px high, fill %v, border %v, text %v, font weight %d size %d", b.height, b.fill, b.edge, b.text, b.weight, b.size)
}

// same reports whether b and o are one look. The border sample sits on
// an antialiased edge: its colour counts, and whether there is a border.
func (b buttonLook) same(o buttonLook) bool {
	edge := func(c color.NRGBA) color.NRGBA {
		if c.A < 128 {
			return color.NRGBA{}
		}
		return color.NRGBA{c.R, c.G, c.B, 255}
	}
	return b.height == o.height && b.weight == o.weight && b.size == o.size &&
		popNear(b.fill, o.fill, 3) && popNear(b.text, o.text, 3) && popNear(edge(b.edge), edge(o.edge), 6)
}

// readButtonLook measures b; ok is false while it cannot be painted.
func readButtonLook(b *gtk.Button, dir string) (look buttonLook, ok bool) {
	img, err := popRender(b, dir)
	if err != nil {
		return look, false
	}
	l, isLabel := b.Child().(*gtk.Label)
	if !isLabel {
		return look, false
	}
	r, _ := popBoundsIn(b, b)
	rgba := l.Color()
	font := l.PangoContext().FontDescription()
	return buttonLook{
		height: r.Dy(),
		fill:   popMainColor(img, img.Bounds().Inset(4)),
		edge:   img.NRGBAAt(img.Bounds().Dx()/2, 0),
		text:   color.NRGBA{uint8(rgba.Red()*255 + 0.5), uint8(rgba.Green()*255 + 0.5), uint8(rgba.Blue()*255 + 0.5), 255},
		weight: int(font.Weight()),
		size:   font.Size(),
	}, true
}

func TestDialogButtonsShareOneLook(t *testing.T) {
	for _, look := range popLooks {
		t.Run(look.theme, func(t *testing.T) { testDialogButtons(t, look) })
	}
}

func testDialogButtons(t *testing.T, look popLook) {
	dir := t.TempDir()
	got := map[string]buttonLook{}
	var since time.Time
	// read stores the looks of the named buttons of the open dialog once
	// its fade is over.
	read := func(buttons func(u *ui) map[string]*gtk.Button) []uiStep {
		return []uiStep{
			{"dialog shown", func(u *ui) bool { since = time.Now(); return true }},
			{"dialog painted", func(u *ui) bool {
				if time.Since(since) < 500*time.Millisecond {
					return false
				}
				for name, b := range buttons(u) {
					l, ok := readButtonLook(b, dir)
					if !ok {
						return false
					}
					got[name] = l
				}
				return true
			}},
		}
	}
	confirm := func(name string, spec confirmSpec) []uiStep {
		return steps(
			uiStep{name, func(u *ui) bool { showConfirm(u.c.Host(), spec, nil); return hubOf(u.c.Host()).confirm != nil }},
			read(func(u *ui) map[string]*gtk.Button {
				d := hubOf(u.c.Host()).confirm
				return map[string]*gtk.Button{name + ": cancel": d.cancel, name + ": confirm": d.confirm}
			}),
			uiStep{name + " closed", func(u *ui) bool { hubOf(u.c.Host()).confirm.close(false); return true }},
		)
	}
	var del *deleteDialog
	var poll *pollDialog
	group := model.Chat{ID: fake.M5GroupID, Kind: model.ChatGroup}
	runUISteps(t, newM5(t), Options{Theme: look.theme}, steps(
		stepLoaded,
		stepOpenSlow(fake.M5GroupID),
		confirm("confirm", confirmSpec{Title: "Add existing group", Confirm: "Add group"}),
		confirm("safe", confirmSpec{Title: "Delete status update?", Confirm: "Delete", Danger: true, SafeDefault: true}),
		uiStep{"delete dialog", func(u *ui) bool {
			for _, w := range u.chatView.bound {
				if w.msg != nil && w.root.Mapped() {
					del = openDeleteDialog(u.c.Host(), group, *w.msg)
					break
				}
			}
			return del != nil || failNow("no delete dialog")
		}},
		read(func(u *ui) map[string]*gtk.Button {
			return map[string]*gtk.Button{"delete: cancel": del.cancel, "delete: for me": del.forMe}
		}),
		uiStep{"delete dialog closed", func(u *ui) bool { del.dismiss(); return true }},
		uiStep{"poll dialog", func(u *ui) bool {
			if poll = pollOpenDialog(u.c.Host(), group); poll == nil {
				return failNow("no poll dialog")
			}
			poll.question.SetText("Lunch?")
			poll.opts[0].entry.SetText("Pizza")
			poll.opts[1].entry.SetText("Sushi")
			return poll.send.Sensitive() || failNow("Send poll is disabled")
		}},
		read(func(u *ui) map[string]*gtk.Button {
			return map[string]*gtk.Button{"poll: cancel": poll.cancel, "poll: send": poll.send}
		}),
	)...)
	same := func(what, ref string, others ...string) {
		t.Helper()
		for _, o := range others {
			if !got[o].same(got[ref]) {
				t.Errorf("%s button differs:\n  %-16s %v\n  %-16s %v", what, ref, got[ref], o, got[o])
			}
		}
	}
	same("secondary (Cancel)", "confirm: cancel", "poll: cancel")
	same("primary", "confirm: confirm", "poll: send")
	same("Cancel as the safe default", "safe: cancel", "delete: cancel")
	same("destructive beside a safe default", "safe: confirm", "delete: for me")
	if !popNear(got["confirm: confirm"].fill, look.accent, 3) || got["confirm: cancel"].fill.A != 0 {
		t.Errorf("reference buttons: primary %v, secondary %v", got["confirm: confirm"], got["confirm: cancel"])
	}
	if !popNear(got["safe: cancel"].fill, look.accent, 3) || got["safe: confirm"].fill.A != 0 {
		t.Errorf("reference buttons with a safe default: Cancel %v, destructive %v", got["safe: cancel"], got["safe: confirm"])
	}
	for _, name := range []string{"confirm: cancel", "poll: cancel", "safe: confirm", "delete: for me"} {
		edge := popOver(got[name].edge, look.sheet)
		if got[name].edge.A < 128 {
			t.Errorf("%s: no outline (%v)", name, got[name].edge)
		} else if r := popContrast(edge, look.sheet); r < 3 {
			t.Errorf("%s: outline %v is %.2f:1 against the sheet %v, want at least 3:1", name, edge, r, look.sheet)
		}
	}
}
