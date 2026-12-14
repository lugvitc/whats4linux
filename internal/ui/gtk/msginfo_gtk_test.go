// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// infoPanelOf is the open message info panel of u (nil = none).
func infoPanelOf(u *ui) *msgInfoPanel { return menuStateOf(u.c.Host()).info }

// openInfoStep opens the info panel of message id in the open chat and
// waits for its first load.
func openInfoStep(id string) []uiStep {
	return []uiStep{
		{"open info " + id, func(u *ui) bool {
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, ok := h.Message(chat.ID, id)
			if !ok {
				return false
			}
			if openMessageInfo(h, chat, m) == nil {
				failf("no info panel for %s", id)
			}
			return true
		}},
		{"info loaded " + id, func(u *ui) bool {
			p := infoPanelOf(u)
			return p != nil && p.msgID == id && !p.loading && u.c.Host().SidePanelID() == msgInfoPanelID
		}},
	}
}

// recipientStatus is the reported status of jid in the open panel.
func recipientStatus(p *msgInfoPanel, jid string) model.MessageStatus {
	if p == nil || p.info == nil {
		return -1
	}
	for _, r := range p.info.Recipients {
		if r.JID == jid {
			return r.Status
		}
	}
	return -1
}

func TestMessageInfoPanel(t *testing.T) {
	setupMenu(t)
	fb := newM3(t)
	const hiroshi = "919800030105@s.whatsapp.net" // ps[5] of the m3 fixtures: Sent
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3GroupID),
		openInfoStep(fake.M3MsgReceipts),
		uiStep{"group sections", func(u *ui) bool {
			p := infoPanelOf(u)
			if !p.loaded || p.stack.VisibleChildName() != "info" || p.empty.Visible() {
				failf("group not shown")
			}
			got := labels(p.sections)
			for _, want := range []string{"Read by", "Played by", "Delivered to", "Sent to",
				"Kavya Iyer", "Marco Rossi", "Lucía Fernández", "Owen Brooks", "Fatima Zahra", "Hiroshi Tanaka", "~237128834596345"} {
				if !slices.Contains(got, want) {
					failf("group panel lacks %q: %v", want, got)
				}
			}
			if !hasLabel(p.root, "Final build is up for testing, please try it before 6 pm") {
				failf("no bubble preview")
			}
			if p.status != model.StatusSent {
				failf("preview status %v", p.status)
			}
			if recipientStatus(p, hiroshi) != model.StatusSent {
				failf("hiroshi %v", recipientStatus(p, hiroshi))
			}
			return true
		}},
		// A receipt from a member refreshes the panel (debounced).
		uiStep{"receipt", func(u *ui) bool {
			go fb.SimulateReceipt(fake.M3GroupID, fake.M3MsgReceipts, hiroshi, model.StatusRead)
			return true
		}},
		uiStep{"refreshed", func(u *ui) bool {
			p := infoPanelOf(u)
			return recipientStatus(p, hiroshi) == model.StatusRead && p.refresh == 0
		}},
		// Unrelated events change nothing; a status event raises the ticks.
		uiStep{"status event", func(u *ui) bool {
			h := u.c.Host()
			p := infoPanelOf(u)
			onMessageMenuEvent(h, model.Event{Type: model.EventReceipt, ChatID: fake.M3GroupID, MessageIDs: []string{"other"}})
			if p.refresh != 0 {
				failf("unrelated receipt scheduled a refresh")
			}
			onMessageMenuEvent(h, model.Event{Type: model.EventMessageStatus, ChatID: fake.M3GroupID,
				MessageIDs: []string{fake.M3MsgReceipts}, NewStatus: model.StatusRead})
			if p.status != model.StatusRead || !p.ticks.HasCSSClass("read") || p.refresh == 0 {
				failf("status event: %v", p.status)
			}
			p.scheduleRefresh() // coalesced
			return true
		}},
		uiStep{"status refreshed", func(u *ui) bool { p := infoPanelOf(u); return p.refresh == 0 && !p.loading }},
		// Deleting the message for me closes the panel.
		uiStep{"delete", func(u *ui) bool {
			go fb.DeleteForMe(context.Background(), fake.M3GroupID, []string{fake.M3MsgReceipts})
			return true
		}},
		uiStep{"closed on removal", func(u *ui) bool {
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// Direct chat: "Read" and "Delivered" rows with times, no avatars.
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgReceiptsDirect),
		uiStep{"direct rows", func(u *ui) bool {
			p := infoPanelOf(u)
			got := labels(p.sections)
			if !slices.Contains(got, "Read") || !slices.Contains(got, "Delivered") || slices.Contains(got, "Read by") {
				failf("direct sections %v", got)
			}
			if len(got) != 4 { // two titles, two times
				failf("direct labels %v", got)
			}
			if len(p.info.Recipients) != 1 {
				failf("direct recipients %d", len(p.info.Recipients))
			}
			return true
		}},
		// Revoked elsewhere: the panel closes too.
		uiStep{"revoke closes", func(u *ui) bool {
			onMessageMenuEvent(u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: fake.M3DirectID,
				MessageIDs: []string{fake.M3MsgReceiptsDirect}})
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// A chat switch closes it.
		openInfoStep(fake.M3MsgReceiptsDirect),
		stepOpen(fake.M3GroupID),
		uiStep{"chat switch closes", func(u *ui) bool {
			return infoPanelOf(u) == nil && u.c.Host().SidePanelID() == ""
		}},
		// Not our message: the backend refuses; the error page offers a
		// retry.
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgQuoteTarget),
		uiStep{"error page", func(u *ui) bool {
			p := infoPanelOf(u)
			if p.loaded || p.stack.VisibleChildName() != "error" {
				failf("error page not shown: %s", p.stack.VisibleChildName())
			}
			if !hasLabel(p.root, "Couldn't load message info") {
				failf("no error text")
			}
			p.load(false) // retry
			return true
		}},
		uiStep{"retry fails again", func(u *ui) bool {
			p := infoPanelOf(u)
			return !p.loading && p.stack.VisibleChildName() == "error"
		}},
		// Replacing the panel closes the old one; a late result is dropped.
		uiStep{"replace", func(u *ui) bool {
			old := infoPanelOf(u)
			gen := old.gen
			h := u.c.Host()
			chat, _ := h.OpenChat()
			m, _ := h.Message(chat.ID, fake.M3MsgReceiptsDirect)
			p := openMessageInfo(h, chat, m)
			if !old.closed || infoPanelOf(u) != p {
				failf("old panel not closed")
			}
			old.loadResult(gen, model.MessageInfo{}, nil)
			old.load(false)
			old.scheduleRefresh()
			if old.info != nil || old.refresh != 0 {
				failf("closed panel changed")
			}
			return true
		}},
		uiStep{"replacement loaded", func(u *ui) bool { p := infoPanelOf(u); return p.loaded && !p.loading }},
		uiStep{"close", func(u *ui) bool {
			u.c.Host().CloseSidePanel(msgInfoPanelID)
			return infoPanelOf(u) == nil
		}},
	)...)
}

