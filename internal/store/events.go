package store

import (
	"database/sql"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

const calendarEventsDDL = `
CREATE TABLE IF NOT EXISTS calendar_events (
  chat_jid TEXT NOT NULL,
  id TEXT NOT NULL,
  host_jid TEXT NOT NULL DEFAULT '',
  host_name TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  location TEXT NOT NULL DEFAULT '',
  join_link TEXT NOT NULL DEFAULT '',
  is_call INTEGER NOT NULL DEFAULT 0,
  canceled INTEGER NOT NULL DEFAULT 0,
  start_at INTEGER NOT NULL DEFAULT 0,
  end_at INTEGER NOT NULL DEFAULT 0,
  invited INTEGER NOT NULL DEFAULT 0,
  going INTEGER NOT NULL DEFAULT 0,
  maybe INTEGER NOT NULL DEFAULT 0,
  self_rsvp INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (chat_jid, id)
) WITHOUT ROWID;`

const calendarEventRSVPsDDL = `
CREATE TABLE IF NOT EXISTS calendar_event_rsvps (
  chat_jid TEXT NOT NULL,
  event_id TEXT NOT NULL,
  sender_jid TEXT NOT NULL,
  rsvp INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (chat_jid, event_id, sender_jid)
) WITHOUT ROWID;`

var (
	eventsTableOnce    sync.Map // *Store -> bool
	eventsBackfillOnce sync.Map // *Store -> bool
)

func (s *Store) ensureEventsTable() error {
	if _, ok := eventsTableOnce.Load(s); ok {
		return nil
	}
	err := s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(calendarEventsDDL); err != nil {
			return err
		}
		_, err := tx.Exec(calendarEventRSVPsDDL)
		return err
	})
	if err == nil {
		eventsTableOnce.Store(s, true)
	}
	return err
}

// SaveEvent inserts or updates a WhatsApp calendar event.
func (s *Store) SaveEvent(ev model.CalendarEvent) error {
	if err := s.ensureEventsTable(); err != nil {
		return err
	}
	var startAt, endAt int64
	if !ev.StartAt.IsZero() {
		startAt = ev.StartAt.Unix()
	}
	if !ev.EndAt.IsZero() {
		endAt = ev.EndAt.Unix()
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`
			INSERT INTO calendar_events (
				chat_jid, id, host_jid, host_name, title, description, location,
				join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(chat_jid, id) DO UPDATE SET
				host_jid = excluded.host_jid,
				host_name = COALESCE(NULLIF(excluded.host_name, ''), calendar_events.host_name),
				title = excluded.title,
				description = excluded.description,
				location = excluded.location,
				join_link = excluded.join_link,
				is_call = excluded.is_call,
				canceled = excluded.canceled,
				start_at = excluded.start_at,
				end_at = excluded.end_at`,
			ev.ChatID, ev.ID, ev.HostJID, ev.HostName, ev.Title, ev.Description, ev.Location,
			ev.JoinLink, boolInt(ev.IsCall), boolInt(ev.Canceled), startAt, endAt,
			ev.Invited, ev.Going, ev.Maybe, int(ev.SelfRSVP),
		)
		return err
	})
}

