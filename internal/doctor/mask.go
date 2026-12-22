package doctor

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"

	"raah-daro/internal/tunnels"
)

var (
	ipv4Pattern = regexp.MustCompile(`\b(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\b`)
	ipv6Pattern = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:)+:[0-9a-f:]*|::(?:[0-9a-f]{1,4}:)*[0-9a-f]{1,4}|(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}`)
)

// MaskIPs redacts IPv4 and IPv6 addresses from diagnostic output so support reports
// can be shared safely without leaking server addresses.
func MaskIPs(s string) string {
	s = ipv4Pattern.ReplaceAllStringFunc(s, func(m string) string {
		ip := net.ParseIP(m)
		if ip == nil {
			return m
		}
		if ip.IsLoopback() || ip.IsUnspecified() {
			return m
		}
		parts := strings.Split(m, ".")
		return parts[0] + "." + parts[1] + ".x.x"
	})
	s = ipv6Pattern.ReplaceAllStringFunc(s, func(m string) string {
		ip := net.ParseIP(m)
		if ip == nil || ip.To4() != nil || ip.IsLoopback() || ip.IsUnspecified() {
			return m
		}
		return "xxxx::xxxx"
	})
	return s
}

// MaskReport returns a copy of rep with IP addresses masked across all check summaries and hints.
func MaskReport(rep Report) Report {
	out := rep
	out.DataDir = MaskIPs(rep.DataDir)
	out.Checks = make([]CheckResult, len(rep.Checks))
	for i, c := range rep.Checks {
		out.Checks[i] = CheckResult{
			Name:         c.Name,
			Status:       c.Status,
			Summary:      MaskIPs(c.Summary),
			Suggestion:   MaskIPs(c.Suggestion),
			SuggestionFA: MaskIPs(c.SuggestionFA),
		}
	}
	return out
}

func checkTunnelsYAML(dataDir string) CheckResult {
	if dataDir == "" {
		return checkProfilesFile("", nil)
	}
	return checkProfilesFile(filepath.Join(dataDir, "tunnels.yaml"), nil)
}

func checkProfilesFile(tPath string, profiles *[]tunnels.Profile) CheckResult {
	if tPath == "" {
		return CheckResult{
			Name:    "tunnels_yaml",
			Status:  StatusInfo,
			Summary: "skipped tunnels.yaml check (empty node directory)",
		}
	}

	f, _, _, err := tunnels.ReadProfiles(tPath)
	if err != nil {
		return CheckResult{
			Name:       "tunnels_yaml",
			Status:     StatusFail,
			Summary:    fmt.Sprintf("invalid tunnels.yaml: %v", err),
			Suggestion: fmt.Sprintf("Inspect %s or restore %s.bak", tPath, tPath),
		}
	}
	if len(f.Tunnels) == 0 {
		return CheckResult{
			Name:         "tunnels_yaml",
			Status:       StatusWarn,
			Summary:      "tunnels.yaml has 0 configured tunnels",
			Suggestion:   "Run 'sudo rd' to create or import a tunnel",
			SuggestionFA: "از بخش تونل‌ها یک تونل بسازید یا تنظیمات موجود را وارد کنید.",
		}
	}
	if profiles != nil {
		*profiles = f.Tunnels
	}
	enabled := 0
	for _, p := range f.Tunnels {
		if p.Enabled == nil || *p.Enabled {
			enabled++
		}
	}
	return CheckResult{
		Name:    "tunnels_yaml",
		Status:  StatusPass,
		Summary: fmt.Sprintf("tunnels.yaml valid (%d tunnel(s), %d enabled)", len(f.Tunnels), enabled),
	}
}
