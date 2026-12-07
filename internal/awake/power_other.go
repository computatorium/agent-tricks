//go:build !windows

package awake

import (
	"errors"
	"fmt"
)

func windowsPower() (PowerState, error) {
	return PowerState{Percent: -1}, fmt.Errorf("read power source: %w", errors.ErrUnsupported)
}
