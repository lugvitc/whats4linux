package gtkui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// mustPanic runs f and fails unless it panics with a message containing
// want.
func mustPanic(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		t.Helper()
		r := recover()
		if r == nil {
			t.Fatalf("no panic, want one containing %q", want)
		}
		if msg, _ := r.(string); !strings.Contains(msg, want) {
			t.Fatalf("panic %v, want one containing %q", r, want)
		}
	}()
	f()
}

func newPart(*Host) BubblePart                    { return nil }
func newBanner(*Host) ChatBanner                  { return nil }
func newAcc(*Host) ComposerAccessory              { return nil }
func newTab(*Host) SidebarTab                     { return nil }
func newFooter(*Host) gtk.Widgetter               { return nil }
func noAction(MessageActionCtx)                   {}
func noHeader(*Host, model.Chat)                  {}
func noMenu(*Host)                                {}
func noShortcut(*Host) bool                       { return false }
func noEvent(*Host, model.Event)                  {}
func noShot(*Host, func(error))                   {}
func noAttach(*Host, string)                      {}
func noSystem(*Host, model.Message) gtk.Widgetter { return nil }

func TestRegistryOrder(t *testing.T) {
	isolateExtensions(t)
	registerBubblePart(BubblePartSpec{ID: "b", Slot: SlotQuote, Order: 2, New: newPart})
	registerBubblePart(BubblePartSpec{ID: "a", Slot: SlotQuote, Order: 2, New: newPart})
	registerBubblePart(BubblePartSpec{ID: "z", Slot: SlotOverhang, Order: 1, New: newPart})
	registerBubblePart(BubblePartSpec{ID: "c", Slot: SlotQuote, Order: -5, New: newPart})
	var ids []string
	for _, p := range extensions.bubbleParts {
		ids = append(ids, p.ID)
	}
	if want := []string{"c", "z", "a", "b"}; !slices.Equal(ids, want) {
		t.Fatalf("bubble parts %v, want %v", ids, want)
	}
	ids = nil
	for _, p := range extensions.bubblePartsFor(SlotQuote) {
		ids = append(ids, p.ID)
	}
	if want := []string{"c", "a", "b"}; !slices.Equal(ids, want) {
		t.Fatalf("quote parts %v, want %v", ids, want)
	}

	registerMessageAction(MessageAction{ID: "delete", Order: 90, Activate: noAction})
	registerMessageAction(MessageAction{ID: "reply", Order: 10, Activate: noAction})
	registerMessageAction(MessageAction{ID: "copy", Order: 10, Activate: noAction})
	if got := actionIDs(extensions.msgActions); !slices.Equal(got, []string{"copy", "reply", "delete"}) {
		t.Fatalf("actions %v", got)
	}

	registerComposerAccessory(ComposerAccessorySpec{ID: "reply", Slot: ComposerAbove, Order: 1, New: newAcc})
	registerComposerAccessory(ComposerAccessorySpec{ID: "emoji", Slot: ComposerLeft, New: newAcc})
	registerComposerAccessory(ComposerAccessorySpec{ID: "preview", Slot: ComposerAbove, Order: 0, New: newAcc})
	var acc []string
	for _, a := range extensions.composerFor(ComposerAbove) {
		acc = append(acc, a.ID)
	}
	if !slices.Equal(acc, []string{"preview", "reply"}) {
		t.Fatalf("above accessories %v", acc)
	}

	registerEventHandler(model.EventReaction, "z", noEvent)
	registerEventHandler(model.EventReaction, "a", noEvent)
	registerEventHandler(model.EventPinsChanged, "a", noEvent) // same ID, other type: fine
	if got := extensions.events[model.EventReaction]; got[0].id != "a" || got[1].id != "z" {
		t.Fatalf("handlers %v %v", got[0].id, got[1].id)
	}

	registerStartup("b", func(*Host) {})
	registerStartup("a", func(*Host) {})
	if extensions.startup[0].id != "a" {
		t.Fatal("startup hooks not in ID order")
	}

	registerAttachMenuItem(AttachMenuItem{ID: "poll", Order: 30, Activate: noAttach})
	registerAttachMenuItem(AttachMenuItem{ID: "doc", Order: 20, Activate: noAttach})
	registerAttachMenuItem(AttachMenuItem{ID: "photos", Order: 10, Activate: noAttach})
	var items []string
	for _, it := range extensions.attachItems {
		items = append(items, it.ID)
	}
	if !slices.Equal(items, []string{"photos", "doc", "poll"}) {
		t.Fatalf("attach items %v", items)
	}

	registerSidebarTab(SidebarTabSpec{ID: "status", Order: 30, New: newTab})
	registerSidebarTab(SidebarTabSpec{ID: "communities", Order: 10, New: newTab})
	var tabs []string
	for _, s := range tabSpecs(extensions.tabs) {
		tabs = append(tabs, s.ID)
	}
	if !slices.Equal(tabs, []string{"chats", "communities", "status"}) {
		t.Fatalf("tabs %v", tabs)
	}

	registerSidebarMenuItem(SidebarMenuItem{ID: "settings", Order: 50, Activate: noMenu})
	registerSidebarMenuItem(SidebarMenuItem{ID: "about", Order: 200, Activate: noMenu})
	var menu []string
	for _, it := range headerMenuItems(extensions.menuItems) {
		menu = append(menu, it.ID)
	}
	if !slices.Equal(menu, []string{"settings", "logout", "about"}) {
		t.Fatalf("menu %v", menu)
	}

	registerSidebarFooter(SidebarFooterSpec{ID: "call", New: newFooter})
	registerChatBanner(ChatBannerSpec{ID: "pins", New: newBanner})
	registerHeaderAction(HeaderAction{ID: "search", Order: 5, Activate: noHeader})
	registerShortcut(Shortcut{ID: "zoom", Trigger: "<Control>plus", Activate: noShortcut})
	registerHeaderTitleActivate(noHeader)
	registerScreenshotAction("b-shot", noShot)
	registerScreenshotAction("a-shot", noShot)
	if got := ScreenshotActions(); !slices.Equal(got, []string{"a-shot", "b-shot"}) {
		t.Fatalf("screenshot actions %v", got)
	}
	registerSystemRow(model.KindUnsupported, noSystem)
	if _, ok := extensions.systemRowFor(&model.Message{Kind: model.KindUnsupported}); !ok {
		t.Fatal("system row not found")
	}
	if _, ok := extensions.systemRowFor(&model.Message{Kind: model.KindText}); ok {
		t.Fatal("text routed to a system row")
	}
	if _, ok := extensions.systemRowFor(nil); ok {
		t.Fatal("nil message routed")
	}
}

