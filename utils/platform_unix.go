//go:build !windows

package utils

func isWindowsAdmin() bool {
	// Not applicable on non-Windows systems
	return false
}

