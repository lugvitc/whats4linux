// GTK parity tests for community announcement bubbles and sender headers
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func parityWindow(t *testing.T, width int) (*gtk.Window, *gtk.Fixed) {
	t.Helper()
	fixed := gtk.NewFixed()
	win := gtk.NewWindow()
	win.SetDefaultSize(width, 600)
	win.SetChild(fixed)
	win.Present()
	t.Cleanup(win.Destroy)
	pumpUntil(t, "window mapped", win.Mapped)
	return win, fixed
}

func parityMountRow(t *testing.T, fixed *gtk.Fixed, w *timelineRow, y, width int) {
	t.Helper()
	fixed.Put(w.root, 0, float64(y))
	w.row.SetSizeRequest(width, -1)
	pumpUntil(t, fmt.Sprintf("row %d px wide", width), func() bool {
		return w.row.Mapped() && w.row.Width() == width
	})
	pumpFor(80 * time.Millisecond)
}

func parityBubbleBounds(t *testing.T, w *timelineRow) (left, width float64) {
	t.Helper()
	b, ok := w.bubble.ComputeBounds(w.row)
	if !ok {
		t.Fatal("bubble has no bounds in its row")
	}
	return float64(b.X()), float64(b.Width())
}

func parityExpectedBubbleWidth(winWidth, rowWidth int) int {
	return int(float64(rowWidth) * bubbleFraction(winWidth))
}

func TestAnnouncementParityFixedCapWidth(t *testing.T) {
	const shortText = "Hi"
	const longText = "A much longer announcement text with many words that should wrap onto several lines and go on and on"
	for _, tc := range []struct {
		name     string
		rowWidth int
		winWidth int
		narrow   bool
	}{
		{"narrow-85", 800, 800, true},
		{"wide-65", 1280, 1280, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testUI(t)
			isolateExtensions(t)
			win, fixed := parityWindow(t, tc.winWidth)
			shortRow := annRow(annChat)
			longRow := annRow(annChat)
			shortRow.bind(msgRow(model.Message{ID: "short", Kind: model.KindText, Text: shortText, SenderID: "a@s.whatsapp.net", SenderName: "Ann"}), true)
			longRow.bind(msgRow(model.Message{ID: "long", Kind: model.KindText, Text: longText, SenderID: "a@s.whatsapp.net", SenderName: "Ann"}), true)
			parityMountRow(t, fixed, shortRow, 0, tc.rowWidth)
			parityMountRow(t, fixed, longRow, 220, tc.rowWidth)
			pumpFor(80 * time.Millisecond)

			gotWin := win.Width()
			if tc.narrow && gotWin >= 1024 {
				t.Fatalf("window %d px is not narrow", gotWin)
			}
			if !tc.narrow && gotWin <= 1024 {
				t.Fatalf("window %d px is not wide", gotWin)
			}
			wantFraction := 0.85
			if !tc.narrow {
				wantFraction = 0.65
			}
			if got := bubbleFraction(gotWin); got != wantFraction {
				t.Fatalf("bubbleFraction(%d) = %v, want %v", gotWin, got, wantFraction)
			}
			capWidth := parityExpectedBubbleWidth(gotWin, tc.rowWidth)
			for _, row := range []struct {
				name string
				w    *timelineRow
			}{{"short", shortRow}, {"long", longRow}} {
				w := row.w
				if got := w.bubble.Width(); got != capWidth {
					t.Errorf("%s bubble %d px wide, want %d", row.name, got, capWidth)
				}
				if got, want := w.content.Width(), capWidth+2*bubbleMargin; got != want {
					t.Errorf("%s content %d px wide, want %d", row.name, got, want)
				}
				if w.content.HAlign() != gtk.AlignFill {
					t.Errorf("%s content halign %v, want fill", row.name, w.content.HAlign())
				}
				if !w.bubble.HExpand() {
					t.Errorf("%s bubble does not expand", row.name)
				}
				if !w.row.HasCSSClass("announcement") {
					t.Errorf("%s row lacks announcement class", row.name)
				}
				left, width := parityBubbleBounds(t, w)
				center := left + width/2
				if math.Abs(center-float64(tc.rowWidth)/2) > 0.5 {
					t.Errorf("%s bubble centre %.1f, want %.1f (left %.1f width %.1f)", row.name, center, float64(tc.rowWidth)/2, left, width)
				}
				if left < -0.5 || left+width > float64(tc.rowWidth)+0.5 {
					t.Errorf("%s bubble %.1f..%.1f outside %d px row", row.name, left, left+width, tc.rowWidth)
				}
			}
			if shortRow.bubble.Width() != longRow.bubble.Width() {
				t.Errorf("short bubble %d px != long bubble %d px", shortRow.bubble.Width(), longRow.bubble.Width())
			}
		})
	}
}

