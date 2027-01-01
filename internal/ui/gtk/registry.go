package gtkui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The extension registry: milestone files add bubble parts, message
// actions, header actions, banners, composer accessories, sidebar tabs,
// menu items and footers, shortcuts, event handlers, startup hooks and
// screenshot actions from their package init() (or explicit calls before
// Run). newUI freezes the registry; from then on it is read-only and used
// on the GTK main thread only.
//
// Registration after the freeze panics; so do duplicate IDs, empty IDs,
// nil callbacks and two SlotContent parts for one MessageKind. Lists are
// ordered by (Order, ID).
//
// User-visible strings in registrations (Label, Tooltip, Title,
// SearchPlaceholder) are msgids: the English source strings, never
// pre-translated. The UI passes them through i18n.T when it renders them,
// so a language change (applied at the next start) and the catalogs see
// one msgid per string. A string with no catalog entry (a contact's
// name in a panel title) shows unchanged.
//
// Every registered callback runs contained: a panic is logged with its
// stack and treated as "nothing happened" (Visible → false, New → no
// part, Bind → hidden, enabler → false, interceptor → not handled).

// eventHandler is one registerEventHandler entry.
type eventHandler struct {
	id string
	fn func(h *Host, ev model.Event)
}

// startupHook is one registerStartup entry.
type startupHook struct {
	id string
	fn func(h *Host)
}

// extensionRegistry holds every registration. The zero value is not
// usable; see newExtensionRegistry.
type extensionRegistry struct {
	frozen bool

	bubbleParts   []BubblePartSpec
	contentKinds  map[model.MessageKind]string // SlotContent part per kind
	msgActions    []MessageAction
	headerActions []HeaderAction
	titleActivate func(h *Host, chat model.Chat)
	banners       []ChatBannerSpec
	composer      []ComposerAccessorySpec
	tabs          []SidebarTabSpec
	menuItems     []SidebarMenuItem
	footers       []SidebarFooterSpec
	shortcuts     []Shortcut
	events        map[model.EventType][]eventHandler
	startup       []startupHook
	shots         map[string]func(h *Host, done func(error))
	interceptors  []sendInterceptor
	enablers      []func(chatID string) bool
	attachItems   []AttachMenuItem
	systemRows    map[model.MessageKind]SystemRowFactory
	frozenHooks   []func()
	lockListeners []startupHook // registerSendLockListener (composer_lock.go)
	callActions   []CallAction  // call_extras.go
	callLines     []CallLine

	ids map[string]map[string]struct{} // category → IDs taken
}

func newExtensionRegistry() *extensionRegistry {
	return &extensionRegistry{
		contentKinds: map[model.MessageKind]string{},
		events:       map[model.EventType][]eventHandler{},
		shots:        map[string]func(*Host, func(error)){},
		ids:          map[string]map[string]struct{}{},
	}
}

// extensions is the process-wide registry (tests swap it with
// isolateExtensions).
var extensions = newExtensionRegistry()

// freezeExtensions ends registration (newUI): the onExtensionsFrozen
// hooks run first (they may still register), then the registry is
// read-only.
func freezeExtensions() {
	r := extensions
	if r.frozen {
		return
	}
	for len(r.frozenHooks) > 0 {
		hooks := r.frozenHooks
		r.frozenHooks = nil
		for i, f := range hooks {
			safeCall(fmt.Sprintf("extensions-frozen hook %d", i), f)
		}
	}
	r.frozen = true
}

// extensionsFrozen reports whether the UI started (registration over).
func extensionsFrozen() bool { return extensions.frozen }

// onExtensionsFrozen runs f once, right before the registry freezes (in
// newUI, in registration order; f may still register extensions, e.g.
// derived from what others registered). After the freeze f runs at once.
func onExtensionsFrozen(f func()) {
	if f == nil {
		panic("gtkui: onExtensionsFrozen with a nil callback")
	}
	if extensions.frozen {
		safeCall("extensions-frozen hook", f)
		return
	}
	extensions.frozenHooks = append(extensions.frozenHooks, f)
}

