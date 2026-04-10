package internal

import (
	"backup-system/config"
	"backup-system/scheduler"
	"backup-system/snapshot"
	"backup-system/storage"
	"backup-system/transfer"
	"backup-system/utils"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kardianos/service"
	"github.com/robfig/cron/v3"
	"github.com/rs/zerolog/log"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

// mergedConfig provides a unified interface to access config from multiple sources
type mergedConfig struct {
	backupSettings config.BackupSettingsRow
	appConfig      config.AppConfigRow
	backupTarget   *config.BackupTargetRow
	yamlData       map[string]interface{} // Raw YAML data for fields not in AppConfig (now empty, using DB only)
}

// Helper methods to access config fields
func (c *mergedConfig) getYAMLString(key string) string {
	if val, ok := c.yamlData[key]; ok {
		if str, ok := val.(string); ok {
			return str
		}
	}
	return ""
}

func (c *mergedConfig) getYAMLInt(key string, defaultVal int) int {
	if val, ok := c.yamlData[key]; ok {
		switch v := val.(type) {
		case int:
			return v
		case int64:
			return int(v)
		case float64:
			return int(v)
		case string:
			if i, err := strconv.Atoi(v); err == nil {
				return i
			}
		}
	}
	return defaultVal
}

func (c *mergedConfig) PROJECT_BACKUP_PATH() string {
	if c.backupSettings.ProjectBackupPath.Valid {
		return c.backupSettings.ProjectBackupPath.String
	}
	return c.getYAMLString("PROJECT_BACKUP_PATH")
}

func (c *mergedConfig) DATABASE_BACKUP_PATH() string {
	if c.backupSettings.DatabaseBackupPath.Valid {
		return c.backupSettings.DatabaseBackupPath.String
	}
	return c.getYAMLString("DATABASE_BACKUP_PATH")
}

func (c *mergedConfig) FOLDERBACKUPTYPE() string {
	return c.backupSettings.ProjectBackupType
}

func (c *mergedConfig) BASE_PATH() string {
	if c.appConfig.BasePath.Valid && c.appConfig.BasePath.String != "" {
		return c.appConfig.BasePath.String
	}
	return c.getYAMLString("BASE_PATH")
}

func (c *mergedConfig) BACKUP_METHOD() string {
	if c.backupSettings.BackupMethod.Valid {
		return c.backupSettings.BackupMethod.String
	}
	return c.getYAMLString("BACKUP_METHOD")
}

func (c *mergedConfig) SFTP_HOST() string {
	if c.backupTarget != nil && c.backupTarget.Host.Valid {
		return c.backupTarget.Host.String
	}
	return c.getYAMLString("SFTP_HOST")
}

func (c *mergedConfig) SFTP_PORT() int {
	if c.backupTarget != nil && c.backupTarget.Port.Valid {
		return int(c.backupTarget.Port.Int64)
	}
	return c.getYAMLInt("SFTP_PORT", 22)
}

func (c *mergedConfig) SFTP_USER() string {
	if c.backupTarget != nil && c.backupTarget.Username.Valid {
		return c.backupTarget.Username.String
	}
	return c.getYAMLString("SFTP_USER")
}

func (c *mergedConfig) SFTP_PASSWORD() string {
	if c.backupTarget != nil && c.backupTarget.PasswordEnc.Valid {
		return c.backupTarget.PasswordEnc.String
	}
	return c.getYAMLString("SFTP_PASSWORD")
}

func (c *mergedConfig) SFTP_REMOTE_PATH() string {
	if c.backupTarget != nil && c.backupTarget.TargetPath.Valid {
		return c.backupTarget.TargetPath.String
	}
	return c.getYAMLString("SFTP_REMOTE_PATH")
}

func (c *mergedConfig) SSHKeyPath() string {
	return c.getYAMLString("SSH_KEY_PATH")
}

func (c *mergedConfig) Concurrency() int {
	return c.getYAMLInt("CONCURRENCY", 12)
}

func (c *mergedConfig) ChunkSizeBytes() int64 {
	mb := c.getYAMLInt("CHUNK_SIZE_MB", 1024)
	return int64(mb) * 1024 * 1024
}

func (c *mergedConfig) Retries() int {
	return c.getYAMLInt("RETRIES", 6)
}

func (c *mergedConfig) Retention() string {
	if c.appConfig.RetentionPolicy.Valid {
		return c.appConfig.RetentionPolicy.String
	}
	return c.getYAMLString("RETENTION_POLICY")
}

func (c *mergedConfig) Timeout() time.Duration {
	hours := c.getYAMLInt("TIMEOUT_HOURS", 24)
	return time.Duration(hours) * time.Hour
}

func (c *mergedConfig) BACKUPTIME() string {
	if c.backupSettings.Schedule.Valid {
		return c.backupSettings.Schedule.String
	}
	return c.getYAMLString("BACKUPTIME")
}

func (c *mergedConfig) BACKUP_TYPE() string {
	return c.backupSettings.ProjectBackupType
}

type Program struct {
	Cfg    *config.AppConfigRow
	Debug  bool
	cancel context.CancelFunc
	ctx    context.Context
}

const AgentVersion = "v1.6.0"

func (p *Program) Start(s service.Service) error {

	p.ctx, p.cancel = context.WithCancel(context.Background())

	go p.run()

	return nil
}

func (p *Program) Stop(s service.Service) error {

	if p.cancel != nil {
		p.cancel()
	}
	return nil
}

func (p *Program) run() {

	defer func() {
		if r := recover(); r != nil {

			log.Error().Interface("panic", r).Msg("Service panicked")

			defaultLogDir := utils.GetDefaultLogDir("")
			panicLogPath := filepath.Join(defaultLogDir, "service-panic.log")
			if panicLog, err := os.OpenFile(panicLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
				fmt.Fprintf(panicLog, "%s: Service panic: %v\n", time.Now().Format(time.RFC3339), r)
				panicLog.Close()
			}
		}
	}()

	if p.Cfg == nil {

		defaultLogDir := utils.GetDefaultLogDir("")
		errLogPath := filepath.Join(defaultLogDir, "service-error.log")
		if errLog, err := os.OpenFile(errLogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			fmt.Fprintf(errLog, "%s: Configuration is nil, cannot start service\n", time.Now().Format(time.RFC3339))
			errLog.Close()
		}
		log.Error().Msg("Configuration is nil, cannot start service")
		return
	}

	if err := runAgentService(p.ctx, p.Debug); err != nil {
		log.Error().Err(err).Msg("agent failed in service mode")

	}
}

func HandleServiceCommand(ctx context.Context, subcmd, cfgPath, env string, debug bool) error {

	cfgData, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load config data: %w", err)
	}
	cfg := cfgData.AppConfig
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	basePath := ""

	if cfg.BasePath.Valid && cfg.BasePath.String != "" {
		basePath = cfg.BasePath.String
	} else {
		basePath = utils.GetDefaultBasePath()
	}

	currentExePath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get executable path: %v\n", err)
		os.Exit(1)
	}

	currentExePath, err = filepath.Abs(currentExePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get absolute path: %v\n", err)
		os.Exit(1)
	}

	currentExePathLower := strings.ToLower(currentExePath)
	if strings.Contains(currentExePathLower, "go.exe") ||
		strings.Contains(currentExePathLower, filepath.Join("temp", "go-build")) ||
		strings.Contains(currentExePathLower, filepath.Join("tmp", "go-build")) {
		fmt.Fprintf(os.Stderr, "\n✖ Cannot install service when running via 'go run'\n\n")
		fmt.Fprintf(os.Stderr, "You must build the executable first, then install the service:\n\n")
		fmt.Fprintf(os.Stderr, "  1. Build the executable:\n")
		fmt.Fprintf(os.Stderr, "     .\\build.ps1\n")
		fmt.Fprintf(os.Stderr, "     (or: go build -o backupsys.exe .\\cmd\\backup)\n\n")
		fmt.Fprintf(os.Stderr, "  2. Install the service:\n")
		fmt.Fprintf(os.Stderr, "     .\\backupsys.exe agent install\n\n")
		os.Exit(1)
	}

	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(currentExePath), ".exe") {
		fmt.Fprintf(os.Stderr, "\n✖ Invalid executable path: %s\n", currentExePath)
		fmt.Fprintf(os.Stderr, "The service requires a Windows .exe file.\n")
		fmt.Fprintf(os.Stderr, "Please build the executable first:\n")
		fmt.Fprintf(os.Stderr, "  .\\build.ps1\n")
		fmt.Fprintf(os.Stderr, "  (or: go build -o backupsys.exe .\\cmd\\backup)\n\n")
		os.Exit(1)
	}

	if _, err := os.Stat(currentExePath); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "\n✖ Executable not found: %s\n", currentExePath)
		fmt.Fprintf(os.Stderr, "Please build the executable first:\n")
		fmt.Fprintf(os.Stderr, "  .\\build.ps1\n")
		fmt.Fprintf(os.Stderr, "  (or: go build -o backupsys.exe .\\cmd\\backup)\n\n")
		os.Exit(1)
	}

	targetBinDir := filepath.Join(basePath, "bin")
	exeName := "backupsys"
	if runtime.GOOS == "windows" {
		exeName = "backupsys.exe"
	}
	targetExePath := filepath.Join(targetBinDir, exeName)

	shouldCopy := subcmd == "install" || subcmd == "uninstall"

	if shouldCopy {

		if err := os.MkdirAll(targetBinDir, 0755); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to create bin directory %s: %v\n", targetBinDir, err)
			os.Exit(1)
		}

		currentExePathNorm := filepath.Clean(strings.ToLower(currentExePath))
		targetExePathNorm := filepath.Clean(strings.ToLower(targetExePath))

		needsCopy := currentExePathNorm != targetExePathNorm
		if needsCopy {

			if targetInfo, err := os.Stat(targetExePath); err == nil {
				sourceInfo, err := os.Stat(currentExePath)
				if err == nil {

					if sourceInfo.Size() == targetInfo.Size() {
						needsCopy = false
						fmt.Printf("Target executable already exists with same size, skipping copy\n")
					}
				}
			}
		}

		if needsCopy {
			fmt.Printf("Copying executable to: %s\n", targetExePath)

			if _, err := os.Stat(targetExePath); err == nil {

				svcConfig := &service.Config{
					Name:        "backupsys",
					DisplayName: "backupsys Backup Agent",
					Description: "Automated backup agent service for backupsys system",
					Executable:  targetExePath,
				}
				tempPrg := &Program{Cfg: &cfg, Debug: debug}
				tempSvc, err := service.New(tempPrg, svcConfig)
				if err == nil {
					status, statusErr := tempSvc.Status()
					if statusErr == nil && status == service.StatusRunning {
						fmt.Printf("Stopping service to unlock executable...\n")
						if stopErr := tempSvc.Stop(); stopErr != nil {
							fmt.Printf("Warning: Failed to stop service: %v\n", stopErr)
						} else {
							// Wait a moment for the service to fully stop
							time.Sleep(1 * time.Second)
						}
					}
				}
			}

			// Try to copy with retry logic
			var copyErr error
			for attempt := 0; attempt < 3; attempt++ {
				if attempt > 0 {
					fmt.Printf("Retry attempt %d/3...\n", attempt+1)
					time.Sleep(500 * time.Millisecond)
				}

				// Read source file
				sourceFile, err := os.Open(currentExePath)
				if err != nil {
					copyErr = fmt.Errorf("failed to open source executable: %v", err)
					continue
				}

				// Try to remove target file if it exists (to overwrite)
				os.Remove(targetExePath)

				// Create destination file
				destFile, err := os.Create(targetExePath)
				if err != nil {
					sourceFile.Close()
					copyErr = fmt.Errorf("failed to create destination executable: %v", err)
					continue
				}

				// Copy file contents
				_, err = io.Copy(destFile, sourceFile)
				sourceFile.Close()
				destFile.Close()

				if err != nil {
					os.Remove(targetExePath) // Clean up on error
					copyErr = fmt.Errorf("failed to copy executable: %v", err)
					continue
				}

				// Ensure file is executable
				if err := os.Chmod(targetExePath, 0755); err != nil {
					// On Windows, Chmod might not work, but that's okay
				}

				copyErr = nil
				break
			}

			if copyErr != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to copy executable after retries: %v\n", copyErr)
				fmt.Fprintf(os.Stderr, "  The target file might be locked by a running process.\n")
				fmt.Fprintf(os.Stderr, "  Try stopping the service first: backupsys.exe agent stop\n")
				os.Exit(1)
			}

			fmt.Printf("✓ Executable copied successfully\n")
		} else {
			fmt.Printf("Executable already at target location: %s\n", targetExePath)
		}
	} else {

		if _, err := os.Stat(targetExePath); os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "\n✖ Service executable not found: %s\n", targetExePath)
			fmt.Fprintf(os.Stderr, "Please install the service first: backupsys.exe agent install\n\n")
			os.Exit(1)
		}
	}

	exePath := targetExePath

	absConfigPath, err := filepath.Abs(cfgPath)
	if err != nil {
		absConfigPath = cfgPath // Fallback to original if abs fails
	}

	if cfg.BasePath.Valid && cfg.BasePath.String != "" {
		baseConfigPath := filepath.Join(cfg.BasePath.String, "config", "config.yaml")
		if _, err := os.Stat(baseConfigPath); err == nil {
			absConfigPath, _ = filepath.Abs(baseConfigPath)
		}
	}

	svcConfig := &service.Config{
		Name:             "backupsys",
		DisplayName:      "backupsys Backup Agent",
		Description:      "Automated backup agent service for backupsys system",
		Executable:       exePath,
		Arguments:        []string{"-cmd", "agent", "-config", absConfigPath, "-env", env},
		WorkingDirectory: basePath,

		UserName: "",
	}

	// Add debug flag if enabled
	if debug {
		svcConfig.Arguments = append(svcConfig.Arguments, "-debug")
	}

	// Create program instance
	prg := &Program{
		Cfg:   &cfg,
		Debug: debug,
	}

	// Create service
	s, err := service.New(prg, svcConfig)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create service: %v\n", err)
		os.Exit(1)
	}

	switch subcmd {
	case "install":

		if !isRunningAsAdmin() {
			fmt.Fprintf(os.Stderr, "\n✖ Administrator privileges required!\n\n")
			fmt.Fprintf(os.Stderr, "Service installation requires Administrator privileges.\n")
			fmt.Fprintf(os.Stderr, "Please run PowerShell as Administrator and try again:\n\n")
			fmt.Fprintf(os.Stderr, "  1. Right-click on PowerShell\n")
			fmt.Fprintf(os.Stderr, "  2. Select 'Run as Administrator'\n")
			fmt.Fprintf(os.Stderr, "  3. Run: .\\bin\\backupsys.exe agent install\n\n")
			os.Exit(1)
		}

		fmt.Printf("Installing service with executable: %s\n", exePath)

		err = s.Install()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to install service: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("✓ Service installed successfully")
		fmt.Printf("  Service executable path: %s\n", exePath)
		fmt.Println("  You can now start it with: backupsys.exe agent start")

	case "start":
		err = s.Start()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to start service: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("✓ Service started successfully")

	case "stop":
		err = s.Stop()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to stop service: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("✓ Service stopped successfully")

	case "status":
		status, err := s.Status()
		if err != nil {

			if strings.Contains(err.Error(), "not installed") ||
				strings.Contains(err.Error(), "does not exist") {
				fmt.Println("Service Status: Not Installed")
				fmt.Println("  The backupsys service is not installed.")
				fmt.Println("  Install it with: backupsys.exe agent install")
				os.Exit(0)
			}
			fmt.Fprintf(os.Stderr, "Failed to get service status: %v\n", err)
			os.Exit(1)
		}

		fmt.Println("=== backupsys Service Status ===")
		switch status {
		case service.StatusRunning:
			fmt.Println("Status: ✓ Running")
			fmt.Println("  The service is currently running in the background.")
		case service.StatusStopped:
			fmt.Println("Status: ⏸ Stopped")
			fmt.Println("  The service is installed but not running.")
			fmt.Println("  Start it with: backupsys.exe agent start")
		case service.StatusUnknown:
			fmt.Println("Status: ❓ Unknown")
			fmt.Println("  Unable to determine service status.")
		default:
			fmt.Printf("Status: %v\n", status)
		}
		fmt.Println()
		fmt.Printf("Service Name: %s\n", svcConfig.Name)
		fmt.Printf("Display Name: %s\n", svcConfig.DisplayName)
		fmt.Printf("Executable Path: %s\n", exePath)

	case "uninstall":

		if !isRunningAsAdmin() {
			fmt.Fprintf(os.Stderr, "\n✖ Administrator privileges required!\n\n")
			fmt.Fprintf(os.Stderr, "Service uninstallation requires Administrator privileges.\n")
			fmt.Fprintf(os.Stderr, "Please run PowerShell as Administrator and try again:\n\n")
			fmt.Fprintf(os.Stderr, "  1. Right-click on PowerShell\n")
			fmt.Fprintf(os.Stderr, "  2. Select 'Run as Administrator'\n")
			fmt.Fprintf(os.Stderr, "  3. Run: .\\bin\\backupsys.exe agent uninstall\n\n")
			os.Exit(1)
		}

		err = s.Stop()
		if err != nil {
			fmt.Printf("Warning: Failed to stop service before uninstall: %v\n", err)
		}
		err = s.Uninstall()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to uninstall service: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("✓ Service uninstalled successfully")

	default:
		fmt.Fprintf(os.Stderr, "Unknown agent command: %s\n", subcmd)
		fmt.Fprintf(os.Stderr, "Usage: backupsys.exe agent [install|start|stop|status|uninstall]\n")
		os.Exit(1)
	}

	return nil
}

