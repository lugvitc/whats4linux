package gtkui

// Settings → Notifications (React NotificationsSettingsScreen.tsx): the
// eight switches in React order. "Message notifications" is the global
// switch the tray also flips (MessageNotifications); the backend and T8
// give the others their effect.

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func newSettingsNotifications(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-notifications")
	rows := []struct {
		title, desc string
		get         func(model.Settings) bool
		set         func(*model.Settings, bool)
	}{
		{i18n.T("Message notifications"), i18n.T("Show desktop notifications for incoming messages"),
			func(s model.Settings) bool { return s.MessageNotifications },
			func(s *model.Settings, on bool) { s.MessageNotifications = on }},
		{i18n.T("Show previews"), "",
			func(s model.Settings) bool { return s.ShowPreviews },
			func(s *model.Settings, on bool) { s.ShowPreviews = on }},
		{i18n.T("Show reaction notifications"), "",
			func(s model.Settings) bool { return s.ShowReactionNotifications },
			func(s *model.Settings, on bool) { s.ShowReactionNotifications = on }},
		{i18n.T("Status reactions"), i18n.T("Show notifications when you get likes on a status"),
			func(s model.Settings) bool { return s.StatusReactions },
			func(s *model.Settings, on bool) { s.StatusReactions = on }},
		{i18n.T("Call notifications"), i18n.T("Show notifications for incoming calls"),
			func(s model.Settings) bool { return s.CallNotifications },
			func(s *model.Settings, on bool) { s.CallNotifications = on }},
		{i18n.T("Incoming calls"), i18n.T("Play sounds for incoming calls"),
			func(s model.Settings) bool { return s.IncomingCallSounds },
			func(s *model.Settings, on bool) { s.IncomingCallSounds = on }},
		{i18n.T("Incoming sounds"), i18n.T("Play sounds for incoming messages"),
			func(s model.Settings) bool { return s.IncomingSounds },
			func(s *model.Settings, on bool) { s.IncomingSounds = on }},
		{i18n.T("Outgoing sounds"), i18n.T("Play sounds for outgoing messages"),
			func(s model.Settings) bool { return s.OutgoingSounds },
			func(s *model.Settings, on bool) { s.OutgoingSounds = on }},
	}
	for _, r := range rows {
		col.Append(sc.toggle(r.title, r.desc, r.get, r.set, settingsToggleOpts{}).Widget())
	}
	return col
}
