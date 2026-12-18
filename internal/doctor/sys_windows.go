//go:build windows

package doctor

import (
	"fmt"
	"time"
)

func checkFDLimit() CheckResult {
	return CheckResult{
		Name:    "fd_limit",
		Status:  StatusInfo,
		Summary: "RLIMIT_NOFILE check is applicable on Linux/Unix hosts",
	}
}

func checkDiskSpace(_ string) CheckResult {
	return CheckResult{
		Name:    "disk_space",
		Status:  StatusInfo,
		Summary: "POSIX statfs disk check skipped on Windows build",
	}
}

func checkSystemClock(now time.Time) CheckResult {
	if now.Year() < 2025 {
		return CheckResult{
			Name:    "system_clock",
			Status:  StatusFail,
			Summary: fmt.Sprintf("system clock appears skewed (%s)", now.Format(time.RFC3339)),
		}
	}
	return CheckResult{
		Name:    "system_clock",
		Status:  StatusPass,
		Summary: fmt.Sprintf("UTC clock sanity check passed (%s)", now.Format("2006-01-02 15:04:05 UTC")),
	}
}

func checkNetworkHints() CheckResult {
	return CheckResult{
		Name:    "network_tuning_hint",
		Status:  StatusInfo,
		Summary: "Linux BBR sysctl hints apply on Linux tunnel hosts",
	}
}
