package cygwin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/spf13/cobra"
)

const (
	cygwinURL = "https://www.cygwin.com/setup-x86_64.exe"
	mirrorURL = "https://mirrors.kernel.org/sourceware/cygwin/"
)

func newInstallCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "install",
		Short: "Install Cygwin with required tools",
		Run: func(cmd *cobra.Command, args []string) {

			if runtime.GOOS != "windows" {
				fmt.Println(" Only supported on Windows")
				return
			}

			fmt.Println("==== backupsys Cygwin Installer ====")

			// Step 1: Check existing installation
			ok := checkExistingInstall()
			if ok {
				fmt.Println(" Cygwin already installed with all required tools")
				fmt.Println(" Skipping installation")
				return
			}

			//  Step 2: Download installer
			installer, err := downloadWithRetry(cygwinURL, 3)
			if err != nil {
				exit("Download failed", err)
			}

			//  Step 3: Install
			err = installCygwin(installer)
			if err != nil {
				exit("Installation failed", err)
			}

			// Step 4: Verify
			err = verifyInstall()
			if err != nil {
				exit("Verification failed", err)
			}

			// Step 5: Init
			err = initializeCygwin()
			if err != nil {
				exit("Initialization failed", err)
			}

			addToPath()
			fmt.Println(" Cygwin installed and ready")
		},
	}
}

func downloadWithRetry(url string, retries int) (string, error) {
	tmpFile := filepath.Join(os.TempDir(), "cygwin-setup.exe")

	for i := 1; i <= retries; i++ {
		fmt.Printf("Downloading installer (attempt %d)...\n", i)

		err := downloadFile(url, tmpFile)
		if err == nil {
			return tmpFile, nil
		}

		fmt.Println("Retrying...", err)
		time.Sleep(2 * time.Second)
	}

	return "", errors.New("failed after retries")
}

func downloadFile(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("bad response: %s", resp.Status)
	}

	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	var downloaded int64
	total := resp.ContentLength
	buf := make([]byte, 32*1024)

	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
			downloaded += int64(n)

			if total > 0 {
				fmt.Printf("\rProgress: %.2f%%", float64(downloaded)/float64(total)*100)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
	}

	fmt.Println("\nDownload complete")
	return nil
}

func installCygwin(installer string) error {
	fmt.Println("Installing Cygwin...")

	cacheDir := filepath.Join(os.TempDir(), "cygwin-cache")
	os.MkdirAll(cacheDir, 0755)

	packages := "openssh,rsync,sshpass"

	cmd := exec.Command(installer,
		"-q",
		"-B",
		"-n",
		"-N",
		"-R", installDir,
		"-l", cacheDir,
		"-s", mirrorURL,
		"-P", packages,
	)

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func verifyInstall() error {
	fmt.Println("Verifying installation...")

	required := []string{
		"rsync.exe",
		"ssh.exe",
		"sshpass.exe",
		"bash.exe",
	}

	for _, bin := range required {
		path := filepath.Join(installDir, "bin", bin)
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("missing: %s", bin)
		}
		fmt.Println("✔ Found:", bin)
	}

	return nil
}

func initializeCygwin() error {
	fmt.Println("Initializing Cygwin...")

	bash := filepath.Join(installDir, "bin", "bash.exe")

	cmd := exec.Command(bash, "--login", "-c", "echo initialized")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	return cmd.Run()
}

func addToPath() {
	fmt.Println("Adding Cygwin to PATH...")

	path := installDir + "\\bin"

	cmd := exec.Command("setx", "PATH", "%PATH%;"+path)
	cmd.Run()

	fmt.Println("⚠️ Restart terminal to use PATH")
}

func exit(msg string, err error) {
	fmt.Println("❌", msg+":", err)
	os.Exit(1)
}
