package fake

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// msgKey identifies a message in a chat.
type msgKey struct{ chat, id string }

// extras is the capability state of the M3–M6 features, seeded by the
// fixtures and owned by the Backend afterwards (guarded by b.mu).
type extras struct {
	assets       map[string][]byte                  // MediaDir-relative file name -> content (written by New)
	pins         map[string][]model.PinnedMessage   // chat -> pins, oldest pin first (expired ones included)
	receipts     map[msgKey][]model.RecipientStatus // group messages we sent -> per-recipient state
	mediaSrc     map[msgKey]string                  // "server" copy of media not downloaded yet
	failOnce     map[msgKey]bool                    // the next download of this media fails
	groups       map[string]model.GroupInfo         // group/community metadata (Members and Self* derived)
	contacts     map[string]model.ContactInfo       // profiles beyond what chats and members give
	blocked      map[string]bool                    // blocked user JIDs
	names        map[string]string                  // extra address book names (ContactName fallback)
	communities  []model.CommunityDetails           // by fixture order
	channels     []model.Chat                       // followed channels (Kind ChatNewsletter)
	statuses     []model.Message                    // status updates (ChatID StatusBroadcastJID)
	statusViews  []StatusViewCall                   // MarkStatusViewed calls, in order
	shareable    []model.Contact                    // address book; nil = derived from direct chats
	audio        model.AudioDevices                 // sound devices and selection
	settings     model.Settings                     // saved settings
	css          string                             // custom stylesheet
	ringing      string                             // peer of an incoming call ringing at start ("" = none)
	ringingVideo bool                               // that call is a video call
	ringingGroup string                             // the group it belongs to ("" = none)
	ringingVoice bool                               // that call is an invitation to the group's voice chat
	timers       map[string]time.Duration           // disappearing timers seeded into disappearing.go's table
	business     *model.BusinessProfile             // logged-in account's business profile (nil = not a business account)
}

func newExtras() extras {
	return extras{
		assets:   map[string][]byte{},
		pins:     map[string][]model.PinnedMessage{},
		receipts: map[msgKey][]model.RecipientStatus{},
		mediaSrc: map[msgKey]string{},
		failOnce: map[msgKey]bool{},
		groups:   map[string]model.GroupInfo{},
		contacts: map[string]model.ContactInfo{},
		blocked:  map[string]bool{},
		names:    map[string]string{},
		timers:   map[string]time.Duration{},
		audio:    audioFixture(),
		settings: model.DefaultSettings(),
	}
}

// audioFixture is the sound device list of every scenario: two inputs and
// three outputs, system default selected.
func audioFixture() model.AudioDevices {
	return model.AudioDevices{
		Inputs: []model.AudioDevice{
			{ID: "alsa_input.pci-0000_00_1f.3.analog-stereo", Name: "Built-in Audio Analog Stereo", Default: true},
			{ID: "bluez_input.80_C3_BA_12_34_56.headset-head-unit", Name: "WH-1000XM4 Headset Microphone"},
		},
		Outputs: []model.AudioDevice{
			{ID: "alsa_output.pci-0000_00_1f.3.analog-stereo", Name: "Built-in Audio Analog Stereo", Default: true},
			{ID: "alsa_output.pci-0000_01_00.1.hdmi-stereo", Name: "HDMI / DisplayPort 2 Output"},
			{ID: "bluez_output.80_C3_BA_12_34_56.a2dp-sink", Name: "WH-1000XM4"},
		},
	}
}

// errUnknownChat wraps model.ErrNotFound.
func errUnknownChat(chatID string) error {
	return fmt.Errorf("fake: unknown chat %q: %w", chatID, model.ErrNotFound)
}

func errUnknownMessage(chatID, id string) error {
	return fmt.Errorf("fake: unknown message %q in %q: %w", id, chatID, model.ErrNotFound)
}