func isRunningAsAdmin() bool {
	return utils.IsAdmin()
}

func runAgentService(ctx context.Context, debug bool) error {
	log.Info().Msg("Starting backupsys Agent (Service Mode)")

	// ============================================================
	// Load DB config
	// ============================================================
	cfgData, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load db config data: %w", err)
	}

	appconfig := cfgData.AppConfig
	// systeminfo := cfgData.SystemInfo
	// backupTargets := cfgData.BackupTargets
	backupSettingsList := cfgData.BackupSettings

	// ============================================================
	// Load YAML config (infra / secrets)
	// ============================================================

	basePathLog := ""
	if appconfig.BasePath.Valid && appconfig.BasePath.String != "" {
		basePathLog = appconfig.BasePath.String
	} else {
		basePathLog = utils.GetDefaultBasePath()
	}

	logDirLog := "/tmp/backupsys/logs"

	log.Info().Str("base_path", basePathLog).Str("log_dir", logDirLog).Msg("Configuration loaded")

	_, cleanupLogger, _, err := utils.SetupLogger(logDirLog, debug)
	if err != nil {
		return fmt.Errorf("failed to setup logger: %v", err)
	}
	defer cleanupLogger()

	if db, err := storage.Open(); err != nil {
		log.Warn().Err(err).Msg("Failed to initialize database (non-fatal, database operations may be disabled)")
	} else {
		db.Close()
		log.Info().Str("db_path", storage.GetDBPath()).Msg("Database initialized successfully")
	}

	var schedulers []*cron.Cron

	if len(backupSettingsList) == 0 {
		log.Warn().Msg("No backup_settings row found in DB, skipping scheduling (manual mode)")
	} else {
		backupSettings := backupSettingsList[0] // only one row (LIMIT 1)

		// =========================
		// PROJECT BACKUP SCHEDULER
		// =========================
		if backupSettings.ProjectBackupPath.Valid && backupSettings.ProjectBackupPath.String != "" {

			// incremental/common schedule
			projectSchedule := "daily"
			if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
				projectSchedule = backupSettings.Schedule.String
			}

			log.Info().
				Str("type", "project").
				Str("path", backupSettings.ProjectBackupPath.String).
				Str("schedule", projectSchedule).
				Str("backup_type", backupSettings.ProjectBackupType).
				Msg("Project backup configuration")

			projectJob := func(jobCtx context.Context) error {
				step := utils.NewStepper()
				// full=false => incremental/normal backup
				return runFolderBackup(backupSettings, debug, step, false)
			}

			if projectSchedule != "" && projectSchedule != "manual" {
				opts := scheduler.Options{
					Name:      "project-backup",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(projectSchedule, projectJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start project backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Msg("Project backup scheduler started")
			} else {
				log.Info().Msg("Project backups running in manual mode (schedule=manual)")
			}

			// Full schedule (optional)
			if backupSettings.ProjectFullScheduleEnabled == 1 &&
				backupSettings.ProjectFullSchedule.Valid &&
				backupSettings.ProjectFullSchedule.String != "" &&
				backupSettings.ProjectFullSchedule.String != "manual" {

				fullSchedule := backupSettings.ProjectFullSchedule.String

				log.Info().
					Str("type", "project").
					Str("schedule", fullSchedule).
					Str("backup_type", "full").
					Msg("Project full backup schedule configured")

				projectFullJob := func(jobCtx context.Context) error {
					step := utils.NewStepper()
					return runFolderBackup(backupSettings, debug, step, true) // full=true
				}

				opts := scheduler.Options{
					Name:      "project-backup-full",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(fullSchedule, projectFullJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start project full backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Msg("Project full backup scheduler started")
			}
		} else {
			log.Info().Msg("Project backup disabled (project_backup_path is empty)")
		}

		// =========================
		// DATABASE BACKUP SCHEDULER
		// =========================
		if backupSettings.DatabaseBackupPath.Valid && backupSettings.DatabaseBackupPath.String != "" {

			// incremental/common schedule
			dbSchedule := "daily"
			if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
				dbSchedule = backupSettings.Schedule.String
			}

			log.Info().
				Str("type", "database").
				Str("path", backupSettings.DatabaseBackupPath.String).
				Str("schedule", dbSchedule).
				Str("backup_type", backupSettings.DatabaseBackupType).
				Msg("Database backup configuration")

			dbJob := func(jobCtx context.Context) error {
				step := utils.NewStepper()
				return runDatabaseBackup(backupSettings, debug, step, false) // full=false
			}

			if dbSchedule != "" && dbSchedule != "manual" {
				opts := scheduler.Options{
					Name:      "database-backup",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(dbSchedule, dbJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start database backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Msg("Database backup scheduler started")
			} else {
				log.Info().Msg("Database backups running in manual mode (schedule=manual)")
			}

			// Full schedule (optional)
			if backupSettings.DatabaseFullScheduleEnabled == 1 &&
				backupSettings.DatabaseFullSchedule.Valid &&
				backupSettings.DatabaseFullSchedule.String != "" &&
				backupSettings.DatabaseFullSchedule.String != "manual" {

				fullSchedule := backupSettings.DatabaseFullSchedule.String

				log.Info().
					Str("type", "database").
					Str("schedule", fullSchedule).
					Str("backup_type", "full").
					Msg("Database full backup schedule configured")

				dbFullJob := func(jobCtx context.Context) error {
					step := utils.NewStepper()
					return runDatabaseBackup(backupSettings, debug, step, true) // full=true
				}

				opts := scheduler.Options{
					Name:      "database-backup-full",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(fullSchedule, dbFullJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start database full backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Msg("Database full backup scheduler started")
			}
		} else {
			log.Info().Msg("Database backup disabled (database_backup_path is empty)")
		}
	}
	if len(schedulers) == 0 {
		log.Info().Msg("No backup schedules configured, running in manual mode")

		step := utils.NewStepper()
		if err := RunBackup(debug, step, false); err != nil {
			return err
		}
		return nil
	}

	log.Info().Msg("backupsys Agent is running and waiting for scheduled backups")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case <-ctx.Done():
		log.Info().Msg("Service stop requested, shutting down agent gracefully...")
	case <-sigCh:
		log.Info().Msg("Signal received, shutting down agent gracefully...")
	}

	for _, sched := range schedulers {
		if sched != nil {
			stopCtx := sched.Stop()
			<-stopCtx.Done()
		}
	}
	log.Info().Msg("All schedulers stopped")

	log.Info().Msg("Agent stopped successfully")
	return nil
}

func RunBackup(debug bool, step *utils.Stepper, forceFull bool) error {
	var errs []error

	cfg, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load app config from db: %w", err)
	}

	// Load latest backup settings (your query LIMIT 1, so either 0 or 1 row)
	if len(cfg.BackupSettings) == 0 {
		return fmt.Errorf("no backup settings found in database (table backup_settings is empty)")
	}
	backupSettings := cfg.BackupSettings[0]

	// Run folder backups if configured
	if backupSettings.ProjectBackupPath.Valid && backupSettings.ProjectBackupPath.String != "" {
		if err := runFolderBackup(backupSettings, debug, step, forceFull); err != nil {
			errs = append(errs, fmt.Errorf("folder backup failed: %w", err))
		}
	}

	// Run database backups if configured
	if backupSettings.DatabaseBackupPath.Valid && backupSettings.DatabaseBackupPath.String != "" {
		if err := runDatabaseBackup(backupSettings, debug, step, forceFull); err != nil {
			errs = append(errs, fmt.Errorf("database backup failed: %w", err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("backup completed with errors: %v", errs)
	}

	return nil
}

func runFolderBackup(backupSettings config.BackupSettingsRow, debug bool, step *utils.Stepper, forceFull bool) error {
	// Load DB config for app settings
	dbCfg, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load db config: %w", err)
	}

	// Get backup target if configured
	var backupTarget *config.BackupTargetRow
	if backupSettings.TargetID.Valid {
		for i := range dbCfg.BackupTargets {
			if dbCfg.BackupTargets[i].ID == int(backupSettings.TargetID.Int64) {
				backupTarget = &dbCfg.BackupTargets[i]
				break
			}
		}
	}

	// Create a merged config structure for compatibility
	cfg := &mergedConfig{
		backupSettings: backupSettings,
		appConfig:      dbCfg.AppConfig,
		backupTarget:   backupTarget,
		yamlData:       make(map[string]interface{}), // DB-only config, no YAML
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout())

	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		log.Warn().Msg("interrupt received: aborting now")
		cancel()
	}()

	// Open database connection for progress tracking
	db, err := storage.Open()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to open database for progress tracking, continuing without real-time updates")
		db = nil
	} else {
		defer db.Close()
	}

	backupPaths := utils.ParseBackupPaths(cfg.PROJECT_BACKUP_PATH())
	if len(backupPaths) == 0 {
		return fmt.Errorf("no backup paths specified in PROJECT_BACKUP_PATH")
	}

	log.Info().Int("path_count", len(backupPaths)).Str("type", "folder").Msg("backup: processing multiple paths")

	// Generate run_id for this backup operation
	runID := storage.GenerateRunID()
	jobID := backupSettings.ID
	agentID := "unknown"

	// Initialize backup progress
	if db != nil {
		progress := storage.BackupProgress{
			RunID:        runID,
			JobID:        jobID,
			AgentID:      agentID,
			Status:       "running",
			StepKey:      "initializing",
			ProgressPct:  0,
			Message:      fmt.Sprintf("Starting folder backup: %d paths", len(backupPaths)),
			StartedAt:    time.Now(),
			LastUpdateAt: time.Now(),
		}
		if err := db.InsertOrUpdateBackupProgress(progress); err != nil {
			log.Warn().Err(err).Msg("Failed to initialize backup progress tracking")
		}
	}

	var firstErr error
	for i, srcPath := range backupPaths {
		log.Info().Str("path", srcPath).Int("index", i+1).Int("total", len(backupPaths)).Str("type", "folder").Msg("backup: starting path")

		// Update progress for current path
		if db != nil {
			progressPct := (i * 100) / len(backupPaths)
			updates := map[string]interface{}{
				"step_key":     "backing_up_path",
				"progress_pct": progressPct,
				"message":      fmt.Sprintf("Backing up path %d/%d: %s", i+1, len(backupPaths), srcPath),
			}
			if err := db.UpdateBackupProgress(runID, updates); err != nil {
				log.Warn().Err(err).Msg("Failed to update backup progress")
			}
		}

		if err := backupSinglePath(ctx, cfg, srcPath, db, step, debug, forceFull, i+1, len(backupPaths), "folder", runID, jobID, agentID); err != nil {
			log.Error().Err(err).Str("path", srcPath).Str("type", "folder").Msg("backup: path failed")
			if firstErr == nil {
				firstErr = err
			}

			// Update progress with error
			if db != nil {
				updates := map[string]interface{}{
					"status":        "error",
					"error_message": err.Error(),
				}
				db.UpdateBackupProgress(runID, updates)
			}

			continue
		}
		log.Info().Str("path", srcPath).Str("type", "folder").Msg("backup: path completed successfully")
	}

	// Update final progress
	if db != nil {
		finishedAt := time.Now()
		updates := map[string]interface{}{
			"status":       "completed",
			"progress_pct": 100,
			"message":      "Folder backup completed successfully",
			"finished_at":  finishedAt.Format("2006-01-02 15:04:05"),
		}
		if firstErr != nil {
			updates["status"] = "error"
			updates["error_message"] = firstErr.Error()
		}
		if err := db.UpdateBackupProgress(runID, updates); err != nil {
			log.Warn().Err(err).Msg("Failed to update final backup progress")
		}
	}

	if firstErr != nil {
		return fmt.Errorf("one or more folder backup paths failed: %w", firstErr)
	}

	return nil
}

func backupSinglePath(ctx context.Context, cfg *mergedConfig, srcPath string, db *storage.DB, step *utils.Stepper, debug bool, forceFull bool, pathIndex, totalPaths int, backupType string, runID string, jobID int, agentID string) error {

	metaStartedAt := time.Now()

	actualSrcPath := srcPath
	var svss *snapshot.VSS
	if strings.EqualFold(cfg.FOLDERBACKUPTYPE(), "snapshot") {

		platform := utils.GetPlatform()
		if !platform.IsWindows {
			log.Warn().Str("platform", platform.OS).Msg("Linux system does not support snapshot, please configure direct backup mode")
			log.Warn().Str("config_key", "FOLDERBACKUPTYPE").Str("current_value", cfg.FOLDERBACKUPTYPE()).Str("recommended_value", "direct").Msg("Using direct backup mode as fallback")
		} else {

			if err := step.Run(fmt.Sprintf("create disk shadow [%d/%d]", pathIndex, totalPaths), func() error {
				drive := utils.DetectDrive(srcPath)
				v, e := snapshot.NewVSSWithDebug(drive, debug)
				if e != nil {

					if strings.Contains(e.Error(), "Administrator rights") || strings.Contains(e.Error(), "Administrator privileges") {
						return fmt.Errorf("VSS snapshot mode requires Administrator rights: %w. Please run as Administrator or use FOLDERBACKUPTYPE: direct for direct backup mode", e)
					}

					if strings.Contains(e.Error(), "VSS snapshots are only supported on Windows") {
						return fmt.Errorf("VSS snapshots are only supported on Windows: %w. Use FOLDERBACKUPTYPE: direct for direct backup mode", e)
					}
					return fmt.Errorf("VSS snapshot creation failed: %w. Snapshot mode requires working VSS snapshot", e)
				}
				svss = v
				actualSrcPath = filepath.Join(svss.Path(), utils.TrimDriveRoot(srcPath))

				snapshotDrive := strings.ToUpper(string(svss.Path()[0]))
				if len(actualSrcPath) < 2 || actualSrcPath[1] != ':' {
					svss.Cleanup()
					return fmt.Errorf("VSS snapshot path construction failed: path %q is invalid. Snapshot drive: %s", actualSrcPath, snapshotDrive)
				}
				actualDrive := strings.ToUpper(string(actualSrcPath[0]))
				if actualDrive != snapshotDrive {
					svss.Cleanup()
					return fmt.Errorf("VSS snapshot path is not using snapshot drive: expected %s: but got %s: in path %q", snapshotDrive, actualDrive, actualSrcPath)
				}

				if stat, err := os.Stat(actualSrcPath); err != nil {
					svss.Cleanup()
					return fmt.Errorf("VSS snapshot path not accessible: %q: %w. Snapshot mode requires accessible snapshot path", actualSrcPath, err)
				} else if stat.IsDir() {

					testDir, err := os.Open(actualSrcPath)
					if err != nil {
						testDir.Close()
						svss.Cleanup()
						return fmt.Errorf("VSS snapshot path exists but cannot be read: %q: %w. Snapshot mode requires read access", actualSrcPath, err)
					}
					testDir.Close()
				}

				log.Info().
					Str("snapshot_drive", svss.Path()).
					Str("snapshot_path", actualSrcPath).
					Str("original_path", srcPath).
					Msg("VSS snapshot ready and validated")
				return nil
			}); err != nil {

				return err
			}
		}
		defer func() {
			if svss != nil {
				if cerr := svss.Cleanup(); cerr != nil {
					log.Error().Err(cerr).Msg("snapshot cleanup failed (deferred)")
				} else if debug {
					log.Debug().Msg("snapshot cleanup completed (deferred)")
				}
			}
		}()
	}

	var basePath string
	if runtime.GOOS == "windows" {
		basePath = cfg.BASE_PATH()
		if basePath == "" {
			basePath = utils.GetDefaultBasePath()
		}
	} else {

		basePath = utils.GetDefaultBasePath()
	}

	params := transfer.NewParams{
		Method:          strings.ToLower(cfg.BACKUP_METHOD()),
		Host:            cfg.SFTP_HOST(),
		Port:            cfg.SFTP_PORT(),
		User:            cfg.SFTP_USER(),
		Password:        cfg.SFTP_PASSWORD(),
		KeyPath:         cfg.SSHKeyPath(),
		BasePath:        cfg.SFTP_REMOTE_PATH(),
		Concurrency:     cfg.Concurrency(),
		ChunkSize:       cfg.ChunkSizeBytes(),
		Retries:         cfg.Retries(),
		BaseInstallPath: basePath,
	}

	var upl transfer.Uploader
	if err := step.Run("initialize uploader", func() error {
		var e error
		upl, e = transfer.New(params)
		if e != nil {

			return e
		}
		return nil
	}); err != nil {
		return err
	}

	isManual := forceFull || cfg.BACKUPTIME() == "manual" || strings.EqualFold(cfg.BACKUP_TYPE(), "full")

	remoteBasePath := cfg.SFTP_REMOTE_PATH()
	if backupType == "database" {

		remoteBasePath = filepath.ToSlash(filepath.Join(cfg.SFTP_REMOTE_PATH(), "databases"))
	} else if backupType == "folder" {

		remoteBasePath = filepath.ToSlash(filepath.Join(cfg.SFTP_REMOTE_PATH(), "projects"))
	}
	timestamp := time.Now()
	projectName, dstBase, snapshotType := utils.BuildDestinationPath(remoteBasePath, srcPath, isManual, timestamp)

	log.Info().
		Str("project", projectName).
		Str("snapshot_type", snapshotType).
		Str("destination", dstBase).
		Bool("is_manual", isManual).
		Msg("backup: destination path configured")

	if err := step.Run("preflight checks", func() error {
		if e := transfer.Preflight(ctx, params, dstBase); e != nil {

			return e
		}
		return nil
	}); err != nil {
		return err
	}

	var linkDestBase string
	if !isManual && snapshotType == "snapshots" && cfg.BACKUP_METHOD() == "rsync" {
		if err := step.Run("find latest snapshot", func() error {
			sshpassPath, sshBin, err := utils.GetSSHPaths(basePath)
			if err != nil {
				log.Warn().Err(err).Msg("could not find SSH binaries for snapshot finder, proceeding without link-dest")
				return nil
			}

			snapshotsBase := filepath.ToSlash(filepath.Join(remoteBasePath, projectName, "snapshots"))
			latestDir, err := storage.FindLatestSnapshot(ctx, sshpassPath, sshBin, cfg.SFTP_USER(), cfg.SFTP_HOST(), cfg.SFTP_PORT(), cfg.SFTP_PASSWORD(), snapshotsBase)
			if err != nil {
				log.Warn().Err(err).Msg("could not find latest snapshot, proceeding without link-dest")
				return nil
			}

			if latestDir != "" {
				linkDestBase = filepath.ToSlash(filepath.Join(snapshotsBase, latestDir))
				log.Info().Str("link_dest", linkDestBase).Msg("backup: using latest snapshot for incremental backup")
			} else {
				log.Info().Msg("backup: no previous snapshot found, this will be the first backup")
			}
			return nil
		}); err != nil {

			log.Warn().Err(err).Msg("failed to find latest snapshot, proceeding without link-dest")
		}
	}

	if svss != nil {

		log.Info().
			Str("using_snapshot_path", actualSrcPath).
			Str("original_path", srcPath).
			Str("snapshot_drive", svss.Path()).
			Msg("backup: using VSS snapshot for backup (snapshot mode - no fallback)")

		var testFilesFound int
		var testFilesReadable int
		testErr := filepath.Walk(actualSrcPath, func(path string, info os.FileInfo, err error) error {
			if err != nil {

				if os.IsPermission(err) {
					return fmt.Errorf("permission denied accessing path in snapshot: %w", err)
				}
				return err
			}

			if !info.IsDir() && testFilesFound < 5 {
				testFilesFound++
				testFile, openErr := os.Open(path)
				if openErr != nil {
					if os.IsPermission(openErr) {
						return fmt.Errorf("permission denied reading file %q from snapshot: %w", path, openErr)
					}
					return openErr
				}
				testFile.Close()
				testFilesReadable++

				if testFilesReadable >= 3 {
					return filepath.SkipAll
				}
			}
			return nil
		})

		if testErr != nil {

			log.Error().
				Err(testErr).
				Str("snapshot_path", actualSrcPath).
				Str("original_path", srcPath).
				Int("test_files_found", testFilesFound).
				Int("test_files_readable", testFilesReadable).
				Msg("VSS snapshot has permission restrictions - snapshot mode requires working snapshot")

			// Update progress with error
			if db != nil {
				updates := map[string]interface{}{
					"status":        "error",
					"error_message": fmt.Sprintf("VSS snapshot mode failed: %v", testErr),
				}
				db.UpdateBackupProgress(runID, updates)
			}

			if svss != nil {
				svss.Cleanup()
			}
			return fmt.Errorf("VSS snapshot mode failed: cannot read files from snapshot path %q: %w. Check snapshot permissions or use FOLDERBACKUPTYPE: direct for direct backup mode", actualSrcPath, testErr)
		}

		log.Info().
			Int("test_files_found", testFilesFound).
			Int("test_files_readable", testFilesReadable).
			Str("snapshot_path", actualSrcPath).
			Msg("VSS snapshot read test passed - using snapshot exclusively")
	} else {
		log.Info().
			Str("using_direct_path", actualSrcPath).
			Msg("backup: using direct path (no snapshot)")
	}

	total, _ := utils.FolderSize(actualSrcPath)
	if total <= 0 {
		total = 1
	}

	// Update progress with total bytes
	if db != nil {
		updates := map[string]interface{}{
			"step_key":    "transferring",
			"bytes_total": total,
			"message":     fmt.Sprintf("Transferring files: %s", srcPath),
		}
		db.UpdateBackupProgress(runID, updates)
	}

	p := mpb.New(mpb.WithWidth(64))
	bar := p.AddBar(total,
		mpb.PrependDecorators(decor.CountersKibiByte("% .2f / % .2f")),
		mpb.AppendDecorators(decor.Percentage()),
	)

	var transferred int64
	var rsyncOutput string
	lastProgressUpdate := time.Now()

	// Progress callback that updates both UI and database
	progressCallback := func(cum int64) {
		if cum > transferred {
			transferred = cum
			bar.SetCurrent(cum)

			// Update database every 500ms to avoid too frequent writes
			if db != nil && time.Since(lastProgressUpdate) > 500*time.Millisecond {
				progressPct := int((cum * 100) / total)
				if progressPct > 100 {
					progressPct = 100
				}
				updates := map[string]interface{}{
					"bytes_done":   cum,
					"progress_pct": progressPct,
				}
				if err := db.UpdateBackupProgress(runID, updates); err != nil {
					log.Warn().Err(err).Msg("Failed to update backup progress")
				}
				lastProgressUpdate = time.Now()
			}
		}
	}

	var err error
	if cfg.BACKUP_METHOD() == "rsync" && linkDestBase != "" {

		err = transfer.UploadWithLinkDest(ctx, upl, actualSrcPath, dstBase, linkDestBase, progressCallback)

		if lout, ok := upl.(interface{ LastOutput() string }); ok {
			rsyncOutput = lout.LastOutput()
		}
	} else if ru, ok := upl.(interface {
		UploadTreeWithProgress(ctx context.Context, src, dstBase string, progress func(int64)) error
	}); ok {

		log.Info().
			Str("upload_source_path", actualSrcPath).
			Str("upload_destination", dstBase).
			Bool("using_snapshot", svss != nil).
			Msg("backup: starting file upload")

		err = ru.UploadTreeWithProgress(ctx, actualSrcPath, dstBase, progressCallback)

		if lout, ok := upl.(interface{ LastOutput() string }); ok {
			rsyncOutput = lout.LastOutput()
		}

		if cfg.BACKUP_METHOD() == "rsync" && transferred == 0 && utils.ParseTransferredBytes(rsyncOutput) == 0 {
			bar.SetCurrent(total)
			bar.SetTotal(total, true)
			log.Info().Msg("No changes detected – backup already up to date")
		} else {
			bar.SetCurrent(total)
			bar.SetTotal(total, true)
		}
		p.Wait()

		// Final progress update after transfer
		if db != nil {
			updates := map[string]interface{}{
				"bytes_done":   transferred,
				"progress_pct": 100,
				"step_key":     "completed",
				"message":      fmt.Sprintf("Transfer completed: %d bytes", transferred),
			}
			db.UpdateBackupProgress(runID, updates)
		}

		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {

				log.Warn().Msg("backup canceled by user")
				if svss != nil {
					if e := svss.Cleanup(); e != nil {
						log.Error().Err(e).Msg("snapshot cleanup failed after cancel")
					}
				}
				os.Exit(130)
			}

			if svss != nil {
				log.Error().
					Err(err).
					Str("snapshot_path", actualSrcPath).
					Str("original_path", srcPath).
					Int64("transferred_bytes", transferred).
					Msg("backup upload failed with snapshot - snapshot mode requires working snapshot")

				if svss != nil {
					svss.Cleanup()
				}

				// Update progress with error
				if db != nil {
					updates := map[string]interface{}{
						"status":        "error",
						"error_message": err.Error(),
						"bytes_done":    transferred,
					}
					db.UpdateBackupProgress(runID, updates)
				}

				fmt.Println(utils.StepFailMsg(err))

				return fmt.Errorf("snapshot mode backup failed: %w. Snapshot path %q is not accessible. Check VSS snapshot permissions or use FOLDERBACKUPTYPE: direct for direct backup mode", err, actualSrcPath)
			}

			log.Error().
				Err(err).
				Str("source_path", actualSrcPath).
				Str("original_path", srcPath).
				Int64("transferred_bytes", transferred).
				Msg("backup upload failed")

			// Update progress with error
			if db != nil {
				updates := map[string]interface{}{
					"status":        "error",
					"error_message": err.Error(),
					"bytes_done":    transferred,
				}
				db.UpdateBackupProgress(runID, updates)
			}

			fmt.Println(utils.StepFailMsg(err))

			return err
		}
	} else {
		return fmt.Errorf("uploader does not support stats output")
	}

	if svss != nil {
		if e := step.Run("cleanup disk shadow", func() error {
			return svss.Cleanup()
		}); e != nil {
			log.Error().Err(e).Msg("snapshot cleanup failed (post-success)")
		}
	}

	if transferred == 0 {

		utils.PrintFinalSummary(true, "No changes detected", 0, metaStartedAt)
	} else {

		log.Info().Int64("bytes", transferred).Msg("backup completed")
		utils.PrintFinalSummary(true, "", transferred, metaStartedAt)
	}

	if cfg.Retention() != "" && snapshotType == "snapshots" {
		if err := step.Run("apply retention policy", func() error {
			return storage.ApplyRetentionCleanup(ctx, projectName, snapshotType, remoteBasePath, debug)
		}); err != nil {
			log.Warn().Err(err).Msg("retention cleanup failed, but backup was successful")

		}
	}

	return nil
}

func runDatabaseBackup(backupSettings config.BackupSettingsRow, debug bool, step *utils.Stepper, forceFull bool) error {
	// Load DB config for app settings
	dbCfg, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load db config: %w", err)
	}

	// Get backup target if configured
	var backupTarget *config.BackupTargetRow
	if backupSettings.TargetID.Valid {
		for i := range dbCfg.BackupTargets {
			if dbCfg.BackupTargets[i].ID == int(backupSettings.TargetID.Int64) {
				backupTarget = &dbCfg.BackupTargets[i]
				break
			}
		}
	}

	// Create a merged config structure for compatibility
	cfg := &mergedConfig{
		backupSettings: backupSettings,
		appConfig:      dbCfg.AppConfig,
		backupTarget:   backupTarget,
		yamlData:       make(map[string]interface{}), // DB-only config, no YAML
	}

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		log.Warn().Msg("interrupt received: aborting now")
		cancel()
	}()

	// Open database connection for progress tracking
	db, err := storage.Open()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to open database for progress tracking, continuing without real-time updates")
		db = nil
	} else {
		defer db.Close()
	}

	backupPaths := utils.ParseBackupPaths(cfg.DATABASE_BACKUP_PATH())
	if len(backupPaths) == 0 {
		return fmt.Errorf("no backup paths specified in DATABASE_BACKUP_PATH")
	}

	log.Info().Int("path_count", len(backupPaths)).Str("type", "database").Msg("backup: processing multiple paths")

	// Generate run_id for this backup operation
	runID := storage.GenerateRunID()
	jobID := backupSettings.ID
	agentID := "null"
	if agentID == "" {
		agentID = "unknown"
	}

	// Initialize backup progress
	if db != nil {
		progress := storage.BackupProgress{
			RunID:        runID,
			JobID:        jobID,
			AgentID:      agentID,
			Status:       "running",
			StepKey:      "initializing",
			ProgressPct:  0,
			Message:      fmt.Sprintf("Starting database backup: %d paths", len(backupPaths)),
			StartedAt:    time.Now(),
			LastUpdateAt: time.Now(),
		}
		if err := db.InsertOrUpdateBackupProgress(progress); err != nil {
			log.Warn().Err(err).Msg("Failed to initialize backup progress tracking")
		}
	}

	var firstErr error
	for i, srcPath := range backupPaths {
		log.Info().Str("path", srcPath).Int("index", i+1).Int("total", len(backupPaths)).Str("type", "database").Msg("backup: starting path")

		// Update progress for current path
		if db != nil {
			progressPct := (i * 100) / len(backupPaths)
			updates := map[string]interface{}{
				"step_key":     "backing_up_path",
				"progress_pct": progressPct,
				"message":      fmt.Sprintf("Backing up path %d/%d: %s", i+1, len(backupPaths), srcPath),
			}
			if err := db.UpdateBackupProgress(runID, updates); err != nil {
				log.Warn().Err(err).Msg("Failed to update backup progress")
			}
		}

		if err := backupSinglePath(ctx, cfg, srcPath, db, step, debug, forceFull, i+1, len(backupPaths), "database", runID, jobID, agentID); err != nil {
			log.Error().Err(err).Str("path", srcPath).Str("type", "database").Msg("backup: path failed")
			if firstErr == nil {
				firstErr = err
			}

			// Update progress with error
			if db != nil {
				updates := map[string]interface{}{
					"status":        "error",
					"error_message": err.Error(),
				}
				db.UpdateBackupProgress(runID, updates)
			}

			continue
		}
		log.Info().Str("path", srcPath).Str("type", "database").Msg("backup: path completed successfully")
	}

	// Update final progress
	if db != nil {
		finishedAt := time.Now()
		updates := map[string]interface{}{
			"status":       "completed",
			"progress_pct": 100,
			"message":      "Database backup completed successfully",
			"finished_at":  finishedAt.Format("2006-01-02 15:04:05"),
		}
		if firstErr != nil {
			updates["status"] = "error"
			updates["error_message"] = firstErr.Error()
		}
		if err := db.UpdateBackupProgress(runID, updates); err != nil {
			log.Warn().Err(err).Msg("Failed to update final backup progress")
		}
	}

	if firstErr != nil {
		return fmt.Errorf("one or more database backup paths failed: %w", firstErr)
	}

	return nil
}

