package view

import (
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Section titles (msgids). Groups use the "by/to" forms, direct chats the
// short forms.
const (
	TitleReadBy      = "Read by"
	TitlePlayedBy    = "Played by"
	TitleDeliveredTo = "Delivered to"
	TitleSentTo      = "Sent to"
	TitleRead        = "Read"
	TitlePlayed      = "Played"
	TitleDelivered   = "Delivered"
	TitleSent        = "Sent"
)

// ReceiptSection is one list of the message info panel.
type ReceiptSection struct {
	Title string                  // msgid
	Rows  []model.RecipientStatus // newest first, then name
}

type receiptKind int

const (
	rkRead receiptKind = iota
	rkPlayed
	rkDelivered
	rkSent
)

var groupTitles = [...]string{TitleReadBy, TitlePlayedBy, TitleDeliveredTo, TitleSentTo}
var directTitles = [...]string{TitleRead, TitlePlayed, TitleDelivered, TitleSent}

// ReceiptSections builds the info panel lists; empty sections and pending
// or failed recipients are omitted.
//
// Groups (chat ID ends in "@g.us") list each recipient once, under the
// furthest state its status or times show (played > read > delivered >
// sent), as WhatsApp does: "Played by", "Read by", "Delivered to", "Sent
// to", in that order.
//
// Direct chats list their peer under every state it reached whose time is
// known (a reader whose delivered time is unknown is listed under read
// only), titled "Read", "Played", "Delivered" and "Sent".
func ReceiptSections(info model.MessageInfo) []ReceiptSection {
	group := strings.HasSuffix(info.ChatID, "@g.us")
	var rows [4][]model.RecipientStatus
	for _, r := range info.Recipients {
		if r.Status == model.StatusPending || r.Status == model.StatusFailed || r.Status == model.StatusUnconfirmed {
			continue
		}
		for _, k := range receiptKinds(r, group) {
			rows[k] = append(rows[k], r)
		}
	}
	titles, order := directTitles, [...]receiptKind{rkRead, rkPlayed, rkDelivered, rkSent}
	if group {
		titles, order = groupTitles, [...]receiptKind{rkPlayed, rkRead, rkDelivered, rkSent}
	}
	var out []ReceiptSection
	for _, k := range order {
		if len(rows[k]) == 0 {
			continue
		}
		sortRecipients(rows[k], k)
		out = append(out, ReceiptSection{Title: titles[k], Rows: rows[k]})
	}
	return out
}

// receiptKinds is the sections recipient r is listed under: the single
// furthest one in a group, every known one in a direct chat.
func receiptKinds(r model.RecipientStatus, group bool) []receiptKind {
	played := r.Status == model.StatusPlayed || !r.PlayedAt.IsZero()
	read := played || r.Status >= model.StatusRead || !r.ReadAt.IsZero()
	delivered := r.Status == model.StatusDelivered || !r.DeliveredAt.IsZero()
	if group {
		switch {
		case played:
			return []receiptKind{rkPlayed}
		case read:
			return []receiptKind{rkRead}
		case delivered:
			return []receiptKind{rkDelivered}
		}
		return []receiptKind{rkSent}
	}
	switch {
	case read:
		ks := []receiptKind{rkRead}
		if played {
			ks = append(ks, rkPlayed)
		}
		if !r.DeliveredAt.IsZero() {
			ks = append(ks, rkDelivered)
		}
		return ks
	case delivered:
		return []receiptKind{rkDelivered}
	}
	return []receiptKind{rkSent}
}

// RecipientTime is the time a recipient row shows in the section titled
// title (read, played or delivered time); zero when unknown or for "sent".
func RecipientTime(title string, r model.RecipientStatus) time.Time {
	switch title {
	case TitleReadBy, TitleRead:
		return r.ReadAt
	case TitlePlayedBy, TitlePlayed:
		return r.PlayedAt
	case TitleDeliveredTo, TitleDelivered:
		return r.DeliveredAt
	}
	return time.Time{}
}

func rowTime(k receiptKind, r model.RecipientStatus) time.Time {
	switch k {
	case rkRead:
		return r.ReadAt
	case rkPlayed:
		return r.PlayedAt
	case rkDelivered:
		return r.DeliveredAt
	}
	return time.Time{}
}

func sortRecipients(rs []model.RecipientStatus, k receiptKind) {
	sort.SliceStable(rs, func(i, j int) bool {
		ti, tj := rowTime(k, rs[i]), rowTime(k, rs[j])
		if ti.IsZero() != tj.IsZero() {
			return !ti.IsZero()
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		ni, nj := strings.ToLower(rs[i].Name), strings.ToLower(rs[j].Name)
		if ni != nj {
			return ni < nj
		}
		return rs[i].JID < rs[j].JID
	})
}

// ReceiptTime formats a receipt time: "Today 10:02 am", "Yesterday
// 10:02 am", a weekday within the last week, else "2/1/2006 10:02 am" (the
// time of day is Clock, the date Date). Zero reads "—".
func ReceiptTime(t, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	hm := Clock(t)
	switch d := daysAgo(t, now); {
	case d == 0:
		return "Today " + hm
	case d == 1:
		return "Yesterday " + hm
	case d > 1 && d < 7:
		return t.Weekday().String() + " " + hm
	}
	return Date(t) + " " + hm
}
