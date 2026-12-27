package fake

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Fixture chat IDs the UI tasks open directly.
const (
	AliceChatID   = "alice@s.whatsapp.net"
	GroupChatID   = "120363025550000001@g.us" // family group with 5 named senders
	LongURLChatID = "14155550123@s.whatsapp.net"
	HugeChatID    = "120363025550009999@g.us" // 5,000 messages, "huge" scenario
)

const (
	selfJID  = "919876543210@s.whatsapp.net"
	selfName = "You"
	// selfProfileName is the account's own push name (Self, group member).
	selfProfileName = "Aarav Mehta"
)

var scenarioNames = []string{"default", "empty", "huge", "login", "login-timeout", "offline", "live", "m3", "m4", "m5", "m6", "m6-call", "m6-video-call", "m6-group-call", "m6-group-video-call", "m6-voice-chat"}

// Scenarios lists the valid scenario names.
func Scenarios() []string { return append([]string(nil), scenarioNames...) }

type spec struct {
	id, name string
	senders  []string // group senders (excluding me)
	lang     string
	kind     model.MessageKind
	text     string // markup of the last message
	mention  bool   // group: second-to-last message @mentions another member
	file     string
	age      time.Duration // age of the last message
	unread   int
	pinned   bool
	muted    bool
	archived bool
	avatar   bool
	fromMe   bool
	status   model.MessageStatus
	tailMine int // trailing messages from me (statuses degrade towards the last)
	count    int // 0 = random 18..40
	spanDays int // alice: history span
}

func (s spec) isGroup() bool { return strings.HasSuffix(s.id, "@g.us") }

func direct(n int) string { return fmt.Sprintf("9198%08d@s.whatsapp.net", n) }

func group(n int) string { return fmt.Sprintf("1203630255500%05d@g.us", n) }

func longURL() string {
	const prefix = "https://files.example.com/share/"
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	var sb strings.Builder
	sb.WriteString(prefix)
	for i := 0; sb.Len() < 500; i++ {
		sb.WriteByte(alphabet[(i*7+i/5)%len(alphabet)])
	}
	return sb.String()
}

const (
	mins = time.Minute
	hour = time.Hour
	day  = 24 * time.Hour
)

