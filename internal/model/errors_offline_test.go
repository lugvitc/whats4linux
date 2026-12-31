package model

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrOffline(t *testing.T) {
	if ErrOffline == nil || ErrOffline.Error() == "" {
		t.Fatal("ErrOffline must be a non-empty sentinel")
	}
	for _, other := range []error{ErrUnsupported, ErrNotAllowed, ErrExpired, ErrNotFound, ErrInvalid, ErrRestartNeeded, ErrClosed, ErrSessionEnded} {
		if errors.Is(other, ErrOffline) || errors.Is(ErrOffline, other) {
			t.Fatalf("ErrOffline must be distinct from %v", other)
		}
	}
	wrapped := fmt.Errorf("send vote: %w", ErrOffline)
	if !errors.Is(wrapped, ErrOffline) {
		t.Fatal("a wrapped ErrOffline must match errors.Is")
	}
}
