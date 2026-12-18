package ops

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SysctlParam describes a kernel networking parameter and its recommended tunnel setting.
type SysctlParam struct {
	Key         string `json:"key"`
	Current     string `json:"current"`
	Recommended string `json:"recommended"`
	Aligned     bool   `json:"aligned"`
	Description string `json:"description"`
}

// KernelAudit summarizes the host's TCP/network tuning state for tunnel operation.
type KernelAudit struct {
	OS         string        `json:"os"`
	Params     []SysctlParam `json:"params"`
	AlignedCnt int           `json:"aligned_count"`
	TotalCnt   int           `json:"total_count"`
	ScorePct   int           `json:"score_pct"`
}

// TuneResult reports the outcome of applying recommended kernel sysctl tuning.
type TuneResult struct {
	Applied    int         `json:"applied"`
	Failed     []string    `json:"failed,omitempty"`
	ConfigPath string      `json:"config_path,omitempty"`
	DryRun     bool        `json:"dry_run"`
	AuditAfter KernelAudit `json:"audit_after"`
	Rendered   string      `json:"rendered,omitempty"`
}

// SystemMetrics holds lightweight host & process telemetry.
type SystemMetrics struct {
	CPUPercent      float64 `json:"cpu_percent"`
	RAMUsedMB       uint64  `json:"ram_used_mb"`
	RAMTotalMB      uint64  `json:"ram_total_mb"`
	RAMPercent      float64 `json:"ram_percent"`
	OpenFDs         int     `json:"open_fds"`
	Goroutines      int     `json:"goroutines"`
	RawCapAvailable bool    `json:"raw_cap_available"`
	ObservedAt      int64   `json:"observed_at_unix"`
}

// NetProbeTarget defines an operator-initiated external reachability probe target.
type NetProbeTarget struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// NetProbeResult captures latency and reachability for an explicit operator-triggered probe.
type NetProbeResult struct {
	Name       string  `json:"name"`
	Reachable  bool    `json:"reachable"`
	RTTMs      float64 `json:"rtt_ms"`
	StatusCode int     `json:"status_code,omitempty"`
	ClockSkewS *int64  `json:"clock_skew_sec,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// RecommendedSysctls returns the ordered baseline kernel parameters for high-throughput tunnels.
func RecommendedSysctls() []SysctlParam {
	return []SysctlParam{
		{Key: "net.core.default_qdisc", Recommended: "fq", Description: "Fair Queue packet pacing for BBR"},
		{Key: "net.ipv4.tcp_congestion_control", Recommended: "bbr", Description: "BBR congestion control"},
		{Key: "net.core.rmem_max", Recommended: "16777216", Description: "16 MB max TCP/UDP read buffer"},
		{Key: "net.core.wmem_max", Recommended: "16777216", Description: "16 MB max TCP/UDP write buffer"},
		{Key: "net.core.somaxconn", Recommended: "8192", Description: "Socket listen backlog cap"},
		{Key: "net.ipv4.tcp_mtu_probing", Recommended: "1", Description: "Enable PMTUD blackhole recovery"},
		{Key: "net.ipv4.tcp_slow_start_after_idle", Recommended: "0", Description: "Keep cwnd warm across pooled streams"},
		{Key: "net.ipv4.tcp_fastopen", Recommended: "3", Description: "Enable client+server TCP Fast Open"},
		{Key: "net.ipv4.ip_forward", Recommended: "1", Description: "Enable IPv4 forwarding"},
		{Key: "net.ipv4.conf.all.rp_filter", Recommended: "0", Description: "Allow asymmetric L3 return paths"},
	}
}

// DefaultExternalTargets returns safe HTTPS HEAD probe targets when explicitly requested by the operator.
func DefaultExternalTargets() []NetProbeTarget {
	return []NetProbeTarget{
		{Name: "Google", URL: "https://www.google.com/generate_204"},
		{Name: "GitHub", URL: "https://github.com"},
		{Name: "Cloudflare", URL: "https://1.1.1.1"},
	}
}

// AuditKernel reads current host sysctl values and compares them against tunnel baselines.
func AuditKernel() KernelAudit {
	params := RecommendedSysctls()
	aligned := 0
	for i := range params {
		val := strings.TrimSpace(readSysctl(params[i].Key))
		params[i].Current = val
		params[i].Aligned = sysctlAligned(params[i].Key, val, params[i].Recommended)
		if params[i].Aligned {
			aligned++
		}
	}
	pct := 0
	if len(params) > 0 {
		pct = (aligned * 100) / len(params)
	}
	return KernelAudit{
		OS:         runtime.GOOS,
		Params:     params,
		AlignedCnt: aligned,
		TotalCnt:   len(params),
		ScorePct:   pct,
	}
}

func sysctlAligned(key, cur, rec string) bool {
	if cur == "" {
		return false
	}
	if cur == rec {
		return true
	}
	// Accept values greater than or equal to baseline for buffer/backlog integers.
	if strings.HasSuffix(key, "rmem_max") || strings.HasSuffix(key, "wmem_max") || key == "net.core.somaxconn" {
		cv, errC := strconv.ParseInt(cur, 10, 64)
		rv, errR := strconv.ParseInt(rec, 10, 64)
		return errC == nil && errR == nil && cv >= rv
	}
	return false
}

// RenderSysctlConf generates a deterministic sysctl.d configuration snippet.
func RenderSysctlConf(params []SysctlParam) string {
	var b strings.Builder
	b.WriteString("# Managed by Raah-Daro Kernel Perf Tuner\n")
	for _, p := range params {
		b.WriteString(p.Key)
		b.WriteString(" = ")
		b.WriteString(p.Recommended)
		b.WriteString("\n")
	}
	return b.String()
}

// SampleSystemMetrics captures current host CPU, RAM, FD count, and runtime goroutines.
func SampleSystemMetrics() SystemMetrics {
	m := SystemMetrics{
		Goroutines: runtime.NumGoroutine(),
		ObservedAt: time.Now().UTC().Unix(),
	}
	fillOSMetrics(&m)
	return m
}

// ProbeExternalTargets performs operator-initiated HTTPS HEAD probes to measure open-internet
// reachability and optional HTTP Date clock skew without ever running automatically in background.
func ProbeExternalTargets(ctx context.Context, targets []NetProbeTarget, timeout time.Duration) []NetProbeResult {
	if len(targets) == 0 {
		targets = DefaultExternalTargets()
	}
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	dialer := &net.Dialer{Timeout: timeout}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:       dialer.DialContext,
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
			DisableKeepAlives: true,
		},
	}

	results := make([]NetProbeResult, len(targets))
	for i, tgt := range targets {
		results[i] = probeSingleTarget(ctx, client, tgt)
	}
	return results
}

func probeSingleTarget(ctx context.Context, client *http.Client, tgt NetProbeTarget) NetProbeResult {
	res := NetProbeResult{Name: tgt.Name}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, tgt.URL, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	t0 := time.Now()
	resp, err := client.Do(req)
	elapsed := float64(time.Since(t0).Microseconds()) / 1000.0
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = resp.Body.Close()

	res.Reachable = true
	res.StatusCode = resp.StatusCode
	res.RTTMs = float64(int(elapsed*10+0.5)) / 10
	if dateHdr := resp.Header.Get("Date"); dateHdr != "" {
		if parsed, pErr := http.ParseTime(dateHdr); pErr == nil {
			skew := int64(time.Since(parsed).Seconds())
			res.ClockSkewS = &skew
		}
	}
	return res
}
