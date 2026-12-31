package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/backend"
	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// mentionBackend adds the optional name services to stubBackend and records
// every lookup in call order.
type mentionBackend struct {
	stubBackend

	mmu            sync.Mutex
	calls          []string
	groupNameFn    func(context.Context, string) (string, error)
	groupDetailsFn func(context.Context, string) (model.GroupInfo, error)
	contactNameFn  func(context.Context, string) (string, error)
}

var (
	_ model.GroupNamer   = (*mentionBackend)(nil)
	_ model.GroupService = (*mentionBackend)(nil)
	_ model.ContactNamer = (*mentionBackend)(nil)
)

func (b *mentionBackend) record(op, jid string) {
	b.mmu.Lock()
	b.calls = append(b.calls, op+" "+jid)
	b.mmu.Unlock()
}

func (b *mentionBackend) setGroupName(fn func(context.Context, string) (string, error)) {
	b.mmu.Lock()
	b.groupNameFn = fn
	b.mmu.Unlock()
}

func (b *mentionBackend) setGroupDetails(fn func(context.Context, string) (model.GroupInfo, error)) {
	b.mmu.Lock()
	b.groupDetailsFn = fn
	b.mmu.Unlock()
}

func (b *mentionBackend) setContactName(fn func(context.Context, string) (string, error)) {
	b.mmu.Lock()
	b.contactNameFn = fn
	b.mmu.Unlock()
}

func (b *mentionBackend) GroupName(ctx context.Context, jid string) (string, error) {
	b.record("group", jid)
	b.mmu.Lock()
	fn := b.groupNameFn
	b.mmu.Unlock()
	if fn == nil {
		return "", nil
	}
	return fn(ctx, jid)
}

func (b *mentionBackend) GroupDetails(ctx context.Context, jid string) (model.GroupInfo, error) {
	b.record("details", jid)
	b.mmu.Lock()
	fn := b.groupDetailsFn
	b.mmu.Unlock()
	if fn == nil {
		return model.GroupInfo{JID: jid, SelfIsMember: true}, nil
	}
	return fn(ctx, jid)
}

func (b *mentionBackend) LeaveGroup(context.Context, string) error { return nil }

func (b *mentionBackend) ContactName(ctx context.Context, jid string) (string, error) {
	b.record("contact", jid)
	b.mmu.Lock()
	fn := b.contactNameFn
	b.mmu.Unlock()
	if fn == nil {
		return "", nil
	}
	return fn(ctx, jid)
}

func (b *mentionBackend) callList() []string {
	b.mmu.Lock()
	defer b.mmu.Unlock()
	return slices.Clone(b.calls)
}

// newMentionHarness wires a non-GTK Sidebar and a stub ChatView to the
// controller so nameOf and Sidebar.mentionName run the real host chain.
func newMentionHarness(t *testing.T, b *mentionBackend) (*harness, *Sidebar) {
	t.Helper()
	h := newHarness(t, b)
	s := &Sidebar{c: h.k.c, typing: map[string]*view.TypingState{}, unread: newUnreadMemory()}
	s.sidebarPage = &sidebarPage{owner: s, list: newChatList()}
	host := h.k.c.host()
	host.sidebar = s
	host.chat = &ChatView{ctl: h.k}
	return h, s
}

