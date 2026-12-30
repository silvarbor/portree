//go:build !darwin && !linux

package process

import "errors"

// StartTime is not available on this platform.
func StartTime(int) (string, error) {
	return "", errors.ErrUnsupported
}