// getDiskSpaceInfo returns current disk total and available space as strings
func getDiskSpaceInfo() (total, available string) {
	// For now, return placeholder values. In a real implementation,
	// you would use syscall.Statfs or similar to get actual disk space
	return "100 GB", "50 GB"
}

func printAgentLandingPage(cfgData *config.ConfigData) {

	runID := time.Now().Format("20060102_150405_0000")

	platform := runtime.GOOS + "/" + runtime.GOARCH

	// Get current disk space information
	diskTotal, diskAvailable := getDiskSpaceInfo()
	_, _, diskFreePercent := utils.ParseDiskSpace(diskTotal, diskAvailable)

	var configFilePath string
	var basePathDisplay, logDirDisplay string
	if runtime.GOOS == "windows" {
		if cfgData.AppConfig.BasePath.Valid && cfgData.AppConfig.BasePath.String != "" {
			basePathDisplay = cfgData.AppConfig.BasePath.String
		} else {
			basePathDisplay = utils.GetDefaultBasePath()
		}
		configFilePath = filepath.Join(basePathDisplay, "config", "config.yaml")
		if cfgData.AppConfig.LogDir.Valid && cfgData.AppConfig.LogDir.String != "" {
			logDirDisplay = cfgData.AppConfig.LogDir.String
		} else {
			logDirDisplay = utils.GetDefaultLogDir(basePathDisplay)
		}
	} else {
		configFilePath = "/etc/backupsys/config.yaml"
		basePathDisplay = utils.GetDefaultBasePath()
		logDirDisplay = utils.GetDefaultLogDir("")
	}

	fmt.Printf("\n")
	fmt.Printf("backupsys Agent %s  (%s)  run=%s\n", AgentVersion, platform, runID)
	fmt.Printf("\n")
	var agentID, hostname string
	if len(cfgData.SystemInfo) > 0 {
		agentID = cfgData.SystemInfo[0].AgentUUID
		if cfgData.SystemInfo[0].Hostname.Valid {
			hostname = cfgData.SystemInfo[0].Hostname.String
		}
	}
	fmt.Printf("agent_id=%s  hostname=%s\n", agentID, hostname)
	fmt.Printf("\n")

	fmt.Printf("Config:  %s\n", configFilePath)
	fmt.Printf("\n")
	fmt.Printf("Paths:   base=%s   logs=%s\n", basePathDisplay, logDirDisplay)
	fmt.Printf("\n")

	fmt.Printf("\n")

	fmt.Printf("Schedules:\n")
	// Load config data for schedule info
	cfgData, err := config.LoadDBConfigData()
	if err == nil {
		schedules := getScheduleInfo(cfgData)
		for _, sched := range schedules {
			fmt.Printf("  %-20s  %-8s  next=%s\n", sched.Name, sched.Frequency, sched.NextRun)
		}
		if len(schedules) == 0 {
			fmt.Printf("  (no schedules configured)\n")
		}
	} else {
		fmt.Printf("  (unable to load schedule info)\n")
	}
	fmt.Printf("\n")

	warnings := getWarnings(diskFreePercent)
	for _, warning := range warnings {
		fmt.Printf("WARN: %s\n", warning)
	}
	if len(warnings) > 0 {
		fmt.Printf("\n")
	}

	fmt.Printf("Status: READY  (heartbeat=10s)\n")
	fmt.Printf("Press Ctrl+C to stop\n")
	fmt.Printf("\n")
}

