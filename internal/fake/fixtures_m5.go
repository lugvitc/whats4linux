package fake

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Scenario "m5" (info, groups, communities, channels, status): the default
// fixtures plus the chats below.
const (
	// M5GroupID has 14 members (owner, 2 admins, us as admin, 1 without a
	// name), a topic, a 7-day disappearing timer and gallery content:
	// 12 media (10 images, a video, a GIF), 5 links, 4 documents.
	M5GroupID = "120363025550050001@g.us"
	// M5ContactID is a business contact with an About text.
	M5ContactID = "919800050100@s.whatsapp.net"
	// M5BlockedID is a blocked contact (only a push name).
	M5BlockedID = "919800050200@s.whatsapp.net"
	// M5CommunityID is a community with an announcement group and 3 groups
	// we are in (all listed as chats with ParentJID set), plus the groups of
	// M5UnjoinedNames we are not in (not chats).
	M5CommunityID = "120363025550050100@g.us"
	// M5UnnamedMemberJID is the member of M5GroupID without a name.
	M5UnnamedMemberJID = "919800059999@s.whatsapp.net"
)

// M5UnjoinedNames are the M5 community's linked groups we are not in.
var M5UnjoinedNames = []string{"Green Valley · Book Club \U0001F4DA", "Green Valley · Fitness"}

// M5 gallery counts in M5GroupID.
const (
	M5GalleryMedia = 12
	M5GalleryLinks = 5
	M5GalleryDocs  = 4
)

// M5ChannelIDs are the followed channels (ListChannels; FetchMessages
// works on them).
var M5ChannelIDs = []string{
	"120363400000000001@newsletter",
	"120363400000000002@newsletter",
	"120363400000000003@newsletter",
}

// M5StatusIDs are the status senders: a text status, an image status and
// two updates (image + text).
var M5StatusIDs = []string{
	"919800050301@s.whatsapp.net",
	"919800050302@s.whatsapp.net",
	"919800050303@s.whatsapp.net",
}

func addM5(f *fx) {
	addM5Group(f)
	addM5Contacts(f)
	addM5Community(f)
	addM5Channels(f)
	addM5Statuses(f)
}

var m5MemberNames = []string{
	"Rajesh Kumar", "Sunita Rao", "Tom Becker", "Aisha Khan", "Benoît Laurent", "Chloé Martin",
	"Diego Alvarez", "Elena Popescu", "Farhan Ali", "Grace Kim", "Hannah Weiss", "Ivan Petrov",
}

func addM5Group(f *fx) {
	g := M5GroupID
	ps := make([]person, len(m5MemberNames))
	members := []model.Member{selfMember(true)}
	for i, n := range m5MemberNames {
		ps[i] = person{fmt.Sprintf("9198000500%02d@s.whatsapp.net", i+1), n}
		mb := member(ps[i].jid, n, i < 3)
		mb.IsSuperAdmin = i == 0
		members = append(members, mb)
	}
	members = append(members, model.Member{JID: M5UnnamedMemberJID, Phone: phoneOf(M5UnnamedMemberJID)})

	var msgs []model.Message
	age := 10 * day
	next := func() time.Duration { age -= 37 * mins; return age }
	who := func(i int) person { return ps[(i*5+3)%len(ps)] }
	msgs = append(msgs, f.msg("m5-g-welcome", ps[0], age+hour, "Welcome! Please read the group description \U0001F3D8️"))
	for i := 0; i < 10; i++ {
		md, p := f.image(fmt.Sprintf("m5-media-%02d", i), 320, 240, 60+i, model.MediaReady)
		msgs = append(msgs, f.mediaMsg(g, fmt.Sprintf("m5-media-%02d", i), who(i), next(), model.KindImage, "", md, p))
		if i%3 == 0 {
			msgs = append(msgs, f.msg(fmt.Sprintf("m5-text-%02d", i), who(i+1), next(), englishTexts[i]))
		}
	}
	md, p := f.video("m5-video", 70, false, model.MediaReady)
	msgs = append(msgs, f.mediaMsg(g, "m5-video", ps[4], next(), model.KindVideo, "Street party highlights", md, p))
	md, p = f.video("m5-gif", 71, true, model.MediaReady)
	msgs = append(msgs, f.mediaMsg(g, "m5-gif", ps[5], next(), model.KindVideo, "", md, p))
	links := []string{
		"Recycling schedule: https://example.org/recycling/2026",
		"Lost cat poster https://example.com/lost/miso",
		"Council meeting notes https://council.example.gov/minutes/12",
		"https://maps.example.com/?q=green+valley+park",
		"Plumber recommendation: https://fixit.example.net/pros/4412",
	}
	for i, l := range links {
		m := f.msg(fmt.Sprintf("m5-link-%d", i), who(i+2), next(), l)
		if i == 0 {
			m.LinkPreview = &model.LinkPreview{URL: "https://example.org/recycling/2026", Title: "Recycling schedule 2026", Description: "Collection days for paper, plastic and glass."}
		}
		msgs = append(msgs, m)
	}
	docs := []string{"Neighbourhood_Watch_Rota.pdf", "Emergency_Contacts.pdf", "AGM_Minutes_2026.pdf", "Parking_Rules.pdf"}
	for i, d := range docs {
		md, p := f.pdf(fmt.Sprintf("m5-doc-%d", i), d, model.MediaReady)
		msgs = append(msgs, f.mediaMsg(g, fmt.Sprintf("m5-doc-%d", i), who(i+4), next(), model.KindDocument, "", md, p))
	}
	msgs = append(msgs, f.msg("m5-g-last", ps[1], 25*mins, "Street light on 4th Cross is fixed \U0001F4A1"))

	f.group(model.Chat{ID: g, Name: "Neighbourhood Watch \U0001F3D8️", Unread: 3}, model.GroupInfo{
		Topic:     "Keeping our street safe and friendly. Be kind, no spam.\nEmergency: dial 112.",
		OwnerJID:  ps[0].jid,
		CreatedAt: f.at(400 * day),
		Locked:    true,
	}, members, msgs)
	f.sc.x.timers[g] = 7 * day
}

