package notify

import (
	"encoding/xml"
	"strings"
	"testing"
)

// wellFormed fails the test if s is not a well-formed XML document.
func wellFormed(t *testing.T, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() == "EOF" {
				return
			}
			t.Fatalf("not well-formed: %v\n%s", err, s)
		}
	}
}

// toastActions parses the <action> arguments of a toast document.
func toastActions(t *testing.T, s string) []string {
	t.Helper()
	var doc struct {
		Actions []struct {
			Arguments string `xml:"arguments,attr"`
		} `xml:"actions>action"`
	}
	if err := xml.Unmarshal([]byte(s), &doc); err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(doc.Actions))
	for i, a := range doc.Actions {
		out[i] = a.Arguments
	}
	return out
}

func TestXMLHelpers(t *testing.T) {
	if got := xmlAttribute(`a&b<c>"d" 'e'`); got != `a&amp;b&lt;c&gt;&quot;d&quot; &apos;e&apos;` {
		t.Errorf("xmlAttribute = %q", got)
	}
	// Characters XML cannot carry are dropped; tab/newline stay.
	if got := xmlAttribute("a\x00b\x01c\t\n"); got != "abc\t\n" {
		t.Errorf("xmlAttribute controls = %q", got)
	}
	if got := xmlCDATA("x]]>y"); got != "x]]]]><![CDATA[>y" {
		t.Errorf("xmlCDATA = %q", got)
	}
}

func TestToastXMLMessage(t *testing.T) {
	o := Options{
		Title: "Alice & Bob", Body: "see you at 7 <3",
		AvatarPath: `C:\Users\A&B\avatar.png`,
		ChatID:     "1@s.whatsapp.net", MessageID: "m1", Actions: true,
	}
	s := toastXML(o)
	wellFormed(t, s)
	for _, want := range []string{
		`hint-crop="circle"`,
		`src="C:\Users\A&amp;B\avatar.png"`,
		`<text><![CDATA[Alice & Bob]]></text>`,
		`<text><![CDATA[see you at 7 <3]]></text>`,
		`<input id="replyText" type="text"`,
		`<audio silent="true" />`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	acts := toastActions(t, s)
	if len(acts) != 2 {
		t.Fatalf("actions = %v", acts)
	}
	if a, ok := parseActivation(acts[0], ""); !ok || a.Kind != Open || a.ChatID != o.ChatID {
		t.Errorf("Open round-trip = %+v %v", a, ok)
	}
	if a, ok := parseActivation(acts[1], "hi there"); !ok || a.Kind != Reply || a.Text != "hi there" {
		t.Errorf("Reply round-trip = %+v %v", a, ok)
	}
}

func TestToastXMLCall(t *testing.T) {
	s := toastXML(Options{Title: "Incoming voice call", Body: "Alice", ChatID: "1@s.whatsapp.net", CallID: "c1"})
	wellFormed(t, s)
	for _, want := range []string{`duration="Long"`, `<audio silent="true" />`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, `type="text"`) {
		t.Error("a call toast carries a reply input")
	}
	acts := toastActions(t, s)
	if len(acts) != 2 {
		t.Fatalf("actions = %v", acts)
	}
	if a, ok := parseActivation(acts[0], ""); !ok || a.Kind != AcceptCall || a.CallID != "c1" {
		t.Errorf("Answer round-trip = %+v %v", a, ok)
	}
	if a, ok := parseActivation(acts[1], ""); !ok || a.Kind != DeclineCall || a.CallID != "c1" {
		t.Errorf("Decline round-trip = %+v %v", a, ok)
	}
}

func TestToastXMLHostileText(t *testing.T) {
	s := toastXML(Options{
		Title: "]]><toast evil=\"1\">", Body: "\x00\x01bad\x02", AvatarPath: "a\"b&c.png",
		ChatID: "x&y=1@s.whatsapp.net", Actions: true,
	})
	wellFormed(t, s)
	// The chat JID survives the attribute round-trip exactly.
	acts := toastActions(t, s)
	if a, ok := parseActivation(acts[0], ""); !ok || a.ChatID != "x&y=1@s.whatsapp.net" {
		t.Errorf("hostile JID round-trip = %+v %v", a, ok)
	}
}

func TestParseActivation(t *testing.T) {
	cases := []struct {
		args string
		text string
		ok   bool
	}{
		{"action=open&chat=1%40s.whatsapp.net", "", true},
		{"action=reply&chat=1%40s.whatsapp.net", " hello ", true},
		{"action=reply&chat=1%40s.whatsapp.net", "   ", false}, // empty reply
		{"action=reply", "hi", false},                          // no chat
		{"action=open", "", false},                             // no chat
		{"action=call-answer&call=c1", "", true},
		{"action=call-reject&call=c1", "", true},
		{"action=call-answer", "", false}, // no call
		{"action=nope&chat=1", "", false},  // unknown action
		{"", "", false},
		{"%zz", "", false}, // malformed query
	}
	for _, c := range cases {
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
