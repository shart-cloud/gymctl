package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

func newInitCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize gymctl: download exercises, install tools, and verify system",
		// Override PersistentPreRunE so setupTasksDirectory() doesn't run
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			out := cmd.OutOrStdout()

			ColorHeader.Fprintln(out, "🚀 Initializing gymctl")
			fmt.Fprintln(out)

			// Step 1: Create ~/.gym
			gymDir, err := resolveGymDir()
			if err != nil {
				return fmt.Errorf("resolve gym dir: %w", err)
			}
			if err := os.MkdirAll(gymDir, 0755); err != nil {
				return fmt.Errorf("create gym dir: %w", err)
			}
			ColorSuccess.Fprintf(out, "%s Created %s\n", IconSuccess, gymDir)

			// Prepend ~/.gym/bin to current process PATH so tools
			// installed below are visible to the system checks.
			binDir := filepath.Join(gymDir, "bin")
			os.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

			// Step 2: Download exercises
			tasksPath := filepath.Join(gymDir, "tasks")
			if err := initDownloadExercises(out, tasksPath, force); err != nil {
				return err
			}

			// Step 3: Install kind
			if err := initInstallKind(out, gymDir); err != nil {
				// Non-fatal — just warn
				ColorWarning.Fprintf(out, "%s Could not install kind: %v\n", IconWarning, err)
			}

			// Step 4: Ensure ~/.gym/bin is in PATH
			if err := initEnsurePath(out, gymDir); err != nil {
				ColorWarning.Fprintf(out, "%s Could not configure PATH: %v\n", IconWarning, err)
			}

			// Step 5: System checks
			fmt.Fprintln(out)
			ColorBold.Fprintln(out, "System checks:")
			hasFailures := runSystemChecks(out, ctx)

			// Step 6: Summary
			fmt.Fprintln(out)
			if hasFailures {
				ColorWarning.Fprintln(out, "⚠ gymctl initialized with warnings. Review the checks above.")
			} else {
				ColorSuccess.Fprintln(out, "✅ gymctl is ready! Run 'gymctl list' to see available exercises.")
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Re-download exercises even if already present")
	return cmd
}

// initDownloadExercises downloads exercises, skipping if already present (unless force).
func initDownloadExercises(out io.Writer, tasksPath string, force bool) error {
	if !force {
		if entries, err := os.ReadDir(tasksPath); err == nil && len(entries) > 0 {
			ColorSuccess.Fprintf(out, "%s Exercises already installed (%d exercises)\n", IconSuccess, len(entries))
			tasksDir = tasksPath
			return nil
		}
	}

	// Remove existing dir when forcing
	if force {
		os.RemoveAll(tasksPath)
	}

	if err := downloadExercises(tasksPath); err != nil {
		return err
	}

	entries, _ := os.ReadDir(tasksPath)
	ColorSuccess.Fprintf(out, "%s Downloaded exercises (%d exercises)\n", IconSuccess, len(entries))
	return nil
}

