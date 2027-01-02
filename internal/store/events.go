package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Additive tables keep the message schema compatible with older clients.
// Their lifetime follows the message, including LID merges, expiry and revoke.
const calendarDDL = `
CREATE TABLE IF NOT EXISTS calendar_items (
 chat_jid TEXT NOT NULL, id TEXT NOT NULL,
 host_name TEXT NOT NULL, title TEXT NOT NULL, description TEXT NOT NULL, location TEXT NOT NULL,
 join_link TEXT NOT NULL, is_call INTEGER NOT NULL, canceled INTEGER NOT NULL,
 start_at INTEGER NOT NULL, end_at INTEGER NOT NULL, invited INTEGER NOT NULL,
 going INTEGER NOT NULL, maybe INTEGER NOT NULL, self_rsvp INTEGER NOT NULL,
 extra_guests INTEGER NOT NULL, reminder INTEGER NOT NULL, reminder_offset INTEGER NOT NULL,
 edited_ms INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(chat_jid,id),
 FOREIGN KEY(chat_jid,id) REFERENCES messages(chat_jid,id) ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS calendar_start ON calendar_items(start_at DESC,id DESC);
CREATE TABLE IF NOT EXISTS calendar_invites (
 chat_jid TEXT NOT NULL, id TEXT NOT NULL, event_id TEXT NOT NULL,
 unavailable INTEGER NOT NULL, updated_us INTEGER NOT NULL, invitee_us INTEGER NOT NULL,
 PRIMARY KEY(chat_jid,id),
 FOREIGN KEY(chat_jid,id) REFERENCES calendar_items(chat_jid,id) ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS calendar_responses (
 chat_jid TEXT NOT NULL, event_id TEXT NOT NULL, sender_jid TEXT NOT NULL,
 rsvp INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
 PRIMARY KEY(chat_jid,event_id,sender_jid),
 FOREIGN KEY(chat_jid,event_id) REFERENCES calendar_items(chat_jid,id) ON DELETE CASCADE ON UPDATE CASCADE
) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS revoke_event AFTER UPDATE OF deleted ON messages
 WHEN NEW.deleted = 1 BEGIN
 DELETE FROM calendar_items WHERE chat_jid=NEW.chat_jid AND id=NEW.id;
END;
CREATE TABLE IF NOT EXISTS calendar_import (version INTEGER PRIMARY KEY);
`

