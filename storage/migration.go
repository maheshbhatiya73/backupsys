package storage

import (
	"database/sql"
	"runtime"
	"strings"
)

// migrate runs all database migrations
func migrate(db *sql.DB) error {
	if err := createSystemInfoTable(db); err != nil {
		return err
	}
	if err := createAppConfigTable(db); err != nil {
		return err
	}
	if err := createBackupTargetTable(db); err != nil {
		return err
	}
	if err := createBackupSettingsTable(db); err != nil {
		return err
	}
	if err := createBackupProgressTable(db); err != nil {
		return err
	}
	// Seed initial data
	if err := seedInitialData(db); err != nil {
		return err
	}
	return nil
}

func createSystemInfoTable(db *sql.DB) error {
	// Create table if it doesn't exist
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS system_info(
  id            INTEGER PRIMARY KEY,
  agent_uuid    TEXT UNIQUE NOT NULL,
  hostname      TEXT,
  ip_last       TEXT,
  os_type       TEXT,
  os_version    TEXT,
  arch          TEXT,
  agent_version TEXT,
  status        TEXT DEFAULT 'offline',
  last_seen_at  TEXT,
  created_at    TEXT DEFAULT (datetime('now')),
  total_ram_gb  REAL DEFAULT 0,
  used_ram_gb   REAL DEFAULT 0,
  free_ram_gb   REAL DEFAULT 0,
  cpu_cores     INTEGER DEFAULT 0,
  cpu_model     TEXT,
  total_disk_gb REAL DEFAULT 0,
  used_disk_gb  REAL DEFAULT 0,
  free_disk_gb  REAL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_system_info_agent_uuid ON system_info(agent_uuid);
CREATE INDEX IF NOT EXISTS idx_system_info_status      ON system_info(status);
CREATE INDEX IF NOT EXISTS idx_system_info_last_seen   ON system_info(last_seen_at);
`)
	if err != nil {
		return err
	}

	// Add missing columns to existing tables (safe migration)
	columns := []struct {
		name string
		def  string
	}{
		{"total_ram_gb", "REAL DEFAULT 0"},
		{"used_ram_gb", "REAL DEFAULT 0"},
		{"free_ram_gb", "REAL DEFAULT 0"},
		{"cpu_cores", "INTEGER DEFAULT 0"},
		{"cpu_model", "TEXT"},
		{"total_disk_gb", "REAL DEFAULT 0"},
		{"used_disk_gb", "REAL DEFAULT 0"},
		{"free_disk_gb", "REAL DEFAULT 0"},
	}

	for _, col := range columns {
		_, err = db.Exec(`ALTER TABLE system_info ADD COLUMN ` + col.name + ` ` + col.def + `;`)
		if err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}

	return nil
}

func createAppConfigTable(db *sql.DB) error {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS app_config (
  id                   INTEGER PRIMARY KEY CHECK (id = 1),
  base_path            TEXT,
  log_dir              TEXT,
  notification_enabled INTEGER NOT NULL DEFAULT 0,
  retention_policy     TEXT DEFAULT '7d:4w:12m',
  created_at           TEXT DEFAULT (datetime('now')),
  updated_at           TEXT
);
`)
	if err != nil {
		return err
	}

	return insertDefaultAppConfig(db)
}

func insertDefaultAppConfig(db *sql.DB) error {
	var basePath, logDir string

	switch runtime.GOOS {
	case "windows":
		basePath = `C:\backupsys`
		logDir = `C:\backupsys\logs`
	case "linux":
		basePath = `/etc/backupsys`
		logDir = `/var/log/backupsys`
	default:
		basePath = `/opt/backupsys`
		logDir = `/var/log/backupsys`
	}

	_, err := db.Exec(`
INSERT INTO app_config (
	id, base_path, log_dir, created_at
) VALUES (
	1, ?, ?, datetime('now')
)
ON CONFLICT(id) DO NOTHING;
`, basePath, logDir)

	return err
}

func createBackupTargetTable(db *sql.DB) error {
	// 1. Create table if missing
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS backup_target (
  id                INTEGER PRIMARY KEY CHECK (id = 1),
  name              TEXT NOT NULL,
  host              TEXT,
  port              INTEGER,
  username          TEXT,
  password_enc      TEXT,
  target_path       TEXT,
  created_at        TEXT DEFAULT (datetime('now')),
  updated_at        TEXT
);
`)
	if err != nil {
		return err
	}

	// 2. Add os_type column if missing (SAFE migration)
	_, err = db.Exec(`ALTER TABLE backup_target ADD COLUMN os_type TEXT;`)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}

	// 3. Index
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_backup_target_name ON backup_target(name);`)
	return err
}

