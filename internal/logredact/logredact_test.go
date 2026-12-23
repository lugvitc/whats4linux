package logredact

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestTextRemovesIDs(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"contact", "chat 919876543210@s.whatsapp.net: send: timeout", "chat [contact]: send: timeout"},
		{"legacy contact", "919876543210@c.us", "[contact]"},
		{"hidden contact", "status 3EB0A1@x from 123456789012345@lid", "status 3EB0A1@x from [contact]"},
		{"device", "919876543210:17@s.whatsapp.net", "[contact]"},
		{"agent and device", "919876543210.2:17@s.whatsapp.net", "[contact]"},
		{"hosted", "9876543210:99@hosted 9876543210@hosted.lid.", "[contact] [contact]."},
		{"bot", "13135550002@bot", "[contact]"},
		{"messenger", "123@msgr 456@interop", "[contact] [contact]"},
		{"group", "group 120363041234567890@g.us: denied", "group [group]: denied"},
		{"old group with its creator's number", "919876543210-1445512345@g.us", "[group]"},
		{"channel", "channel 120363041234567890@newsletter has no name", "channel [channel] has no name"},
		{"broadcast list", "1445512345@broadcast", "[broadcast]"},
		{"several with message IDs", "pin 1203@g.us/3EB0C7 (true): 9198@lid", "pin [group]/3EB0C7 (true): [contact]"},
		{"quoted", `no row for "919876543210@s.whatsapp.net"`, `no row for "[contact]"`},
		{"in a path", "/cache/avatars/919876543210@s.whatsapp.net.jpg", "/cache/avatars/[contact].jpg"},
		{"escaped", "x?jid=919876543210%40s.whatsapp.net&a=1", "x?jid=[contact]&a=1"},
		{"XML attribute", `<message from="919876543210@s.whatsapp.net" id="AC01"/>`, `<message from="[contact]" id="AC01"/>`},
		{"number alone", "no session for 919876543210:12", "no session for [number]:12"},
		{"number with +", "call +919876543210 failed", "call [number] failed"},
		{"signal address", "123456789012345_1:5", "[number]_1:5"},
		{"number at both ends", "9876543210 9876543211", "[number] [number]"},
		{"word before the ID", "chat:9876543210@lid", "chat:[contact]"},
		{"unknown server", "9876543210@example.org", "[number]@example.org"},
		{"capitals", "9876543210@S.WhatsApp.net", "[contact]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Text(c.in); got != c.want {
				t.Errorf("Text(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestTextKeepsTheRest(t *testing.T) {
	for _, s := range []string{
		"",
		"\n",
		"12:04:05.123 [Main/Client INFO] connected",
		"2026/12/23 15:23:17 media: 3 streams still open",
		"message 3EB0123456789012345678 and AC12345678901234567890",
		"story status@broadcast",
		"removed 12 files (123456789 bytes)",
		"github.com/diamondburned/gotk4/pkg@v0.4.1/gtk/v4/gtk.go:21474 +0x1d",
		"main.f(0xc000123456, 0x1234567890)",
		"mail to someone@lidl.example or a@botany.example",
		"dial 157.240.1.60:443: timeout",
		"@s.whatsapp.net",
		"überraschung äöü 日本語 \xff\xfe",
	} {
		if got := Text(s); got != s {
			t.Errorf("Text(%q) = %q, want it unchanged", s, got)
		}
	}
}

func TestTextLong(t *testing.T) {
	in := strings.Repeat("919876543210@s.whatsapp.net,", 5000)
	if got, want := Text(in), strings.Repeat("[contact],", 5000); got != want {
		t.Errorf("%d bytes became %d, want %d", len(in), len(got), len(want))
	}
	digits := strings.Repeat("9", 100_000)
	if got := Text(digits); got != "[number]" {
		t.Errorf("a run of digits became %d bytes", len(got))
	}
}

func TestWriter(t *testing.T) {
	var b bytes.Buffer
	l := log.New(NewWriter(&b), "", 0)
	l.Printf("chat %s: %v", "919876543210@s.whatsapp.net", errors.New("no route to 120363041234567890@g.us"))
	if got, want := b.String(), "chat [contact]: no route to [group]\n"; got != want {
		t.Errorf("logged %q, want %q", got, want)
	}
}

type brokenWriter struct{ err error }

func (w brokenWriter) Write([]byte) (int, error) { return 0, w.err }

func TestWriterResult(t *testing.T) {
	in := []byte("a 919876543210@s.whatsapp.net\n")
	keep := bytes.Clone(in)
	// The text written is shorter; a count below len(p) would be an error.
	if n, err := NewWriter(&bytes.Buffer{}).Write(in); n != len(in) || err != nil {
		t.Errorf("Write = %d, %v; want %d, nil", n, err, len(in))
	}
	if !bytes.Equal(in, keep) {
		t.Errorf("Write changed its argument to %q", in)
	}
	broken := errors.New("broken pipe")
	if n, err := NewWriter(brokenWriter{broken}).Write(in); n != 0 || !errors.Is(err, broken) {
		t.Errorf("Write to a broken writer = %d, %v", n, err)
	}
}