func initCalendar(tx *sql.Tx) error {
	if _, err := tx.Exec(calendarDDL); err != nil {
		return err
	}
	// Upgrade databases written by the preview builds. Skip orphaned and
	// revoked events, and only remove the old tables in the same transaction.
	var old bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='calendar_events')").Scan(&old); err != nil || !old {
		return err
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO calendar_items
 SELECT e.chat_jid,e.id,e.host_name,e.title,e.description,e.location,e.join_link,e.is_call,e.canceled,
 e.start_at,e.end_at,e.invited,e.going,e.maybe,e.self_rsvp,0,0,0,0
 FROM calendar_events e JOIN messages m USING(chat_jid,id) WHERE m.deleted=0 AND m.kind=?;
 `, model.KindEvent)
	if err != nil {
		return err
	}
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='calendar_event_rsvps')").Scan(&old); err != nil {
		return err
	}
	if old {
		_, err = tx.Exec(`INSERT OR IGNORE INTO calendar_responses
 SELECT r.chat_jid,event_id,sender_jid,rsvp,updated_at*1000 FROM calendar_event_rsvps r
 JOIN calendar_items e ON e.chat_jid=r.chat_jid AND e.id=r.event_id;
 DROP TABLE calendar_event_rsvps;`)
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec("DROP TABLE calendar_events")
	return err
}

func eventUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// A duplicate history message must not replace newer edits or vote totals.
func saveEventTx(tx *sql.Tx, ev model.CalendarEvent) error {
	_, err := tx.Exec(`INSERT INTO calendar_items
 (chat_jid,id,host_name,title,description,location,join_link,is_call,canceled,start_at,end_at,
 invited,going,maybe,self_rsvp,extra_guests,reminder,reminder_offset)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(chat_jid,id) DO NOTHING`,
		ev.ChatID, ev.ID, ev.HostName, ev.Title, ev.Description, ev.Location, ev.JoinLink, ev.IsCall, ev.Canceled,
		eventUnix(ev.StartAt), eventUnix(ev.EndAt), ev.Invited, ev.Going, ev.Maybe, ev.SelfRSVP,
		ev.ExtraGuestsAllowed, ev.HasReminder, ev.ReminderOffsetSec)
	if err == nil && ev.Invite {
		_, err = tx.Exec("INSERT OR IGNORE INTO calendar_invites VALUES(?,?,?,?,?,?)",
			ev.ChatID, ev.ID, ev.InviteID, ev.Unavailable, ev.InviteUpdatedUS, ev.InviteeUpdatedUS)
	}
	return err
}

// The organizer and the invitee have independent revisions. Replays may
// carry only one change, including a cancellation without an event body.
func mergeInvite(old, in model.CalendarEvent) (model.CalendarEvent, bool) {
	if !old.Invite || !in.Invite || old.InviteID != in.InviteID {
		return old, false
	}
	out := old
	if in.InviteUpdatedUS > old.InviteUpdatedUS {
		out.InviteUpdatedUS = in.InviteUpdatedUS
		if !in.StartAt.IsZero() {
			out.Title, out.Description, out.Location, out.JoinLink = in.Title, in.Description, in.Location, in.JoinLink
			out.StartAt, out.EndAt = in.StartAt, in.EndAt
		}
	}
	if in.InviteUpdatedUS >= old.InviteUpdatedUS && in.Canceled {
		out.Canceled = true
	}
	if in.InviteeUpdatedUS > old.InviteeUpdatedUS {
		out.InviteeUpdatedUS = in.InviteeUpdatedUS
		out.SelfRSVP = in.SelfRSVP
		out.Unavailable = in.Unavailable
	} else if in.InviteeUpdatedUS == old.InviteeUpdatedUS {
		if old.SelfRSVP == model.EventRSVPNone {
			out.SelfRSVP = in.SelfRSVP
		}
		if in.InviteUpdatedUS >= old.InviteUpdatedUS && in.Unavailable {
			out.Unavailable = true
		}
	}
	return out, out != old
}

// RestoreEvent upgrades a previously synced text summary when the real
// event payload is replayed. Never replace an edit with the creation payload.
func (s *Store) RestoreEvent(ev model.CalendarEvent) (bool, error) {
	changed := false
	err := s.write(func(tx *sql.Tx) error {
		var kind model.MessageKind
		var text string
		err := tx.QueryRow("SELECT kind,text FROM messages WHERE chat_jid=? AND id=? AND deleted=0", ev.ChatID, ev.ID).Scan(&kind, &text)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		switch kind {
		case model.KindText:
			if !strings.HasPrefix(text, "📅 ") {
				return nil
			}
		case model.KindEvent:
			old, err := scanCalendarEvent(tx.QueryRow(eventByID, ev.ChatID, ev.ID))
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			if err == nil {
				var ok bool
				if ev, ok = mergeInvite(old, ev); !ok {
					return nil
				}
			}
		default:
			return nil
		}
		if _, err = tx.Exec("UPDATE messages SET kind=?,text=? WHERE chat_jid=? AND id=?", model.KindEvent, ev.Title, ev.ChatID, ev.ID); err != nil {
			return err
		}
		if err = replaceEntities(tx, ev.ChatID, ev.ID, ev.Title, nil); err != nil {
			return err
		}
		changed = true
		return upsertEventTx(tx, ev)
	})
	return changed && err == nil, err
}

// upsertEventTx inserts or updates calendar_items (and calendar_invites) in
// place so calendar_responses rows are not wiped by ON DELETE CASCADE.
func upsertEventTx(tx *sql.Tx, ev model.CalendarEvent) error {
	_, err := tx.Exec(`INSERT INTO calendar_items
 (chat_jid,id,host_name,title,description,location,join_link,is_call,canceled,start_at,end_at,
 invited,going,maybe,self_rsvp,extra_guests,reminder,reminder_offset)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(chat_jid,id) DO UPDATE SET
 host_name=excluded.host_name, title=excluded.title, description=excluded.description,
 location=excluded.location, join_link=excluded.join_link, is_call=excluded.is_call,
 canceled=excluded.canceled, start_at=excluded.start_at, end_at=excluded.end_at,
 invited=excluded.invited, going=excluded.going, maybe=excluded.maybe,
 self_rsvp=excluded.self_rsvp, extra_guests=excluded.extra_guests,
 reminder=excluded.reminder, reminder_offset=excluded.reminder_offset`,
		ev.ChatID, ev.ID, ev.HostName, ev.Title, ev.Description, ev.Location, ev.JoinLink, ev.IsCall, ev.Canceled,
		eventUnix(ev.StartAt), eventUnix(ev.EndAt), ev.Invited, ev.Going, ev.Maybe, ev.SelfRSVP,
		ev.ExtraGuestsAllowed, ev.HasReminder, ev.ReminderOffsetSec)
	if err == nil && ev.Invite {
		_, err = tx.Exec(`INSERT INTO calendar_invites
 (chat_jid,id,event_id,unavailable,updated_us,invitee_us) VALUES(?,?,?,?,?,?)
 ON CONFLICT(chat_jid,id) DO UPDATE SET
 event_id=excluded.event_id, unavailable=excluded.unavailable,
 updated_us=excluded.updated_us, invitee_us=excluded.invitee_us`,
			ev.ChatID, ev.ID, ev.InviteID, ev.Unavailable, ev.InviteUpdatedUS, ev.InviteeUpdatedUS)
	}
	return err
}

const eventSelect = `SELECT e.chat_jid,e.id,m.sender_jid,e.host_name,e.title,e.description,e.location,e.join_link,
 e.is_call,e.canceled,e.start_at,e.end_at,e.invited,e.going,e.maybe,e.self_rsvp,
 e.extra_guests,e.reminder,e.reminder_offset,m.from_me,m.ts,m.kind,COALESCE(c.name,''),i.id IS NOT NULL,
 COALESCE(i.event_id,''),COALESCE(i.unavailable,0),COALESCE(i.updated_us,0),COALESCE(i.invitee_us,0)
 FROM calendar_items e JOIN messages m USING(chat_jid,id)
 LEFT JOIN calendar_invites i USING(chat_jid,id)
 LEFT JOIN chats c ON c.jid=e.chat_jid WHERE m.deleted=0 `

func scanCalendarEvent(row interface{ Scan(...any) error }) (model.CalendarEvent, error) {
	var ev model.CalendarEvent
	var start, end, created int64
	var kind model.MessageKind
	err := row.Scan(&ev.ChatID, &ev.ID, &ev.HostJID, &ev.HostName, &ev.Title, &ev.Description, &ev.Location, &ev.JoinLink,
		&ev.IsCall, &ev.Canceled, &start, &end, &ev.Invited, &ev.Going, &ev.Maybe, &ev.SelfRSVP,
		&ev.ExtraGuestsAllowed, &ev.HasReminder, &ev.ReminderOffsetSec, &ev.FromMe, &created, &kind, &ev.ChatName,
		&ev.Invite, &ev.InviteID, &ev.Unavailable, &ev.InviteUpdatedUS, &ev.InviteeUpdatedUS)
	if errors.Is(err, sql.ErrNoRows) {
		return ev, ErrNotFound
	}
	if err != nil {
		return ev, err
	}
	ev.CreatedAt = time.Unix(created, 0)
	ev.Legacy = kind != model.KindEvent
	if start > 0 {
		ev.StartAt = time.Unix(start, 0)
	}
	if end > 0 {
		ev.EndAt = time.Unix(end, 0)
	}
	return ev, nil
}

const eventByID = eventSelect + " AND e.chat_jid=? AND e.id=?"

func (s *Store) Event(chat, id string) (model.CalendarEvent, error) {
	return scanCalendarEvent(s.db.QueryRow(eventByID, chat, id))
}

func (s *Store) EventsFor(chat string, ids []string) (map[string]model.CalendarEvent, error) {
	out := make(map[string]model.CalendarEvent, len(ids))
	for len(ids) > 0 {
		n := min(900, len(ids))
		args := make([]any, 1, n+1)
		args[0] = chat
		for _, id := range ids[:n] {
			args = append(args, id)
		}
		rows, err := s.db.Query(eventSelect+" AND e.chat_jid=? AND e.id IN (?"+strings.Repeat(",?", n-1)+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			ev, err := scanCalendarEvent(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			out[ev.ID] = ev
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

func (s *Store) ListEvents(ctx context.Context) ([]model.CalendarEvent, error) {
	if err := s.backfillLegacyEvents(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, eventSelect+" AND (m.from_me=0 OR m.status BETWEEN ? AND ?) ORDER BY e.start_at DESC,e.id DESC", model.StatusSent, model.StatusPlayed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []model.CalendarEvent
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, ev)
	}
	return result, rows.Err()
}

// The one-time text scan runs on a WAL reader, outside the message writer.
// Recheck each candidate during import in case it was deleted or upgraded.
func (s *Store) backfillLegacyEvents(ctx context.Context) error {
	var done bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM calendar_import WHERE version=1)").Scan(&done); err != nil || done {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT chat_jid,id,sender_jid,from_me,ts,text FROM messages
   WHERE kind=? AND deleted=0 AND text LIKE '📅 %'`, model.KindText)
	if err != nil {
		return err
	}
	defer rows.Close()
	var candidates []model.CalendarEvent
	for rows.Next() {
		var chat, id, sender, text string
		var me bool
		var ts int64
		if err := rows.Scan(&chat, &id, &sender, &me, &ts, &text); err != nil {
			return err
		}
		if ev, ok := parseLegacyEventText(chat, id, sender, me, time.Unix(ts, 0), text); ok {
			candidates = append(candidates, ev)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO calendar_import VALUES(1)")
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		for _, ev := range candidates {
			var exists bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages
     WHERE chat_jid=? AND id=? AND deleted=0 AND kind=? AND text LIKE '📅 %')`, ev.ChatID, ev.ID, model.KindText).Scan(&exists)
			if err != nil {
				return err
			}
			if exists {
				if err := saveEventTx(tx, ev); err != nil {
					return err
				}
			}
		}
		return ctx.Err()
	})
}

// ApplyEventEdit commits the message and event atomically. Delayed edits
// cannot restore a cancellation or undo a newer edit.
func (s *Store) ApplyEventEdit(ev model.CalendarEvent, at time.Time) error {
	if ev.PrimaryOnly() {
		return model.ErrNotAllowed
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE calendar_items SET title=?,description=?,location=?,join_link=?,is_call=?,
  canceled=?,start_at=?,end_at=?,extra_guests=?,reminder=?,reminder_offset=?,edited_ms=?
  WHERE chat_jid=? AND id=? AND canceled=0 AND edited_ms<=?`,
			ev.Title, ev.Description, ev.Location, ev.JoinLink, ev.IsCall, ev.Canceled, eventUnix(ev.StartAt), eventUnix(ev.EndAt),
			ev.ExtraGuestsAllowed, ev.HasReminder, ev.ReminderOffsetSec, at.UnixMilli(), ev.ChatID, ev.ID, at.UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = editMessageTx(tx, ev.ChatID, ev.ID, ev.Title, nil)
		return err
	})
}

