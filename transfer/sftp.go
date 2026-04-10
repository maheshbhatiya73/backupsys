package transfer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/ssh"

	"backup-system/utils"
	"backup-system/worker"
)

type sftpUploader struct {
	params     NewParams
	client     *sftp.Client
	sshClient  *ssh.Client
	chunkSize  int64
	concurrent int
	retries    int
	bufPool    *sync.Pool
	debug      bool
}

const (
	defaultChunkSize   = 512 * 1024 * 1024 // 512MB per logical chunk
	defaultConcurrency = 4
	defaultRetries     = 3

	packet32K  = 32 * 1024
	packet256K = 256 * 1024

	ioBufSize = 32 * 1024 // match MaxPacket for OpenSSH
)

func NewSFTP(p NewParams) (Uploader, error) {
	if p.Concurrency <= 0 {
		p.Concurrency = defaultConcurrency
	}
	if p.ChunkSize <= 0 {
		p.ChunkSize = defaultChunkSize
	}
	if p.Retries <= 0 {
		p.Retries = defaultRetries
	}

	dbg := strings.EqualFold(os.Getenv("BACKUP_DEBUG"), "1") ||
		strings.EqualFold(os.Getenv("BACKUP_LOG_LEVEL"), "debug")

	cfg := &ssh.ClientConfig{
		User:            p.User,
		Auth:            []ssh.AuthMethod{ssh.Password(p.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	}
	addr := fmt.Sprintf("%s:%d", p.Host, p.Port)
	sshc, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("ssh dial: %w", err)
	}

	serverBanner := strings.ToLower(string(sshc.ServerVersion()))
	maxPkt := packet256K
	if strings.Contains(serverBanner, "openssh") {
		maxPkt = packet32K
	}

	sftpc, err := sftp.NewClient(sshc, sftp.MaxPacket(maxPkt))
	if err != nil {
		_ = sshc.Close()
		return nil, fmt.Errorf("sftp client: %w", err)
	}

	up := &sftpUploader{
		params:     p,
		client:     sftpc,
		sshClient:  sshc,
		chunkSize:  p.ChunkSize,
		concurrent: p.Concurrency,
		retries:    p.Retries,
		debug:      dbg,
		bufPool: &sync.Pool{
			New: func() any { return make([]byte, ioBufSize) },
		},
	}
	return up, nil
}

func (u *sftpUploader) Name() string { return "sftp" }

func (u *sftpUploader) Close() error {
	_ = u.client.Close()
	return u.sshClient.Close()
}

func (u *sftpUploader) UploadTree(ctx context.Context, src, dstBase string) error {
	return u.upload(ctx, src, dstBase, nil)
}

func (u *sftpUploader) UploadTreeWithProgress(ctx context.Context, src, dstBase string, progress func(n int64)) error {
	return u.upload(ctx, src, dstBase, progress)
}

func (u *sftpUploader) upload(ctx context.Context, src, dstBase string, progress func(n int64)) error {
	if dstBase == "" {
		dstBase = u.params.BasePath
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := u.mkdirs(dstBase); err != nil {
		return err
	}

	type fileTask struct {
		srcPath string
		relPath string
		size    int64
	}
	var tasks []fileTask

	err := filepath.Walk(src, func(path string, info os.FileInfo, werr error) error {
		if werr != nil {
			// Check if it's a permission error - this can happen with VSS snapshots
			if os.IsPermission(werr) {
				log.Warn().
					Err(werr).
					Str("path", path).
					Msg("sftp: permission denied accessing file in snapshot, this may indicate snapshot permission issues")
			}
			return werr
		}
		if info.IsDir() {
			rel, _ := filepath.Rel(src, path)
			return u.mkdirs(filepath.Join(dstBase, filepath.ToSlash(rel)))
		}
		rel, _ := filepath.Rel(src, path)
		tasks = append(tasks, fileTask{srcPath: path, relPath: filepath.ToSlash(rel), size: info.Size()})
		return nil
	})
	if err != nil {
		// If we got a permission error during walk, provide helpful message
		if os.IsPermission(err) {
			return fmt.Errorf("permission denied accessing files in snapshot path %q: %w. This may indicate the VSS snapshot has permission restrictions. Consider using direct backup mode (FOLDERBACKUPTYPE: direct) or ensure the process has proper permissions", src, err)
		}
		return err
	}

	if u.debug {
		log.Debug().
			Int("files", len(tasks)).
			Str("src", src).
			Str("dstBase", dstBase).
			Msg("sftp: collected tasks")
	}

	pool := worker.New(u.concurrent, len(tasks))
	pool.Start(ctx)

	var mu sync.Mutex
	var firstErr error

	for _, t := range tasks {
		ft := t
		pool.Submit(func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			dstPath := filepath.Join(dstBase, ft.relPath)
			if u.debug {
				log.Debug().Str("src", ft.srcPath).Str("dst", dstPath).Int64("size", ft.size).Msg("sftp: upload file")
			}
			if err := u.uploadFile(ctx, ft.srcPath, dstPath, ft.size, progress); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return err
			}
			if u.debug {
				log.Debug().Str("dst", dstPath).Msg("sftp: file complete")
			}
			return nil
		})
	}

	if err := pool.Stop(); err != nil && firstErr != nil {
		return firstErr
	}
	return firstErr
}

