package updater

import (
	"context"
	"sync"
)

// State represents the update manager lifecycle.
type State int

const (
	StateIdle State = iota
	StateChecking
	StateAvailable
	StateDownloading
	StateApplying
	StateFailed
)

// Snapshot is an immutable view of Manager state for UI consumption.
type Snapshot struct {
	State            State
	Channel          Channel
	Latest           *Release
	ChannelMigration bool
	Progress         float64
	Err              error
	DownloadedPath   string
}

// Manager coordinates update checks, downloads, cancellation, and channel
// invalidation outside of UI widgets.
type Manager struct {
	mu               sync.Mutex
	client           *Client
	installedChannel Channel
	channel          Channel
	gen              uint64
	cancel           context.CancelFunc
	snap             Snapshot
}

// NewManager creates a Manager backed by client (DefaultClient if nil).
// installedChannel is snapshotted once and preserved across SetChannel calls
// so cross-channel migrations (e.g. Nightly -> Stable) are detected accurately.
func NewManager(client *Client, initialChannel Channel) *Manager {
	if client == nil {
		client = DefaultClient()
	}
	if initialChannel != ChannelNightly {
		initialChannel = ChannelStable
	}
	return &Manager{
		client:           client,
		installedChannel: initialChannel,
		channel:          initialChannel,
		snap:             Snapshot{State: StateIdle, Channel: initialChannel},
	}
}

// InstalledChannel returns the channel the running app started on.
func (m *Manager) InstalledChannel() Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.installedChannel
}

// FinishApply transitions the manager out of StateApplying after Apply returns.
func (m *Manager) FinishApply(applyErr error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if applyErr != nil {
		m.snap.State = StateFailed
		m.snap.Err = applyErr
		return
	}
	m.snap.State = StateIdle
	m.snap.Err = nil
}

// Snapshot returns the current manager state.
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.snap
	if m.snap.Latest != nil {
		rel := *m.snap.Latest
		cp.Latest = &rel
	}
	return cp
}

// SetChannel switches the selected channel, invalidates any cached release
// data, and cancels any in-flight check/download belonging to the old channel.
func (m *Manager) SetChannel(ch Channel) {
	if ch != ChannelNightly {
		ch = ChannelStable
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.channel == ch {
		return
	}
	m.channel = ch
	m.gen++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.snap = Snapshot{State: StateIdle, Channel: ch}
}

// Cancel stops any in-flight check or download and resets state to Idle.
func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gen++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.snap = Snapshot{State: StateIdle, Channel: m.channel}
}

// CheckAsync checks for updates on the active channel in a background goroutine.
// Results belonging to a superseded channel or canceled call are discarded.
func (m *Manager) CheckAsync(parent context.Context, currentVersion string, installedChannel Channel, onDone func(Snapshot, CheckResult, error)) {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(parent)
	m.cancel = cancel
	m.gen++
	gen := m.gen
	ch := m.channel
	client := m.client
	m.snap = Snapshot{State: StateChecking, Channel: ch}
	m.mu.Unlock()

	go func() {
		res, err := client.CheckChannel(ctx, currentVersion, installedChannel, ch)
		m.mu.Lock()
		if m.gen != gen {
			m.mu.Unlock()
			return
		}
		m.cancel = nil
		if err != nil {
			m.snap = Snapshot{State: StateFailed, Channel: ch, Err: err}
			snap := m.snap
			m.mu.Unlock()
			if onDone != nil {
				onDone(snap, CheckResult{}, err)
			}
			return
		}
		rel := res.Latest
		if res.Available {
			m.snap = Snapshot{
				State:            StateAvailable,
				Channel:          ch,
				Latest:           &rel,
				ChannelMigration: res.ChannelMigration,
			}
		} else {
			m.snap = Snapshot{State: StateIdle, Channel: ch, Latest: &rel}
		}
		snap := m.snap
		m.mu.Unlock()
		if onDone != nil {
			onDone(snap, res, nil)
		}
	}()
}

// DownloadAsync downloads and verifies the currently cached release.
// Discards progress and completion callbacks if the channel changed mid-download.
func (m *Manager) DownloadAsync(parent context.Context, destDir string, onProgress func(float64), onDone func(Snapshot, string, error)) {
	m.mu.Lock()
	if m.snap.Latest == nil {
		m.mu.Unlock()
		return
	}
	rel := *m.snap.Latest
	ch := m.channel
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(parent)
	m.cancel = cancel
	m.gen++
	gen := m.gen
	client := m.client
	m.snap = Snapshot{State: StateDownloading, Channel: ch, Latest: &rel}
	m.mu.Unlock()

	go func() {
		dest, err := client.DownloadAndVerify(ctx, rel, destDir, func(done, total int64) {
			if total <= 0 {
				return
			}
			frac := float64(done) / float64(total)
			m.mu.Lock()
			stale := m.gen != gen
			if !stale {
				m.snap.Progress = frac
			}
			m.mu.Unlock()
			if !stale && onProgress != nil {
				onProgress(frac)
			}
		})
		m.mu.Lock()
		if m.gen != gen {
			m.mu.Unlock()
			return
		}
		m.cancel = nil
		if err != nil {
			m.snap = Snapshot{State: StateFailed, Channel: ch, Latest: &rel, Err: err}
			snap := m.snap
			m.mu.Unlock()
			if onDone != nil {
				onDone(snap, "", err)
			}
			return
		}
		m.snap = Snapshot{State: StateApplying, Channel: ch, Latest: &rel, Progress: 1, DownloadedPath: dest}
		snap := m.snap
		m.mu.Unlock()
		if onDone != nil {
			onDone(snap, dest, nil)
		}
	}()
}