type paritySidePart struct{ root *gtk.Box }

func (p *paritySidePart) Root() gtk.Widgetter { return p.root }
func (p *paritySidePart) Bind(BubbleBinding) bool {
	p.root.SetVisible(true)
	return true
}
func (p *paritySidePart) Unbind() { p.root.SetVisible(false) }

func registerParitySidePart() {
	registerBubblePart(BubblePartSpec{ID: "parity-side", Slot: SlotSide, New: func(*Host) BubblePart {
		root := gtk.NewBox(gtk.OrientationHorizontal, 0)
		root.SetSizeRequest(44, 20)
		return &paritySidePart{root: root}
	}})
}

func registerParityMenuAction() {
	registerMessageAction(MessageAction{ID: "parity-reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
}

func TestAnnouncementParityExtensionWrappers(t *testing.T) {
	const rowWidth = 800
	for _, tc := range []struct {
		name       string
		side       bool
		menu       bool
		content    bool
		poll       bool
		wantBubble bool
	}{
		{"plain", false, false, false, false, true},
		{"menu", false, true, false, false, true},
		{"side", true, false, false, false, true},
		{"side-and-menu", true, true, false, false, true},
		{"photo-row", false, false, true, false, true},
		{"photo-row-with-side", true, false, true, false, true},
		{"poll-with-side", true, false, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testUI(t)
			isolateExtensions(t)
			if tc.side {
				registerParitySidePart()
			}
			if tc.menu {
				registerParityMenuAction()
			}
			if tc.content {
				class := "photo"
				if tc.poll {
					class = "poll"
				}
				registerBubblePart(BubblePartSpec{
					ID: "parity-content", Slot: SlotContent, Kinds: []model.MessageKind{model.KindText},
					Caption: CaptionBelow, BubbleClass: class,
					New: func(*Host) BubblePart {
						if tc.poll {
							return &probePart{bind: func(BubbleBinding) bool { return true }}
						}
						root := newDesignBox()
						root.AddCSSClass("link-preview")
						setDesignBox(root, 330, 50, 96)
						setDesignWidth(root, 330)
						return &paritySidePart{root: root}
					},
				})
			}
			win, fixed := parityWindow(t, rowWidth)
			w := annRow(annChat)
			m := model.Message{ID: "w", Kind: model.KindText, Text: "Hi", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}
			w.bind(msgRow(m), true)
			parityMountRow(t, fixed, w, 0, rowWidth)

			capWidth := parityExpectedBubbleWidth(win.Width(), rowWidth)
			if got := w.bubble.Width(); got != capWidth {
				t.Fatalf("bubble %d px wide, want fixed cap %d", got, capWidth)
			}
			wantContent := capWidth + 2*bubbleMargin
			if tc.side {
				wantContent += 44
			}
			if got := w.content.Width(); got != wantContent {
				t.Fatalf("content %d px wide, want %d", got, wantContent)
			}
			if !w.bubble.HExpand() {
				t.Fatal("bubble does not expand")
			}
			if tc.menu {
				if w.bubbleWrap == nil || w.bubbleCol == nil {
					t.Fatal("menu wrappers missing")
				}
				if !w.bubbleWrap.HExpand() || !w.bubbleCol.HExpand() {
					t.Fatal("menu wrappers do not expand")
				}
			}
			if tc.side {
				if w.bubbleSide == nil {
					t.Fatal("side wrapper missing")
				}
				side := w.parts.box(SlotSide)
				if side == nil || !side.Mapped() {
					t.Fatal("side slot not shown beside the full cap")
				}
				if !w.bubbleSide.HExpand() {
					t.Fatal("side wrapper does not expand")
				}
				if got := w.bubbleSide.Width(); got != wantContent {
					t.Fatalf("side wrapper %d px wide, want %d", got, wantContent)
				}
			}
			if tc.content {
				if tc.poll {
					if !w.row.HasCSSClass("poll-row") {
						t.Fatal("poll part row lacks poll-row class")
					}
				} else if !w.row.HasCSSClass("photo-row") {
					t.Fatal("content part row lacks photo-row class")
				}
				if w.parts.box(SlotContent) == nil || !w.parts.box(SlotContent).Visible() {
					t.Fatal("content slot not shown")
				}
			}
		})
	}
}

func TestAnnouncementParitySideSlotGivesWay(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerParitySidePart()
	win, fixed := parityWindow(t, 800)
	w := annRow(annChat)
	m := model.Message{ID: "side", Kind: model.KindText, Text: "Hi", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}
	w.bind(msgRow(m), true)
	parityMountRow(t, fixed, w, 0, 800)
	fraction := bubbleFraction(win.Width())

	for _, width := range []int{400, 553, 554, 560, 800} {
		w.row.SetSizeRequest(width, -1)
		pumpUntil(t, fmt.Sprintf("row %d px wide", width), func() bool { return w.row.Width() == width })
		pumpFor(60 * time.Millisecond)
		capBubble := parityExpectedBubbleWidth(win.Width(), width)
		if fraction != bubbleFraction(win.Width()) {
			t.Fatalf("window fraction changed during resize: %v", bubbleFraction(win.Width()))
		}
		contentCap := capBubble + 2*bubbleMargin
		fits := contentCap+44 <= width
		wantContent := contentCap
		if fits {
			wantContent += 44
		}
		side := w.parts.box(SlotSide)
		if got := w.bubble.Width(); got != capBubble {
			t.Errorf("row %d: bubble %d px wide, want %d", width, got, capBubble)
		}
		if got := w.content.Width(); got != wantContent {
			t.Errorf("row %d: content %d px wide, want %d (side fits %v)", width, got, wantContent, fits)
		}
		if got := side.Mapped(); got != fits {
			t.Errorf("row %d: side mapped %v, want %v", width, got, fits)
		}
	}
}

func TestAnnouncementParityRecycleRestoresSizing(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerParitySidePart()
	registerParityMenuAction()
	win, fixed := parityWindow(t, 800)
	w := annRow(annChat)
	m := model.Message{ID: "recycle", Kind: model.KindText, Text: "Hi", SenderID: "a@s.whatsapp.net", SenderName: "Ann"}
	w.bind(msgRow(m), true)
	parityMountRow(t, fixed, w, 0, 800)
	capWidth := parityExpectedBubbleWidth(win.Width(), 800)
	if w.bubble.Width() != capWidth {
		t.Fatalf("initial announcement bubble %d px wide, want %d", w.bubble.Width(), capWidth)
	}
	if w.bubbleWrap == nil || w.bubbleCol == nil || w.bubbleSide == nil {
		t.Fatal("expected wrapper chain with side and menu extensions")
	}
	checkExpand := func(want bool) {
		t.Helper()
		if w.bubble.HExpand() != want || w.bubbleWrap.HExpand() != want ||
			w.bubbleCol.HExpand() != want || w.bubbleSide.HExpand() != want {
			t.Fatalf("expand flags bubble=%v wrap=%v col=%v side=%v, want all %v",
				w.bubble.HExpand(), w.bubbleWrap.HExpand(), w.bubbleCol.HExpand(), w.bubbleSide.HExpand(), want)
		}
	}
	checkExpand(true)

	grp := annChat
	grp.IsDefaultSub = false
	w.chat = func() model.Chat { return grp }
	w.bind(msgRow(m), true)
	pumpUntil(t, "ordinary group bubble shrinks", func() bool {
		return w.bubble.Width() > 0 && w.bubble.Width() < capWidth
	})
	pumpFor(60 * time.Millisecond)
	if w.row.HasCSSClass("announcement") {
		t.Fatal("recycled ordinary row kept announcement class")
	}
	if w.content.HAlign() != gtk.AlignStart {
		t.Fatalf("ordinary content halign %v, want start", w.content.HAlign())
	}
	checkExpand(false)
	if got := w.bubble.Width(); got >= capWidth || got > 300 {
		t.Fatalf("ordinary short bubble %d px wide, want natural width below the %d px cap", got, capWidth)
	}

	w.chat = func() model.Chat { return annChat }
	w.bind(msgRow(m), true)
	pumpUntil(t, "announcement bubble restored to cap", func() bool { return w.bubble.Width() == capWidth })
	pumpFor(60 * time.Millisecond)
	if !w.row.HasCSSClass("announcement") || w.content.HAlign() != gtk.AlignFill {
		t.Fatal("announcement layout not restored on recycle")
	}
	checkExpand(true)
	if got := w.bubble.Width(); got != capWidth {
		t.Fatalf("restored announcement bubble %d px wide, want %d", got, capWidth)
	}
}

func TestAnnouncementParityPhoneRange(t *testing.T) {
	const phone = "+91 79044 30970"
	const unicodeName = "فاطمة"
	saved := "Meera Nambiar " + phone
	unicodeLabel := unicodeName + " " + phone
	for _, tc := range []struct {
		name      string
		label     string
		phone     string
		wantStart int
		wantEnd   int
		ok        bool
	}{
		{"saved and phone", saved, phone, len("Meera Nambiar "), len(saved), true},
		{"push and phone", "~ Krypton KK " + phone, phone, len("~ Krypton KK "), len("~ Krypton KK " + phone), true},
		{"unicode name", unicodeLabel, phone, len(unicodeName + " "), len(unicodeLabel), true},
		{"phone only", phone, phone, 0, 0, false},
		{"no phone", "Meera Nambiar", "", 0, 0, false},
		{"phone not suffix", "Meera " + phone + " work", phone, 0, 0, false},
		{"no separating space", "Meera" + phone, phone, 0, 0, false},
		{"longer number", "Meera " + phone + "0", phone, 0, 0, false},
	} {
		start, end, ok := announcementPhoneRange(tc.label, tc.phone)
		if ok != tc.ok || start != tc.wantStart || end != tc.wantEnd {
			t.Errorf("%s: range (%d,%d,%v), want (%d,%d,%v)", tc.name, start, end, ok, tc.wantStart, tc.wantEnd, tc.ok)
		}
		if ok && tc.label[start:end] != tc.phone {
			t.Errorf("%s: label[%d:%d] = %q, want phone %q", tc.name, start, end, tc.label[start:end], tc.phone)
		}
	}
}

type parityColorAttr struct {
	start, end uint
	r, g, b    uint16
}

type parityWeightAttr struct {
	start, end uint
	value      int
}

func parityAttrs(t *testing.T, list *pango.AttrList) (map[[2]uint]parityColorAttr, map[[2]uint]parityWeightAttr) {
	t.Helper()
	if list == nil {
		t.Fatal("nil attribute list")
	}
	colors := map[[2]uint]parityColorAttr{}
	weights := map[[2]uint]parityWeightAttr{}
	for _, a := range list.Attributes() {
		key := [2]uint{a.StartIndex(), a.EndIndex()}
		switch a.Klass().Type() {
		case pango.AttrTypeForeground:
			c := a.AsColor().Color()
			colors[key] = parityColorAttr{start: key[0], end: key[1], r: c.Red(), g: c.Green(), b: c.Blue()}
		case pango.AttrTypeWeight:
			weights[key] = parityWeightAttr{start: key[0], end: key[1], value: a.AsInt().Value()}
		default:
			t.Fatalf("unexpected attribute type %v over [%d,%d)", a.Klass().Type(), key[0], key[1])
		}
	}
	return colors, weights
}

func parityRGB(hex string) [3]uint16 {
	r, g, b := rgb16(hex)
	return [3]uint16{r, g, b}
}

func TestAnnouncementParitySenderAttrs(t *testing.T) {
	const phone = "+91 79044 30970"
	const id = "saved@s.whatsapp.net"
	name := "Meera Nambiar"
	label := name + " " + phone
	start := uint(len(name) + 1)
	end := uint(len(label))
	if label[start:end] != phone {
		t.Fatalf("test label range [%d,%d) = %q, want %q", start, end, label[start:end], phone)
	}
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%v", dark), func(t *testing.T) {
			colors, weights := parityAttrs(t, announcementSenderAttrs(id, dark, label, phone))
			wantColors := map[[2]uint][3]uint16{
				{0, start}:   parityRGB(view.SenderTextColor(id, dark)),
				{start, end}: parityRGB(announcementSecondaryColor(dark)),
			}
			if len(colors) != len(wantColors) {
				t.Fatalf("got %d color attributes, want %d: %+v", len(colors), len(wantColors), colors)
			}
			for key, want := range wantColors {
				got, ok := colors[key]
				if !ok {
					t.Fatalf("missing color attribute over [%d,%d): %+v", key[0], key[1], colors)
				}
				if gotRGB := [3]uint16{got.r, got.g, got.b}; gotRGB != want {
					t.Errorf("color over [%d,%d) = %04x %04x %04x, want %04x %04x %04x",
						key[0], key[1], got.r, got.g, got.b, want[0], want[1], want[2])
				}
			}
			wantWeightKey := [2]uint{start, end}
			if len(weights) != 1 {
				t.Fatalf("got %d weight attributes, want 1: %+v", len(weights), weights)
			}
			weight, ok := weights[wantWeightKey]
			if !ok {
				t.Fatalf("weight range missing [%d,%d): %+v", start, end, weights)
			}
			if weight.value != int(pango.WeightNormal) {
				t.Errorf("phone suffix weight %d, want normal %d", weight.value, int(pango.WeightNormal))
			}
		})
	}

	// Unicode names need byte offsets for Pango attributes.
	unicodeName := "فاطمة"
	unicodeLabel := unicodeName + " " + phone
	uStart := uint(len(unicodeName + " "))
	uEnd := uint(len(unicodeLabel))
	colors, weights := parityAttrs(t, announcementSenderAttrs(id, true, unicodeLabel, phone))
	if got := colors[[2]uint{uStart, uEnd}]; [3]uint16{got.r, got.g, got.b} != parityRGB(announcementSecondaryDark) {
		t.Errorf("unicode phone color %+v", got)
	}
	if _, ok := weights[[2]uint{uStart, uEnd}]; !ok || len(weights) != 1 {
		t.Errorf("unicode phone weight ranges %+v, want [%d,%d)", weights, uStart, uEnd)
	}

	// A phone-only label or a label without a separate suffix keeps the
	// full sender color and no normal-weight override: it is the name.
	for _, tc := range []struct {
		name, label, phone string
	}{
		{"phone only", phone, phone},
		{"no phone", "Only Saved", ""},
		{"stale suffix mismatch", "Sam", phone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			colors, weights := parityAttrs(t, announcementSenderAttrs(id, false, tc.label, tc.phone))
			if len(colors) != 1 || len(weights) != 0 {
				t.Fatalf("got %d colors and %d weights, want one color and no weight", len(colors), len(weights))
			}
			for key, got := range colors {
				if key[0] != 0 || key[1] < uint(len(tc.label)) {
					t.Errorf("sender color range [%d,%d), want full label starting at 0", key[0], key[1])
				}
				if gotRGB := [3]uint16{got.r, got.g, got.b}; gotRGB != parityRGB(view.SenderTextColor(id, false)) {
					t.Errorf("sender color %04x %04x %04x, want %q", got.r, got.g, got.b, view.SenderTextColor(id, false))
				}
			}
		})
	}
}

