package storage

import (
	"context"
	"database/sql"
)

type AppConfigRecord struct {
	ID                  int64  `json:"id"`
	BasePath            string `json:"base_path"`
	LogDir              string `json:"log_dir"`
	NotificationEnabled int    `json:"notification_enabled"`
	RetentionPolicy     string `json:"retention_policy"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

func (db *DB) GetAppConfig(ctx context.Context) (*AppConfigRecord, error) {
	row := db.QueryRowContext(ctx, `
SELECT
	id,
	base_path,
	log_dir,
	notification_enabled,
	retention_policy,
	created_at,
	updated_at
FROM app_config
WHERE id = 1
`)

	var item AppConfigRecord
	var basePath, logDir, retentionPolicy sql.NullString
	var createdAt, updatedAt sql.NullString

	if err := row.Scan(
		&item.ID,
		&basePath,
		&logDir,
		&item.NotificationEnabled,
		&retentionPolicy,
		&createdAt,
		&updatedAt,
	); err != nil {
		return nil, err
	}

	item.BasePath = nullToString(basePath)
	item.LogDir = "/tmp/backupsys/logs"
	item.RetentionPolicy = nullToString(retentionPolicy)
	item.CreatedAt = nullToString(createdAt)
	item.UpdatedAt = nullToString(updatedAt)

	return &item, nil
}

func (db *DB) CreateAppConfig(ctx context.Context, item *AppConfigRecord) (int64, error) {

	_, err := db.ExecContext(ctx, `
INSERT INTO app_config (
	id,
	base_path,
	log_dir,
	notification_enabled,
	retention_policy,
	updated_at
) VALUES (1, ?, ?, ?, ?, datetime('now'))
ON CONFLICT(id) DO UPDATE SET
	base_path = excluded.base_path,
	log_dir = excluded.log_dir,
	notification_enabled = excluded.notification_enabled,
	retention_policy = excluded.retention_policy,
	updated_at = datetime('now')
`,
		item.BasePath,
		item.LogDir,
		item.NotificationEnabled,
		item.RetentionPolicy,
	)

	if err != nil {
		return 0, err
	}

	return 1, nil
}

func (db *DB) UpdateAppConfig(ctx context.Context, item *AppConfigRecord) error {

	_, err := db.ExecContext(ctx, `
UPDATE app_config
SET
	base_path = ?,
	log_dir = ?,
	notification_enabled = ?,
	retention_policy = ?,
	updated_at = datetime('now')
WHERE id = 1
`,
		item.BasePath,
		item.LogDir,
		item.NotificationEnabled,
		item.RetentionPolicy,
	)

	return err
}

func (db *DB) DeleteAppConfig(ctx context.Context) error {

	_, err := db.ExecContext(ctx, `
DELETE FROM app_config
WHERE id = 1
`)

	return err
}
