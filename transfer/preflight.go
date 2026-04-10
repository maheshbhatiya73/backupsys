package transfer

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/ssh"
)

func Preflight(ctx context.Context, p NewParams, dstBase string) error {
	method := strings.ToLower(p.Method)

	addr := fmt.Sprintf("%s:%d", p.Host, p.Port)
	if err := tcpReachable(ctx, addr); err != nil {
		return fmt.Errorf("tcp connect failed to %s: %w", addr, err)
	}

	remoteBase := dstBase
	if remoteBase == "" {
		remoteBase = p.BasePath
	}
	if remoteBase == "" {
		remoteBase = "."
	}

	// For SFTP method, use SFTP-based validation
	if method == "sftp" {
		return preflightSFTP(ctx, p, remoteBase)
	}

	// For rsync method, try SSH-based validation first, fall back to SFTP if server only allows SFTP
	if method == "rsync" {
		err := preflightRsync(ctx, p, remoteBase)
		if err != nil {
			// Check if error indicates server only allows SFTP
			errStr := strings.ToLower(err.Error())
			if strings.Contains(errStr, "sftp connections only") ||
				strings.Contains(errStr, "this service allows sftp") ||
				strings.Contains(errStr, "sftp only") ||
				strings.Contains(errStr, "allows sftp connections only") {
				log.Warn().
					Str("host", p.Host).
					Msg("preflight: server only allows SFTP connections, using SFTP-based validation")
				// Fall back to SFTP-based validation
				return preflightSFTP(ctx, p, remoteBase)
			}
			return err
		}
		return nil
	}

	return fmt.Errorf("unsupported method %q: only \"rsync\" and \"sftp\" are supported by this preflight", p.Method)
}

func preflightSFTP(ctx context.Context, p NewParams, remoteBase string) error {
	testName := fmt.Sprintf(".preflight_%d", rand.New(rand.NewSource(time.Now().UnixNano())).Int63())
	testPath := filepath.ToSlash(filepath.Join(remoteBase, testName))

	log.Debug().
		Str("host", p.Host).
		Int("port", p.Port).
		Str("remoteBase", remoteBase).
		Msg("preflight: validating remote write access via SFTP")

	// Create SSH connection
	cfg := &ssh.ClientConfig{
		User:            p.User,
		Auth:            []ssh.AuthMethod{ssh.Password(p.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}
	addr := fmt.Sprintf("%s:%d", p.Host, p.Port)
	sshClient, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return fmt.Errorf("ssh connection failed: %w", err)
	}
	defer sshClient.Close()

	// Create SFTP client
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return fmt.Errorf("sftp client creation failed: %w", err)
	}
	defer sftpClient.Close()

	// Test write access by creating a test file
	testFile, err := sftpClient.Create(testPath)
	if err != nil {
		// Try to create parent directory first
		if err := sftpClient.MkdirAll(remoteBase); err != nil {
			return fmt.Errorf("failed to create remote directory %q: %w", remoteBase, err)
		}
		// Try again
		testFile, err = sftpClient.Create(testPath)
		if err != nil {
			return fmt.Errorf("failed to create test file %q: %w", testPath, err)
		}
	}

	// Write a small test
	testContent := []byte("preflight test")
	if _, err := testFile.Write(testContent); err != nil {
		testFile.Close()
		return fmt.Errorf("failed to write to test file: %w", err)
	}
	testFile.Close()

	// Remove the test file
	if err := sftpClient.Remove(testPath); err != nil {
		log.Warn().Err(err).Str("path", testPath).Msg("preflight: failed to remove test file")
	}

	log.Info().
		Str("host", p.Host).
		Int("port", p.Port).
		Str("remoteBase", remoteBase).
		Msg("preflight: SFTP write access validated")
	return nil
}

func preflightRsync(ctx context.Context, p NewParams, remoteBase string) error {
	sshpassPath, sshBin, rsyncPath, err := validateLocalBinaries(p.BaseInstallPath)
	if err != nil {
		return err
	}

	testName := fmt.Sprintf(".preflight_%d", rand.New(rand.NewSource(time.Now().UnixNano())).Int63())
	testPath := filepath.ToSlash(filepath.Join(remoteBase, testName))

	fmt.Println("target server password is ", p.Password)
	sshArgs := []string{
		"-p", p.Password,
		sshBin,
		"-p", strconv.Itoa(p.Port),
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "PreferredAuthentications=password",
		"-o", "PubkeyAuthentication=no",
		fmt.Sprintf("%s@%s", p.User, p.Host),
		fmt.Sprintf(`mkdir -p %q && touch %q && rm -f %q`, remoteBase, testPath, testPath),
	}

	log.Debug().
		Str("sshpass", sshpassPath).
		Str("ssh", sshBin).
		Str("rsync", rsyncPath).
		Str("host", p.Host).
		Int("port", p.Port).
		Str("remoteBase", remoteBase).
		Msg("preflight: validating remote write access via SSH")

	if out, err := exec.CommandContext(ctx, sshpassPath, sshArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("remote write validation failed: %w\n%s", err, string(out))
	}

	log.Info().
		Str("host", p.Host).
		Int("port", p.Port).
		Str("remoteBase", remoteBase).
		Msg("preflight: rsync prerequisites validated")
	return nil
}

