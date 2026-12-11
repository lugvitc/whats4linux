package gtkui

import (
	"strings"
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

func TestSenderMarkup(t *testing.T) {
	got := senderMarkup(`<b>Tom & "Jerry"</b>`, "123@s.whatsapp.net")
	want := `<span foreground="` + view.SenderColor("123@s.whatsapp.net") + `">&lt;b&gt;Tom &amp; &quot;Jerry&quot;&lt;/b&gt;</span>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// Golden from misc.GetProfileColor: same color as the web UI.
	if got := senderMarkup("Dad", "919800200002@s.whatsapp.net"); got != `<span foreground="#D81B60">Dad</span>` {
		t.Fatalf("got %s", got)
	}
	if !strings.Contains(senderMarkup("", "x"), ">~ Unknown<") {
		t.Fatal("empty sender name not replaced")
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

func TestPlaceholderMarkup(t *testing.T) {
	if got := placeholderMarkup("📷 Photo", ""); got != `<span style="italic" alpha="60%">📷 Photo</span>` {
		t.Fatalf("got %s", got)
	}
	got := placeholderMarkup("📄 a<b>.pdf", "see <this> & that")
	want := `<span style="italic" alpha="60%">📄 a&lt;b&gt;.pdf</span>` + "\nsee &lt;this&gt; &amp; that"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
