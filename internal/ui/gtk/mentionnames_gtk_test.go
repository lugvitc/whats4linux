// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

type mentionCall struct {
	op, jid string
}

// mentionGTKBackend adds the optional group/contact naming services to
// extBackend and records every call. GroupDetails answers membership for
// ordinary chats so opening a group still unlocks its composer.
type mentionGTKBackend struct {
	*extBackend

	mmu             sync.Mutex
	calls           []mentionCall
	groupNameFn     func(context.Context, string) (string, error)
	groupDetailsFn  func(context.Context, string) (model.GroupInfo, error)
	contactNameFn   func(context.Context, string) (string, error)
	groupDetailsErr map[string]error
}

var (
	_ model.GroupNamer   = (*mentionGTKBackend)(nil)
	_ model.GroupService = (*mentionGTKBackend)(nil)
	_ model.ContactNamer = (*mentionGTKBackend)(nil)
)

func newMentionGTKBackend() *mentionGTKBackend {
	return &mentionGTKBackend{
		extBackend:      newExtBackend(),
		groupDetailsErr: map[string]error{},
	}
}

func (b *mentionGTKBackend) record(op, jid string) {
	b.mmu.Lock()
	b.calls = append(b.calls, mentionCall{op: op, jid: jid})
	b.mmu.Unlock()
}

func (b *mentionGTKBackend) setGroupName(fn func(context.Context, string) (string, error)) {
	b.mmu.Lock()
	b.groupNameFn = fn
	b.mmu.Unlock()
}

func (b *mentionGTKBackend) setGroupDetailsError(jid string, err error) {
	b.mmu.Lock()
	b.groupDetailsErr[jid] = err
	b.mmu.Unlock()
}

func (b *mentionGTKBackend) GroupName(ctx context.Context, jid string) (string, error) {
	b.record("group", jid)
	b.mmu.Lock()
	fn := b.groupNameFn
	b.mmu.Unlock()
	if fn != nil {
		return fn(ctx, jid)
	}
	return "", nil
}

func (b *mentionGTKBackend) GroupDetails(ctx context.Context, jid string) (model.GroupInfo, error) {
	b.record("details", jid)
	b.mmu.Lock()
	fn := b.groupDetailsFn
	err := b.groupDetailsErr[jid]
	b.mmu.Unlock()
	if fn != nil {
		return fn(ctx, jid)
	}
	if err != nil {
		return model.GroupInfo{}, err
	}
	return model.GroupInfo{JID: jid, Name: "Details Group", SelfIsMember: true}, nil
}

func (b *mentionGTKBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *mentionGTKBackend) ContactName(ctx context.Context, jid string) (string, error) {
	b.record("contact", jid)
	b.mmu.Lock()
	fn := b.contactNameFn
	b.mmu.Unlock()
	if fn != nil {
		return fn(ctx, jid)
	}
	b.extBackend.mu.Lock()
	name := b.extBackend.names[jid]
	b.extBackend.mu.Unlock()
	return name, nil
}

func (b *mentionGTKBackend) callsFor(jid string) []mentionCall {
	b.mmu.Lock()
	defer b.mmu.Unlock()
	var out []mentionCall
	for _, c := range b.calls {
		if c.jid == jid {
			out = append(out, c)
		}
	}
	return out
}

func (b *mentionGTKBackend) countCall(op, jid string) int {
	n := 0
	for _, c := range b.callsFor(jid) {
		if c.op == op {
			n++
		}
	}
	return n
}

func mentionCallOps(cs []mentionCall) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.op
	}
	return out
}

func mentionPreview(u *ui, chatID string) string {
	for _, r := range u.sidebar.rows {
		if r.id == chatID {
			return r.preview.Text()
		}
	}
	return ""
}

func mentionBubble(u *ui, key string) string {
	w := u.chatView.bound[key]
	if w == nil {
		return ""
	}
	return w.text.Text()
}

