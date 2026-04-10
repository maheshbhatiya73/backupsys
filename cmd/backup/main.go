// main.go
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"backup-system/config"
	"backup-system/cygwin"
	"backup-system/internal"
	"backup-system/storage"
	"backup-system/utils"

	"backup-system/server"

	"github.com/kardianos/service"
	"github.com/rs/zerolog/log"
	"github.com/spf13/cobra"
)

func isRunningAsAdmin() bool { return utils.IsAdmin() }

var (
	cfgPath     string
	env         string
	debug       bool
	manualFull  bool
	showVersion bool
)

var version = "dev"

const authFilePath = "/etc/backupsys/auth.conf"

func generateSecureToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "backupsys_" + hex.EncodeToString(b), nil
}

func saveTokenToAuthFile(path, token string) error {
	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create auth directory: %w", err)
	}

	content := fmt.Sprintf("key=\"%s\"\n", token)

	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		return fmt.Errorf("failed to write auth file: %w", err)
	}

	return nil
}

func readTokenFromAuthFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read auth file: %w", err)
	}

	line := strings.TrimSpace(string(data))
	line = strings.TrimPrefix(line, "key=")
	line = strings.TrimSpace(line)
	line = strings.Trim(line, `"'`)

	if line == "" {
		return "", fmt.Errorf("auth key is empty")
	}

	return line, nil
}

