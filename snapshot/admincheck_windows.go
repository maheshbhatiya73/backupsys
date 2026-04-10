//go:build windows
// +build windows

package snapshot

import (
	"os/exec"
)

func isElevated() bool {
	cmd := exec.Command("net", "session")
	if err := cmd.Run(); err != nil {
		return false
	}
	return true
}
