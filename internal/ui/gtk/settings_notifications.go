package gtkui

// Settings → Notifications (React NotificationsSettingsScreen.tsx): the
// eight switches in React order, each sound that can be chosen after its
// switch. "Message notifications" is the global switch the tray also flips
// (MessageNotifications); the backend and T8 give the others their effect.

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func newSettingsNotifications(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-notifications")
	sc.build(col, settingsNotificationsRows(sc.Host))
	return col
}

func settingsNotificationsRows(*Host) []settingsRow {
	return []settingsRow{
		settingsToggleRow("message-notifications", i18n.T("Message notifications"), i18n.T("Show desktop notifications for incoming messages"),
			func(s model.Settings) bool { return s.MessageNotifications },
			func(s *model.Settings, on bool) { s.MessageNotifications = on }, settingsToggleOpts{}),
		settingsToggleRow("show-previews", i18n.T("Show previews"), "",
			func(s model.Settings) bool { return s.ShowPreviews },
			func(s *model.Settings, on bool) { s.ShowPreviews = on }, settingsToggleOpts{}),
		settingsToggleRow("reaction-notifications", i18n.T("Show reaction notifications"), "",
			func(s model.Settings) bool { return s.ShowReactionNotifications },
			func(s *model.Settings, on bool) { s.ShowReactionNotifications = on }, settingsToggleOpts{}),
		settingsToggleRow("status-reactions", i18n.T("Status reactions"), i18n.T("Show notifications when you get likes on a status"),
			func(s model.Settings) bool { return s.StatusReactions },
			func(s *model.Settings, on bool) { s.StatusReactions = on }, settingsToggleOpts{}),
		settingsToggleRow("call-notifications", i18n.T("Call notifications"), i18n.T("Show notifications for incoming calls"),
			func(s model.Settings) bool { return s.CallNotifications },
			func(s *model.Settings, on bool) { s.CallNotifications = on }, settingsToggleOpts{}),
		settingsToggleRow("incoming-calls", i18n.T("Incoming calls"), i18n.T("Play sounds for incoming calls"),
			func(s model.Settings) bool { return s.IncomingCallSounds },
			func(s *model.Settings, on bool) { s.IncomingCallSounds = on }, settingsToggleOpts{}),
		settingsSoundRow("incoming-call-ringtone", i18n.T("Call ringtone"), settingsSound{
			kind: soundRing, dir: "call", values: model.CallRingtones,
			labels: []string{i18n.T("Classic"), i18n.T("Telephone"), i18n.T("Telephone, quiet"), i18n.T("Telephone, low"),
				i18n.T("Telephone, loud"), i18n.T("Telephone booth"), i18n.T("Your own file")},
			fields: func(s *model.Settings) (name, file *string) { return &s.IncomingCallRingtone, &s.IncomingCallSoundFile },
		}),
		settingsToggleRow("incoming-sounds", i18n.T("Incoming sounds"), i18n.T("Play sounds for incoming messages"),
			func(s model.Settings) bool { return s.IncomingSounds },
			func(s *model.Settings, on bool) { s.IncomingSounds = on }, settingsToggleOpts{}),
		settingsSoundRow("incoming-message-sound", i18n.T("Message sound"), settingsSound{
			kind: soundIncoming, dir: "message", values: model.MessageSounds,
			labels: []string{i18n.T("Classic"), i18n.T("Soft"), i18n.T("Chime"), i18n.T("Confirmation"), i18n.T("Bong"),
				i18n.T("Your own file")},
			fields: func(s *model.Settings) (name, file *string) {
				return &s.IncomingMessageSound, &s.IncomingMessageSoundFile
			},
		}),
		settingsToggleRow("outgoing-sounds", i18n.T("Outgoing sounds"), i18n.T("Play sounds for outgoing messages"),
			func(s model.Settings) bool { return s.OutgoingSounds },
			func(s *model.Settings, on bool) { s.OutgoingSounds = on }, settingsToggleOpts{}),
	}
}