func TestGroupJIDAndMentionNameValidation(t *testing.T) {
	for jid, want := range map[string]bool{
		"123@g.us":                   true,
		"123@G.US":                   true,
		"123@G.uS":                   true,
		"abc@g.us":                   true,
		"123:0@g.us":                 true,
		"123:65535@g.us":             true,
		"123@s.whatsapp.net":         false,
		"123@lid":                    false,
		"status@broadcast":           false,
		"120363025550050100@g.us":    true,
		"120363025550050100:2@g.us":  true,
		"":                           false,
		"garbage":                    false,
		"person@g.us.s.whatsapp.net": false,
		"123@example.com":            false,
		"123@G.US ":                  false,
		"@g.us":                      false,
		":2@g.us":                    false,
		"123:@g.us":                  false,
		"123:65536@g.us":             false,
		"123:2:3@g.us":               false,
		"123:x@g.us":                 false,
		"123:2.0@g.us":               false,
		"123: 2@g.us":                false,
		"123@b@g.us":                 false,
		"123@g.us@x":                 false,
		"123.b@g.us":                 false,
		"123 b@g.us":                 false,
		"123\tb@g.us":                false,
		"123\x00b@g.us":              false,
		"123\u200bb@g.us":            false,
		"\u3164@g.us":                false,
		"\ufe0f@g.us":                false,
		"123\xff@g.us":               false,
	} {
		if got := isGroupJID(jid); got != want {
			t.Errorf("isGroupJID(%q) = %v, want %v", jid, got, want)
		}
	}

	const group = "120363025550050100:2@g.us"
	const direct = "919800000001:3@s.whatsapp.net"
	for _, tc := range []struct {
		desc string
		jid  string
		name string
		want bool
	}{
		{"clean group name", group, "Family", true},
		{"trimmed group name", group, "  Family  ", true},
		{"clean direct name", direct, "Alice", true},
		{"empty", group, "", false},
		{"blank", group, "   ", false},
		{"invisible hangul filler", group, "\u3164", false},
		{"invisible zero width", group, "\u200b", false},
		{"invisible variation selector", group, "\ufe0f", false},
		{"invisible braille blank", group, "\u2800", false},
		{"invisible hangul fillers", direct, "\u115f\u1160\uffa0", false},
		{"invisible with spaces", group, " \u200b\u3164 ", false},
		{"control only", group, "\x00\x01", false},
		{"name with invisible suffix", group, "Family\u200b", true},
		{"phone number", group, "+91 (98000) 00001", false},
		{"digits", direct, "12345", false},
		{"invalid utf8", group, "Fam\xffily", false},
		{"raw jid", group, "120363025550050100:2@G.US", false},
		{"group user part", group, "120363025550050100", false},
		{"group device base", group, "120363025550050100:2", false},
		{"g.us suffix", group, "Family@g.us", false},
		{"phone suffix", group, "Family@s.whatsapp.net", false},
		{"lid suffix", group, "Family@lid", false},
		{"newsletter suffix", group, "Family@newsletter", false},
		{"broadcast suffix", group, "Family@broadcast", false},
		{"direct raw jid", direct, "919800000001:3@s.whatsapp.net", false},
	} {
		if got := validMentionName(tc.jid, tc.name); got != tc.want {
			t.Errorf("%s: validMentionName(%q, %q) = %v, want %v", tc.desc, tc.jid, tc.name, got, tc.want)
		}
	}
}

