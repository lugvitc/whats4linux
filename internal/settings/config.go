package settings

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/lugvitc/whats4linux/internal/misc"
)

type _settings struct {
	Debug    bool   `json:"debug"`
	LogLevel string `json:"log_level"`
}

var s _settings

func init() { s.load(misc.ConfigDir) }

// load reads <dir>/settings.json (a missing or invalid file is ignored),
// then applies environment overrides.
func (s *_settings) load(dir string) {
	defer s.setupEnvVars()
	b, err := os.ReadFile(
		filepath.Join(dir, "settings.json"),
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

func GetCustomCSS() string {
	b, err := os.ReadFile(
		filepath.Join(misc.ConfigDir, "custom.css"),
	)
	if err != nil {
		return ""
	}
	return string(b)
}

// SetCustomCSS writes custom.css, private to the user (0600; an existing
// file written earlier with wider permissions is narrowed too).
func SetCustomCSS(css string) error {
	if err := misc.EnsurePrivateDir(misc.ConfigDir); err != nil {
		return err
	}
	path := filepath.Join(misc.ConfigDir, "custom.css")
	if err := os.WriteFile(path, []byte(css), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}
