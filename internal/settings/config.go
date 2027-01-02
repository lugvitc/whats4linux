package settings

import (
	"encoding/json"
	"path/filepath"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// maxSettingsFile bounds settings.json (same limit as app_settings.json).
const maxSettingsFile = 1 << 20

type _settings struct {
	Debug    bool   `json:"debug"`
	LogLevel string `json:"log_level"`
}

var s _settings

func init() { s.load(misc.ConfigDir) }

// load reads <dir>/settings.json (a missing, symlinked, non-regular,
// oversized, unreadable, or invalid file is ignored), then applies
// environment overrides.
func (s *_settings) load(dir string) {
	defer s.setupEnvVars()
	b, err := readRegularFileNoFollow(
		filepath.Join(dir, "settings.json"),
		maxSettingsFile,
	)
	if err != nil {
		return
	}
	// fail silently
	_ = json.Unmarshal(b, s)
}

func (s *_settings) GetDebug() bool {
	return s.Debug
}

func GetLogLevel() string {
	if s.Debug {
		return "DEBUG"
	}
	if s.LogLevel == "" {
		return "INFO"
	}
	return s.LogLevel
}

// GetCustomCSS returns custom.css, or "" if missing or rejected (symlink,
// non-regular, oversized, or unreadable).
func GetCustomCSS() string {
	css, err := ReadCustomCSS()
	if err != nil {
		return ""
	}
	return css
}

// SetCustomCSS writes custom.css, private to the user (0600; an existing
// file written earlier with wider permissions is narrowed too). Delegates to
// WriteCustomCSS so symlinks, non-regular targets, and oversized payloads
// are refused.
func SetCustomCSS(css string) error {
	return WriteCustomCSS(css)
}
