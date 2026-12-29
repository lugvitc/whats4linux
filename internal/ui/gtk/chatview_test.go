package gtkui

import (
	"reflect"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

func TestChatIconsParse(t *testing.T) {
	for name, def := range map[string]iconDef{
		"send": iconChatSend, "emoji": iconChatEmoji, "attach": iconChatAttach,
		"phone": iconChatPhone, "info": iconChatInfo, "forwarded": iconChatForwarded,
		"user":        iconChatUser,
		"double tick": {16, doubleTickPath}, "single tick": {16, singleTickPath},
	} {
		ops, err := parseSVGPath(def.d)
		if err != nil || len(ops) < 3 || ops[0].Op != 'M' {
			t.Errorf("%s: %d ops, err %v", name, len(ops), err)
		}
		for _, op := range ops {
			for _, v := range op.P {
				if v < -0.5 || v > def.viewBox+0.5 {
					t.Fatalf("%s: coordinate %v outside the viewBox", name, v)
				}
			}
		}
	}
	// The single tick is the left check of the double tick, shifted by 2.05.
	if d := singleTickOps[0].P[0] - 2.05; d < 10.909 || d > 10.911 {
		t.Fatalf("single tick start = %v", singleTickOps[0].P)
	}
}

func TestMustSVGPathPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("mustSVGPath did not panic on bad input")
		}
	}()
	mustSVGPath("M0 0X1")
}

// ---- composer and bubble helpers ----

func TestComposerKeys(t *testing.T) {
	for _, k := range []uint{gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter} {
		if !isEnterKey(k) {
			t.Fatalf("%d not an Enter key", k)
		}
	}
	if isEnterKey(gdk.KEY_a) || isEnterKey(gdk.KEY_Tab) {
		t.Fatal("non-Enter key treated as Enter")
	}
	if !sendsOnEnter(0, false) || !sendsOnEnter(gdk.ControlMask, false) {
		t.Fatal("plain/Ctrl Enter must send")
	}
	if sendsOnEnter(gdk.ShiftMask, false) || sendsOnEnter(gdk.ShiftMask|gdk.ControlMask, false) {
		t.Fatal("Shift+Enter must insert a newline")
	}
	if sendsOnEnter(0, true) {
		t.Fatal("Enter during IME composition must go to the input method")
	}
}

func TestSenderName(t *testing.T) {
	if senderName(`<b>Tom & "Jerry"</b>`) != `<b>Tom & "Jerry"</b>` {
		t.Fatal("sender name must be shown verbatim (no markup)")
	}
	if senderName("") != "~ Unknown" {
		t.Fatal("empty sender name not replaced")
	}
	// Golden from misc.GetProfileColor: same color as the web UI.
	if r, g, b := rgb16(view.SenderColor("919800200002@s.whatsapp.net")); r != 0xd8d8 || g != 0x1b1b || b != 0x6060 {
		t.Fatalf("#D81B60 → %04x %04x %04x", r, g, b)
	}
}

func TestBubbleFraction(t *testing.T) {
	for _, tc := range []struct {
		w    int
		want float64
	}{
		{0, 0.65}, {-5, 0.65}, // unknown window: wide
		{1, 0.85}, {800, 0.85}, {1023, 0.85}, // below Tailwind lg
		{1024, 0.65}, {1280, 0.65}, {1 << 20, 0.65},
	} {
		if got := bubbleFraction(tc.w); got != tc.want {
			t.Errorf("bubbleFraction(%d) = %v, want %v", tc.w, got, tc.want)
		}
	}
}

func TestAttrSpecs(t *testing.T) {
	spans := []view.AttrSpan{
		{Start: 0, End: 2, Bold: true, Italic: true, Strike: true, Mono: true},
		{Start: 3, End: 5, Link: "https://x.io"},
		{Start: 6, End: 8, Mention: "1@s.whatsapp.net"},
		{Start: 9, End: 10, Quote: true},
	}
	got := attrSpecs(spans, textStyle{phLen: 4, noHyphens: true})
	want := []attrSpec{
		{kind: attrNoHyphens, start: 0, end: -1},
		{kind: attrItalic, start: 0, end: 4},
		{kind: attrAlpha, start: 0, end: 4, alpha: placeholderAlpha},
		{kind: attrBold, start: 0, end: 2},
		{kind: attrItalic, start: 0, end: 2},
		{kind: attrStrike, start: 0, end: 2},
		{kind: attrMono, start: 0, end: 2},
		{kind: attrForeground, start: 3, end: 5, color: "#087843"},
		{kind: attrUnderline, start: 3, end: 5},
		{kind: attrForeground, start: 6, end: 8, color: mentionColorLight},
		{kind: attrAlpha, start: 9, end: 10, alpha: quoteAlpha},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("specs\n got %+v\nwant %+v", got, want)
	}
	dark := attrSpecs(spans[1:3], textStyle{dark: true})
	if len(dark) != 3 || dark[0].color != "#21c063" || dark[1].kind != attrUnderline || dark[2].color != mentionColorDark {
		t.Fatalf("dark link = %+v", dark)
	}
	if attrSpecs(nil, textStyle{}) != nil {
		t.Fatal("no spans, no style: want no attributes")
	}
}

func TestLinkAt(t *testing.T) {
	spans := []view.AttrSpan{{Start: 0, End: 2, Bold: true}, {Start: 4, End: 8, Link: "https://x.io"}}
	for i, want := range map[int]string{0: "", 3: "", 4: "https://x.io", 7: "https://x.io", 8: "", -1: ""} {
		if got := linkAt(spans, i); got != want {
			t.Errorf("linkAt(%d) = %q, want %q", i, got, want)
		}
	}
}

func TestAlphaAndRGB16(t *testing.T) {
	if alpha16(0) != 0 || alpha16(1) != 65535 || alpha16(0.5) != 32768 {
		t.Fatal("alpha16")
	}
	if r, g, b := rgb16("#ffffff"); r != 65535 || g != 65535 || b != 65535 {
		t.Fatal("white")
	}
}
