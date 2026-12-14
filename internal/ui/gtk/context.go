// Package gtkui is the experimental native GTK4 user interface.
//
// All widget code runs on the GTK main thread. Backend events arrive on
// goroutines and are marshalled onto the main loop with Context.Post.
package gtkui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Context is shared by all UI components.
type Context struct {
	Ctx     context.Context
	Backend model.Backend
	Now     func() time.Time
	Dark    func() bool
	Post    func(f func()) // run f on GTK main loop; no-op after shutdown
	Toast   func(text string)

	active latest // SetActiveChat calls

	h     *Host       // the extension facade (host)
	prefs *prefsState // last applied settings (prefsState)
}

// activeChatSetter is the optional backend hook for the open chat (unread
// and notification suppression). *backend.Backend implements it.
type activeChatSetter interface{ SetActiveChat(chatID string) }

// setActiveChat tells the backend which chat is open ("" = none), off the
// main thread; when calls overlap, the newest wins.
func (c *Context) setActiveChat(chatID string) {
	if c == nil {
		return
	}
	a, ok := c.Backend.(activeChatSetter)
	if !ok {
		return
	}
	c.active.run(func() { a.SetActiveChat(chatID) })
}

// toast shows a short in-app notice (no-op without a toast surface).
func (c *Context) toast(text string) {
	if c != nil && c.Toast != nil {
		c.Toast(text)
	}
}

// latest runs submitted functions on goroutines, one at a time, skipping
// any that a newer submission has superseded: the final effect is always
// the newest call's. Submitting never blocks.
type latest struct {
	seq  atomic.Uint64
	exec sync.Mutex
}

// runNow runs f on the calling goroutine once the f running now (if any)
// has finished; fs queued before it are skipped. It is a barrier: nothing
// queued earlier writes after it.
func (l *latest) runNow(f func()) {
	l.seq.Add(1)
	l.exec.Lock()
	defer l.exec.Unlock()
	f()
}

func (l *latest) run(f func()) {
	s := l.seq.Add(1)
	go func() {
		l.exec.Lock()
		defer l.exec.Unlock()
		if l.seq.Load() == s {
			f()
		}
	}()
}

// poster schedules functions on the main loop and drops them once the UI has
// shut down, so late backend events never touch destroyed widgets.
type poster struct {
	mu       sync.Mutex
	down     bool
	schedule func(func())
}

func newPoster(schedule func(func())) *poster {
	return &poster{schedule: schedule}
}

// newMainLoopPoster schedules onto the default GLib main context.
func newMainLoopPoster() *poster {
	return newPoster(func(f func()) { glib.IdleAdd(f) })
}

func (p *poster) post(f func()) {
	if f == nil {
		return
	}
	p.mu.Lock()
	down := p.down
	p.mu.Unlock()
	if down {
		return
	}
	p.schedule(func() {
		// Re-check on the main loop: shutdown may have happened while queued.
		if p.isDown() {
			return
		}
		f()
	})
}

func (p *poster) isDown() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.down
}

func (p *poster) shutdown() {
	p.mu.Lock()
	p.down = true
	p.mu.Unlock()
}
