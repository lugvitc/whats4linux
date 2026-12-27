package fake

import (
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Scenario "m6" (polls, contact cards, calls, settings): the default
// fixtures plus a group with polls and contact cards, a direct chat to call,
// 20 shareable contacts and non-default settings. "m6-call" adds an
// incoming voice call from M6CallPeerID ringing at start, "m6-video-call" a
// video call.
const (
	M6GroupID    = "120363025550060001@g.us"     // Trip Planning: polls and contact cards
	M6CallPeerID = "919800060100@s.whatsapp.net" // Grandma: direct chat, caller in m6-call and m6-video-call

	M6MsgPollSingle  = "m6-poll-single"  // single choice, 4 voters, ours on option 2
	M6MsgPollMulti   = "m6-poll-multi"   // SelectableCount 0, 3 voters, not us
	M6MsgPollNoVotes = "m6-poll-novotes" // ours, no votes
	M6MsgContact     = "m6-contact"      // one card (with a WhatsApp JID)
	M6MsgContacts    = "m6-contacts"     // 3 cards, one with a WhatsApp JID
)

// M6 contacts and devices.
const (
	M6ShareableCount = 20
	M6OutputID       = "bluez_output.80_C3_BA_12_34_56.a2dp-sink" // selected output in m6
)

func addM6(f *fx) {
	addM6Group(f)
	grandma := person{M6CallPeerID, "Grandma \U0001F475"}
	f.chat(model.Chat{ID: M6CallPeerID, Name: grandma.name, Unread: 1}, []model.Message{
		f.msg("m6-c-01", me, 26*hour, "Happy birthday Grandma! \U0001F382"),
		f.msg("m6-c-02", grandma, 25*hour, "Thank you dear, call me when you are free ❤️"),
		f.msg("m6-c-03", grandma, 3*hour, "Are you coming on Sunday?"),
	})
	f.sc.x.shareable = m6Contacts()
	for _, c := range f.sc.x.shareable {
		if c.FullName != "" || c.PushName != "" {
			f.sc.x.names[c.JID] = c.DisplayName()
		}
	}
	f.sc.x.audio.OutputID = M6OutputID
	s := model.DefaultSettings()
	s.Theme = "light"
	s.FontScale = 110
	s.ReadReceipts = false
	s.BlockUnknown = true
	s.DisableLinkPreviews = true
	s.ShowPreviews = false
	s.IncomingSounds = false
	s.StartAtLogin = true
	s.MinimizeToTray = true
	s.SpellCheck = false
	s.EnterIsSend = false
	s.ThemeColors = model.ThemeColors{"Button": {"toggle bg": "#7a4fc9", "toggle dark bg": "#9b7be0"}}
	f.sc.x.settings = s
	f.sc.x.css = "/* custom stylesheet (fake m6) */\n"
}

func addM6Call(f *fx) {
	addM6(f)
	f.sc.x.ringing = M6CallPeerID
}

func addM6VideoCall(f *fx) {
	addM6Call(f)
	f.sc.x.ringingVideo = true
}

func addM6GroupCall(f *fx) {
	addM6(f)
	f.sc.x.ringingGroup = GroupChatID
	f.sc.x.ringing = f.sc.members[GroupChatID][1].JID // Dad
}

func addM6GroupVideoCall(f *fx) {
	addM6GroupCall(f)
	f.sc.x.ringingVideo = true
}

func addM6VoiceChat(f *fx) {
	addM6GroupCall(f)
	f.sc.x.ringingVoice = true
}

func addM6Group(f *fx) {
	g := M6GroupID
	neha := person{"919800060001@s.whatsapp.net", "Neha Gupta"}
	sara := person{"919800060002@s.whatsapp.net", "Sara López"}
	kenji := person{"919800060003@s.whatsapp.net", "Kenji Watanabe"}
	amira := person{"919800060004@s.whatsapp.net", "Amira Haddad"}

	poll := func(id string, p person, age time.Duration, q string, opts []string, n int, votes ...model.PollVote) model.Message {
		m := f.msg(id, p, age, "x")
		m.Kind, m.Text, m.Entities = model.KindPoll, q, nil
		for i := range votes {
			votes[i].FromMe = votes[i].VoterID == selfJID
			votes[i].At = m.At.Add(time.Duration(i+1) * 7 * time.Minute)
		}
		m.Poll = &model.Poll{Question: q, Options: opts, SelectableCount: n, Votes: votes}
		return m
	}
	places := []string{"Goa \U0001F3D6️", "Manali \U0001F3D4️", "Jaipur \U0001F3F0", "Kerala \U0001F334"}
	days := []string{"Fri 6th", "Sat 7th", "Sun 8th", "Mon 9th"}
	single := poll(M6MsgPollSingle, neha, 5*hour, "Where should we go in March?", places, 1,
		model.PollVote{VoterID: neha.jid, Options: []string{places[0]}},
		model.PollVote{VoterID: sara.jid, Options: []string{places[1]}},
		model.PollVote{VoterID: kenji.jid, Options: []string{places[0]}},
		model.PollVote{VoterID: selfJID, Options: []string{places[1]}},
	)
	multi := poll(M6MsgPollMulti, sara, 4*hour, "Which days work for you?", days, 0,
		model.PollVote{VoterID: sara.jid, Options: []string{days[0], days[1]}},
		model.PollVote{VoterID: kenji.jid, Options: []string{days[1], days[2]}},
		model.PollVote{VoterID: amira.jid, Options: []string{days[1]}},
	)
	none := poll(M6MsgPollNoVotes, me, 3*hour, "Budget per person?", []string{"Under ₹10k", "₹10–20k", "Over ₹20k"}, 1)
	none.Status = model.StatusDelivered

	card := func(id string, p person, age time.Duration, title string, cs ...model.SharedContact) model.Message {
		m := f.msg(id, p, age, "x")
		m.Kind, m.Text, m.Entities = model.KindContact, title, nil
		m.Contact = &model.ContactCard{DisplayName: title, Contacts: cs}
		return m
	}
	contact := card(M6MsgContact, kenji, 2*hour, "Ravi (Driver)",
		model.SharedContact{Name: "Ravi (Driver)", Phone: "+91 98450 12345", JID: "919845012345@s.whatsapp.net"})
	contacts := card(M6MsgContacts, amira, time.Hour, "3 contacts",
		model.SharedContact{Name: "Dr. Meera Nair", Phone: "+91 98201 11111"},
		model.SharedContact{Name: "Airport Taxi", Phone: "+91 22 5555 0199"},
		model.SharedContact{Name: "Kenji's brother", Phone: "+81 90 1234 5678", JID: "819012345678@s.whatsapp.net"},
	)

	f.group(model.Chat{ID: g, Name: "Trip Planning ✈️", Unread: 2}, model.GroupInfo{
		Topic: "March trip! Polls for everything \U0001F5F3️", OwnerJID: neha.jid, CreatedAt: f.at(20 * day),
	}, []model.Member{
		selfMember(true),
		{JID: neha.jid, Name: neha.name, Phone: phoneOf(neha.jid), IsAdmin: true, IsSuperAdmin: true},
		member(sara.jid, sara.name, false),
		member(kenji.jid, kenji.name, false),
		member(amira.jid, amira.name, false),
	}, []model.Message{
		f.msg("m6-g-01", neha, 6*hour, "Okay team, let's decide *everything* by poll this time \U0001F604"),
		single, multi, none, contact, contacts,
		f.msg("m6-g-02", sara, 20*mins, "Booked the train tickets \U0001F389"),
	})
}

// m6Contacts is the address book of m6: 20 contacts with emoji, Devanagari,
// Arabic, CJK and accented names, a business, a push-name-only contact and
// two without any name (shown by phone).
func m6Contacts() []model.Contact {
	names := []struct{ full, push string }{
		{"Aarohi Desai", ""}, {"Bilal Chaudhry", ""}, {"Café Aroma ☕", ""}, {"Dad \U0001F468", ""},
		{"Esha Kulkarni", ""}, {"फ़ातिमा शेख़", ""}, {"Gopal Iyer", ""}, {"हर्ष वर्धन", ""},
		{"Ingrid Olsen", ""}, {"جمال الدين", ""}, {"Kumar \U0001F3CF Cricket Club", ""}, {"", "Lina"},
		{"Mohammed Al-Farsi", ""}, {"Nguyễn Văn An", ""}, {"王小明", ""}, {"Priya \U0001F338", ""},
		{"Quentin Moreau", ""}, {"Riya", ""}, {"", ""}, {"", ""},
	}
	out := make([]model.Contact, len(names))
	for i, n := range names {
		jid := fmt.Sprintf("9198000602%02d@s.whatsapp.net", i)
		out[i] = model.Contact{JID: jid, Phone: phoneOf(jid), FullName: n.full, PushName: n.push, IsBusiness: i == 2}
	}
	return out
}
