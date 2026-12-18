//go:build !windows

package doctor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func checkFDLimit() CheckResult {
	var rlim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rlim); err != nil {
		return CheckResult{
			Name:    "fd_limit",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("unable to read RLIMIT_NOFILE: %v", err),
		}
	}

	if rlim.Cur < 4096 {
		return CheckResult{
			Name:       "fd_limit",
			Status:     StatusWarn,
			Summary:    fmt.Sprintf("open file descriptor soft limit is low (soft=%d hard=%d; recommend >= 65536)", rlim.Cur, rlim.Max),
			Suggestion: "Set LimitNOFILE=65536 in systemd unit or run 'ulimit -n 65536' in shell",
		}
	}

	return CheckResult{
		Name:    "fd_limit",
		Status:  StatusPass,
		Summary: fmt.Sprintf("open file descriptor limit sufficient (soft=%d hard=%d)", rlim.Cur, rlim.Max),
	}
}

func checkDiskSpace(dataDir string) CheckResult {
	probePath := dataDir
	if probePath == "" {
		probePath = "/"
	}
	if _, err := os.Stat(probePath); err != nil {
		parent := filepath.Dir(probePath)
		if _, pErr := os.Stat(parent); pErr == nil {
			probePath = parent
		} else {
			probePath = "/"
		}
	}

	var stat syscall.Statfs_t
	if err := syscall.Statfs(probePath, &stat); err != nil {
		return CheckResult{
			Name:    "disk_space",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("unable to inspect disk space for %s: %v", probePath, err),
		}
	}

	availBytes := stat.Bavail * uint64(stat.Bsize)
	availMB := availBytes / (1000 * 1000)

	if availMB < 32 {
		return CheckResult{
			Name:    "disk_space",
			Status:  StatusFail,
			Summary: fmt.Sprintf("critically low free disk space on %s (%d MB available)", probePath, availMB),
		}
	}
	if availMB < 256 {
		return CheckResult{
			Name:    "disk_space",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("low free disk space on %s (%d MB available)", probePath, availMB),
		}
	}

	return CheckResult{
		Name:    "disk_space",
		Status:  StatusPass,
		Summary: fmt.Sprintf("disk space healthy on %s (%d MB available)", probePath, availMB),
	}
}

func checkSystemClock(now time.Time) CheckResult {
	if now.Year() < 2025 {
		return CheckResult{
			Name:       "system_clock",
			Status:     StatusFail,
			Summary:    fmt.Sprintf("system clock appears severely skewed (%s); pairing expiration and TLS certificates will fail", now.Format(time.RFC3339)),
			Suggestion: "Check clock and NTP sync manually with: timedatectl status",
		}
	}

	// Read-only check for systemd-timesyncd state file first
	if _, err := os.Stat("/run/systemd/timesync/synchronized"); err == nil {
		return CheckResult{
			Name:    "system_clock",
			Status:  StatusPass,
			Summary: fmt.Sprintf("UTC clock appears healthy and NTP synchronized (%s)", now.Format("2006-01-02 15:04:05 UTC")),
		}
	}

	// Optional read-only timedatectl inspection (never modifies NTP settings)
	if path, err := exec.LookPath("timedatectl"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		out, cmdErr := exec.CommandContext(ctx, path, "show", "-p", "NTPSynchronized", "--value").Output()
		cancel()
		if cmdErr == nil {
			val := strings.TrimSpace(string(out))
			if val == "yes" {
				return CheckResult{
					Name:    "system_clock",
					Status:  StatusPass,
					Summary: fmt.Sprintf("UTC clock synchronized via NTP (%s)", now.Format("2006-01-02 15:04:05 UTC")),
				}
			}
			if val == "no" {
				return CheckResult{
					Name:       "system_clock",
					Status:     StatusWarn,
					Summary:    "system clock reports NTP not synchronized; pairing code TTL checks across servers may drift",
					Suggestion: "Inspect manually with: timedatectl status",
				}
			}
		}
	}

	return CheckResult{
		Name:    "system_clock",
		Status:  StatusPass,
		Summary: fmt.Sprintf("UTC clock sanity check passed (%s)", now.Format("2006-01-02 15:04:05 UTC")),
	}
}

func checkNetworkHints() CheckResult {
	ccBytes, ccErr := os.ReadFile("/proc/sys/net/ipv4/tcp_congestion_control")
	if ccErr != nil {
		return CheckResult{
			Name:    "network_tuning_hint",
			Status:  StatusInfo,
			Summary: "kernel TCP congestion settings unavailable in this environment",
		}
	}

	cc := strings.TrimSpace(string(ccBytes))
	qdisc := "unknown"
	if qBytes, err := os.ReadFile("/proc/sys/net/core/default_qdisc"); err == nil {
		qdisc = strings.TrimSpace(string(qBytes))
	}

	if cc == "bbr" {
		return CheckResult{
			Name:    "network_tuning_hint",
			Status:  StatusPass,
			Summary: fmt.Sprintf("TCP congestion control is BBR (qdisc=%s); no kernel change needed", qdisc),
		}
	}

	return CheckResult{
		Name:       "network_tuning_hint",
		Status:     StatusInfo,
		Summary:    fmt.Sprintf("current TCP congestion control is %q (qdisc=%s); BBR often improves international tunnel throughput (never applied automatically)", cc, qdisc),
		Suggestion: "Optional manual tuning: sysctl -w net.core.default_qdisc=fq && sysctl -w net.ipv4.tcp_congestion_control=bbr",
	}
}
