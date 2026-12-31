// Package model defines the UI-facing domain types and backend contract.
package model

import (
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// EntityType is the kind of a formatted text range (see textfmt).
type EntityType = textfmt.EntityType

// Entity is a formatted range of a message's plain text (see textfmt).
type Entity = textfmt.Entity

// ChatKind distinguishes direct chats, groups and other conversation types.
// Values are shared with storage and the UI: append only.
type ChatKind int

const (
	ChatDirect ChatKind = iota
	ChatGroup
	ChatCommunity  // community parent group (announcements live in its default sub-group)
	ChatNewsletter // channel
	ChatBroadcast  // broadcast list or status
)

// MessageStatus is the delivery state of a message; ordered by progress.
// StatusFailed is terminal; StatusUnconfirmed can advance on a receipt.
// Append only: these values are persisted.
type MessageStatus int

const (
	StatusPending MessageStatus = iota
	StatusSent
	StatusDelivered
	StatusRead
	StatusPlayed // voice/video message played; upgrades Read
	StatusFailed
	StatusUnconfirmed // the send may have reached the server; a receipt can settle it
)

// MessageKind is the content type of a message. Append only.
type MessageKind int

const (
	KindText MessageKind = iota
	KindImage
	KindVideo
	KindAudio
	KindDocument
	KindSticker
	KindPoll
	KindLocation
	KindContact
	KindDeleted
	KindUnsupported
	// KindPinNotice is a system row "X pinned a message": SenderID = who
	// pinned, ReplyToID = the pinned message, Text "". It never counts as
	// unread.
	KindPinNotice
	KindGroupNotice
	KindCall
	KindEvent
)

func (k MessageKind) IsNotice() bool {
	return k == KindPinNotice || k == KindGroupNotice || k == KindCall
}

// Chat is a conversation list entry.
type Chat struct {
	ID, Name     string
	Kind         ChatKind
	Channel      *ChannelSummary // session metadata for a newsletter, when known
	LastMessage  string          // plain text; caption or "" for media
	LastKind     MessageKind
	LastSender   string // display name of group sender; "" for direct chats
	LastFromMe   bool
	LastStatus   MessageStatus
	LastAt       time.Time
	Unread       int
	Pinned       bool
	Muted        bool
	Archived     bool
	ParentName   string    // resolved from local community metadata
	ParentJID    string    // community parent of a sub-group; "" otherwise
	IsParent     bool      // community parent group
	IsDefaultSub bool      // the community's announcement sub-group
	PinnedAt     time.Time // zero when not pinned; orders pinned chats
	MutedUntil   time.Time // zero = not muted or muted forever (see Muted)
	LastEntities []Entity  // formatting of LastMessage; nil for plain text
	// MarkedUnread: marked unread on a device (chats.marked_unread); the UI
	// shows a dot when Unread == 0.
	MarkedUnread bool
	// LastFileName is the last message's document file name and LastGIF
	// whether it is a video played as a GIF (its media row; ""/false when
	// none or revoked): chat-list preview labels.
	LastFileName string
	LastGIF      bool
	// LastVideoNote: the last message is a video note (KindVideo with
	// message_media.ptv); the preview says "Video note".
	LastVideoNote bool
}

// Message is a single chat message.
type Message struct {
	StatusStyle          *StatusStyle // set for coloured text updates in status@broadcast
	ID, ChatID           string
	SenderID, SenderName string
	FromMe               bool
	At                   time.Time
	Kind                 MessageKind
	Text                 string // plain text or caption
	FileName             string
	Status               MessageStatus
	Edited, Forwarded    bool
	Entities             []Entity // formatting of Text; nil for plain text
	ReplyToID            string   // quoted message ID; "" when not a reply
	ReplyToSender        string   // JID of the quoted message's sender
	Deleted              bool     // revoked ("deleted for everyone")
	// ForwardingScore is how many times the message was forwarded before
	// it reached us (WhatsApp's ContextInfo.ForwardingScore): 0 = not
	// forwarded or unknown; ForwardedManyScore and above show "Forwarded
	// many times". Forwarded is set whenever it is non-zero.
	ForwardingScore int
	Starred         bool // starred by us (synced with our other devices)
	ViewOnce        bool // a view-once message (never forwarded)

	// Aux data, filled by the backend (enrichers) and the fake. nil = not
	// loaded / none; values are immutable once attached (replace the
	// pointer to change them). view.mergeUpdate keeps the old pointer when
	// an update carries nil.
	Quote       *Quote         // ReplyToID != ""
	Media       *Media         // image/video/audio/document/sticker
	Poll        *Poll          // KindPoll
	Event       *CalendarEvent // KindEvent
	Contact     *ContactCard   // KindContact
	LinkPreview *LinkPreview   // text with a preview card
	Reactions   *ReactionSet   // nil = none loaded; empty Items = none
	// Card is the business card (buttons, list, template, interactive) of
	// the message; nil = none. Never set on deleted or edited messages.
	Card *BusinessCard

	// Reply snippet (messages.reply_to_kind / reply_to_text): what the
	// reply's ContextInfo said about the quoted message, kept so a reply to
	// a message that is not stored locally can still show it. Meaningful
	// only when ReplyToID != ""; ReplyToKind == KindText with ReplyToText ==
	// "" means unknown (nothing is stored). Set by save hooks before the
	// message is stored; the store caps ReplyToText at MaxReplyText bytes.
	ReplyToKind    MessageKind
	ReplyToText    string
	ReplySelection string // partial reply, separate from the fallback snippet

	// Seq is the store's arrival sequence (messages.seq): assigned when the
	// row is first stored, never changed by edits or re-saves, increasing
	// across all chats. It orders messages with the same At in arrival
	// order. 0 = unknown (not stored yet, or a backend without one).
	Seq int64
}

// MaxReplyText is the stored size limit of Message.ReplyToText (bytes; a
// longer text is cut on a rune boundary).
const MaxReplyText = 1024

// HasReplySnippet reports whether m carries a reply snippet to store.
func (m Message) HasReplySnippet() bool {
	return m.ReplyToID != "" && (m.ReplyToKind != KindText || m.ReplyToText != "")
}

// Cursor is a pagination position in timeline order: At, then Seq (the
// arrival sequence; 0 = unknown sorts first), then ID — the store's paging
// order. A cursor with Seq 0 still pages correctly: the store looks the
// sequence up by ID.
type Cursor struct {
	At  time.Time
	ID  string
	Seq int64 // Message.Seq; 0 = unknown
}

// CursorOf returns the cursor positioned at message m.
func CursorOf(m Message) Cursor { return Cursor{At: m.At, ID: m.ID, Seq: m.Seq} }

// Compare orders c and other lexicographically by (At, Seq, ID): -1, 0 or
// +1. It is a strict total order (transitive), matching the store, where a
// message without a sequence counts as 0. Messages that all lack a
// sequence (a backend without one) order by (At, ID).
func (c Cursor) Compare(other Cursor) int {
	if t := c.At.Compare(other.At); t != 0 {
		return t
	}
	if c.Seq != other.Seq {
		if c.Seq < other.Seq {
			return -1
		}
		return 1
	}
	return strings.Compare(c.ID, other.ID)
}

// Before reports whether c sorts strictly before other (see Compare).
func (c Cursor) Before(other Cursor) bool { return c.Compare(other) < 0 }

// Profile identifies the logged-in account. Groups can address the same
// account by its LID even before a phone-number mapping is available.
type Profile struct{ JID, Name, LID string }

// LoginStatus is the login flow state.
type LoginStatus string

const (
	LoginQR        LoginStatus = "qr"
	LoginLoggedIn  LoginStatus = "logged_in"
	LoginLoggedOut LoginStatus = "logged_out"
	LoginTimeout   LoginStatus = "timeout"
	// LoginError ends a login attempt (no network, QR flow failure); the
	// UI offers a retry that calls Login again.
	LoginError LoginStatus = "error"
	// Connection states of a paired device. They follow LoginLoggedIn and
	// never move the UI off the main page.
	LoginConnecting   LoginStatus = "connecting"   // dialling WhatsApp
	LoginConnected    LoginStatus = "connected"    // online
	LoginDisconnected LoginStatus = "disconnected" // offline, a retry is scheduled
)

// IsConnection reports whether s is a connection state of a paired device
// (Connecting, Connected, Disconnected) rather than a login-flow state.
func (s LoginStatus) IsConnection() bool {
	return s == LoginConnecting || s == LoginConnected || s == LoginDisconnected
}

// EventType discriminates Event payloads. Append only.
type EventType int

const (
	EventQR EventType = iota
	EventStatus
	EventNewMessage
	EventChatListRefresh
	EventMessageStatus
	EventChatMuted
	EventChatUpdate     // Chat: summary/metadata of one chat changed
	EventTyping         // ChatID, SenderID, Typing
	EventHistorySync    // Progress: 0..100
	EventLoggedOut      // the session ended (Status = LoginLoggedOut)
	EventMessageDeleted // ChatID, MessageIDs revoked
	EventPictureUpdate  // JID whose avatar changed (our own JID: the name too; reload Self)
	// EventReaction: ChatID, MessageIDs[0] = reacted-to message, SenderID,
	// Emoji ("" = the sender removed their reaction).
	EventReaction
	// EventMessageUpdate: a stored message changed. Message (the stored
	// copy) is set for edits, stars and a send's server time (a retime: At
	// moved, the timeline re-places it); poll votes and other aux data carry
	// ChatID + MessageIDs only (the UI re-reads them).
	EventMessageUpdate
	EventPinsChanged          // ChatID: its pinned messages changed
	EventCall                 // Call: voice call state changed
	EventNotificationsToggled // Enabled: the global notification switch
	// EventNotify: ChatID, Notification. A message passed the notification
	// rules; the UI shows it as a desktop notification.
	EventNotify
	EventMessageRemoved  // ChatID, MessageIDs: deleted for me; the rows disappear
	EventReceipt         // ChatID, MessageIDs, SenderID = recipient, NewStatus, At (per recipient)
	EventMediaProgress   // ChatID, MessageIDs[0], Media: download state/progress/path changed
	EventGroupUpdate     // ChatID: group/community metadata or members changed; Group set when known
	EventBlockChanged    // JID, Enabled = blocked
	EventStatusUpdate    // Message: a new status update (ChatID == StatusBroadcastJID)
	EventSettingsChanged // Settings: saved settings changed (any source)
	EventStatusViewed    // MessageIDs: status updates viewed on another linked device
	EventChatFolders     // a fresh in-memory ChatFolders snapshot is available
	EventCallNotice      // CallNotice: a group call that cannot be answered here began or ended
	EventPresence        // ChatID, Online, At (zero if last seen is private)
	EventCallReaction    // CallReaction: somebody in the current call sent an emoji
	EventCallMissed      // Call: a call that waited beside the current one (Call.Second) was missed
)

// Event is an asynchronous notification from the backend.
type Event struct {
	Type       EventType
	QR         string
	Status     LoginStatus
	Message    *Message
	ChatID     string
	MessageIDs []string
	NewStatus  MessageStatus
	Retry      bool // explicit retry of a failed outgoing message, the only failed -> pending transition
	Muted      bool
	Chat       *Chat
	SenderID   string
	Typing     bool
	Online     bool // EventPresence
	Recording  bool // EventTyping: recording a voice message rather than typing
	Progress   int
	JID        string
	Emoji      string
	Call       *Call
	CallNotice *CallNotice
	// CallReaction is set on EventCallReaction.
	CallReaction *CallReaction
	Enabled      bool
	// Error explains an EventStatus LoginError for the user ("" = a
	// generic connection failure).
	Error string
	// Notification is the desktop notification of EventNotify.
	Notification *Notification
	// At is the time of a receipt (EventReceipt) or last seen (EventPresence).
	At time.Time
	// Media is the new download state of EventMediaProgress (immutable).
	Media *Media
	// Group is the new metadata of EventGroupUpdate; nil when not known.
	Group *GroupInfo
	// Settings is the saved settings of EventSettingsChanged.
	Settings *Settings
}

// Notification is a desktop notification for an incoming message.
type Notification struct {
	ChatID, MessageID string
	Title, Body       string
}

// Call is the state of the current (or last) voice or video call.
type Call struct {
	ID          string
	PeerJID     string
	ChatJID     string // canonical chat of the peer
	Name        string // peer display name; "" when unknown
	Direction   string // "incoming" | "outgoing"
	State       string // voip state name ("idle", "ringing", "active", ...)
	InputID     string // selected audio input device
	OutputID    string // selected audio output device
	Video       bool   // call is a video call (or was upgraded to one)
	VideoActive bool   // the peer's camera is currently on
	Muted       bool   // our microphone is muted
	CameraOn    bool   // our camera is on and sent to the peer
	CameraError bool   // our camera was asked for but could not be used
	VideoError  bool   // the peer sends video that we cannot show (no FFmpeg, decoder failed)
	MicError    bool   // no microphone could be opened: nobody hears us
	EndReason   string // CallEnd...: why the call is over, if there is more to say than that

	// CameraStarting: our camera will be on in a moment. After our screen was
	// shared in its place it comes on again by itself.
	CameraStarting bool

	Quality      string       // CallQuality...: how well we receive the others
	PeerMuted    bool         // in a call between two; else CallPerson.Muted
	PeerOnHold   bool         // in a call between two: they put it on hold
	SpeakerError bool         // no speaker could be opened: we hear nobody
	InputLost    bool         // the chosen microphone went away, the system's default is used
	OutputLost   bool         // the same for the speaker or headset
	HandRaised   bool         // our hand
	Sharing      bool         // we share our screen
	PeerSharing  bool         // in a call between two; else CallPerson.Sharing
	Waiting      []CallPerson // people who ask to be let in by us (a call link's waiting room)
	Second       *SecondCall  // rings while this call goes on
	// Group is set in a group call only. There Name is the group's name, or
	// the caller's when the call belongs to no group, and VideoActive says
	// that somebody's camera is on.
	Group *CallGroup
}

// WindowCommand is a request from outside the UI (the system tray) to show,
// hide or quit the application window. Append only.
type WindowCommand int

const (
	WindowShow WindowCommand = iota
	WindowHide
	WindowQuit
)
