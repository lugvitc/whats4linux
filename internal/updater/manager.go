package updater

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Source finds, fetches and starts updates.
type Source interface {
	// CanInstall reports whether an update can replace this installation.
	// If not, the user is only told about it.
	CanInstall() bool
	Latest(ctx context.Context, ch Channel) (Release, error)
	// Download returns the verified package.
	Download(ctx context.Context, rel Release, progress func(done, total int64)) (string, error)
	// Restart makes file the program that starts once this process ends.
	Restart(file string) error
	// Started is called when this process is up. It reports whether an
	// update failed to start and this is the restored version.
	Started() (restored bool)
}

// State is what the updater is doing.
type State int

const (
	Idle State = iota
	Checking
	Current   // nothing newer
	Available // Snapshot.Offer says what
	Downloading
	Ready      // downloaded; Restart installs it
	Restarting // this process should end now
)

// Step names what failed.
type Step int

const (
	NoStep Step = iota
	CheckStep
	DownloadStep
	RestartStep
)

// Snapshot is the state the UI shows.
type Snapshot struct {
	State       State
	Channel     Channel // the one the user follows
	Offer       Offer
	Release     Release // from Current on
	Done, Total int64   // bytes, while Downloading
	Failed      Step    // the last action, if it failed
	Err         error
}

func (s Snapshot) busy() bool {
	return s.State == Checking || s.State == Downloading || s.State == Restarting
}

// Manager runs one action at a time and keeps its state for whoever shows it.
// Safe for concurrent use.
type Manager struct {
	src     Source
	version string
	build   Channel

	mu     sync.Mutex
	snap   Snapshot
	file   string
	op     int // grows with every action: late results are dropped
	cancel context.CancelFunc
	subs   map[int]func()
	subID  int
}

// NewManager returns the manager of a build: its version and channel
// (BuildChannel). It follows the build's own channel until SetChannel.
func NewManager(src Source, version string, build Channel) *Manager {
	return &Manager{src: src, version: version, build: build, snap: Snapshot{Channel: build}, subs: map[int]func(){}}
}

// Build is the channel of the running build.
func (m *Manager) Build() Channel { return m.build }

// CanInstall is Source.CanInstall.
func (m *Manager) CanInstall() bool { return m.src.CanInstall() }

// Started is Source.Started.
func (m *Manager) Started() bool { return m.src.Started() }

// Snapshot returns the current state.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap
}

// Subscribe calls changed (on any goroutine) after the state changed, until
// the returned function is called.
func (m *Manager) Subscribe(changed func()) (stop func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subID++
	id := m.subID
	m.subs[id] = changed
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, id)
	}
}

// change applies f and tells the subscribers. f returns false to do nothing.
func (m *Manager) change(f func(s *Snapshot) bool) bool {
	m.mu.Lock()
	if !f(&m.snap) {
		m.mu.Unlock()
		return false
	}
	subs := make([]func(), 0, len(m.subs))
	for _, s := range m.subs {
		subs = append(subs, s)
	}
	m.mu.Unlock()
	for _, s := range subs {
		s()
	}
	return true
}

// begin starts an action if allowed says so. The context ends with the
// action; during reports whether the action is still the current one.
func (m *Manager) begin(ctx context.Context, state State, allowed func(Snapshot) bool) (_ context.Context, op int, ok bool) {
	ok = m.change(func(s *Snapshot) bool {
		if s.busy() || !allowed(*s) {
			return false
		}
		m.op++
		op = m.op
		ctx, m.cancel = context.WithCancel(ctx)
		s.State, s.Failed, s.Err, s.Done, s.Total = state, NoStep, nil, 0, 0
		return true
	})
	return ctx, op, ok
}

// during applies f if op is still the current action.
func (m *Manager) during(op int, f func(s *Snapshot)) bool {
	return m.change(func(s *Snapshot) bool {
		if m.op != op {
			return false
		}
		f(s)
		return true
	})
}

