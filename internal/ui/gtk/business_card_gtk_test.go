// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// bizTestPart is the business card part of row w (nil before it was made).
func bizTestPart(w *timelineRow) *businessCardPart {
	if w.parts == nil || w.parts.slots[SlotBelowText] == nil {
		return nil
	}
	p, _ := w.parts.slots[SlotBelowText].parts[businessCardPartID].(*businessCardPart)
	return p
}

// bizTestShown reports whether the card of w is bound and visible.
func bizTestShown(w *timelineRow) bool {
	p := bizTestPart(w)
	return p != nil && p.bound && gtk.BaseWidget(p.Root()).Visible()
}

// bizTestChildren is the visible label texts under the actions box, in
// order (section titles and button labels).
func bizTestChildren(p *businessCardPart) []string { return pollTestLabels(p.actions) }

const bizTestChat = "919800070001@s.whatsapp.net"

func bizTestMsg(id string, c model.BusinessCard) model.Message {
	cc := c
	return model.Message{ID: id, ChatID: bizTestChat, SenderID: bizTestChat, Kind: model.KindText,
		Text: "Title\nBody", At: extT0, Status: model.StatusRead, Card: &cc}
}

var bizTestList = model.BusinessCard{Format: model.CardList, Footer: "Prices include tax", Actions: []model.CardAction{
	{Kind: model.ActionReply, Label: "Monthly", ID: "plan-monthly", Description: "Billed every month", Section: "Plans"},
	{Kind: model.ActionReply, Label: "Annual", ID: "plan-annual", Description: "Save 20%", Section: "Plans"},
	{Kind: model.ActionReply, Label: "Talk to sales", ID: "sales", Section: "Help"},
}}

var bizTestNative = model.BusinessCard{Format: model.CardInteractive, Footer: "Acme", Actions: []model.CardAction{
	{Kind: model.ActionReply, Label: "Talk to an agent", ID: "talk", Flow: model.FlowQuickReply},
	{Kind: model.ActionURL, Label: "Open shop", Value: "https://acme.example/shop"},
	{Kind: model.ActionCall, Label: "Call us", Value: "+1 555 0100"},
	{Kind: model.ActionCopy, Label: "Copy code", Value: "SAVE10"},
	{Kind: model.ActionUnsupported},
}}

// bizTestRow is a timeline row with the card part registered.
func bizTestRow(t *testing.T, c *Context) *timelineRow {
	t.Helper()
	testUI(t)
	isolateExtensions(t)
	registerBusinessCardExtensions()
	if c == nil {
		c = testRowContext()
	}
	return newTimelineRow(c)
}

func TestCardPartBindsOnlyWithCard(t *testing.T) {
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("c1", bizTestNative)), false)
	p := bizTestPart(w)
	if !bizTestShown(w) || !p.footer.Visible() || p.footer.Text() != "Acme" || len(p.rows) != 5 {
		t.Fatalf("card not shown: footer %q rows %d", p.footer.Text(), len(p.rows))
	}
	// The title is the text's bold first line: never a label of the card.
	if slices.Contains(pollTestLabels(p.Root()), "Title") {
		t.Fatal("card repeats the title")
	}
	// A plain message hides the part.
	w.bind(msgRow(model.Message{ID: "p", ChatID: bizTestChat, Kind: model.KindText, Text: "hi", At: extT0}), false)
	if bizTestShown(w) || p.bound || len(p.rows) != 0 || p.actions.FirstChild() != nil {
		t.Fatal("plain message shows a card")
	}
	// A deleted message never shows its card (also when the row binds it directly).
	del := bizTestMsg("d", bizTestNative)
	del.Deleted = true
	w.bind(msgRow(del), false)
	if bizTestShown(w) {
		t.Fatal("deleted message shows its card")
	}
	if p.Bind(BubbleBinding{Msg: del}) {
		t.Fatal("Bind accepted a deleted message")
	}
	kd := bizTestMsg("kd", bizTestNative)
	kd.Kind = model.KindDeleted
	if p.Bind(BubbleBinding{Msg: kd}) {
		t.Fatal("Bind accepted a KindDeleted message")
	}
	// A card with nothing to show (no footer, no action) is hidden.
	w.bind(msgRow(bizTestMsg("e", model.BusinessCard{Format: model.CardButtons})), false)
	if bizTestShown(w) {
		t.Fatal("empty card shown")
	}
	w.bind(msgRow(bizTestMsg("ws", model.BusinessCard{Format: model.CardButtons, Footer: " ‮\n "})), false)
	if bizTestShown(w) {
		t.Fatal("card with a blank footer only shown")
	}
	// Footer only: no actions box.
	w.bind(msgRow(bizTestMsg("f", model.BusinessCard{Format: model.CardButtons, Footer: "only"})), false)
	if !bizTestShown(w) || p.actions.Visible() || p.footer.Text() != "only" {
		t.Fatal("footer-only card")
	}
	// Actions only: no footer line.
	w.bind(msgRow(bizTestMsg("g", model.BusinessCard{Format: model.CardButtons,
		Actions: []model.CardAction{{Kind: model.ActionReply, Label: "Yes", ID: "y"}}})), false)
	if !bizTestShown(w) || p.footer.Visible() || !p.actions.Visible() {
		t.Fatal("actions-only card")
	}
}

