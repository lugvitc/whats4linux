package model

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// Aux data attached to a Message through pointers (Message.Quote, Media,
// Poll, Event, Contact, LinkPreview, Reactions, Card). A value reached through such a
// pointer is never mutated once attached: a change attaches a new pointer,
// and the UI uses pointer identity (Message.AuxSame) to decide what to
// rebind. Slices inside these values are shared and must not be modified.

// Quote is the message a reply quotes (Message.ReplyToID).
type Quote struct {
	MessageID string
	SenderID  string // canonical JID of the quoted sender; "" = unknown
	FromMe    bool
	Kind      MessageKind
	Text      string   // plain text or caption of the quoted message
	Entities  []Entity // formatting of Text
	FileName  string
	ThumbPath string // cached thumbnail of quoted image/video/sticker; "" = none
	Partial   bool   // Text holds just the selected excerpt
	Missing   bool   // the quoted message is not stored locally
}

// WithSelection restricts a quote to a verbatim excerpt. Never substitute
// unverified text for the original, including when a peer sent the selection.
// WhatsApp supplies text without an offset, so repeated matches use the first.
func (q Quote) WithSelection(s string) Quote {
	if s == "" || s == q.Text || !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return q
	}
	switch q.Kind {
	case KindText, KindImage, KindVideo, KindDocument:
	default:
		return q
	}
	start := strings.Index(q.Text, s)
	if start < 0 {
		return q
	}
	end := start + len(s)
	var entities []Entity
	for _, e := range q.Entities {
		lo, hi := max(start, e.Offset), min(end, e.Offset+e.Length)
		if lo >= hi {
			continue
		}
		// A fragment of a link or mention must not activate the whole thing.
		if (e.Type == textfmt.Mention || e.Type == textfmt.URL) && hi-lo != e.Length {
			continue
		}
		e.Offset, e.Length = lo-start, hi-lo
		entities = append(entities, e)
	}
	q.Text, q.Entities, q.Partial = s, entities, true
	return q
}

// Reaction is one sender's reaction to a message.
type Reaction struct {
	SenderID string // canonical JID
	Emoji    string // never ""
	FromMe   bool
}

// ReactionSet is the reactions to one message: one per sender, in arrival
// order. A sender changing their reaction keeps their position; removing it
// drops the entry.
type ReactionSet struct{ Items []Reaction } // one per sender, in arrival order

// LinkPreview is the preview card shipped with a text message.
type LinkPreview struct {
	URL, Title, Description string
	ThumbPath               string // cached poster; "" = none or not fetched (LinkPreviewer)
	// HasPoster: a poster exists (embedded or downloadable via
	// LinkPreviewer) even while ThumbPath == "", so the UI can reserve its
	// area before it loads.
	HasPoster       bool
	HasLargerPoster bool // inline thumbnail can be upgraded from WhatsApp
}

// MediaState is the download state of a message's media. Append only.
type MediaState int // append only

const (
	MediaRemote      MediaState = iota // on the server, not downloaded
	MediaDownloading                   // Progress is valid
	MediaReady                         // LocalPath is set
	MediaFailed                        // last download failed; retry allowed
	MediaExpired                       // gone from the server; no retry
)

// Media describes the attachment of an image, video, audio, document or
// sticker message. Paths are files in the on-disk cache (never base64).
type Media struct {
	AlbumID       string // WhatsApp parent message ID for photos and videos of one album
	Mime          string
	Width, Height int           // pixels; 0 = unknown
	Size          int64         // bytes; 0 = unknown (message_media.file_length)
	Duration      time.Duration // audio/video; 0 = unknown (message_media.seconds, whole seconds)
	FileName      string        // documents
	GIF           bool          // video shown as a looping GIF
	Voice         bool          // voice note (message_media.ptt); false when unknown
	VideoNote     bool          // round video note, PTV (message_media.ptv); false when unknown
	HasPreview    bool          // document includes an embedded preview in the media store
	ThumbPath     string        // cached thumbnail file; "" = none yet
	LocalPath     string        // set iff State == MediaReady
	State         MediaState
	Progress      int // 0..100, meaningful while MediaDownloading
}

// Poll is a poll message (KindPoll) with the votes known locally.
type Poll struct {
	Question        string
	Options         []string
	SelectableCount int // 0 = any number, 1 = single choice, n = up to n
	HideVoterNames  bool
	EndTime         time.Time
	Votes           []PollVote
}

// PollVote is one voter's current selection.
type PollVote struct {
	VoterID string   // canonical JID
	Options []string // selected option names; empty = vote withdrawn
	At      time.Time
	FromMe  bool
}

// ContactCard is the payload of a contact message (KindContact): one card
// or an array of cards.
type ContactCard struct {
	DisplayName string // card title (single name or array title)
	Contacts    []SharedContact
}

// SharedContact is one vCard of a ContactCard.
type SharedContact struct {
	Name, Phone string
	JID         string // "<digits>@s.whatsapp.net" when the vCard has a waid; else ""
}

// AuxSame reports whether m and o carry the same aux pointers (identity).
// Two nil pointers are the same; equal values behind distinct pointers are
// not. The UI rebinds a row's aux parts only when this is false.
func (m Message) AuxSame(o Message) bool {
	return m.Quote == o.Quote && m.Media == o.Media && m.Poll == o.Poll && m.Event == o.Event &&
		m.Contact == o.Contact && m.LinkPreview == o.LinkPreview && m.Reactions == o.Reactions &&
		m.Card == o.Card
}