type ScheduleInfo struct {
	Name      string
	Frequency string
	NextRun   string
}

func getScheduleInfo(cfgData *config.ConfigData) []ScheduleInfo {
	var schedules []ScheduleInfo
	now := time.Now()

	if len(cfgData.BackupSettings) == 0 {
		return schedules
	}
	backupSettings := cfgData.BackupSettings[0]

	if backupSettings.ProjectBackupPath.Valid && backupSettings.ProjectBackupPath.String != "" {
		schedule := "daily"
		if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
			schedule = backupSettings.Schedule.String
		}
		if schedule != "" && schedule != "manual" {
			nextRun := calculateNextRun(schedule, now)
			schedules = append(schedules, ScheduleInfo{
				Name:      "folders",
				Frequency: schedule,
				NextRun:   nextRun,
			})
		}
	}

	if backupSettings.DatabaseBackupPath.Valid && backupSettings.DatabaseBackupPath.String != "" {
		schedule := "daily"
		if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
			schedule = backupSettings.Schedule.String
		}
		if schedule != "" && schedule != "manual" {
			nextRun := calculateNextRun(schedule, now)
			schedules = append(schedules, ScheduleInfo{
				Name:      "db incremental",
				Frequency: schedule,
				NextRun:   nextRun,
			})
		}

		if backupSettings.DatabaseFullScheduleEnabled == 1 &&
			backupSettings.DatabaseFullSchedule.Valid &&
			backupSettings.DatabaseFullSchedule.String != "" &&
			backupSettings.DatabaseFullSchedule.String != "manual" {
			nextRun := calculateNextRun(backupSettings.DatabaseFullSchedule.String, now)
			schedules = append(schedules, ScheduleInfo{
				Name:      "db full",
				Frequency: backupSettings.DatabaseFullSchedule.String,
				NextRun:   nextRun,
			})
		}
	}

	return schedules
}

