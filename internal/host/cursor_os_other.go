//go:build !darwin && !linux && !windows

package host

// cursorOS names the platform the binary was built for, chosen by build constraints.
const cursorOS = "other"