// ListEvents returns all stored WhatsApp calendar events ordered newest first.
// On its first call for a store, it also backfills any previously synced events
// that older versions stored as plain text ("📅 ...").
func (s *Store) ListEvents() ([]model.CalendarEvent, error) {
	if err := s.ensureEventsTable(); err != nil {
		return nil, err
	}
	s.backfillLegacyEvents()
	rows, err := s.db.Query(`
		SELECT chat_jid, id, host_jid, host_name, title, description, location,
		       join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
		FROM calendar_events
		ORDER BY start_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.CalendarEvent
	for rows.Next() {
		var ev model.CalendarEvent
		var isCall, canceled int
		var startAt, endAt int64
		var selfRSVP int
		if err := rows.Scan(
			&ev.ChatID, &ev.ID, &ev.HostJID, &ev.HostName, &ev.Title, &ev.Description, &ev.Location,
			&ev.JoinLink, &isCall, &canceled, &startAt, &endAt,
			&ev.Invited, &ev.Going, &ev.Maybe, &selfRSVP,
		); err != nil {
			return nil, err
		}
		ev.IsCall = isCall != 0
		ev.Canceled = canceled != 0
		if startAt > 0 {
			ev.StartAt = time.Unix(startAt, 0)
		}
		if endAt > 0 {
			ev.EndAt = time.Unix(endAt, 0)
		}
		ev.SelfRSVP = model.EventRSVP(selfRSVP)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// backfillLegacyEvents recovers events synced by older versions of Whats4Linux
// (stored in messages as KindText starting with "📅 ") and inserts them into
// calendar_events with INSERT OR IGNORE so real EventMessage rows are never
// overwritten. Runs once per Store lifetime.
func (s *Store) backfillLegacyEvents() {
	if _, done := eventsBackfillOnce.Load(s); done {
		return
	}
	eventsBackfillOnce.Store(s, true)

	rows, err := s.db.Query(`
		SELECT chat_jid, id, sender_jid, from_me, ts, text
		FROM messages
		WHERE deleted = 0 AND kind = ? AND text LIKE '📅 %'`, int(model.KindText))
	if err != nil {
		return
	}
	var recovered []model.CalendarEvent
	for rows.Next() {
		var chatJID, id, senderJID, text string
		var fromMe int
		var ts int64
		if err := rows.Scan(&chatJID, &id, &senderJID, &fromMe, &ts, &text); err != nil {
			continue
		}
		ev, ok := parseLegacyEventText(chatJID, id, senderJID, fromMe != 0, time.Unix(ts, 0), text)
		if ok {
			recovered = append(recovered, ev)
		}
	}
	rows.Close()
	if len(recovered) == 0 {
		return
	}

	_ = s.write(func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(`
			INSERT OR IGNORE INTO calendar_events (
				chat_jid, id, host_jid, host_name, title, description, location,
				join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
			) VALUES (?, ?, ?, ?, ?, ?, ?, '', 0, ?, ?, 0, 0, ?, 0, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, ev := range recovered {
			var startAt int64
			if !ev.StartAt.IsZero() {
				startAt = ev.StartAt.Unix()
			}
			_, _ = stmt.Exec(
				ev.ChatID, ev.ID, ev.HostJID, ev.HostName, ev.Title, ev.Description, ev.Location,
				boolInt(ev.Canceled), startAt, ev.Going, int(ev.SelfRSVP),
			)
		}
		return nil
	})
}

func parseLegacyEventText(chatJID, id, senderJID string, fromMe bool, msgTime time.Time, text string) (model.CalendarEvent, bool) {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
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
		ID:       id,
		ChatID:   chatJID,
		HostJID:  senderJID,
		Title:    title,
		Canceled: canceled,
		StartAt:  msgTime,
	}
	if fromMe {
		ev.HostName = "You"
		ev.Going = 1
		ev.SelfRSVP = model.EventRSVPGoing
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
				ev.StartAt = candidate
				continue
			}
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

func scanCalendarEvent(sc interface{ Scan(dest ...any) error }) (model.CalendarEvent, error) {
	var ev model.CalendarEvent
	var isCall, canceled int
	var startAt, endAt int64
	var selfRSVP int
	if err := sc.Scan(
		&ev.ChatID, &ev.ID, &ev.HostJID, &ev.HostName, &ev.Title, &ev.Description, &ev.Location,
		&ev.JoinLink, &isCall, &canceled, &startAt, &endAt,
		&ev.Invited, &ev.Going, &ev.Maybe, &selfRSVP,
	); err != nil {
		return model.CalendarEvent{}, err
	}
	ev.IsCall = isCall != 0
	ev.Canceled = canceled != 0
	if startAt > 0 {
		ev.StartAt = time.Unix(startAt, 0)
	}
	if endAt > 0 {
		ev.EndAt = time.Unix(endAt, 0)
	}
	ev.SelfRSVP = model.EventRSVP(selfRSVP)
	return ev, nil
}

// Event returns a single stored calendar event by chat JID and message ID.
func (s *Store) Event(chatJID, id string) (model.CalendarEvent, error) {
	if err := s.ensureEventsTable(); err != nil {
		return model.CalendarEvent{}, err
	}
	row := s.db.QueryRow(`
		SELECT chat_jid, id, host_jid, host_name, title, description, location,
		       join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
		FROM calendar_events
		WHERE chat_jid = ? AND id = ?`, chatJID, id)
	ev, err := scanCalendarEvent(row)
	if err == sql.ErrNoRows {
		return model.CalendarEvent{}, ErrNotFound
	}
	return ev, err
}