func actionIDs(as []MessageAction) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.ID)
	}
	return out
}

func TestHeaderEntries(t *testing.T) {
	ids := func(es []headerEntry) (out []string) {
		for _, e := range es {
			id := e.id
			if e.builtin {
				id += "*"
			}
			out = append(out, id)
		}
		return
	}
	if got := ids(headerEntries(nil)); !slices.Equal(got, []string{"call*", "info*"}) {
		t.Fatalf("defaults %v", got)
	}
	got := ids(headerEntries([]HeaderAction{
		{ID: "info", Order: 20}, {ID: "search", Order: 15}, {ID: "menu", Order: 30}, {ID: "a", Order: 15},
	}))
	if want := []string{"call*", "a", "search", "info", "menu"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// A replacement may move the built-in.
	if got := ids(headerEntries([]HeaderAction{{ID: "call", Order: 99}})); !slices.Equal(got, []string{"info*", "call"}) {
		t.Fatalf("moved call: %v", got)
	}
	// One icon size for every entry (the menu's was 20 px: a smaller
	// button, see TestChatHeaderButtonsEqual).
	if chatHeaderIconSize != 22 {
		t.Fatal("header icon size")
	}
}

func TestRegistryDuplicates(t *testing.T) {
	isolateExtensions(t)
	cases := []struct {
		name string
		f    func()
	}{
		{"bubble part", func() { registerBubblePart(BubblePartSpec{ID: "x", Slot: SlotQuote, New: newPart}) }},
		{"message action", func() { registerMessageAction(MessageAction{ID: "x", Activate: noAction}) }},
		{"header action", func() { registerHeaderAction(HeaderAction{ID: "x", Activate: noHeader}) }},
		{"chat banner", func() { registerChatBanner(ChatBannerSpec{ID: "x", New: newBanner}) }},
		{"composer accessory", func() { registerComposerAccessory(ComposerAccessorySpec{ID: "x", New: newAcc}) }},
		{"sidebar tab", func() { registerSidebarTab(SidebarTabSpec{ID: "x", New: newTab}) }},
		{"sidebar menu item", func() { registerSidebarMenuItem(SidebarMenuItem{ID: "x", Activate: noMenu}) }},
		{"sidebar footer", func() { registerSidebarFooter(SidebarFooterSpec{ID: "x", New: newFooter}) }},
		{"shortcut", func() { registerShortcut(Shortcut{ID: "x", Trigger: "F1", Activate: noShortcut}) }},
		{"event handler", func() { registerEventHandler(model.EventCall, "x", noEvent) }},
		{"startup hook", func() { registerStartup("x", func(*Host) {}) }},
		{"screenshot action", func() { registerScreenshotAction("x", noShot) }},
		{"attach menu item", func() { registerAttachMenuItem(AttachMenuItem{ID: "x", Activate: noAttach}) }},
		{"system row", func() { registerSystemRow(model.KindPoll, noSystem) }},
		{"header title activation", func() { registerHeaderTitleActivate(noHeader) }},
	}
	for _, c := range cases {
		c.f()
		mustPanic(t, "duplicate "+c.name, c.f)
	}
	// Built-in IDs are taken.
	mustPanic(t, "built in", func() { registerSidebarTab(SidebarTabSpec{ID: "chats", New: newTab}) })
	mustPanic(t, "built in", func() { registerSidebarMenuItem(SidebarMenuItem{ID: "logout", Activate: noMenu}) })
	// Only one double-click action.
	registerMessageAction(MessageAction{ID: "reply", DoubleClick: true, Activate: noAction})
	mustPanic(t, "double-click", func() {
		registerMessageAction(MessageAction{ID: "react", DoubleClick: true, Activate: noAction})
	})
}

func TestRegistryFrozen(t *testing.T) {
	isolateExtensions(t)
	freezeExtensions()
	for _, f := range []func(){
		func() { registerBubblePart(BubblePartSpec{ID: "x", Slot: SlotQuote, New: newPart}) },
		func() { registerMessageAction(MessageAction{ID: "x", Activate: noAction}) },
		func() { registerHeaderAction(HeaderAction{ID: "x", Activate: noHeader}) },
		func() { registerHeaderTitleActivate(noHeader) },
		func() { registerChatBanner(ChatBannerSpec{ID: "x", New: newBanner}) },
		func() { registerComposerAccessory(ComposerAccessorySpec{ID: "x", New: newAcc}) },
		func() { registerSidebarTab(SidebarTabSpec{ID: "x", New: newTab}) },
		func() { registerSidebarMenuItem(SidebarMenuItem{ID: "x", Activate: noMenu}) },
		func() { registerSidebarFooter(SidebarFooterSpec{ID: "x", New: newFooter}) },
		func() { registerShortcut(Shortcut{ID: "x", Trigger: "F1", Activate: noShortcut}) },
		func() { registerEventHandler(model.EventCall, "x", noEvent) },
		func() { registerStartup("x", func(*Host) {}) },
		func() { registerScreenshotAction("x", noShot) },
		func() { registerSendInterceptor(0, func(*Host, SendRequest, func(bool)) bool { return false }) },
		func() { registerSendEnabler(func(string) bool { return false }) },
		func() { registerAttachMenuItem(AttachMenuItem{ID: "x", Activate: noAttach}) },
		func() { registerSystemRow(model.KindPoll, noSystem) },
	} {
		mustPanic(t, "after the UI started", f)
	}
}

func TestRegistryNilCallbacks(t *testing.T) {
	isolateExtensions(t)
	for _, f := range []func(){
		func() { registerBubblePart(BubblePartSpec{ID: "x", Slot: SlotQuote}) },
		func() { registerMessageAction(MessageAction{ID: "x"}) },
		func() { registerHeaderAction(HeaderAction{ID: "x"}) },
		func() { registerHeaderTitleActivate(nil) },
		func() { registerChatBanner(ChatBannerSpec{ID: "x"}) },
		func() { registerComposerAccessory(ComposerAccessorySpec{ID: "x"}) },
		func() { registerSidebarTab(SidebarTabSpec{ID: "x"}) },
		func() { registerSidebarMenuItem(SidebarMenuItem{ID: "x"}) },
		func() { registerSidebarFooter(SidebarFooterSpec{ID: "x"}) },
		func() { registerShortcut(Shortcut{ID: "x", Trigger: "F1"}) },
		func() { registerEventHandler(model.EventCall, "x", nil) },
		func() { registerStartup("x", nil) },
		func() { registerScreenshotAction("x", nil) },
		func() { registerSendInterceptor(0, nil) },
		func() { registerSendEnabler(nil) },
		func() { registerAttachMenuItem(AttachMenuItem{ID: "x"}) },
		func() { registerSystemRow(model.KindPoll, nil) },
	} {
		mustPanic(t, "nil callback", f)
	}
	for _, f := range []func(){
		func() { registerBubblePart(BubblePartSpec{Slot: SlotQuote, New: newPart}) },
		func() { registerMessageAction(MessageAction{ID: "  ", Activate: noAction}) },
		func() { registerEventHandler(model.EventCall, "", noEvent) },
		func() { registerStartup("", func(*Host) {}) },
		func() { registerScreenshotAction("", noShot) },
		func() { registerAttachMenuItem(AttachMenuItem{Activate: noAttach}) },
	} {
		mustPanic(t, "empty ID", f)
	}
	mustPanic(t, "no trigger", func() { registerShortcut(Shortcut{ID: "x", Activate: noShortcut}) })
	mustPanic(t, "unknown slot", func() { registerBubblePart(BubblePartSpec{ID: "y", Slot: 99, New: newPart}) })
	mustPanic(t, "unknown slot", func() { registerBubblePart(BubblePartSpec{ID: "y", Slot: -1, New: newPart}) })
	mustPanic(t, "unknown slot", func() {
		registerComposerAccessory(ComposerAccessorySpec{ID: "y", Slot: 7, New: newAcc})
	})
}

func TestContentKindConflict(t *testing.T) {
	isolateExtensions(t)
	mustPanic(t, "lists no kinds", func() {
		registerBubblePart(BubblePartSpec{ID: "media", Slot: SlotContent, New: newPart})
	})
	registerBubblePart(BubblePartSpec{ID: "media", Slot: SlotContent, Kinds: []model.MessageKind{model.KindImage, model.KindVideo}, New: newPart})
	mustPanic(t, "both render kind", func() {
		registerBubblePart(BubblePartSpec{ID: "video", Slot: SlotContent, Kinds: []model.MessageKind{model.KindVideo}, New: newPart})
	})
	// Not reserved by the failed registration.
	registerBubblePart(BubblePartSpec{ID: "video", Slot: SlotContent, Kinds: []model.MessageKind{model.KindAudio}, New: newPart})
	// Other slots may share kinds.
	registerBubblePart(BubblePartSpec{ID: "quote", Slot: SlotQuote, Kinds: []model.MessageKind{model.KindImage}, New: newPart})
	if extensions.contentKinds[model.KindVideo] != "media" || extensions.contentKinds[model.KindAudio] != "video" {
		t.Fatalf("content kinds %v", extensions.contentKinds)
	}
	// The spec's kinds are copied.
	kinds := []model.MessageKind{model.KindPoll}
	registerBubblePart(BubblePartSpec{ID: "poll", Slot: SlotContent, Kinds: kinds, New: newPart})
	kinds[0] = model.KindText
	if extensions.contentKinds[model.KindText] != "" {
		t.Fatal("caller's slice aliased")
	}
}

func TestBubblePartApplies(t *testing.T) {
	img := BubblePartSpec{Kinds: []model.MessageKind{model.KindImage}}
	all := BubblePartSpec{}
	if !img.appliesTo(model.Message{Kind: model.KindImage}) || img.appliesTo(model.Message{Kind: model.KindText}) {
		t.Fatal("kinds filter")
	}
	if !all.appliesTo(model.Message{Kind: model.KindText}) {
		t.Fatal("nil kinds = every kind")
	}
	if all.appliesTo(model.Message{Kind: model.KindText, Deleted: true}) || all.appliesTo(model.Message{Kind: model.KindDeleted}) {
		t.Fatal("deleted messages bind no parts")
	}
}

func TestVisibleMessageActions(t *testing.T) {
	mine := func(a MessageActionCtx) bool { return a.Msg.FromMe }
	never := func(MessageActionCtx) bool { return false }
	all := []MessageAction{
		{ID: "reply", DoubleClick: true, Visible: func(a MessageActionCtx) bool { return !a.Msg.Deleted }},
		{ID: "copy"},
		{ID: "edit", Visible: mine},
		{ID: "hidden", Visible: never},
	}
	in := MessageActionCtx{Msg: model.Message{FromMe: false}}
	if got := actionIDs(visibleMessageActions(all, in)); !slices.Equal(got, []string{"reply", "copy"}) {
		t.Fatalf("incoming %v", got)
	}
	out := MessageActionCtx{Msg: model.Message{FromMe: true}}
	if got := actionIDs(visibleMessageActions(all, out)); !slices.Equal(got, []string{"reply", "copy", "edit"}) {
		t.Fatalf("outgoing %v", got)
	}
	if got := visibleMessageActions([]MessageAction{{ID: "h", Visible: never}}, in); len(got) != 0 {
		t.Fatalf("all hidden: %v", got)
	}
	if got := visibleMessageActions(nil, in); got != nil {
		t.Fatalf("none: %v", got)
	}
	if a, ok := doubleClickAction(all, in); !ok || a.ID != "reply" {
		t.Fatalf("double click %v %v", a.ID, ok)
	}
	if _, ok := doubleClickAction(all, MessageActionCtx{Msg: model.Message{Deleted: true}}); ok {
		t.Fatal("hidden double-click action ran")
	}
	if _, ok := doubleClickAction([]MessageAction{{ID: "copy"}}, in); ok {
		t.Fatal("no double-click action expected")
	}
	if _, ok := doubleClickAction([]MessageAction{{ID: "r", DoubleClick: true}}, in); !ok {
		t.Fatal("nil Visible double-click action")
	}
}

type optSource struct {
	opts  model.SendOptions
	sent  []string
	calls int
}

func (s *optSource) SendOptions(string) model.SendOptions { s.calls++; return s.opts }
func (s *optSource) Sent(chatID string)                   { s.sent = append(s.sent, chatID) }

func TestMergeSendOptions(t *testing.T) {
	if got := mergeSendOptions("c", nil); !got.IsZero() {
		t.Fatalf("no sources: %+v", got)
	}
	a, b, c := &optSource{}, &optSource{opts: model.SendOptions{QuotedID: "q1"}}, &optSource{opts: model.SendOptions{QuotedID: "q2"}}
	if got := mergeSendOptions("c", []SendOptionSource{a, b, c}); got.QuotedID != "q1" {
		t.Fatalf("got %+v, want the first non-empty", got)
	}
	if a.calls != 1 || c.calls != 1 {
		t.Fatal("every source is asked")
	}
	if got := mergeSendOptions("c", []SendOptionSource{a}); !got.IsZero() {
		t.Fatalf("empty source: %+v", got)
	}
}

// actionsBackend is a stubBackend that also implements
// model.MessageActions (only SendTextWith does anything).
type actionsBackend struct {
	stubBackend
	mu         sync.Mutex
	withOpts   []model.SendOptions
	withErr    error
	before     func() // runs first (tests block in-flight sends)
	storedFail bool   // with withErr: the message was stored (m.ID set)
}

func (b *actionsBackend) SendTextWith(_ context.Context, chatID, text string, o model.SendOptions) (model.Message, error) {
	if b.before != nil {
		b.before()
	}
	b.mu.Lock()
	b.withOpts = append(b.withOpts, o)
	err, stored := b.withErr, b.storedFail
	b.mu.Unlock()
	if err != nil {
		if stored { // stored locally, delivery failed
			return model.Message{ID: "f1", ChatID: chatID, FromMe: true, Text: text, Status: model.StatusFailed, At: time.Date(2026, 12, 11, 11, 30, 0, 0, time.UTC)}, err
		}
		return model.Message{}, err
	}
	return model.Message{ID: "w1", ChatID: chatID, FromMe: true, Text: text, Status: model.StatusPending, At: time.Date(2026, 12, 11, 11, 30, 0, 0, time.UTC)}, nil
}
func (b *actionsBackend) React(context.Context, string, string, string) error    { return nil }
func (b *actionsBackend) PinMessage(context.Context, string, string, bool) error { return nil }
func (b *actionsBackend) ListPinned(context.Context, string) ([]model.PinnedMessage, error) {
	return nil, nil
}
func (b *actionsBackend) DeleteForMe(context.Context, string, []string) error { return nil }
func (b *actionsBackend) Revoke(context.Context, string, string) error        { return nil }
func (b *actionsBackend) MessageInfoOf(context.Context, string, string) (model.MessageInfo, error) {
	return model.MessageInfo{}, nil
}

func TestSendPathUsesOptions(t *testing.T) {
	isolateExtensions(t)
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	okSend := func(chatID, text string) (model.Message, error) {
		return model.Message{ID: "s1", ChatID: chatID, FromMe: true, Text: text, At: end, Status: model.StatusPending}, nil
	}
	var outcomes []bool
	finished := func(sent bool) { outcomes = append(outcomes, sent) }

	// MessageActions + options → SendTextWith; finished(true).
	ab := &actionsBackend{}
	ab.send = okSend
	h := newHarness(t, ab)
	h.openLoaded(chatA)
	if !h.k.sendWith("hi", model.SendOptions{QuotedID: "q"}, finished) {
		t.Fatal("send refused")
	}
	h.pump(1)
	if len(ab.withOpts) != 1 || ab.withOpts[0].QuotedID != "q" || len(ab.sends) != 0 {
		t.Fatalf("SendTextWith %v, SendText %v", ab.withOpts, ab.sends)
	}
	if !slices.Equal(outcomes, []bool{true}) {
		t.Fatalf("finished %v", outcomes)
	}

	// Failure → finished(false), draft restored.
	ab.withErr = errors.New("offline")
	h.k.sendWith("again", model.SendOptions{QuotedID: "q"}, finished)
	h.pump(1)
	if !slices.Equal(outcomes, []bool{true, false}) {
		t.Fatalf("finished %v", outcomes)
	}
	if len(h.s.drafts) == 0 || h.s.drafts[len(h.s.drafts)-1] != "again" {
		t.Fatalf("draft not restored: %v", h.s.drafts)
	}

	// No options → SendText even with MessageActions; nil finished is fine.
	ab.withErr = nil
	h.k.send("plain")
	h.pump(1)
	if len(ab.sends) != 1 || ab.sends[0] != "plain" || len(ab.withOpts) != 2 {
		t.Fatalf("plain send: SendText %v, SendTextWith %d", ab.withOpts, len(ab.withOpts))
	}

	// A backend without MessageActions drops the options.
	sb := &stubBackend{send: okSend}
	h2 := newHarness(t, sb)
	h2.openLoaded(chatA)
	h2.k.sendWith("x", model.SendOptions{QuotedID: "q"}, finished)
	h2.pump(1)
	if len(sb.sends) != 1 || outcomes[len(outcomes)-1] != true {
		t.Fatalf("fallback: sends %v, outcomes %v", sb.sends, outcomes)
	}

	// Blank text or no open chat: refused, finished never runs.
	n := len(outcomes)
	if h2.k.sendWith("  ", model.SendOptions{QuotedID: "q"}, finished) {
		t.Fatal("blank accepted")
	}
	h2.k.close()
	if h2.k.sendWith("x", model.SendOptions{}, finished) || len(outcomes) != n {
		t.Fatal("closed chat accepted")
	}
}

func TestSendInterceptorOrder(t *testing.T) {
	isolateExtensions(t)
	nop := func(*Host, SendRequest, func(bool)) bool { return false }
	registerSendInterceptor(10, nop)
	registerSendInterceptor(-1, nop)
	registerSendInterceptor(10, nop)
	var prios []int
	var seqs []int
	for _, si := range extensions.interceptors {
		prios = append(prios, si.prio)
		seqs = append(seqs, si.seq)
	}
	if !slices.Equal(prios, []int{-1, 10, 10}) || !slices.Equal(seqs, []int{1, 0, 2}) {
		t.Fatalf("order prios %v seqs %v", prios, seqs)
	}
}

func TestBreakSystemGroups(t *testing.T) {
	isolateExtensions(t)
	msgs := []model.Message{
		{ID: "1", SenderID: "a", At: chatT0},
		{ID: "2", SenderID: "a", At: chatT0.Add(time.Second)},
		{ID: "n", SenderID: "a", At: chatT0.Add(2 * time.Second), Kind: model.KindUnsupported},
		{ID: "3", SenderID: "a", At: chatT0.Add(3 * time.Second)},
		{ID: "4", SenderID: "a", At: chatT0.Add(4 * time.Second)},
	}
	rows := view.BuildRows(msgs, chatT0)
	if got := breakSystemGroups(rows, extensions); &got[0] != &rows[0] {
		t.Fatal("copied without system rows")
	}
	registerSystemRow(model.KindUnsupported, noSystem)
	got := breakSystemGroups(rows, extensions)
	byID := map[string]view.Row{}
	for _, r := range got {
		if r.Msg != nil {
			byID[r.Msg.ID] = r
		}
	}
	if !byID["2"].LastInGroup || !byID["n"].FirstInGroup || !byID["n"].LastInGroup || !byID["3"].FirstInGroup {
		t.Fatalf("runs not broken: %+v", byID)
	}
	if byID["1"].LastInGroup || byID["4"].FirstInGroup {
		t.Fatal("other rows changed")
	}
	for _, r := range rows {
		if r.Msg != nil && r.Msg.ID == "3" && r.FirstInGroup {
			t.Fatal("input mutated")
		}
	}
	// A system message at the edges (next to a separator or nothing).
	edge := view.BuildRows(msgs[2:3], chatT0)
	if out := breakSystemGroups(edge, extensions); !out[len(out)-1].FirstInGroup {
		t.Fatal("lone notice")
	}
	// A deleted notice is a bubble again: no break.
	del := slices.Clone(msgs)
	del[2].Deleted = true
	drows := view.BuildRows(del, chatT0)
	if out := breakSystemGroups(drows, extensions); &out[0] != &drows[0] {
		t.Fatal("deleted notice broke the run")
	}
	if _, ok := extensions.systemRowFor(&model.Message{Kind: model.KindUnsupported, Deleted: true}); ok {
		t.Fatal("deleted message routed to a system row")
	}
}

func TestExtensionsFrozenHooks(t *testing.T) {
	isolateExtensions(t)
	var order []string
	onExtensionsFrozen(func() {
		order = append(order, "a")
		// A hook may still register, even another hook.
		registerStartup("derived", func(*Host) {})
		onExtensionsFrozen(func() { order = append(order, "nested") })
	})
	onExtensionsFrozen(func() { panic("contained") })
	onExtensionsFrozen(func() { order = append(order, "b") })
	if extensionsFrozen() {
		t.Fatal("frozen before newUI")
	}
	freezeExtensions()
	freezeExtensions() // idempotent
	if !extensionsFrozen() || !slices.Equal(order, []string{"a", "b", "nested"}) {
		t.Fatalf("hooks %v frozen=%v", order, extensionsFrozen())
	}
	if len(extensions.startup) != 1 {
		t.Fatal("hook registration lost")
	}
	onExtensionsFrozen(func() { order = append(order, "late") })
	if order[len(order)-1] != "late" {
		t.Fatal("hook after the freeze did not run at once")
	}
	mustPanic(t, "nil callback", func() { onExtensionsFrozen(nil) })
}

func TestSendEnablers(t *testing.T) {
	isolateExtensions(t)
	if extensions.sendEnabled("c") {
		t.Fatal("no enablers")
	}
	registerSendEnabler(func(string) bool { panic("enabler") })
	on := map[string]bool{}
	registerSendEnabler(func(string) bool { return false })
	registerSendEnabler(func(id string) bool { return on[id] })
	if extensions.sendEnabled("c") {
		t.Fatal("enabled without a preview")
	}
	on["c"] = true
	if !extensions.sendEnabled("c") || extensions.sendEnabled("d") {
		t.Fatal("enabler per chat")
	}
}

func TestTimelineRowEqualAux(t *testing.T) {
	m := model.Message{ID: "1", ChatID: "c", Text: "hi"}
	a := view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &m}
	same := m
	if !timelineRowEqual(a, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &same}) {
		t.Fatal("equal rows differ")
	}
	rs := &model.ReactionSet{}
	withR := m
	withR.Reactions = rs
	if timelineRowEqual(a, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &withR}) {
		t.Fatal("aux change not seen")
	}
	withR2 := withR
	if !timelineRowEqual(view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &withR}, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &withR2}) {
		t.Fatal("same aux pointer differs")
	}
	other := withR
	other.Reactions = &model.ReactionSet{}
	if timelineRowEqual(view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &withR}, view.Row{Kind: view.RowMessage, Key: "m_1", Msg: &other}) {
		t.Fatal("new aux pointer must rebind")
	}
	for _, f := range []func(*model.Message){
		func(x *model.Message) { x.Quote = &model.Quote{} },
		func(x *model.Message) { x.Media = &model.Media{} },
		func(x *model.Message) { x.Poll = &model.Poll{} },
		func(x *model.Message) { x.Contact = &model.ContactCard{} },
		func(x *model.Message) { x.LinkPreview = &model.LinkPreview{} },
		func(x *model.Message) { x.ForwardingScore = 5 },
		func(x *model.Message) { x.Starred = true },
		func(x *model.Message) { x.ViewOnce = true },
		func(x *model.Message) { x.Card = &model.BusinessCard{} },
	} {
		y := m
		f(&y)
		if timelineMsgEqual(m, y) {
			t.Fatalf("aux field change not seen: %+v", y)
		}
	}
}

