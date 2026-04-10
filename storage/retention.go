package storage

import (
	"backup-system/config"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/ssh"
)

type Retention struct {
	Daily   int
	Weekly  int
	Monthly int
}

type snapshotItem struct {
	name string
	t    time.Time
}

type Options struct {
	DryRun bool
	Debug  bool
}

func ParseRetention(s string) Retention {
	var r Retention
	re := regexp.MustCompile(`^\s*(\d+)d:(\d+)w:(\d+)m\s*$`)
	m := re.FindStringSubmatch(s)
	if len(m) == 4 {
		_, _ = fmt.Sscanf(m[1], "%d", &r.Daily)
		_, _ = fmt.Sscanf(m[2], "%d", &r.Weekly)
		_, _ = fmt.Sscanf(m[3], "%d", &r.Monthly)
	} else {
		r = Retention{7, 4, 12}
	}
	return r
}

func ApplyRetentionCleanup(ctx context.Context, projectName, snapshotType, remoteBasePath string, debug bool) error {
	if snapshotType != "snapshots" {
		return nil
	}

	cfgData, err := config.LoadDBConfigData()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Example: using retention_policy and SFTP credentials from database
	retentionPolicy := cfgData.AppConfig.RetentionPolicy.String

	var target = cfgData.BackupTargets[0] // example: first target
	user := target.Username.String
	pass := target.PasswordEnc.String
	host := target.Host.String
	port := target.Port.Int64

	sshConfig := &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.Password(pass)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	addr := fmt.Sprintf("%s:%d", host, port)
	sshClient, err := ssh.Dial("tcp", addr, sshConfig)
	if err != nil {
		return fmt.Errorf("failed to connect for retention cleanup: %w", err)
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return fmt.Errorf("failed to create SFTP client for retention: %w", err)
	}
	defer sftpClient.Close()

	snapshotsBase := filepath.ToSlash(filepath.Join(remoteBasePath, projectName, "snapshots"))

	retention := ParseRetention(retentionPolicy)
	opts := Options{DryRun: false, Debug: debug}

	if err := ApplyRemoteWithOptions(ctx, sftpClient, snapshotsBase, retention, opts); err != nil {
		return fmt.Errorf("retention cleanup failed: %w", err)
	}

	log.Printf("Retention cleanup completed for project %s\n", projectName)
	return nil
}

func ApplyRemote(ctx context.Context, client *sftp.Client, base string, policy Retention) error {
	return ApplyRemoteWithOptions(ctx, client, base, policy, Options{})
}

func ApplyRemoteWithOptions(ctx context.Context, client *sftp.Client, base string, policy Retention, opts Options) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Debug {
		log.Debug().
			Str("base", base).
			Int("daily", policy.Daily).
			Int("weekly", policy.Weekly).
			Int("monthly", policy.Monthly).
			Bool("dry_run", opts.DryRun).
			Msg("retention: begin ApplyRemote")
	}

	entries, err := client.ReadDir(base)
	if err != nil {
		return err
	}

	var items []snapshotItem
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !e.IsDir() {
			continue
		}
		ts := parseTS(e.Name())
		if ts.IsZero() {
			if opts.Debug {
				log.Debug().Str("name", e.Name()).Msg("retention: skip non-snapshot dir")
			}
			continue
		}
		items = append(items, snapshotItem{name: e.Name(), t: ts})
	}

	if len(items) == 0 {
		if opts.Debug {
			log.Debug().Msg("retention: no snapshot directories found")
		}
		return nil
	}

	sort.Slice(items, func(i, j int) bool { return items[i].t.After(items[j].t) })

	keep := map[string]bool{}

	mark(keep, items, policy.Daily, func(t time.Time) string { return t.Format("2006-01-02") }, "daily", opts)

	mark(keep, items, policy.Weekly, func(t time.Time) string {
		year, week := t.ISOWeek()
		return fmt.Sprintf("%04d-W%02d", year, week)
	}, "weekly", opts)

	mark(keep, items, policy.Monthly, func(t time.Time) string { return t.Format("2006-01") }, "monthly", opts)

	var kept, deleted []string
	var delErrors []error

	for _, it := range items {
		if keep[it.name] {
			kept = append(kept, it.name)
			continue
		}

		target := filepath.Join(base, it.name)
		if opts.DryRun {
			deleted = append(deleted, it.name)
			if opts.Debug {
				log.Debug().Str("dir", target).Msg("retention: DRY-RUN delete")
			}
			continue
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := rmrfCtx(ctx, client, target, opts.Debug); err != nil {
			delErrors = append(delErrors, fmt.Errorf("%s: %w", target, err))
			log.Error().Err(err).Str("dir", target).Msg("retention: delete failed")
			continue
		}
		deleted = append(deleted, it.name)
		if opts.Debug {
			log.Debug().Str("dir", target).Msg("retention: deleted")
		}
	}

	log.Info().
		Str("base", base).
		Int("kept", len(kept)).
		Int("deleted", len(deleted)).
		Bool("dry_run", opts.DryRun).
		Msg("retention: apply summary")

	if opts.Debug {
		if len(kept) > 0 {
			log.Debug().Strs("kept", kept).Msg("retention: kept list")
		}
		if len(deleted) > 0 {
			log.Debug().Strs("deleted", deleted).Msg("retention: deleted list")
		}
	}

	if len(delErrors) > 0 {
		return joinErrors(delErrors)
	}
	return nil
}

func mark(keep map[string]bool, items []snapshotItem, n int, bucket func(time.Time) string, label string, opts Options) {
	if n <= 0 {
		if opts.Debug {
			log.Debug().Str("bucket", label).Msg("retention: disabled (n<=0)")
		}
		return
	}
	seen := map[string]bool{}
	count := 0
	for _, it := range items {
		if count >= n {
			break
		}
		b := bucket(it.t)
		if !seen[b] {
			keep[it.name] = true
			seen[b] = true
			count++
			if opts.Debug {
				log.Debug().
					Str("bucket", label).
					Str("group", b).
					Str("name", it.name).
					Time("ts", it.t).
					Msg("retention: mark keep")
			}
		}
	}
}

func rmrfCtx(ctx context.Context, c *sftp.Client, path string, debug bool) error {
	entries, err := c.ReadDir(path)
	if err != nil {
		if removeErr := c.Remove(path); removeErr == nil {
			return nil
		} else {
			return removeErr
		}
	}

	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := filepath.Join(path, e.Name())
		if e.IsDir() {
			if debug {
				log.Debug().Str("dir", p).Msg("retention: rmrf recurse")
			}
			if err := rmrfCtx(ctx, c, p, debug); err != nil {
				return err
			}
		} else {
			if debug {
				log.Debug().Str("file", p).Msg("retention: remove file")
			}
			if err := c.Remove(p); err != nil {
				return err
			}
		}
	}
	if debug {
		log.Debug().Str("dir", path).Msg("retention: remove dir")
	}
	return c.Remove(path)
}

func parseTS(s string) time.Time {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", " "))
	for _, layout := range []string{
		"2006-01-02 15-04-05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

type errorList []error

func (e errorList) Error() string {
	var sb strings.Builder
	for i, err := range e {
		if i > 0 {
			sb.WriteString("; ")
		}
		sb.WriteString(err.Error())
	}
	return sb.String()
}

func joinErrors(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return errorList(errs)
}