func TestResolveMentionNameChain(t *testing.T) {
	const group = "120363025550050100@g.us"
	const direct = "919800000001@s.whatsapp.net"

	t.Run("group namer wins", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "  Family  ", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameFound || name != "Family" {
			t.Fatalf("resolved %q %v", name, outcome)
		}
		if got := b.callList(); !slices.Equal(got, []string{"group " + group}) {
			t.Fatalf("calls %v", got)
		}
	})

	t.Run("group namer error falls back to details", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameFound || name != "Details" {
			t.Fatalf("resolved %q %v", name, outcome)
		}
		want := []string{"group " + group, "details " + group}
		if got := b.callList(); !slices.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
	})

	t.Run("invalid results fall through to contact", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return group, nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "12345"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Fallback Group", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameFound || name != "Fallback Group" {
			t.Fatalf("resolved %q %v", name, outcome)
		}
		want := []string{"group " + group, "details " + group, "contact " + group}
		if got := b.callList(); !slices.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
	})

	t.Run("every result invalid is definitive missing", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "120363025550050100", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Name@g.us"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "12345", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameMissing || name != "" {
			t.Fatalf("resolved %q %v, want definitive missing", name, outcome)
		}
		if got := len(b.callList()); got != 3 {
			t.Fatalf("calls %v", b.callList())
		}
	})

	t.Run("invalid results do not hide a generic error", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "120363025550050100", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, errors.New("not found")
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Name@g.us", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameTransient || name != "" {
			t.Fatalf("resolved %q %v, want transient", name, outcome)
		}
		if got := len(b.callList()); got != 3 {
			t.Fatalf("calls %v", b.callList())
		}
	})

	t.Run("provider context cancellation stops chain as transient", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", context.Canceled })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Details"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameTransient || name != "" {
			t.Fatalf("resolved %q %v, want transient", name, outcome)
		}
		if got := b.callList(); !slices.Equal(got, []string{"group " + group}) {
			t.Fatalf("calls %v", got)
		}
	})

	t.Run("details deadline stops contact", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", errors.New("offline") })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, fmt.Errorf("lookup: %w", context.DeadlineExceeded)
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameTransient || name != "" {
			t.Fatalf("resolved %q %v, want transient", name, outcome)
		}
		want := []string{"group " + group, "details " + group}
		if got := b.callList(); !slices.Equal(got, want) {
			t.Fatalf("calls %v, want %v", got, want)
		}
	})

	t.Run("permanent errors continue the chain", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"not found", fmt.Errorf("group info: %w", model.ErrNotFound)},
			{"invalid", fmt.Errorf("group info: %w", model.ErrInvalid)},
			{"unsupported", fmt.Errorf("group info: %w", model.ErrUnsupported)},
			{"not allowed", fmt.Errorf("group info: %w", model.ErrNotAllowed)},
			{"expired", fmt.Errorf("group info: %w", model.ErrExpired)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := &mentionBackend{}
				b.setGroupName(func(context.Context, string) (string, error) { return "", tc.err })
				b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
					return model.GroupInfo{Name: "Details"}, nil
				})
				b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
				name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
				if outcome != mentionNameFound || name != "Details" {
					t.Fatalf("resolved %q %v", name, outcome)
				}
				want := []string{"group " + group, "details " + group}
				if got := b.callList(); !slices.Equal(got, want) {
					t.Fatalf("calls %v, want %v", got, want)
				}
			})
		}
	})

	t.Run("permanent errors only are a definitive miss", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) {
			return "", fmt.Errorf("group: %w", model.ErrNotFound)
		})
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, fmt.Errorf("details: %w", model.ErrInvalid)
		})
		b.setContactName(func(context.Context, string) (string, error) {
			return "", fmt.Errorf("contact: %w", model.ErrUnsupported)
		})
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameMissing || name != "" {
			t.Fatalf("resolved %q %v, want definitive missing", name, outcome)
		}
		if got := len(b.callList()); got != 3 {
			t.Fatalf("calls %v", b.callList())
		}
	})

	t.Run("closed or ended sessions stop the chain as canceled", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"model closed", fmt.Errorf("group lookup: %w", model.ErrClosed)},
			{"model session ended", fmt.Errorf("group lookup: %w", model.ErrSessionEnded)},
			{"restart needed", fmt.Errorf("group lookup: %w", model.ErrRestartNeeded)},
			{"backend closed", backend.ErrClosed},
			{"fake closed", fake.ErrClosed},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := &mentionBackend{}
				b.setGroupName(func(context.Context, string) (string, error) { return "", tc.err })
				b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
					return model.GroupInfo{Name: "Details"}, nil
				})
				b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
				name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
				if outcome != mentionNameCanceled || name != "" {
					t.Fatalf("resolved %q %v, want canceled", name, outcome)
				}
				if got := b.callList(); !slices.Equal(got, []string{"group " + group}) {
					t.Fatalf("calls %v", got)
				}
			})
		}
	})

	t.Run("offline errors remain transient and continue the chain", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
		}{
			{"model offline", model.ErrOffline},
			{"backend not ready", backend.ErrNotReady},
			{"fake not connected", fake.ErrNotConnected},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := &mentionBackend{}
				b.setGroupName(func(context.Context, string) (string, error) { return "", tc.err })
				b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
					return model.GroupInfo{Name: "Details"}, nil
				})
				b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
				name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
				if outcome != mentionNameFound || name != "Details" {
					t.Fatalf("resolved %q %v", name, outcome)
				}
				want := []string{"group " + group, "details " + group}
				if got := b.callList(); !slices.Equal(got, want) {
					t.Fatalf("calls %v, want %v", got, want)
				}
			})
		}
	})

	t.Run("cancelled context makes no calls", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "Family", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Family"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Family", nil })
		name, outcome := resolveMentionName(ctx, group, true, b, b, b)
		if outcome != mentionNameCanceled || name != "" {
			t.Fatalf("resolved %q %v, want canceled", name, outcome)
		}
		if got := b.callList(); len(got) != 0 {
			t.Fatalf("calls %v", got)
		}
	})

	t.Run("clean unknown is definitive missing", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "", nil })
		name, outcome := resolveMentionName(context.Background(), group, true, b, b, b)
		if outcome != mentionNameMissing || name != "" {
			t.Fatalf("resolved %q %v, want definitive missing", name, outcome)
		}
		if got := len(b.callList()); got != 3 {
			t.Fatalf("calls %v", b.callList())
		}
	})

	t.Run("real backend and fake sentinels classify directly", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			err  error
			want mentionNameOutcome
		}{
			{"backend closed", backend.ErrClosed, mentionNameCanceled},
			{"fake closed", fake.ErrClosed, mentionNameCanceled},
			{"backend not ready", backend.ErrNotReady, mentionNameTransient},
			{"model offline", model.ErrOffline, mentionNameTransient},
			{"fake not logged in", fake.ErrNotLoggedIn, mentionNameTransient},
			{"fake not connected", fake.ErrNotConnected, mentionNameTransient},
			{"rate limited", errors.New("rate limited"), mentionNameTransient},
			{"generic network", errors.New("dial tcp: connection refused"), mentionNameTransient},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := &mentionBackend{}
				b.setContactName(func(context.Context, string) (string, error) { return "", tc.err })
				name, outcome := resolveMentionName(context.Background(), direct, false, b, b, b)
				if outcome != tc.want || name != "" {
					t.Fatalf("resolved %q %v, want outcome %v", name, outcome, tc.want)
				}
				if got := b.callList(); !slices.Equal(got, []string{"contact " + direct}) {
					t.Fatalf("calls %v", got)
				}
			})
		}
	})

	t.Run("direct mentions only use contacts", func(t *testing.T) {
		b := &mentionBackend{}
		b.setGroupName(func(context.Context, string) (string, error) { return "Group Namer", nil })
		b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
			return model.GroupInfo{Name: "Group Details"}, nil
		})
		b.setContactName(func(context.Context, string) (string, error) { return "Alice", nil })
		name, outcome := resolveMentionName(context.Background(), direct, false, b, b, b)
		if outcome != mentionNameFound || name != "Alice" {
			t.Fatalf("resolved %q %v", name, outcome)
		}
		if got := b.callList(); !slices.Equal(got, []string{"contact " + direct}) {
			t.Fatalf("calls %v", got)
		}
	})
}

