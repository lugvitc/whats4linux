package gtkui

// Settings → Chats (React ChatsSettingsScreen.tsx): the theme (three-way:
// the app follows the desktop by default), "Replace text with emojis"
// (applied by the composer, T8), "Enter is send" and experimental replies
// to selected text. Spell check is
// hidden: GTK 4 has no spell checker for a plain GtkTextView (gspell is
// GTK 3 only; libspelling needs GtkSourceView, which gotk4 does not
// bind).

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func newSettingsChats(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-chats")
	rows := settingsChatsRows(sc.Host)
	col.Append(newSettingsHeading(i18n.T("Display")))
	if len(rows) > 0 {
		sc.build(col, rows[:1])
	}
	col.Append(newSettingsHeading(i18n.T("Chat settings")))
	if len(rows) > 1 {
		sc.build(col, rows[1:])
	}
	return col
}

func settingsChatsRows(*Host) []settingsRow {
	labels := make([]string, len(view.ThemeModes))
	for i, m := range view.ThemeModes {
		labels[i] = view.ThemeModeLabel(m)
	}
	return []settingsRow{
		settingsDropdownRow("theme", i18n.T("Theme"), labels,
			func(s model.Settings) int { return slices.Index(view.ThemeModes, s.Theme) },
			func(s *model.Settings, i int) { s.Theme = view.ThemeModes[i] }),
		settingsToggleRow("emojis", i18n.T("Replace text with emojis"), i18n.T("Emoji will replace specific text as you type"),
			func(s model.Settings) bool { return s.ReplaceTextWithEmojis },
			func(s *model.Settings, on bool) { s.ReplaceTextWithEmojis = on }, settingsToggleOpts{}),
		settingsToggleRow("enter-is-send", i18n.T("Enter is send"), i18n.T("Pressing Enter will send the message instead of creating a new line"),
			func(s model.Settings) bool { return s.EnterIsSend },
			func(s *model.Settings, on bool) { s.EnterIsSend = on }, settingsToggleOpts{}),
		settingsToggleRow("reply-to-selection", i18n.T("Reply to selection (experimental)"),
			i18n.T("Select text in a message or caption and right-click to quote it. Some clients may show the full message."),
			func(s model.Settings) bool { return s.ReplyToSelection },
			func(s *model.Settings, on bool) { s.ReplyToSelection = on }, settingsToggleOpts{}),
	}
}
