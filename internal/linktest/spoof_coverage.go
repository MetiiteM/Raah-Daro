package linktest

import (
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
)

// SpoofCoverage counts an address space without materializing each address.
type SpoofCoverage struct {
	Mode               string  `json:"mode"`
	RequestedIPv4      *uint64 `json:"requested_ipv4,omitempty"`
	CandidateIPv4      *uint64 `json:"candidate_ipv4,omitempty"`
	UntestedIPv4       *uint64 `json:"untested_ipv4,omitempty"`
	UntestedCandidates *uint64 `json:"untested_candidates,omitempty"`
	ActiveLimit        int     `json:"active_limit"`
	Tested             int     `json:"tested"`
}

type ipv4Span struct {
	first uint64
	last  uint64
}

func cleanSpoofSpecs(raw []string) []string {
	var list []string
	for _, s := range raw {
		for _, part := range strings.Split(s, ",") {
			if p := strings.TrimSpace(part); p != "" && !strings.EqualFold(p, "auto") {
				list = append(list, p)
			}
		}
	}
	return list
}

// PreviewSpoofCoverage accepts the complete IPv4 space and overlapping
// specifications. This calculation makes no network calls.
func PreviewSpoofCoverage(specs []string) (SpoofCoverage, error) {
	clean := cleanSpoofSpecs(specs)
	out := SpoofCoverage{Mode: "auto", ActiveLimit: maxSpoofScanCandidates}
	if len(clean) == 0 {
		return out, nil
	}
	requested := make([]ipv4Span, 0, len(clean))
	candidates := make([]ipv4Span, 0, len(clean))
	for i, spec := range clean {
		full, usable, err := spoofSpans(spec)
		if err != nil {
			return SpoofCoverage{}, fmt.Errorf("invalid IPv4 specification %d: %w", i+1, err)
		}
		requested = append(requested, full)
		candidates = append(candidates, usable)
	}
	all, usable := countIPv4Union(requested), countIPv4Union(candidates)
	out.Mode = "explicit"
	out.RequestedIPv4, out.CandidateIPv4 = &all, &usable
	out.recordTested(0)
	return out, nil
}

func (c *SpoofCoverage) recordTested(tested int) {
	c.Tested = tested
	if c.RequestedIPv4 != nil && c.CandidateIPv4 != nil {
		missing := *c.RequestedIPv4 - min(uint64(tested), *c.RequestedIPv4)
		unselected := *c.CandidateIPv4 - min(uint64(tested), *c.CandidateIPv4)
		c.UntestedIPv4, c.UntestedCandidates = &missing, &unselected
	}
}

func spoofSpans(spec string) (full, usable ipv4Span, err error) {
	if strings.Contains(spec, "/") {
		prefix, parseErr := netip.ParsePrefix(spec)
		if parseErr != nil || !prefix.Addr().Is4() {
			return full, usable, fmt.Errorf("expected an IPv4 CIDR")
		}
		first := ipv4Number(prefix.Masked().Addr())
		size := uint64(1) << (32 - prefix.Bits())
		full = ipv4Span{first, first + size - 1}
		usable = full
		if prefix.Bits() <= 30 {
			usable.first++
			usable.last--
		}
		return full, usable, nil
	}
	left, right, ranged := strings.Cut(spec, "-")
	lo, parseErr := netip.ParseAddr(strings.TrimSpace(left))
	if parseErr != nil || lo.Zone() != "" || !lo.Unmap().Is4() {
		return full, usable, fmt.Errorf("expected an IPv4 address")
	}
	first := ipv4Number(lo.Unmap())
	full = ipv4Span{first, first}
	if ranged {
		hi, parseErr := netip.ParseAddr(strings.TrimSpace(right))
		if parseErr != nil || hi.Zone() != "" || !hi.Unmap().Is4() {
			return full, usable, fmt.Errorf("expected an IPv4 range endpoint")
		}
		full.last = ipv4Number(hi.Unmap())
		if full.last < full.first {
			return full, usable, fmt.Errorf("range end precedes range start")
		}
	}
	return full, full, nil
}

func ipv4Number(addr netip.Addr) uint64 {
	raw := addr.As4()
	return uint64(binary.BigEndian.Uint32(raw[:]))
}

