package config

import (
	"database/sql"
	"fmt"
	"os"
	"runtime"

	_ "modernc.org/sqlite"
)

func getDBPath() string {
	if runtime.GOOS == "windows" {
		return "C:\\backupsys\\db\\backupsys.sqlite"
	}
	return "/var/lib/backupsys/backupsys.db"
}

type AppConfigRow struct {
	ID                  int
	BasePath            sql.NullString
	LogDir              sql.NullString
	NotificationEnabled int
	RetentionPolicy     sql.NullString
	CreatedAt           sql.NullString
	UpdatedAt           sql.NullString
}

type systemInfoRow struct {
	ID           int
	AgentUUID    string
	Hostname     sql.NullString
	IPLast       sql.NullString
	OSType       sql.NullString
	OSVersion    sql.NullString
	Arch         sql.NullString
	AgentVersion sql.NullString
	Status       sql.NullString
	LastSeenAt   sql.NullString
	CreatedAt    sql.NullString
}

type BackupTargetRow struct {
	ID          int
	Name        string
	Host        sql.NullString
	Port        sql.NullInt64
	Username    sql.NullString
	PasswordEnc sql.NullString
	TargetPath  sql.NullString
	CreatedAt   sql.NullString
	UpdatedAt   sql.NullString
}

type BackupSettingsRow struct {
	ID int

	ProjectBackupType          string
	ProjectBackupPath          sql.NullString
	ProjectFullScheduleEnabled int
	ProjectFullSchedule        sql.NullString

	DatabaseBackupType          string
	DatabaseBackupPath          sql.NullString
	DatabaseFullScheduleEnabled int
	DatabaseFullSchedule        sql.NullString

	BackupMethod sql.NullString
	Schedule     sql.NullString
	TargetID     sql.NullInt64

	CreatedAt sql.NullString
	UpdatedAt sql.NullString
}

type ConfigData struct {
	AppConfig      AppConfigRow
	SystemInfo     []systemInfoRow
	BackupTargets  []BackupTargetRow
	BackupSettings []BackupSettingsRow
}

func nullString(s sql.NullString) string {
	if s.Valid {
		return s.String
	}
	return "<NULL>"
}
func nullInt64(i sql.NullInt64) string {
	if i.Valid {
		return fmt.Sprintf("%d", i.Int64)
	}
	return "<NULL>"
}