func addM5Contacts(f *fx) {
	rao := person{M5ContactID, "Dr. Ananya Rao"}
	f.chat(model.Chat{ID: M5ContactID, Name: rao.name}, []model.Message{
		f.msg("m5-c-01", me, 2*day, "Hello doctor, is Saturday 11 am available?"),
		f.msg("m5-c-02", rao, 2*day-10*mins, "Yes, booked. Please arrive 10 minutes early."),
	})
	f.sc.x.contacts[M5ContactID] = model.ContactInfo{
		JID: M5ContactID, Phone: phoneOf(M5ContactID), Name: rao.name, PushName: "Ananya",
		About: "Available Mon–Fri, 9 am–5 pm. For emergencies call the clinic.", AboutAt: f.at(30 * day),
		IsBusiness: true,
	}
	spam := person{M5BlockedID, phoneOf(M5BlockedID)}
	f.chat(model.Chat{ID: M5BlockedID, Name: spam.name}, []model.Message{
		f.msg("m5-b-01", spam, 6*day, "CONGRATULATIONS! You won a free cruise \U0001F6A2 Click https://win.example.com/claim"),
	})
	f.sc.x.contacts[M5BlockedID] = model.ContactInfo{JID: M5BlockedID, Phone: phoneOf(M5BlockedID), PushName: "Best Deals 4U"}
	f.sc.x.blocked[M5BlockedID] = true
}

func addM5Community(f *fx) {
	c := M5CommunityID
	sub := func(n int) string { return fmt.Sprintf("1203630255500501%02d@g.us", n) }
	admin := person{"919800050401@s.whatsapp.net", "Meera Nambiar"}
	neighbour := person{"919800050402@s.whatsapp.net", "Joseph D'Souza"}
	members := []model.Member{
		selfMember(false),
		{JID: admin.jid, Name: admin.name, Phone: phoneOf(admin.jid), IsAdmin: true, IsSuperAdmin: true},
		member(neighbour.jid, neighbour.name, false),
	}
	groups := []struct {
		id, name string
		ann      bool
		text     string
	}{
		{sub(1), "Green Valley Residents", true, "Water supply will be off on Sunday 9–12 for tank cleaning."},
		{sub(2), "Green Valley · Parents", false, "Carpool for the school trip, anyone?"},
		{sub(3), "Green Valley · Gardening \U0001F331", false, "Tomato seedlings available, free to a good home"},
		{sub(4), "Green Valley · Marketplace", false, "Selling a barely used cycle, ₹4,500"},
	}
	details := model.CommunityDetails{
		JID: c, Name: "Green Valley Residents", Topic: "Official community of Green Valley Apartments, Phase 2.",
		CreatedAt: f.at(300 * day), MemberCount: len(members),
	}
	f.sc.x.groups[c] = model.GroupInfo{JID: c, Name: details.Name, Topic: details.Topic, OwnerJID: admin.jid, CreatedAt: details.CreatedAt, IsParent: true}
	f.sc.members[c] = members
	for i, g := range groups {
		from := neighbour
		if g.ann {
			from = admin
		}
		f.group(model.Chat{ID: g.id, Name: g.name, ParentJID: c, ParentName: details.Name, IsDefaultSub: g.ann}, model.GroupInfo{
			OwnerJID: admin.jid, CreatedAt: details.CreatedAt, Announce: g.ann, Locked: g.ann,
			ParentJID: c, IsDefaultSub: g.ann,
		}, members, []model.Message{f.msg(fmt.Sprintf("m5-cg-%d", i), from, time.Duration(i+1)*7*hour, g.text)})
		cg := model.CommunityGroup{JID: g.id, Name: g.name, IsAnnouncement: g.ann, IsJoined: true}
		if g.ann {
			details.Announcement = &cg
		} else {
			details.Groups = append(details.Groups, cg)
		}
	}
	for i, name := range M5UnjoinedNames {
		details.Groups = append(details.Groups, model.CommunityGroup{JID: sub(10 + i), Name: name})
	}
	f.sc.x.communities = append(f.sc.x.communities, details)
}

