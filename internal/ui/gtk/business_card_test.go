package gtkui

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestBusinessCardText(t *testing.T) {
	for _, tc := range []struct {
		in        string
		multiline bool
		want      string
	}{
		{"  Plain  ", false, "Plain"},
		{"a\nb\tc\rd", false, "a b c d"},
		{"a\nb", true, "a\nb"},
		{"‮evil‬ ⁦x⁩‎‏؜", false, "evil x"},
		{"bell\x07 nul\x00", false, "bell nul"},
		{"bad \xff utf8", false, "bad � utf8"},
		{"👨‍👩‍👧 family", false, "👨‍👩‍👧 family"},           // joiners stay
		{"<b>bold</b> &amp;", false, "<b>bold</b> &amp;"}, // shown literally (no markup)
	} {
		if got := businessCardText(tc.in, tc.multiline); got != tc.want {
			t.Errorf("businessCardText(%q, %v) = %q, want %q", tc.in, tc.multiline, got, tc.want)
		}
	}
}

func TestBusinessActionTextFallbacks(t *testing.T) {
	for _, tc := range []struct {
		a    model.CardAction
		want string
	}{
		{model.CardAction{Kind: model.ActionReply, Label: " Yes "}, "Yes"},
		{model.CardAction{Kind: model.ActionUnsupported}, "Not supported here"},
		{model.CardAction{Kind: model.ActionUnsupported, Label: "‮"}, "Not supported here"},
		{model.CardAction{Kind: model.ActionURL}, "Open link"},
		{model.CardAction{Kind: model.ActionCall}, "Call"},
		{model.CardAction{Kind: model.ActionCopy}, "Copy code"},
	} {
		if got := businessActionText(tc.a); got != tc.want {
			t.Errorf("businessActionText(%+v) = %q, want %q", tc.a, got, tc.want)
		}
	}
}

func TestBusinessActionTooltip(t *testing.T) {
	if got := businessActionTooltip(model.CardAction{Kind: model.ActionURL, Value: "https://acme.example/shop"}); got != "https://acme.example/shop" {
		t.Errorf("url tooltip %q", got)
	}
	if got := businessActionTooltip(model.CardAction{Kind: model.ActionURL, Value: "https://acme.example/‮exe"}); got != "" {
		t.Errorf("unsafe url tooltip %q", got)
	}
	if got := businessActionTooltip(model.CardAction{Kind: model.ActionCall, Value: "+1 555 0100"}); got != "Copy +1 555 0100" {
		t.Errorf("call tooltip %q", got)
	}
	if got := businessActionTooltip(model.CardAction{Kind: model.ActionUnsupported}); got != "Use WhatsApp on your phone" {
		t.Errorf("unsupported tooltip %q", got)
	}
	for _, k := range []model.CardActionKind{model.ActionReply, model.ActionCopy} {
		if got := businessActionTooltip(model.CardAction{Kind: k, Value: "SAVE10"}); got != "" {
			t.Errorf("kind %d tooltip %q", k, got)
		}
	}
}

func TestBusinessActionA11y(t *testing.T) {
	for _, tc := range []struct {
		a           model.CardAction
		label, desc string
	}{
		{model.CardAction{Kind: model.ActionReply, Label: "Annual", Description: "Save 20%", Section: "Plans"}, "Reply: Annual", "Save 20% · Plans"},
		{model.CardAction{Kind: model.ActionURL, Label: "Shop", Value: "https://www.acme.example/x"}, "Open link: Shop (acme.example)", ""},
		{model.CardAction{Kind: model.ActionURL, Label: "Shop", Value: "https://‮acme/"}, "Open link: Shop", ""},
		{model.CardAction{Kind: model.ActionCall, Label: "Call us", Value: "+1 555 0100"}, "Copy number: Call us (+1 555 0100)", ""},
		{model.CardAction{Kind: model.ActionCopy, Label: "Copy", Value: "SAVE10"}, "Copy code: Copy", ""},
		{model.CardAction{Kind: model.ActionUnsupported}, "Not supported here", "Use WhatsApp on your phone"},
		{model.CardAction{Kind: model.ActionUnsupported, Label: "Share", Section: "More"}, "Share", "More · Use WhatsApp on your phone"},
	} {
		label, desc := businessActionA11y(tc.a)
		if label != tc.label || desc != tc.desc {
			t.Errorf("businessActionA11y(%+v) = %q, %q; want %q, %q", tc.a, label, desc, tc.label, tc.desc)
		}
	}
	// The code itself is never read out (it may be a secret).
	if label, desc := businessActionA11y(model.CardAction{Kind: model.ActionCopy, Label: "Get code", Value: "SECRET1"}); strings.Contains(label+desc, "SECRET1") {
		t.Fatalf("copy code spoken: %q %q", label, desc)
	}
}

func TestBusinessKey(t *testing.T) {
	if businessKey("a", "bc") == businessKey("ab", "c") {
		t.Fatal("keys collide")
	}
}
