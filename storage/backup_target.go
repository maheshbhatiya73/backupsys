package storage

import (
	"context"
	"database/sql"
	"fmt"
)

type BackupTarget struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	PasswordEnc string `json:"password_enc"`
	TargetPath  string `json:"target_path"`
	OSType      string `json:"os_type"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func (db *DB) GetBackupTarget(ctx context.Context) (*BackupTarget, error) {
	row := db.QueryRowContext(ctx, `
SELECT
	id,
	name,
	host,
	port,
	username,
	password_enc,
	target_path,
	os_type,
	created_at,
	updated_at
FROM backup_target
WHERE id = 1
`)

	var item BackupTarget
	var host, username, passwordEnc, targetPath sql.NullString
	var osType, createdAt, updatedAt sql.NullString
	var port sql.NullInt64

	if err := row.Scan(
		&item.ID,
		&item.Name,
		&host,
		&port,
		&username,
		&passwordEnc,
		&targetPath,
		&osType,
		&createdAt,
		&updatedAt,
	); err != nil {
		return nil, err
	}

	item.Host = nullToString(host)
	item.Username = nullToString(username)
	item.PasswordEnc = nullToString(passwordEnc)
	item.TargetPath = nullToString(targetPath)
	item.OSType = nullToString(osType)
	item.CreatedAt = nullToString(createdAt)
	item.UpdatedAt = nullToString(updatedAt)

	if port.Valid {
		item.Port = int(port.Int64)
	}

	return &item, nil
}

func (db *DB) CreateBackupTarget(ctx context.Context, item *BackupTarget) (int64, error) {

	fmt.Println("get password", item.PasswordEnc)
	_, err := db.ExecContext(ctx, `
INSERT INTO backup_target (
	id,
	name,
	host,
	port,
	username,
	password_enc,
	target_path,
	os_type,
	updated_at
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, datetime('now'))
ON CONFLICT(id) DO UPDATE SET
	name = excluded.name,
	host = excluded.host,
	port = excluded.port,
	username = excluded.username,
	password_enc = excluded.password_enc,
	target_path = excluded.target_path,
	os_type = excluded.os_type,
	updated_at = datetime('now')
`,
		item.Name,
		item.Host,
		item.Port,
		item.Username,
		item.PasswordEnc,
		item.TargetPath,
		item.OSType,
	)

	if err != nil {
		return 0, err
	}

	return 1, nil
}

func (db *DB) UpdateBackupTarget(ctx context.Context, item *BackupTarget) error {

	_, err := db.ExecContext(ctx, `
UPDATE backup_target
SET
	name = ?,
	host = ?,
	port = ?,
	username = ?,
	password_enc = ?,
	target_path = ?,
	os_type = ?,
	updated_at = datetime('now')
WHERE id = 1
`,
		item.Name,
		item.Host,
		item.Port,
		item.Username,
		item.PasswordEnc,
		item.TargetPath,
		item.OSType,
	)

	return err
}

func (db *DB) DeleteBackupTarget(ctx context.Context) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
UPDATE backup_settings
SET target_id = NULL,
    updated_at = datetime('now')
WHERE target_id = 1
`)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `
DELETE FROM backup_target
WHERE id = 1
`)
	if err != nil {
		return err
	}

	return tx.Commit()
}
