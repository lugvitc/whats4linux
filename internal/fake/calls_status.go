package fake

import "github.com/lugvitc/whats4linux/internal/model"

// SimulateMissedCall has the caller of the ringing call give up: it is over
// without anybody having taken it. Ignored while none rings.
func (b *Backend) SimulateMissedCall() { b.stopRinging(model.CallEndMissed) }

// SimulateCallTakenElsewhere has the user take the ringing call on their phone.
func (b *Backend) SimulateCallTakenElsewhere() { b.stopRinging("") }

func (b *Backend) stopRinging(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.Direction != model.CallIncoming || b.call.State != model.CallStateRinging {
		return
	}
	b.call.EndReason = reason
	b.setCallLocked(model.CallStateEnded)
	b.walkCallLocked(b.call.ID, model.CallStateIdle)
}
