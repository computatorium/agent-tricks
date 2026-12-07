//go:build !windows

package awake

import (
	"errors"
	"fmt"
)

func setExecState(uint32) error {
	return fmt.Errorf("set thread execution state: %w", errors.ErrUnsupported)
}
