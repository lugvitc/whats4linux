package gtkui

import (
	"errors"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Host is the facade extensions use to reach the UI. Every method runs on
// the GTK main thread; each is a no-op (or returns the zero value) when
// the part it needs is absent, as in component tests that build a lone
// ChatView or Sidebar.
type Host struct {
	c       *Context
	u       *ui       // nil outside a full UI
	chat    *ChatView // the conversation pane
	sidebar *Sidebar
	ext     map[string]any // per-Host extension state (Ext); main thread only
	jumps   uint64         // JumpToMessage calls (jumpOrToast: a newer jump supersedes)
}

// host returns the Context's Host, creating it on first use.
func (c *Context) host() *Host {
	if c == nil {
		return nil
	}
	if c.h == nil {
		c.h = &Host{c: c}
	}
	return c.h
}

// Host returns the UI facade of c.
func (c *Context) Host() *Host { return c.host() }

// prefs returns c's preferences state, creating it on first use.
func (c *Context) prefsState() *prefsState {
	if c.prefs == nil {
		c.prefs = newPrefsState()
	}
	return c.prefs
}

// Context returns the shared UI context.
func (h *Host) Context() *Context {
	if h == nil {
		return nil
	}
	return h.c
}

// Backend returns the backend (nil without one).
func (h *Host) Backend() model.Backend {
	if h == nil || h.c == nil {
		return nil
	}
	return h.c.Backend
}

// Window returns the application window (nil outside a full UI).
func (h *Host) Window() *gtk.Window {
	if h == nil || h.u == nil || h.u.window == nil {
		return nil
	}
	return &h.u.window.Window
}

// Toast shows a short in-app notice.
func (h *Host) Toast(text string) {
	if h != nil {
		h.c.toast(text)
	}
}

// SelfJID is our own JID ("" until known).
func (h *Host) SelfJID() string {
	if h == nil {
		return ""
	}
	if h.sidebar != nil && h.sidebar.selfJID != "" {
		return h.sidebar.selfJID
	}
	if h.chat != nil {
		if s := h.chat.ctl.selfJID.Load(); s != nil && s.session == h.chat.ctl.session.Load() {
			return s.jid
		}
	}
	return ""
}

// Name is the cached display name of jid (contact, sender or direct chat
// name; an unknown JID starts a background lookup).
func (h *Host) Name(jid string) (string, bool) {
	if h == nil || h.chat == nil {
		return "", false
	}
	return h.chat.ctl.nameOf(jid)
}

// namesGen is the names generation of the chat view (see
// BubbleBinding.Names); 0 without one.
func (h *Host) namesGen() uint64 {
	if h == nil || h.chat == nil {
		return 0
	}
	return h.chat.ctl.namesGen
}

// --- open chat ---

// OpenChat is the open chat (its latest list value when known).
func (h *Host) OpenChat() (model.Chat, bool) {
	if h == nil || h.chat == nil || !h.chat.ctl.isOpen {
		return model.Chat{}, false
	}
	chat := h.chat.ctl.chat
	if h.sidebar != nil {
		if c, ok := h.sidebar.list.chat(chat.ID); ok {
			return c, true
		}
	}
	return chat, true
}

// SelectChat opens chatID as if clicked in the chat list. A chat that is
// not in the list (a community sub-group, a member never messaged) gets a
// transient list entry named from the best known source (contacts, group
// metadata, else the JID) until another chat is selected or it receives a
// message. A channel is named the same way but gets no list entry and
// leaves the sidebar tab alone.
func (h *Host) SelectChat(chatID string) {
	if h == nil || strings.TrimSpace(chatID) == "" {
		return
	}
	h.SelectChatWith(model.Chat{ID: chatID})
}

// SelectChatWith is SelectChat with what the caller knows of the chat
// (name, kind, community parent) for the transient entry; a chat already
// in the list opens with its list value.
func (h *Host) SelectChatWith(chat model.Chat) {
	if h == nil || strings.TrimSpace(chat.ID) == "" {
		return
	}
	if h.sidebar != nil {
		h.sidebar.SelectOrAdd(chat)
		return
	}
	if h.chat != nil { // a lone chat view (tests)
		h.chat.Open(transientChat(chat))
	}
}

// Message returns a message of the loaded window of chatID.
func (h *Host) Message(chatID, id string) (model.Message, bool) {
	if h == nil || h.chat == nil {
		return model.Message{}, false
	}
	return h.chat.ctl.message(chatID, id)
}

// UpdateMessage replaces a loaded message with f(copy) and rebinds its
// row; it reports false when the message is not loaded.
func (h *Host) UpdateMessage(chatID, id string, f func(model.Message) model.Message) bool {
	if h == nil || h.chat == nil || f == nil {
		return false
	}
	return h.chat.ctl.updateMessage(chatID, id, f)
}

// RefreshOpenChat re-fetches the open chat's newest page and merges it.
func (h *Host) RefreshOpenChat() {
	if h != nil && h.chat != nil {
		h.chat.Refresh()
	}
}

// JumpToMessage scrolls to message id of chatID (opening the chat first
// if needed), paging in older history (at most maxJumpPages pages), and
// highlights it for 1.5 s. done (optional) reports whether it was found.
func (h *Host) JumpToMessage(chatID, id string, done func(found bool)) {
	h.jumpToMessage(chatID, id, done, false)
}

func (h *Host) jumpToMessage(chatID, id string, done func(found bool), animate bool) {
	if done == nil {
		done = func(bool) {}
	}
	if h != nil {
		h.jumps++
	}
	if h == nil || h.chat == nil || chatID == "" || id == "" {
		done(false)
		return
	}
	if h.chat.ChatID() != chatID {
		h.SelectChat(chatID)
		if h.chat.ChatID() != chatID {
			done(false)
			return
		}
	}
	h.chat.jumpTo(id, done, animate)
}

// ChatArea is the timeline widget (for drop targets).
func (h *Host) ChatArea() *gtk.Widget {
	if h == nil || h.chat == nil || h.chat.area == nil {
		return nil
	}
	return gtk.BaseWidget(h.chat.area)
}

// --- composer ---

// ComposerView is the composer's text view (paste/drop controllers).
func (h *Host) ComposerView() *gtk.TextView {
	if h == nil || h.chat == nil {
		return nil
	}
	return h.chat.input.view
}

// ComposerInsert inserts text at the cursor, then focuses the composer.
func (h *Host) ComposerInsert(text string) {
	if h == nil || h.chat == nil {
		return
	}
	h.chat.input.buf.InsertAtCursor(text)
	h.chat.input.focus()
}

// setComposerLocked disables (or enables again) the composer's input row
// for the open chat (composer_lock.go).
func (h *Host) setComposerLocked(on bool) {
	if h != nil && h.chat != nil {
		h.chat.input.setLocked(on)
	}
}

// composerLocked reports whether the composer's input row is disabled.
func (h *Host) composerLocked() bool {
	return h != nil && h.chat != nil && h.chat.input.locked
}

// ComposerFocus focuses the composer.
func (h *Host) ComposerFocus() {
	if h != nil && h.chat != nil {
		h.chat.input.focus()
	}
}

// SendOptions merges the options of the SendOptionSource accessories.
func (h *Host) SendOptions(chatID string) model.SendOptions {
	if h == nil || h.chat == nil {
		return model.SendOptions{}
	}
	return h.chat.sendOptionsOf(chatID)
}

// MarkSent tells the sources the outgoing message took their options.
func (h *Host) MarkSent(chatID string) {
	if h == nil || h.chat == nil {
		return
	}
	for _, s := range h.chat.input.acc.sources {
		s.Sent(chatID)
	}
}

// RefreshSendState re-evaluates whether Send is enabled (text or a send
// enabler, see registerSendEnabler).
func (h *Host) RefreshSendState() {
	if h != nil && h.chat != nil {
		h.chat.input.sync()
	}
}

// --- surfaces ---

// OpenSidePanel shows p right of the chat view, replacing the open one
// (its OnClose runs).
func (h *Host) OpenSidePanel(p SidePanel) {
	if h != nil && h.u != nil {
		h.u.panel.open(p)
	}
}

// CloseSidePanel closes the side panel if its ID is id ("" = any).
func (h *Host) CloseSidePanel(id string) {
	if h != nil && h.u != nil {
		h.u.panel.close(id)
	}
}

// SidePanelID is the open side panel's ID ("" = none).
func (h *Host) SidePanelID() string {
	if h == nil || h.u == nil {
		return ""
	}
	return h.u.panel.id()
}

// ShowPage shows p over the whole window (above the main page).
func (h *Host) ShowPage(p FullPage) {
	if h != nil && h.u != nil {
		h.u.fullPages.show(p)
	}
}

// ClosePage closes full page id.
func (h *Host) ClosePage(id string) {
	if h != nil && h.u != nil && id != "" {
		h.u.fullPages.close(id)
	}
}

// ShowContent shows p in the right pane until a chat opens.
func (h *Host) ShowContent(p ContentPage) {
	if h != nil && h.u != nil {
		h.u.contentPage.show(p)
	}
}

// chatCovered reports whether the open chat is hidden: a full page is up
// or the content pane shows something else (a content page such as the
// Starred messages list or a community home). Escape for the chat's
// composer (cancel a reply or an edit) must not act unseen then: the
// page's own Escape runs after it (shortcuts run in ID order). Without a
// window nothing covers the chat.
func (h *Host) chatCovered() bool {
	if h == nil || h.u == nil {
		return false
	}
	if h.u.fullPages != nil && h.u.fullPages.top() != "" {
		return true
	}
	return h.u.content != nil && h.u.content.VisibleChildName() != contentChat
}

// CloseContent closes content page id ("" = any).
func (h *Host) CloseContent(id string) {
	if h != nil && h.u != nil {
		h.u.contentPage.close(id)
	}
}

// --- appearance and preferences ---

// Prefs is the last applied settings (model.DefaultSettings until then).
func (h *Host) Prefs() model.Settings {
	if h == nil || h.c == nil {
		return model.DefaultSettings()
	}
	return h.c.prefsState().get()
}

// ApplyPrefs applies s: theme (unless --theme forced one), close-to-tray,
// Enter-to-send and language (used at the next start); listeners are
// notified.
func (h *Host) ApplyPrefs(s model.Settings) {
	if h == nil || h.c == nil {
		return
	}
	if h.u != nil {
		h.u.applyPrefs(s)
	}
	if h.chat != nil {
		h.chat.input.sync()
	}
	h.c.prefsState().set(s)
}

// OnPrefsChanged calls f after every ApplyPrefs; stop removes it.
func (h *Host) OnPrefsChanged(f func(model.Settings)) (stop func()) {
	if h == nil || h.c == nil {
		return func() {}
	}
	return h.c.prefsState().listen(f)
}

// SetCSSLayer installs css as the named user layer above the app CSS
// ("" removes it). A stylesheet with parse errors is rejected and the old
// layer kept. An installed layer keeps its rank (SetCSSLayerAt); a new
// one gets rank 0.
func (h *Host) SetCSSLayer(name, css string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("css layer: empty name")
	}
	if h == nil || h.u == nil || h.u.css == nil {
		return nil
	}
	return h.u.css.setLayer(name, css)
}

// SetCSSLayerAt is SetCSSLayer at an explicit rank: user layers are
// ordered by rank, lowest first (a higher rank wins), and within a rank in
// the order they were first set.
func (h *Host) SetCSSLayerAt(name, css string, rank int) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("css layer: empty name")
	}
	if h == nil || h.u == nil || h.u.css == nil {
		return nil
	}
	return h.u.css.setLayerAt(name, css, rank)
}