// msgIndexLocked returns the index of message id in chatID (chat list or
// channel). Caller holds b.mu.
func (b *Backend) msgIndexLocked(chatID, id string) (int, error) {
	if b.closed {
		return 0, ErrClosed
	}
	msgs, ok := b.msgs[chatID]
	if !ok {
		return 0, errUnknownChat(chatID)
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].ID == id {
			return i, nil
		}
	}
	return 0, errUnknownMessage(chatID, id)
}

// quoteOf is the Quote of a reply to m.
func quoteOf(m model.Message) *model.Quote {
	q := &model.Quote{
		MessageID: m.ID, SenderID: m.SenderID, FromMe: m.FromMe, Kind: m.Kind,
		Text: m.Text, Entities: m.Entities, FileName: m.FileName,
	}
	if m.Media != nil {
		q.ThumbPath = m.Media.ThumbPath
		if q.FileName == "" {
			q.FileName = m.Media.FileName
		}
	}
	return q
}

// deriveGroupsLocked gives every group chat without fixture metadata a
// minimal one (we created it). Caller holds b.mu or owns b.
func (b *Backend) deriveGroupsLocked() {
	for _, id := range b.order {
		c := b.chats[id]
		if c.Kind != model.ChatGroup {
			continue
		}
		if _, ok := b.x.groups[id]; ok {
			continue
		}
		g := model.GroupInfo{JID: id, OwnerJID: selfJID}
		if msgs := b.msgs[id]; len(msgs) > 0 {
			g.CreatedAt = msgs[0].At.Add(-day)
		}
		b.x.groups[id] = g
	}
}

// fx builds the chats of a milestone scenario.
type fx struct {
	sc   *scenario
	seed int64
	now  time.Time
	dir  string // MediaDir
}

// person is a message sender.
type person struct{ jid, name string }

var me = person{selfJID, selfName}

func (f *fx) at(age time.Duration) time.Time { return f.now.Add(-age) }

// asset stores a generated file and returns its path under the media dir.
func (f *fx) asset(name string, data []byte) string {
	f.sc.x.assets[name] = data
	return filepath.Join(f.dir, name)
}

// msg is a text message (markup) from p, age before now, status read.
func (f *fx) msg(id string, p person, age time.Duration, markup string) model.Message {
	m := model.Message{
		ID: id, SenderID: p.jid, SenderName: p.name, FromMe: p.jid == selfJID,
		At: f.at(age), Kind: model.KindText, Status: model.StatusRead,
	}
	m.Text, m.Entities = textfmt.Parse(markup, mentionJIDs(markup))
	return m
}

// reply makes m a reply to q.
func reply(m model.Message, q model.Message) model.Message {
	m.Quote = quoteOf(q)
	m.ReplyToID, m.ReplyToSender = q.ID, q.SenderID
	return m
}

// chat adds c with its messages (sorted oldest first); the summary comes
// from the newest message.
func (f *fx) chat(c model.Chat, msgs []model.Message) {
	for i := range msgs {
		msgs[i].ChatID = c.ID
	}
	sort.SliceStable(msgs, func(i, j int) bool { return model.CursorOf(msgs[i]).Before(model.CursorOf(msgs[j])) })
	applyLast(&c, msgs[len(msgs)-1])
	f.sc.chats = append(f.sc.chats, c)
	f.sc.msgs[c.ID] = msgs
}

// group adds a group chat, its members (self first unless listed) and
// metadata.
func (f *fx) group(c model.Chat, meta model.GroupInfo, members []model.Member, msgs []model.Message) {
	c.Kind = model.ChatGroup
	meta.JID = c.ID
	f.chat(c, msgs)
	f.sc.members[c.ID] = members
	f.sc.x.groups[c.ID] = meta
	for _, mb := range members {
		if mb.Name != "" && mb.JID != selfJID {
			f.sc.x.names[mb.JID] = mb.Name
		}
	}
}

