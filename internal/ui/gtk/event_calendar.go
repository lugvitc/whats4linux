package gtkui

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// RFC 5545 uses CRLF and folds long content lines at UTF-8 boundaries.
func eventCalendar(ev model.CalendarEvent, now time.Time) string {
	esc := strings.NewReplacer("\\", "\\\\", "\r", "", "\n", "\\n", ";", "\\;", ",", "\\,")
	var b strings.Builder
	line := func(v string) {
		v = strings.ToValidUTF8(v, "�")
		v = strings.NewReplacer("\r", "", "\n", "").Replace(v)
		limit := 75
		for len(v) > limit {
			n := limit
			for !utf8.RuneStart(v[n]) {
				n--
			}
			b.WriteString(v[:n])
			b.WriteString("\r\n ")
			v = v[n:]
			limit = 74
		}
		b.WriteString(v)
		b.WriteString("\r\n")
	}
	stamp := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	line("BEGIN:VCALENDAR")
	line("VERSION:2.0")
	line("PRODID:-//Whats4Linux//Events//EN")
	line("BEGIN:VEVENT")
	line(fmt.Sprintf("UID:%x@whats4linux", sha256.Sum256([]byte(eventKey(ev)))))
	line("DTSTAMP:" + stamp(now))
	line("DTSTART:" + stamp(ev.StartAt))
	if !ev.EndAt.IsZero() {
		line("DTEND:" + stamp(ev.EndAt))
	}
	line("SUMMARY:" + esc.Replace(ev.Title))
	line("DESCRIPTION:" + esc.Replace(ev.Description))
	line("LOCATION:" + esc.Replace(ev.Location))
	if model.ValidCallLink(ev.JoinLink) {
		line("URL:" + ev.JoinLink)
	}
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}

func exportEventICS(h *Host, ev model.CalendarEvent) {
	if ev.Canceled || ev.StartAt.IsZero() {
		return
	}
	ctx, post := ctxOf(h.Context()), h.Context().Post
	go func() {
		cache, err := os.UserCacheDir()
		dir := filepath.Join(cache, misc.APP_NAME, "events")
		if err == nil {
			err = os.MkdirAll(dir, 0700)
		}
		path := filepath.Join(dir, fmt.Sprintf("%x.ics", sha256.Sum256([]byte(eventKey(ev)))))
		if err == nil {
			err = os.WriteFile(path, []byte(eventCalendar(ev, time.Now())), 0600)
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				h.Toast(i18n.T("Couldn’t save calendar file"))
				return
			}
			launchFile(h.Window(), path, func(err error) {
				if err != nil && ctx.Err() == nil {
					h.Toast(i18n.T("Couldn’t open calendar file"))
				}
			})
		})
	}()
}