// stop ends the current action without a result. m.mu is held.
func (m *Manager) stop() {
	m.op++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

// SetChannel follows ch from now on. What was found for the other channel is
// dropped.
func (m *Manager) SetChannel(ch Channel) {
	m.change(func(s *Snapshot) bool {
		if s.Channel == ch || s.State == Restarting {
			return false
		}
		m.stop()
		*s = Snapshot{Channel: ch}
		return true
	})
}

// Check looks for a release and returns when it knows. It does nothing
// (false) while something else runs or an update is ready.
func (m *Manager) Check(ctx context.Context) bool {
	ctx, op, ok := m.begin(ctx, Checking, func(s Snapshot) bool { return s.State != Ready })
	if !ok {
		return false
	}
	ch := m.Snapshot().Channel
	rel, err := m.src.Latest(ctx, ch)
	return m.during(op, func(s *Snapshot) {
		m.stop()
		if err != nil {
			*s = Snapshot{Channel: ch, Failed: CheckStep, Err: err}
			return
		}
		*s = m.found(ch, rel)
	})
}

// found is the state after rel was found on ch.
func (m *Manager) found(ch Channel, rel Release) Snapshot {
	s := Snapshot{State: Current, Channel: ch, Release: rel, Offer: offerFor(m.version, m.build, rel)}
	if s.Offer != NoOffer {
		s.State = Available
	}
	return s
}

// Download fetches the release that Check found, or the one that replaced it
// since (the files of a nightly release are exchanged every day), and returns
// when it is done. If that is no longer the same offer, it only shows it.
func (m *Manager) Download(ctx context.Context) {
	if !m.src.CanInstall() {
		return
	}
	ctx, op, ok := m.begin(ctx, Downloading, func(s Snapshot) bool { return s.State == Available })
	if !ok {
		return
	}
	known := m.Snapshot()
	rel, err := m.src.Latest(ctx, known.Channel)
	if _, ok := errors.AsType[*RateLimitError](err); ok {
		rel, err = known.Release, nil // downloads do not count
	}
	if err != nil {
		m.during(op, func(s *Snapshot) {
			m.stop()
			s.State, s.Failed, s.Err = Available, DownloadStep, err
		})
		return
	}
	now := m.found(known.Channel, rel)
	if !m.during(op, func(s *Snapshot) {
		if now.Offer != known.Offer {
			m.stop()
			*s = now
			return
		}
		s.Release = rel
	}) || now.Offer != known.Offer {
		return
	}
	var told int64
	file, err := m.src.Download(ctx, rel, func(done, total int64) {
		if done >= told && done-told < total/200 && done != total {
			return // the bar would not move
		}
		told = done
		m.during(op, func(s *Snapshot) { s.Done, s.Total = done, total })
	})
	m.during(op, func(s *Snapshot) {
		m.stop()
		if err != nil {
			s.State, s.Failed, s.Err = Available, DownloadStep, err
			return
		}
		s.State, m.file = Ready, file
	})
}

// Cancel stops a download.
func (m *Manager) Cancel() {
	m.change(func(s *Snapshot) bool {
		if s.State != Downloading {
			return false
		}
		m.stop()
		s.State = Available
		return true
	})
}

// Restart installs the downloaded update. After true the caller must end
// this process: the new version starts then.
func (m *Manager) Restart() bool {
	_, op, ok := m.begin(context.Background(), Restarting, func(s Snapshot) bool { return s.State == Ready })
	if !ok {
		return false
	}
	m.mu.Lock()
	file := m.file
	m.mu.Unlock()
	err := m.src.Restart(file)
	if err != nil {
		m.during(op, func(s *Snapshot) {
			m.stop()
			s.State, s.Failed, s.Err = Ready, RestartStep, err
			if errors.Is(err, ErrChecksum) {
				s.State = Available // the file broke since: download it again
			}
		})
	}
	return err == nil
}

// Schedule says when Run checks on its own.
type Schedule struct {
	Enabled func() bool
	Last    func() time.Time // the last successful check
	Checked func(time.Time)
	Found   func(Snapshot) // an update, or the newer channel the user picked
}

const (
	// One request a day is enough for both channels, and the limit GitHub
	// sets for a network (60 an hour) stays far away.
	checkEvery = 24 * time.Hour
	// How often Run looks whether a check is due. Also the wait after a
	// failed one.
	dueEvery = time.Hour
	// The start of the app is busy enough.
	firstLook = 10 * time.Second
)

// Run checks once a day until ctx ends, also in an app that stays open.
func (m *Manager) Run(ctx context.Context, s Schedule) {
	for wait := firstLook; ; wait = dueEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		// A time in the future comes from a clock that was wrong.
		since := time.Since(s.Last())
		if !s.Enabled() || since >= 0 && since < checkEvery {
			continue
		}
		if !m.Check(ctx) {
			continue
		}
		if snap := m.Snapshot(); snap.Failed == NoStep {
			s.Checked(time.Now())
			if snap.Offer == Update || snap.Offer == Switch {
				s.Found(snap)
			}
		}
	}
}