// attach sets m's media. A file not yet downloaded (Remote, Downloading,
// Failed) becomes the download source; Failed fails once more.
func (f *fx) attach(chatID string, m *model.Message, md model.Media, file string) {
	k := msgKey{chatID, m.ID}
	switch md.State {
	case model.MediaReady:
		md.LocalPath = file
	case model.MediaExpired:
	default:
		f.sc.x.mediaSrc[k] = file
		if md.State == model.MediaFailed {
			f.sc.x.failOnce[k] = true
		}
	}
	m.Media = &md
	if m.Kind == model.KindDocument && m.FileName == "" {
		m.FileName = md.FileName
	}
}

// png generates a w×h PNG and returns its path.
func (f *fx) png(name string, w, h, variant int) string {
	return f.asset(name+".png", genPNG(w, h, f.seed, variant, false))
}

// image generates a PNG (w×h) and its thumbnail; it returns the Media
// (state st) and the file path.
func (f *fx) image(name string, w, h, variant int, st model.MediaState) (model.Media, string) {
	data := genPNG(w, h, f.seed, variant, false)
	path := f.asset(name+".png", data)
	tw, th := thumbSize(w, h)
	thumb := f.asset(name+"-thumb.png", genPNG(tw, th, f.seed, variant, false))
	return model.Media{Mime: "image/png", Width: w, Height: h, Size: int64(len(data)), ThumbPath: thumb, State: st}, path
}

// video stores the sample WebM (320×240, 1 s) and a poster thumbnail.
func (f *fx) video(name string, variant int, gif bool, st model.MediaState) (model.Media, string) {
	path := f.asset(name+".webm", sampleWebM)
	tw, th := thumbSize(sampleWidth, sampleHeight)
	thumb := f.asset(name+"-thumb.png", genPNG(tw, th, f.seed, variant, false))
	return model.Media{
		Mime: "video/webm", Width: sampleWidth, Height: sampleHeight, Size: int64(len(sampleWebM)),
		Duration: sampleDuration, GIF: gif, ThumbPath: thumb, State: st,
	}, path
}

// audio generates a quiet sine WAV of duration d.
func (f *fx) audio(name string, d time.Duration, voice bool, st model.MediaState) (model.Media, string) {
	data := genWAV(d)
	path := f.asset(name+".wav", data)
	return model.Media{Mime: "audio/wav", Size: int64(len(data)), Duration: d, Voice: voice, State: st}, path
}

// pdf generates a one-page PDF named fileName.
func (f *fx) pdf(name, fileName string, st model.MediaState) (model.Media, string) {
	data := genPDF(strings.TrimSuffix(fileName, ".pdf"))
	path := f.asset(name+".pdf", data)
	return model.Media{Mime: "application/pdf", Size: int64(len(data)), FileName: fileName, State: st}, path
}

// mediaMsg is a message of kind k carrying md (file is its source).
func (f *fx) mediaMsg(chatID, id string, p person, age time.Duration, k model.MessageKind, caption string, md model.Media, file string) model.Message {
	m := f.msg(id, p, age, "x")
	m.Kind, m.Text, m.Entities = k, "", nil
	if caption != "" {
		m.Text, m.Entities = textfmt.Parse(caption, mentionJIDs(caption))
	}
	f.attach(chatID, &m, md, file)
	return m
}

// reactions builds a ReactionSet in arrival order.
func reactions(items ...model.Reaction) *model.ReactionSet {
	for i := range items {
		items[i].FromMe = items[i].SenderID == selfJID
	}
	return &model.ReactionSet{Items: items}
}

// member is a group participant with the phone formatted like the backend.
func member(jid, name string, admin bool) model.Member {
	return model.Member{JID: jid, Name: name, Phone: phoneOf(jid), IsAdmin: admin}
}

// selfMember is us in a fixture group.
func selfMember(admin bool) model.Member {
	return model.Member{JID: selfJID, Name: selfProfileName, Phone: "+91 98765 43210", IsAdmin: admin}
}
