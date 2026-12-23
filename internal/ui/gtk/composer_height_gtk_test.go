// GTK display tests of the composer's maximum height (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// composerLines is what the composer's text area shows of a draft: how
// many lines are fully visible, how many are cut by its top or bottom edge,
// and the height of one line.
type composerLines struct {
	whole, cut int
	lineH      int
	top        int // first buffer y shown
}

func (c composerLines) String() string {
	return fmt.Sprintf("%d whole lines and %d cut ones (line %d px, top at y=%d)", c.whole, c.cut, c.lineH, c.top)
}

// composerLinesOf reads the lines of k's draft against the visible part of
// its text area.
func composerLinesOf(k *composer) composerLines {
	r := k.view.VisibleRect()
	top, bottom := r.Y(), r.Y()+r.Height()
	var c composerLines
	c.top = top
	for it := k.buf.StartIter(); ; {
		y, h := k.view.LineYrange(it)
		c.lineH = h
		switch {
		case y >= top && y+h <= bottom:
			c.whole++
		case y+h > top && y < bottom:
			c.cut++
		}
		if !it.ForwardLine() {
			break
		}
	}
	return c
}

// TestComposerShowsWholeLines: a draft longer than composerMaxLines shows
// exactly that many whole lines and no cut one, at every font size, with
// the caret at the top, at the end, and a line past either end of what
// was shown (the keys scroll by lines). The field used to stop half a
// line further: the space above and below the text scrolled with it.
func TestComposerShowsWholeLines(t *testing.T) {
	dir := os.Getenv("W4L_CHAT_SHOTS")
	const lines = 3*composerMaxLines + 1
	draft := strings.TrimSuffix(strings.Repeat("a line of the draft\n", lines), "\n")
	for _, percent := range model.FontScales {
		sc := chatScene{"m3", fake.M3GroupID, 1280, 800, percent, percent%20 == 0}
		t.Run(sc.String(), func(t *testing.T) {
			var oneLine int // the text view's height with one line
			caretAt := func(name string, line int) []uiStep {
				var last composerLines
				n := 0
				return []uiStep{
					{name, func(u *ui) bool {
						k := u.chatView.input
						it, ok := k.buf.IterAtLine(line)
						if !ok {
							failf("no line %d", line)
							return true
						}
						k.buf.PlaceCursor(it)
						k.view.ScrollMarkOnscreen(k.buf.GetInsert())
						return true
					}},
					{name + ": scrolled", func(u *ui) bool {
						got := composerLinesOf(u.chatView.input)
						if got != last {
							last, n = got, 0
							return false
						}
						n++
						return n > 5 // unchanged over some frames
					}},
					{name + ": whole lines", func(u *ui) bool {
						k := u.chatView.input
						got := composerLinesOf(k)
						if got.whole != composerMaxLines || got.cut != 0 {
							failf("%s at %d%%: %v, want %d whole lines", name, percent, got, composerMaxLines)
						}
						if lh := k.composerLineHeight(); lh != got.lineH || k.scroll.MaxContentHeight() != composerMaxHeight(lh) {
							failf("%s at %d%%: font line %d px, text line %d px, field capped at %d px",
								name, percent, lh, got.lineH, k.scroll.MaxContentHeight())
						}
						return true
					}},
				}
			}
			runChatScene(t, sc, steps(
				uiStep{"one line", func(u *ui) bool {
					k := u.chatView.input
					k.setText("a line of the draft")
					return true
				}},
				stepSettled(5),
				uiStep{"one line: as tall as before", func(u *ui) bool {
					k := u.chatView.input
					oneLine = k.view.Height()
					if lh := k.composerLineHeight(); lh <= 0 || oneLine != lh+2*composerPad {
						failf("one line: text view %d px high, line %d px", oneLine, lh)
					}
					return true
				}},
				uiStep{"long draft", func(u *ui) bool { u.chatView.input.setText(draft); return true }},
				caretAt("caret at the top", 0),
				stepShot(dir, "composer-top-"+sc.String()),
				caretAt("a line below the first screen", composerMaxLines),
				caretAt("caret at the end", lines-1),
				stepShot(dir, "composer-end-"+sc.String()),
				caretAt("a line above the last screen", lines-1-composerMaxLines),
				caretAt("back at the top", 0),
			)...)
		})
	}
}

// composerMaxHeight: whole lines between the two gutters, for any line
// height.
func TestComposerMaxHeight(t *testing.T) {
	for _, c := range []struct{ lh, want int }{
		{17, 6*17 + 16}, {20, 136}, {26, 172}, {1, 22},
		{0, 136}, {-3, 136}, // unknown line height: 20 px lines
		{1000, 6016},
	} {
		if got := composerMaxHeight(c.lh); got != c.want {
			t.Errorf("composerMaxHeight(%d) = %d, want %d", c.lh, got, c.want)
		}
		if lh := max(c.lh, 1); c.lh > 0 && (composerMaxHeight(c.lh)-2*composerPad)%lh != 0 {
			t.Errorf("composerMaxHeight(%d) is not a whole number of lines", c.lh)
		}
	}
}