func defaultSpecs() []spec {
	T, I, V, A, D := model.KindText, model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument
	return []spec{
		{id: AliceChatID, name: "Alice Johnson", kind: T, text: "Perfect, see you at 7. I'll bring the board games!", age: 2 * mins, pinned: true, avatar: true, fromMe: true, status: model.StatusPending, tailMine: 3, count: 300, spanDays: 6},
		{id: GroupChatID, name: "Family \U0001F46A\U0001F3E1", senders: []string{"Dad", "Meera Aunty", "Rohit Bhaiya", "Sneha", "Dadi \U0001F64F"}, kind: T, text: "Don't forget *Sunday lunch* at 1, everyone!", age: 14 * mins, pinned: true, avatar: true, count: 90, mention: true},
		{id: direct(1), name: "Mom ❤️", lang: "en", kind: A, age: 55 * mins, unread: 4, pinned: true},
		{id: group(2), name: "Dev Team \U0001F680", senders: []string{"Kiran", "Lena Fischer", "Tomasz", "Ayesha"}, kind: I, text: "Staging dashboard after the deploy, p95 is way down", age: 2*hour + 10*mins, unread: 128, avatar: true, count: 60},
		{id: direct(3), name: "Priya Sharma", kind: V, text: "Look at this view from the hotel!", age: 5 * hour, unread: 2, avatar: true},
		{id: direct(4), name: "Mehmet Yılmaz", lang: "tr", kind: model.KindLocation, age: 26 * hour, unread: 1},
		{id: direct(5), name: "अनन्या शर्मा", lang: "hi", kind: model.KindSticker, age: 28 * hour},
		{id: LongURLChatID, name: "Sam Rivera", kind: T, text: longURL(), age: 30 * hour},
		{id: group(5), name: "Weekend Hike Crew \U0001F97E", senders: []string{"Nikhil", "Zoya", "Arjun"}, kind: model.KindPoll, text: "Saturday: Skandagiri or Nandi Hills?", age: 2*day + 3*hour, unread: 7},
		{id: direct(6), name: "Rahul (Accountant)", kind: D, file: "Invoice_March_2026.pdf", age: 3 * day},
		{id: direct(7), name: "Jonas Müller", kind: model.KindDeleted, age: 3*day + 8*hour},
		{id: direct(8), name: "Chen Wei 陈伟", lang: "zh", kind: model.KindUnsupported, age: 4 * day},
		{id: direct(9), name: "Rohan Verma", kind: model.KindContact, text: "Dr. Kapoor (Dentist)", age: 4*day + 5*hour, fromMe: true, status: model.StatusDelivered},
		{id: group(10), name: "Block C Residents Association 2026: Parking, Security, Lifts", senders: []string{"Mrs. Iyer", "Mr. Banerjee", "Harpreet"}, kind: T, text: "Reminder: lift maintenance tomorrow 10am-12pm.", age: 5 * day, muted: true, count: 30},
		{id: group(11), name: "Office Announcements \U0001F4E2", senders: []string{"HR Team", "Facilities"}, kind: T, text: "Office will be closed on Friday for the holiday.", age: 6 * day, muted: true},
		{id: direct(12), name: "فاطمة الزهراء", lang: "ar", kind: T, text: "شكراً جزيلاً! أراك غداً", age: 7 * day},
		{id: direct(13), name: "Carlos Gómez", lang: "es", kind: T, text: "¡Qué golazo anoche! ⚽️", age: 9 * day},
		{id: group(14), name: "Book Club \U0001F4DA", senders: []string{"Ines", "Priyanka", "Walter"}, kind: T, text: "Next pick: The Overstory. Meeting on the 14th?", age: 12 * day},
		{id: direct(15), name: "Ольга Петрова", lang: "ru", kind: T, text: "Спасибо за помощь!", age: 16 * day, fromMe: false},
		{id: direct(16), name: "Pizza Palace \U0001F355", kind: T, text: "Your order #4821 has been delivered. Enjoy!", age: 21 * day, archived: true},
		{id: direct(17), name: "田中 由紀", lang: "ja", kind: T, text: "今度の週末、よろしくね！", age: 33 * day, fromMe: true, status: model.StatusRead},
		{id: direct(18), name: "Landlord - Mr. Desai", kind: T, text: "Rent received, thank you.", age: 48 * day, archived: true},
		{id: direct(19), name: "Gym Buddy Tom \U0001F4AA", kind: T, text: "Leg day tomorrow? No excuses this time", age: 75 * day, fromMe: true, status: model.StatusSent},
		{id: direct(20), name: "Dr. Patel's Clinic", kind: T, text: "Your appointment is confirmed for 10:30 AM.", age: 140 * day, archived: true},
		{id: direct(21), name: "Zoe Martin", kind: T, text: "happy birthday!! \U0001F382\U0001F389", age: 230 * day},
	}
}

// scenario is the generated initial state of a backend.
type scenario struct {
	chats   []model.Chat
	msgs    map[string][]model.Message
	avatar  map[string]int            // chat ID -> avatar variant
	members map[string][]model.Member // group JID -> participants
	x       extras                    // capability state (M3–M6)
}

// milestoneFixtures adds a milestone scenario's chats on top of the
// default fixtures.
var milestoneFixtures = map[string]func(*fx){
	"m3":            addM3,
	"m4":            addM4,
	"m5":            addM5,
	"m6":            addM6,
	"m6-call":       addM6Call,
	"m6-video-call": addM6VideoCall,

	"m6-group-call":       addM6GroupCall,
	"m6-group-video-call": addM6GroupVideoCall,
	"m6-voice-chat":       addM6VoiceChat,
}

