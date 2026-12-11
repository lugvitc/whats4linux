// Package gtkui is the experimental native GTK4 user interface.
//
// All widget code runs on the GTK main thread. Backend events arrive on
// goroutines and are marshalled onto the main loop with Context.Post.
package gtkui

import (
	"context"
	"sync"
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