// TestMessageInfoEmpty: a message nobody has a receipt for (a group
// without a known roster) shows the empty note.
func TestMessageInfoEmpty(t *testing.T) {
	setupMenu(t)
	runUISteps(t, newM3(t), Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3DirectID),
		openInfoStep(fake.M3MsgReceiptsDirect),
		uiStep{"empty", func(u *ui) bool {
			p := infoPanelOf(u)
			p.loadResult(p.gen, model.MessageInfo{ChatID: "x@g.us", Status: model.StatusRead}, nil)
			if !p.empty.Visible() || len(labels(p.sections)) != 0 || p.status != model.StatusRead {
				failf("empty note")
			}
			// An error after a load keeps the shown report.
			p.loadResult(p.gen, model.MessageInfo{}, model.ErrNotFound)
			if p.stack.VisibleChildName() != "info" {
				failf("error replaced the report")
			}
			// A cancelled load after close is ignored.
			p.loadResult(p.gen, model.MessageInfo{}, context.Canceled)
			return true
		}},
	)...)
}

// infoBackend is the m3 fake with an avatar for every member and counted
// MessageInfoOf calls.
type infoBackend struct {
	*fake.Backend
	avatar string // PNG path returned for every JID
	mu     sync.Mutex
	infos  int
	asked  map[string]int
}

func (b *infoBackend) AvatarPath(_ context.Context, jid string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked[jid]++
	return b.avatar, nil
}

func (b *infoBackend) MessageInfoOf(ctx context.Context, chatID, id string) (model.MessageInfo, error) {
	b.mu.Lock()
	b.infos++
	b.mu.Unlock()
	return b.Backend.MessageInfoOf(ctx, chatID, id)
}

