// Package backend is the WhatsApp (whatsmeow) service behind the GTK UI. It
// implements model.Backend, publishes typed model.Events, converts protobuf
// messages into model.Message (plain text + entities via textfmt) and
// persists everything in internal/store.
//
// Threading: Events may be read from any goroutine; the UI marshals them to
// the GTK main loop. Methods documented as performing network and/or disk
// I/O block (FetchMessages may wait up to 15 s for on-demand history) and
// must never be called on the GTK main thread; run them on a worker
// goroutine and hand results back with glib.IdleAdd. Only SetActiveChat,
// SetWindowFocused, Events, NotificationsEnabled, CurrentCall and
// ProfileColor are cheap enough to call anywhere.
package backend