// A group mention resolves asynchronously to both the chat-list preview and
// the open bubble. While GroupName blocks, the main loop stays responsive
// and keeps showing the fallback; concurrent renders share one lookup.
func TestGroupMentionNameAsyncPreviewAndBubble(t *testing.T) {
	isolateExtensions(t)
	const (
		group   = "grp@g.us"
		target  = "120363025550050777@g.us"
		mention = "@120363025550050777 hello"
	)
	b := newMentionGTKBackend()
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseLookup := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseLookup)
	b.setGroupName(func(ctx context.Context, jid string) (string, error) {
		if jid != target {
			return "", nil
		}
		select {
		case <-release:
			return "Neighborhood Watch", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	ents := []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: len("@120363025550050777"), Data: target}}
	for i := range b.chats {
		if b.chats[i].ID == group {
			b.chats[i].LastMessage, b.chats[i].LastSender, b.chats[i].LastEntities = mention, "Kavya", ents
		}
	}
	b.msgs[group] = []model.Message{{
		ID: "mention", ChatID: group, SenderID: "alice@s.whatsapp.net", SenderName: "Alice",
		Kind: model.KindText, Text: mention, Entities: ents, At: extT0, Status: model.StatusRead,
	}}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"preview stays responsive while lookup blocks", func(u *ui) bool {
			if got := mentionPreview(u, group); got != "Kavya: @120363025550050777 hello" {
				return false
			}
			if n := b.countCall("group", target); n != 1 {
				failf("group lookups while blocked = %d, want 1", n)
				return true
			}
			return true
		}},
		uiStep{"select " + group, func(u *ui) bool { u.sidebar.Select(group); return true }},
		uiStep{"bubble bound", func(u *ui) bool {
			return u.chatView.bound["m_mention"] != nil
		}},
		uiStep{"bubble unresolved while lookup blocks", func(u *ui) bool {
			got := mentionBubble(u, "m_mention")
			if got == "" {
				return false
			}
			if got != "@120363025550050777 hello" {
				failf("bubble before release = %q", got)
				return true
			}
			if n := b.countCall("group", target); n != 1 {
				failf("group lookups after opening = %d, want 1", n)
				return true
			}
			return true
		}},
		uiStep{"release lookup", func(u *ui) bool { releaseLookup(); return true }},
		uiStep{"name reaches preview and bubble", func(u *ui) bool {
			if mentionPreview(u, group) != "Kavya: @Neighborhood Watch hello" ||
				mentionBubble(u, "m_mention") != "@Neighborhood Watch hello" {
				return false
			}
			if n := b.countCall("group", target); n != 1 {
				failf("group lookups after resolution = %d, want 1", n)
			}
			if n := b.countCall("details", target); n != 0 {
				failf("details lookups after group name = %d, want 0", n)
			}
			if n := b.countCall("contact", target); n != 0 {
				failf("contact lookups after group name = %d, want 0", n)
			}
			return true
		}},
	)...)
}

// GroupName returning a raw JID is rejected, GroupDetails failing is
// non-fatal, and the chain finishes at ContactName once.
func TestGroupMentionNameFallbackChain(t *testing.T) {
	isolateExtensions(t)
	const (
		group   = "grp@g.us"
		target  = "120363025550050888@g.us"
		mention = "@120363025550050888 hello"
	)
	b := newMentionGTKBackend()
	b.setGroupName(func(_ context.Context, jid string) (string, error) {
		if jid == target {
			return jid, nil // raw JID is not a display name
		}
		return "", nil
	})
	b.setGroupDetailsError(target, errors.New("details offline"))
	b.extBackend.mu.Lock()
	b.extBackend.names[target] = "Fallback Group"
	b.extBackend.mu.Unlock()
	ents := []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: len("@120363025550050888"), Data: target}}
	for i := range b.chats {
		if b.chats[i].ID == group {
			b.chats[i].LastMessage, b.chats[i].LastSender, b.chats[i].LastEntities = mention, "Kavya", ents
		}
	}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"fallback name in preview", func(u *ui) bool {
			if got := mentionPreview(u, group); got != "Kavya: @Fallback Group hello" {
				return false
			}
			got := mentionCallOps(b.callsFor(target))
			want := []string{"group", "details", "contact"}
			if !slices.Equal(got, want) {
				failf("fallback calls = %v, want %v", got, want)
				return true
			}
			// Rebinding the preview reuses the resolved name without another lookup.
			u.sidebar.namesChanged()
			if again := mentionCallOps(b.callsFor(target)); !slices.Equal(again, want) {
				failf("calls after rebind = %v, want %v", again, want)
			}
			return true
		}},
	)...)
}

// A group already in the sidebar resolves immediately from its chat name;
// no naming backend is asked for it, in previews or bubbles. Raw JID and
// number labels are not accepted as names.
func TestLocalGroupMentionNameImmediateGTK(t *testing.T) {
	isolateExtensions(t)
	const (
		group   = "grp@g.us"
		local   = "120363025550050999@g.us"
		raw     = "120363025550051000@g.us"
		mention = "@120363025550050999 hello"
	)
	b := newMentionGTKBackend()
	b.chats = append(b.chats,
		model.Chat{ID: local, Name: "Local Group", Kind: model.ChatGroup, LastAt: extT0.Add(-3 * time.Hour)},
		model.Chat{ID: raw, Name: "120363025550051000", Kind: model.ChatGroup, LastAt: extT0.Add(-4 * time.Hour)},
	)
	ents := []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: len("@120363025550050999"), Data: local}}
	for i := range b.chats {
		if b.chats[i].ID == group {
			b.chats[i].LastMessage, b.chats[i].LastSender, b.chats[i].LastEntities = mention, "Kavya", ents
		}
	}
	b.msgs[group] = []model.Message{{
		ID: "mention", ChatID: group, SenderID: "alice@s.whatsapp.net", SenderName: "Alice",
		Kind: model.KindText, Text: mention, Entities: ents, At: extT0, Status: model.StatusRead,
	}}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"preview uses local group name immediately", func(u *ui) bool {
			if got := mentionPreview(u, group); got != "Kavya: @Local Group hello" {
				if got == "" {
					return false
				}
				failf("local preview = %q", got)
				return true
			}
			if name, ok := u.sidebar.mentionName(local); !ok || name != "Local Group" {
				failf("sidebar mentionName(%s) = %q %v", local, name, ok)
			}
			if cs := b.callsFor(local); len(cs) != 0 {
				failf("local group lookup calls = %v", mentionCallOps(cs))
			}
			if name, ok := u.sidebar.mentionName(raw); ok || name == raw || name == "120363025550051000" {
				failf("raw sidebar group name exposed: %q %v", name, ok)
			}
			return true
		}},
		uiStep{"select " + group, func(u *ui) bool { u.sidebar.Select(group); return true }},
		uiStep{"bubble bound", func(u *ui) bool { return u.chatView.bound["m_mention"] != nil }},
		uiStep{"bubble uses local group name immediately", func(u *ui) bool {
			if got := mentionBubble(u, "m_mention"); got != "@Local Group hello" {
				if got == "" {
					return false
				}
				failf("local bubble = %q", got)
				return true
			}
			if cs := b.callsFor(local); len(cs) != 0 {
				failf("local group lookup calls after open = %v", mentionCallOps(cs))
			}
			return true
		}},
	)...)
}