func TestControllerNameLookupTransientRetries(t *testing.T) {
	const jid = "919800000010@s.whatsapp.net"
	b := &mentionBackend{}
	var calls atomic.Int32
	b.setContactName(func(context.Context, string) (string, error) {
		if calls.Add(1) == 1 {
			return "", errors.New("offline")
		}
		return "Alice", nil
	})
	h, _, ft := newMentionTimerHarness(t, b)

	if name, ok := h.k.nameOf(jid); ok || name != "" {
		t.Fatalf("resolved before lookup: %q %v", name, ok)
	}
	h.pump(1) // transient failure outcome
	if h.k.looked[jid] {
		t.Fatal("transient failure left the lookup permanently marked")
	}
	r := h.k.nameRetries[jid]
	if r == nil || r.failures != 1 {
		t.Fatalf("retry state = %+v", r)
	}
	if live := ft.live(); len(live) != 1 || live[0].d != nameRetryBase {
		t.Fatalf("timers = %+v, want one %v retry", live, nameRetryBase)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("lookups after failure = %d, want 1", got)
	}
	// Renders during the backoff do not start another lookup.
	h.k.nameOf(jid)
	h.k.nameOf(jid)
	if got := calls.Load(); got != 1 {
		t.Fatalf("lookups during backoff = %d, want 1", got)
	}
	// The scheduled retry succeeds and applies the resolved name.
	ft.fire()
	h.pump(1) // found outcome
	h.pump(1) // restyle
	if name, ok := h.k.nameOf(jid); !ok || name != "Alice" {
		t.Fatalf("resolved after retry = %q %v", name, ok)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("lookups after retry = %d, want 2", got)
	}
	if h.s.renames != 1 {
		t.Fatalf("restyles = %d, want 1", h.s.renames)
	}
	if len(h.k.nameRetries) != 0 || len(ft.live()) != 0 {
		t.Fatalf("retry state/timer left after success: %d %d", len(h.k.nameRetries), len(ft.live()))
	}
}