// A response replaces only this sender's prior vote. Updating by delta
// avoids scanning the entire guest list for each change.
func (s *Store) ApplyEventSenderRSVP(chat, id, sender string, r model.EventRSVP, self string, at time.Time) (model.CalendarEvent, error) {
	return s.ApplyEventResponses(chat, id, self, []model.EventGuest{{JID: sender, Response: r, At: at}})
}

// ApplyEventResponses also imports a synced guest list in one transaction.
func (s *Store) ApplyEventResponses(chat, id, self string, responses []model.EventGuest) (model.CalendarEvent, error) {
	var ev model.CalendarEvent
	err := s.write(func(tx *sql.Tx) error {
		var err error
		ev, err = scanCalendarEvent(tx.QueryRow(eventByID, chat, id))
		if err != nil {
			return err
		}
		if ev.Canceled || ev.PrimaryOnly() {
			return model.ErrNotAllowed
		}
		changed := false
		for _, g := range responses {
			sender, r, at := g.JID, g.Response, g.At
			if sender == "" || r < model.EventRSVPNone || r > model.EventRSVPDeclined {
				return model.ErrInvalid
			}
			var old model.EventRSVP
			var prev int64
			err = tx.QueryRow("SELECT rsvp,updated_ms FROM calendar_responses WHERE chat_jid=? AND event_id=? AND sender_jid=?", chat, id, sender).Scan(&old, &prev)
			if errors.Is(err, sql.ErrNoRows) {
				if sender == self {
					old = ev.SelfRSVP
				}
				if sender == ev.HostJID && ev.Going > 0 {
					old = model.EventRSVPGoing
				}
			} else if err != nil {
				return err
			} else if prev > at.UnixMilli() || prev == at.UnixMilli() && old == r {
				continue
			}
			if _, err = tx.Exec(`INSERT INTO calendar_responses VALUES (?,?,?,?,?)
    ON CONFLICT(chat_jid,event_id,sender_jid) DO UPDATE SET rsvp=excluded.rsvp,updated_ms=excluded.updated_ms`, chat, id, sender, r, at.UnixMilli()); err != nil {
				return err
			}
			if sender == self {
				ev.SelfRSVP = r
			}
			ev.Going = max(0, ev.Going+boolInt(r == model.EventRSVPGoing)-boolInt(old == model.EventRSVPGoing))
			ev.Maybe = max(0, ev.Maybe+boolInt(r == model.EventRSVPMaybe)-boolInt(old == model.EventRSVPMaybe))
			changed = true
		}
		if !changed {
			return nil
		}
		_, err = tx.Exec("UPDATE calendar_items SET going=?,maybe=?,self_rsvp=? WHERE chat_jid=? AND id=?", ev.Going, ev.Maybe, ev.SelfRSVP, chat, id)
		return err
	})
	return ev, err
}