func (u *sftpUploader) mkdirs(p string) error {
	p = filepath.ToSlash(p)
	return u.client.MkdirAll(p)
}

func (u *sftpUploader) uploadFile(ctx context.Context, src, dst string, size int64, progress func(n int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if size >= 5*1024*1024*1024 { // >5GB
		return u.uploadFileChunked(ctx, src, dst, size, progress)
	}
	return u.uploadSingle(ctx, src, dst, progress)
}

func (u *sftpUploader) uploadSingle(ctx context.Context, src, dst string, progress func(n int64)) error {
	if err := u.ensureParent(dst); err != nil {
		return err
	}
	sf, err := os.Open(src)
	if err != nil {
		// Provide better error message for permission errors
		if os.IsPermission(err) {
			// Check if it's a SQL Server database file
			ext := strings.ToLower(filepath.Ext(src))
			if ext == ".mdf" || ext == ".ldf" || ext == ".ndf" {
				return fmt.Errorf("permission denied opening SQL Server database file %q: %w. SQL Server database files are locked by the SQL Server service. Recommendation: Use SQL Server native BACKUP command to create .bak files, then backup the .bak files instead of raw database files", src, err)
			}
			return fmt.Errorf("permission denied opening file %q: %w. This may indicate VSS snapshot permission restrictions or the file is locked by another process", src, err)
		}
		return fmt.Errorf("failed to open file %q: %w", src, err)
	}
	defer sf.Close()

	remoteSize := int64(0)
	if st, err := u.client.Stat(dst + ".part"); err == nil {
		remoteSize = st.Size()
	}
	rf, err := u.client.OpenFile(dst+".part", os.O_CREATE|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer rf.Close()

	h := sha256.New()

	if remoteSize > 0 {
		if u.debug {
			log.Debug().Str("dst", dst).Int64("resume_from", remoteSize).Msg("sftp: resume single")
		}
		if _, err := sf.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := u.hashN(h, sf, remoteSize); err != nil {
			return err
		}
		if _, err := sf.Seek(remoteSize, io.SeekStart); err != nil {
			return err
		}
		if _, err := rf.Seek(remoteSize, io.SeekStart); err != nil {
			return err
		}
	}

	copyFn := func() error {
		buf := u.bufPool.Get().([]byte)
		defer u.bufPool.Put(buf)

		mw := io.MultiWriter(rf, h)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			nr, er := sf.Read(buf)
			if nr > 0 {
				if _, ew := mw.Write(buf[:nr]); ew != nil {
					return ew
				}
				if progress != nil {
					progress(int64(nr))
				}
			}
			if er != nil {
				if errors.Is(er, io.EOF) {
					break
				}
				return er
			}
		}
		return nil
	}
	if err := utils.Retry(ctx, u.retries, 5*time.Second, copyFn); err != nil {
		return err
	}

	sum := hex.EncodeToString(h.Sum(nil))
	if err := u.client.Rename(dst+".part", dst); err != nil {
		return err
	}
	return u.writeChecksum(dst, sum)
}

func (u *sftpUploader) uploadFileChunked(ctx context.Context, src, dst string, size int64, progress func(n int64)) error {
	if err := u.ensureParent(dst); err != nil {
		return err
	}
	chunk := u.chunkSize
	if chunk <= 0 {
		chunk = defaultChunkSize
	}
	numChunks := (size + chunk - 1) / chunk

	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()

	rf, err := u.client.OpenFile(dst+".part", os.O_CREATE|os.O_WRONLY)
	if err != nil {
		return err
	}
	defer rf.Close()

	remoteSize := int64(0)
	if st, err := u.client.Stat(dst + ".part"); err == nil {
		remoteSize = st.Size()
	}
	completed := remoteSize / chunk
	if completed > numChunks {
		completed = numChunks
	}

	if u.debug {
		log.Debug().
			Str("dst", dst).
			Int64("size", size).
			Int64("chunk", chunk).
			Int64("completed_chunks", completed).
			Msg("sftp: chunked resume")
	}

	type chunkErr struct {
		idx int64
		err error
	}
	errCh := make(chan chunkErr, u.concurrent)
	wg := sync.WaitGroup{}
	sem := make(chan struct{}, u.concurrent)

	var hMu sync.Mutex
	var h hash.Hash = sha256.New()

	if completed > 0 {
		for i := int64(0); i < completed; i++ {
			off := i * chunk
			sizeToRead := min64(chunk, size-off)
			if err := u.hashRange(h, sf, off, sizeToRead); err != nil {
				return err
			}
		}
	}

	for i := int64(completed); i < numChunks; i++ {
		i := i
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int64) {
			defer wg.Done()
			defer func() { <-sem }()
			off := idx * chunk
			sizeToWrite := min64(chunk, size-off)

			do := func() error {
				buf := u.bufPool.Get().([]byte)
				defer u.bufPool.Put(buf)

				if _, err := sf.Seek(off, io.SeekStart); err != nil {
					return err
				}
				if _, err := rf.Seek(off, io.SeekStart); err != nil {
					return err
				}
				left := sizeToWrite
				for left > 0 {
					if err := ctx.Err(); err != nil {
						return err
					}
					n := int64(len(buf))
					if left < n {
						n = left
					}
					readN, er := sf.Read(buf[:n])
					if readN > 0 {
						if _, ew := rf.Write(buf[:readN]); ew != nil {
							return ew
						}
						hMu.Lock()
						_, _ = h.Write(buf[:readN])
						hMu.Unlock()
						left -= int64(readN)

						if progress != nil {
							progress(int64(readN))
						}
					}
					if er != nil && !errors.Is(er, io.EOF) && left > 0 {
						return er
					}
					if readN == 0 {
						break
					}
				}
				return nil
			}
			if err := utils.Retry(ctx, u.retries, 5*time.Second, do); err != nil {
				errCh <- chunkErr{idx: idx, err: err}
			} else {
				errCh <- chunkErr{idx: idx, err: nil}
			}
		}(i)
	}

	go func() { wg.Wait(); close(errCh) }()
	for e := range errCh {
		if e.err != nil {
			return fmt.Errorf("chunk %d failed: %w", e.idx, e.err)
		}
	}

	sum := hex.EncodeToString(h.Sum(nil))
	if err := u.client.Rename(dst+".part", dst); err != nil {
		return err
	}
	return u.writeChecksum(dst, sum)
}

