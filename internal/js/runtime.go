package js

import (
	"sync"

	"github.com/dop251/goja"
)

// Runtime is a goja-based JavaScript evaluation runtime.
type Runtime struct {
	mu sync.Mutex
	vm *goja.Runtime
	// funcs maps Go function names to JS-callable implementations.
	funcs map[string]any
}

// New creates a new Runtime with no built-in functions.
func New() *Runtime {
	vm := goja.New()
	return &Runtime{vm: vm, funcs: map[string]any{}}
}

// SetFunc registers a Go function under name.
func (r *Runtime) SetFunc(name string, fn any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.funcs[name] = fn
}

// Run evaluates source in the runtime's VM.
func (r *Runtime) Run(source string) (goja.Value, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.vm.RunString(source)
}