func mergeIPv4Spans(spans []ipv4Span) []ipv4Span {
	if len(spans) == 0 {
		return nil
	}
	sorted := append([]ipv4Span(nil), spans...)
	slices.SortFunc(sorted, func(a, b ipv4Span) int {
		switch {
		case a.first < b.first:
			return -1
		case a.first > b.first:
			return 1
		case a.last < b.last:
			return -1
		case a.last > b.last:
			return 1
		default:
			return 0
		}
	})
	merged := make([]ipv4Span, 0, len(sorted))
	cur := sorted[0]
	for _, s := range sorted[1:] {
		if s.first <= cur.last+1 {
			if s.last > cur.last {
				cur.last = s.last
			}
			continue
		}
		merged = append(merged, cur)
		cur = s
	}
	return append(merged, cur)
}

func countIPv4Union(spans []ipv4Span) uint64 {
	var count uint64
	for _, interval := range mergeIPv4Spans(spans) {
		count += interval.last + 1 - interval.first
	}
	return count
}

// sampleIPv4FromSpecs expands explicit specifications using stratified sampling across all
// merged usable spans up to limit addresses (no 4096-IP cap crash on /16 or multiple /24s).
func sampleIPv4FromSpecs(specs []string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	usable := make([]ipv4Span, 0, len(specs))
	for i, spec := range specs {
		_, u, err := spoofSpans(spec)
		if err != nil {
			return nil, fmt.Errorf("invalid IPv4 specification %d: %w", i+1, err)
		}
		usable = append(usable, u)
	}
	merged := mergeIPv4Spans(usable)
	if len(merged) == 0 {
		return nil, nil
	}
	var total uint64
	for _, s := range merged {
		total += s.last + 1 - s.first
	}
	toStr := func(v uint64) string {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(v))
		return net.IP(b[:]).String()
	}

	if total <= uint64(limit) {
		out := make([]string, 0, int(total))
		for _, s := range merged {
			for v := s.first; v <= s.last; v++ {
				out = append(out, toStr(v))
			}
		}
		return out, nil
	}

	out := make([]string, 0, limit)
	seen := make(map[uint64]struct{}, limit)
	appendUnique := func(v uint64) {
		if len(out) >= limit {
			return
		}
		if _, dup := seen[v]; dup {
			return
		}
		seen[v] = struct{}{}
		out = append(out, toStr(v))
	}

	// Stratified pass: sample across /24 subnet blocks when spans cover wide blocks,
	// distributing quota across all intervals so every range gets coverage.
	spanIdx := 0
	for len(out) < limit && len(merged) > 0 {
		progressed := false
		for i := range merged {
			if len(out) >= limit {
				break
			}
			s := merged[i]
			sz := s.last + 1 - s.first
			// Pick proportionally within this span using golden-ratio/even stride across /24 boundaries.
			slots := int((sz * uint64(limit)) / total)
			if slots < 1 {
				slots = 1
			}
			if slots > limit-len(out) {
				slots = limit - len(out)
			}
			k := spanIdx
			if k >= slots {
				continue
			}
			var addr uint64
			num24 := (sz + 255) / 256
			if sz >= 256 && num24 >= uint64(slots) {
				// Step across distinct /24 boundaries deterministically.
				blk := (uint64(k) * num24) / uint64(slots)
				host := uint64(10 + (k*37)%230)
				addr = s.first + blk*256 + host
				if addr > s.last {
					addr = s.last
				}
			} else {
				addr = s.first + (uint64(k)*sz)/uint64(slots)
				if addr > s.last {
					addr = s.last
				}
			}
			appendUnique(addr)
			progressed = true
		}
		if !progressed {
			break
		}
		spanIdx++
	}
	// Fill any remaining slots evenly from the first/largest spans if modulo rounding left room.
	for i := 0; len(out) < limit && i < len(merged); i++ {
		s := merged[i]
		sz := s.last + 1 - s.first
		step := sz / uint64(limit)
		if step == 0 {
			step = 1
		}
		for v := s.first; v <= s.last && len(out) < limit; v += step {
			appendUnique(v)
		}
	}
	return out, nil
}
