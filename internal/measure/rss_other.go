//go:build !darwin && !linux

package measure

import (
	"errors"
	"fmt"
	"os"
)

// peakRSS cannot read a child's peak memory here; the benchmark says so.
func peakRSS(*os.ProcessState) (int64, error) {
	return 0, fmt.Errorf("peak RSS: %w", errors.ErrUnsupported)
}
