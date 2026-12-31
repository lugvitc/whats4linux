package accounts

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// DefaultID is the built-in primary account that reuses the legacy data directories.
	DefaultID    = "default"
	DefaultName  = "Default"
	DefaultColor = "#25D366"
)

// PresetColors are the icon accent colors offered when creating or editing an account.
var PresetColors = []struct {
	Name string
	Hex  string
}{
	{"Green", "#25D366"},
	{"Blue", "#2F80ED"},
	{"Orange", "#F2994A"},
	{"Red", "#EB5757"},
	{"Purple", "#9B51E0"},
	{"Cyan", "#00B8D9"},
}

// Account describes one isolated WhatsApp account profile.
type Account struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Registry is persisted in <baseConfigDir>/accounts.json.
type Registry struct {
	Accounts []Account `json:"accounts"`
}

var nonSlug = regexp.MustCompile(`[^a-z0-9_-]+`)

// NormalizeID turns a user-entered name or ID into a safe filesystem / DBus slug.
func NormalizeID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, " ", "-")
	s = nonSlug.ReplaceAllString(s, "")
	s = strings.Trim(s, "-_")
	if s == "" {
		return DefaultID
	}
	if len(s) > 32 {
		s = s[:32]
	}
	return s
}

func registryPath(baseConfigDir string) string {
	return filepath.Join(baseConfigDir, "accounts.json")
}

// Load returns the account registry from baseConfigDir, always including DefaultID first.
func Load(baseConfigDir string) (Registry, error) {
	reg := Registry{
		Accounts: []Account{{ID: DefaultID, Name: DefaultName, Color: DefaultColor}},
	}
	if baseConfigDir == "" {
		return reg, nil
	}
	data, err := os.ReadFile(registryPath(baseConfigDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return reg, nil
		}
		return reg, err
	}
	var parsed Registry
	if err := json.Unmarshal(data, &parsed); err != nil {
		return reg, err
	}
	seen := map[string]bool{}
	out := make([]Account, 0, len(parsed.Accounts)+1)
	for _, a := range parsed.Accounts {
		id := NormalizeID(a.ID)
		if seen[id] {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = id
		}
		color := strings.TrimSpace(a.Color)
		if color == "" {
			color = DefaultColor
		}
		out = append(out, Account{ID: id, Name: name, Color: color})
	}
	if !seen[DefaultID] {
		out = append([]Account{{ID: DefaultID, Name: DefaultName, Color: DefaultColor}}, out...)
	}
	reg.Accounts = out
	return reg, nil
}

// Save writes the registry atomically to baseConfigDir/accounts.json.
func Save(baseConfigDir string, reg Registry) error {
	if err := os.MkdirAll(baseConfigDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(reg, "", "  ")
	if err != nil {
		return err
	}
	target := registryPath(baseConfigDir)
	f, err := os.CreateTemp(baseConfigDir, "accounts-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Find returns the account matching id (case-insensitive normalized), or false.
func (r Registry) Find(id string) (Account, bool) {
	norm := NormalizeID(id)
	for _, a := range r.Accounts {
		if a.ID == norm {
			return a, true
		}
	}
	return Account{}, false
}

// Upsert adds a new account or updates an existing one by normalized ID.
func (r *Registry) Upsert(a Account) Account {
	a.ID = NormalizeID(a.ID)
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		a.Name = a.ID
	}
	a.Color = strings.TrimSpace(a.Color)
	if a.Color == "" {
		a.Color = DefaultColor
	}
	for i := range r.Accounts {
		if r.Accounts[i].ID == a.ID {
			r.Accounts[i] = a
			return a
		}
	}
	r.Accounts = append(r.Accounts, a)
	return a
}

// Remove deletes a non-default account by ID. Returns true if removed.
func (r *Registry) Remove(id string) bool {
	norm := NormalizeID(id)
	if norm == DefaultID {
		return false
	}
	for i := range r.Accounts {
		if r.Accounts[i].ID == norm {
			r.Accounts = append(r.Accounts[:i], r.Accounts[i+1:]...)
			return true
		}
	}
	return false
}

// Dirs returns the isolated config and cache directories for an account.
// DefaultID keeps using the existing base directories unchanged.
func Dirs(baseConfigDir, baseCacheDir, id string) (configDir, cacheDir string) {
	norm := NormalizeID(id)
	if norm == DefaultID {
		return baseConfigDir, baseCacheDir
	}
	return filepath.Join(baseConfigDir, "accounts", norm), filepath.Join(baseCacheDir, "accounts", norm)
}

// AppIDFor returns the GTK application ID for the given account ID so multiple
// instances can run concurrently without colliding on the session bus.
func AppIDFor(baseAppID, id string) string {
	norm := NormalizeID(id)
	if norm == DefaultID {
		return baseAppID
	}
	safe := strings.ReplaceAll(norm, "-", "_")
	return baseAppID + ".acct_" + safe
}

// ParseHexRGB parses "#RRGGBB" into (r, g, b). Falls back to DefaultColor on invalid input.
func ParseHexRGB(hex string) (r, g, b uint8) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return 0x25, 0xD3, 0x66
	}
	var rv, gv, bv uint8
	if _, err := parseHexByte(s[0:2], &rv); err != nil {
		return 0x25, 0xD3, 0x66
	}
	if _, err := parseHexByte(s[2:4], &gv); err != nil {
		return 0x25, 0xD3, 0x66
	}
	if _, err := parseHexByte(s[4:6], &bv); err != nil {
		return 0x25, 0xD3, 0x66
	}
	return rv, gv, bv
}

func parseHexByte(s string, out *uint8) (bool, error) {
	var v byte
	for i := 0; i < 2; i++ {
		c := s[i]
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= c - '0'
		case c >= 'a' && c <= 'f':
			v |= c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v |= c - 'A' + 10
		default:
			return false, errors.New("invalid hex digit")
		}
	}
	*out = v
	return true, nil
}
