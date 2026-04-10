package utils

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// ParseBackupPaths parses backup paths from either JSON array format or comma-separated format
// Examples:
//   - JSON array: "[\"/home/testbackup\"]" -> ["/home/testbackup"]
//   - JSON array: "[\"/home/testbackup\", \"/home/newbackup\"]" -> ["/home/testbackup", "/home/newbackup"]
//   - Comma-separated: "/home/testbackup, /home/newbackup" -> ["/home/testbackup", "/home/newbackup"]
func ParseBackupPaths(pathsStr string) []string {
	if pathsStr == "" {
		return []string{}
	}
	
	pathsStr = strings.TrimSpace(pathsStr)
	
	// Try to parse as JSON array first
	var jsonPaths []string
	if err := json.Unmarshal([]byte(pathsStr), &jsonPaths); err == nil {
		// Successfully parsed as JSON array, return trimmed paths
		var result []string
		for _, path := range jsonPaths {
			trimmed := strings.TrimSpace(path)
			if trimmed != "" {
				result = append(result, trimmed)
			}
		}
		return result
	}
	
	// Fall back to comma-separated parsing
	paths := strings.Split(pathsStr, ",")
	var result []string
	for _, path := range paths {
		trimmed := strings.TrimSpace(path)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// BuildDestinationPath constructs the destination path based on backup type and mode
// Returns: projectName, destinationPath, snapshotType
// projectName is derived from PROJECT_BACKUP_PATH (last component)
// snapshotType is "snapshots" for incremental or "full" for manual full backups
func BuildDestinationPath(remoteBasePath, projectBackupPath string, isManual bool, timestamp time.Time) (projectName, destPath, snapshotType string) {
	// Extract project name from backup path (last component)
	projectName = filepath.Base(projectBackupPath)
	if projectName == "" || projectName == "." || projectName == "/" {
		projectName = "default"
	}
	
	// Normalize project name (remove invalid chars for filesystem)
	projectName = sanitizeProjectName(projectName)
	
	// Determine snapshot type
	if isManual {
		snapshotType = "full"
	} else {
		snapshotType = "snapshots"
	}
	
	// Format timestamp: 2025-12-24_10-00-00
	timestampStr := timestamp.Format("2006-01-02_15-04-05")
	
	// Build path: /home/pwsft/backups/projectName/snapshots/2025-12-24_10-00-00/
	destPath = filepath.ToSlash(filepath.Join(remoteBasePath, projectName, snapshotType, timestampStr))
	
	return projectName, destPath, snapshotType
}

// sanitizeProjectName removes invalid filesystem characters from project name
func sanitizeProjectName(name string) string {
	// Replace invalid characters with underscores
	invalid := []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"}
	result := name
	for _, char := range invalid {
		result = strings.ReplaceAll(result, char, "_")
	}
	// Remove leading/trailing spaces and dots
	result = strings.TrimSpace(result)
	result = strings.Trim(result, ".")
	if result == "" {
		result = "default"
	}
	return result
}
