package installer

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// GetInstallPath returns the installation path
func GetInstallPath() string {
	if runtime.GOOS == "windows" {
		exePath, err := os.Executable()
		if err == nil {
			exeDir := filepath.Dir(exePath)
			// Check if we're in Program Files
			if strings.Contains(strings.ToLower(exeDir), "program files") {
				return exeDir
			}
			// Check if we're in a subdirectory of Program Files
			parentDir := filepath.Dir(exeDir)
			if strings.Contains(strings.ToLower(parentDir), "program files") {
				return parentDir
			}
		}
		// Fallback to default Windows path
		return "C:\\backupsys"
	}

	// Linux/Unix: use standard paths
	// Check if binary is in system path (/usr/local/bin, /usr/bin, /bin)
	exePath, err := os.Executable()
	if err == nil {
		exeDir := filepath.Dir(exePath)
		// If in system binary directory, use system paths
		if strings.HasPrefix(exeDir, "/usr/local/bin") ||
			strings.HasPrefix(exeDir, "/usr/bin") ||
			strings.HasPrefix(exeDir, "/bin") {
			return "/opt/backupsys"
		}
	}

	// For user installation, use home directory
	if usr, err := user.Current(); err == nil {
		return filepath.Join(usr.HomeDir, ".backupsys")
	}

	// Last resort
	return "/tmp/backupsys"
}

// isWritable checks if a directory is writable
func isWritable(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return false
	}
	// Try to create a test file
	testFile := filepath.Join(path, ".backupsys_test")
	if f, err := os.Create(testFile); err == nil {
		f.Close()
		os.Remove(testFile)
		return true
	}
	return false
}

// CheckCygwin checks for Cygwin installation (Windows only)
func CheckCygwin(basePath string) (bool, []string) {
	if runtime.GOOS != "windows" {
		return false, []string{"cygwin"} // Not applicable on non-Windows
	}

	var missing []string
	cygwinBinPath := filepath.Join(basePath, "bin", "cygwin64", "bin")

	if _, err := os.Stat(cygwinBinPath); os.IsNotExist(err) {
		cygwinBinPath = filepath.Join(basePath, "bin", "cygwin64", "cygwin64", "bin")
	}

	if _, err := os.Stat(cygwinBinPath); os.IsNotExist(err) {
		cygwinBinPath = filepath.Join(basePath, "cygwin64", "bin")
	}

	if _, err := os.Stat(cygwinBinPath); os.IsNotExist(err) {
		missing = append(missing, "cygwin")
		return false, missing
	}

	sshPath := filepath.Join(cygwinBinPath, "ssh.exe")
	if _, err := os.Stat(sshPath); os.IsNotExist(err) {
		missing = append(missing, "ssh")
	}

	rsyncPath := filepath.Join(cygwinBinPath, "rsync.exe")
	if _, err := os.Stat(rsyncPath); os.IsNotExist(err) {
		missing = append(missing, "rsync")
	}

	return len(missing) == 0, missing
}

// CheckLinuxDependencies checks for required Linux dependencies (rsync, sshpass)
// Note: ssh is usually always available on Linux systems
func CheckLinuxDependencies() (bool, []string) {
	if runtime.GOOS == "windows" {
		return true, []string{} // Not applicable on Windows
	}

	var missing []string

	// Check for rsync (required)
	if _, err := exec.LookPath("rsync"); err != nil {
		missing = append(missing, "rsync")
	}

	// Check for sshpass (required for password authentication)
	if _, err := exec.LookPath("sshpass"); err != nil {
		missing = append(missing, "sshpass")
	}

	// ssh is usually always available, but check anyway
	if _, err := exec.LookPath("ssh"); err != nil {
		missing = append(missing, "ssh")
	}

	return len(missing) == 0, missing
}