func LoadDBConfigData() (*ConfigData, error) {
	dbFile := getDBPath()
	if _, err := os.Stat(dbFile); os.IsNotExist(err) {
		return nil, fmt.Errorf("database does not exist: %s", dbFile)
	}

	// Build DSN with pragmas (same as storage/db.go)
	dsn := dbFile + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	defer db.Close()

	cfg := &ConfigData{}

	// === app_config ===
	row := db.QueryRow(`SELECT id,base_path,log_dir,notification_enabled,
	                       retention_policy,created_at,updated_at
	                    FROM app_config LIMIT 1`)
	var ac AppConfigRow
	_ = row.Scan(&ac.ID, &ac.BasePath, &ac.LogDir, &ac.NotificationEnabled,
		&ac.RetentionPolicy, &ac.CreatedAt, &ac.UpdatedAt)
	cfg.AppConfig = ac

	// === system_info ===
	sysRows, err := db.Query(`SELECT id,agent_uuid,hostname,ip_last,
	                              os_type,os_version,arch,agent_version,
	                              status,last_seen_at,created_at
	                       FROM system_info`)
	if err != nil {
		return nil, fmt.Errorf("query system_info: %w", err)
	}
	defer sysRows.Close()
	for sysRows.Next() {
		var si systemInfoRow
		_ = sysRows.Scan(&si.ID, &si.AgentUUID, &si.Hostname, &si.IPLast,
			&si.OSType, &si.OSVersion, &si.Arch, &si.AgentVersion, &si.Status,
			&si.LastSeenAt, &si.CreatedAt)
		cfg.SystemInfo = append(cfg.SystemInfo, si)
	}

	// === backup_target ===
	targetRows, err := db.Query(`SELECT id,name,host,port,username,password_enc,
	                             target_path,created_at,updated_at
	                      FROM backup_target`)
	if err != nil {
		return nil, fmt.Errorf("query backup_target: %w", err)
	}
	defer targetRows.Close()
	for targetRows.Next() {
		var bt BackupTargetRow
		_ = targetRows.Scan(&bt.ID, &bt.Name, &bt.Host, &bt.Port, &bt.Username,
			&bt.PasswordEnc, &bt.TargetPath, &bt.CreatedAt, &bt.UpdatedAt)
		cfg.BackupTargets = append(cfg.BackupTargets, bt)
	}

	// === backup_settings ===
	settingsRows, err := db.Query(`SELECT
  id,
  project_backup_type, project_backup_path,
  project_full_schedule_enabled, project_full_schedule,
  database_backup_type, database_backup_path,
  database_full_schedule_enabled, database_full_schedule,
  backup_method, schedule, target_id,
  created_at, updated_at
FROM backup_settings
ORDER BY id DESC
LIMIT 1`)
	if err != nil {
		return nil, fmt.Errorf("query backup_settings: %w", err)
	}
	defer settingsRows.Close()
	for settingsRows.Next() {
		var bs BackupSettingsRow
		_ = settingsRows.Scan(
			&bs.ID,
			&bs.ProjectBackupType, &bs.ProjectBackupPath,
			&bs.ProjectFullScheduleEnabled, &bs.ProjectFullSchedule,
			&bs.DatabaseBackupType, &bs.DatabaseBackupPath,
			&bs.DatabaseFullScheduleEnabled, &bs.DatabaseFullSchedule,
			&bs.BackupMethod, &bs.Schedule, &bs.TargetID,
			&bs.CreatedAt, &bs.UpdatedAt,
		)
		cfg.BackupSettings = append(cfg.BackupSettings, bs)
	}

	return cfg, nil
}

// AppConfig represents the YAML configuration structure
type AppConfig struct {
	BasePath            string `yaml:"base_path"`
	LogDir              string `yaml:"log_dir"`
	NotificationEnabled int    `yaml:"notification_enabled"`
	RetentionPolicy     string `yaml:"retention_policy"`
}

// LoadAppConfig loads the AppConfig from the hardcoded database path
// This replaces the YAML config loading with database-only configuration
func LoadAppConfig() (*AppConfig, error) {
	// Load configuration from database
	cfgData, err := LoadDBConfigData()
	if err != nil {
		// If database doesn't exist or config is missing, return defaults
		if os.IsNotExist(err) {
			return getDefaultAppConfig(), nil
		}
		return nil, fmt.Errorf("load db config: %w", err)
	}

	// Convert database config to AppConfig
	appConfig := &AppConfig{}

	if cfgData.AppConfig.BasePath.Valid && cfgData.AppConfig.BasePath.String != "" {
		appConfig.BasePath = cfgData.AppConfig.BasePath.String
	} else {
		appConfig.BasePath = "/var/lib/backupsys"
	}

	if cfgData.AppConfig.LogDir.Valid && cfgData.AppConfig.LogDir.String != "" {
		appConfig.LogDir = cfgData.AppConfig.LogDir.String
	} else {
		appConfig.LogDir = "/var/log/backupsys"
	}

	appConfig.NotificationEnabled = cfgData.AppConfig.NotificationEnabled

	if cfgData.AppConfig.RetentionPolicy.Valid && cfgData.AppConfig.RetentionPolicy.String != "" {
		appConfig.RetentionPolicy = cfgData.AppConfig.RetentionPolicy.String
	} else {
		appConfig.RetentionPolicy = "30d"
	}

	return appConfig, nil
}

// getDefaultAppConfig returns default configuration when database is not available
func getDefaultAppConfig() *AppConfig {
	return &AppConfig{
		BasePath:            "/var/lib/backupsys",
		LogDir:              "/var/log/backupsys",
		NotificationEnabled: 1,
		RetentionPolicy:     "30d",
	}
}