func TestRemovedMessages(t *testing.T) {
	msgs := mkMsgs(chatA.ID, 4, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	orig := slices.Clone(msgs)
	out, ok := removeMessages(msgs, []string{"a0001", "zzz", "a0003"})
	if !ok || len(out) != 2 || out[0].ID != "a0000" || out[1].ID != "a0002" {
		t.Fatalf("got %v %v", out, ok)
	}
	if !slices.EqualFunc(msgs, orig, func(a, b model.Message) bool { return a.ID == b.ID }) {
		t.Fatal("input mutated")
	}
	if _, ok := removeMessages(msgs, []string{"zzz"}); ok {
		t.Fatal("unknown IDs reported removed")
	}
	if _, ok := removeMessages(msgs, nil); ok {
		t.Fatal("no IDs")
	}
	if _, ok := removeMessages(nil, []string{"a"}); ok {
		t.Fatal("no messages")
	}

	// Through the controller.
	h := newHarness(t, &stubBackend{fetch: pagedFetch(msgs)})
	h.openLoaded(chatA)
	h.k.apply(model.Event{Type: model.EventMessageRemoved, ChatID: chatB.ID, MessageIDs: []string{"a0000"}})
	h.k.apply(model.Event{Type: model.EventMessageRemoved, ChatID: chatA.ID, MessageIDs: []string{"nope"}})
	n := len(h.s.rows)
	h.k.apply(model.Event{Type: model.EventMessageRemoved, ChatID: chatA.ID, MessageIDs: []string{"a0000"}})
	if len(h.s.rows) != n+1 {
		t.Fatal("removal not published (or other events were)")
	}
	if ids := msgIDs(h.s.last(t).rows); slices.Contains(ids, "a0000") || len(ids) != 3 {
		t.Fatalf("rows %v", ids)
	}
}

func TestControllerUpdateMessage(t *testing.T) {
	msgs := mkMsgs(chatA.ID, 3, time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC), "a")
	h := newHarness(t, &stubBackend{fetch: pagedFetch(msgs)})
	if h.k.updateMessage(chatA.ID, "a0001", func(m model.Message) model.Message { return m }) {
		t.Fatal("update with no chat open")
	}
	h.openLoaded(chatA)
	before := h.k.msgs
	rs := &model.ReactionSet{}
	ok := h.k.updateMessage(chatA.ID, "a0001", func(m model.Message) model.Message {
		m.Reactions = rs
		m.ID = "hijack" // ignored
		return m
	})
	if !ok {
		t.Fatal("update refused")
	}
	if before[1].Reactions != nil {
		t.Fatal("old slice mutated")
	}
	got, ok := h.k.message(chatA.ID, "a0001")
	if !ok || got.Reactions != rs {
		t.Fatalf("message %+v %v", got, ok)
	}
	if !slices.Equal(h.s.rebinds, []string{"m_a0001"}) {
		t.Fatalf("rebinds %v", h.s.rebinds)
	}
	if h.k.updateMessage(chatA.ID, "nope", func(m model.Message) model.Message { return m }) ||
		h.k.updateMessage(chatB.ID, "a0001", func(m model.Message) model.Message { return m }) {
		t.Fatal("update of an unloaded message")
	}
	if _, ok := h.k.message(chatB.ID, "a0001"); ok {
		t.Fatal("message of another chat")
	}
	if _, ok := h.k.message(chatA.ID, "nope"); ok {
		t.Fatal("unknown message")
	}
}