func TestAnnouncementParityPhoneStyleCSS(t *testing.T) {
	const wantLight = "#6b7280"
	const wantDark = "#8696a0"
	if announcementSecondaryLight != wantLight || announcementSecondaryDark != wantDark {
		t.Fatalf("secondary colors light=%q dark=%q, want %q %q", announcementSecondaryLight, announcementSecondaryDark, wantLight, wantDark)
	}
	chatCSS := cssText(t, "chat.css")
	baseCSS := cssText(t, "base.css")
	sender := cssRuleBody(t, chatCSS, ".announcement-sender")
	if !strings.Contains(sender, "font-weight: 600") {
		t.Errorf(".announcement-sender is no longer bold: %s", sender)
	}
	if strings.Contains(sender, "color:") {
		t.Errorf(".announcement-sender overrides the sender-colored name: %s", sender)
	}
	role := cssRuleBody(t, chatCSS, ".announcement-role")
	lightMatch := regexp.MustCompile(`color:\s*(#[0-9a-fA-F]{6})`).FindStringSubmatch(role)
	if lightMatch == nil || strings.ToLower(lightMatch[1]) != announcementSecondaryLight {
		t.Errorf(".announcement-role light color %v does not match %s: %s", lightMatch, announcementSecondaryLight, role)
	}
	dark := cssRuleBody(t, chatCSS, ".dark .announcement-role")
	if !strings.Contains(dark, "color: @muted") {
		t.Errorf(".dark .announcement-role no longer uses @muted: %s", dark)
	}
	muted := regexp.MustCompile(`@define-color\s+muted\s+(#[0-9a-fA-F]{6})\s*;`).FindStringSubmatch(baseCSS)
	if muted == nil || strings.ToLower(muted[1]) != announcementSecondaryDark {
		t.Errorf("base.css @muted = %v, want %s", muted, announcementSecondaryDark)
	}
}