func calculateNextRun(schedule string, now time.Time) string {
	spec := scheduler.SpecFromKeyword(schedule)
	if spec == "" {
		return "manual"
	}

	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)
	sched, err := parser.Parse(spec)
	if err != nil {
		return "unknown"
	}

	nextRun := sched.Next(now)
	return nextRun.Format("2006-01-02 15:04")
}

func getWarnings(diskFreePercent int) []string {
	var warnings []string

	if diskFreePercent < 15 {
		warnings = append(warnings, fmt.Sprintf("low disk space (%d%% free). Backups may fail soon.", diskFreePercent))
	}

	return warnings
}

func RunAgent(debug bool) error {
	cfgData, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("load db config data: %w", err)
	}

	_, err = config.LoadAppConfig()
	if err != nil {
		return fmt.Errorf("load yaml config: %w", err)
	}

	Appconfig := cfgData.AppConfig
	backupSettingsList := cfgData.BackupSettings

	_, cleanupLogger, _, err := utils.SetupLogger(Appconfig.LogDir.String, debug)
	if err != nil {
		return fmt.Errorf("failed to setup logger: %v", err)
	}
	defer cleanupLogger()

	if db, err := storage.Open(); err != nil {
		log.Warn().Err(err).Msg("Failed to initialize database (non-fatal, database operations may be disabled)")
	} else {
		db.Close()
		log.Info().Str("db_path", storage.GetDBPath()).Msg("Database initialized successfully")
	}

	// ---- scheduling ----
	var schedulers []*cron.Cron

	if len(backupSettingsList) == 0 {
		log.Warn().Msg("No backup_settings row found in DB, skipping scheduling (manual mode)")
	} else {
		backupSettings := backupSettingsList[0]

		// =========================
		// PROJECT (FOLDER) BACKUP
		// =========================
		if backupSettings.ProjectBackupPath.Valid && backupSettings.ProjectBackupPath.String != "" {
			projectSchedule := "daily"
			if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
				projectSchedule = backupSettings.Schedule.String
			}

			folderBackupJob := func(jobCtx context.Context) error {
				step := utils.NewStepper()
				return runFolderBackup(backupSettings, debug, step, false)
			}

			if projectSchedule != "" && projectSchedule != "manual" {
				opts := scheduler.Options{
					Name:      "folder-backup",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(projectSchedule, folderBackupJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start folder backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Str("type", "folder").Msg("Folder backup scheduler started")
			} else {
				log.Info().Str("type", "folder").Msg("Folder backups running in manual mode")
			}

			// Project FULL schedule
			if backupSettings.ProjectFullScheduleEnabled == 1 &&
				backupSettings.ProjectFullSchedule.Valid &&
				backupSettings.ProjectFullSchedule.String != "" &&
				backupSettings.ProjectFullSchedule.String != "manual" {

				fullSchedule := backupSettings.ProjectFullSchedule.String

				projectFullJob := func(jobCtx context.Context) error {
					step := utils.NewStepper()
					return runFolderBackup(backupSettings, debug, step, true)
				}

				opts := scheduler.Options{
					Name:      "folder-backup-full",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(fullSchedule, projectFullJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start folder full backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Str("type", "folder").Str("backup_type", "full").Msg("Folder full backup scheduler started")
			}
		} else {
			log.Info().Msg("Project backups disabled (project_backup_path is empty)")
		}

		// =========================
		// DATABASE BACKUP
		// =========================
		if backupSettings.DatabaseBackupPath.Valid && backupSettings.DatabaseBackupPath.String != "" {
			databaseSchedule := "daily"
			if backupSettings.Schedule.Valid && backupSettings.Schedule.String != "" {
				databaseSchedule = backupSettings.Schedule.String
			}

			databaseBackupJob := func(jobCtx context.Context) error {
				step := utils.NewStepper()
				return runDatabaseBackup(backupSettings, debug, step, false)
			}

			if databaseSchedule != "" && databaseSchedule != "manual" {
				opts := scheduler.Options{
					Name:      "database-backup-incremental",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(databaseSchedule, databaseBackupJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start database incremental backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Str("type", "database").Str("backup_type", "incremental").Msg("Database incremental backup scheduler started")
			} else {
				log.Info().Str("type", "database").Msg("Database backups running in manual mode")
			}

			// Database FULL schedule
			if backupSettings.DatabaseFullScheduleEnabled == 1 &&
				backupSettings.DatabaseFullSchedule.Valid &&
				backupSettings.DatabaseFullSchedule.String != "" &&
				backupSettings.DatabaseFullSchedule.String != "manual" {

				fullSchedule := backupSettings.DatabaseFullSchedule.String

				databaseFullJob := func(jobCtx context.Context) error {
					step := utils.NewStepper()
					return runDatabaseBackup(backupSettings, debug, step, true)
				}

				opts := scheduler.Options{
					Name:      "database-backup-full",
					Timezone:  time.Local,
					NoOverlap: true,
					Debug:     debug,
				}

				var entryID cron.EntryID
				var cronScheduler *cron.Cron
				cronScheduler, entryID, err = scheduler.StartWithOptions(fullSchedule, databaseFullJob, opts)
				if err != nil {
					return fmt.Errorf("failed to start database full backup scheduler: %w", err)
				}

				schedulers = append(schedulers, cronScheduler)
				log.Info().Int64("entry_id", int64(entryID)).Str("type", "database").Str("backup_type", "full").Msg("Database full backup scheduler started")
			}
		} else {
			log.Info().Msg("Database backups disabled (database_backup_path is empty)")
		}
	}

	// ---- manual mode fallback ----
	if len(schedulers) == 0 {
		log.Info().Msg("No backup schedules configured, running in manual mode")
		step := utils.NewStepper()
		if err := RunBackup(debug, step, false); err != nil {
			return err
		}
		return nil
	}

	// ---- wait / shutdown ----
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	<-sigCh
	log.Info().Msg("Shutting down agent gracefully...")

	for _, sched := range schedulers {
		if sched != nil {
			stopCtx := sched.Stop()
			<-stopCtx.Done()
		}
	}

	fmt.Println("All schedulers stopped")
	fmt.Println("Agent stopped successfully")
	return nil
}
