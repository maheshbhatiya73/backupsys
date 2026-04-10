package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type SystemInfo struct {
	ID           int64   `json:"id"`
	AgentUUID    string  `json:"agent_uuid"`
	Hostname     string  `json:"hostname"`
	IPLast       string  `json:"ip_last"`
	OSType       string  `json:"os_type"`
	OSVersion    string  `json:"os_version"`
	Arch         string  `json:"arch"`
	AgentVersion string  `json:"agent_version"`
	Status       string  `json:"status"`
	LastSeenAt   string  `json:"last_seen_at"`
	CreatedAt    string  `json:"created_at"`
	TotalRAMGB   float64 `json:"total_ram_gb"`
	UsedRAMGB    float64 `json:"used_ram_gb"`
	FreeRAMGB    float64 `json:"free_ram_gb"`
	CPUCores     int     `json:"cpu_cores"`
	CPUModel     string  `json:"cpu_model"`
	TotalDiskGB  float64 `json:"total_disk_gb"`
	UsedDiskGB   float64 `json:"used_disk_gb"`
	FreeDiskGB   float64 `json:"free_disk_gb"`
}

func roundToTwo(f float64) float64 {
	return math.Round(f*100) / 100
}

func nullToString(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

func getAgentUUIDPath() string {
	return filepath.Join(filepath.Dir(GetDBPath()), "agent_uuid")
}

func getOrCreateAgentUUID() (string, error) {
	path := getAgentUUIDPath()

	if b, err := os.ReadFile(path); err == nil {
		s := strings.TrimSpace(string(b))
		if s != "" {
			return s, nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}

	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	// UUID v4 style
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80

	uuid := fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uint32(buf[0])<<24|uint32(buf[1])<<16|uint32(buf[2])<<8|uint32(buf[3]),
		uint16(buf[4])<<8|uint16(buf[5]),
		uint16(buf[6])<<8|uint16(buf[7]),
		uint16(buf[8])<<8|uint16(buf[9]),
		uint64(buf[10])<<40|uint64(buf[11])<<32|uint64(buf[12])<<24|uint64(buf[13])<<16|uint64(buf[14])<<8|uint64(buf[15]),
	)

	if err := os.WriteFile(path, []byte(uuid), 0o644); err != nil {
		return "", err
	}

	return uuid, nil
}

func detectHostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func detectPrimaryIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}

		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}

		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}

			if ip == nil || ip.IsLoopback() {
				continue
			}

			if ipv4 := ip.To4(); ipv4 != nil {
				return ipv4.String()
			}
		}
	}

	return ""
}

func detectOSVersion() string {
	switch runtime.GOOS {
	case "linux":
		if b, err := os.ReadFile("/etc/os-release"); err == nil {
			lines := strings.Split(string(b), "\n")
			for _, line := range lines {
				if strings.HasPrefix(line, "PRETTY_NAME=") {
					v := strings.TrimPrefix(line, "PRETTY_NAME=")
					return strings.Trim(v, `"`)
				}
			}
		}
	case "windows":
		out, err := exec.Command("cmd", "/c", "ver").CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
	case "darwin":
		out, err := exec.Command("sw_vers", "-productVersion").CombinedOutput()
		if err == nil {
			return "macOS " + strings.TrimSpace(string(out))
		}
	}

	return runtime.GOOS
}

func getMemoryInfo() (totalGB, usedGB, freeGB float64) {
	switch runtime.GOOS {
	case "linux":
		if b, err := os.ReadFile("/proc/meminfo"); err == nil {
			lines := strings.Split(string(b), "\n")
			var totalKB, freeKB, availableKB int64
			for _, line := range lines {
				if strings.HasPrefix(line, "MemTotal:") {
					fmt.Sscanf(line, "MemTotal: %d kB", &totalKB)
				} else if strings.HasPrefix(line, "MemFree:") {
					fmt.Sscanf(line, "MemFree: %d kB", &freeKB)
				} else if strings.HasPrefix(line, "MemAvailable:") {
					fmt.Sscanf(line, "MemAvailable: %d kB", &availableKB)
				}
			}
			if totalKB > 0 {
				totalGB = roundToTwo(float64(totalKB) / 1024 / 1024)
				if availableKB > 0 {
					freeGB = roundToTwo(float64(availableKB) / 1024 / 1024)
					usedGB = roundToTwo(totalGB - freeGB)
				} else if freeKB > 0 {
					freeGB = roundToTwo(float64(freeKB) / 1024 / 1024)
					usedGB = roundToTwo(totalGB - freeGB)
				}
			}
		}
	case "windows":
		out, err := exec.Command("wmic", "OS", "get", "TotalVisibleMemorySize,FreePhysicalMemory", "/Value").Output()
		if err == nil {
			lines := strings.Split(string(out), "\n")
			var totalKB, freeKB int64
			for _, line := range lines {
				if strings.HasPrefix(line, "TotalVisibleMemorySize=") {
					fmt.Sscanf(line, "TotalVisibleMemorySize=%d", &totalKB)
				} else if strings.HasPrefix(line, "FreePhysicalMemory=") {
					fmt.Sscanf(line, "FreePhysicalMemory=%d", &freeKB)
				}
			}
			if totalKB > 0 {
				totalGB = roundToTwo(float64(totalKB) / 1024 / 1024)
				freeGB = roundToTwo(float64(freeKB) / 1024 / 1024)
				usedGB = roundToTwo(totalGB - freeGB)
			}
		}
	}
	return
}

