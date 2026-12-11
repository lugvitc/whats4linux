package api

// eventSink receives the backend's UI events. It replaces the Wails runtime
// event bus; Task 6 turns these name+payload pairs into typed model events.
type eventSink func(name string, payload any)

// noopSink drops every event. It is the default until a sink is installed.
func noopSink(string, any) {}

// SetEventSink installs the sink that receives backend events. A nil sink
// restores the no-op default. Call it before Startup.
func (a *Api) SetEventSink(sink func(name string, payload any)) {
	a.sinkMu.Lock()
	defer a.sinkMu.Unlock()
	a.sink = sink
}

// emit forwards one event to the installed sink (no-op when none is set).
func (a *Api) emit(name string, payload any) {
	a.sinkMu.RLock()
	sink := a.sink
	a.sinkMu.RUnlock()
	if sink == nil {
		sink = noopSink
	}
	sink(name, payload)
}