// EventsFor returns all stored calendar events in chatJID whose IDs are in ids.
func (s *Store) EventsFor(chatJID string, ids []string) (map[string]model.CalendarEvent, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if err := s.ensureEventsTable(); err != nil {
		return nil, err
	}
	marks := strings.Repeat("?,", len(ids))
	marks = marks[:len(marks)-1]
	args := make([]any, 0, len(ids)+1)
	args = append(args, chatJID)
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.Query(`
		SELECT chat_jid, id, host_jid, host_name, title, description, location,
		       join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
		FROM calendar_events
		WHERE chat_jid = ? AND id IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]model.CalendarEvent, len(ids))
	for rows.Next() {
		ev, err := scanCalendarEvent(rows)
		if err != nil {
			return nil, err
		}
		out[ev.ID] = ev
	}
	return out, rows.Err()
}

// SetEventRSVP updates the user's RSVP on a stored event and adjusts the
// local going/maybe counts accordingly.
func (s *Store) SetEventRSVP(chatJID, id string, rsvp model.EventRSVP) (model.CalendarEvent, error) {
	if err := s.ensureEventsTable(); err != nil {
		return model.CalendarEvent{}, err
	}
	var out model.CalendarEvent
	err := s.write(func(tx *sql.Tx) error {
		row := tx.QueryRow(`
			SELECT chat_jid, id, host_jid, host_name, title, description, location,
			       join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
			FROM calendar_events
			WHERE chat_jid = ? AND id = ?`, chatJID, id)
		ev, err := scanCalendarEvent(row)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if ev.SelfRSVP == model.EventRSVPGoing && ev.Going > 0 {
			ev.Going--
		} else if ev.SelfRSVP == model.EventRSVPMaybe && ev.Maybe > 0 {
			ev.Maybe--
		}
		ev.SelfRSVP = rsvp
		if rsvp == model.EventRSVPGoing {
			ev.Going++
		} else if rsvp == model.EventRSVPMaybe {
			ev.Maybe++
		}
		if _, err := tx.Exec(`
			UPDATE calendar_events
			SET self_rsvp = ?, going = ?, maybe = ?
			WHERE chat_jid = ? AND id = ?`,
			int(ev.SelfRSVP), ev.Going, ev.Maybe, chatJID, id); err != nil {
			return err
		}
		out = ev
		return nil
	})
	return out, err
}

// ApplyEventSenderRSVP records one participant's RSVP and recomputes aggregate
// counts from all known participant responses. If senderJID matches selfJID,
// the event's self_rsvp is also updated. Returns ErrNotFound if the event is
// not stored.
func (s *Store) ApplyEventSenderRSVP(chatJID, id, senderJID string, rsvp model.EventRSVP, selfJID string) (model.CalendarEvent, error) {
	if err := s.ensureEventsTable(); err != nil {
		return model.CalendarEvent{}, err
	}
	senderJID = strings.TrimSpace(senderJID)
	selfJID = strings.TrimSpace(selfJID)
	var out model.CalendarEvent
	err := s.write(func(tx *sql.Tx) error {
		row := tx.QueryRow(`
			SELECT chat_jid, id, host_jid, host_name, title, description, location,
			       join_link, is_call, canceled, start_at, end_at, invited, going, maybe, self_rsvp
			FROM calendar_events
			WHERE chat_jid = ? AND id = ?`, chatJID, id)
		ev, err := scanCalendarEvent(row)
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if senderJID == "" {
			out = ev
			return nil
		}
		// Ensure self RSVP is represented in the per-sender table when known.
		if selfJID != "" {
			if _, err := tx.Exec(`
				INSERT INTO calendar_event_rsvps (chat_jid, event_id, sender_jid, rsvp, updated_at)
				VALUES (?, ?, ?, ?, ?)
				ON CONFLICT(chat_jid, event_id, sender_jid) DO NOTHING`,
				chatJID, id, selfJID, int(ev.SelfRSVP), time.Now().Unix()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`
			INSERT INTO calendar_event_rsvps (chat_jid, event_id, sender_jid, rsvp, updated_at)
			VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(chat_jid, event_id, sender_jid) DO UPDATE SET
				rsvp = excluded.rsvp,
				updated_at = excluded.updated_at`,
			chatJID, id, senderJID, int(rsvp), time.Now().Unix()); err != nil {
			return err
		}
		var going, maybe int
		if err := tx.QueryRow(`
			SELECT
				COALESCE(SUM(CASE WHEN rsvp = ? THEN 1 ELSE 0 END), 0),
				COALESCE(SUM(CASE WHEN rsvp = ? THEN 1 ELSE 0 END), 0)
			FROM calendar_event_rsvps
			WHERE chat_jid = ? AND event_id = ?`,
			int(model.EventRSVPGoing), int(model.EventRSVPMaybe), chatJID, id).Scan(&going, &maybe); err != nil {
			return err
		}
		if senderJID != "" && senderJID == selfJID {
			ev.SelfRSVP = rsvp
		}
		ev.Going = going
		ev.Maybe = maybe
		if _, err := tx.Exec(`
			UPDATE calendar_events
			SET self_rsvp = ?, going = ?, maybe = ?
			WHERE chat_jid = ? AND id = ?`,
			int(ev.SelfRSVP), ev.Going, ev.Maybe, chatJID, id); err != nil {
			return err
		}
		out = ev
		return nil
	})
	return out, err
}
