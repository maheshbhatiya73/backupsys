package storage

import (
	"context"
	"database/sql"
)

type BackupSettings struct {
	ID                          int64  `json:"id"`
	ProjectBackupType           string `json:"project_backup_type"`
	ProjectBackupPath           string `json:"project_backup_path"`
	ProjectFullScheduleEnabled  int    `json:"project_full_schedule_enabled"`
	ProjectFullSchedule         string `json:"project_full_schedule"`
	DatabaseBackupType          string `json:"database_backup_type"`
	DatabaseBackupPath          string `json:"database_backup_path"`
	DatabaseFullScheduleEnabled int    `json:"database_full_schedule_enabled"`
	DatabaseFullSchedule        string `json:"database_full_schedule"`
	BackupMethod                string `json:"backup_method"`
	Schedule                    string `json:"schedule"`
	IsActive                    int    `json:"is_active"`
	TargetID                    int64  `json:"target_id"`
	CreatedAt                   string `json:"created_at"`
	UpdatedAt                   string `json:"updated_at"`
}

func (db *DB) GetBackupSettings(ctx context.Context) (*BackupSettings, error) {

	row := db.QueryRowContext(ctx, `
SELECT
	id,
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
	is_active,
	target_id,
	created_at,
	updated_at
FROM backup_settings
WHERE id = 1
`)

	var item BackupSettings

	var projectBackupPath, projectFullSchedule sql.NullString
	var databaseBackupPath, databaseFullSchedule sql.NullString
	var backupMethod, schedule sql.NullString
	var createdAt, updatedAt sql.NullString
	var targetID, isActive sql.NullInt64

	if err := row.Scan(
		&item.ID,
		&item.ProjectBackupType,
		&projectBackupPath,
		&item.ProjectFullScheduleEnabled,
		&projectFullSchedule,
		&item.DatabaseBackupType,
		&databaseBackupPath,
		&item.DatabaseFullScheduleEnabled,
		&databaseFullSchedule,
		&backupMethod,
		&schedule,
		&isActive,
		&targetID,
		&createdAt,
		&updatedAt,
	); err != nil {
		return nil, err
	}

	item.ProjectBackupPath = nullToString(projectBackupPath)
	item.ProjectFullSchedule = nullToString(projectFullSchedule)
	item.DatabaseBackupPath = nullToString(databaseBackupPath)
	item.DatabaseFullSchedule = nullToString(databaseFullSchedule)
	item.BackupMethod = nullToString(backupMethod)
	item.Schedule = nullToString(schedule)
	item.CreatedAt = nullToString(createdAt)
	item.UpdatedAt = nullToString(updatedAt)

	if targetID.Valid {
		item.TargetID = targetID.Int64
	}

	if isActive.Valid {
		item.IsActive = int(isActive.Int64)
	}

	return &item, nil
}

func (db *DB) CreateBackupSettings(ctx context.Context, item *BackupSettings) (int64, error) {
	item.TargetID = 1

	_, err := db.ExecContext(ctx, `
INSERT INTO backup_settings (
	id,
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
	is_active,
	target_id,
	updated_at
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, datetime('now'))
ON CONFLICT(id) DO UPDATE SET
	project_backup_type = excluded.project_backup_type,
	project_backup_path = excluded.project_backup_path,
	project_full_schedule_enabled = excluded.project_full_schedule_enabled,
	project_full_schedule = excluded.project_full_schedule,
	database_backup_type = excluded.database_backup_type,
	database_backup_path = excluded.database_backup_path,
	database_full_schedule_enabled = excluded.database_full_schedule_enabled,
	database_full_schedule = excluded.database_full_schedule,
	backup_method = excluded.backup_method,
	schedule = excluded.schedule,
	is_active = excluded.is_active,
	target_id = excluded.target_id,
	updated_at = datetime('now')
`,
		item.ProjectBackupType,
		item.ProjectBackupPath,
		item.ProjectFullScheduleEnabled,
		item.ProjectFullSchedule,
		item.DatabaseBackupType,
		item.DatabaseBackupPath,
		item.DatabaseFullScheduleEnabled,
		item.DatabaseFullSchedule,
		item.BackupMethod,
		item.Schedule,
		item.IsActive,
		item.TargetID,
	)

	if err != nil {
		return 0, err
	}

	return 1, nil
}

func (db *DB) UpdateBackupSettings(ctx context.Context, item *BackupSettings) error {
	item.TargetID = 1

	_, err := db.ExecContext(ctx, `
UPDATE backup_settings
SET
	project_backup_type = ?,
	project_backup_path = ?,
	project_full_schedule_enabled = ?,
	project_full_schedule = ?,
	database_backup_type = ?,
	database_backup_path = ?,
	database_full_schedule_enabled = ?,
	database_full_schedule = ?,
	backup_method = ?,
	schedule = ?,
	is_active = ?,
	target_id = ?,
	updated_at = datetime('now')
WHERE id = 1
`,
		item.ProjectBackupType,
		item.ProjectBackupPath,
		item.ProjectFullScheduleEnabled,
		item.ProjectFullSchedule,
		item.DatabaseBackupType,
		item.DatabaseBackupPath,
		item.DatabaseFullScheduleEnabled,
		item.DatabaseFullSchedule,
		item.BackupMethod,
		item.Schedule,
		item.IsActive,
		item.TargetID,
	)

	return err
}

func (db *DB) DeleteBackupSettings(ctx context.Context) error {

	_, err := db.ExecContext(ctx, `
DELETE FROM backup_settings
WHERE id = 1
`)

	return err
}
