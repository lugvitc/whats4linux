package gtkui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
)

func init() {
	registerSystemRow(model.KindGroupNotice, func(h *Host, m model.Message) gtk.Widgetter {
		text := m.Text
		if text == "kept a message" || text == "stopped keeping a message" {
			who := "You"
			if !m.FromMe {
				who = pinNoticeName(m, h.Name)
				if who == "" {
					who = "Someone"
				}
			}
			text = who + " " + text
		}
		label := gtk.NewLabel(strings.TrimSpace(text))
		label.SetWrap(true)
		label.SetWrapMode(pango.WrapWordChar)
		label.SetJustify(gtk.JustifyCenter)
		return label
	})
}
