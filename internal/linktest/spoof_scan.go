package linktest

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

const (
	maxSpoofScanCandidates = 64
	defaultSpoofProbesPer  = 3
)

// ResolveSpoofCandidates turns user-supplied IPs/CIDRs/ranges into up to 64 stratified IPv4
// strings across all specified subnets, or builds a real-host + subnet probe list when empty.
func ResolveSpoofCandidates(targetHost string, rawSpecs []string) ([]string, error) {
	cleaned := cleanSpoofSpecs(rawSpecs)

	if len(cleaned) > 0 {
		return sampleIPv4FromSpecs(cleaned, maxSpoofScanCandidates)
	}

	// Auto mode: prioritize real host interface / outbound IPv4 (direct baseline) + local /29 & /24 siblings + adjacent /24^1.
	out := make([]string, 0, 16)
	seen := make(map[string]struct{})
	add := func(ip net.IP) {
		v4 := ip.To4()
		if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() || v4.IsMulticast() {
			return
		}
		s := v4.String()
		if _, ok := seen[s]; !ok && len(out) < maxSpoofScanCandidates {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}

	addWithNeighbors := func(loc net.IP) {
		v4 := loc.To4()
		if v4 == nil || v4.IsLoopback() || v4.IsUnspecified() {
			return
		}
		add(v4) // Direct host IP first (proves raw L3 delivery without spoofing)
		for _, delta := range []byte{1, 2} {
			cand := net.IPv4(v4[0], v4[1], v4[2], v4[3]^delta)
			if cand[3] > 0 && cand[3] < 255 {
				add(cand)
			}
		}
		for _, hostOctet := range []byte{10, 42, 99, 150, 220} {
			if hostOctet == v4[3] {
				continue
			}
			add(net.IPv4(v4[0], v4[1], v4[2], hostOctet))
		}
		add(net.IPv4(v4[0], v4[1], v4[2]^1, 10))
	}

	probeDst := strings.TrimSpace(targetHost)
	if probeDst == "" {
		probeDst = "198.51.100.1"
	}
	if conn, err := net.DialTimeout("udp4", net.JoinHostPort(probeDst, "80"), 500*time.Millisecond); err == nil {
		if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok && ua.IP.To4() != nil {
			addWithNeighbors(ua.IP.To4())
		}
		_ = conn.Close()
	}

	if ifAddrs, err := net.InterfaceAddrs(); err == nil {
		for _, ia := range ifAddrs {
			if ipn, ok := ia.(*net.IPNet); ok && ipn.IP.To4() != nil {
				addWithNeighbors(ipn.IP.To4())
			}
		}
	}

	// Only fall back to RFC test probes when host has fewer than 3 non-loopback IPv4 candidates.
	if len(out) < 3 {
		for _, fallback := range []net.IP{
			net.IPv4(198, 51, 100, 10),
			net.IPv4(203, 0, 113, 10),
			net.IPv4(10, 10, 10, 10),
		} {
			s := fallback.String()
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// RunSpoofScan executes an operator-triggered, peer-bound Fake-TCP source-IP spoofing scan
// against a running linktest Server and queries which spoofed source IPs survived transit.
func RunSpoofScan(ctx context.Context, rawCfg SpoofScanConfig) (SpoofScanReport, error) {
	started := time.Now()
	cfg := rawCfg
	if cfg.BasePort <= 0 {
		cfg.BasePort = DefaultBasePort
	}
	if cfg.AsymPort <= 0 {
		cfg.AsymPort = cfg.BasePort + 2
	}
	if cfg.ProbesPer <= 0 || cfg.ProbesPer > 10 {
		cfg.ProbesPer = defaultSpoofProbesPer
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultTimeout
	}
	if strings.TrimSpace(cfg.TargetHost) == "" {
		return SpoofScanReport{}, errors.New("target_host is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return SpoofScanReport{}, errors.New("token is required")
	}
	if err := checkAsymmetricCapability(); err != nil {
		return SpoofScanReport{}, fmt.Errorf("CAP_NET_RAW is required for spoof IP scan: %w", err)
	}

	coverage, err := PreviewSpoofCoverage(cfg.Candidates)
	if err != nil {
		return SpoofScanReport{}, err
	}
	cands, err := ResolveSpoofCandidates(cfg.TargetHost, cfg.Candidates)
	if err != nil {
		return SpoofScanReport{}, err
	}
	if len(cands) == 0 {
		return SpoofScanReport{}, errors.New("no valid IPv4 spoof candidates resolved")
	}

	runCfg := RunConfig{
		TargetHost: cfg.TargetHost,
		BasePort:   cfg.BasePort,
		AsymPort:   cfg.AsymPort,
		Token:      cfg.Token,
		Timeout:    cfg.Timeout,
	}

	// 1. Pre-flight check kernel TCP RST suppression + start ephemeral return-path receiver.
	rstCheck, rstHint := checkKernelRSTSuppression(cfg.AsymPort)
	revRecv, revPort, revErr := startReverseProbeReceiver(ctx, cfg.Token)
	if revErr == nil && revRecv != nil {
		defer revRecv.Close()
	}

	// 2. Reset server spoof counters before probing.
	before := time.Now()
	if _, err := querySpoofControl(ctx, runCfg, "spoof-reset"); err != nil {
		return SpoofScanReport{}, fmt.Errorf("linktest control reset failed: %w", err)
	}
	beforeMS := time.Since(before).Milliseconds()

	// 3. Transmit ChaCha20 Fake-TCP candidate probes + multi-profile matrix probes strictly to paired peer IP.
	if err := sendSpoofScanProbes(ctx, cfg.TargetHost, cfg.AsymPort, cfg.Token, cands, cfg.ProbesPer); err != nil {
		return SpoofScanReport{}, err
	}
	const matrixSentEach = 2
	_ = sendMatrixProbes(ctx, cfg.TargetHost, cfg.AsymPort, cfg.Token, matrixSentEach)

	// 4. Ask paired peer to emit return-path Fake-TCP/UDP probes back to our ephemeral port.
	returnStatus := "not_measured"
	var returnHits int
	var returnNote string
	if revPort > 0 && revRecv != nil {
		if _, rerr := querySpoofControlArg(ctx, runCfg, "spoof-rev", revPort); rerr != nil {
			returnNote = rerr.Error()
		} else {
			waitRev := time.NewTimer(450 * time.Millisecond)
			select {
			case <-ctx.Done():
				waitRev.Stop()
				return SpoofScanReport{}, ctx.Err()
			case <-waitRev.C:
			}
			revHits, detail := revRecv.Results()
			returnHits = revHits
			returnNote = detail
			if revHits > 0 {
				returnStatus = "measured_ok"
			} else {
				returnStatus = "measured_blocked"
			}
		}
	} else {
		// Allow candidate & matrix packets to cross WAN latency before reading receiver counters.
		waitTimer := time.NewTimer(450 * time.Millisecond)
		select {
		case <-ctx.Done():
			waitTimer.Stop()
			return SpoofScanReport{}, ctx.Err()
		case <-waitTimer.C:
		}
	}

	// 5. Query server for arrived candidate & matrix packets.
	after := time.Now()
	hits, err := querySpoofControl(ctx, runCfg, "spoof-hits")
	if err != nil {
		return SpoofScanReport{}, fmt.Errorf("linktest spoof-hits query failed: %w", err)
	}

	afterMS := time.Since(after).Milliseconds()
	results, passedIPs := spoofEvidenceRows(cands, hits, cfg.ProbesPer)
	matrixRows := spoofMatrixRows(hits, cfg.AsymPort, matrixSentEach)
	coverage.recordTested(len(results))
	return SpoofScanReport{
		TargetHost:     cfg.TargetHost,
		AsymPort:       cfg.AsymPort,
		DurationMs:     time.Since(started).Milliseconds(),
		TotalTested:    len(results),
		PassedCount:    len(passedIPs),
		RecommendedCSV: strings.Join(passedIPs, ","),
		KernelRSTCheck: rstCheck,
		KernelRSTHint:  rstHint,
		Matrix:         matrixRows,
		Results:        results,
		Coverage:       coverage,
		Control: SpoofControlEvidence{
			BeforeMS:   beforeMS,
			AfterMS:    afterMS,
			ReturnPath: returnStatus,
			ReturnHits: returnHits,
			ReturnNote: returnNote,
		},
		CompletedAt: time.Now().UTC(),
	}, nil
}

func spoofMatrixRows(hits map[string]int, asymPort, sent int) []SpoofMatrixRow {
	profiles := []struct {
		key  string
		note string
	}{
		{"fake-tcp", "Stateless IPv4/TCP PSH+ACK + ChaCha20"},
		{"fake-tcp-syn", "IPv4/TCP SYN probe (checks stateful middlebox SYN acceptance)"},
		{"udp", "Raw IPv4/UDP + ChaCha20"},
	}
	rows := make([]SpoofMatrixRow, 0, len(profiles))
	for _, p := range profiles {
		h := hits["matrix:"+p.key]
		rows = append(rows, SpoofMatrixRow{
			Profile: p.key,
			Port:    asymPort,
			Sent:    sent,
			Hits:    h,
			Passed:  h > 0,
			Note:    p.note,
		})
	}
	return rows
}

func spoofEvidenceRows(cands []string, hits map[string]int, sent int) ([]SpoofScanCandidate, []string) {
	results := make([]SpoofScanCandidate, 0, len(cands))
	passedIPs := make([]string, 0)
	for _, cand := range cands {
		row := SpoofScanCandidate{
			IP:   cand,
			Sent: sent,
		}
		if cnt := hits[cand]; cnt > 0 {
			row.Hits = cnt
			row.Passed = true
			row.Evidence = "received_as_sent"
			row.Note = "source IP preserved"
			passedIPs = append(passedIPs, cand)
		} else {
			snatTarget := ""
			snatCount := 0
			prefix := cand + "|snat:"
			for k, v := range hits {
				if strings.HasPrefix(k, prefix) && v > 0 {
					snatTarget = strings.TrimPrefix(k, prefix)
					snatCount += v
				}
			}
			if snatTarget != "" {
				row.Hits = snatCount
				row.Passed = false
				row.Evidence = "received_rewritten"
				row.Note = "SNAT rewritten to " + snatTarget
			} else {
				row.Evidence = "not_observed"
				row.Note = "Peer did not record a matching packet; cause unknown"
			}
		}
		results = append(results, row)
	}

	return results, passedIPs
}

func querySpoofControl(ctx context.Context, cfg RunConfig, mode string) (map[string]int, error) {
	return querySpoofControlArg(ctx, cfg, mode, 0)
}

func querySpoofControlArg(ctx context.Context, cfg RunConfig, mode string, arg int) (map[string]int, error) {
	dCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	c, err := dialProtocol(dCtx, cfg, "tcp-tls", cfg.BasePort)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	stop := context.AfterFunc(dCtx, func() { _ = c.Close() })
	defer stop()

	if _, err := fmt.Fprintf(c, "LT1 %s %s %d\n", cfg.Token, mode, arg); err != nil {
		return nil, err
	}
	br := bufio.NewReader(io.LimitReader(c, 64<<10))
	line, err := br.ReadString('\n')
	if err != nil {
		if dCtx.Err() != nil {
			return nil, dCtx.Err()
		}
		return nil, err
	}
	trim := strings.TrimSpace(line)
	if strings.HasPrefix(trim, "ERR ") {
		return nil, errors.New(trim)
	}
	if mode == "spoof-reset" || mode == "spoof-rev" {
		if trim != "OK" {
			return nil, fmt.Errorf("unexpected %s ack %q", mode, trim)
		}
		return nil, nil
	}
	var payload struct {
		Hits map[string]int `json:"hits"`
	}
	if err := json.Unmarshal([]byte(trim), &payload); err != nil {
		return nil, err
	}
	return payload.Hits, nil
}