func TestAnnouncementParityHeaderPlainLabel(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := annRow(annChat)
	const sender = "meera@s.whatsapp.net"
	w.bind(msgRow(model.Message{
		ID: "plain", Kind: model.KindText, Text: "post",
		SenderID: sender, SenderName: "Meera Nambiar",
	}), true)
	if w.annName == nil {
		t.Fatal("announcement sender label missing")
	}
	if got := w.annName.Text(); got != "Meera Nambiar" || w.annName.UseMarkup() {
		t.Fatalf("sender label %q markup=%v, want plain single label", got, w.annName.UseMarkup())
	}
	if w.annName.AccessibleRole() != gtk.AccessibleRoleLabel {
		t.Fatalf("sender label accessible role %v, want label", w.annName.AccessibleRole())
	}
	if !w.annName.HasCSSClass("announcement-sender") {
		t.Fatal("sender label lacks CSS class")
	}
	colors, weights := parityAttrs(t, w.annName.Attributes())
	if len(colors) != 1 || len(weights) != 0 {
		t.Fatalf("header attrs colors=%d weights=%d, want sender color only", len(colors), len(weights))
	}
	for key, got := range colors {
		if key[0] != 0 || key[1] < uint(len("Meera Nambiar")) {
			t.Errorf("sender color range [%d,%d), want full label", key[0], key[1])
		}
		if gotRGB := [3]uint16{got.r, got.g, got.b}; gotRGB != parityRGB(view.SenderTextColor(sender, false)) {
			t.Errorf("sender color %04x %04x %04x, want %q", got.r, got.g, got.b, view.SenderTextColor(sender, false))
		}
	}
}

