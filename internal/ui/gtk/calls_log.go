package gtkui

import (
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type recentCall struct {
	jid, status string
	video       bool
	at          time.Time
	ids         []string
}

// Combine adjacent calls only when party, direction, result and local date match.
func recentCalls(history []model.CallRecord) []recentCall {
	var rows []recentCall
	for _, c := range history {
		if c.EndedAt.IsZero() {
			continue
		}
		jid := c.ChatJID
		if jid == "" {
			jid = c.PeerJID
		}
		if jid == "" {
			continue
		}
		status := "Incoming"
		if c.Direction == model.CallOutgoing {
			status = "Outgoing"
		} else if callMissed(c) {
			status = "Missed"
		}
		at := c.StartedAt.Local()
		if len(rows) > 0 {
			last := &rows[len(rows)-1]
			if last.jid == jid && last.status == status && last.video == c.Video && last.at.Year() == at.Year() && last.at.YearDay() == at.YearDay() {
				last.ids = append(last.ids, c.ID)
				continue
			}
		}
		rows = append(rows, recentCall{jid, status, c.Video, at, []string{c.ID}})
	}
	return rows
}

func callMissed(c model.CallRecord) bool {
	if strings.HasSuffix(c.Reason, "elsewhere") || c.Reason == "rejected" {
		return false // taken on the phone, or declined; older versions have that as missed
	}
	return c.State == "missed" || c.Reason == "missed" || c.Reason == "timeout" || c.Reason == "no_answer"
}

func callStamp(at, now time.Time) string {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(today):
		return view.Clock(at)
	case !at.Before(today.AddDate(0, 0, -1)):
		return i18n.T("Yesterday")
	case !at.Before(today.AddDate(0, 0, -6)):
		return at.Weekday().String()
	default:
		return view.Date(at)
	}
}

func dialJID(input string) string {
	raw := strings.TrimPrefix(strings.TrimSpace(input), "+")
	if strings.Contains(raw, "+") {
		return ""
	}
	digits := contactShareQueryDigits(raw)
	if len(digits) < 5 || len(digits) > 15 || digits[0] == '0' {
		return ""
	}
	return digits + "@s.whatsapp.net"
}
