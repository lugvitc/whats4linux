package model

import "errors"

// ErrRestartNeeded is returned (wrapped) by Logout when the account was
// unlinked locally — its data wiped and EventLoggedOut published — but no
// fresh session could be opened: the app must be restarted to log in
// again. The logout itself took effect, so the UI must not report it as
// failed.
var ErrRestartNeeded = errors.New("restart needed to log in again")
