// Package js hosts the goja-based JavaScript extension runtime (issue #35).
//
// It is intentionally a thin, dependency-free wrapper over goja: extension
// scripts run in one shared global context and may call Go functions exposed
// through SetFunc. Higher-level extension loading (discovering and loading
// user scripts, wiring host APIs) lives elsewhere.
package js

import (
	"sync"

	"github.com/dop251/goja"
)

// Runtime is a goja JavaScript runtime with serialized access.
//
// A goja.Runtime must not be entered from multiple goroutines at once; the
// mutex serializes Run and SetFunc. Values returned by Run are owned by the
// runtime and must not be used concurrently with another Run.
type Runtime struct {
	mu sync.Mutex
	vm *goja.Runtime
}

// New creates a Runtime with a fresh global object.
func New() *Runtime {
	return &Runtime{vm: goja.New()}
}

// SetFunc exposes a Go function to scripts under name. fn may be any Go
// function whose parameters and results goja can convert (ints, strings,
// bools, slices/maps, error). It returns an error if goja cannot bind fn.
func (r *Runtime) SetFunc(name string, fn any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vm.Set(name, fn)
}

// Run evaluates source in the shared global context and returns the
// completion value. Top-level declarations persist across Run calls.
func (r *Runtime) Run(source string) (goja.Value, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vm.RunString(source)
}
