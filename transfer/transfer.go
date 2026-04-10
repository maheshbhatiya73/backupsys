package transfer

import (
	"context"
	"fmt"
)

type Uploader interface {
	UploadTree(ctx context.Context, src, dstBase string) error
	UploadTreeWithProgress(ctx context.Context, src, dstBase string, progress func(int64)) error
	Name() string
}

type NewParams struct {
	Method          string
	Host            string
	Port            int
	User            string
	Password        string
	KeyPath         string
	BasePath        string
	Concurrency     int
	ChunkSize       int64
	Retries         int
	BaseInstallPath string // BASE_PATH from config (e.g., C:\backupsys)
}

func New(params NewParams) (Uploader, error) {
	switch params.Method {
	case "rsync":
		return NewRsync(params)
	case "sftp":
		return NewSFTP(params)
	case "rclone":
		return NewRclone(params)
	default:
		return nil, fmt.Errorf("unsupported transfer method: %s", params.Method)
	}
}
