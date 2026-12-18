package menu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ServiceRunner abstracts host init/systemd control so menu operations stay testable and decoupled.
type ServiceRunner interface {
	Available() bool
	IsActive(unit string) string
	IsEnabled(unit string) string
	Control(action, unit string) error
	JournalTail(unit string, lines int) (string, error)
}

// SystemdRunner invokes systemctl and journalctl when present on Linux hosts.
type SystemdRunner struct {
	Timeout time.Duration
}

// Available reports whether systemctl is installed in PATH on Linux.
func (s SystemdRunner) Available() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := exec.LookPath("systemctl")
	return err == nil
}

func (s SystemdRunner) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 15 * time.Second
}

// IsActive returns systemctl is-active output (active, inactive, activating, failed, or unavailable).
func (s SystemdRunner) IsActive(unit string) string {
	if !s.Available() {
		return "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	state := strings.TrimSpace(string(out))
	if state == "" {
		return "unknown"
	}
	return state
}

// IsEnabled returns systemctl is-enabled output cleanly.
func (s SystemdRunner) IsEnabled(unit string) string {
	if !s.Available() {
		return "unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-enabled", unit).Output()
	state := strings.TrimSpace(string(out))
	if state == "" {
		return "disabled"
	}
	return state
}

// Control executes an allowlisted systemctl action against unit.
func (s SystemdRunner) Control(action, unit string) error {
	if !s.Available() {
		return errors.New("systemctl is not available on this host")
	}
	switch action {
	case "start", "stop", "restart", "enable", "disable":
	case "daemon-reload":
		ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
		defer cancel()
		cmd := exec.CommandContext(ctx, "systemctl", "daemon-reload")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl daemon-reload failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	default:
		return fmt.Errorf("unsupported systemd action %q", action)
	}

	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", action, unit)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(buf.String())
		if msg != "" {
			return fmt.Errorf("systemctl %s %s: %v (%s)", action, unit, err, msg)
		}
		return fmt.Errorf("systemctl %s %s: %w", action, unit, err)
	}
	return nil
}

// JournalTail reads the most recent lines from systemd journal for unit.
func (s SystemdRunner) JournalTail(unit string, lines int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("journalctl is only supported on Linux")
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return "", errors.New("journalctl is not installed on this host")
	}
	if lines <= 0 {
		lines = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout())
	defer cancel()
	out, err := exec.CommandContext(ctx, "journalctl", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager").CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("journalctl -u %s: %w", unit, err)
	}
	return string(out), nil
}
