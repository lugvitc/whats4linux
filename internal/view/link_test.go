package view

import (
	"strings"
	"testing"
)

func TestOpenableLink(t *testing.T) {
	ok := map[string]string{
		"https://example.com":      "https://example.com",
		"http://x.io/a?b=c#d":      "http://x.io/a?b=c#d",
		"HTTPS://Example.com/Path": "https://Example.com/Path",
		"https://example.com/ü":    "https://example.com/%C3%BC",
		"https://[::1]:8080/":      "https://[::1]:8080/",
	}
	for in, want := range ok {
		if got, good := OpenableLink(in); !good || got != want {
			t.Errorf("OpenableLink(%q) = %q, %v; want %q", in, got, good, want)
		}
	}
	bad := []string{
		"", "example.com", "file:///etc/passwd", "javascript:alert(1)", "ftp://x.io",
		"https://", "mailto:a@b.c", "https://user:pw@x.io", "https://x.io/\nfoo", "https://x.io/\x7f",
		"https://x.io/%zz", "https://" + strings.Repeat("a", maxLinkLen), "//x.io/path",
	}
	for _, in := range bad {
		if got, good := OpenableLink(in); good {
			t.Errorf("OpenableLink(%q) = %q accepted", in, got)
		}
	}
}
