// Package backend is the WhatsApp (whatsmeow) service behind the GTK UI. It
// implements model.Backend, publishes typed model.Events, converts protobuf
// messages into model.Message (plain text + entities via textfmt) and
// persists everything in internal/store.
package backend