func getCPUInfo() (cores int, model string) {
	cores = runtime.NumCPU()

	switch runtime.GOOS {
	case "linux":
		if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
			lines := strings.Split(string(b), "\n")
			for _, line := range lines {
				if strings.HasPrefix(line, "model name") {
					parts := strings.Split(line, ":")
					if len(parts) > 1 {
						model = strings.TrimSpace(parts[1])
						break
					}
				}
			}
		}
	case "windows":
		out, err := exec.Command("wmic", "CPU", "get", "Name", "/Value").Output()
		if err == nil {
			lines := strings.Split(string(out), "\n")
			for _, line := range lines {
				if strings.HasPrefix(line, "Name=") {
					model = strings.TrimSpace(strings.TrimPrefix(line, "Name="))
					break
				}
			}
		}
	}
	return
}

func getDiskInfo() (totalGB, usedGB, freeGB float64) {
	switch runtime.GOOS {
	case "linux":
		out, err := exec.Command("df", "-B1", "/").Output()
		if err == nil {
			lines := strings.Split(string(out), "\n")
			if len(lines) > 1 {
				fields := strings.Fields(lines[1])
				if len(fields) >= 4 {
					var total, used, free int64
					fmt.Sscanf(fields[1], "%d", &total)
					fmt.Sscanf(fields[2], "%d", &used)
					fmt.Sscanf(fields[3], "%d", &free)
					if total > 0 {
						totalGB = roundToTwo(float64(total) / 1024 / 1024 / 1024)
						usedGB = roundToTwo(float64(used) / 1024 / 1024 / 1024)
						freeGB = roundToTwo(float64(free) / 1024 / 1024 / 1024)
					}
				}
			}
		}
	case "windows":
		out, err := exec.Command("wmic", "LogicalDisk", "where", "DeviceID='C:'", "get", "Size,FreeSpace", "/Value").Output()
		if err == nil {
			lines := strings.Split(string(out), "\n")
			var totalBytes, freeBytes int64
			for _, line := range lines {
				if strings.HasPrefix(line, "Size=") {
					fmt.Sscanf(line, "Size=%d", &totalBytes)
				} else if strings.HasPrefix(line, "FreeSpace=") {
					fmt.Sscanf(line, "FreeSpace=%d", &freeBytes)
				}
			}
			if totalBytes > 0 {
				totalGB = roundToTwo(float64(totalBytes) / 1024 / 1024 / 1024)
				freeGB = roundToTwo(float64(freeBytes) / 1024 / 1024 / 1024)
				usedGB = roundToTwo(totalGB - freeGB)
			}
		}
	}
	return
}

func collectCurrentSystemInfo(agentVersion string) (SystemInfo, error) {
	agentUUID, err := getOrCreateAgentUUID()
	if err != nil {
		return SystemInfo{}, err
	}

	totalRAM, usedRAM, freeRAM := getMemoryInfo()
	cpuCores, cpuModel := getCPUInfo()
	totalDisk, usedDisk, freeDisk := getDiskInfo()

	return SystemInfo{
		ID:           1,
		AgentUUID:    agentUUID,
		Hostname:     detectHostname(),
		IPLast:       detectPrimaryIP(),
		OSType:       runtime.GOOS,
		OSVersion:    detectOSVersion(),
		Arch:         runtime.GOARCH,
		AgentVersion: agentVersion,
		Status:       "online",
		LastSeenAt:   time.Now().Format(time.RFC3339),
		TotalRAMGB:   totalRAM,
		UsedRAMGB:    usedRAM,
		FreeRAMGB:    freeRAM,
		CPUCores:     cpuCores,
		CPUModel:     cpuModel,
		TotalDiskGB:  totalDisk,
		UsedDiskGB:   usedDisk,
		FreeDiskGB:   freeDisk,
	}, nil
}

