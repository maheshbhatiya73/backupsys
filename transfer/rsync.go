package transfer

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/rs/zerolog/log"
)

type rsyncUploader struct {
	host, user, base string
	port             int
	password         string
	sshPath          string
	sshpassPath      string
	rsyncPath        string

	lastOutput string
}

// LinkDestFinder is an optional interface for uploaders that can find previous snapshots
// for incremental backup support
type LinkDestFinder interface {
	FindLatestSnapshot(ctx context.Context, snapshotsBasePath string) (string, error)
}

func NewRsync(p NewParams) (Uploader, error) {
	sshpassPath, sshBin, rsyncBin, err := validateLocalBinaries(p.BaseInstallPath)
	if err != nil {
		return nil, err
	}
	return &rsyncUploader{
		host:        p.Host,
		user:        p.User,
		base:        p.BasePath,
		port:        p.Port,
		password:    p.Password,
		sshPath:     sshBin,
		sshpassPath: sshpassPath,
		rsyncPath:   rsyncBin,
	}, nil
}

func (r *rsyncUploader) Name() string { return "rsync" }

func (r *rsyncUploader) UploadTree(ctx context.Context, src, dstBase string) error {
	return r.runRsync(ctx, src, dstBase, nil, "")
}

func (r *rsyncUploader) UploadTreeWithProgress(ctx context.Context, src, dstBase string, progress func(int64)) error {
	return r.runRsync(ctx, src, dstBase, progress, "")
}

// UploadTreeWithLinkDest performs snapshot-style incremental backup using --link-dest
func (r *rsyncUploader) UploadTreeWithLinkDest(ctx context.Context, src, dstBase string, linkDestBase string, progress func(int64)) error {
	return r.runRsync(ctx, src, dstBase, progress, linkDestBase)
}

func (r *rsyncUploader) runRsync(ctx context.Context, src, dstBase string, progress func(int64), linkDestBase string) error {
	stat, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("local path check failed for %q: %w", src, err)
	}
	if !stat.IsDir() && !stat.Mode().IsRegular() {
		return fmt.Errorf("source path %q must be a file or directory", src)
	}

	srcArg := toCygwinPath(src, stat.IsDir())
	dst := r.dest(dstBase)

	sshSpec := fmt.Sprintf(`%s -p %d -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PreferredAuthentications=password -o PubkeyAuthentication=no`,
		r.sshPath, r.port)

	args := []string{
		"-p", r.password,
		r.rsyncPath,
		"-avz",
		"--delete",
		"--numeric-ids",
		"--info=progress2",
		"--stats",
		"-e", sshSpec,
	}

	// Add --link-dest for snapshot-style incremental backups
	if linkDestBase != "" {
		// linkDestBase should be relative to the remote base, so we construct the full remote path
		linkDest := r.dest(linkDestBase)
		args = append(args, "--link-dest="+linkDest)
		log.Info().Str("link_dest", linkDestBase).Str("link_dest_full", linkDest).Msg("transfer: rsync using snapshot-style incremental backup")
	}

	args = append(args, srcArg, dst)

	log.Info().
		Str("host", r.host).
		Str("user", r.user).
		Int("port", r.port).
		Str("src", srcArg).
		Str("dst", dst).
		Str("link_dest", linkDestBase).
		Msg("transfer: rsync start")

	cmd := exec.CommandContext(ctx, r.sshpassPath, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")

	stdout, _ := cmd.StdoutPipe()
	stderr, _ := cmd.StderrPipe()

	var lastCum int64
	pp := newProgress2Parser(func(cum int64) {
		if progress == nil {
			return
		}
		if cum > atomic.LoadInt64(&lastCum) {
			atomic.StoreInt64(&lastCum, cum)
			progress(cum)
		}
	})

	go scanLines(stdout, func(line string) {
		log.Debug().Str("rsync", "stdout").Msg(line)
		pp.Feed(line)
	})
	go scanLines(stderr, func(line string) {
		log.Debug().Str("rsync", "stderr").Msg(line)
		pp.Feed(line)
	})

	err = runHardKill(ctx, cmd)

	pp.Close()
	all := pp.All()
	r.lastOutput = all

	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if strings.Contains(all, "The source and destination cannot both be remote.") {
			return fmt.Errorf("rsync failed: both sides parsed as remote (Windows drive letter issue). sent=%s; fix by using /cygdrive paths (got %q)", srcArg, src)
		}
		return fmt.Errorf("rsync command failed: %w", err)
	}

	log.Info().
		Str("host", r.host).
		Str("dst", dst).
		Msg("transfer: rsync complete")
	return nil
}

