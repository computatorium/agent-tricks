//go:build !windows

package activity

// renameAttempts is one: a rename over an open file succeeds outside Windows.
const renameAttempts = 1
