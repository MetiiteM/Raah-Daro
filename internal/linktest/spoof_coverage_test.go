package linktest

import (
	"strings"
	"testing"
)

func TestPreviewSpoofCoverage(t *testing.T) {
	for _, tc := range []struct {
		name          string
		input         []string
		total, usable uint64
	}{
		{"whole space", []string{"0.0.0.0/0"}, 1 << 32, (1 << 32) - 2},
		{"full explicit interval", []string{"0.0.0.0-255.255.255.255"}, 1 << 32, 1 << 32},
		{"duplicates and overlap", []string{"192.0.2.17/24, 192.0.2.128/25", "192.0.2.255, 192.0.2.255"}, 256, 255},
		{"last address and adjacency", []string{"255.255.255.252-255.255.255.253", "255.255.255.254/31", "255.255.255.255"}, 4, 4},
		{"small prefixes retain endpoints", []string{"198.51.100.10/31, 198.51.100.12/32"}, 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := PreviewSpoofCoverage(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if c.Mode != "explicit" || *c.RequestedIPv4 != tc.total || *c.CandidateIPv4 != tc.usable ||
				c.Tested != 0 || *c.UntestedIPv4 != tc.total || c.ActiveLimit != 64 {
				t.Fatalf("unexpected coverage: %+v", c)
			}
		})
	}

	coverage, err := PreviewSpoofCoverage([]string{"auto, "})
	if err != nil || coverage.Mode != "auto" || coverage.RequestedIPv4 != nil || coverage.CandidateIPv4 != nil {
		t.Fatalf("automatic mode should not guess a size: %+v %v", coverage, err)
	}
	for _, bad := range []string{"::/0", "::ffff:192.0.2.1%zone", "198.51.100.2-198.51.100.1", "0.0.0.0/33", "bad.example", "198.51.100.1-"} {
		if _, err := PreviewSpoofCoverage([]string{bad}); err == nil {
			t.Fatalf("invalid specification %q accepted", bad)
		}
	}
}

func TestSpoofCoverageMatchesExistingSelection(t *testing.T) {
	specs := []string{"192.0.2.0/24,192.0.2.255/32"}
	coverage, err := PreviewSpoofCoverage(specs)
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := ResolveSpoofCandidates("", specs)
	if err != nil {
		t.Fatal(err)
	}
	coverage.recordTested(len(candidates))
	if coverage.Tested != 64 || *coverage.UntestedIPv4 != 192 || *coverage.UntestedCandidates != 191 {
		t.Fatalf("incorrect coverage after the existing capped selection: %+v", coverage)
	}
}

func TestSpoofEvidenceReflectsPeerObservations(t *testing.T) {
	input := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}
	rows, passed := spoofEvidenceRows(input, map[string]int{"192.0.2.1": 2, "192.0.2.2|snat:198.51.100.2": 1}, 3)
	if len(passed) != 1 || passed[0] != input[0] {
		t.Fatalf("legacy pass list changed: %v", passed)
	}
	for i, want := range []string{"received_as_sent", "received_rewritten", "not_observed"} {
		if rows[i].Evidence != want || rows[i].Sent != 3 || rows[i].Passed != (i == 0) {
			t.Fatalf("unexpected outcome at %d: %+v", i, rows[i])
		}
	}
}

func TestResolveSpoofCandidatesStratifiedAcrossWideRanges(t *testing.T) {
	// A /16 must not fail with 4096-IP expansion cap and must sample across distinct /24s.
	cands, err := ResolveSpoofCandidates("", []string{"198.18.0.0/16"})
	if err != nil {
		t.Fatalf("ResolveSpoofCandidates(/16): %v", err)
	}
	if len(cands) != 64 {
		t.Fatalf("expected 64 stratified samples from /16, got %d", len(cands))
	}
	subnets := make(map[string]struct{})
	for _, ip := range cands {
		parts := strings.Split(ip, ".")
		if len(parts) == 4 {
			subnets[parts[0]+"."+parts[1]+"."+parts[2]] = struct{}{}
		}
	}
	if len(subnets) < 32 {
		t.Fatalf("expected stratified sampling across >= 32 distinct /24s, got %d", len(subnets))
	}

	// Multiple disjoint /24s must all receive representation.
	multi, err := ResolveSpoofCandidates("", []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"})
	if err != nil {
		t.Fatalf("ResolveSpoofCandidates(multi /24): %v", err)
	}
	seenPrefix := make(map[string]bool)
	for _, ip := range multi {
		for _, pfx := range []string{"192.0.2.", "198.51.100.", "203.0.113."} {
			if strings.HasPrefix(ip, pfx) {
				seenPrefix[pfx] = true
			}
		}
	}
	if len(seenPrefix) != 3 {
		t.Fatalf("expected stratified samples from all 3 /24 ranges, got %+v", seenPrefix)
	}
}