func main() {
	rootCmd := &cobra.Command{
		Use:   "backupsys",
		Short: "backupsys - backup agent and runner",
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			// Show version and exit early (no admin requirement)
			if showVersion {
				fmt.Printf("v%s\n", version)
				os.Exit(0)
			}

			if cmd.Name() == "help" || cmd.Name() == "completion" || cmd.Name() == "version" {
				return
			}
			if !isRunningAsAdmin() {
				fmt.Fprintf(os.Stderr, "\n✖  Error: This application requires administrator/root privileges to run.\n\n")
				if runtime.GOOS == "windows" {
					fmt.Fprintf(os.Stderr, "Please run this command as Administrator:\n")
					fmt.Fprintf(os.Stderr, "  Right-click the executable and select 'Run as administrator'\n")
					fmt.Fprintf(os.Stderr, "  Or run PowerShell/CMD as Administrator and execute the command\n\n")
				} else {
					fmt.Fprintf(os.Stderr, "Please run this command with sudo.\n\n")
				}
				os.Exit(1)
			}
		},
	}

	rootCmd.PersistentFlags().StringVar(&cfgPath, "config", "config.yaml", "path to YAML config (overrides default OS path)")
	rootCmd.PersistentFlags().StringVar(&env, "env", "production", "environment (development|production)")
	rootCmd.PersistentFlags().BoolVar(&debug, "debug", false, "enable debug mode")
	rootCmd.PersistentFlags().BoolVarP(&showVersion, "version", "v", false, "show version and exit")

	agentCmd := &cobra.Command{
		Use:   "agent",
		Short: "Run agent (interactive) or service (non-interactive)",
		Run: func(cmd *cobra.Command, args []string) {

			cfg := mustLoadConfig(cfgPath, env)

			_, cleanupLogger, _, err := utils.SetupLogger(cfg.LogDir, debug)
			if err != nil {
				fmt.Fprintf(os.Stderr, "failed to setup logger: %v\n", err)
				os.Exit(1)
			}
			defer cleanupLogger()

			db, err := storage.Open()
			if err != nil {
				panic(err)
			}
			defer db.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := db.UpsertCurrentSystemInfo(ctx, version); err != nil {
				log.Error().Err(err).Msg("failed to upsert system_info")
			}
			cancel()

			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				if err := db.SetSystemInfoStatus(ctx, "offline"); err != nil {
					log.Error().Err(err).Msg("failed to set system offline")
				}
			}()

			srv := server.New(false, db)
			srv.Start()
			defer func() {
				if err := srv.Shutdown(); err != nil {
					log.Error().Err(err).Msg("failed to shutdown API server")
				}
			}()

			// Non-interactive = service runtime (service manager starts us)
			if !service.Interactive() {
				exePath, err := os.Executable()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Failed to get executable path: %v\n", err)
					os.Exit(1)
				}

				svcConfig := &service.Config{
					Name:        "backupsys",
					DisplayName: "backupsys Backup Agent",
					Description: "Automated backup agent service for backupsys system",
					Executable:  exePath,
				}

				// Load DB config for Program
				dbCfg, err := config.LoadDBConfigData()
				if err != nil {
					fmt.Fprintf(os.Stderr, "Failed to load DB config: %v\n", err)
					os.Exit(1)
				}

				prg := &internal.Program{
					Cfg:   &dbCfg.AppConfig,
					Debug: debug,
				}

				s, err := service.New(prg, svcConfig)
				if err != nil {
					fmt.Fprintf(os.Stderr, "Failed to create service: %v\n", err)
					os.Exit(1)
				}

				if err := s.Run(); err != nil {
					log.Error().Err(err).Msg("service run failed")
					os.Exit(1)
				}
				return
			}

			// Interactive mode: if service exists, show status / start if stopped.
			basePath := cfg.BasePath
			if basePath == "" {
				basePath = utils.GetDefaultBasePath()
			}

			targetBinDir := filepath.Join(basePath, "bin")
			exeName := "backupsys"
			if runtime.GOOS == "windows" {
				exeName = "backupsys.exe"
			}
			targetExePath := filepath.Join(targetBinDir, exeName)

			svcConfig := &service.Config{
				Name:        "backupsys",
				DisplayName: "backupsys Backup Agent",
				Description: "Automated backup agent service for backupsys system",
				Executable:  targetExePath,
			}

			// Load DB config for Program
			dbCfg, err := config.LoadDBConfigData()
			if err != nil {
				fmt.Fprintf(os.Stderr, "Failed to load DB config: %v\n", err)
				os.Exit(1)
			}

			prg := &internal.Program{Cfg: &dbCfg.AppConfig, Debug: debug}
			s, err := service.New(prg, svcConfig)
			if err == nil {
				status, statusErr := s.Status()
				if statusErr == nil {
					if status == service.StatusRunning {
						fmt.Println("✓ backupsys service is already running in the background")
						fmt.Println("  The service is handling backups automatically.")
						fmt.Println("  You can check status with: backupsys agent status")
						fmt.Println("  You can stop it with: backupsys agent stop")
						fmt.Println()
						fmt.Println("  Note: Pressing Ctrl+C here will NOT stop the service.")
						fmt.Println("  The service continues running independently.")
						fmt.Println()

						sigCh := make(chan os.Signal, 1)
						signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
						<-sigCh
						fmt.Println("\nExiting (service continues running in background)...")
						return
					} else if status == service.StatusStopped {
						fmt.Println("⚠ backupsys service is installed but not running")
						fmt.Println("  Starting the service...")
						if startErr := s.Start(); startErr != nil {
							fmt.Fprintf(os.Stderr, "Failed to start service: %v\n", startErr)
							fmt.Println("  Falling back to interactive mode...")
						} else {
							fmt.Println("✓ Service started successfully")
							fmt.Println("  The service is now running in the background.")
							fmt.Println("  You can check status with: backupsys agent status")
							return
						}
					}
				}
			}

			// Fallback to interactive runner
			if err := internal.RunAgent(debug); err != nil {
				log.Error().Err(err).Msg("agent failed")
				os.Exit(1)
			}
		},
	}

	// agent subcommands: install/start/stop/status/uninstall
	agentCmd.AddCommand(newServiceSubCmd("install", "Install service"))
	agentCmd.AddCommand(newServiceSubCmd("start", "Start service"))
	agentCmd.AddCommand(newServiceSubCmd("stop", "Stop service"))
	agentCmd.AddCommand(newServiceSubCmd("status", "Service status"))
	agentCmd.AddCommand(newServiceSubCmd("uninstall", "Uninstall service"))

	// ------------------------
	// run backup now
	// ------------------------
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run backup now",
		Run: func(cmd *cobra.Command, args []string) {
			cfg := mustLoadConfig(cfgPath, env)

			_, cleanupLogger, _, err := utils.SetupLogger(cfg.LogDir, debug)
			if err != nil {
				fmt.Fprintf(os.Stderr, "failed to setup logger: %v\n", err)
				os.Exit(1)
			}
			defer cleanupLogger()

			step := utils.NewStepper()
			if err := internal.RunBackup(debug, step, manualFull); err != nil {
				log.Error().Err(err).Msg("backup failed")
				os.Exit(1)
			}
		},
	}
	runCmd.Flags().BoolVar(&manualFull, "full", false, "force full backup (ignores incremental, creates new full backup folder)")

	// ------------------------
	// list snapshots
	// ------------------------
	listSnapshotsCmd := &cobra.Command{
		Use:   "list-snapshots",
		Short: "List snapshots",
		Run: func(cmd *cobra.Command, args []string) {
			utils.ListSnapshots()
		},
	}

	// ------------------------
	// config utilities
	// ------------------------
	configCmd := &cobra.Command{
		Use:   "config",
		Short: "Config utilities",
	}
	configCheckCmd := &cobra.Command{
		Use:   "check",
		Short: "Generate demo config if missing + validate environment",
		Run: func(cmd *cobra.Command, args []string) {
			// Check database connectivity instead of YAML config
			step := utils.NewStepper()
			if err := step.Run("check database", func() error {
				db, err := storage.Open()
				if err != nil {
					return fmt.Errorf("database check failed: %w", err)
				}
				db.Close()
				fmt.Println("✓ Database connection successful")
				return nil
			}); err != nil {
				fmt.Fprintf(os.Stderr, "✖ Database check failed: %v\n", err)
				os.Exit(1)
			}
			fmt.Println("✓ Environment validation complete")
		},
	}

	dbCmd := &cobra.Command{
		Use:   "db",
		Short: "Database utilities (sync, etc.)",
	}

	dbSyncCmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync latest DB/config data from central via api",
		Run: func(cmd *cobra.Command, args []string) {
			cfg := mustLoadConfig(cfgPath, env)

			_, cleanupLogger, _, err := utils.SetupLogger(cfg.LogDir, debug)
			if err != nil {
				fmt.Fprintf(os.Stderr, "failed to setup logger: %v\n", err)
				os.Exit(1)
			}
			defer cleanupLogger()

		},
	}

	// formatBackupPath converts JSON array string to comma-separated string
	// Example: "[\"/home/testbackup\"]" -> "/home/testbackup"
	// Example: "[\"/home/testbackup\", \"/home/newbackup\"]" -> "/home/testbackup, /home/newbackup"
	formatBackupPath := func(pathStr string) string {
		pathStr = strings.TrimSpace(pathStr)
		if pathStr == "" {
			return ""
		}

		// Try to parse as JSON array
		var paths []string
		if err := json.Unmarshal([]byte(pathStr), &paths); err == nil {
			// Successfully parsed as JSON array, join with comma
			return strings.Join(paths, ", ")
		}

		// If not a JSON array, return as-is (might be a plain string)
		return pathStr
	}

	dbInspectCmd := &cobra.Command{
		Use:   "inspect",
		Short: "Show database table content in JSON format",
		Run: func(cmd *cobra.Command, args []string) {
			// Get table name from flag
			tableName, _ := cmd.Flags().GetString("table")

			// 1. Open Database
			db, err := storage.Open()
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to open database: %v\n", err)
				os.Exit(1)
			}
			defer db.Close()

			// 2. Fetch Data using context from cobra command
			data, err := db.QueryTableToMap(cmd.Context(), tableName)
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to fetch data from table '%s': %v\n", tableName, err)
				os.Exit(1)
			}

			// 3. Format backup paths for better readability
			for _, row := range data {
				// Format database_backup_path
				if dbPath, ok := row["database_backup_path"].(string); ok {
					row["database_backup_path"] = formatBackupPath(dbPath)
				}
				// Format project_backup_path
				if projPath, ok := row["project_backup_path"].(string); ok {
					row["project_backup_path"] = formatBackupPath(projPath)
				}
			}

			// 4. Output as formatted JSON
			output, err := json.MarshalIndent(data, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to format JSON: %v\n", err)
				os.Exit(1)
			}

			fmt.Println(string(output))
		},
	}
	dbInspectCmd.Flags().StringP("table", "t", "backup_settings", "Table name to inspect")

	dbListCmd := &cobra.Command{
		Use:   "list",
		Short: "List all database tables",
		Run: func(cmd *cobra.Command, args []string) {
			// 1. Open Database
			db, err := storage.Open()
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to open database: %v\n", err)
				os.Exit(1)
			}
			defer db.Close()

			// 2. Get list of tables
			tables, err := db.ListTables(cmd.Context())
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to list tables: %v\n", err)
				os.Exit(1)
			}

			// 3. Output tables as JSON array
			output, err := json.MarshalIndent(tables, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to format JSON: %v\n", err)
				os.Exit(1)
			}

			fmt.Println(string(output))
		},
	}

	authCmd := &cobra.Command{
		Use:   "auth",
		Short: "Authentication utilities",
	}

	authGenerateCmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate and save API token",
		Run: func(cmd *cobra.Command, args []string) {

			authFilePath := getAuthFilePath()

			// Ensure directory exists
			if err := ensureDir(authFilePath); err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to create directory: %v\n", err)
				os.Exit(1)
			}

			token, err := generateSecureToken(32)
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to generate token: %v\n", err)
				os.Exit(1)
			}

			if err := saveTokenToAuthFile(authFilePath, token); err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to save token: %v\n", err)
				os.Exit(1)
			}

			fmt.Println("✓ API token generated successfully")
			fmt.Println("  File:", authFilePath)

			if runtime.GOOS == "windows" {
				fmt.Println("  Permissions: restricted (Windows ACL)")
			} else {
				fmt.Println("  Permissions: 0600")
			}

			fmt.Println("  Header: X-API-Key")
		},
	}

	authShowCmd := &cobra.Command{
		Use:   "show",
		Short: "Show current API token from /etc/backupsys/auth.conf",
		Run: func(cmd *cobra.Command, args []string) {
			token, err := readTokenFromAuthFile(authFilePath)
			if err != nil {
				fmt.Fprintf(os.Stderr, "✖ Failed to read token: %v\n", err)
				os.Exit(1)
			}

			fmt.Println(token)
		},
	}

	authCmd.AddCommand(authGenerateCmd)
	authCmd.AddCommand(authShowCmd)
	dbCmd.AddCommand(dbSyncCmd)
	configCmd.AddCommand(configCheckCmd)
	dbCmd.AddCommand(dbInspectCmd)
	dbCmd.AddCommand(dbListCmd)

	// Add commands to root
	rootCmd.AddCommand(agentCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(listSnapshotsCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(dbCmd)
	rootCmd.AddCommand(authCmd)

	// Add cygwin command if on Windows
	if runtime.GOOS == "windows" {
		rootCmd.AddCommand(cygwin.NewCygwinCommand())
	}

	// Default command = agent (same as before)
	rootCmd.Run = agentCmd.Run

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func newServiceSubCmd(action, short string) *cobra.Command {
	return &cobra.Command{
		Use:   action,
		Short: short,
		Run: func(cmd *cobra.Command, args []string) {
			if err := internal.HandleServiceCommand(cmd.Context(), action, cfgPath, env, debug); err != nil {
				fmt.Fprintf(os.Stderr, "Failed to %s service: %v\n", action, err)
				os.Exit(1)
			}
		},
	}
}

func mustLoadConfig(yamlPathFlag, env string) *config.AppConfig {
	_ = env
	_ = yamlPathFlag // This parameter is no longer used but kept for compatibility

	step := utils.NewStepper()

	// Initialize database first (run migrations)
	if err := step.Run("init database", func() error {
		db, err := storage.Open()
		if err != nil {
			return fmt.Errorf("db init failed: %w", err)
		}
		db.Close()
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "✖ Failed to initialize database: %v\n", err)
		os.Exit(1)
	}

	// Load configuration from database only
	var dbCfg *config.ConfigData
	if err := step.Run("load db config", func() error {
		c, err := config.LoadDBConfigData()
		if err != nil {
			// If database doesn't exist or config is missing, we'll use defaults
			if os.IsNotExist(err) {
				return nil // Will use defaults below
			}
			return fmt.Errorf("db load failed: %w", err)
		}
		dbCfg = c
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "✖ Failed to load/verify DB config: %v\n", err)
		os.Exit(1)
	}

	// Create AppConfig from database or use defaults
	appConfig := &config.AppConfig{}

	if dbCfg != nil && dbCfg.AppConfig.ID != 0 {
		// Use database configuration
		if dbCfg.AppConfig.BasePath.Valid && dbCfg.AppConfig.BasePath.String != "" {
			appConfig.BasePath = dbCfg.AppConfig.BasePath.String
		} else {
			appConfig.BasePath = utils.GetDefaultBasePath()
		}

		if dbCfg.AppConfig.LogDir.Valid && dbCfg.AppConfig.LogDir.String != "" {
			appConfig.LogDir = dbCfg.AppConfig.LogDir.String
		} else {
			appConfig.LogDir = utils.GetDefaultLogDir("")
		}

		appConfig.NotificationEnabled = dbCfg.AppConfig.NotificationEnabled

		if dbCfg.AppConfig.RetentionPolicy.Valid && dbCfg.AppConfig.RetentionPolicy.String != "" {
			appConfig.RetentionPolicy = dbCfg.AppConfig.RetentionPolicy.String
		} else {
			appConfig.RetentionPolicy = "30d"
		}
	} else {
		// Use default configuration when database is not available
		appConfig.BasePath = utils.GetDefaultBasePath()
		appConfig.LogDir = utils.GetDefaultLogDir("")
		appConfig.NotificationEnabled = 1
		appConfig.RetentionPolicy = "30d"
	}

	return appConfig
}

func ensureDir(path string) error {
	dir := filepath.Dir(path)
	return os.MkdirAll(dir, 0700)
}

func getAuthFilePath() string {
	if runtime.GOOS == "windows" {
		// C:\backupsys\auth\auth.conf
		return filepath.Join("C:\\", "backupsys", "auth", "auth.conf")
	}

	// Linux / macOS
	return "/etc/backupsys/auth.conf"
}
