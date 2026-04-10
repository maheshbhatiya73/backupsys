package utils

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// SetupLogger sets up logging with date-based folder structure and per-run log files
// Creates: logDir/YYYY-MM-DD/backup_HH-MM-SS.log
// Returns: logger, cleanup function, runID, error
func SetupLogger(logDir string, debug bool) (*zerolog.Logger, func(), string, error) {
	now := time.Now()
	
	// Create date-based folder: YYYY-MM-DD
	dateFolder := now.Format("2006-01-02")
	dateLogDir := filepath.Join(logDir, dateFolder)
	if err := os.MkdirAll(dateLogDir, 0755); err != nil {
		return nil, nil, "", err
	}

	// Generate run ID: YYYYMMDD_HHMMSS_XXXX (where XXXX is 4-char hex)
	runID := generateRunID(now)

	// Create per-run log file: backup_HH-MM-SS.log
	logFileName := fmt.Sprintf("backup_%s.log", now.Format("15-04-05"))
	logFilePath := filepath.Join(dateLogDir, logFileName)
	
	f, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, nil, "", err
	}

	// Create custom file writer with formatted output
	fileWriter := NewFormattedFileWriter(f, runID)

	// Console output (unchanged - for interactive use)
	console := zerolog.ConsoleWriter{
		Out: os.Stdout,
		FormatLevel: func(i interface{}) string {
			switch i.(string) {
			case "info":
				return "\033[34mINFO\033[0m"
			case "warn":
				return "\033[33mWARN\033[0m"
			case "error":
				return "\033[31mERROR\033[0m"
			case "debug":
				return "\033[36mDEBUG\033[0m"
			default:
				return i.(string)
			}
		},
		FormatTimestamp: func(i interface{}) string {
			return ""
		},
	}

	// Multi-writer: console + formatted file
	multi := zerolog.MultiLevelWriter(console, fileWriter)
	logger := zerolog.New(multi).With().Str("run", runID).Logger()
	log.Logger = logger

	if debug {
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	} else {
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	}

	cleanup := func() { _ = f.Close() }
	return &logger, cleanup, runID, nil
}

// FormattedFileWriter implements zerolog.LevelWriter to format logs
// Format: [YYYY-MM-DD HH:MM:SS.mmm] [LEVEL] [run=ID] message
type FormattedFileWriter struct {
	w     io.Writer
	runID string
}

func NewFormattedFileWriter(w io.Writer, runID string) *FormattedFileWriter {
	return &FormattedFileWriter{
		w:     w,
		runID: runID,
	}
}

func (w *FormattedFileWriter) Write(p []byte) (n int, err error) {
	return w.WriteLevel(zerolog.NoLevel, p)
}

