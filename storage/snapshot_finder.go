package storage

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// FindLatestSnapshot finds the most recent snapshot directory via SSH
// Returns the directory name (not full path), or empty string if none exists
func FindLatestSnapshot(ctx context.Context, sshpassPath, sshPath, user, host string, port int, password, snapshotsBasePath string) (string, error) {
	// Build SSH command to list directories sorted by modification time
	// Format: ls -1td /path/to/snapshots/*/ | head -1
	remoteCmd := fmt.Sprintf(`ls -1td %q/*/ 2>/dev/null | head -1`, snapshotsBasePath)

	args := []string{
		"-p", password,
		sshPath,
		"-p", strconv.Itoa(port),
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "PreferredAuthentications=password",
		"-o", "PubkeyAuthentication=no",
		fmt.Sprintf("%s@%s", user, host),
		remoteCmd,
	}

	cmd := exec.CommandContext(ctx, sshpassPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		// No snapshots found is not an error
		if strings.Contains(string(output), "No such file or directory") ||
			strings.Contains(string(output), "cannot access") {
			return "", nil
		}
		return "", fmt.Errorf("failed to find latest snapshot: %w (output: %s)", err, string(output))
	}

	result := strings.TrimSpace(string(output))
	if result == "" {
		return "", nil
	}

	// Extract just the directory name (last component)
	dirName := filepath.Base(strings.TrimSuffix(result, "/"))
	return dirName, nil
}

// ListSnapshots lists all snapshot directories sorted by timestamp (newest first)
func ListSnapshots(ctx context.Context, sshpassPath, sshPath, user, host string, port int, password, snapshotsBasePath string) ([]string, error) {
	remoteCmd := fmt.Sprintf(`ls -1td %q/*/ 2>/dev/null`, snapshotsBasePath)

	args := []string{
		"-p", password,
		sshPath,
		"-p", strconv.Itoa(port),
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "PreferredAuthentications=password",
		"-o", "PubkeyAuthentication=no",	
		fmt.Sprintf("%s@%s", user, host),
		remoteCmd,
	}

	cmd := exec.CommandContext(ctx, sshpassPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(output), "No such file or directory") ||
			strings.Contains(string(output), "cannot access") {
			return []string{}, nil
		}
		return nil, fmt.Errorf("failed to list snapshots: %w (output: %s)", err, string(output))
	}

	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	var snapshots []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Extract directory name
		dirName := filepath.Base(strings.TrimSuffix(line, "/"))
		if dirName != "" {
			snapshots = append(snapshots, dirName)
		}
	}

	// Sort by timestamp (newest first) - directories are already sorted by ls -t
	// But we'll also parse and sort to be sure
	sort.Slice(snapshots, func(i, j int) bool {
		ti := parseTimestamp(snapshots[i])
		tj := parseTimestamp(snapshots[j])
		return ti.After(tj)
	})

	return snapshots, nil
}

// parseTimestamp parses timestamp from directory name like "2025-12-24_10-00-00"
func parseTimestamp(dirName string) time.Time {
	layout := "2006-01-02_15-04-05"
	t, err := time.Parse(layout, dirName)
	if err != nil {
		// Return zero time if parsing fails
		return time.Time{}
	}
	return t
}
