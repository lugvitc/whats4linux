package view

import (
	"net/url"
	"strings"
)

// maxLinkLen bounds a URL handed to the desktop's URI launcher.
const maxLinkLen = 8192

// OpenableLink returns link as a URI safe to hand to the desktop launcher:
// only absolute http and https URLs with a host qualify (no file:, no
// custom schemes, no control characters).
func OpenableLink(link string) (string, bool) {
	if link == "" || len(link) > maxLinkLen || strings.ContainsFunc(link, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", false
	}
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.String(), true
	}
	return "", false
}
