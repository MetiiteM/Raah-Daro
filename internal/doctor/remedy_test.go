package doctor

import "testing"

func TestBilingual(t *testing.T) {
	for _, n := range []string{"identity_integrity", "disk_space", "system_clock", "stores_integrity", "daemon_runtime", "policy_config", "fd_limit", "network_tuning_hint", "unknown"} {
		for _, s := range []Status{StatusFail, StatusWarn} {
			c := CheckResult{Name: n, Status: s}
			remedy(&c)
			if c.Suggestion == "" || c.SuggestionFA == "" {
				t.Fatal(n)
			}
		}
	}
}