// claim checks the common rules and reserves id in category.
func (r *extensionRegistry) claim(category, id string, callbacks ...bool) {
	if r.frozen {
		panic(fmt.Sprintf("gtkui: %s %q registered after the UI started", category, id))
	}
	if strings.TrimSpace(id) == "" {
		panic(fmt.Sprintf("gtkui: %s with an empty ID", category))
	}
	for _, ok := range callbacks {
		if !ok {
			panic(fmt.Sprintf("gtkui: %s %q has a nil callback", category, id))
		}
	}
	taken := r.ids[category]
	if taken == nil {
		taken = map[string]struct{}{}
		r.ids[category] = taken
	}
	if _, dup := taken[id]; dup {
		panic(fmt.Sprintf("gtkui: duplicate %s %q", category, id))
	}
	taken[id] = struct{}{}
}

// insertOrdered inserts v into a list sorted by (order, id).
func insertOrdered[T any](list []T, v T, key func(T) (int, string)) []T {
	o, id := key(v)
	i := slices.IndexFunc(list, func(e T) bool {
		eo, eid := key(e)
		return eo > o || (eo == o && eid > id)
	})
	if i < 0 {
		return append(list, v)
	}
	return slices.Insert(list, i, v)
}

func registerBubblePart(s BubblePartSpec) { extensions.addBubblePart(s) }

func (r *extensionRegistry) addBubblePart(s BubblePartSpec) {
	if s.Slot < SlotQuote || s.Slot > SlotSide {
		panic(fmt.Sprintf("gtkui: bubble part %q has an unknown slot %d", s.ID, s.Slot))
	}
	if s.Slot == SlotContent {
		if len(s.Kinds) == 0 {
			panic(fmt.Sprintf("gtkui: SlotContent part %q lists no kinds", s.ID))
		}
		for _, k := range s.Kinds {
			if other, ok := r.contentKinds[k]; ok && other != s.ID {
				panic(fmt.Sprintf("gtkui: SlotContent parts %q and %q both render kind %d", other, s.ID, k))
			}
		}
	}
	r.claim("bubble part", s.ID, s.New != nil)
	if s.Slot == SlotContent {
		for _, k := range s.Kinds {
			r.contentKinds[k] = s.ID
		}
	}
	s.Kinds = slices.Clone(s.Kinds)
	r.bubbleParts = insertOrdered(r.bubbleParts, s, func(p BubblePartSpec) (int, string) { return p.Order, p.ID })
}

func registerMessageAction(a MessageAction) { extensions.addMessageAction(a) }

func (r *extensionRegistry) addMessageAction(a MessageAction) {
	if a.DoubleClick && slices.ContainsFunc(r.msgActions, func(o MessageAction) bool { return o.DoubleClick }) {
		panic(fmt.Sprintf("gtkui: message action %q: only one action may run on double-click", a.ID))
	}
	r.claim("message action", a.ID, a.Activate != nil)
	r.msgActions = insertOrdered(r.msgActions, a, func(m MessageAction) (int, string) { return m.Order, m.ID })
}

func registerHeaderAction(a HeaderAction) { extensions.addHeaderAction(a) }

func (r *extensionRegistry) addHeaderAction(a HeaderAction) {
	r.claim("header action", a.ID, a.Activate != nil)
	r.headerActions = insertOrdered(r.headerActions, a, func(h HeaderAction) (int, string) { return h.Order, h.ID })
}

// registerHeaderTitleActivate makes the chat header's avatar and title
// clickable (ChatHeader.tsx onClick → chat info). At most one.
func registerHeaderTitleActivate(f func(h *Host, chat model.Chat)) {
	extensions.setTitleActivate(f)
}

func (r *extensionRegistry) setTitleActivate(f func(h *Host, chat model.Chat)) {
	r.claim("header title activation", "title", f != nil)
	r.titleActivate = f
}

func registerChatBanner(s ChatBannerSpec) { extensions.addChatBanner(s) }

func (r *extensionRegistry) addChatBanner(s ChatBannerSpec) {
	r.claim("chat banner", s.ID, s.New != nil)
	r.banners = insertOrdered(r.banners, s, func(b ChatBannerSpec) (int, string) { return b.Order, b.ID })
}

func registerComposerAccessory(s ComposerAccessorySpec) { extensions.addComposerAccessory(s) }

func (r *extensionRegistry) addComposerAccessory(s ComposerAccessorySpec) {
	if s.Slot < ComposerLeft || s.Slot > ComposerAbove {
		panic(fmt.Sprintf("gtkui: composer accessory %q has an unknown slot %d", s.ID, s.Slot))
	}
	r.claim("composer accessory", s.ID, s.New != nil)
	r.composer = insertOrdered(r.composer, s, func(c ComposerAccessorySpec) (int, string) { return c.Order, c.ID })
}

