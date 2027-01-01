//go:build !linux

package voip

import "errors"

// queryV4L2 is never reached: only Linux has V4L2.
func queryV4L2(string) (v4l2Caps, error) { return 0, errors.ErrUnsupported }