func (u *sftpUploader) ensureParent(dst string) error {
	parent := filepath.ToSlash(filepath.Dir(dst))
	return u.client.MkdirAll(parent)
}

func (u *sftpUploader) writeChecksum(dst, sha256hex string) error {
	meta := dst + ".sha256"
	f, err := u.client.OpenFile(meta, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write([]byte(sha256hex + "  " + filepath.Base(dst) + "\n"))
	return err
}

func (u *sftpUploader) hashN(h hash.Hash, r io.Reader, n int64) error {
	buf := u.bufPool.Get().([]byte)
	defer u.bufPool.Put(buf)
	left := n
	for left > 0 {
		chunk := int64(len(buf))
		if left < chunk {
			chunk = left
		}
		readN, err := r.Read(buf[:chunk])
		if readN > 0 {
			if _, werr := h.Write(buf[:readN]); werr != nil {
				return werr
			}
			left -= int64(readN)
		}
		if err != nil {
			if errors.Is(err, io.EOF) && left == 0 {
				break
			}
			if left > 0 {
				return err
			}
		}
		if readN == 0 && err == nil {
			return io.ErrNoProgress
		}
	}
	return nil
}

func (u *sftpUploader) hashRange(h hash.Hash, f *os.File, off, n int64) error {
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	return u.hashN(h, f, n)
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}