func TestCardSectionsAndDescriptions(t *testing.T) {
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("l", bizTestList)), false)
	p := bizTestPart(w)
	want := []string{"Plans", "Monthly", "Billed every month", "Annual", "Save 20%", "Help", "Talk to sales"}
	if got := bizTestChildren(p); !slices.Equal(got, want) {
		t.Fatalf("list layout %q, want %q", got, want)
	}
	for _, r := range p.rows {
		if !r.btn.HasCSSClass("row") || !r.btn.HasCSSClass("reply") || r.label.XAlign() != 0 {
			t.Fatalf("list row %q not styled as a row", r.label.Text())
		}
	}
	if p.rows[2].desc.Visible() {
		t.Fatal("empty description shown")
	}
	// Buttons (no sections) are centred, without section titles.
	w.bind(msgRow(bizTestMsg("b", model.BusinessCard{Format: model.CardButtons, Actions: []model.CardAction{
		{Kind: model.ActionReply, Label: "Yes", ID: "y"}, {Kind: model.ActionReply, Label: "No", ID: "n"}}})), false)
	if got := bizTestChildren(p); !slices.Equal(got, []string{"Yes", "No"}) || p.rows[0].btn.HasCSSClass("row") || p.rows[0].label.XAlign() != 0.5 {
		t.Fatalf("buttons layout %q", got)
	}
}

func TestCardUnsupportedInsensitive(t *testing.T) {
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	u := p.rows[4]
	if u.btn.Sensitive() || u.label.Text() != "Not supported here" || u.desc.Text() != "Use WhatsApp on your phone" ||
		!u.btn.HasCSSClass("unsupported") || u.btn.TooltipText() != "Use WhatsApp on your phone" {
		t.Fatalf("unsupported row: sensitive %v label %q desc %q", u.btn.Sensitive(), u.label.Text(), u.desc.Text())
	}
	// Activating it anyway (a stale signal) does nothing.
	opened := bizTestOpener(t)
	p.activate(u)
	if len(*opened) != 0 {
		t.Fatal("unsupported action did something")
	}
	// Links, calls and codes work on any card.
	for _, r := range p.rows[1:4] {
		if !r.btn.Sensitive() {
			t.Fatalf("%q insensitive", r.label.Text())
		}
	}
}

// bizTestOpener records businessCardOpen calls for the test.
func bizTestOpener(t *testing.T) *[]string {
	t.Helper()
	var opened []string
	prev := businessCardOpen
	businessCardOpen = func(u string) { opened = append(opened, u) }
	t.Cleanup(func() { businessCardOpen = prev })
	return &opened
}

