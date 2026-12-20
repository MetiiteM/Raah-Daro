package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaskIPsAndReport(t *testing.T) {
	raw := "connected to 203.0.113.10:19443 and 2001:db8::1 keeping 127.0.0.1 intact"
	got := MaskIPs(raw)
	if strings.Contains(got, "203.0.113.10") {
		t.Fatalf("IPv4 leaked in masked output: %q", got)
	}
	if !strings.Contains(got, "203.0.x.x") {
		t.Fatalf("expected masked IPv4 prefix: %q", got)
	}
	if strings.Contains(got, "2001:db8::1") {
		t.Fatalf("IPv6 leaked in masked output: %q", got)
	}
	if !strings.Contains(got, "127.0.0.1") {
		t.Fatalf("expected loopback preserved: %q", got)
	}

	rep := Report{
		Checks: []CheckResult{{
			Name:       "peer",
			Status:     StatusWarn,
			Summary:    "timeout reaching 198.51.100.20:443",
			Suggestion: "check firewall on 198.51.100.20",
		}},
	}
	masked := MaskReport(rep)
	if strings.Contains(masked.Checks[0].Summary, "198.51.100.20") || strings.Contains(masked.Checks[0].Suggestion, "198.51.100.20") {
		t.Fatalf("MaskReport leaked IP: %+v", masked.Checks[0])
	}
}

func TestCheckTunnelsYAML(t *testing.T) {
	dir := t.TempDir()
	res := checkTunnelsYAML(dir)
	if res.Status != StatusWarn {
		t.Fatalf("expected WARN for empty tunnels.yaml, got %+v", res)
	}
	if err := os.WriteFile(filepath.Join(dir, "tunnels.yaml"), []byte("version: 1\ntunnels:\n  - name: bad\n    direction: bogus\n"), 0600); err != nil {
		t.Fatal(err)
	}
	resBad := checkTunnelsYAML(dir)
	if resBad.Status != StatusFail {
		t.Fatalf("expected FAIL for invalid tunnels.yaml, got %+v", resBad)
	}
}
