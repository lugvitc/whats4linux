package fake

import (
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Scenario "m3" (message features): the default fixtures plus a direct chat
// and a group, newest of the unpinned chats.
const (
	M3DirectID = "919800030001@s.whatsapp.net" // Nadia Rahman
	M3GroupID  = "120363025550030001@g.us"     // Project Phoenix, 6 members + us (admin)

	// M3DirectID
	M3MsgQuoteTarget  = "m3-quote-target"  // incoming text quoted by M3MsgReply
	M3MsgReply        = "m3-reply"         // our reply to M3MsgQuoteTarget (Quote set)
	M3MsgReplyMissing = "m3-reply-missing" // reply whose original is not stored: Quote.Missing with a snippet
	M3MsgLink         = "m3-link"          // text with a link preview and thumbnail
	M3MsgLinkNoThumb  = "m3-link-nothumb"  // our text with a link preview without thumbnail
	M3MsgOwnOld       = "m3-own-old"       // ours, 3 days old: Revoke → ErrExpired
	M3MsgOwnRecent    = "m3-own-recent"    // ours, 4 minutes old: revocable

	// M3GroupID
	M3MsgReacted     = "m3-reacted"      // 5 reactors, 3 emojis, one of them ours
	M3MsgReactedMany = "m3-reacted-many" // 20 reactors
	M3MsgPinnedA     = "m3-pinned-a"     // pinned by Kavya 22 h ago
	M3MsgPinnedB     = "m3-pinned-b"     // ours, pinned by us 2 h ago
	M3MsgReceipts    = "m3-receipts"     // ours: 6 recipients (2 read, 1 played, 2 delivered, 1 sent)

	// m3UnstoredID is the original of M3MsgReplyMissing (never stored).
	m3UnstoredID = "m3-unstored-0001"
)

// m3Member is a Project Phoenix member; m3Reactor is a former member who
// only appears as a reactor.
func m3Member(i int) string  { return fmt.Sprintf("9198000301%02d@s.whatsapp.net", i) }
func m3Reactor(i int) string { return fmt.Sprintf("9198000302%02d@s.whatsapp.net", i) }

var m3MemberNames = []string{"Kavya Iyer", "Marco Rossi", "Lucía Fernández", "Owen Brooks", "Fatima Zahra", "Hiroshi Tanaka"}

var m3ReactorNames = []string{
	"Aditi Rao", "Ben Carter", "Camila Souza", "Dmitri Volkov", "Emma Schulz", "Femi Adeyemi", "Gabriel Dubois",
	"Hana Novak", "Ibrahim Saleh", "Julia Nowak", "Kofi Mensah", "Leila Ahmadi", "Mateo García", "Nora Lind",
}

func addM3(f *fx) {
	addM3Direct(f)
	addM3Group(f)
}

func addM3Direct(f *fx) {
	nadia := person{M3DirectID, "Nadia Rahman"}
	target := f.msg(M3MsgQuoteTarget, nadia, 2*hour+50*mins, "Can you send me the *final* slides from Tuesday's meeting?")
	missing := f.msg(M3MsgReplyMissing, nadia, 2*hour, "Still on for this? The venue needs an answer by Friday")
	missing.ReplyToID, missing.ReplyToSender = m3UnstoredID, selfJID
	missing.Quote = &model.Quote{
		MessageID: m3UnstoredID, SenderID: selfJID, FromMe: true, Kind: model.KindText,
		Text: "Let's book the venue for the 20th before it fills up", Missing: true,
	}
	link := f.msg(M3MsgLink, nadia, 90*mins, "This is the venue I mentioned https://www.example.com/venues/harbour-loft")
	link.LinkPreview = &model.LinkPreview{
		URL:         "https://www.example.com/venues/harbour-loft",
		Title:       "Harbour Loft · Event space",
		Description: "A bright loft by the water for up to 80 guests. Catering, AV and a late licence included.",
	}
	link.LinkPreview.ThumbPath = f.png("m3-link-thumb", 300, 200, 31)
	noThumb := f.msg(M3MsgLinkNoThumb, me, 80*mins, "Docs are here: https://docs.example.org/guide/getting-started")
	noThumb.LinkPreview = &model.LinkPreview{
		URL:         "https://docs.example.org/guide/getting-started",
		Title:       "Getting started · Example Docs",
		Description: "Install, configure and run your first project in five minutes.",
	}
	recent := f.msg(M3MsgOwnRecent, me, 4*mins, "Running 5 minutes late, sorry! \U0001F3C3")
	recent.Status = model.StatusDelivered
	f.chat(model.Chat{ID: M3DirectID, Name: nadia.name, Unread: 0}, []model.Message{
		f.msg("m3-d-01", me, 3*day, "Hi Nadia! Draft agenda is in the shared folder"),
		f.msg(M3MsgOwnOld, me, 3*day-time.Minute, "Let me know if anything is missing \U0001F64F"),
		f.msg("m3-d-02", nadia, 3*hour, "Morning! Did you get a chance to look at the deck?"),
		f.msg("m3-d-03", me, 2*hour+55*mins, "Yes, a few comments on slide 4"),
		target,
		reply(f.msg(M3MsgReply, me, 2*hour+45*mins, "Sure, uploading them now \U0001F4CE"), target),
		missing,
		link,
		noThumb,
		recent,
	})
}

func addM3Group(f *fx) {
	ps := make([]person, len(m3MemberNames))
	members := []model.Member{selfMember(true)}
	for i, n := range m3MemberNames {
		ps[i] = person{m3Member(i), n}
		members = append(members, member(ps[i].jid, n, i == 0))
	}
	members[1].IsSuperAdmin = true // Kavya created the group
	for i, n := range m3ReactorNames {
		f.sc.x.names[m3Reactor(i)] = n
	}
	kavya, marco, lucia, owen, fatima := ps[0], ps[1], ps[2], ps[3], ps[4]

	reacted := f.msg(M3MsgReacted, lucia, 5*hour, "We signed the contract!!! \U0001F389")
	reacted.Reactions = reactions(
		model.Reaction{SenderID: kavya.jid, Emoji: "\U0001F389"},
		model.Reaction{SenderID: marco.jid, Emoji: "❤️"},
		model.Reaction{SenderID: selfJID, Emoji: "\U0001F389"},
		model.Reaction{SenderID: owen.jid, Emoji: "\U0001F44D"},
		model.Reaction{SenderID: fatima.jid, Emoji: "❤️"},
	)
	many := f.msg(M3MsgReactedMany, kavya, 4*hour, "Team dinner on Friday at 8, who's in? \U0001F35D")
	emojis := []string{"\U0001F44D", "❤️", "\U0001F602", "\U0001F64C", "\U0001F525", "\U0001F35D"}
	var rs []model.Reaction
	for i, p := range ps[1:] {
		rs = append(rs, model.Reaction{SenderID: p.jid, Emoji: emojis[i%len(emojis)]})
	}
	rs = append(rs, model.Reaction{SenderID: selfJID, Emoji: "\U0001F44D"})
	for i := range m3ReactorNames {
		rs = append(rs, model.Reaction{SenderID: m3Reactor(i), Emoji: emojis[(i*5+2)%len(emojis)]})
	}
	many.Reactions = reactions(rs...)

	pinnedA := f.msg(M3MsgPinnedA, kavya, 23*hour, "Launch date is *Friday the 18th*. Checklist: https://example.com/phoenix/checklist")
	pinnedB := f.msg(M3MsgPinnedB, me, 3*hour, "Reminder: demo rehearsal tomorrow at 10 in room 4B")
	welcome := f.msg("m3-g-01", kavya, 9*day, "Welcome to *Project Phoenix*, everyone \U0001F44B")
	receipts := f.msg(M3MsgReceipts, me, 30*mins, "Final build is up for testing, please try it before 6 pm")
	receipts.Status = model.StatusSent // aggregate: the slowest recipient

	f.group(model.Chat{ID: M3GroupID, Name: "Project Phoenix \U0001F525", Unread: 2}, model.GroupInfo{
		Topic:     "Launch coordination for Phoenix v2. Decisions go in the pinned checklist.",
		OwnerJID:  kavya.jid,
		CreatedAt: f.at(10 * day),
	}, members, []model.Message{
		welcome,
		pinnedA,
		f.msg("m3-g-02", marco, 22*hour, "Got it \U0001F44C"),
		reacted,
		many,
		pinnedB,
		reply(f.msg("m3-g-03", owen, 2*hour+50*mins, "Will there be coffee? ☕"), pinnedB),
		receipts,
		f.msg("m3-g-04", fatima, 12*mins, "On it \U0001F44D"),
		f.msg("m3-g-05", lucia, 10*mins, "@"+strings.TrimSuffix(kavya.jid, "@s.whatsapp.net")+" can you share the test accounts?"),
	})

	pinned := func(m model.Message, by string, age time.Duration) model.PinnedMessage {
		at := f.at(age)
		return model.PinnedMessage{MessageID: m.ID, SenderID: by, PinnedAt: at, ExpiresAt: at.Add(pinDuration), Kind: m.Kind, Text: m.Text, Entities: m.Entities}
	}
	f.sc.x.pins[M3GroupID] = []model.PinnedMessage{
		pinned(welcome, kavya.jid, 8*day), // expired: ListPinned leaves it out
		pinned(pinnedA, kavya.jid, 22*hour),
		pinned(pinnedB, selfJID, 2*hour),
	}

	sent := receipts.At
	rcpt := func(p person, st model.MessageStatus, d, r, pl time.Duration) model.RecipientStatus {
		rs := model.RecipientStatus{JID: p.jid, Name: p.name, Status: st}
		for _, x := range []struct {
			at *time.Time
			d  time.Duration
		}{{&rs.DeliveredAt, d}, {&rs.ReadAt, r}, {&rs.PlayedAt, pl}} {
			if x.d > 0 {
				*x.at = sent.Add(x.d)
			}
		}
		return rs
	}
	f.sc.x.receipts[msgKey{M3GroupID, M3MsgReceipts}] = []model.RecipientStatus{
		rcpt(kavya, model.StatusRead, time.Minute, 4*time.Minute, 0),
		rcpt(marco, model.StatusRead, 2*time.Minute, 9*time.Minute, 0),
		rcpt(lucia, model.StatusPlayed, time.Minute, 3*time.Minute, 5*time.Minute),
		rcpt(owen, model.StatusDelivered, 3*time.Minute, 0, 0),
		rcpt(fatima, model.StatusDelivered, 6*time.Minute, 0, 0),
		rcpt(ps[5], model.StatusSent, 0, 0, 0),
	}
}
