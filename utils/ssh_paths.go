package utils

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// GetSSHPaths extracts SSH paths using the same logic as preflight
// Returns sshpassPath, sshBin, and error
func GetSSHPaths(basePath string) (sshpassPath, sshBin string, err error) {
	platform := GetPlatform()

	if platform.IsWindows {
		// Enforce fixed standard path
		cygwinBase := `C:\backupsys\Cygwin`
		cygwinBin := filepath.Join(cygwinBase, "bin")

		sshExe := filepath.Join(cygwinBin, "ssh.exe")
		sshpassExe := filepath.Join(cygwinBin, "sshpass.exe")

		// Check ssh (required)
		if _, statErr := os.Stat(sshExe); statErr != nil {
			return "", "", fmt.Errorf("ssh.exe not found at %s", sshExe)
		}

		// Check sshpass (optional)
		if _, statErr := os.Stat(sshpassExe); statErr == nil {
			sshpassPath = sshpassExe
		} else {
			sshpassPath = "" // optional
		}

		return sshpassPath, sshExe, nil
	}

	// Linux/Unix (keep standard behavior)
	if path, lookErr := exec.LookPath("sshpass"); lookErr == nil {
		sshpassPath = path
	}

	sshBin, err = exec.LookPath("ssh")
	if err != nil {
		return "", "", err
	}

	return sshpassPath, sshBin, nil
}