func DownloadCygwinInstaller(downloadURL, basePath string) (string, error) {
	fmt.Printf("Downloading Cygwin installer from %s...\n", downloadURL)

	savePath := filepath.Join(basePath, "bin", "cygwin64.exe")

	dir := filepath.Dir(savePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory %s: %v", dir, err)
	}

	resp, err := http.Get(downloadURL)
	if err != nil {
		return "", fmt.Errorf("failed to download installer: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("failed to download installer: status code %d", resp.StatusCode)
	}

	out, err := os.Create(savePath)
	if err != nil {
		return "", fmt.Errorf("failed to create file %s: %v", savePath, err)
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to write file: %v", err)
	}

	fmt.Printf("Downloaded Cygwin installer to %s\n", savePath)
	return savePath, nil
}

func ExtractZip(zipPath, destDir string) error {
	fmt.Printf("Extracting %s to %s...\n", zipPath, destDir)

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("failed to open zip file: %v", err)
	}
	defer r.Close()

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %v", err)
	}

	for _, f := range r.File {
		fpath := filepath.Join(destDir, f.Name)

		if !strings.HasPrefix(fpath, filepath.Clean(destDir)+string(os.PathSeparator)) {
			return fmt.Errorf("invalid file path: %s", fpath)
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(fpath, f.FileInfo().Mode())
			continue
		}

		if err := os.MkdirAll(filepath.Dir(fpath), 0755); err != nil {
			return fmt.Errorf("failed to create directory: %v", err)
		}

		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("failed to open file in zip: %v", err)
		}

		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.FileInfo().Mode())
		if err != nil {
			rc.Close()
			return fmt.Errorf("failed to create file: %v", err)
		}

		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()

		if err != nil {
			return fmt.Errorf("failed to extract file: %v", err)
		}
	}

	fmt.Printf("Successfully extracted zip file to %s\n", destDir)
	return nil
}

func InstallCygwin(installerPath, basePath string) error {
	fmt.Printf("Installing Cygwin to %s...\n", basePath)

	cygwinRoot := filepath.Join(basePath, "cygwin64")
	cygwinPkgs := filepath.Join(basePath, "cygwin-pkgs")

	if err := os.MkdirAll(cygwinRoot, 0755); err != nil {
		return fmt.Errorf("failed to create cygwin root directory: %v", err)
	}
	if err := os.MkdirAll(cygwinPkgs, 0755); err != nil {
		return fmt.Errorf("failed to create packages directory: %v", err)
	}

	args := []string{
		"--quiet-mode",
		"--no-shortcuts",
		"--no-startmenu",
		"--root", cygwinRoot,
		"--local-package-dir", cygwinPkgs,
		"--site", "https://mirrors.kernel.org/sourceware/cygwin/",
		"--packages", "openssh,rsync,ca-certificates,curl,tar,gzip,zip,unzip",
	}

	cmd := exec.Command(installerPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	fmt.Println("Running Cygwin installer (this may take several minutes)...")
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cygwin installer failed: %v", err)
	}

	fmt.Println("Cygwin installation completed successfully")
	return nil
}

func CheckSystemConfig() bool {
	return true
}

func InstallDependencies() error {
	if runtime.GOOS == "windows" {
		// Windows dependencies are handled by Cygwin installation
		return nil
	}

	// Linux: Check if dependencies are installed
	available, missing := CheckLinuxDependencies()
	if available {
		return nil
	}

	// Try to detect package manager and suggest installation
	var installCmd string

	if _, err := exec.LookPath("apt-get"); err == nil {
		// Debian/Ubuntu
		installCmd = fmt.Sprintf("sudo apt-get update && sudo apt-get install -y %s", strings.Join(missing, " "))
	} else if _, err := exec.LookPath("yum"); err == nil {
		// RHEL/CentOS (older)
		installCmd = fmt.Sprintf("sudo yum install -y %s", strings.Join(missing, " "))
	} else if _, err := exec.LookPath("dnf"); err == nil {
		// RHEL/CentOS/Fedora (newer)
		installCmd = fmt.Sprintf("sudo dnf install -y %s", strings.Join(missing, " "))
	} else if _, err := exec.LookPath("pacman"); err == nil {
		// Arch Linux
		installCmd = fmt.Sprintf("sudo pacman -S --noconfirm %s", strings.Join(missing, " "))
	} else if _, err := exec.LookPath("zypper"); err == nil {
		// openSUSE
		installCmd = fmt.Sprintf("sudo zypper install -y %s", strings.Join(missing, " "))
	} else {
		return fmt.Errorf("missing dependencies: %s. Please install them manually using your package manager", strings.Join(missing, ", "))
	}

	fmt.Printf("Missing dependencies detected: %s\n", strings.Join(missing, ", "))
	fmt.Printf("Install them using: %s\n", installCmd)
	return fmt.Errorf("missing dependencies: %s. Install them with: %s", strings.Join(missing, ", "), installCmd)
}