// bizTestClipboard records businessCardClipboard calls for the test.
func bizTestClipboard(t *testing.T) *[]string {
	t.Helper()
	var copied []string
	prev := businessCardClipboard
	businessCardClipboard = func(_ *gtk.Widget, s string) { copied = append(copied, s) }
	t.Cleanup(func() { businessCardClipboard = prev })
	return &copied
}

func TestCardURLUsesOpenGuard(t *testing.T) {
	opened := bizTestOpener(t)
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	p.rows[1].btn.Emit("clicked")
	if !slices.Equal(*opened, []string{"https://acme.example/shop"}) {
		t.Fatalf("opened %q", *opened)
	}
	if p.rows[1].btn.TooltipText() != "https://acme.example/shop" {
		t.Fatalf("tooltip %q", p.rows[1].btn.TooltipText())
	}
	// A card that skipped sanitizing still never opens other schemes.
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://", "tel:+1555", "https://u:p@acme.example/"} {
		w.bind(msgRow(bizTestMsg("bad", model.BusinessCard{Format: model.CardTemplate,
			Actions: []model.CardAction{{Kind: model.ActionURL, Label: "Go", Value: bad}}})), false)
		bizTestPart(w).rows[0].btn.Emit("clicked")
	}
	if len(*opened) != 1 {
		t.Fatalf("unsafe links opened: %q", *opened)
	}
	// An unbound part ignores a late click.
	p.Unbind()
	p.activate(&businessCardRow{action: bizTestNative.Actions[1]})
	if len(*opened) != 1 {
		t.Fatal("unbound part opened a link")
	}
}

func TestCardCopyCode(t *testing.T) {
	copied := bizTestClipboard(t)
	opened := bizTestOpener(t)
	var toasts []string
	c := testRowContext()
	c.Toast = func(s string) { toasts = append(toasts, s) }
	w := bizTestRow(t, c)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	p.rows[3].btn.Emit("clicked") // copy code
	p.rows[2].btn.Emit("clicked") // call: copies the number, never launches tel:
	if !slices.Equal(*copied, []string{"SAVE10", "+1 555 0100"}) || len(*opened) != 0 {
		t.Fatalf("copied %q opened %q", *copied, *opened)
	}
	if !slices.Equal(toasts, []string{"Code copied", "Number copied"}) {
		t.Fatalf("toasts %q", toasts)
	}
	// Unsanitized bad values copy nothing.
	w.bind(msgRow(bizTestMsg("bad", model.BusinessCard{Format: model.CardInteractive, Actions: []model.CardAction{
		{Kind: model.ActionCall, Label: "Call", Value: "+1; rm -rf"}, {Kind: model.ActionCopy, Label: "Copy"}}})), false)
	for _, r := range bizTestPart(w).rows {
		r.btn.Emit("clicked")
	}
	if len(*copied) != 2 || len(toasts) != 2 {
		t.Fatalf("bad values copied %q", *copied)
	}
}

// bizA11yCall is one businessCardA11y call.
type bizA11yCall struct{ label, desc string }

func TestCardA11yNames(t *testing.T) {
	var calls []bizA11yCall
	prev := businessCardA11y
	businessCardA11y = func(_ gtk.Widgetter, label, desc string) { calls = append(calls, bizA11yCall{label, desc}) }
	t.Cleanup(func() { businessCardA11y = prev })
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	w.bind(msgRow(bizTestMsg("l", bizTestList)), false)
	want := []bizA11yCall{
		{"Business message actions", ""},
		{"Reply: Talk to an agent", ""},
		{"Open link: Open shop (acme.example)", ""},
		{"Copy number: Call us (+1 555 0100)", ""},
		{"Copy code: Copy code", ""},
		{"Not supported here", "Use WhatsApp on your phone"},
		{"Reply: Monthly", "Billed every month · Plans"},
		{"Reply: Annual", "Save 20% · Plans"},
		{"Reply: Talk to sales", "Help"},
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("a11y\n got %q\nwant %q", calls, want)
	}
	// The real setter works on a real button (no seam).
	btn := gtk.NewButton()
	prev(btn, "Reply: Yes", "Plans")
	if !gtk.TestAccessibleHasProperty(btn, gtk.AccessiblePropertyLabel) || !gtk.TestAccessibleHasProperty(btn, gtk.AccessiblePropertyDescription) {
		t.Fatal("accessible label/description not set")
	}
	// Every action is a focusable button in the bubble's focus chain.
	p := bizTestPart(w)
	if p.root.AccessibleRole() != gtk.AccessibleRoleGroup {
		t.Fatalf("card role %v", p.root.AccessibleRole())
	}
	for _, r := range p.rows {
		if !r.btn.Focusable() || r.btn.AccessibleRole() != gtk.AccessibleRoleButton {
			t.Fatalf("%q not a focusable button", r.label.Text())
		}
	}
}

