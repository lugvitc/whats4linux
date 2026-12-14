package gtkui

import "testing"

// isolateExtensions swaps in an empty, unfrozen extension registry for
// the test and restores the previous one in t.Cleanup. Every milestone's
// tests that register extensions (or build widgets that read them) call
// it first.
func isolateExtensions(t testing.TB) {
	t.Helper()
	prev := extensions
	extensions = newExtensionRegistry()
	t.Cleanup(func() { extensions = prev })
}