func (s *Store) EventGuests(ctx context.Context, chat, id string) ([]model.EventGuest, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT sender_jid,rsvp,updated_ms FROM calendar_responses WHERE chat_jid=? AND event_id=? ORDER BY updated_ms DESC,sender_jid", chat, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.EventGuest
	for rows.Next() {
		var g model.EventGuest
		var at int64
		if err := rows.Scan(&g.JID, &g.Response, &at); err != nil {
			return nil, err
		}
		g.At = time.UnixMilli(at)
		out = append(out, g)
	}
	return out, rows.Err()
}

// LegacyEvent recognizes only the multiline summary produced by older builds.
func LegacyEvent(m model.Message) (model.CalendarEvent, bool) {
	return parseLegacyEventText(m.ChatID, m.ID, m.SenderID, m.FromMe, m.At, m.Text)
}

func parseLegacyEventText(chatJID, id, senderJID string, fromMe bool, msgTime time.Time, text string) (model.CalendarEvent, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 {
		return model.CalendarEvent{}, false
	}
	head := strings.TrimSpace(lines[0])
	if !strings.HasPrefix(head, "📅 ") {
		return model.CalendarEvent{}, false
	}
	title := strings.TrimSpace(strings.TrimPrefix(head, "📅 "))
	canceled := false
	if strings.HasSuffix(title, " (canceled)") {
		canceled = true
		title = strings.TrimSpace(strings.TrimSuffix(title, " (canceled)"))
	}
	if title == "" {
		return model.CalendarEvent{}, false
	}

	ev := model.CalendarEvent{
		ID:        id,
		ChatID:    chatJID,
		HostJID:   senderJID,
		Title:     title,
		Canceled:  canceled,
		CreatedAt: msgTime, FromMe: fromMe, Legacy: true,
	}
	if fromMe {
		ev.HostName = "You"
		ev.Going = 1
		ev.SelfRSVP = model.EventRSVPGoing
	}

	if strings.TrimSpace(lines[1]) == "" {
		return model.CalendarEvent{}, false
	}
	var descLines []string
	for i := 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if i == 1 {
			if parsed, err := time.ParseInLocation("Mon, Jan 2 · 3:04 PM", line, time.Local); err == nil {
				year := msgTime.Year()
				candidate := time.Date(year, parsed.Month(), parsed.Day(), parsed.Hour(), parsed.Minute(), 0, 0, time.Local)
				// If the parsed month/day is far behind the message timestamp, it's for next year.
				if candidate.Before(msgTime.AddDate(0, -6, 0)) {
					candidate = candidate.AddDate(1, 0, 0)
				}
				if candidate.Format("Mon, Jan 2 · 3:04 PM") != line {
					return model.CalendarEvent{}, false
				}
				ev.StartAt = candidate
				continue
			}
			return model.CalendarEvent{}, false
		}
		if strings.HasPrefix(line, "📍 ") && ev.Location == "" {
			ev.Location = strings.TrimSpace(strings.TrimPrefix(line, "📍 "))
			continue
		}
		descLines = append(descLines, line)
	}
	ev.Description = strings.Join(descLines, "\n")
	return ev, true
}
