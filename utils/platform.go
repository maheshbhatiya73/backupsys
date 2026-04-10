package utils

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// Platform represents the operating system platform
type Platform struct {
	OS        string // "windows", "linux", "darwin", etc.
	IsUnix    bool   // true for Linux, macOS, etc.
	IsWindows bool   // true for Windows
}

// GetPlatform returns the current platform information
func GetPlatform() Platform {
	osName := runtime.GOOS
	return Platform{
		OS:        osName,
		IsUnix:    osName != "windows",
		IsWindows: osName == "windows",
	}
}

// GetDefaultBasePath returns the default base installation path for the current OS
func GetDefaultBasePath() string {
	platform := GetPlatform()
	if platform.IsWindows {
		return "C:\\backupsys"
	}
	// Linux/Unix: use standard Linux paths
	// For system-wide installation, use /opt/backupsys
	// For user installation, use ~/.backupsys
	if isWritable("/opt") {
		return "/opt/backupsys"
	}
	// Fallback to user's home directory
	if usr, err := user.Current(); err == nil {
		return filepath.Join(usr.HomeDir, ".backupsys")
	}
	// Last resort
	return "/tmp/backupsys"
}

// GetDefaultLogDir returns the default log directory for the current OS
func GetDefaultLogDir(basePath string) string {
	platform := GetPlatform()
	if platform.IsWindows {
		if basePath == "" {
			basePath = GetDefaultBasePath()
		}
		return filepath.Join(basePath, "logs")
	}
	// Linux: use standard log directory
	return "/tmp/backupsys/logs"
}

// GetDefaultConfigPath returns the default config file path for the current OS
func GetDefaultConfigPath(basePath string) string {
	platform := GetPlatform()
	if platform.IsWindows {
		if basePath == "" {
			basePath = GetDefaultBasePath()
		}
		return filepath.Join(basePath, "config", "config.yaml")
	}
	// Linux: use standard config directory
	return "/etc/backupsys/config.yaml"
}

// GetDefaultConfigDir returns the default config directory for the current OS
func GetDefaultConfigDir() string {
	platform := GetPlatform()
	if platform.IsWindows {
		basePath := GetDefaultBasePath()
		return filepath.Join(basePath, "config")
	}
	// Linux: use standard config directory
	return "/etc/backupsys"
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

// NormalizePath converts a path to the appropriate format for the current OS
func NormalizePath(path string) string {
	platform := GetPlatform()
	if platform.IsWindows {
		// Ensure Windows paths use backslashes
		return filepath.Clean(path)
	}
	// Unix paths use forward slashes
	return filepath.Clean(path)
}

// IsAdmin checks if the current process is running with administrator/root privileges
func IsAdmin() bool {
	platform := GetPlatform()
	if platform.IsWindows {
		return isWindowsAdmin()
	}
	// On Unix systems, check if we're root (UID 0)
	return os.Geteuid() == 0
}
