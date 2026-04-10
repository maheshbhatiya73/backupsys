package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"

	_ "modernc.org/sqlite"
)

type DB struct{ *sql.DB }

// GetDBPath returns the database path based on the operating system
func GetDBPath() string {
	if runtime.GOOS == "windows" {
		// Windows: C:\backupsys\db\backupsys.sqlite
		return "C:\\backupsys\\db\\backupsys.sqlite"
	}
	return "/var/lib/backupsys/backupsys.db"
}

// Open initializes and opens the SQLite database based on OS detection
func Open() (*DB, error) {
	dbPath := GetDBPath()
	dbDir := filepath.Dir(dbPath)

	// Create directory if it doesn't exist
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		return nil, err
	}

	// Build DSN with pragmas
	dsn := dbPath + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// Set SQLite pragmas
	_, _ = db.Exec(`PRAGMA journal_mode=WAL;`)
	_, _ = db.Exec(`PRAGMA synchronous=NORMAL;`)
	_, _ = db.Exec(`PRAGMA foreign_keys=ON;`)
	_, _ = db.Exec(`PRAGMA busy_timeout=5000;`)

	// Run migrations
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &DB{db}, nil
}
