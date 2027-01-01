package socket

import (
	"encoding/json"
	"errors"
	"fmt"
)

// EnvMenu is the environment variable that hands the texts of the tray menu
// to the helper, next to EnvPath. The app translates them: the helper knows
// neither the app's language nor its catalogs.
const EnvMenu = "WHATS4LINUX_TRAY_MENU"

// MenuTexts are the texts of the tray menu in the app's language.
type MenuTexts struct {
	Open, Hide, Notifications, Quit string
}

// Env is the environment entry that hands t to the helper.
func (t MenuTexts) Env() string {
	b, _ := json.Marshal(t) // four strings always encode
	return EnvMenu + "=" + string(b)
}

// HelperMenuTexts are the texts the app handed over. A missing text is an
// error: an item without one could not be used.
func HelperMenuTexts(getenv func(string) string) (MenuTexts, error) {
	var t MenuTexts
	if err := json.Unmarshal([]byte(getenv(EnvMenu)), &t); err != nil {
		return MenuTexts{}, fmt.Errorf("socket: $%s: %w", EnvMenu, err)
	}
	if t.Open == "" || t.Hide == "" || t.Notifications == "" || t.Quit == "" {
		return MenuTexts{}, errors.New("socket: $" + EnvMenu + " lacks a text")
	}
	return t, nil
}
