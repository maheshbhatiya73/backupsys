package integrity

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Result struct {
	File     string // resolved absolute or baseDir-relative path attempted
	Expected string // expected hex from sum file
	Got      string // computed hex (empty if compute failed)
	Match    bool   // Expected == Got and no error
	Err      error
}

type progressReader struct {
	r        io.Reader
	report   func(n int64) // may be nil
	total    int64
	reported int64
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 && p.report != nil {
		p.report(int64(n))
		p.reported += int64(n)
	}
	return n, err
}

func FileSHA256(path string) (string, error) {
	return FileSHA256WithProgress(context.Background(), path, 8*1024*1024, nil)
}

func FileSHA256WithProgress(ctx context.Context, path string, bufSize int, onProgress func(n int64)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	pr := &progressReader{r: f, report: onProgress}

	buf := make([]byte, bufSize)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := pr.Read(buf)
		if n > 0 {
			if _, werr := h.Write(buf[:n]); werr != nil {
				return "", werr
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", rerr
		}
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func ValidateChecksumFile(
	ctx context.Context,
	checksumFile string,
	baseDir string,
	strict bool,
	onProgress func(file string, doneBytes, totalBytes int64),
) ([]Result, error) {
	sf, err := os.Open(checksumFile)
	if err != nil {
		return nil, err
	}
	defer sf.Close()

	sc := bufio.NewScanner(sf)
	const maxLine = 1024 * 1024
	buf := make([]byte, 64*1024)
	sc.Buffer(buf, maxLine)

	var results []Result
	lineNum := 0

	for sc.Scan() {
		lineNum++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) < 66 {
			res := Result{Err: fmt.Errorf("malformed checksum line %d: too short", lineNum)}
			results = append(results, res)
			if strict {
				return results, res.Err
			}
			continue
		}

		hashHex := strings.TrimSpace(line[:64])
		if !isHex64(hashHex) {
			res := Result{Err: fmt.Errorf("line %d: not a valid 64-char hex digest", lineNum)}
			results = append(results, res)
			if strict {
				return results, res.Err
			}
			continue
		}

		rest := strings.TrimSpace(line[64:])
		if len(rest) < 2 || !strings.HasPrefix(rest, "") {
		}

		rest = strings.TrimLeft(rest, " ")
		if strings.HasPrefix(rest, "*") {
			rest = rest[1:] // drop binary marker
		}
		filename := strings.TrimSpace(rest)
		if filename == "" {
			res := Result{Expected: hashHex, Err: fmt.Errorf("line %d: missing filename", lineNum)}
			results = append(results, res)
			if strict {
				return results, res.Err
			}
			continue
		}

		var filePath string
		if filepath.IsAbs(filename) {
			filePath = filename
		} else {
			filePath = filepath.Join(baseDir, filename)
		}

		var total int64
		if st, e := os.Stat(filePath); e == nil && st.Mode().IsRegular() {
			total = st.Size()
		}

		var processed int64
		got, herr := FileSHA256WithProgress(ctx, filePath, 8*1024*1024, func(n int64) {
			processed += n
			if onProgress != nil {
				onProgress(filename, processed, total)
			}
		})

		res := Result{
			File:     filePath,
			Expected: hashHex,
			Got:      got,
			Match:    herr == nil && strings.EqualFold(got, hashHex),
			Err:      herr,
		}
		results = append(results, res)
	}

	if err := sc.Err(); err != nil {
		return results, err
	}
	return results, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}