func TestControllerNameLookupRenderAfterBackoffRetries(t *testing.T) {
	const jid = "919800000011@s.whatsapp.net"
	b := &mentionBackend{}
	var calls atomic.Int32
	b.setContactName(func(context.Context, string) (string, error) {
		if calls.Add(1) == 1 {
			return "", errors.New("offline")
		}
		return "Bob", nil
	})
	h, _, ft := newMentionTimerHarness(t, b)

	h.k.nameOf(jid)
	h.pump(1) // transient failure outcome
	// A later render after the backoff deadline retries and cancels the
	// pending timer instead of waiting for it or spawning another lookup.
	h.now = h.now.Add(nameRetryBase)
	h.k.nameOf(jid)
	if live := ft.live(); len(live) != 0 {
		t.Fatalf("timer still armed after render retry: %+v", live)
	}
	h.pump(1) // found outcome
	h.pump(1) // restyle
	if name, ok := h.k.nameOf(jid); !ok || name != "Bob" {
		t.Fatalf("resolved = %q %v", name, ok)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("lookups = %d, want 2", got)
	}
}

func TestControllerNameLookupDefinitiveMissNoRetry(t *testing.T) {
	const jid = "919800000012@s.whatsapp.net"
	b := &mentionBackend{}
	h, _, ft := newMentionTimerHarness(t, b)

	h.k.nameOf(jid)
	h.pump(1) // definitive missing outcome
	if !h.k.looked[jid] {
		t.Fatal("definitive miss was not remembered")
	}
	if len(h.k.nameRetries) != 0 || len(ft.live()) != 0 {
		t.Fatalf("definitive miss scheduled retries: %d %d", len(h.k.nameRetries), len(ft.live()))
	}
	before := len(b.callList())
	h.k.nameOf(jid)
	if got := len(b.callList()); got != before {
		t.Fatalf("lookups after definitive miss = %d, want %d", got, before)
	}
}

func TestControllerNameLookupRetriesBounded(t *testing.T) {
	const jid = "919800000013@s.whatsapp.net"
	b := &mentionBackend{}
	b.setContactName(func(context.Context, string) (string, error) {
		return "", errors.New("offline")
	})
	h, _, ft := newMentionTimerHarness(t, b)

	h.k.nameOf(jid)
	h.pump(1) // initial transient failure
	for i := range nameAutoRetries {
		live := ft.live()
		if len(live) != 1 {
			t.Fatalf("retry %d timers = %d, want 1", i+1, len(live))
		}
		if want := nameRetryDelay(i + 1); live[0].d != want {
			t.Fatalf("retry %d delay = %v, want %v", i+1, live[0].d, want)
		}
		ft.fire()
		h.pump(1) // transient failure outcome
	}
	wantCalls := 1 + nameAutoRetries
	if got := len(b.callList()); got != wantCalls {
		t.Fatalf("lookups after automatic retries = %d, want %d", got, wantCalls)
	}
	if len(ft.live()) != 0 {
		t.Fatalf("automatic retries not bounded: %d timers", len(ft.live()))
	}
	for range 3 {
		h.k.nameOf(jid)
	}
	if got := len(b.callList()); got != wantCalls {
		t.Fatalf("lookups during final backoff = %d, want %d", got, wantCalls)
	}
	// After the capped backoff a later render may try once more, without
	// restarting automatic timer retries.
	h.now = h.now.Add(nameRetryMax)
	h.k.nameOf(jid)
	h.pump(1) // transient failure outcome
	if got := len(b.callList()); got != wantCalls+1 {
		t.Fatalf("lookups after cooldown render = %d, want %d", got, wantCalls+1)
	}
	if len(ft.live()) != 0 {
		t.Fatalf("cooldown retry armed automatic timers: %d", len(ft.live()))
	}
}

