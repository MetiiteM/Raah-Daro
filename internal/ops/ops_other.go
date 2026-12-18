//go:build !linux

package ops

import (
	"fmt"
	"time"
)

func readSysctl(string) string {
	return ""
}

func fillOSMetrics(*SystemMetrics) {}

// ApplyKernelTuning reports dry-run compatibility on non-Linux systems.
func ApplyKernelTuning(dryRun bool, configPath string) (TuneResult, error) {
	params := RecommendedSysctls()
	res := TuneResult{
		ConfigPath: configPath,
		DryRun:     dryRun,
		Rendered:   RenderSysctlConf(params),
		AuditAfter: AuditKernel(),
	}
	if !dryRun {
		return res, fmt.Errorf("kernel sysctl tuning is supported on Linux only")
	}
	return res, nil
}

// SyncSystemClock is only supported on Linux servers.
func SyncSystemClock(time.Time) error {
	return fmt.Errorf("system clock adjustment is supported on Linux only")
}
