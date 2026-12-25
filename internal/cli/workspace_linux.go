package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Ubuntu's tcpdump profile denies reads below hidden home directories,
// including captures in ~/.gym. AppArmor checks the resolved path.
func ensureCaptureAccess(workDir string) error {
	if !tcpdumpDeniesHiddenHome() {
		return nil
	}
	for _, file := range listWorkspaceArtifacts(workDir) {
		switch strings.ToLower(filepath.Ext(file)) {
		case ".pcap", ".pcapng", ".cap":
			gymDir, err := resolveGymDir()
			if err != nil {
				return err
			}
			return relocateWorkspaces(gymDir)
		}
	}
	return nil
}

func tcpdumpDeniesHiddenHome() bool {
	enabled, err := os.ReadFile("/sys/module/apparmor/parameters/enabled")
	if err != nil || strings.TrimSpace(string(enabled)) != "Y" {
		return false
	}
	profile, err := os.ReadFile("/etc/apparmor.d/usr.bin.tcpdump")
	return err == nil && strings.Contains(string(profile), "deny @{HOME}/.*/**")
}

// Exchange the existing directory and its compatibility link atomically.
// Open shells keep their working directory and old absolute paths stay valid.
func relocateWorkspaces(gymDir string) error {
	old := filepath.Join(gymDir, "workdir")
	info, err := os.Lstat(old)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a workspace directory", old)
	}
	dst := captureWorkspaces(gymDir)
	parent := filepath.Dir(dst)
	if err := os.Mkdir(parent, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("create private workspace directory: %w", err)
	}
	if err := checkWorkspaceParent(parent); err != nil {
		return err
	}
	// An empty directory left by an interrupted or cleaned-up run is safe to
	// drop. Remove refuses anything that still holds files.
	if info, err := os.Lstat(dst); err == nil && info.IsDir() {
		_ = os.Remove(dst)
	}
	// Reserve the destination without overwriting anything. The link will be
	// at old after the exchange, pointing to the directory now at dst.
	if err := os.Symlink(dst, dst); err != nil {
		if target, readErr := os.Readlink(old); readErr == nil && target == dst {
			return nil
		}
		if os.IsExist(err) {
			return fmt.Errorf("%s already holds files, so workspaces cannot move there for tcpdump; move it aside and retry", dst)
		}
		return fmt.Errorf("reserve capture workspace location: %w", err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, old, unix.AT_FDCWD, dst, unix.RENAME_EXCHANGE); err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("move workspaces for tcpdump: %w", err)
	}
	return nil
}