func (w *FormattedFileWriter) WriteLevel(level zerolog.Level, p []byte) (n int, err error) {
	var logEvent map[string]interface{}
	if err := json.Unmarshal(p, &logEvent); err != nil {
		// If not JSON, write as-is
		return w.w.Write(p)
	}

	// Extract timestamp
	timestamp := time.Now()
	if ts, ok := logEvent["time"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			timestamp = t
		} else if t, err := time.Parse(time.RFC3339, ts); err == nil {
			timestamp = t
		}
	}

	// Determine level from parameter or JSON
	levelStr := "INFO"
	if level != zerolog.NoLevel {
		// Use level from parameter
		switch level {
		case zerolog.DebugLevel:
			levelStr = "DEBUG"
		case zerolog.InfoLevel:
			levelStr = "INFO"
		case zerolog.WarnLevel:
			levelStr = "WARN"
		case zerolog.ErrorLevel:
			levelStr = "ERROR"
		case zerolog.FatalLevel:
			levelStr = "FATAL"
		case zerolog.PanicLevel:
			levelStr = "PANIC"
		}
	} else {
		// Parse from JSON (level is encoded as string in JSON from ConsoleWriter, but as number from JSON encoder)
		if lvl, ok := logEvent["level"].(string); ok {
			levelStr = strings.ToUpper(lvl)
		} else if lvlNum, ok := logEvent["level"].(float64); ok {
			// Level is encoded as number in zerolog JSON
			switch zerolog.Level(int8(lvlNum)) {
			case zerolog.DebugLevel:
				levelStr = "DEBUG"
			case zerolog.InfoLevel:
				levelStr = "INFO"
			case zerolog.WarnLevel:
				levelStr = "WARN"
			case zerolog.ErrorLevel:
				levelStr = "ERROR"
			case zerolog.FatalLevel:
				levelStr = "FATAL"
			case zerolog.PanicLevel:
				levelStr = "PANIC"
			}
		}
	}

	// Get message
	message := ""
	if msg, ok := logEvent["message"].(string); ok {
		message = msg
	}

	// Build additional fields (excluding time, level, message, run)
	var fields []string
	for key, value := range logEvent {
		if key == "time" || key == "level" || key == "message" || key == "run" {
			continue
		}
		
		// Format field value
		var valStr string
		switch v := value.(type) {
		case string:
			valStr = v
		case float64:
			valStr = fmt.Sprintf("%.0f", v)
		case bool:
			valStr = fmt.Sprintf("%t", v)
		default:
			valStr = fmt.Sprintf("%v", v)
		}
		
		// Handle special cases for cleaner output
		if key == "error" {
			fields = append(fields, fmt.Sprintf("error=%s", valStr))
		} else if valStr != "" {
			fields = append(fields, fmt.Sprintf("%s=%s", key, valStr))
		}
	}

	// Build formatted line
	// Format: [YYYY-MM-DD HH:MM:SS.mmm] [LEVEL] [run=ID] message
	formatted := fmt.Sprintf("[%s] [%-5s] [run=%s] %s", 
		timestamp.Format("2006-01-02 15:04:05.000"),
		levelStr,
		w.runID,
		message)

	// Append additional fields if present
	if len(fields) > 0 {
		formatted += " " + strings.Join(fields, " ")
	}
	formatted += "\n"

	written, err := w.w.Write([]byte(formatted))
	if err != nil {
		return written, err
	}
	// Return original length to satisfy interface
	return len(p), nil
}

// generateRunID generates a unique run ID: YYYYMMDD_HHMMSS_XXXX
func generateRunID(t time.Time) string {
	dateTime := t.Format("20060102_150405")
	
	// Generate 4-character hex suffix
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		// Fallback to timestamp-based if rand fails
		return dateTime + "_" + fmt.Sprintf("%04d", t.UnixNano()%10000)
	}
	hexSuffix := hex.EncodeToString(b)
	
	return dateTime + "_" + strings.ToUpper(hexSuffix)
}

func PrintFinalSummary(success bool, reason string, bytes int64, started time.Time) {
	elapsed := time.Since(started)

	fmt.Println("================================")
	if success {
		fmt.Printf("%s  %s\n", colorGreen("✔"), colorGreen("Backup completed successfully"))
	} else {
		fmt.Printf("%s  %s\n", colorRed("✖"), colorRed("Backup failed"))
		fmt.Printf("%s  %s\n", colorBlue("Reason:"), colorRed(reason))
	}
	fmt.Printf("%s  %.2f KiB\n", colorBlue("Bytes transferred:"), float64(bytes)/1024)
	fmt.Printf("%s  %s\n", colorBlue("Duration:"), colorGreen(HumanDuration(elapsed)))
	fmt.Println("================================")
}

func HumanDuration(d time.Duration) string {
	seconds := int64(d.Seconds())
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	seconds = seconds % 60
	if minutes < 60 {
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	}
	hours := minutes / 60
	minutes = minutes % 60
	if hours < 24 {
		return fmt.Sprintf("%dh %dm %ds", hours, minutes, seconds)
	}
	days := hours / 24
	hours = hours % 24
	return fmt.Sprintf("%dd %dh %dm %ds", days, hours, minutes, seconds)
}


func ListSnapshots() {
	fmt.Println("This command would query the SQLite DB and print historical snapshots.")
	fmt.Println("Use PowerShell on Windows to view Shadow Copies: 'vssadmin list shadows'")
}