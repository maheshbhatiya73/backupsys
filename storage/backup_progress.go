package storage

import (
	"database/sql"
	"fmt"
	"time"
)

// BackupProgress represents a backup progress record
type BackupProgress struct {
	RunID           string     `json:"run_id"`
	JobID           int        `json:"job_id"`
	AgentID         string     `json:"agent_id"`
	CurrentServerID string     `json:"current_server_id"`
	Status          string     `json:"status"`
	StepKey         string     `json:"step_key"`
	ProgressPct     int        `json:"progress_pct"`
	Message         string     `json:"message"`
	BytesTotal      int64      `json:"bytes_total"`
	BytesDone       int64      `json:"bytes_done"`
	FilesTotal      int64      `json:"files_total"`
	FilesDone       int64      `json:"files_done"`
	ErrorMessage    string     `json:"error_message"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	LastUpdateAt    time.Time  `json:"last_update_at"`
}

// InsertOrUpdateBackupProgress inserts a new backup progress record or updates existing one
func (db *DB) InsertOrUpdateBackupProgress(progress BackupProgress) error {
	startedAt := progress.StartedAt.Format("2006-01-02 15:04:05")
	lastUpdateAt := progress.LastUpdateAt.Format("2006-01-02 15:04:05")

	var finishedAt string
	if progress.FinishedAt != nil {
		finishedAt = progress.FinishedAt.Format("2006-01-02 15:04:05")
	}

	query := `
		INSERT INTO backup_progress (
			run_id, job_id, agent_id, current_server_id, status, step_key,
			progress_pct, message, bytes_total, bytes_done, files_total, files_done,
			error_message, started_at, finished_at, last_update_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET
			job_id = excluded.job_id,
			agent_id = excluded.agent_id,
			current_server_id = excluded.current_server_id,
			status = excluded.status,
			step_key = excluded.step_key,
			progress_pct = excluded.progress_pct,
			message = excluded.message,
			bytes_total = excluded.bytes_total,
			bytes_done = excluded.bytes_done,
			files_total = excluded.files_total,
			files_done = excluded.files_done,
			error_message = excluded.error_message,
			finished_at = excluded.finished_at,
			last_update_at = excluded.last_update_at
	`

	_, err := db.Exec(query,
		progress.RunID,
		progress.JobID,
		progress.AgentID,
		progress.CurrentServerID,
		progress.Status,
		progress.StepKey,
		progress.ProgressPct,
		progress.Message,
		progress.BytesTotal,
		progress.BytesDone,
		progress.FilesTotal,
		progress.FilesDone,
		progress.ErrorMessage,
		startedAt,
		finishedAt,
		lastUpdateAt,
	)

	return err
}

// UpdateBackupProgress updates an existing backup progress record
func (db *DB) UpdateBackupProgress(runID string, updates map[string]interface{}) error {
	if len(updates) == 0 {
		return nil
	}

	// Always update last_update_at
	updates["last_update_at"] = time.Now().Format("2006-01-02 15:04:05")

	setParts := []string{}
	args := []interface{}{}

	for key, value := range updates {
		setParts = append(setParts, fmt.Sprintf("%s = ?", key))
		args = append(args, value)
	}

	args = append(args, runID)

	// Build proper SET clause
	setClause := ""
	for i, part := range setParts {
		if i > 0 {
			setClause += ", "
		}
		setClause += part
	}

	query := fmt.Sprintf(`
		UPDATE backup_progress 
		SET %s
		WHERE run_id = ?
	`, setClause)

	_, err := db.Exec(query, args...)
	return err
}

// GetBackupProgress retrieves a backup progress record by run_id
func (db *DB) GetBackupProgress(runID string) (*BackupProgress, error) {
	var progress BackupProgress
	var startedAtStr, finishedAtStr, lastUpdateAtStr sql.NullString

	query := `
		SELECT run_id, job_id, agent_id, current_server_id, status, step_key,
			progress_pct, message, bytes_total, bytes_done, files_total, files_done,
			error_message, started_at, finished_at, last_update_at
		FROM backup_progress
		WHERE run_id = ?
	`

	err := db.QueryRow(query, runID).Scan(
		&progress.RunID,
		&progress.JobID,
		&progress.AgentID,
		&progress.CurrentServerID,
		&progress.Status,
		&progress.StepKey,
		&progress.ProgressPct,
		&progress.Message,
		&progress.BytesTotal,
		&progress.BytesDone,
		&progress.FilesTotal,
		&progress.FilesDone,
		&progress.ErrorMessage,
		&startedAtStr,
		&finishedAtStr,
		&lastUpdateAtStr,
	)

	if err != nil {
		return nil, err
	}

	if startedAtStr.Valid {
		if t, err := time.Parse("2006-01-02 15:04:05", startedAtStr.String); err == nil {
			progress.StartedAt = t
		}
	}

	if finishedAtStr.Valid {
		if t, err := time.Parse("2006-01-02 15:04:05", finishedAtStr.String); err == nil {
			progress.FinishedAt = &t
		}
	}

	if lastUpdateAtStr.Valid {
		if t, err := time.Parse("2006-01-02 15:04:05", lastUpdateAtStr.String); err == nil {
			progress.LastUpdateAt = t
		}
	}

	return &progress, nil
}

// GetBackupProgressByJobID retrieves all backup progress records for a specific job_id
func (db *DB) GetBackupProgressByJobID(jobID int) ([]BackupProgress, error) {
	query := `
		SELECT run_id, job_id, agent_id, current_server_id, status, step_key,
			progress_pct, message, bytes_total, bytes_done, files_total, files_done,
			error_message, started_at, finished_at, last_update_at
		FROM backup_progress
		WHERE job_id = ?
		ORDER BY last_update_at ASC
	`

	rows, err := db.Query(query, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []BackupProgress
	for rows.Next() {
		var progress BackupProgress
		var startedAtStr, finishedAtStr, lastUpdateAtStr sql.NullString

		err := rows.Scan(
			&progress.RunID,
			&progress.JobID,
			&progress.AgentID,
			&progress.CurrentServerID,
			&progress.Status,
			&progress.StepKey,
			&progress.ProgressPct,
			&progress.Message,
			&progress.BytesTotal,
			&progress.BytesDone,
			&progress.FilesTotal,
			&progress.FilesDone,
			&progress.ErrorMessage,
			&startedAtStr,
			&finishedAtStr,
			&lastUpdateAtStr,
		)
		if err != nil {
			return nil, err
		}

		if startedAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", startedAtStr.String); err == nil {
				progress.StartedAt = t
			}
		}

		if finishedAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", finishedAtStr.String); err == nil {
				progress.FinishedAt = &t
			}
		}

		if lastUpdateAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", lastUpdateAtStr.String); err == nil {
				progress.LastUpdateAt = t
			}
		}

		results = append(results, progress)
	}

	return results, rows.Err()
}

// GetAllBackupProgress retrieves all backup progress records from the table (no filtering)
func (db *DB) GetAllBackupProgress() ([]BackupProgress, error) {
	query := `
		SELECT run_id, job_id, agent_id, current_server_id, status, step_key,
			progress_pct, message, bytes_total, bytes_done, files_total, files_done,
			error_message, started_at, finished_at, last_update_at
		FROM backup_progress
		ORDER BY last_update_at ASC
	`

	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []BackupProgress
	for rows.Next() {
		var progress BackupProgress
		var startedAtStr, finishedAtStr, lastUpdateAtStr sql.NullString

		err := rows.Scan(
			&progress.RunID,
			&progress.JobID,
			&progress.AgentID,
			&progress.CurrentServerID,
			&progress.Status,
			&progress.StepKey,
			&progress.ProgressPct,
			&progress.Message,
			&progress.BytesTotal,
			&progress.BytesDone,
			&progress.FilesTotal,
			&progress.FilesDone,
			&progress.ErrorMessage,
			&startedAtStr,
			&finishedAtStr,
			&lastUpdateAtStr,
		)
		if err != nil {
			return nil, err
		}

		if startedAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", startedAtStr.String); err == nil {
				progress.StartedAt = t
			}
		}

		if finishedAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", finishedAtStr.String); err == nil {
				progress.FinishedAt = &t
			}
		}

		if lastUpdateAtStr.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", lastUpdateAtStr.String); err == nil {
				progress.LastUpdateAt = t
			}
		}

		results = append(results, progress)
	}

	return results, rows.Err()
}

// GenerateRunID generates a unique run ID for backup tracking
func GenerateRunID() string {
	now := time.Now()
	return fmt.Sprintf("%s_%04d", now.Format("20060102_150405"), now.Nanosecond()%10000)
}

// DeleteAllBackupProgress deletes all records from the backup_progress table
func (db *DB) DeleteAllBackupProgress() error {
	query := `DELETE FROM backup_progress`

	_, err := db.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to delete all backup progress records: %w", err)
	}

	return nil
}

// DeleteBackupProgressByRunID deletes a backup progress record by run_id
func (db *DB) DeleteBackupProgressByRunID(runID string) error {
	query := `DELETE FROM backup_progress WHERE run_id = ?`

	result, err := db.Exec(query, runID)
	if err != nil {
		return fmt.Errorf("failed to delete backup progress record: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("no backup progress record found with run_id: %s", runID)
	}

	return nil
}

// DeleteBackupProgressByJobID deletes all backup progress records for a specific job_id
func (db *DB) DeleteBackupProgressByJobID(jobID int) error {
	query := `DELETE FROM backup_progress WHERE job_id = ?`

	result, err := db.Exec(query, jobID)
	if err != nil {
		return fmt.Errorf("failed to delete backup progress records: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		return fmt.Errorf("no backup progress records found with job_id: %d", jobID)
	}

	return nil
}
