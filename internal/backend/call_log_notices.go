package backend

import (
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func callDuration(secs int64) string {
	if secs == 1 {
		return "1 second"
	}
	if secs < 60 {
		return fmt.Sprintf("%d seconds", secs)
	}
	if secs < 120 {
		return "1 minute"
	}
	if secs < 3600 {
		return fmt.Sprintf("%d minutes", secs/60)
	}
	hours := fmt.Sprintf("%d hours", secs/3600)
	if secs < 7200 {
		hours = "1 hour"
	}
	switch minutes := secs % 3600 / 60; minutes {
	case 0:
		return hours
	case 1:
		return hours + ", 1 minute"
	default:
		return fmt.Sprintf("%s, %d minutes", hours, minutes)
	}
}

func (b *Backend) callLogNotice(v *events.AppState) {
	r := v.GetCallLogAction().GetCallLogRecord()
	if r == nil || r.CallResult == nil || r.GetStartTime() <= 0 || r.GetCallType() != waSyncAction.CallLogRecord_REGULAR || r.GetIsCallLink() {
		return
	}
	chat := r.GetGroupJID()
	if chat == "" {
		if r.GetIsIncoming() {
			chat = r.GetCallCreatorJID()
		}
		if chat == "" || b.self().has(jidOrEmpty(chat)) {
			for _, p := range r.GetParticipants() {
				if j := jidOrEmpty(p.GetUserJID()); !j.IsEmpty() && !b.self().has(j) {
					chat = p.GetUserJID()
					break
				}
			}
		}
	}
	j, err := types.ParseJID(chat)
	if err != nil || j.IsEmpty() || (!isDirect(j) && j.Server != types.GroupServer) {
		return
	}
	chat = b.canon(j).String()
	stamp := r.GetStartTime()
	if stamp > 1e12 {
		stamp /= 1000
	}
	at := time.Unix(stamp, 0)
	if at.After(b.clock().Add(time.Hour)) || at.Before(time.Unix(946684800, 0)) {
		return
	}
	id := r.GetCallID()
	if id == "" {
		id = fmt.Sprintf("%d:%s", stamp, r.GetCallCreatorJID())
	}
	title := "Voice call"
	if r.GetIsVideo() {
		title = "Video call"
	}
	detail := "No answer"
	switch r.GetCallResult() {
	case waSyncAction.CallLogRecord_CONNECTED:
		secs := r.GetDuration()
		if secs > 0 {
			detail = callDuration(secs)
		} else {
			detail = "Connected"
		}
	case waSyncAction.CallLogRecord_ACCEPTEDELSEWHERE:
		detail = "Answered on another device"
	case waSyncAction.CallLogRecord_MISSED:
		if r.GetIsIncoming() {
			title = "Missed " + map[bool]string{true: "video call", false: "voice call"}[r.GetIsVideo()]
			detail = "Click to call back"
		}
	case waSyncAction.CallLogRecord_REJECTED:
		detail = "Declined"
	case waSyncAction.CallLogRecord_FAILED:
		detail = "Failed"
	}
	m := model.Message{ID: "call-log:" + id, ChatID: chat, At: at, Kind: model.KindCall,
		FromMe: !r.GetIsIncoming(), Status: model.StatusSent, Text: title + "\n" + detail}
	b.prepareChat(chat)
	seq, inserted, err := b.st().SaveMessageIfAbsent(m)
	if err != nil {
		b.log.Warnf("save call log %s/%s: %v", chat, m.ID, err)
		return
	}
	if !inserted {
		return
	}
	m.Seq = seq
	b.warnIf(b.touchChat(m, false), "touch call log", m)
	b.publish(model.Event{Type: model.EventNewMessage, ChatID: chat, Message: &m})
}