func addM5Channels(f *fx) {
	chans := []struct {
		name  string
		posts []string
	}{
		{"Tech Daily \U0001F4F0", []string{"GTK 4.20 released with a new renderer", "Five tips for faster Go builds https://go.example.dev/tips"}},
		{"City Weather Alerts ⛅", []string{"Heavy rain expected after 4 pm today. Carry an umbrella! ☔"}},
		{"Indie Music Weekly \U0001F3B8", []string{"This week's playlist is live \U0001F3B6", "Interview: *The Lanterns* on their new album", "Tickets for Saturday's gig are sold out"}},
	}
	for i, ch := range chans {
		id := M5ChannelIDs[i]
		sender := person{id, ch.name}
		var msgs []model.Message
		for j, t := range ch.posts {
			msgs = append(msgs, f.msg(fmt.Sprintf("m5-ch%d-%d", i, j), sender, time.Duration(i*5+len(ch.posts)-j)*hour, t))
		}
		for k := range msgs {
			msgs[k].ChatID = id
		}
		c := model.Chat{ID: id, Name: ch.name, Kind: model.ChatNewsletter, Unread: len(msgs) - 1}
		applyLast(&c, msgs[len(msgs)-1])
		f.sc.msgs[id] = msgs
		f.sc.x.channels = append(f.sc.x.channels, c)
		// Channel icons come from the avatar map like other chats'.
		f.sc.avatar[id] = len(f.sc.avatar)
	}
}

func addM5Statuses(f *fx) {
	names := []string{"Maya Kapoor", "Jonah Reed", "Sofia Lindqvist"}
	ps := make([]person, len(names))
	for i, n := range names {
		ps[i] = person{M5StatusIDs[i], n}
		f.sc.x.names[ps[i].jid] = n
	}
	status := func(id string, p person, age time.Duration, text string) model.Message {
		m := f.msg(id, p, age, text)
		m.ChatID = model.StatusBroadcastJID
		return m
	}
	media := func(id string, p person, age time.Duration, caption string, variant int) model.Message {
		md, path := f.image(id, 360, 640, variant, model.MediaReady)
		m := f.mediaMsg(model.StatusBroadcastJID, id, p, age, model.KindImage, caption, md, path)
		m.ChatID = model.StatusBroadcastJID
		return m
	}
	// Stored like the real backend stores them: as the messages of
	// status@broadcast (FetchMedia and MediaThumbnail find them there),
	// sorted by (At, ID) like every fixture chat.
	sts := []model.Message{
		status("m5-st-old", ps[0], 30*hour, "Yesterday's news (expired)"),
		status("m5-st-text", ps[0], time.Hour, "Back from the mountains \U0001F3D4️ Best trip ever!"),
		media("m5-st-image", ps[1], 3*hour, "New studio setup", 80),
		media("m5-st-two-a", ps[2], 6*hour, "Fika time ☕", 81),
		status("m5-st-two-b", ps[2], 5*hour, "Stockholm in December is *cold* ❄️"),
	}
	slices.SortStableFunc(sts, func(a, b model.Message) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	f.sc.msgs[model.StatusBroadcastJID] = sts
}
