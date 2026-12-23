// GTK display tests of the reply bar and the edit bar above the composer
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// barShape is where a bar above the composer's input row and its parts
// are, in px of the composer.
type barShape struct {
	bar         [4]int // x, y, width, height of the bar
	card        [4]int // of the card with the quoted message
	close       [4]int // of the close button
	closeInCard bool   // the close button is a child of the card
	pillTop     int    // y of the input row
	joined      bool   // the input row's top corners are square under the bar
}

func (s barShape) String() string {
	return fmt.Sprintf("bar %v card %v close %v (in card %v) input row at %d (joined %v)",
		s.bar, s.card, s.close, s.closeInCard, s.pillTop, s.joined)
}

// measuredIn is w's bounds in target, in whole px (ok false when they are not
// whole or w is not mapped).
func measuredIn(w, target gtk.Widgetter) (r [4]int, ok bool) {
	bw := gtk.BaseWidget(w)
	b, okB := bw.ComputeBounds(target)
	if !okB || !bw.Mapped() {
		return r, false
	}
	f := [4]float32{b.X(), b.Y(), b.Width(), b.Height()}
	ok = true
	for i, v := range f {
		r[i] = int(v)
		ok = ok && float32(r[i]) == v
	}
	return r, ok
}

// barShapeOf reads the shape of the bar root with its card and close
// button in composer k.
func barShapeOf(k *composer, root, card gtk.Widgetter, closeBtn *gtk.Button) (barShape, bool) {
	var s barShape
	var ok1, ok2, ok3, ok4 bool
	var pill [4]int
	s.bar, ok1 = measuredIn(root, k.root)
	s.card, ok2 = measuredIn(card, k.root)
	s.close, ok3 = measuredIn(closeBtn, k.root)
	pill, ok4 = measuredIn(k.row, k.root)
	s.pillTop = pill[1]
	s.closeInCard = sameObject(closeBtn.Parent(), card)
	s.joined = k.row.HasCSSClass("replying") || k.row.HasCSSClass(composerEditingClass)
	return s, ok1 && ok2 && ok3 && ok4
}

// TestReplyAndEditBarsMatch: the edit bar is built like the reply bar. For
// the same message both show a card of the same place and size with the
// close button inside it, centred, at the same spot, on an input row with
// square top corners. (The edit card was 56 px narrower with the button
// outside it, 13 px higher.)
func TestReplyAndEditBarsMatch(t *testing.T) {
	dir := shotsDir(t)
	for _, sc := range []chatScene{
		{"m3", fake.M3GroupID, 1280, 800, 100, true},
		{"m3", fake.M3GroupID, 1280, 800, 100, false},
		{"m3", fake.M3GroupID, 1280, 800, 150, true},
		{"m3", fake.M3GroupID, 720, 600, 80, false},
	} {
		t.Run(sc.String(), func(t *testing.T) {
			var msg model.Message
			var reply, edit barShape
			var last barShape
			stable := func(get func(u *ui) (barShape, bool), out *barShape) uiStep {
				return uiStep{"bar laid out", func(u *ui) bool {
					s, ok := get(u)
					same := ok && s == last && s.bar[3] > 0
					last = s
					*out = s
					return same // unchanged since the step before: laid out
				}}
			}
			runChatScene(t, sc, steps(
				uiStep{"reply to my own message", func(u *ui) bool {
					h := u.c.Host()
					chat, _ := h.OpenChat()
					var ok bool
					msg, ok = sceneMessage(u, func(m model.Message) bool { return m.FromMe && m.Kind == model.KindText && m.Text != "" })
					if !ok || !startReply(h, chat, msg) {
						failf("cannot reply to a message of mine (found %v)", ok)
					}
					return true
				}},
				uiStep{"reply bar open", func(u *ui) bool { return replyBarOf(u.c.Host()).card.rev.ChildRevealed() }},
				stable(func(u *ui) (barShape, bool) {
					rb := replyBarOf(u.c.Host())
					return barShapeOf(u.chatView.input, rb.root, rb.view.box, rb.close)
				}, &reply),
				stepShot(dir, "bars-reply-"+sc.String()),
				uiStep{"edit the same message", func(u *ui) bool {
					h := u.c.Host()
					chat, _ := h.OpenChat()
					if !startEdit(h, chat, msg) || replyBarOf(h).active() {
						failf("cannot edit the message")
					}
					return true
				}},
				uiStep{"reply bar gone", func(u *ui) bool { return !replyBarOf(u.c.Host()).root.Mapped() }},
				stable(func(u *ui) (barShape, bool) {
					eb := editBarOf(u.c.Host())
					return barShapeOf(u.chatView.input, eb.root, eb.view.box, eb.close)
				}, &edit),
				stepShot(dir, "bars-edit-"+sc.String()),
				uiStep{"edit ends", func(u *ui) bool {
					h := u.c.Host()
					if !cancelEdit(h) || u.chatView.input.row.HasCSSClass(composerEditingClass) || editBarOf(h).root.Visible() {
						failf("edit not ended: row still marked or bar visible")
					}
					return true
				}},
			)...)
			if !reply.closeInCard || !reply.joined {
				t.Fatalf("reply bar (the reference): %v", reply)
			}
			if edit != reply {
				t.Errorf("the bars differ:\n  reply %v\n  edit  %v", reply, edit)
			}
			// The close button is centred in the card's height.
			if mid, want := edit.close[1]*2+edit.close[3], edit.card[1]*2+edit.card[3]; mid < want-1 || mid > want+1 {
				t.Errorf("edit bar's close button not centred in its card: %v", edit)
			}
		})
	}
}