func TestControllerNameRetryStoppedOnClose(t *testing.T) {
	const jid = "919800000014@s.whatsapp.net"
	b := &mentionBackend{}
	b.setContactName(func(context.Context, string) (string, error) {
		return "", errors.New("offline")
	})
	h, _, ft := newMentionTimerHarness(t, b)

	h.k.nameOf(jid)
	h.pump(1) // transient failure outcome
	if len(ft.live()) != 1 {
		t.Fatalf("timers = %d, want 1", len(ft.live()))
	}
	h.k.close()
	if len(ft.live()) != 0 {
		t.Fatalf("timers after close = %d, want 0", len(ft.live()))
	}
	if h.k.looked != nil || h.k.nameRetries != nil {
		t.Fatal("lookup state kept after close")
	}
}

func newMentionTimerHarness(t *testing.T, b *mentionBackend) (*harness, *Sidebar, *fakeTimers) {
	t.Helper()
	h, s := newMentionHarness(t, b)
	ft := &fakeTimers{}
	h.k.after = ft.after
	return h, s, ft
}

func TestControllerGroupMentionLookupAsyncAndDedup(t *testing.T) {
	const gid = "120363025550050200@g.us"
	b := &mentionBackend{}
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseLookup := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseLookup)
	entered := make(chan struct{}, 1)
	b.setGroupName(func(ctx context.Context, jid string) (string, error) {
		if jid != gid {
			return "", nil
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return "Remote Group", nil
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(5 * time.Second):
			return "", errors.New("lookup was called synchronously")
		}
	})
	h, _ := newMentionHarness(t, b)

	start := time.Now()
	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("resolved before lookup finished: %q %v", name, ok)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("nameOf blocked for %v on a lookup", elapsed)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not start")
	}
	// Asking again while the lookup is in flight does not start another.
	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("resolved while blocked: %q %v", name, ok)
	}
	if got := b.callList(); !slices.Equal(got, []string{"group " + gid}) {
		t.Fatalf("calls while blocked %v", got)
	}

	releaseLookup()
	h.pump(1) // lookup result
	h.pump(1) // coalesced restyle
	if name, ok := h.k.nameOf(gid); !ok || name != "Remote Group" {
		t.Fatalf("resolved %q %v", name, ok)
	}
	if h.s.renames != 1 {
		t.Fatalf("restyles = %d, want 1", h.s.renames)
	}
	if name, ok := h.k.nameOf(gid); !ok || name != "Remote Group" {
		t.Fatalf("cached lookup %q %v", name, ok)
	}
	if got := b.callList(); !slices.Equal(got, []string{"group " + gid}) {
		t.Fatalf("calls after resolution %v", got)
	}
}

func TestControllerGroupMentionFallbackDedup(t *testing.T) {
	const gid = "120363025550050300@g.us"
	b := &mentionBackend{}
	b.setGroupName(func(context.Context, string) (string, error) { return gid, nil }) // raw JID
	b.setGroupDetails(func(context.Context, string) (model.GroupInfo, error) {
		return model.GroupInfo{Name: "12345"}, nil // number only
	})
	b.setContactName(func(context.Context, string) (string, error) { return "Fallback Group", nil })
	h, _ := newMentionHarness(t, b)

	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("resolved immediately: %q %v", name, ok)
	}
	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("second call resolved immediately: %q %v", name, ok)
	}
	h.pump(1) // lookup result
	h.pump(1) // restyle
	if name, ok := h.k.nameOf(gid); !ok || name != "Fallback Group" {
		t.Fatalf("resolved %q %v", name, ok)
	}
	want := []string{"group " + gid, "details " + gid, "contact " + gid}
	if got := b.callList(); !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	// A cached name is reused without calling the backend again.
	if name, ok := h.k.nameOf(gid); !ok || name != "Fallback Group" {
		t.Fatalf("cached %q %v", name, ok)
	}
	if got := b.callList(); !slices.Equal(got, want) {
		t.Fatalf("calls after cache %v", got)
	}
}