func (db *DB) UpsertCurrentSystemInfo(ctx context.Context, agentVersion string) error {
	info, err := collectCurrentSystemInfo(agentVersion)
	if err != nil {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// remove any bad/old extra rows
	if _, err := tx.ExecContext(ctx, `DELETE FROM system_info WHERE id <> 1`); err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
INSERT INTO system_info (
	id,
	agent_uuid,
	hostname,
	ip_last,
	os_type,
	os_version,
	arch,
	agent_version,
	status,
	last_seen_at,
	total_ram_gb,
	used_ram_gb,
	free_ram_gb,
	cpu_cores,
	cpu_model,
	total_disk_gb,
	used_disk_gb,
	free_disk_gb
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	agent_uuid    = excluded.agent_uuid,
	hostname      = excluded.hostname,
	ip_last       = excluded.ip_last,
	os_type       = excluded.os_type,
	os_version    = excluded.os_version,
	arch          = excluded.arch,
	agent_version = excluded.agent_version,
	status        = excluded.status,
	last_seen_at  = excluded.last_seen_at,
	total_ram_gb  = excluded.total_ram_gb,
	used_ram_gb   = excluded.used_ram_gb,
	free_ram_gb   = excluded.free_ram_gb,
	cpu_cores     = excluded.cpu_cores,
	cpu_model     = excluded.cpu_model,
	total_disk_gb = excluded.total_disk_gb,
	used_disk_gb  = excluded.used_disk_gb,
	free_disk_gb  = excluded.free_disk_gb
`,
		1,
		info.AgentUUID,
		info.Hostname,
		info.IPLast,
		info.OSType,
		info.OSVersion,
		info.Arch,
		info.AgentVersion,
		info.Status,
		info.LastSeenAt,
		info.TotalRAMGB,
		info.UsedRAMGB,
		info.FreeRAMGB,
		info.CPUCores,
		info.CPUModel,
		info.TotalDiskGB,
		info.UsedDiskGB,
		info.FreeDiskGB,
	)
	if err != nil {
		return err
	}

	return tx.Commit()
}

func (db *DB) SetSystemInfoStatus(ctx context.Context, status string) error {
	_, err := db.ExecContext(ctx, `
UPDATE system_info
SET status = ?, last_seen_at = ?
WHERE id = 1
`, status, time.Now().Format(time.RFC3339))
	return err
}

func (db *DB) GetSystemInfo(ctx context.Context) (*SystemInfo, error) {
	row := db.QueryRowContext(ctx, `
SELECT
	id,
	agent_uuid,
	hostname,
	ip_last,
	os_type,
	os_version,
	arch,
	agent_version,
	status,
	last_seen_at,
	created_at,
	total_ram_gb,
	used_ram_gb,
	free_ram_gb,
	cpu_cores,
	cpu_model,
	total_disk_gb,
	used_disk_gb,
	free_disk_gb
FROM system_info
WHERE id = 1
LIMIT 1
`)

	var item SystemInfo
	var hostname, ipLast, osType, osVersion, arch sql.NullString
	var agentVersion, status, lastSeenAt, createdAt sql.NullString
	var cpuModel sql.NullString

	if err := row.Scan(
		&item.ID,
		&item.AgentUUID,
		&hostname,
		&ipLast,
		&osType,
		&osVersion,
		&arch,
		&agentVersion,
		&status,
		&lastSeenAt,
		&createdAt,
		&item.TotalRAMGB,
		&item.UsedRAMGB,
		&item.FreeRAMGB,
		&item.CPUCores,
		&cpuModel,
		&item.TotalDiskGB,
		&item.UsedDiskGB,
		&item.FreeDiskGB,
	); err != nil {
		return nil, err
	}

	item.Hostname = nullToString(hostname)
	item.IPLast = nullToString(ipLast)
	item.OSType = nullToString(osType)
	item.OSVersion = nullToString(osVersion)
	item.Arch = nullToString(arch)
	item.AgentVersion = nullToString(agentVersion)
	item.Status = nullToString(status)
	item.LastSeenAt = nullToString(lastSeenAt)
	item.CreatedAt = nullToString(createdAt)
	item.CPUModel = nullToString(cpuModel)

	return &item, nil
}