func SetupEnvironment() error {
	if runtime.GOOS != "windows" {
		return nil // Only Windows needs PATH setup
	}

	// Get the installation directory (check env var first, then default)
	basePath := GetInstallPath()
	if envPath := os.Getenv("backupsys_INSTALL_DIR"); envPath != "" {
		basePath = envPath
	}

	binPath := filepath.Join(basePath, "bin")
	cygwinBinPath := filepath.Join(basePath, "bin", "cygwin64", "bin")

	// Check if paths exist
	if _, err := os.Stat(binPath); os.IsNotExist(err) {
		binPath = filepath.Join(basePath, "bin")
	}

	// Get current system PATH
	currentPath := os.Getenv("PATH")

	// Check if already in PATH
	if strings.Contains(currentPath, binPath) && strings.Contains(currentPath, cygwinBinPath) {
		return nil // Already configured
	}

	// Add to system PATH using setx (Windows built-in)
	// Note: This requires admin privileges for system-wide PATH
	pathsToAdd := []string{binPath, cygwinBinPath, basePath}

	for _, path := range pathsToAdd {
		if _, err := os.Stat(path); err == nil {
			// Use PowerShell to add to system PATH
			psCmd := fmt.Sprintf(
				"[Environment]::SetEnvironmentVariable('PATH', [Environment]::GetEnvironmentVariable('PATH', 'Machine') + ';%s', 'Machine')",
				path,
			)

			cmd := exec.Command("powershell", "-Command", psCmd)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr

			if err := cmd.Run(); err != nil {
				// Fallback: try setx (less reliable but doesn't require PowerShell)
				setxCmd := exec.Command("setx", "PATH", fmt.Sprintf("%s;%s", currentPath, path), "/M")
				if setxErr := setxCmd.Run(); setxErr != nil {
					return fmt.Errorf("failed to add %s to PATH: %v (setx also failed: %v)", path, err, setxErr)
				}
			}
		}
	}

	return nil
}

func remove(slice []string, item string) []string {
	var result []string
	for _, v := range slice {
		if v != item {
			result = append(result, v)
		}
	}
	return result
}