func validateLocalBinaries(basePath string) (sshpassPath, sshBin, rsyncPath string, err error) {
	// First, try to find binaries in BASE_PATH locations if basePath is provided
	if basePath != "" {
		// Check BASE_PATH/bin/cygwin64/bin first (common Cygwin installation location)
		cygwinBinPath := filepath.Join(basePath, "bin", "cygwin64", "bin")
		if _, statErr := os.Stat(cygwinBinPath); statErr == nil {
			sshpassExePath := filepath.Join(cygwinBinPath, "sshpass.exe")
			if _, statErr := os.Stat(sshpassExePath); statErr == nil {
				sshpassPath = sshpassExePath
			}

			rsyncExePath := filepath.Join(cygwinBinPath, "rsync.exe")
			if _, statErr := os.Stat(rsyncExePath); statErr == nil {
				rsyncPath = rsyncExePath
			}
		}

		// Also check BASE_PATH/bin (direct bin folder)
		if sshpassPath == "" || rsyncPath == "" {
			baseBinPath := filepath.Join(basePath, "bin")
			if sshpassPath == "" {
				sshpassExePath := filepath.Join(baseBinPath, "sshpass.exe")
				if _, statErr := os.Stat(sshpassExePath); statErr == nil {
					sshpassPath = sshpassExePath
				}
			}

			if rsyncPath == "" {
				rsyncExePath := filepath.Join(baseBinPath, "rsync.exe")
				if _, statErr := os.Stat(rsyncExePath); statErr == nil {
					rsyncPath = rsyncExePath
				}
			}
		}
	}

	// If not found in BASE_PATH, try PATH
	if sshpassPath == "" {
		sshpassPath, err = exec.LookPath("sshpass")
		if err != nil {
			return "", "", "", errors.New(`sshpass not found in PATH or BASE_PATH/bin/cygwin64/bin. Please install it first (e.g., Cygwin "sshpass" or your distro's package).`)
		}
	}

	if rsyncPath == "" {
		rsyncPath, err = exec.LookPath("rsync")
		if err != nil {
			return "", "", "", errors.New(`rsync not found in PATH or BASE_PATH/bin/cygwin64/bin. Please install it (e.g., Cygwin "rsync" or your distro's package).`)
		}
	}

	if env := strings.TrimSpace(os.Getenv("SSH_BIN")); env != "" {
		if _, statErr := os.Stat(env); statErr == nil {
			return sshpassPath, env, rsyncPath, nil
		}
		return "", "", "", fmt.Errorf("SSH_BIN is set to %q but not found on disk", env)
	}

	if runtime.GOOS == "windows" {
		if basePath != "" {
			// Standard: BASE_PATH/Cygwin/bin/ssh.exe
			sshPath := filepath.Join(basePath, "Cygwin", "bin", "ssh.exe")
			if _, err := os.Stat(sshPath); err == nil {
				return sshpassPath, sshPath, rsyncPath, nil
			}

			// Alternative: BASE_PATH/bin/ssh.exe (if you bundle differently)
			altPath := filepath.Join(basePath, "bin", "ssh.exe")
			if _, err := os.Stat(altPath); err == nil {
				return sshpassPath, altPath, rsyncPath, nil
			}
		}

		// Final fallback (your standard install)
		winDefault := `C:\backupsys\Cygwin\bin\ssh.exe`
		if _, err := os.Stat(winDefault); err != nil {
			return "", "", "", fmt.Errorf(
				"ssh.exe not found. Checked BASE_PATH and default path %s. Install Cygwin or set SSH_BIN env",
				winDefault,
			)
		}

		return sshpassPath, winDefault, rsyncPath, nil
	}

	sshFromPath, err := exec.LookPath("ssh")
	if err != nil {
		return "", "", "", errors.New(`ssh not found in PATH. Please install OpenSSH client.`)
	}
	return sshpassPath, sshFromPath, rsyncPath, nil
}

func tcpReachable(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	_ = c.Close()
	return nil
}
