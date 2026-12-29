package gtkui

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func presenceLabel(ev model.Event, now time.Time) string {
	if ev.Online {
		return i18n.T("online")
	}
	if ev.At.Unix() <= 0 {
		return ""
	}
	at := ev.At.In(now.Location())
	switch {
	case view.SameDay(at, now):
		return i18n.Tf("last seen today at %s", view.Clock(at))
	case view.SameDay(at, now.AddDate(0, 0, -1)):
		return i18n.Tf("last seen yesterday at %s", view.Clock(at))
	default:
		return i18n.Tf("last seen %s at %s", view.Date(at), view.Clock(at))
	}
}

func (v *ChatView) idleSubtitle() string {
	if v.presence != "" {
		return v.presence
	}
	if v.channel.followers != "" {
		return v.channel.followers
	}
	return v.communityName
}

func (v *ChatView) refreshSubtitle() {
	if v.ctl.typing.Text(v.ctl.typerName, v.ctl.now()) == "" {
		v.setSubtitle(v.idleSubtitle())
	}
}

func (v *ChatView) clearPresence() {
	if v.presence != "" {
		v.presence = ""
		v.refreshSubtitle()
	}
}
