package cygwin

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
)

const installDir = "C:\\backupsys\\Cygwin"

var requiredBinaries = []string{
	"ssh.exe",
	"sshpass.exe",
	"rsync.exe",
}

// ---------------- COMMAND ----------------

func newCheckCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check cygwin installation",
		Run: func(cmd *cobra.Command, args []string) {

			fmt.Println(" Checking Cygwin installation...")

			// OS check
			if runtime.GOOS != "windows" {
				fmt.Println(" This check is only valid on Windows")
				return
			}

			binPath := getBinPath()

			// Check bin directory
			if _, err := os.Stat(binPath); os.IsNotExist(err) {
				fmt.Println(" Cygwin bin directory not found:")
				fmt.Println("   ", binPath)
				return
			}

			fmt.Println("✔ Found Cygwin bin directory:")
			fmt.Println("   ", binPath)
			fmt.Println()

			allOk := true

			for _, bin := range requiredBinaries {
				fullPath := filepath.Join(binPath, bin)

				if _, err := os.Stat(fullPath); os.IsNotExist(err) {
					fmt.Printf(" Missing: %s\n", bin)
					allOk = false
				} else {
					fmt.Printf("✔ Found: %s\n", bin)
				}
			}

			fmt.Println()

			if allOk {
				fmt.Println(" Cygwin is correctly installed and ready")
			} else {
				fmt.Println("⚠ Some required tools are missing")
				fmt.Println("👉 Run: backupsys cygwin install")
			}
		},
	}
}

//
// ---------------- SHARED LOGIC ----------------
//

// checkExistingInstall → used by install command
func checkExistingInstall() bool {
	binPath := getBinPath()

	// Check directory exists
	if _, err := os.Stat(binPath); os.IsNotExist(err) {
		return false
	}

	for _, bin := range requiredBinaries {
		fullPath := filepath.Join(binPath, bin)

		if _, err := os.Stat(fullPath); err != nil {
			return false
		}
	}

	return true
}

// getBinPath → single source of truth
func getBinPath() string {
	return filepath.Join(installDir, "bin")
}
