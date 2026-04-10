package utils

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const defaultPortConfigPath = "/etc/backupsys/port.conf"
const defaultPort = 8654

// ReadPortConfig reads the port configuration from the specified file path
// It looks for PORT="8080" format and returns the port number
// If the file doesn't exist or port is invalid, it returns the default port
func ReadPortConfig(configPath string) (int, error) {
	// If no config path provided, use default
	if configPath == "" {
		configPath = defaultPortConfigPath
	}

	// Read the configuration file
	data, err := os.ReadFile(configPath)
	if err != nil {
		if os.IsNotExist(err) {
			// Config file doesn't exist, return default port
			return defaultPort, nil
		}
		return defaultPort, fmt.Errorf("failed to read port config file: %w", err)
	}

	// Parse the configuration content
	content := string(data)
	lines := strings.Split(content, "\n")

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Look for PORT="value" format
		if strings.HasPrefix(line, "PORT=") {
			portStr := strings.TrimPrefix(line, "PORT=")
			portStr = strings.TrimSpace(portStr)
			portStr = strings.Trim(portStr, `"'`)

			if portStr == "" {
				continue
			}

			port, err := strconv.Atoi(portStr)
			if err != nil {
				return defaultPort, fmt.Errorf("invalid port number '%s': %w", portStr, err)
			}

			// Validate port range
			if port < 1 || port > 65535 {
				return defaultPort, fmt.Errorf("port number %d is out of valid range (1-65535)", port)
			}

			return port, nil
		}
	}

	// PORT not found in config file, return default
	return defaultPort, nil
}

// GetAgentPort is a convenience function that reads port from default location
func GetAgentPort() int {
	port, err := ReadPortConfig("")
	if err != nil {
		// Log the error but return default port
		return defaultPort
	}
	return port
}
