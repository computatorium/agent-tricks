//go:build darwin || linux

package measure

import (
	"errors"
	"os"
	"syscall"
)

// peakRSS is the child's peak resident set in bytes; rssUnit converts the
// kernel's unit for Rusage.Maxrss (set per platform).
func peakRSS(process *os.ProcessState) (int64, error) {
	usage, ok := process.SysUsage().(*syscall.Rusage)
	if !ok || usage == nil {
		return 0, errors.New("peak RSS: no resource usage reported")
	}
	return int64(usage.Maxrss) * rssUnit, nil
}
