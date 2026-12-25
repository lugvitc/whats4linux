package settings

const (
	updateChannelKey    = "update_channel"
	autoCheckUpdatesKey = "auto_check_updates"

	// UpdateChannelStable checks GitHub Releases latest stable release.
	UpdateChannelStable = "stable"
	// UpdateChannelNightly checks the rolling nightly prerelease.
	UpdateChannelNightly = "nightly"
)

// GetUpdateChannel returns the selected update channel ("stable" or "nightly").
// Defaults to UpdateChannelStable when unset or unrecognized.
func GetUpdateChannel() string {
	snap := Snapshot()
	if v, ok := snap[updateChannelKey].(string); ok {
		if v == UpdateChannelNightly {
			return UpdateChannelNightly
		}
	}
	return UpdateChannelStable
}

// SetUpdateChannel persists the update channel in app_settings.json.
func SetUpdateChannel(channel string) error {
	if channel != UpdateChannelNightly {
		channel = UpdateChannelStable
	}
	return Update(func(m map[string]any) {
		m[updateChannelKey] = channel
	})
}

// GetAutoCheckUpdates reports whether the app checks for updates on startup.
// Defaults to true when unset.
func GetAutoCheckUpdates() bool {
	snap := Snapshot()
	if v, ok := snap[autoCheckUpdatesKey].(bool); ok {
		return v
	}
	return true
}

// SetAutoCheckUpdates persists the automatic startup update check toggle.
func SetAutoCheckUpdates(enabled bool) error {
	return Update(func(m map[string]any) {
		m[autoCheckUpdatesKey] = enabled
	})
}
