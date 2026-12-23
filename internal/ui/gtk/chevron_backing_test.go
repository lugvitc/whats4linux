package gtkui

import "testing"

func TestClassifySurface(t *testing.T) {
	box := func(classes ...string) surfaceNode { return surfaceNode{roleBox, classes} }
	text := func(classes ...string) surfaceNode { return surfaceNode{roleText, classes} }
	pic := func(classes ...string) surfaceNode { return surfaceNode{rolePicture, classes} }
	ctl := func(classes ...string) surfaceNode { return surfaceNode{roleControl, classes} }
	for _, tc := range []struct {
		name  string
		path  []surfaceNode // the widget at the point first
		kind  surfaceKind
		owner int
		class string
	}{
		{"nothing but the bubble", nil, surfaceBubble, -1, ""},
		{"message text", []surfaceNode{text("bubble-text"), box("bubble-body")}, surfaceBubble, -1, ""},
		{"body padding", []surfaceNode{box("bubble-body")}, surfaceBubble, -1, ""},
		{"sender name", []surfaceNode{text("bubble-sender")}, surfaceBubble, -1, ""},
		{"time", []surfaceNode{text("bubble-meta"), box("bubble-footer"), box("bubble-body")}, surfaceBubble, -1, ""},
		{"ticks", []surfaceNode{ctl("msg-ticks"), box("bubble-footer"), box("bubble-body")}, surfaceBubble, -1, ""},
		{"forwarded icon", []surfaceNode{ctl(), box("bubble-forwarded")}, surfaceOther, -1, ""},
		{"forwarded label", []surfaceNode{text(), box("bubble-forwarded")}, surfaceBubble, -1, ""},

		{"quote name", []surfaceNode{text("quote-name"), box("quote-body"), box("quote-box"), ctl("quote"), box("bubble-slot")}, surfaceCard, 3, chevronOverQuote},
		{"quote card itself", []surfaceNode{ctl("quote"), box("bubble-slot")}, surfaceCard, 0, chevronOverQuote},
		{"quote box", []surfaceNode{box("quote-box"), ctl("quote")}, surfaceCard, 1, chevronOverQuote},
		{"quote accent bar", []surfaceNode{ctl("quote-accent"), box("quote-box"), ctl("quote")}, surfaceOther, -1, ""},
		{"quote media icon", []surfaceNode{ctl("quote-snippet"), box(), box("quote-body"), box("quote-box"), ctl("quote")}, surfaceOther, -1, ""},
		{"quote thumbnail", []surfaceNode{pic("quote-thumb"), box("quote-box"), ctl("quote"), box("bubble-slot")}, surfaceArt, 0, chevronOverArt},
		{"quote in a photo bubble", []surfaceNode{text("quote-snippet"), box("quote-body"), box("quote-box"), ctl("quote")}, surfaceCard, 3, chevronOverQuote},

		{"link title", []surfaceNode{text("link-preview-title"), box("link-preview-body"), box(), ctl("link-preview"), box("bubble-slot")}, surfaceCard, 3, chevronOverLink},
		{"link card itself", []surfaceNode{ctl("link-preview")}, surfaceCard, 0, chevronOverLink},
		{"link poster", []surfaceNode{pic(), box(), box(), ctl("link-preview"), box("bubble-slot")}, surfaceArt, 0, chevronOverArt},
		{"link poster placeholder", []surfaceNode{box("link-preview-poster"), box(), box(), ctl("link-preview")}, surfaceCard, 3, chevronOverLink},

		{"photo", []surfaceNode{pic("media-picture"), box("media-frame"), box("bubble-slot")}, surfaceArt, 1, chevronOverArt},
		{"photo under its activator", []surfaceNode{ctl("media-activator"), box("media-frame"), box("bubble-slot")}, surfaceArt, 1, chevronOverArt},
		{"photo download corner", []surfaceNode{ctl(), ctl("media-download-corner"), box("media-frame")}, surfaceArt, 2, chevronOverArt},
		{"time over a photo", []surfaceNode{text("bubble-meta"), box("bubble-footer"), box("photo-meta"), box("media-frame")}, surfaceArt, 3, chevronOverArt},
		{"photo placeholder", []surfaceNode{box("media-placeholder"), box("media-frame")}, surfaceArt, 1, chevronOverArt},
		{"sticker", []surfaceNode{pic("media-picture"), box("media-frame", "media-sticker")}, surfaceArt, 1, chevronOverArt},
		{"video play button", []surfaceNode{ctl("video-play"), box("media-frame", "media-video")}, surfaceArt, 1, chevronOverArt},
		{"album tile", []surfaceNode{pic(), box("media-frame"), box(), box("media-frame")}, surfaceArt, 3, chevronOverArt},

		{"document card", []surfaceNode{box("doc-card"), box("bubble-slot")}, surfaceOther, -1, ""},
		{"document name", []surfaceNode{text("doc-name"), box(), box("doc-card")}, surfaceOther, -1, ""},
		{"document download", []surfaceNode{ctl(), ctl("doc-button"), box("doc-action"), box("doc-card")}, surfaceOther, -1, ""},

		{"audio file card", []surfaceNode{box("audio-player")}, surfaceOther, -1, ""},
		{"audio file time", []surfaceNode{text("audio-time"), box(), box(), box("audio-player")}, surfaceOther, -1, ""},
		{"voice note surface", []surfaceNode{box("audio-player", "voice")}, surfaceBubble, -1, ""},
		{"voice note time", []surfaceNode{text("audio-time"), box(), box(), box("audio-player", "voice")}, surfaceBubble, -1, ""},
		{"voice note seek bar", []surfaceNode{ctl("audio-seek"), box(), box("audio-player", "voice")}, surfaceOther, -1, ""},
		{"voice note avatar picture", []surfaceNode{pic(), box("sender-avatar"), box(), box("audio-player", "voice")}, surfaceOther, -1, ""},
		{"voice note avatar", []surfaceNode{box("sender-avatar"), box(), box("audio-player", "voice")}, surfaceOther, -1, ""},
		{"voice note mic", []surfaceNode{ctl("voice-mic"), box(), box("audio-player", "voice")}, surfaceOther, -1, ""},

		{"a button on the bubble", []surfaceNode{ctl(), box()}, surfaceOther, -1, ""},
		{"a label in a button on the bubble", []surfaceNode{text(), ctl(), box()}, surfaceOther, -1, ""},
		{"a control inside a text card", []surfaceNode{text(), ctl(), box("quote-box"), ctl("quote")}, surfaceOther, -1, ""},
		{"a picture in another card", []surfaceNode{pic(), box("contact-card")}, surfaceArt, 0, chevronOverArt},
	} {
		kind, owner, class := classifySurface(tc.path)
		if kind != tc.kind || owner != tc.owner || class != tc.class {
			t.Errorf("%s: got kind %d owner %d class %q, want %d %d %q", tc.name, kind, owner, class, tc.kind, tc.owner, tc.class)
		}
	}
}

// TestChevronBackingClassesExclusive: the names used by the CSS are the
// ones syncBacking toggles.
func TestChevronBackingClassesExclusive(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range chevronBackingClasses {
		if c == "" || c == chevronCardHover || seen[c] {
			t.Fatalf("backing class %q", c)
		}
		seen[c] = true
	}
	for _, c := range textCardClasses {
		if !seen[c] {
			t.Fatalf("card class %q is not a backing class", c)
		}
	}
	if !seen[chevronOverArt] || !seen[chevronBare] {
		t.Fatal("over-art or bare missing")
	}
}