func TestControllerGroupMentionStaleLookupDroppedAfterClose(t *testing.T) {
	const gid = "120363025550050400@g.us"
	b := &mentionBackend{}
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	b.setGroupName(func(ctx context.Context, jid string) (string, error) {
		if jid != gid {
			return "", nil
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return "Old Group", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	h, _ := newMentionHarness(t, b)

	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("resolved immediately: %q %v", name, ok)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not start")
	}
	h.k.close()
	close(release)
	h.pump(1) // stale callback is posted and dropped
	if name := h.k.contactNames[gid]; name != "" {
		t.Fatalf("stale lookup stored %q", name)
	}
	if h.s.renames != 0 {
		t.Fatalf("stale lookup restyled %d times", h.s.renames)
	}
	if len(h.post) != 0 {
		t.Fatal("stale lookup queued a restyle")
	}

	b.setGroupName(func(context.Context, string) (string, error) { return "New Group", nil })
	if name, ok := h.k.nameOf(gid); ok || name != "" {
		t.Fatalf("new lookup resolved immediately: %q %v", name, ok)
	}
	h.pump(1) // new result
	h.pump(1) // restyle
	if name, ok := h.k.nameOf(gid); !ok || name != "New Group" {
		t.Fatalf("new session resolved %q %v", name, ok)
	}
}

func TestControllerLocalGroupNameImmediate(t *testing.T) {
	const local = "120363025550050500@g.us"
	b := &mentionBackend{}
	h, s := newMentionHarness(t, b)
	s.list.set([]model.Chat{
		{ID: local, Name: "Local Group", Kind: model.ChatGroup},
		{ID: "raw-visible@g.us", Name: "raw-visible@g.us", Kind: model.ChatGroup},
		{ID: "numeric-visible@g.us", Name: "123456", Kind: model.ChatGroup},
	})
	if name, ok := h.k.nameOf(local); !ok || name != "Local Group" {
		t.Fatalf("local group name = %q %v", name, ok)
	}
	if got := b.callList(); len(got) != 0 {
		t.Fatalf("local group name triggered backend calls %v", got)
	}
	// A raw JID or number is not a display name, even from the sidebar.
	for _, jid := range []string{"raw-visible@g.us", "numeric-visible@g.us"} {
		if name, ok := h.k.nameOf(jid); ok || name != "" {
			t.Fatalf("raw sidebar name accepted for %s: %q %v", jid, name, ok)
		}
	}
}

func TestSidebarMentionNameGroupsAndFallback(t *testing.T) {
	const local = "120363025550050600@g.us"
	const raw = "120363025550050601@g.us"
	const numeric = "120363025550050602@g.us"
	b := &mentionBackend{}
	h, s := newMentionHarness(t, b)
	s.selfJID, s.selfLID, s.selfName = "919800000009@s.whatsapp.net", "123456@lid", "Me Myself"
	s.list.set([]model.Chat{
		{ID: local, Name: "Local Group", Kind: model.ChatGroup},
		{ID: raw, Name: raw, Kind: model.ChatGroup},
		{ID: numeric, Name: "123456", Kind: model.ChatGroup},
	})

	if name, ok := s.mentionName("919800000009:4@s.whatsapp.net"); !ok || name != "Me Myself" {
		t.Fatalf("own name = %q %v", name, ok)
	}
	if name, ok := s.mentionName("123456:2@lid"); !ok || name != "Me Myself" {
		t.Fatalf("own LID name = %q %v", name, ok)
	}
	if name, ok := s.mentionName(local); !ok || name != "Local Group" {
		t.Fatalf("local group in sidebar = %q %v", name, ok)
	}
	if got := b.callList(); len(got) != 0 {
		t.Fatalf("sidebar local names triggered backend calls %v", got)
	}
	for _, jid := range []string{raw, numeric} {
		if name, ok := s.mentionName(jid); ok || name != "" || strings.Contains(name, "@g.us") || name == "123456" {
			t.Fatalf("raw sidebar name exposed for %s: %q %v", jid, name, ok)
		}
	}

	// Open direct chat name is a valid fallback.
	h.k.isOpen = true
	h.k.chat = model.Chat{ID: "direct@s.whatsapp.net", Name: "Open Alice"}
	if name, ok := h.k.nameOf("direct@s.whatsapp.net"); !ok || name != "Open Alice" {
		t.Fatalf("open chat name = %q %v", name, ok)
	}
	// A raw direct chat name is rejected too.
	h.k.chat = model.Chat{ID: "rawdirect@s.whatsapp.net", Name: "rawdirect@s.whatsapp.net"}
	if name, ok := h.k.nameOf("rawdirect@s.whatsapp.net"); ok || name != "" {
		t.Fatalf("raw open chat name accepted: %q %v", name, ok)
	}
}
