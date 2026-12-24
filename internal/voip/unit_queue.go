package voip

import (
	"sync"
	"time"
)

type queuedAccessUnit struct {
	data        []byte
	orientation int
	kind        unitKind
}

type unitKind int

const (
	unitDelta    unitKind = iota // needs the pictures before it
	unitSettings                 // parameter sets, which later pictures need
	unitKey                      // decodes on its own
)

// classifyUnit looks at the NAL units of an Annex-B access unit.
func classifyUnit(au []byte) unitKind {
	kind := unitDelta
	for off := 0; off < len(au); {
		idx, n := startCode(au, off)
		if idx < 0 || idx+n >= len(au) {
			break
		}
		switch au[idx+n] & 0x1f {
		case 5: // IDR slice
			return unitKey
		case 7, 8: // SPS, PPS
			kind = unitSettings
		}
		off = idx + n + 1
	}
	return kind
}

// unitQueue holds the access units ffmpeg has not taken yet. When ffmpeg
// falls behind, whole stretches up to a keyframe are left out: a delta frame
// is the change since the one before it, so leaving out single ones smears the
// picture until the next keyframe.
type unitQueue struct {
	ready chan struct{} // has a value when there may be something to pop

	mu     sync.Mutex
	units  []queuedAccessUnit
	bytes  int
	keyFor time.Time // until then delta frames are refused
}

func newUnitQueue() unitQueue {
	return unitQueue{ready: make(chan struct{}, 1)}
}

// push queues au, making room if it can, and reports whether it was taken.
func (q *unitQueue) push(au []byte, orientation int, now time.Time) bool {
	if len(au) == 0 || len(au) > videoQueueBytes {
		return false
	}
	unit := queuedAccessUnit{data: au, orientation: orientation, kind: classifyUnit(au)}
	q.mu.Lock()
	defer q.mu.Unlock()
	if unit.kind == unitDelta && now.Before(q.keyFor) {
		return false
	}
	if !q.fits(unit) {
		switch unit.kind {
		case unitKey:
			q.dropBefore(len(q.units))
		case unitSettings: // never lost: the next keyframe needs them
			q.truncate(len(q.units) - 1)
		default:
			q.dropBefore(q.newestKey())
		}
	}
	if !q.fits(unit) {
		// What is queued still shows; after it only a keyframe helps.
		q.keyFor = now.Add(keyframeWait)
		return false
	}
	if unit.kind == unitKey {
		q.keyFor = time.Time{}
	}
	q.units = append(q.units, unit)
	q.bytes += len(au)
	select {
	case q.ready <- struct{}{}:
	default:
	}
	return true
}

func (q *unitQueue) fits(unit queuedAccessUnit) bool {
	return len(q.units) < videoQueueUnits && q.bytes+len(unit.data) <= videoQueueBytes
}

// newestKey returns the index of the last queued keyframe, 0 without one.
func (q *unitQueue) newestKey() int {
	for i := len(q.units) - 1; i > 0; i-- {
		if q.units[i].kind == unitKey {
			return i
		}
	}
	return 0
}

// dropBefore drops the units before index n except the newest parameter sets.
func (q *unitQueue) dropBefore(n int) {
	settings := -1
	for i := range n {
		if q.units[i].kind == unitSettings {
			settings = i
		}
	}
	if settings >= 0 {
		n--
		q.units[n] = q.units[settings]
	}
	clear(q.units[:n])
	q.units = q.units[n:]
	q.recount()
}

// truncate keeps the first n units.
func (q *unitQueue) truncate(n int) {
	clear(q.units[n:])
	q.units = q.units[:n]
	q.recount()
}

func (q *unitQueue) recount() {
	q.bytes = 0
	for _, u := range q.units {
		q.bytes += len(u.data)
	}
}

func (q *unitQueue) pop() (queuedAccessUnit, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.units) == 0 {
		return queuedAccessUnit{}, false
	}
	unit := q.units[0]
	q.units[0] = queuedAccessUnit{}
	q.units = q.units[1:]
	q.bytes -= len(unit.data)
	return unit, true
}
