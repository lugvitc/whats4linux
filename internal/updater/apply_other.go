//go:build !windows && !linux && !darwin

package updater

import "errors"

func detectInstalled() bool { return false }

// Apply is unsupported on this platform; users open the downloaded file manually.
func Apply(string) (bool, error) {
	return false, errors.New("updater: automatic apply is not supported on this platform")
}