func (b *infoBackend) counts(jid string) (infos, asked int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.infos, b.asked[jid]
}

// writeTestPNG writes a small opaque PNG.
func writeTestPNG(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	path := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

// rowOf is the recipient row of jid in section title (nil = none).
func rowOf(p *msgInfoPanel, title, jid string) *recipientRow {
	if b := p.blocks[title]; b != nil {
		return b.rows[jid]
	}
	return nil
}

func TestMessageInfoAvatarsAndReuse(t *testing.T) {
	setupMenu(t)
	b := &infoBackend{Backend: newM3(t), avatar: writeTestPNG(t), asked: map[string]int{}}
	const kavya = "919800030100@s.whatsapp.net"
	const hiroshi = "919800030105@s.whatsapp.net"
	var made int
	var kavyaRow *recipientRow
	var loadsBefore int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M3GroupID),
		openInfoStep(fake.M3MsgReceipts),
		// Recipient avatars load (registered with the panel's jobs).
		uiStep{"avatar loaded", func(u *ui) bool {
			p := infoPanelOf(u)
			r := rowOf(p, "Read by", kavya)
			if r == nil {
				failf("no row for Kavya")
				return true
			}
			_, asked := b.counts(kavya)
			return asked > 0 && r.avatar.image != nil && r.avatar.image.Visible()
		}},
		// Re-rendering the same report keeps every row and avatar.
		uiStep{"re-render", func(u *ui) bool {
			p := infoPanelOf(u)
			made, kavyaRow = p.avatarsMade, rowOf(p, "Read by", kavya)
			p.render()
			p.render()
			if p.avatarsMade != made || rowOf(p, "Read by", kavya) != kavyaRow {
				failf("re-render recreated rows: %d -> %d", made, p.avatarsMade)
			}
			return true
		}},
		// A receipt moves Hiroshi from "Sent to" into "Read by" (one
		// section per recipient, no longer also under "Delivered to"): only
		// his new row is created, the old one goes.
		uiStep{"receipt", func(u *ui) bool {
			go b.SimulateReceipt(fake.M3GroupID, fake.M3MsgReceipts, hiroshi, model.StatusRead)
			return true
		}},
		uiStep{"moved", func(u *ui) bool {
			p := infoPanelOf(u)
			if rowOf(p, "Read by", hiroshi) == nil {
				return false
			}
			if rowOf(p, "Sent to", hiroshi) != nil {
				failf("stale Sent row")
			}
			if rowOf(p, "Read by", kavya) != kavyaRow {
				failf("Kavya's row recreated")
			}
			if p.avatarsMade > made+2 {
				failf("avatars made %d -> %d", made, p.avatarsMade)
			}
			return true
		}},
		// A refresh asked while a load is in flight waits for it, then
		// runs exactly once more.
		uiStep{"refresh while loading", func(u *ui) bool {
			p := infoPanelOf(u)
			if p.loading || p.refresh != 0 {
				return false
			}
			loadsBefore, _ = b.counts("")
			p.load(true)
			p.scheduleRefresh()
			p.scheduleRefresh()
			if p.refresh != 0 || !p.again {
				failf("refresh did not wait for the load")
			}
			return true
		}},
		uiStep{"reloaded once", func(u *ui) bool {
			p := infoPanelOf(u)
			infos, _ := b.counts("")
			return infos == loadsBefore+2 && !p.loading && !p.again && p.refresh == 0
		}},
		// A refresh timer that fires during a load defers to it too.
		uiStep{"timer during load", func(u *ui) bool {
			p := infoPanelOf(u)
			loadsBefore, _ = b.counts("")
			p.scheduleRefresh()
			p.load(true)
			return true
		}},
		uiStep{"timer deferred", func(u *ui) bool {
			p := infoPanelOf(u)
			infos, _ := b.counts("")
			return infos == loadsBefore+2 && !p.loading && !p.again && p.refresh == 0
		}},
		// Closing releases every avatar job.
		uiStep{"close", func(u *ui) bool {
			p := infoPanelOf(u)
			jobs := jobsOf(p.avatars)
			u.c.Host().CloseSidePanel(msgInfoPanelID)
			if jobs.wanted(kavya) || jobs.wanted(hiroshi) || len(p.blocks) != 0 {
				failf("jobs kept after close")
			}
			return true
		}},
	)...)
}
