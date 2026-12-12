package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// M3 integration (T12) fixes of the fake's receipts.

// A receipt from someone who is not a member (left, or never was) is kept
// as a row for message info but never counts towards the group ticks, like
// the real backend's member-only count.
func TestSimulateReceiptNonMemberNotCounted(t *testing.T) {
	b := newMB(t, "m3")
	id := M3MsgReceipts // 2 read, 1 played, 2 delivered, 2 sent of 7
	// Everyone but the LID member has it delivered.
	b.SimulateReceipt(M3GroupID, id, m3Member(5), model.StatusDelivered)
	waitFor(t, b, isType(model.EventReceipt))
	noEvent(t, b)
	// A leaver's receipt is recorded, but 6 of 7 members is not everyone.
	b.SimulateReceipt(M3GroupID, id, m3Reactor(0), model.StatusDelivered)
	waitFor(t, b, isType(model.EventReceipt))
	noEvent(t, b)
	if st := msgOf(t, b, M3GroupID, id).Status; st != model.StatusSent {
		t.Fatalf("a non-member's receipt completed delivery: %v", st)
	}
	// The last member: delivered.
	b.SimulateReceipt(M3GroupID, id, M3LIDMemberJID, model.StatusDelivered)
	waitFor(t, b, isType(model.EventReceipt))
	if ms := waitFor(t, b, isType(model.EventMessageStatus)); ms.NewStatus != model.StatusDelivered {
		t.Fatalf("status %+v", ms)
	}
	// Without a known roster any receipt still proves delivery (M2 rule).
	if got := aggregateAmong([]model.RecipientStatus{{JID: "x@s.whatsapp.net", Status: model.StatusRead}}, nil, false); got != model.StatusDelivered {
		t.Fatalf("no roster: %v", got)
	}
}

// A message that failed to send keeps its status: a (late) receipt is
// recorded and announced like the real backend does, the ticks never move.
func TestSimulateReceiptFailedMessage(t *testing.T) {
	b := newMB(t, "m3")
	b.mu.Lock()
	i, err := b.msgIndexLocked(M3DirectID, M3MsgReceiptsDirect)
	if err != nil {
		b.mu.Unlock()
		t.Fatal(err)
	}
	b.msgs[M3DirectID][i].Status = model.StatusFailed
	delete(b.x.receipts, msgKey{M3DirectID, M3MsgReceiptsDirect}) // no receipt recorded yet
	b.mu.Unlock()
	b.SimulateReceipt(M3DirectID, M3MsgReceiptsDirect, M3DirectID, model.StatusRead)
	waitFor(t, b, isType(model.EventReceipt))
	noEvent(t, b)
	if st := msgOf(t, b, M3DirectID, M3MsgReceiptsDirect).Status; st != model.StatusFailed {
		t.Fatalf("failed message advanced to %v", st)
	}
}