func TestCardRebindRecycledRow(t *testing.T) {
	w := bizTestRow(t, nil)
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	p := bizTestPart(w)
	h := p.h
	if !businessStateOf(h).parts[p] {
		t.Fatal("bound part not tracked")
	}
	w.bind(msgRow(bizTestMsg("l", bizTestList)), false)
	if bizTestPart(w) != p || len(p.rows) != 3 || p.footer.Text() != "Prices include tax" || p.msg.ID != "l" {
		t.Fatalf("recycled row shows %d rows, footer %q", len(p.rows), p.footer.Text())
	}
	if got := bizTestChildren(p); slices.Contains(got, "Open shop") {
		t.Fatalf("stale rows %q", got)
	}
	// A status of another message never shows on this card.
	businessStateOf(h).status[businessKey(bizTestChat, "n")] = businessStatus{text: "Sent: Talk to an agent"}
	p.render()
	if p.status.Visible() {
		t.Fatal("another card's status shown")
	}
	w.bind(msgRow(bizTestMsg("n", bizTestNative)), false)
	if !p.status.Visible() || p.status.Text() != "Sent: Talk to an agent" {
		t.Fatalf("own status %q", p.status.Text())
	}
	w.bind(msgRow(model.Message{ID: "x", ChatID: bizTestChat, Kind: model.KindText, Text: "x", At: extT0}), false)
	if businessStateOf(h).parts[p] || p.status.Visible() || p.footer.Text() != "" {
		t.Fatal("unbound part still tracked or showing")
	}
	p.render() // unbound: no-op
}

func TestCardNoMarkupInjection(t *testing.T) {
	w := bizTestRow(t, nil)
	evil := "<b>Pay</b> <a href=\"javascript:x\">now</a> &amp; ‮exe.txt"
	w.bind(msgRow(bizTestMsg("x", model.BusinessCard{Format: model.CardList, Footer: "<i>foot</i>\nline 2", Actions: []model.CardAction{
		{Kind: model.ActionReply, Label: evil, ID: "x", Description: "<span>d</span>", Section: "<u>S</u>"}}})), false)
	p := bizTestPart(w)
	r := p.rows[0]
	if r.label.UseMarkup() || p.footer.UseMarkup() || r.desc.UseMarkup() {
		t.Fatal("markup enabled on sender text")
	}
	if r.label.Text() != "<b>Pay</b> <a href=\"javascript:x\">now</a> &amp; exe.txt" {
		t.Fatalf("label %q", r.label.Text())
	}
	if p.footer.Text() != "<i>foot</i>\nline 2" || r.desc.Text() != "<span>d</span>" {
		t.Fatalf("footer %q desc %q", p.footer.Text(), r.desc.Text())
	}
	if got := bizTestChildren(p); len(got) == 0 || got[0] != "<u>S</u>" {
		t.Fatalf("section %q", got)
	}
	for _, s := range pollTestLabels(p.Root()) {
		if strings.ContainsRune(s, '‮') {
			t.Fatalf("bidi override shown: %q", s)
		}
	}
}

func TestBusinessCSSParses(t *testing.T) {
	testUI(t)
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	data, err := cssFS.ReadFile("css/business.css")
	if err != nil || !strings.Contains(css, string(data)) {
		t.Fatal("business.css not embedded")
	}
}
