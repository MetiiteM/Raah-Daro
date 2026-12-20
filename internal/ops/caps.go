package ops

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const rawCapsSpec = "cap_net_raw,cap_net_admin+eip"
const systemdRawCapsLine = "AmbientCapabilities=CAP_NET_RAW CAP_NET_ADMIN"
const systemdBoundCapsLine = "CapabilityBoundingSet=CAP_NET_BIND_SERVICE CAP_NET_RAW CAP_NET_ADMIN"

// CheckRawCapabilities checks whether the running binary/process has CAP_NET_RAW
// (and CAP_NET_ADMIN) capability needed for asymmetric-quic, icmp, and l3tun.
func CheckRawCapabilities() (bool, string) {
	if runtime.GOOS != "linux" {
		return false, "CAP_NET_RAW is Linux-only"
	}
	if os.Geteuid() == 0 {
		return true, "running as root (full raw socket access)"
	}
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "CapEff:") {
				hexStr := strings.TrimSpace(strings.TrimPrefix(line, "CapEff:"))
				if len(hexStr) > 0 {
					var val uint64
					if _, serr := fmt.Sscanf(hexStr, "%x", &val); serr == nil {
						const capNetRaw = 1 << 13
						if val&capNetRaw != 0 {
							return true, "CAP_NET_RAW active in effective set"
						}
					}
				}
			}
		}
	}
	binPath := ResolveRaahDaroBinary()
	if binPath != "" {
		if getcapPath, err := exec.LookPath("getcap"); err == nil {
			if out, cerr := exec.Command(getcapPath, binPath).CombinedOutput(); cerr == nil {
				s := strings.ToLower(string(out))
				if strings.Contains(s, "cap_net_raw") {
					return true, strings.TrimSpace(string(out))
				}
			}
		}
	}
	return false, "CAP_NET_RAW missing (enable in Manage -> System or Settings -> Backup & System)"
}

// ResolveRaahDaroBinary returns /usr/local/bin/raah-daro if present, else os.Executable().
func ResolveRaahDaroBinary() string {
	const std = "/usr/local/bin/raah-daro"
	if st, err := os.Stat(std); err == nil && !st.IsDir() {
		return std
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return ""
}

// EnableRawCapabilities applies cap_net_raw,cap_net_admin+eip to binaryPath and updates
// AmbientCapabilities/CapabilityBoundingSet inside existing systemd unitPaths.
func EnableRawCapabilities(binaryPath string, unitPaths []string) error {
	if strings.TrimSpace(binaryPath) == "" {
		binaryPath = ResolveRaahDaroBinary()
	}
	if binaryPath == "" {
		return errors.New("raah-daro binary path not found")
	}
	if runtime.GOOS == "linux" {
		if setcapPath, err := exec.LookPath("setcap"); err == nil {
			if out, cerr := exec.Command(setcapPath, rawCapsSpec, binaryPath).CombinedOutput(); cerr != nil {
				return fmt.Errorf("setcap failed: %w (%s)", cerr, strings.TrimSpace(string(out)))
			}
		} else {
			return errors.New("setcap not installed (install libcap2-bin)")
		}
	}
	updatedUnits := 0
	for _, up := range unitPaths {
		if strings.TrimSpace(up) == "" {
			continue
		}
		changed, err := EnsureUnitRawCapabilities(up)
		if err != nil {
			return err
		}
		if changed {
			updatedUnits++
		}
	}
	if runtime.GOOS == "linux" && updatedUnits > 0 {
		if systemctl, err := exec.LookPath("systemctl"); err == nil {
			_ = exec.Command(systemctl, "daemon-reload").Run()
		}
	}
	return nil
}

// EnsureUnitRawCapabilities idempotently ensures AmbientCapabilities and CapabilityBoundingSet
// include CAP_NET_RAW and CAP_NET_ADMIN inside a systemd unit file.
func EnsureUnitRawCapabilities(unitPath string) (bool, error) {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	orig := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(orig, "\n")
	hasAmb, hasBound := false, false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "AmbientCapabilities=") {
			hasAmb = true
			if !strings.Contains(t, "CAP_NET_RAW") || !strings.Contains(t, "CAP_NET_ADMIN") {
				lines[i] = systemdRawCapsLine
			}
		} else if strings.HasPrefix(t, "CapabilityBoundingSet=") {
			hasBound = true
			if !strings.Contains(t, "CAP_NET_RAW") || !strings.Contains(t, "CAP_NET_ADMIN") {
				lines[i] = systemdBoundCapsLine
			}
		}
	}
	if !hasAmb || !hasBound {
		var out []string
		for _, line := range lines {
			out = append(out, line)
			if strings.TrimSpace(line) == "[Service]" {
				if !hasBound {
					out = append(out, systemdBoundCapsLine)
					hasBound = true
				}
				if !hasAmb {
					out = append(out, systemdRawCapsLine)
					hasAmb = true
				}
			}
		}
		lines = out
	}
	next := strings.Join(lines, "\n")
	if next == orig {
		return false, nil
	}
	if err := os.WriteFile(unitPath, []byte(next), 0644); err != nil {
		return false, err
	}
	return true, nil
}
