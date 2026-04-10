package transfer

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

type rcloneUploader struct {
	base  string
	debug bool
}

func NewRclone(p NewParams) (Uploader, error) {
	var dbg bool
	type hasDebug interface{ Debug() bool }
	if x, ok := any(p).(hasDebug); ok {
		dbg = x.Debug()
	} else {
		if os.Getenv("BACKUP_DEBUG") == "1" || strings.EqualFold(os.Getenv("BACKUP_LOG_LEVEL"), "debug") {
			dbg = true
		}
	}
	return &rcloneUploader{base: p.BasePath, debug: dbg}, nil
}

func (r *rcloneUploader) Name() string { return "rclone" }

func (r *rcloneUploader) UploadTree(ctx context.Context, src, dstBase string) error {
	return r.upload(ctx, src, dstBase, nil)
}

func (r *rcloneUploader) UploadTreeWithProgress(ctx context.Context, src, dstBase string, progress func(int64)) error {
	return r.upload(ctx, src, dstBase, progress)
}

func (r *rcloneUploader) upload(ctx context.Context, src, dstBase string, progress func(int64)) error {
	if dstBase == "" {
		dstBase = r.base
	}
	src = filepath.ToSlash(src)
	if !strings.HasSuffix(src, "/") {
		src += "/"
	}
	dstBase = filepath.ToSlash(dstBase)

	args := []string{
		"sync",
		src,
		dstBase,
		"--create-empty-src-dirs",
		"--transfers=8",
		"--checkers=16",
		"--retries=6",
		"--low-level-retries=20",
		"--stats=1s",
		"--use-json-log",
		"--log-format=date,time,microseconds",
	}
	if r.debug {
		args = append(args, "--log-level=DEBUG")
	} else {
		args = append(args, "--log-level=INFO")
	}

	cmd := exec.CommandContext(ctx, "rclone", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	start := time.Now()
	if r.debug {
		log.Debug().Str("bin", "rclone").Strs("args", args).Msg("transfer: exec")
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	var wg sync.WaitGroup
	wg.Add(2)

	var lastBytes int64
	var mu sync.Mutex
	inc := func(curBytes int64) {
		if progress == nil {
			return
		}
		mu.Lock()
		delta := curBytes - lastBytes
		if delta > 0 {
			progress(delta)
			lastBytes = curBytes
		}
		mu.Unlock()
	}

	go func() {
		defer wg.Done()
		r.consumeLogStream(stdout, inc)
	}()
	go func() {
		defer wg.Done()
		r.consumeLogStream(stderr, inc)
	}()

	wg.Wait()
	err = cmd.Wait()

	if r.debug {
		log.Debug().Err(err).Dur("took", time.Since(start)).Msg("transfer: rclone finished")
	}

	if err != nil {
		return fmt.Errorf("rclone failed: %w", err)
	}
	return nil
}

func (r *rcloneUploader) consumeLogStream(rc io.Reader, inc func(int64)) {
	sc := bufio.NewScanner(rc)
	const maxLine = 1 << 20
	buf := make([]byte, 64<<10)
	sc.Buffer(buf, maxLine)

	for sc.Scan() {
		line := sc.Text()
		var jl rcloneJSON
		if err := json.Unmarshal([]byte(line), &jl); err == nil && jl.Level != "" {
			r.handleJSON(jl, inc)
			continue
		}
		if done, ok := parseTransferredText(line); ok {
			inc(done)
		}
		if r.debug && strings.TrimSpace(line) != "" {
			log.Debug().Str("stream", "rclone").Msg(line)
		}
	}
	if err := sc.Err(); err != nil && r.debug {
		log.Debug().Err(err).Msg("transfer: read log stream error")
	}
}

type rcloneJSON struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
	Stats *struct {
		Bytes       int64  `json:"bytes"`
		Errors      int64  `json:"errors"`
		Checks      int64  `json:"checks"`
		Transferred int64  `json:"transfers"`
		Speed       string `json:"speed"`
		ETA         string `json:"eta"`
	} `json:"stats,omitempty"`
	Object string `json:"object,omitempty"`
	Path   string `json:"path,omitempty"`
	File   string `json:"file,omitempty"`
}

func (r *rcloneUploader) handleJSON(j rcloneJSON, inc func(int64)) {
	switch strings.ToLower(j.Level) {
	case "debug":
		if r.debug {
			log.Debug().Str("src", "rclone").Str("obj", j.Object).Msg(j.Msg)
		}
	case "info":
		log.Info().Str("src", "rclone").Msg(j.Msg)
	case "warning", "warn":
		log.Warn().Str("src", "rclone").Msg(j.Msg)
	case "error":
		log.Error().Str("src", "rclone").Msg(j.Msg)
	default:
		if r.debug {
			log.Debug().Str("src", "rclone-raw").Msg(j.Msg)
		}
	}
	if j.Stats != nil {
		inc(j.Stats.Bytes)
	}
}

var rxTransferred = regexp.MustCompile(`(?i)\bTransferred:\s*([0-9\.\,]+)\s*([KMGTPE]i?B)`)

func parseTransferredText(line string) (int64, bool) {
	m := rxTransferred.FindStringSubmatch(line)
	if len(m) != 3 {
		return 0, false
	}
	val := strings.ReplaceAll(m[1], ",", "")
	unit := strings.ToUpper(m[2])
	f, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return 0, false
	}
	bytes := int64(f * unitMult(unit))
	return bytes, true
}

func unitMult(unit string) float64 {
	switch unit {
	case "B":
		return 1
	case "KIB":
		return 1024
	case "MIB":
		return 1024 * 1024
	case "GIB":
		return 1024 * 1024 * 1024
	case "TIB":
		return 1024 * 1024 * 1024 * 1024
	case "PIB":
		return 1024 * 1024 * 1024 * 1024 * 1024
	case "KB":
		return 1000
	case "MB":
		return 1000 * 1000
	case "GB":
		return 1000 * 1000 * 1000
	case "TB":
		return 1000 * 1000 * 1000 * 1000
	case "PB":
		return 1000 * 1000 * 1000 * 1000 * 1000
	default:
		return 1
	}
}
