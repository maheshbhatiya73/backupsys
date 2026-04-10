package utils

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func ParseTransferredBytes(stats string) int64 {
	for _, line := range strings.Split(stats, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Total transferred file size:") {
			fields := strings.Fields(line)
			if len(fields) >= 5 {
				if n, err := parseDecInt64Local(fields[4]); err == nil {
					return n
				}
			}
		}
	}
	return -1
}

func parseDecInt64Local(s string) (int64, error) {
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a decimal int: %q", s)
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

func FolderSize(root string) (int64, error) {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total, nil
}


func TrimDriveRoot(p string) string {
	if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return p[3:]
	}
	return p
}

func DetectDrive(p string) string {
	if len(p) >= 2 && p[1] == ':' {
		return string(p[0])
	}
	return "C"
}


// parseDiskSpace parses disk space strings and returns total, free, and free percentage
func ParseDiskSpace(totalStr, availableStr string) (total, free string, freePercent int) {
	// Parse total (format: "69 GB" or "69GiB")
	total = totalStr
	free = availableStr

	// Try to extract numbers
	totalNum := extractNumber(totalStr)
	availableNum := extractNumber(availableStr)

	if totalNum > 0 && availableNum >= 0 {
		if totalNum > 0 {
			freePercent = int((availableNum * 100) / totalNum)
		}
	} else {
		freePercent = 0
	}

	return total, free, freePercent
}

// extractNumber extracts numeric value from strings like "69 GB" or "69GiB"
func extractNumber(s string) int64 {
	s = strings.TrimSpace(s)
	// Remove common suffixes
	s = strings.TrimSuffix(s, " GB")
	s = strings.TrimSuffix(s, "GiB")
	s = strings.TrimSuffix(s, " MB")
	s = strings.TrimSuffix(s, "MiB")
	s = strings.TrimSuffix(s, " KB")
	s = strings.TrimSuffix(s, "KiB")
	s = strings.TrimSuffix(s, " B")
	s = strings.TrimSpace(s)

	// Extract first number
	parts := strings.Fields(s)
	if len(parts) > 0 {
		if num, err := strconv.ParseInt(parts[0], 10, 64); err == nil {
			return num
		}
	}
	return 0
}