func createBackupProgressTable(db *sql.DB) error {
	// 1) Create base table (includes current_server_id for fresh DBs)
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS backup_progress (
  run_id            TEXT PRIMARY KEY,
  job_id            INTEGER NOT NULL,
  agent_id          TEXT NOT NULL,

  current_server_id TEXT,
  status            TEXT NOT NULL,
  step_key          TEXT,
  progress_pct      INTEGER NOT NULL DEFAULT 0,
  message           TEXT,

  bytes_total       INTEGER DEFAULT 0,
  bytes_done        INTEGER DEFAULT 0,
  files_total       INTEGER DEFAULT 0,
  files_done        INTEGER DEFAULT 0,

  error_message     TEXT,
  started_at        TEXT DEFAULT (datetime('now')),
  finished_at       TEXT,
  last_update_at    TEXT DEFAULT (datetime('now'))
);
`)
	if err != nil {
		return err
	}

	// 2) Safe migration for existing DBs (if table existed without current_server_id)
	_, err = db.Exec(`ALTER TABLE backup_progress ADD COLUMN current_server_id TEXT;`)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return err
	}

	// 3) Indexes
	_, err = db.Exec(`
CREATE INDEX IF NOT EXISTS idx_backup_progress_agent ON backup_progress(agent_id);
CREATE INDEX IF NOT EXISTS idx_backup_progress_job   ON backup_progress(job_id);
CREATE INDEX IF NOT EXISTS idx_backup_progress_srv   ON backup_progress(current_server_id);
CREATE INDEX IF NOT EXISTS idx_backup_progress_stat  ON backup_progress(status);
CREATE INDEX IF NOT EXISTS idx_backup_progress_upd   ON backup_progress(last_update_at);
`)
	return err
}

// createBackupSettingsTable creates the backup_settings table for backup settings per entity
func createBackupSettingsTable(db *sql.DB) error {
	// 1) Create table if missing
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS backup_settings (
  id                              INTEGER PRIMARY KEY AUTOINCREMENT,

  project_backup_type             TEXT NOT NULL,
  project_backup_path             TEXT,
  project_full_schedule_enabled   INTEGER NOT NULL DEFAULT 0,
  project_full_schedule           TEXT,

  database_backup_type            TEXT NOT NULL,
  database_backup_path            TEXT,
  database_full_schedule_enabled  INTEGER NOT NULL DEFAULT 0,
  database_full_schedule          TEXT,

  backup_method                   TEXT,
  schedule                        TEXT,
  is_active                       INTEGER DEFAULT 0,
  target_id                       INTEGER,

  created_at                      TEXT DEFAULT (datetime('now')),
  updated_at                      TEXT,

  FOREIGN KEY(target_id) REFERENCES backup_target(id)
);
`)
	if err != nil {
		return err
	}

	// 2) Safe migration for existing DBs
	_, _ = db.Exec(`ALTER TABLE backup_settings ADD COLUMN is_active INTEGER DEFAULT 0;`)

	// 3) Index
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_backup_settings_target ON backup_settings(target_id);`)
	return err
}

// seedInitialData inserts initial/default data into tables
func seedInitialData(db *sql.DB) error {
	// Seed app_config if it doesn't exist
	var count int
	err := db.QueryRow("SELECT COUNT(*) FROM app_config WHERE id = 1").Scan(&count)
	if err != nil {
		return err
	}

	if count == 0 {
		// Determine default paths based on OS
		var basePath, logDir string
		if runtime.GOOS == "windows" {
			basePath = `C:\backupsys`
			logDir = `C:\backupsys\logs`
		} else {
			// Linux/Unix defaults
			basePath = "/opt/backupsys"
			logDir = "/var/log/backupsys"
		}

		_, err := db.Exec(`
			INSERT INTO app_config (
				id,
				base_path,
				log_dir,
				notification_enabled,
				retention_policy,
				created_at
			) VALUES (?, ?, ?, ?, ?, datetime('now'))`,
			1,
			basePath,
			logDir,
			0,
			"7d:4w:12m",
		)
		if err != nil {
			return err
		}
	}

	// Seed backup_target if none exist
	var targetCount int
	err = db.QueryRow("SELECT COUNT(*) FROM backup_target").Scan(&targetCount)
	if err != nil {
		return err
	}

	var targetID int64 = 0
	if targetCount == 0 {
		// Determine default target path based on OS
		var targetPath string
		if runtime.GOOS == "windows" {
			targetPath = `C:\backupsys\backups`
		} else {
			targetPath = "/opt/backupsys/backups"
		}

		result, err := db.Exec(`
			INSERT INTO backup_target (
				name,
				host,
				port,
				username,
				password_enc,
				target_path,
				created_at
			) VALUES (?, ?, ?, ?, ?, ?, datetime('now'))`,
			"local",
			nil, // host
			nil, // port
			nil, // username
			nil, // password_enc
			targetPath,
		)
		if err != nil {
			return err
		}
		targetID, _ = result.LastInsertId()
	} else {
		// Get the first target ID
		err = db.QueryRow("SELECT id FROM backup_target LIMIT 1").Scan(&targetID)
		if err != nil {
			return err
		}
	}

	// Seed backup_settings if none exist
	var settingsCount int
	err = db.QueryRow("SELECT COUNT(*) FROM backup_settings").Scan(&settingsCount)
	if err != nil {
		return err
	}

	if settingsCount == 0 {
		// Determine default paths based on OS
		var projectPath, dbPath string
		if runtime.GOOS == "windows" {
			projectPath = `C:\projects`
			dbPath = `C:\db_backups`
		} else {
			projectPath = "/var/www"
			dbPath = "/var/db_backups"
		}

		_, err := db.Exec(`
			INSERT INTO backup_settings (
				project_backup_type,
				project_backup_path,
				project_full_schedule_enabled,
				project_full_schedule,
				database_backup_type,
				database_backup_path,
				database_full_schedule_enabled,
				database_full_schedule,
				backup_method,
				schedule,
				target_id,
				created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, datetime('now'))`,
			"snapshot",  // project_backup_type
			projectPath, // project_backup_path
			0,           // project_full_schedule_enabled
			nil,         // project_full_schedule
			"full",      // database_backup_type
			dbPath,      // database_backup_path
			0,           // database_full_schedule_enabled
			nil,         // database_full_schedule
			"rsync",     // backup_method
			"daily",     // schedule (daily at 2 AM)
			targetID,    // target_id
		)
		if err != nil {
			return err
		}
	}

	return nil
}