// A transient GroupName failure is not permanently marked as looked: the
// fallback stays visible, extra renders during the backoff do not start
// duplicate lookups, and the scheduled retry applies the resolved name to
// both the preview and the open bubble.
func TestGroupMentionNameRetriesAfterTransientFailure(t *testing.T) {
	isolateExtensions(t)
	const (
		group   = "grp@g.us"
		target  = "120363025550051111@g.us"
		mention = "@120363025550051111 hello"
	)
	b := newMentionGTKBackend()
	var groupCalls atomic.Int32
	b.setGroupName(func(_ context.Context, jid string) (string, error) {
		if jid != target {
			return "", nil
		}
		if groupCalls.Add(1) == 1 {
			return "", errors.New("temporary group lookup failure")
		}
		return "Retry Group", nil
	})
	b.mmu.Lock()
	b.groupDetailsFn = func(_ context.Context, jid string) (model.GroupInfo, error) {
		if jid == target {
			return model.GroupInfo{JID: jid}, nil // clean unknown: transient only from GroupName
		}
		return model.GroupInfo{JID: jid, Name: "Details Group", SelfIsMember: true}, nil
	}
	b.mmu.Unlock()
	ents := []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: len("@120363025550051111"), Data: target}}
	for i := range b.chats {
		if b.chats[i].ID == group {
			b.chats[i].LastMessage, b.chats[i].LastSender, b.chats[i].LastEntities = mention, "Kavya", ents
		}
	}
	b.msgs[group] = []model.Message{{
		ID: "mention-retry", ChatID: group, SenderID: "alice@s.whatsapp.net", SenderName: "Alice",
		Kind: model.KindText, Text: mention, Entities: ents, At: extT0, Status: model.StatusRead,
	}}

	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"first lookup fails transiently", func(u *ui) bool {
			if b.countCall("group", target) < 1 {
				return false
			}
			if b.countCall("details", target) < 1 {
				return false
			}
			if b.countCall("contact", target) < 1 {
				return false
			}
			if got := mentionPreview(u, group); got != "Kavya: @120363025550051111 hello" {
				if got == "" {
					return false
				}
				failf("preview after transient failure = %q", got)
				return true
			}
			// Renders during the backoff reuse the pending retry rather than
			// launching duplicate lookups.
			for range 5 {
				u.sidebar.namesChanged()
			}
			if n := b.countCall("group", target); n != 1 {
				failf("group lookups during backoff = %d, want 1", n)
				return true
			}
			return true
		}},
		uiStep{"scheduled retry resolves preview", func(u *ui) bool {
			if got := mentionPreview(u, group); got != "Kavya: @Retry Group hello" {
				return false
			}
			if n := b.countCall("group", target); n != 2 {
				failf("group lookups after retry = %d, want 2", n)
				return true
			}
			if n := b.countCall("details", target); n != 1 {
				failf("details lookups after retry = %d, want 1", n)
				return true
			}
			if n := b.countCall("contact", target); n != 1 {
				failf("contact lookups after retry = %d, want 1", n)
				return true
			}
			return true
		}},
		uiStep{"select " + group, func(u *ui) bool { u.sidebar.Select(group); return true }},
		uiStep{"bubble bound", func(u *ui) bool { return u.chatView.bound["m_mention-retry"] != nil }},
		uiStep{"bubble uses retried name without another lookup", func(u *ui) bool {
			if got := mentionBubble(u, "m_mention-retry"); got != "@Retry Group hello" {
				if got == "" {
					return false
				}
				failf("bubble after retry = %q", got)
				return true
			}
			if n := b.countCall("group", target); n != 2 {
				failf("group lookups after opening = %d, want 2", n)
				return true
			}
			return true
		}},
	)...)
}
