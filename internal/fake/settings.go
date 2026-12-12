package fake

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.SettingsService = (*Backend)(nil)

// cloneSettings deep-copies s (ThemeColors included).
func cloneSettings(s model.Settings) model.Settings {
	if s.ThemeColors != nil {
		tc := make(model.ThemeColors, len(s.ThemeColors))
		for g, labels := range s.ThemeColors {
			tc[g] = maps.Clone(labels)
		}
		s.ThemeColors = tc
	}
	return s
}

// LoadSettings returns the saved settings (a deep copy).
func (b *Backend) LoadSettings(ctx context.Context) (model.Settings, error) {
	if err := ctx.Err(); err != nil {
		return model.Settings{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.Settings{}, ErrClosed
	}
	return cloneSettings(b.x.settings), nil
}

// SaveSettings validates (ErrInvalid) and stores s. EventSettingsChanged
// follows. Like the real backend, a change to a privacy switch
// (ReadReceipts, BlockUnknown) needs a connection: offline it fails with
// an error matching model.ErrOffline and nothing is saved; other fields
// save offline.
func (b *Backend) SaveSettings(ctx context.Context, s model.Settings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	s = cloneSettings(s)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	old := b.x.settings
	if s.ReadReceipts != old.ReadReceipts || s.BlockUnknown != old.BlockUnknown {
		if err := b.netLocked(); err != nil {
			return err // privacy lives on the server: nothing is saved
		}
	}
	b.x.settings = s
	cp := cloneSettings(s)
	b.emitLocked(model.Event{Type: model.EventSettingsChanged, Settings: &cp})
	return nil
}

// CustomCSS returns the custom stylesheet ("" = none).
func (b *Backend) CustomCSS(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	return b.x.css, nil
}

// SetCustomCSS stores the custom stylesheet: at most MaxCustomCSS bytes of
// valid UTF-8 without NUL (ErrInvalid otherwise).
func (b *Backend) SetCustomCSS(ctx context.Context, css string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case len(css) > model.MaxCustomCSS:
		return fmt.Errorf("fake: custom CSS is %d bytes (max %d): %w", len(css), model.MaxCustomCSS, model.ErrInvalid)
	case !utf8.ValidString(css) || strings.ContainsRune(css, 0):
		return fmt.Errorf("fake: custom CSS is not valid text: %w", model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	b.x.css = css
	return nil
}
