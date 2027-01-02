package model

import "errors"

// ErrRestartNeeded is returned (wrapped) by Logout when the account was
// unlinked locally — its data wiped and EventLoggedOut published — but no
// fresh session could be opened: the app must be restarted to log in
// again. The logout itself took effect, so the UI must not report it as
// failed.
var ErrRestartNeeded = errors.New("restart needed to log in again")

// ErrDeviceUnlinkFailed is wrapped around the server-side unlink error when
// Logout could not revoke the linked device on the server (offline, IQ
// timeout), but local data was still wiped. The local logout succeeded, so
// the UI must show a warning telling the user to remove the device from the
// phone's Linked Devices rather than a generic "couldn't log out" failure.
var ErrDeviceUnlinkFailed = errors.New("server-side device unlink failed")