func registerSidebarTab(s SidebarTabSpec) { extensions.addSidebarTab(s) }

func (r *extensionRegistry) addSidebarTab(s SidebarTabSpec) {
	if s.ID == tabChats {
		panic(fmt.Sprintf("gtkui: sidebar tab %q is built in", s.ID))
	}
	r.claim("sidebar tab", s.ID, s.New != nil)
	r.tabs = insertOrdered(r.tabs, s, func(t SidebarTabSpec) (int, string) { return t.Order, t.ID })
}

func registerSidebarMenuItem(it SidebarMenuItem) { extensions.addSidebarMenuItem(it) }

func (r *extensionRegistry) addSidebarMenuItem(it SidebarMenuItem) {
	if it.ID == menuItemLogout {
		panic(fmt.Sprintf("gtkui: sidebar menu item %q is built in", it.ID))
	}
	r.claim("sidebar menu item", it.ID, it.Activate != nil)
	r.menuItems = insertOrdered(r.menuItems, it, func(m SidebarMenuItem) (int, string) { return m.Order, m.ID })
}

func registerSidebarFooter(s SidebarFooterSpec) { extensions.addSidebarFooter(s) }

func (r *extensionRegistry) addSidebarFooter(s SidebarFooterSpec) {
	r.claim("sidebar footer", s.ID, s.New != nil)
	r.footers = insertOrdered(r.footers, s, func(f SidebarFooterSpec) (int, string) { return f.Order, f.ID })
}

func registerShortcut(s Shortcut) { extensions.addShortcut(s) }

func (r *extensionRegistry) addShortcut(s Shortcut) {
	if strings.TrimSpace(s.Trigger) == "" {
		panic(fmt.Sprintf("gtkui: shortcut %q has no trigger", s.ID))
	}
	r.claim("shortcut", s.ID, s.Activate != nil)
	r.shortcuts = insertOrdered(r.shortcuts, s, func(x Shortcut) (int, string) { return 0, x.ID })
}

// registerEventHandler runs fn for every event of type t, after the
// built-in routing (handlers of one type run in ID order).
func registerEventHandler(t model.EventType, id string, fn func(h *Host, ev model.Event)) {
	extensions.addEventHandler(t, id, fn)
}

func (r *extensionRegistry) addEventHandler(t model.EventType, id string, fn func(h *Host, ev model.Event)) {
	r.claim(fmt.Sprintf("event handler (type %d)", t), id, fn != nil)
	r.events[t] = insertOrdered(r.events[t], eventHandler{id, fn}, func(e eventHandler) (int, string) { return 0, e.id })
}

// registerStartup runs fn once, after the window is built and the backend
// started (in ID order).
func registerStartup(id string, fn func(h *Host)) { extensions.addStartup(id, fn) }

func (r *extensionRegistry) addStartup(id string, fn func(h *Host)) {
	r.claim("startup hook", id, fn != nil)
	r.startup = insertOrdered(r.startup, startupHook{id, fn}, func(s startupHook) (int, string) { return 0, s.id })
}

// registerScreenshotAction names a UI state for --show: fn drives the UI
// there and calls done (once) when it is on screen, or with an error.
func registerScreenshotAction(name string, fn func(h *Host, done func(error))) {
	extensions.addScreenshotAction(name, fn)
}

func (r *extensionRegistry) addScreenshotAction(name string, fn func(h *Host, done func(error))) {
	r.claim("screenshot action", name, fn != nil)
	r.shots[name] = fn
}

