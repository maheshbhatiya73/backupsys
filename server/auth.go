package server

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
)

const authFilePath = "/etc/backupsys/auth.conf"

func loadAPIKeyFromFile() (string, error) {
	data, err := os.ReadFile(authFilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read auth file: %w", err)
	}

	line := strings.TrimSpace(string(data))
	line = strings.TrimPrefix(line, "key=")
	line = strings.TrimSpace(line)
	line = strings.Trim(line, `"'`)

	if line == "" {
		return "", fmt.Errorf("api key is empty")
	}

	return line, nil
}

func APIKeyAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedKey, err := loadAPIKeyFromFile()
		if err != nil {
			log.Error().Err(err).Msg("failed to load api key")
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
				"success": false,
				"error":   "server auth configuration error",
			})
			return
		}

		providedKey := strings.TrimSpace(c.GetHeader("X-API-Key"))
		if providedKey == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "missing api key",
			})
			return
		}

		if subtle.ConstantTimeCompare([]byte(providedKey), []byte(expectedKey)) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"error":   "invalid api key",
			})
			return
		}

		c.Next()
	}
}
