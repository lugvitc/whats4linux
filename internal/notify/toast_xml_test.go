package notify

import (
	"encoding/xml"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// toastDoc is the part of a toast document the tests read.
type toastDoc struct {
	XMLName  xml.Name `xml:"toast"`
	Launch   string   `xml:"launch,attr"`
	Type     string   `xml:"activationType,attr"`
	Duration string   `xml:"duration,attr"`
	Image    *struct {
		Src  string `xml:"src,attr"`
		Crop string `xml:"hint-crop,attr"`
	} `xml:"visual>binding>image"`
	Text  []string `xml:"visual>binding>text"`
	Audio struct {
		Silent string `xml:"silent,attr"`
	} `xml:"audio"`
	Inputs []struct {
		ID          string `xml:"id,attr"`
		Type        string `xml:"type,attr"`
		Placeholder string `xml:"placeHolderContent,attr"`
	} `xml:"actions>input"`
	Actions []struct {
		Type    string `xml:"activationType,attr"`
		Content string `xml:"content,attr"`
		Args    string `xml:"arguments,attr"`
		Input   string `xml:"hint-inputId,attr"`
	} `xml:"actions>action"`
}

// parseToast renders o and parses it back as strict XML. go-ole hands a
// string to Windows with its rune count as the UTF-16 length, so the two
// must be equal or Windows gets a cut-off document.
func parseToast(t *testing.T, o Options) toastDoc {
	t.Helper()
	s := toastXML(o)
	if runes, units := utf8.RuneCountInString(s), len(utf16.Encode([]rune(s))); runes != units {
		t.Fatalf("%d runes but %d UTF-16 units: go-ole would cut the document\n%s", runes, units, s)
	}
	if strings.ContainsRune(s, 0) {
		t.Fatal("NUL in the document: go-ole panics")
	}
	var d toastDoc
	if err := xml.Unmarshal([]byte(s), &d); err != nil {
		t.Fatalf("not well-formed: %v\n%s", err, s)
	}
	return d
}

func TestXMLEscape(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"empty", "", ""},
		{"markup", `a&b<c>"d" 'e'`, `a&amp;b&lt;c&gt;&quot;d&quot; &apos;e&apos;`},
		{"controls dropped, whitespace kept", "a\x00b\x01c\x1f\t\n\r", "abc\t\n\r"},
		{"noncharacters dropped", "a\uFFFEb\uFFFF", "ab"},
		{"BMP kept", "नमस्ते é 群", "नमस्ते é 群"},
		{"last BMP character", "\uFFFD", "\uFFFD"},
		{"outside the BMP referenced", "\U00010000 🌸\U0010FFFF", "&#x10000; &#x1F338;&#x10FFFF;"},
		{"invalid UTF-8 replaced", "a\xffb\xf0\x9f", "a\uFFFDb\uFFFD\uFFFD"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := xmlEscape(c.in); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestFileURI(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"drive", `C:\Users\A\avatar.jpg`, "file:///C:/Users/A/avatar.jpg"},
		{"reserved characters", `C:\a b\100%#1?.jpg`, "file:///C:/a%20b/100%25%231%3F.jpg"},
		{"markup is left to the XML escaping", `C:\A&B's.jpg`, "file:///C:/A&B's.jpg"},
		{"non-ASCII stays readable", `C:\Users\José 群\a.jpg`, "file:///C:/Users/José%20群/a.jpg"},
		{"share", `\\srv\share\a.jpg`, "file://srv/share/a.jpg"},
		{"slashes", "/tmp/a.jpg", "file:///tmp/a.jpg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := fileURI(c.in); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestToastXMLMessage(t *testing.T) {
	o := Options{
		ID: "chat:1", Session: "s1", Title: "Alice & Bob 🌸", Body: "see you at 7 <3",
		AvatarPath: `C:\Users\A&B\avatar.png`,
		ChatID:     "1@s.whatsapp.net", MessageID: "m1", Reply: true,
	}
	d := parseToast(t, o)
	if d.Type != "foreground" || d.Duration != "" || d.Audio.Silent != "true" {
		t.Errorf("toast attributes: %+v", d)
	}
	if d.Image == nil || d.Image.Src != "file:///C:/Users/A&B/avatar.png" || d.Image.Crop != "circle" {
		t.Errorf("image %+v", d.Image)
	}
	if len(d.Text) != 2 || d.Text[0] != o.Title || d.Text[1] != o.Body {
		t.Errorf("text %q", d.Text)
	}
	if len(d.Inputs) != 1 || d.Inputs[0].ID != replyInputID || d.Inputs[0].Type != "text" || d.Inputs[0].Placeholder == "" {
		t.Errorf("inputs %+v", d.Inputs)
	}
	if len(d.Actions) != 2 || d.Actions[0].Content != "Reply" || d.Actions[1].Content != "Open" {
		t.Fatalf("actions %+v", d.Actions)
	}
	// The button belongs to the input: Enter presses it.
	if d.Actions[0].Input != replyInputID || d.Actions[1].Input != "" {
		t.Errorf("hint-inputId: %+v", d.Actions)
	}
	open := Action{Kind: Open, Session: "s1", ChatID: o.ChatID, MessageID: "m1"}
	for _, args := range []string{d.Launch, d.Actions[1].Args} {
		if a, ok := parseActivation(args, ""); !ok || a != open {
			t.Errorf("open round-trip = %+v %v", a, ok)
		}
	}
	want := open
	want.Kind, want.Text = Reply, "hi there"
	if a, ok := parseActivation(d.Actions[0].Args, " hi there\n"); !ok || a != want {
		t.Errorf("reply round-trip = %+v %v", a, ok)
	}
}

// Without a reply (an announcement group, a notice) there is no input.
func TestToastXMLOpenOnly(t *testing.T) {
	d := parseToast(t, Options{Title: "T", Body: "B", ChatID: "1@g.us"})
	if len(d.Inputs) != 0 || len(d.Actions) != 1 || d.Actions[0].Content != "Open" || d.Image != nil {
		t.Fatalf("%+v", d)
	}
}

func TestToastXMLCall(t *testing.T) {
	// Reply is ignored for a call.
	d := parseToast(t, Options{Session: "s", Title: "Incoming voice call", Body: "Alice", ChatID: "1@s.whatsapp.net", CallID: "c1", Reply: true})
	if d.Duration != "long" || len(d.Inputs) != 0 || len(d.Actions) != 2 {
		t.Fatalf("%+v", d)
	}
	for i, k := range []Kind{AcceptCall, DeclineCall} {
		if a, ok := parseActivation(d.Actions[i].Args, ""); !ok || a.Kind != k || a.CallID != "c1" || a.Session != "s" {
			t.Errorf("%s round-trip = %+v %v", k, a, ok)
		}
	}
	if a, ok := parseActivation(d.Launch, ""); !ok || a.Kind != Open || a.ChatID != "1@s.whatsapp.net" {
		t.Errorf("launch = %+v %v", a, ok)
	}
}

// One answers a call and joins a voice chat.
func TestToastXMLCallButtons(t *testing.T) {
	for join, want := range map[bool]string{false: "Answer", true: "Join"} {
		d := parseToast(t, Options{Session: "s", Title: "t", Body: "b", ChatID: "1@g.us", CallID: "c1", Join: join})
		if len(d.Actions) != 2 || d.Actions[0].Content != want || d.Actions[1].Content != "Decline" {
			t.Errorf("%v: %+v", join, d.Actions)
		}
	}
	d := parseToast(t, Options{Session: "s", Title: "t", Body: "b", ChatID: "1@g.us", CallID: "c1", Take: "End call & answer"})
	if len(d.Actions) != 2 || d.Actions[0].Content != "End call & answer" {
		t.Errorf("%+v", d.Actions)
	}
}

// A voice chat that nobody rings us into can only be joined.
func TestToastXMLQuietCall(t *testing.T) {
	d := parseToast(t, Options{Session: "s", Title: "t", Body: "b", ChatID: "1@g.us", CallID: "c1", Join: true, Quiet: true})
	if d.Duration != "" || len(d.Actions) != 1 || d.Actions[0].Content != "Join" {
		t.Fatalf("%+v", d)
	}
	if a, ok := parseActivation(d.Actions[0].Args, ""); !ok || a.Kind != JoinCall || a.CallID != "c1" || a.ChatID != "1@g.us" {
		t.Errorf("%+v %v", a, ok)
	}
	if d := parseToast(t, Options{Title: "t", Body: "b", ChatID: "1@g.us", Quiet: true}); len(d.Actions) != 1 || d.Actions[0].Content != "Open" {
		t.Errorf("not to be joined here: %+v", d.Actions)
	}
}

func TestToastXMLHostileText(t *testing.T) {
	const jid = `x&y=1"'<>@s.whatsapp.net`
	for _, text := range []string{
		`]]><toast evil="1">`, "\x00\x01bad\x02", "\"@\n$(calc)`\n@\"", "😀 $(calc)", "\xff\xfe", "&#x41; &amp;",
		strings.Repeat("😀", 184), // all a notification's title and body can hold
	} {
		d := parseToast(t, Options{Title: text, Body: text, AvatarPath: "C:\\" + text, ChatID: jid, Reply: true})
		if len(d.Text) != 2 || len(d.Actions) != 2 {
			t.Fatalf("%q changed the document: %+v", text, d)
		}
		if a, ok := parseActivation(d.Actions[1].Args, ""); !ok || a.ChatID != jid {
			t.Errorf("hostile JID round-trip = %+v %v", a, ok)
		}
	}
	if d := parseToast(t, Options{Body: "😀 $(calc) &amp;"}); d.Text[1] != "😀 $(calc) &amp;" {
		t.Errorf("body = %q", d.Text[1])
	}
}

func TestParseActivation(t *testing.T) {
	for _, c := range []struct {
		args, text string
		ok         bool
	}{
		{"action=open&chat=1%40s.whatsapp.net", "", true},
		{"action=reply&chat=1%40s.whatsapp.net", " hello ", true},
		{"action=reply&chat=1%40s.whatsapp.net", "   ", false}, // empty reply
		{"action=reply", "hi", false},                          // no chat
		{"action=open", "", false},                             // no chat
		{"action=call-answer&call=c1", "", true},
		{"action=call-reject&call=c1", "", true},
		{"action=call-join&call=c1", "", true},
		{"action=call-answer", "", false}, // no call
		{"action=call-join", "", false},
		{"action=nope&chat=1", "", false}, // unknown action
		{"", "", false},
		{"%zz", "", false}, // malformed query
	} {
		a, ok := parseActivation(c.args, c.text)
		if ok != c.ok {
			t.Errorf("parseActivation(%q) ok = %v, want %v", c.args, ok, c.ok)
			continue
		}
		if ok && a.Kind == Reply && a.Text != "hello" {
			t.Errorf("reply text = %q", a.Text)
		}
	}
}
