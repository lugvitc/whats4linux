package settings

import "time"

// Keys of the updater in app_settings.json. Like notificationsKey they are
// not part of the UI's settings snapshot (SaveSettings keeps them).
const (
	updateChannelKey    = "update_channel"
	autoCheckUpdatesKey = "auto_check_updates"
	lastUpdateCheckKey  = "last_update_check"
)

// UpdateChannel returns the saved release channel ("" = the channel of the
// running build).
func UpdateChannel() string {
	ch, _ := Snapshot()[updateChannelKey].(string)
	return ch
}

// SetUpdateChannel saves the release channel.
func SetUpdateChannel(ch string) error {
	return Update(func(m map[string]any) { m[updateChannelKey] = ch })
}

// AutoCheckUpdates reports whether the app looks for updates on its own
// (default on).
func AutoCheckUpdates() bool {
	on, ok := Snapshot()[autoCheckUpdatesKey].(bool)
	return on || !ok
}

// SetAutoCheckUpdates saves the AutoCheckUpdates switch.
func SetAutoCheckUpdates(on bool) error {
	return Update(func(m map[string]any) { m[autoCheckUpdatesKey] = on })
}

// LastUpdateCheck is when the last automatic check succeeded (zero = never).
func LastUpdateCheck() time.Time {
	// A number read from JSON is a float64, one just saved an int64.
	switch at := Snapshot()[lastUpdateCheckKey].(type) {
	case float64:
		return time.Unix(int64(at), 0)
	case int64:
		return time.Unix(at, 0)
	}
	return time.Time{}
}

// SetLastUpdateCheck saves the time of an automatic check.
func SetLastUpdateCheck(at time.Time) error {
	return Update(func(m map[string]any) { m[lastUpdateCheckKey] = at.Unix() })
}
