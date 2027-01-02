package model

import (
	"errors"
	"strings"
	"testing"
)

const testCallToken = "AbCdEfGhIjKlMnOpQr_-12"

func TestParseCallLink(t *testing.T) {
	for raw, video := range map[string]bool{
		"https://call.whatsapp.com/voice/" + testCallToken: false,
		"https://call.whatsapp.com/video/" + testCallToken: true,
	} {
		l, err := ParseCallLink(raw)
		if err != nil || l.Token != testCallToken || l.Video != video {
			t.Fatalf("%s: %+v, %v", raw, l, err)
		}
		if l.URL() != raw {
			t.Fatalf("%s became %s", raw, l.URL())
		}
		if !ValidCallLink(raw) {
			t.Fatalf("%s is not valid", raw)
		}
	}
}

func TestParseCallLinkRefuses(t *testing.T) {
	good := "https://call.whatsapp.com/voice/" + testCallToken
	for name, raw := range map[string]string{
		"nothing":            "",
		"bare token":         testCallToken,
		"http":               strings.Replace(good, "https", "http", 1),
		"no scheme":          strings.TrimPrefix(good, "https://"),
		"another scheme":     strings.Replace(good, "https", "whatsapp", 1),
		"another host":       strings.Replace(good, "call.", "chat.", 1),
		"host with a suffix": strings.Replace(good, ".com", ".com.evil.example", 1),
		"host with a prefix": strings.Replace(good, "call.", "evilcall.", 1),
		"any char for a dot": strings.Replace(good, "call.w", "callxw", 1),
		"user info":          strings.Replace(good, "https://", "https://me:pw@", 1),
		"host as user info":  strings.Replace(good, ".com", ".com@evil.example", 1),
		"port":               strings.Replace(good, ".com", ".com:443", 1),
		"library's own path": strings.Replace(good, "voice", "audio", 1),
		"unknown path":       strings.Replace(good, "voice", "join", 1),
		"no path":            "https://call.whatsapp.com/",
		"no token":           "https://call.whatsapp.com/voice/",
		"deeper path":        good + "/x",
		"slash at the end":   good + "/",
		"up and down":        "https://call.whatsapp.com/x/../voice/" + testCallToken,
		"query":              good + "?a=b",
		"fragment":           good + "#a",
		"short token":        good[:len(good)-1],
		"long token":         good + "a",
		"very long token":    good + strings.Repeat("a", 1<<20),
		"escaped token":      "https://call.whatsapp.com/voice/%41bCdEfGhIjKlMnOpQr12",
		"letters of others":  "https://call.whatsapp.com/voice/ÄbCdEfGhIjKlMnOpQrSt12",
		"line break":         good + "\n",
		"hidden lines":       good + "#\r\nEND:VEVENT\r\nBEGIN:VEVENT",
		"empty fragment":     good + "#",
		"space before":       " " + good,
		"two lines":          "x\n" + good,
		"not UTF-8":          "https://call.whatsapp.com/voice/\xff" + testCallToken[1:],
	} {
		if l, err := ParseCallLink(raw); !errors.Is(err, ErrCallLinkInvalid) || l != (CallLink{}) {
			t.Errorf("%s: %+v, %v", name, l, err)
		}
		if ValidCallLink(raw) {
			t.Errorf("%s is valid", name)
		}
	}
}
