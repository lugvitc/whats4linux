package backend

import (
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

// EventInviteMessage is a phone-managed invitation. Its event ID is not
// a message key and cannot be used for EventMessage edits or responses.
func calendarInvite(m model.Message, in *waE2E.EventInviteMessage) model.CalendarEvent {
	ev := model.CalendarEvent{
		ID: m.ID, ChatID: m.ChatID, CreatedAt: m.At, FromMe: m.FromMe,
		HostJID: m.SenderID, HostName: m.SenderName,
		Invite: true, InviteID: validUTF8(in.GetEventID()), InviteUpdatedUS: in.GetLastUpdatedTSUsec(),
		Title: strings.TrimSpace(validUTF8(in.GetEventTitle())), Description: validUTF8(in.GetCaption()),
		Location: validUTF8(in.GetLocationName()), JoinLink: validUTF8(in.GetCallLink()),
		Canceled: in.GetIsCanceled() || in.GetStatus() == waE2E.EventInviteMessage_CANCELED,
	}
	if ev.Title == "" {
		ev.Title = "Event"
	}
	if in.GetStartTime() > 0 {
		ev.StartAt = time.Unix(in.GetStartTime(), 0)
		if in.GetEndTime() > in.GetStartTime() {
			ev.EndAt = time.Unix(in.GetEndTime(), 0)
		}
	}
	switch in.GetStatus() {
	case waE2E.EventInviteMessage_SUSPENDED, waE2E.EventInviteMessage_DELETED,
		waE2E.EventInviteMessage_LEFT_EVENT, waE2E.EventInviteMessage_REMOVED_FROM_INVITE_LIST:
		ev.Unavailable = true
	}
	return ev
}

func applyInviteMetadata(ev *model.CalendarEvent, meta *waWeb.EventInviteAdditionalMetadata) {
	ev.InviteeUpdatedUS = meta.GetSelfInviteeLastUpdatedTSUsec()
	switch meta.GetSelfAccessStatus() {
	case waWeb.EventInviteAdditionalMetadata_LEFT_EVENT, waWeb.EventInviteAdditionalMetadata_REMOVED_FROM_INVITE_LIST,
		waWeb.EventInviteAdditionalMetadata_UNAVAILABLE:
		ev.Unavailable = true
	}
	switch meta.GetSelfRsvpStatus() {
	case waWeb.EventInviteAdditionalMetadata_GOING:
		ev.SelfRSVP = model.EventRSVPGoing
	case waWeb.EventInviteAdditionalMetadata_MAYBE:
		ev.SelfRSVP = model.EventRSVPMaybe
	case waWeb.EventInviteAdditionalMetadata_NOT_GOING:
		ev.SelfRSVP = model.EventRSVPDeclined
	}
}

// Invites carry the JPEG inline. The cover handle is opaque. Never fetch
// it as a URL, or keep the JPEG in the model after writing the thumbnail.
func (b *Backend) cacheInviteCover(c converted, ev *model.CalendarEvent) {
	thumb := c.content.GetEventInviteMessage().GetJPEGThumbnail()
	if len(thumb) == 0 || len(thumb) > 128<<10 || b.paths.thumbs == "" || validMessageID(ev.ID) != nil ||
		ev.Unavailable || c.msg.ViewOnce || c.raw != nil && c.raw.IsViewOnce {
		return
	}
	path := b.thumbCachePath(ev.ChatID, ev.ID)
	if err := writeFileAtomic(path, thumb); err != nil {
		b.log.Warnf("cache invite cover: %v", err)
		return
	}
	ev.CoverPath = path
}

func (b *Backend) restoreCalendar(c converted) bool {
	st := b.st()
	m := c.msg
	original, err := st.Message(m.ChatID, m.ID)
	if err != nil || original.Deleted || !sameAuthor(original, m, b.canon) {
		return false
	}
	changed, err := st.RestoreEvent(*c.event)
	if err != nil {
		b.warnIf(err, "restore event", m)
		return false
	}
	if !changed && !c.event.Invite && !c.event.Canceled {
		return false
	}
	ev, err := st.Event(m.ChatID, m.ID)
	if err != nil {
		return false
	}
	if !ev.PrimaryOnly() && !ev.Canceled && !c.event.Invite && c.event.Canceled {
		// A synced creation snapshot can already carry a cancellation.
		_, err = b.commitEventEdit(ev, c.content.GetEventMessage(), m.At)
		b.warnIf(err, "restore cancelled event", m)
		return err == nil
	}
	if ev.Invite && ev.InviteID == c.event.InviteID && ev.InviteUpdatedUS == c.event.InviteUpdatedUS {
		// A duplicate can supply a thumbnail missing from the local cache.
		if _, err := os.Stat(b.thumbCachePath(m.ChatID, m.ID)); os.IsNotExist(err) || changed {
			b.cacheInviteCover(c, &ev)
			changed = changed || ev.CoverPath != ""
		}
	}
	if changed {
		b.publishCalendar(ev)
		b.publishChatUpdate(ev.ChatID)
	}
	return changed
}

// Older builds discarded invite covers and end times. Ask the paired
// phone once per chat per session when the affected page is actually
// viewed. Never wait for the phone on the UI read path.
func (b *Backend) recoverInvites(chat string, msgs []model.Message, before *model.Cursor) {
	var anchor string
	if before != nil {
		anchor = before.ID
	}
	newest, oldest := -1, -1
	for i := len(msgs) - 1; i >= 0 && len(msgs)-i <= maxHistoryBatch; i-- {
		if ev := msgs[i].Event; ev == nil || !ev.Legacy {
			continue
		}
		if newest < 0 {
			if i+1 < len(msgs) {
				anchor = msgs[i+1].ID
			}
			if anchor == "" {
				continue
			}
			newest = i
		}
		oldest = i
	}
	if oldest < 0 || !connected(b.client()) || isChannelChat(chat) {
		return
	}
	type recoveryKey string
	once := sessionValue(b.cur(), recoveryKey(chat), func() *sync.Once { return &sync.Once{} })
	once.Do(func() {
		ctx, done, err := b.op(b.ctx)
		if err != nil {
			return
		}
		go func() {
			defer done()
			b.log.Infof("Requesting original event data from the primary phone")
			// Cover associations and edits can occupy slots between visible
			// messages. Leave a small allowance within the normal page cap.
			if err := b.requestHistory(ctx, chat, anchor, min(newest-oldest+1+4, maxHistoryBatch)); err != nil && ctx.Err() == nil {
				b.log.Warnf("recover event invites: %v", err)
			}
		}()
	})
}
