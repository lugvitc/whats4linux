// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// aboutSectionOf is the open panel's group description section.
func aboutSectionOf(u *ui) *groupAboutSection {
	if p := panelOf(u); p != nil {
		for _, s := range p.sections {
			if a, ok := s.(*groupAboutSection); ok {
				return a
			}
		}
	}
	return nil
}

// showTopic shows group details with topic in the open panel.
func showTopic(u *ui, topic string) *groupAboutSection {
	p := panelOf(u)
	g := *p.group
	g.Topic = topic
	p.applyGroup(g)
	return aboutSectionOf(u)
}

func TestTopicLinksClickable(t *testing.T) {
	setupChatInfo(t)
	var opened []string
	prev := openLinkFn
	openLinkFn = func(l string) { opened = append(opened, l) }
	t.Cleanup(func() { openLinkFn = prev })
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),
		uiStep{"links", func(u *ui) bool {
			s := showTopic(u, "Rules: https://example.com/rules?a=1&b=2 and www.example.org")
			links := uniqueLinks(s.spans)
			if len(links) != 2 {
				failf("links %v", links)
			}
			menu, ok := s.topic.ExtraMenu().(*gio.Menu)
			if !ok || menu == nil || menu.NItems() != 2 {
				failf("link menu %T", s.topic.ExtraMenu())
			}
			if !s.topic.ActivateAction(linkActionGroup+"."+linkAction, glib.NewVariantString(links[0])) {
				failf("open-link action missing")
			}
			if len(opened) != 1 || opened[0] != "https://example.com/rules?a=1&b=2" {
				failf("opened %v", opened)
			}
			// Enter opens the only link of a one-link description.
			s = showTopic(u, "Site: https://example.com")
			if keyLink(s.topic.Text(), s.spans, 0) != "https://example.com" {
				failf("Enter link")
			}
			// Without links the menu goes away.
			s = showTopic(u, "No links here")
			if s.topic.ExtraMenu() != nil || len(s.spans) != 0 {
				failf("menu kept")
			}
			return true
		}},
	)...)
}

func TestTopicMarkupPlain(t *testing.T) {
	setupChatInfo(t)
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepInfo(fake.M5GroupID),
		uiStep{"markup", func(u *ui) bool {
			s := showTopic(u, "  *Be kind* <b>no</b> &amp; _calm_ <span foreground=\"red\">x</span> javascript:alert(1)  ")
			want := "Be kind <b>no</b> &amp; calm <span foreground=\"red\">x</span> javascript:alert(1)"
			if s.topic.Text() != want || s.topic.UseMarkup() {
				failf("text %q markup %v", s.topic.Text(), s.topic.UseMarkup())
			}
			bold, italic := false, false
			for _, sp := range s.spans {
				bold = bold || sp.Bold
				italic = italic || sp.Italic
				if sp.Link != "" {
					failf("link in %q: %q", want, sp.Link)
				}
			}
			if !bold || !italic {
				failf("formatting lost: %+v", s.spans)
			}
			// Invalid UTF-8 is replaced, never handed to Pango.
			if s = showTopic(u, "bad \xff byte"); s.topic.Text() != "bad � byte" {
				failf("invalid UTF-8: %q", s.topic.Text())
			}
			// An empty description hides the label.
			if s = showTopic(u, "   "); s.topic.Visible() {
				failf("empty topic shown")
			}
			return true
		}},
	)...)
}
