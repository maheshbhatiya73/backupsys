//go:build windows

package utils

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func isWindowsAdmin() bool {
	// Use "net session" command to check admin privileges
	netPath := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "net.exe")
	if netPath == "" || netPath == "\\System32\\net.exe" {
		// Fallback if SYSTEMROOT is not set
		netPath = "C:\\Windows\\System32\\net.exe"
	}

	cmd := exec.Command(netPath, "session")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	err := cmd.Run()

	// net session returns error code 5 (Access Denied) if not admin
	// Any other error also means not admin
	// Only exit code 0 means we have admin privileges
	return err == nil
}