// buildScenario generates the fixtures of a scenario; media files are
// returned in sc.x.assets and referenced under mediaDir.
func buildScenario(name string, seed int64, now time.Time, mediaDir string) (scenario, error) {
	now = now.Truncate(time.Second)
	sc := scenario{msgs: map[string][]model.Message{}, avatar: map[string]int{}, members: map[string][]model.Member{}, x: newExtras()}
	if add, ok := milestoneFixtures[name]; ok {
		for i, s := range defaultSpecs() {
			addChat(&sc, s, i, seed, now)
		}
		add(&fx{sc: &sc, seed: seed, now: now, dir: mediaDir})
		return sc, nil
	}
	switch name {
	case "empty":
		return sc, nil
	case "huge":
		s := spec{id: HugeChatID, name: "Everything Archive \U0001F5C4️", senders: []string{"Ravi", "Maya", "Joel"}, kind: model.KindText, text: "That's all for now.", age: 5 * mins, count: 5000, spanDays: 400}
		addChat(&sc, s, 0, seed, now)
		return sc, nil
	case "default", "login", "login-timeout", "offline", "live", "":
		for i, s := range defaultSpecs() {
			addChat(&sc, s, i, seed, now)
		}
		return sc, nil
	}
	return sc, fmt.Errorf("fake: unknown scenario %q (valid: %s)", name, strings.Join(scenarioNames, ", "))
}

func addChat(sc *scenario, s spec, idx int, seed int64, now time.Time) {
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(idx)+0x9E3779B97F4A7C15))
	// A spec of kind KindUnsupported stands for a legacy unsupported row:
	// hidden like the real backend does, so the chat previews and pages its
	// newest visible message.
	msgs := visibleOnly(genMessages(s, idx, rng, now))
	sc.msgs[s.id] = msgs
	c := model.Chat{ID: s.id, Name: s.name, Unread: s.unread, Pinned: s.pinned, Muted: s.muted, Archived: s.archived}
	if s.isGroup() {
		c.Kind = model.ChatGroup
		sc.members[s.id] = groupMembers(s, idx)
	}
	applyLast(&c, msgs[len(msgs)-1])
	sc.chats = append(sc.chats, c)
	if s.avatar {
		sc.avatar[s.id] = len(sc.avatar)
	}
}

// applyLast updates the chat summary fields from its newest message.
func applyLast(c *model.Chat, m model.Message) {
	c.LastMessage = m.Text
	c.LastEntities = m.Entities
	c.LastKind = m.Kind
	c.LastFileName, c.LastGIF, c.LastVideoNote = view.ChatMediaFields(m)
	c.LastFromMe = m.FromMe
	c.LastStatus = m.Status
	c.LastAt = m.At
	c.LastSender = ""
	if c.Kind == model.ChatGroup {
		c.LastSender = m.SenderName
	}
}