func (r *rsyncUploader) dest(dstBase string) string {
	if dstBase == "" {
		dstBase = r.base
	}
	return fmt.Sprintf("%s@%s:%s", r.user, r.host, filepath.ToSlash(dstBase))
}

func (r *rsyncUploader) LastOutput() string { return r.lastOutput }

// UploadWithLinkDest is a helper function to upload with link-dest using any Uploader
// It uses reflection to call UploadTreeWithLinkDest if available, otherwise falls back to standard upload
func UploadWithLinkDest(ctx context.Context, upl Uploader, src, dstBase, linkDestBase string, progress func(int64)) error {
	// Try type assertion first for better performance
	if ru, ok := upl.(*rsyncUploader); ok {
		return ru.UploadTreeWithLinkDest(ctx, src, dstBase, linkDestBase, progress)
	}
	// Fallback to standard upload
	return upl.UploadTreeWithProgress(ctx, src, dstBase, progress)
}

func toCygwinPath(p string, isDir bool) string {
	// On Windows, convert Windows paths to Cygwin paths
	// On Linux/Unix, paths are already in the correct format
	if runtime.GOOS == "windows" {
		clean := filepath.Clean(p)
		clean = strings.ReplaceAll(clean, `\`, `/`)
		if len(clean) >= 2 && clean[1] == ':' {
			// Windows drive letter path (e.g., C:\path\to\file)
			drive := strings.ToLower(string(clean[0]))
			rest := ""
			if len(clean) > 2 {
				rest = strings.TrimPrefix(clean[2:], "/")
			}
			if isDir {
				if rest == "" {
					return "/cygdrive/" + drive + "/"
				}
				return "/cygdrive/" + drive + "/" + rest + "/"
			}
			if rest == "" {
				return "/cygdrive/" + drive
			}
			return "/cygdrive/" + drive + "/" + rest
		}
		if isDir && !strings.HasSuffix(clean, "/") {
			clean += "/"
		}
		return clean
	}

	// Linux/Unix: paths are already in Unix format, just ensure trailing slash for directories
	clean := filepath.Clean(p)
	if isDir && !strings.HasSuffix(clean, "/") {
		clean += "/"
	}
	return clean
}

func scanLines(r io.Reader, fn func(string)) {
	sc := bufio.NewScanner(r)
	buf := make([]byte, 0, 256*1024)
	sc.Buffer(buf, 4*1024*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
}

type progress2Parser struct {
	accumBuf strings.Builder
	reLead   *regexp.Regexp
	onCum    func(int64)
}

func newProgress2Parser(onCum func(int64)) *progress2Parser {
	return &progress2Parser{
		reLead: regexp.MustCompile(`^\s*([0-9][0-9,]*)\b`),
		onCum:  onCum,
	}
}

func (p *progress2Parser) Feed(line string) {
	if m := p.reLead.FindStringSubmatch(line); len(m) == 2 {
		num := strings.ReplaceAll(m[1], ",", "")
		if n, err := parseDecInt64(num); err == nil && p.onCum != nil {
			p.onCum(n)
		}
	}
	p.accumBuf.WriteString(line)
	p.accumBuf.WriteByte('\n')
}

func (p *progress2Parser) All() string { return p.accumBuf.String() }
func (p *progress2Parser) Close()      {}

func parseDecInt64(s string) (int64, error) {
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a decimal int: %q", s)
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}