// ScreenshotActions lists the names accepted by Options.Show, sorted.
func ScreenshotActions() []string {
	names := make([]string, 0, len(extensions.shots))
	for n := range extensions.shots {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// ValidShow reports whether name is an accepted Options.Show value.
func ValidShow(name string) bool {
	if name == "" {
		return true
	}
	_, ok := extensions.shots[name]
	return ok
}

// bubblePartsFor returns the registered parts of slot (in order).
func (r *extensionRegistry) bubblePartsFor(slot BubbleSlot) []BubblePartSpec {
	var out []BubblePartSpec
	for _, p := range r.bubbleParts {
		if p.Slot == slot {
			out = append(out, p)
		}
	}
	return out
}

// composerFor returns the registered accessories of slot (in order).
func (r *extensionRegistry) composerFor(slot ComposerSlot) []ComposerAccessorySpec {
	var out []ComposerAccessorySpec
	for _, c := range r.composer {
		if c.Slot == slot {
			out = append(out, c)
		}
	}
	return out
}

// sendInterceptor is one registerSendInterceptor entry.
type sendInterceptor struct {
	prio int
	seq  int // registration order breaks priority ties
	f    SendInterceptor
}

// registerSendInterceptor consults f, in ascending prio order (ties in
// registration order), before the default send path; the first one that
// reports handled owns the send (see SendInterceptor). f runs on the main
// thread with the open chat, the composer text as typed (possibly blank
// when a send enabler enabled Send) and the accessories' options.
func registerSendInterceptor(prio int, f SendInterceptor) { extensions.addSendInterceptor(prio, f) }

func (r *extensionRegistry) addSendInterceptor(prio int, f SendInterceptor) {
	r.claim("send interceptor", fmt.Sprintf("#%d", len(r.interceptors)), f != nil)
	si := sendInterceptor{prio: prio, seq: len(r.interceptors), f: f}
	i := slices.IndexFunc(r.interceptors, func(o sendInterceptor) bool { return o.prio > prio })
	if i < 0 {
		r.interceptors = append(r.interceptors, si)
	} else {
		r.interceptors = slices.Insert(r.interceptors, i, si)
	}
}

// registerSendEnabler lets an accessory enable Send with an empty text
// (an attachment preview): Send is enabled when the text is non-blank or
// any enabler returns true for the open chat. Host.RefreshSendState
// re-evaluates the enablers.
func registerSendEnabler(f func(chatID string) bool) { extensions.addSendEnabler(f) }

func (r *extensionRegistry) addSendEnabler(f func(chatID string) bool) {
	r.claim("send enabler", fmt.Sprintf("#%d", len(r.enablers)), f != nil)
	r.enablers = append(r.enablers, f)
}

// registerAttachMenuItem adds an entry to the composer's attach menu
// (ChatInput.tsx attachment menu: Photos & videos, Document, Poll,
// Contact). Without items the attach icon stays decorative.
func registerAttachMenuItem(item AttachMenuItem) { extensions.addAttachMenuItem(item) }

func (r *extensionRegistry) addAttachMenuItem(item AttachMenuItem) {
	r.claim("attach menu item", item.ID, item.Activate != nil)
	r.attachItems = insertOrdered(r.attachItems, item, func(a AttachMenuItem) (int, string) { return a.Order, a.ID })
}

// sendEnabled reports whether any enabler enables Send for chatID.
func (r *extensionRegistry) sendEnabled(chatID string) bool {
	for i, f := range r.enablers {
		on := false
		safeCall(fmt.Sprintf("send enabler %d", i), func() { on = f(chatID) })
		if on {
			return true
		}
	}
	return false
}

// SystemRowFactory renders a system/notice message ("X pinned a message")
// as the content of a centred timeline pill (like the date separator).
type SystemRowFactory func(h *Host, m model.Message) gtk.Widgetter

// registerSystemRow routes messages of kind to factory: their timeline
// rows are centred notice pills instead of bubbles. At most one factory
// per kind.
func registerSystemRow(kind model.MessageKind, factory SystemRowFactory) {
	extensions.addSystemRow(kind, factory)
}

func (r *extensionRegistry) addSystemRow(kind model.MessageKind, factory SystemRowFactory) {
	r.claim("system row", fmt.Sprintf("kind %d", kind), factory != nil)
	if r.systemRows == nil {
		r.systemRows = map[model.MessageKind]SystemRowFactory{}
	}
	r.systemRows[kind] = factory
}

// systemRowFor returns the factory rendering m, if any (deleted messages
// keep their bubble).
func (r *extensionRegistry) systemRowFor(m *model.Message) (SystemRowFactory, bool) {
	if m == nil || len(r.systemRows) == 0 || m.Deleted || m.Kind == model.KindDeleted {
		return nil, false
	}
	if m.Kind == model.KindCall {
		return nil, false
	}
	f, ok := r.systemRows[m.Kind]
	return f, ok
}