// initInstallKind downloads kind to ~/.gym/bin if not already in PATH.
func initInstallKind(out io.Writer, gymDir string) error {
	// Check if kind is already available
	if _, err := exec.LookPath("kind"); err == nil {
		cmd := exec.Command("kind", "version")
		if verOut, err := cmd.Output(); err == nil {
			ColorSuccess.Fprintf(out, "%s kind already installed (%s)\n", IconSuccess, firstLine(string(verOut)))
			return nil
		}
	}

	goos := runtime.GOOS
	goarch := runtime.GOARCH
	binary := "kind"
	if goos == "windows" {
		binary = "kind.exe"
	}

	url := fmt.Sprintf("https://github.com/kubernetes-sigs/kind/releases/latest/download/kind-%s-%s", goos, goarch)
	binDir := filepath.Join(gymDir, "bin")
	destFile := filepath.Join(binDir, binary)

	var dlErr error
	dlErr = WithSpinner("Installing kind", func() error {
		if err := os.MkdirAll(binDir, 0755); err != nil {
			return fmt.Errorf("create bin dir: %w", err)
		}

		resp, err := http.Get(url)
		if err != nil {
			return fmt.Errorf("download kind: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("download kind: HTTP %d", resp.StatusCode)
		}

		f, err := os.OpenFile(destFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
		if err != nil {
			return fmt.Errorf("create kind binary: %w", err)
		}
		defer f.Close()

		if _, err := io.Copy(f, resp.Body); err != nil {
			return fmt.Errorf("write kind binary: %w", err)
		}
		return nil
	})

	if dlErr != nil {
		return dlErr
	}

	return nil
}

// initEnsurePath adds ~/.gym/bin to the user's PATH if not already present.
func initEnsurePath(out io.Writer, gymDir string) error {
	binDir := filepath.Join(gymDir, "bin")

	if err := os.MkdirAll(binDir, 0755); err != nil {
		return fmt.Errorf("create bin dir: %w", err)
	}

	// Check if already in current PATH
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if pathsEqual(p, binDir) {
			ColorSuccess.Fprintf(out, "%s %s is already in PATH\n", IconSuccess, binDir)
			return nil
		}
	}

	if runtime.GOOS == "windows" {
		return ensurePathWindows(out, binDir)
	}
	return ensurePathUnix(out, binDir)
}

// ensurePathUnix appends an export line to the user's shell rc file.
func ensurePathUnix(out io.Writer, binDir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home dir: %w", err)
	}

	rcFile := shellRCFile(home)
	exportLine := `export PATH="$HOME/.gym/bin:$PATH"`

	// Check if rc file already contains the entry
	if data, err := os.ReadFile(rcFile); err == nil {
		if strings.Contains(string(data), ".gym/bin") {
			ColorSuccess.Fprintf(out, "%s PATH already configured in %s\n", IconSuccess, rcFile)
			return nil
		}
	}

	f, err := os.OpenFile(rcFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("open %s: %w", rcFile, err)
	}
	defer f.Close()

	if _, err := fmt.Fprintf(f, "\n# Added by gymctl\n%s\n", exportLine); err != nil {
		return fmt.Errorf("write to %s: %w", rcFile, err)
	}

	ColorSuccess.Fprintf(out, "%s Added %s to PATH in %s\n", IconSuccess, binDir, rcFile)
	ColorInfo.Fprintf(out, "  %s Restart your shell or run: source %s\n", IconInfo, rcFile)
	return nil
}

// ensurePathWindows adds binDir to the persistent user PATH via PowerShell.
func ensurePathWindows(out io.Writer, binDir string) error {
	script := fmt.Sprintf(`
$binDir = '%s'
$currentPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($currentPath -split ';' | Where-Object { $_ -eq $binDir }) {
    Write-Output 'ALREADY_SET'
} else {
    if ($currentPath) {
        $newPath = "$currentPath;$binDir"
    } else {
        $newPath = $binDir
    }
    [Environment]::SetEnvironmentVariable('Path', $newPath, 'User')
    Write-Output 'ADDED'
}`, binDir)

	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("modify user PATH: %w", err)
	}

	result := strings.TrimSpace(string(output))
	switch result {
	case "ALREADY_SET":
		ColorSuccess.Fprintf(out, "%s %s is already in user PATH\n", IconSuccess, binDir)
	default:
		ColorSuccess.Fprintf(out, "%s Added %s to user PATH\n", IconSuccess, binDir)
		ColorInfo.Fprintf(out, "  %s Restart your terminal for the change to take effect\n", IconInfo)
	}
	return nil
}

// shellRCFile returns the appropriate shell rc file path for the current user.
func shellRCFile(home string) string {
	shell := os.Getenv("SHELL")
	switch {
	case strings.Contains(shell, "zsh"):
		return filepath.Join(home, ".zshrc")
	case strings.Contains(shell, "bash"):
		if runtime.GOOS == "darwin" {
			// macOS: bash reads .bash_profile for login shells
			profile := filepath.Join(home, ".bash_profile")
			if _, err := os.Stat(profile); err == nil {
				return profile
			}
		}
		return filepath.Join(home, ".bashrc")
	default:
		return filepath.Join(home, ".profile")
	}
}

// pathsEqual compares two paths, case-insensitive on Windows.
func pathsEqual(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// runSystemChecks runs diagnostic checks and prints results. Returns true if any check failed.
func runSystemChecks(out io.Writer, ctx context.Context) bool {
	spinner := NewSpinnerManager()
	checks := getSystemChecks()
	hasFailures := false

	for _, check := range checks {
		spinner.Start(fmt.Sprintf("Checking %s", check.Name))
		passed, message, fix := check.Check(ctx)
		spinner.Stop()

		if passed {
			fmt.Fprintf(out, "%s %s",
				ColorSuccess.Sprint(IconSuccess),
				check.Name)
			if message != "" {
				ColorDim.Fprintf(out, " (%s)", message)
			}
			fmt.Fprintln(out)
		} else {
			hasFailures = true
			fmt.Fprintf(out, "%s %s",
				ColorWarning.Sprint(IconWarning),
				check.Name)
			if message != "" {
				ColorDim.Fprintf(out, " (%s)", message)
			}
			fmt.Fprintln(out)
			if fix != "" {
				ColorInfo.Fprintf(out, "  └─ %s\n", fix)
			}
		}
	}

	return hasFailures
}
