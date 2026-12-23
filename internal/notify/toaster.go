package notify

import (
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// closeWait bounds how long Close waits for the toasts to be taken back.
const closeWait = 2 * time.Second

// driver is the system side of a toaster. Every call is made on one OS
// thread, which nothing else uses.
type driver interface {
	push(xml string) error // show one toast document
	clear() error          // take back every toast of the app
}

// toaster implements Toaster on a driver. The driver cannot address a single
// toast, so the app's toasts are cleared once the last current one is
// withdrawn.
type toaster struct {
	open    func(activated func(args, reply string)) driver // called on the worker thread, before the first toast
	handler atomic.Pointer[func(Action)]

	mu      sync.Mutex
	wake    *sync.Cond // queue or closed changed
	queue   []func(driver)
	started bool
	closed  bool
	done    chan struct{} // the worker ended

	live map[string]struct{} // IDs of the toasts shown; worker only
}

func newToaster(open func(activated func(args, reply string)) driver) *toaster {
	t := &toaster{open: open, done: make(chan struct{}), live: map[string]struct{}{}}
	t.wake = sync.NewCond(&t.mu)
	return t
}

func (t *toaster) SetHandler(h func(Action)) {
	if h == nil {
		t.handler.Store(nil)
		return
	}
	t.handler.Store(&h)
}

// activated is the driver's activation callback. Any thread.
func (t *toaster) activated(args, reply string) {
	a, ok := parseActivation(args, reply)
	if !ok {
		return
	}
	if h := t.handler.Load(); h != nil {
		(*h)(a)
	}
}

func (t *toaster) Show(o Options) {
	t.do(func(d driver) {
		if err := d.push(toastXML(o)); err != nil {
			log.Printf("notify: show: %v", err)
			return
		}
		t.live[o.ID] = struct{}{}
	})
}

func (t *toaster) Withdraw(id string) {
	t.do(func(d driver) {
		if _, ok := t.live[id]; !ok {
			return
		}
		delete(t.live, id)
		if len(t.live) == 0 {
			t.clear(d)
		}
	})
}

func (t *toaster) clear(d driver) {
	if err := d.clear(); err != nil {
		log.Printf("notify: withdraw: %v", err)
	}
}

func (t *toaster) Close() {
	t.SetHandler(nil)
	t.mu.Lock()
	t.queue, t.closed = nil, true
	started := t.started
	t.wake.Signal()
	t.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-t.done:
	case <-time.After(closeWait):
	}
}

// do queues f for the worker, which the first call starts.
func (t *toaster) do(f func(driver)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.queue = append(t.queue, f)
	if !t.started {
		t.started = true
		go t.work()
	}
	t.wake.Signal()
}

// work runs the queue until Close. The goroutine keeps its OS thread (COM is
// initialized per thread) and never gives it back.
func (t *toaster) work() {
	runtime.LockOSThread()
	defer close(t.done)
	d := t.open(t.activated)
	for {
		t.mu.Lock()
		for len(t.queue) == 0 && !t.closed {
			t.wake.Wait()
		}
		jobs, closed := t.queue, t.closed
		t.queue = nil
		t.mu.Unlock()
		for _, f := range jobs {
			guard(d, f)
		}
		if closed {
			if len(t.live) > 0 {
				guard(d, t.clear)
			}
			return
		}
	}
}

// guard runs f; a panic (go-ole's MustQueryInterface) costs one toast, not
// the app.
func guard(d driver, f func(driver)) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("notify: toast failed (%T)", r)
		}
	}()
	f(d)
}