func RunConfigCheck(basePath, cygwinDownloadURL string, exeToZip bool) error {
	fmt.Println("=== Config Check ===")
	fmt.Printf("Platform: %s\n", runtime.GOOS)

	var available bool
	var missing []string

	if runtime.GOOS == "windows" {
		// Windows: Check Cygwin
		fmt.Printf("Base Path: %s\n", basePath)
		fmt.Printf("\nChecking Cygwin in base folder (%s)...\n", filepath.Join(basePath, "bin", "cygwin64"))
		available, missing = CheckCygwin(basePath)
		if available {
			fmt.Println("✓ Cygwin tools are available")
			return nil
		}
		if len(missing) > 0 {
			fmt.Printf("✗ Missing tools: %s\n", strings.Join(missing, ", "))
		}

		fmt.Println("\nCygwin not found. Attempting to install...")
		// Continue with Windows Cygwin installation below
	} else {
		// Linux/Unix: Check system dependencies only (no Cygwin needed)
		fmt.Println("\n=== Linux System Dependencies Check ===")
		fmt.Println("Checking for required packages: rsync, sshpass")

		available, missing = CheckLinuxDependencies()
		if available {
			fmt.Println("✓ All required tools are available")
			fmt.Println("\n=== Linux Configuration Paths ===")
			fmt.Printf("Config directory: /etc/backupsys\n")
			fmt.Printf("Log directory: /var/log/backupsys\n")
			fmt.Printf("Binary path: /usr/local/bin (when installed via .sh)\n")
			return nil
		}

		if len(missing) > 0 {
			fmt.Printf("✗ Missing packages: %s\n", strings.Join(missing, ", "))
			fmt.Println("\n⚠ Please install missing dependencies using your package manager:")

			// Suggest installation command
			var installCmd string
			if _, err := exec.LookPath("apt-get"); err == nil {
				installCmd = fmt.Sprintf("sudo apt-get update && sudo apt-get install -y %s", strings.Join(missing, " "))
			} else if _, err := exec.LookPath("yum"); err == nil {
				installCmd = fmt.Sprintf("sudo yum install -y %s", strings.Join(missing, " "))
			} else if _, err := exec.LookPath("dnf"); err == nil {
				installCmd = fmt.Sprintf("sudo dnf install -y %s", strings.Join(missing, " "))
			} else if _, err := exec.LookPath("pacman"); err == nil {
				installCmd = fmt.Sprintf("sudo pacman -S --noconfirm %s", strings.Join(missing, " "))
			} else if _, err := exec.LookPath("zypper"); err == nil {
				installCmd = fmt.Sprintf("sudo zypper install -y %s", strings.Join(missing, " "))
			} else {
				installCmd = fmt.Sprintf("Install %s using your package manager", strings.Join(missing, ", "))
			}

			fmt.Printf("  %s\n", installCmd)
			fmt.Println("\nNote: Cygwin is not needed on Linux - using system packages instead")
		}

		fmt.Println("\n=== Linux Configuration Paths ===")
		fmt.Printf("Config directory: /etc/backupsys\n")
		fmt.Printf("Log directory: /var/log/backupsys\n")
		fmt.Printf("Binary path: /usr/local/bin (when installed via .sh)\n")

		return nil // Linux check is complete
	}

	// Only Windows code below (Linux branch returns early above)
	if runtime.GOOS != "windows" {
		return nil
	}

	isZipURL := strings.HasSuffix(strings.ToLower(cygwinDownloadURL), ".zip")

	exePath := filepath.Join(basePath, "bin", "cygwin64.exe")
	zipPath := filepath.Join(basePath, "bin", "cygwin64.zip")
	extractDest := filepath.Join(basePath, "bin", "cygwin64")

	var needsExtraction bool

	if isZipURL {
		fmt.Println("URL is a zip file, downloading as zip...")
		needsExtraction = true

		if _, err := os.Stat(zipPath); os.IsNotExist(err) {
			dir := filepath.Dir(zipPath)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return fmt.Errorf("failed to create directory: %v", err)
			}

			resp, err := http.Get(cygwinDownloadURL)
			if err != nil {
				return fmt.Errorf("failed to download zip: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("failed to download zip: status code %d", resp.StatusCode)
			}

			out, err := os.Create(zipPath)
			if err != nil {
				return fmt.Errorf("failed to create zip file: %v", err)
			}
			defer out.Close()

			_, err = io.Copy(out, resp.Body)
			if err != nil {
				return fmt.Errorf("failed to write zip file: %v", err)
			}
			fmt.Printf("Downloaded zip file to %s\n", zipPath)
		} else {
			fmt.Printf("Zip file already exists at %s\n", zipPath)
		}
	} else {
		if _, err := os.Stat(exePath); os.IsNotExist(err) {
			_, err := DownloadCygwinInstaller(cygwinDownloadURL, basePath)
			if err != nil {
				return fmt.Errorf("failed to download installer: %v", err)
			}
		} else {
			fmt.Printf("Installer already exists at %s\n", exePath)
		}

		if exeToZip {
			fmt.Println("Converting exe to zip (exetozip: true)...")
			if err := os.Rename(exePath, zipPath); err != nil {
				return fmt.Errorf("failed to rename exe to zip: %v", err)
			}
			fmt.Printf("Renamed %s to %s\n", exePath, zipPath)
			needsExtraction = true
		} else {
			if err := InstallCygwin(exePath, basePath); err != nil {
				return fmt.Errorf("failed to install cygwin: %v", err)
			}

			fmt.Println("\nVerifying installation...")
			available, missing = CheckCygwin(basePath)
			if !available {
				return fmt.Errorf("installation completed but tools still missing: %s", strings.Join(missing, ", "))
			}

			fmt.Println("✓ Cygwin installation verified successfully")
			return nil
		}
	}

	if needsExtraction {
		fmt.Printf("Extracting zip file to %s...\n", extractDest)
		if err := ExtractZip(zipPath, extractDest); err != nil {
			return fmt.Errorf("failed to extract zip: %v", err)
		}

		nestedPath := filepath.Join(extractDest, "cygwin64")
		if info, err := os.Stat(nestedPath); err == nil && info.IsDir() {
			fmt.Println("Detected nested cygwin64 folder, flattening structure...")
			tempDest := extractDest + ".tmp"
			if err := os.Rename(nestedPath, tempDest); err != nil {
				return fmt.Errorf("failed to move nested folder: %v", err)
			}
			if err := os.Remove(extractDest); err != nil {
				fmt.Printf("Warning: Failed to remove empty parent directory: %v\n", err)
			}
			if err := os.Rename(tempDest, extractDest); err != nil {
				return fmt.Errorf("failed to restore flattened folder: %v", err)
			}
			fmt.Println("✓ Successfully flattened nested folder structure")
		}

		fmt.Printf("Removing zip file %s...\n", zipPath)
		if err := os.Remove(zipPath); err != nil {
			fmt.Printf("Warning: Failed to remove zip file: %v\n", err)
		} else {
			fmt.Println("✓ Zip file removed successfully")
		}
	}

	fmt.Println("\nVerifying installation...")
	available, missing = CheckCygwin(basePath)
	if !available {
		return fmt.Errorf("extraction completed but tools still missing: %s", strings.Join(missing, ", "))
	}

	fmt.Println("✓ Cygwin installation verified successfully")
	return nil
}
