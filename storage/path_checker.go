package storage

import (
	"context"
	"errors"
	"os"
	"runtime"
)

type PathCheckRequest struct {
	Path string `json:"path"`
}

type PathCheckResponse struct {
	OS        string `json:"os"`
	Path      string `json:"path"`
	Available bool   `json:"available"`
}

func (db *DB) CheckPaths(ctx context.Context, path string) (*PathCheckResponse, error) {
	if path == "" {
		return nil, errors.New("path is required")
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	osType := runtime.GOOS
	available := false

	info, err := os.Stat(path)
	if err == nil && info.IsDir() {
		available = true
	} else if err == nil && !info.IsDir() {
		available = true
	} else if os.IsNotExist(err) {
		available = false
	} else if err != nil {
		return nil, err
	}

	return &PathCheckResponse{
		OS:        osType,
		Path:      path,
		Available: available,
	}, nil
}