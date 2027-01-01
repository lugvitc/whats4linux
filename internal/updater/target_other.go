//go:build !linux && !windows

package updater

import "errors"

// Detect returns no target: Homebrew and the user update this installation.
func Detect() Target { return Target{} }

// Restart is not available here.
func (c *Client) Restart(string) error {
	return errors.New("updater: updates cannot be installed here")
}
