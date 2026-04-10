//go:build windows
// +build windows

package snapshot

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

type DiskShadow struct {
	Drive        string
	Alias        string
	ShadowID     string
	ExposedDrive string
	scriptPath   string
	metaPath     string
	debug        bool
	startedAt    time.Time
	cleaned      bool
}

func NewDiskShadow(drive string, debug bool) (*DiskShadow, error) {
	drv := strings.TrimSpace(drive)
	if drv == "" {
		return nil, errors.New("drive is empty")
	}
	if len(drv) == 1 {
		drv += ":"
	}
	if len(drv) != 2 || drv[1] != ':' {
		return nil, fmt.Errorf("invalid drive %q; expected like C or C:", drive)
	}
	alias := "VSSVOL_" + strings.ToUpper(string(drv[0]))
	return &DiskShadow{Drive: drv, Alias: alias, debug: debug}, nil
}

func (d *DiskShadow) Path() string {
	if d.ExposedDrive == "" {
		return ""
	}
	return d.ExposedDrive + `\`
}

func (d *DiskShadow) MountPath() string { return d.Path() }

func (d *DiskShadow) Cleanup() error {
	if d.cleaned {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if d.Alias == "" && d.ExposedDrive == "" && d.ShadowID == "" {
		return errors.New("no snapshot info available for cleanup")
	}

	var script bytes.Buffer
	fmt.Fprintf(&script, "SET VERBOSE ON\r\n")
	fmt.Fprintf(&script, "BEGIN BACKUP\r\n")
	if d.ExposedDrive != "" {
		fmt.Fprintf(&script, "UNEXPOSE %s\r\n", d.ExposedDrive)
	}
	fmt.Fprintf(&script, "END BACKUP\r\n")

	if d.ShadowID != "" {
		fmt.Fprintf(&script, "DELETE SHADOWS ID %s\r\n", d.ShadowID)
	} else {
		fmt.Fprintf(&script, "DELETE SHADOWS OLDEST %s\r\n", d.Drive)
	}

	out, err := d.runScript(ctx, script.String(), "cleanup")
	if err != nil {
		log.Error().Err(err).Str("output", out).Msg("diskshadow: cleanup failed")
		return err
	}

	_ = os.Remove(d.metaPath)
	d.cleaned = true

	log.Info().
		Str("shadow_id", d.ShadowID).
		Str("alias", d.Alias).
		Str("drive", d.Drive).
		Msg("diskshadow: cleanup completed")

	return nil
}

func (d *DiskShadow) Start(ctx context.Context) error {
	d.cleaned = false
	d.startedAt = time.Now()

	letter, err := findFreeDriveLetter()
	if err != nil {
		return err
	}
	d.ExposedDrive = letter + ":"

	sdir := os.TempDir()
	d.scriptPath = filepath.Join(sdir, fmt.Sprintf("ds_%d_%d.txt", os.Getpid(), rand.Intn(1<<16)))
	d.metaPath = filepath.Join(sdir, fmt.Sprintf("ds_meta_%d_%d.cab", os.Getpid(), rand.Intn(1<<16)))

	var script bytes.Buffer
	fmt.Fprintf(&script, "SET CONTEXT PERSISTENT\r\n")
	fmt.Fprintf(&script, "SET VERBOSE ON\r\n")
	fmt.Fprintf(&script, "SET METADATA %s\r\n", escapeWindowsPath(d.metaPath))
	fmt.Fprintf(&script, "BEGIN BACKUP\r\n")
	fmt.Fprintf(&script, "ADD VOLUME %s ALIAS %s\r\n", d.Drive, d.Alias)
	fmt.Fprintf(&script, "CREATE\r\n")
	fmt.Fprintf(&script, "END BACKUP\r\n")
	fmt.Fprintf(&script, "EXPOSE %%%s%% %s\r\n", d.Alias, d.ExposedDrive)

	out, err := d.runScript(ctx, script.String(), "create")
	if err != nil {
		_ = os.Remove(d.scriptPath)
		_ = os.Remove(d.metaPath)
		return err
	}

	if sid := parseShadowID(out); sid != "" {
		d.ShadowID = sid
	}

	if _, statErr := os.Stat(d.ExposedDrive + `\`); statErr != nil {
		_ = d.Cleanup()
		return fmt.Errorf("exposed drive %s not ready: %w", d.ExposedDrive, statErr)
	}
	return nil
}

func (d *DiskShadow) runScript(ctx context.Context, body, phase string) (string, error) {
	if err := os.WriteFile(d.scriptPath, []byte(body), 0600); err != nil {
		return "", err
	}

	cmd := exec.CommandContext(ctx, "diskshadow.exe", "/s", d.scriptPath)
	cmd.Env = os.Environ()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if d.debug {
		log.Debug().Str("phase", phase).Strs("args", cmd.Args).Msg("diskshadow: exec")
	}

	err := cmd.Run()

	if d.debug {
		scanAndLog("stdout", stdout.Bytes())
		if err != nil || stderr.Len() > 0 {
			scanAndLog("stderr", stderr.Bytes())
		}
	}

	_ = os.Remove(d.scriptPath)

	if err != nil {
		return stdout.String(), fmt.Errorf("diskshadow %s failed: %w", phase, err)
	}
	return stdout.String(), nil
}

func scanAndLog(tag string, b []byte) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r\n")
		if line != "" {
			log.Debug().Str("stream", tag).Msg(line)
		}
	}
}

var (
	reShadowID1 = regexp.MustCompile(`(?i)\bShadow\s+ID:\s*(\{[0-9a-fA-F\-]{36}\})`)
	reShadowID2 = regexp.MustCompile(`(?i)\bShadow\s+copy\s+ID\s*=\s*(\{[0-9a-fA-F\-]{36}\})`)
)

func parseShadowID(out string) string {
	if m := reShadowID1.FindStringSubmatch(out); len(m) == 2 {
		return m[1]
	}
	if m := reShadowID2.FindStringSubmatch(out); len(m) == 2 {
		return m[1]
	}
	return ""
}

func findFreeDriveLetter() (string, error) {
	used := map[rune]bool{}
	for l := 'C'; l <= 'Z'; l++ {
		if _, err := os.Stat(string(l) + `:\`); err == nil {
			used[l] = true
		}
	}
	candidates := []rune{'X', 'Y', 'Z', 'T', 'S', 'R'}
	for _, c := range candidates {
		if !used[c] {
			return string(c), nil
		}
	}
	var pool []rune
	for l := 'D'; l <= 'Z'; l++ {
		if !used[l] {
			pool = append(pool, l)
		}
	}
	if len(pool) == 0 {
		return "", errors.New("no free drive letter available for expose")
	}
	return string(pool[rand.Intn(len(pool))]), nil
}

func escapeWindowsPath(p string) string {
	return strings.ReplaceAll(p, "/", `\`)
}