func TestControllerJump(t *testing.T) {
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	all := mkMsgs(chatA.ID, chatPageSize*4, end, "a") // 4 pages
	h := newHarness(t, &stubBackend{fetch: pagedFetch(all)})

	var results []bool
	done := func(found bool) { results = append(results, found) }

	// Not open: false at once.
	h.k.jump("a0001", done)
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("closed: %v", results)
	}

	// Waits for the first page, then finds a loaded message.
	results = nil
	h.k.open(chatA)
	h.k.jump(all[len(all)-2].ID, done)
	if len(results) != 0 {
		t.Fatal("answered before the first page")
	}
	h.pump(1)
	if !slices.Equal(results, []bool{true}) || h.s.reveals[len(h.s.reveals)-1] != "m_"+all[len(all)-2].ID {
		t.Fatalf("loaded: %v %v", results, h.s.reveals)
	}

	// Needs 3 older pages.
	results = nil
	h.k.jump(all[5].ID, done)
	for i := 0; i < 3; i++ {
		if len(results) != 0 {
			t.Fatalf("answered after %d pages", i)
		}
		h.pump(1)
	}
	if !slices.Equal(results, []bool{true}) {
		t.Fatalf("older: %v", results)
	}
	if h.s.reveals[len(h.s.reveals)-1] != "m_"+all[5].ID {
		t.Fatalf("revealed %v", h.s.reveals)
	}

	// Not found: history ends (an empty page) → false.
	results = nil
	h.k.jump("missing", done)
	h.pump(1) // the empty page
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("missing: %v", results)
	}

	// A newer jump ends the older one; a chat switch ends a pending one.
	h2 := newHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h2.k.open(chatA)
	results = nil
	h2.k.jump("x", done)
	h2.k.jump("y", done)
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("superseded: %v", results)
	}
	h2.k.open(chatB)
	if !slices.Equal(results, []bool{false, false}) {
		t.Fatalf("switched: %v", results)
	}
	h2.pump(2) // stale first pages
}