type announcementPhoneBackend struct{ *lockBackend }

func (b *announcementPhoneBackend) ContactIdentity(_ context.Context, jid string) (model.ContactIdentity, error) {
	if jid == "y@s.whatsapp.net" {
		return model.ContactIdentity{Name: "Yara Admin", Phone: "+91 79044 30970"}, nil
	}
	return model.ContactIdentity{}, nil
}

func TestAnnouncementParityATSPIPhoneLabel(t *testing.T) {
	isolateExtensions(t)
	registerAnnouncementMeta()
	registerSendLock()
	probe := newATSPIProbe(t)
	const want = "Yara Admin +91 79044 30970"
	runUISteps(t, &announcementPhoneBackend{announcementBackend()}, Options{}, steps(
		stepLoaded,
		stepOpen(annChat.ID),
		uiStep{"identity applied to sender label", func(u *ui) bool {
			w := u.chatView.bound["m_an2"]
			return w != nil && w.annName != nil && w.annName.Visible() &&
				w.annName.Text() == want && !w.annName.UseMarkup() &&
				w.annName.Attributes() != nil
		}},
		stepATSPI(probe, "sender label with phone", func() []string {
			return []string{"exact", want, "label"}
		}, func(u *ui, r atspiReply) {
			if !r.Found || !r.has("showing") {
				failf("sender label with phone not exposed as one label: %+v", r)
			}
		}),
	)...)
}