func genMessages(s spec, idx int, rng *rand.Rand, now time.Time) []model.Message {
	n := s.count
	if n == 0 {
		n = 18 + rng.IntN(23)
	}
	end := now.Add(-s.age)
	start := end.Add(-time.Duration(n) * time.Duration(20+rng.IntN(300)) * mins)
	if s.spanDays > 0 {
		start = end.Add(-time.Duration(s.spanDays) * day)
	}

	// who speaks: runs of consecutive messages from one sender.
	who := make([]int, n) // -1 = me, otherwise index into senders
	senders := s.senders
	if !s.isGroup() {
		senders = []string{s.name}
	}
	cur := -1
	for i := 0; i < n; {
		if rng.IntN(2) == 0 || i == 0 {
			cur = -1
		} else {
			cur = rng.IntN(len(senders))
		}
		run := 1 + rng.IntN(4)
		for j := 0; j < run && i < n; j, i = j+1, i+1 {
			who[i] = cur
		}
	}
	for i := n - s.tailMine; i < n && s.tailMine > 0; i++ {
		who[i] = -1
	}
	last := n - 1
	if s.fromMe && s.tailMine == 0 {
		who[last] = -1
	} else if !s.fromMe && s.tailMine == 0 && who[last] == -1 {
		who[last] = rng.IntN(len(senders))
	}

	// raw times, then rescale into [start, end].
	raw := make([]float64, n)
	for i := 1; i < n; i++ {
		var gap float64
		switch {
		case who[i] == who[i-1]:
			gap = 3 + rng.Float64()*80
		case rng.IntN(10) == 0:
			gap = 2*3600 + rng.Float64()*8*3600
		default:
			gap = 60 + rng.Float64()*45*60
		}
		raw[i] = raw[i-1] + gap
	}
	msgs := make([]model.Message, n)
	prefix := fmt.Sprintf("c%02d", idx)
	if s.id == HugeChatID {
		prefix = "huge"
	}
	span := float64(end.Sub(start))
	var prev time.Time
	pool := poolFor(s.lang)
	lastText := ""
	for i := range msgs {
		var at time.Time
		if n == 1 || raw[n-1] == 0 {
			at = end
		} else {
			at = start.Add(time.Duration(raw[i] / raw[n-1] * span)).Truncate(time.Second)
		}
		if i == n-1 {
			at = end
		}
		if i > 0 && !at.After(prev) {
			at = prev.Add(time.Second)
		}
		prev = at
		m := model.Message{
			ID: fmt.Sprintf("%s-%05d", prefix, i), ChatID: s.id, At: at,
			Status: model.StatusRead,
		}
		if who[i] == -1 {
			m.FromMe, m.SenderID, m.SenderName = true, selfJID, selfName
		} else {
			m.SenderName = senders[who[i]]
			m.SenderID = direct(100000 + idx*100 + who[i])
			if !s.isGroup() {
				m.SenderID = s.id
			}
		}
		if i == last {
			m.Kind, m.FileName = s.kind, s.file
			m.Text, m.Entities = textfmt.Parse(s.text, nil)
			if s.kind == model.KindDeleted {
				m.Text, m.Entities, m.Deleted = "", nil, true
			}
		} else {
			fillBody(&m, rng, pool, &lastText)
		}
		msgs[i] = m
	}
	if s.mention && n >= 2 {
		mentionMember(&msgs[last-1], who[last-1], idx)
	}
	// My trailing messages: the newest has the spec status, earlier ones are
	// further along (a real queue drains oldest first).
	if msgs[last].FromMe {
		for k := 0; k < max(s.tailMine, 1); k++ {
			msgs[last-k].Status = min(s.status+model.MessageStatus(k), model.StatusRead)
		}
	}
	return msgs
}

// mentionMember turns m into a text that @mentions a group member other than
// its sender (speaker index who, -1 = me).
func mentionMember(m *model.Message, who, idx int) {
	target := 0
	if who == 0 {
		target = 1
	}
	jid := direct(100000 + idx*100 + target)
	user := strings.TrimSuffix(jid, "@s.whatsapp.net")
	m.Kind, m.FileName, m.Deleted, m.Edited, m.Forwarded = model.KindText, "", false, false, false
	m.Text, m.Entities = textfmt.Parse("@"+user+" can you bring the *dessert* this time? \U0001F370", []string{jid})
}

func fillBody(m *model.Message, rng *rand.Rand, pool []string, lastText *string) {
	if rng.IntN(11) == 0 {
		switch rng.IntN(7) {
		case 0:
			m.Kind, m.FileName = model.KindImage, fmt.Sprintf("IMG_%04d.jpg", 1000+rng.IntN(9000))
			if rng.IntN(2) == 0 {
				m.Text = "look at this \U0001F60D"
			}
		case 1:
			m.Kind = model.KindAudio
		case 2:
			m.Kind, m.FileName = model.KindVideo, fmt.Sprintf("VID_%04d.mp4", 1000+rng.IntN(9000))
		case 3:
			m.Kind, m.FileName = model.KindDocument, "notes.pdf"
		case 4:
			m.Kind = model.KindSticker
		case 5:
			m.Kind = model.KindLocation
		default:
			m.Kind, m.Deleted = model.KindDeleted, true
		}
		return
	}
	m.Kind = model.KindText
	for {
		t := pool[rng.IntN(len(pool))]
		if t != *lastText {
			*lastText = t
			m.Text, m.Entities = textfmt.Parse(t, nil)
			break
		}
	}
	m.Edited = rng.IntN(25) == 0
	m.Forwarded = rng.IntN(30) == 0
}