func TestControllerJumpPageLimit(t *testing.T) {
	// An endless history: every older page is full of other messages.
	end := time.Date(2026, 12, 11, 11, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	pages := 0
	fetch := func(chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
		mu.Lock()
		defer mu.Unlock()
		pages++
		e := end
		if before != nil {
			e = before.At.Add(-time.Minute)
		}
		return mkMsgs(chatID, limit, e, "p"+strings.Repeat("x", pages)), nil
	}
	h := newHarness(t, &stubBackend{fetch: fetch})
	h.openLoaded(chatA)
	var results []bool
	h.k.jump("never", func(found bool) { results = append(results, found) })
	for i := 0; i < maxJumpPages; i++ {
		h.pump(1)
	}
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("after %d pages: %v", maxJumpPages, results)
	}
	h.noPending()

	// A failing older page ends the jump.
	failing := &stubBackend{fetch: func(chatID string, limit int, before *model.Cursor) ([]model.Message, error) {
		if before != nil {
			return nil, errors.New("offline")
		}
		return mkMsgs(chatID, 3, end, "f"), nil
	}}
	h2 := newHarness(t, failing)
	h2.openLoaded(chatA)
	results = nil
	h2.k.jump("never", func(found bool) { results = append(results, found) })
	h2.pump(1)
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("failing: %v", results)
	}
	// close ends a pending jump.
	h3 := newHarness(t, &stubBackend{fetch: fetch})
	h3.k.open(chatA)
	results = nil
	h3.k.jump("never", func(found bool) { results = append(results, found) })
	h3.k.close()
	if !slices.Equal(results, []bool{false}) {
		t.Fatalf("close: %v", results)
	}
}

