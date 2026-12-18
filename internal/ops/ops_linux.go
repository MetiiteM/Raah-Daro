//go:build linux

package ops

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const defaultSysctlPath = "/etc/sysctl.d/99-raah-daro.conf"

var (
	cpuMu     sync.Mutex
	prevTotal uint64
	prevIdle  uint64
)

func readSysctl(key string) string {
	path := filepath.Join("/proc/sys", strings.ReplaceAll(key, ".", "/"))
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func fillOSMetrics(m *SystemMetrics) {
	if memRaw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB uint64
		for _, line := range strings.Split(string(memRaw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			switch fields[0] {
			case "MemTotal:":
				totalKB, _ = strconv.ParseUint(fields[1], 10, 64)
			case "MemAvailable:":
				availKB, _ = strconv.ParseUint(fields[1], 10, 64)
			}
		}
		if totalKB > 0 {
			usedKB := totalKB
			if availKB <= totalKB {
				usedKB = totalKB - availKB
			}
			m.RAMTotalMB = (totalKB * 1024) / 1_000_000
			m.RAMUsedMB = (usedKB * 1024) / 1_000_000
			m.RAMPercent = float64(int((float64(usedKB)*1000.0/float64(totalKB))+0.5)) / 10.0
		}
	}

	if statRaw, err := os.ReadFile("/proc/stat"); err == nil {
		lines := strings.Split(string(statRaw), "\n")
		if len(lines) > 0 && strings.HasPrefix(lines[0], "cpu ") {
			fields := strings.Fields(lines[0])[1:]
			var total, idle uint64
			for i, f := range fields {
				v, _ := strconv.ParseUint(f, 10, 64)
				total += v
				if i == 3 || i == 4 { // idle + iowait
					idle += v
				}
			}
			cpuMu.Lock()
			if prevTotal > 0 && total > prevTotal {
				dt := float64(total - prevTotal)
				di := float64(idle - prevIdle)
				pct := ((dt - di) / dt) * 100.0
				if pct < 0 {
					pct = 0
				}
				if pct > 100 {
					pct = 100
				}
				m.CPUPercent = float64(int(pct*10+0.5)) / 10.0
			}
			prevTotal = total
			prevIdle = idle
			cpuMu.Unlock()
		}
	}

	if fds, err := os.ReadDir("/proc/self/fd"); err == nil {
		m.OpenFDs = len(fds)
	}
	if fd, err := unix.Socket(unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_RAW); err == nil {
		m.RawCapAvailable = true
		_ = unix.Close(fd)
	}
}

// ApplyKernelTuning writes persistent sysctl settings and activates them immediately on Linux.
func ApplyKernelTuning(dryRun bool, configPath string) (TuneResult, error) {
	if strings.TrimSpace(configPath) == "" {
		configPath = defaultSysctlPath
	}
	params := RecommendedSysctls()
	rendered := RenderSysctlConf(params)
	res := TuneResult{
		ConfigPath: configPath,
		DryRun:     dryRun,
		Rendered:   rendered,
	}
	if dryRun {
		res.AuditAfter = AuditKernel()
		return res, nil
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0755); err != nil {
		return res, fmt.Errorf("create sysctl dir: %w", err)
	}
	if err := os.WriteFile(configPath, []byte(rendered), 0644); err != nil {
		return res, fmt.Errorf("write %s: %w", configPath, err)
	}

	for _, p := range params {
		cmd := exec.Command("sysctl", "-w", p.Key+"="+p.Recommended)
		if out, err := cmd.CombinedOutput(); err != nil {
			res.Failed = append(res.Failed, fmt.Sprintf("%s (%v: %s)", p.Key, err, strings.TrimSpace(string(out))))
		} else {
			res.Applied++
		}
	}
	res.AuditAfter = AuditKernel()
	return res, nil
}

// SyncSystemClock applies a verified UTC time received from an operator-initiated HTTPS probe.
func SyncSystemClock(targetTime time.Time) error {
	if targetTime.IsZero() {
		return fmt.Errorf("invalid target time")
	}
	cmd := exec.Command("date", "-u", "-s", "@"+strconv.FormatInt(targetTime.UTC().Unix(), 10))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("set system clock failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
