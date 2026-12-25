//go:build !linux

package cli

func ensureCaptureAccess(string) error { return nil }

func tcpdumpDeniesHiddenHome() bool { return false }