func TestValidShow(t *testing.T) {
	isolateExtensions(t)
	if !ValidShow("") || ValidShow("x") {
		t.Fatal("ValidShow without actions")
	}
	if err := ValidShowFor("", ""); err != nil {
		t.Fatal(err)
	}
	if err := ValidShowFor("x", ""); err == nil || !strings.Contains(err.Error(), "needs --screenshot") {
		t.Fatalf("no screenshot: %v", err)
	}
	if err := ValidShowFor("x", "a.png"); err == nil || !strings.Contains(err.Error(), "no screenshot actions") {
		t.Fatalf("none registered: %v", err)
	}
	registerScreenshotAction("menu", noShot)
	registerScreenshotAction("lightbox", noShot)
	if err := ValidShowFor("x", "a.png"); err == nil || !strings.Contains(err.Error(), "registered: lightbox, menu") {
		t.Fatalf("unknown: %v", err)
	}
	if err := ValidShowFor("menu", "a.png"); err != nil {
		t.Fatal(err)
	}
}

func TestSameBinding(t *testing.T) {
	h := &Host{}
	m := model.Message{ID: "1", Text: "x"}
	base := BubbleBinding{Host: h, Chat: model.Chat{ID: "c", Name: "C"}, Msg: m}
	if !sameBinding(base, base) {
		t.Fatal("equal bindings differ")
	}
	for name, mod := range map[string]func(*BubbleBinding){
		"chat id":   func(b *BubbleBinding) { b.Chat.ID = "d" },
		"chat name": func(b *BubbleBinding) { b.Chat.Name = "Renamed" },
		"chat kind": func(b *BubbleBinding) { b.Chat.Kind = model.ChatGroup },
		"first":     func(b *BubbleBinding) { b.First = true },
		"dark":      func(b *BubbleBinding) { b.Dark = true },
		"host":      func(b *BubbleBinding) { b.Host = &Host{} },
		"message":   func(b *BubbleBinding) { b.Msg.Text = "y" },
		"aux":       func(b *BubbleBinding) { b.Msg.Reactions = &model.ReactionSet{} },
	} {
		b := base
		mod(&b)
		if sameBinding(base, b) {
			t.Errorf("%s change not seen", name)
		}
	}
}
