package doctor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/store"
	"raah-daro/internal/tunnels"
)

// Status classifies individual check outcomes and the overall report.
type Status string

const (
	StatusPass Status = "PASS"
	StatusInfo Status = "INFO"
	StatusWarn Status = "WARN"
	StatusFail Status = "FAIL"
)

// CheckResult describes a single read-only diagnostic check.
type CheckResult struct {
	SuggestionFA string `json:"suggestion_fa,omitempty"`
	Name         string `json:"name"`
	Status       Status `json:"status"`
	Summary      string `json:"summary"`
	Suggestion   string `json:"suggestion,omitempty"`
}

// Report contains the complete read-only diagnostic assessment.
type Report struct {
	ObservedAt    time.Time     `json:"observed_at"`
	DataDir       string        `json:"data_dir"`
	OS            string        `json:"os"`
	Arch          string        `json:"arch"`
	OverallStatus Status        `json:"overall_status"`
	PassCount     int           `json:"pass_count"`
	WarnCount     int           `json:"warn_count"`
	FailCount     int           `json:"fail_count"`
	Checks        []CheckResult `json:"checks"`
}

// Options configures doctor execution (strictly read-only).
type Options struct {
	DataDir          string
	SocketPath       string
	SkipDaemonSocket bool
	Profiles         []tunnels.Status
	ProfilePath      string
	ClientVersion    string
}

// Run performs read-only diagnostics on node files, runtime socket, limits, clock, and network hints.
func Run(opts Options) Report {
	now := time.Now().UTC()
	rep := Report{
		ObservedAt:    now,
		DataDir:       opts.DataDir,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		OverallStatus: StatusPass,
	}

	add := func(res CheckResult) {
		remedy(&res)
		rep.Checks = append(rep.Checks, res)
		switch res.Status {
		case StatusPass:
			rep.PassCount++
		case StatusWarn:
			rep.WarnCount++
			if rep.OverallStatus == StatusPass {
				rep.OverallStatus = StatusWarn
			}
		case StatusFail:
			rep.FailCount++
			rep.OverallStatus = StatusFail
		}
	}

	// 1. Directory & Identity integrity (read-only)
	add(checkIdentity(opts.DataDir))

	// 2. Peer, Mapping, tunnels.yaml & Policy stores integrity and permissions
	add(checkPeersAndMappings(opts.DataDir))
	path := opts.ProfilePath
	if path == "" && opts.DataDir != "" {
		path = filepath.Join(opts.DataDir, "tunnels.yaml")
	}
	var profiles []tunnels.Profile
	add(checkProfilesFile(path, &profiles))
	add(checkPolicy(opts.DataDir))

	// 3. Daemon runtime socket check (read-only GET /v1/status)
	sock := opts.SocketPath
	if sock == "" && opts.DataDir != "" {
		sock = api.SocketPath(opts.DataDir)
	}
	rows := opts.Profiles
	if opts.SkipDaemonSocket {
		add(CheckResult{
			Name:    "daemon_runtime",
			Status:  StatusPass,
			Summary: "daemon active · " + ProfileSummary(rows),
		})
	} else {
		check, st := checkDaemonSocket(sock)
		add(check)
		if st != nil && st.DaemonRunning {
			rows = st.Profiles
			if opts.ClientVersion != "" && st.Version != "" && opts.ClientVersion != st.Version {
				add(CheckResult{Name: "component_version", Status: StatusWarn, Summary: fmt.Sprintf("client %q differs from daemon %q", opts.ClientVersion, st.Version), Suggestion: "Review running versions before upgrading.", SuggestionFA: "نسخه‌های در حال اجرا را پیش از ارتقا بررسی کنید."})
			}
		}
	}

	profileChecks(opts.DataDir, profiles, rows, now, add)

	// 4. Platform resource limits & environment checks (read-only)
	add(checkFDLimit())
	add(checkDiskSpace(opts.DataDir))
	add(checkSystemClock(now))
	add(checkNetworkHints())

	return rep
}

// ToAPIResponse converts a doctor.Report into the shared API response payload.
func ToAPIResponse(rep Report) *api.DoctorResponse {
	checks := make([]api.DiagnosticCheck, 0, len(rep.Checks))
	for _, c := range rep.Checks {
		checks = append(checks, api.DiagnosticCheck{
			Name:         c.Name,
			Status:       string(c.Status),
			Summary:      c.Summary,
			Suggestion:   c.Suggestion,
			SuggestionFA: c.SuggestionFA,
		})
	}
	return &api.DoctorResponse{
		ObservedAt:    rep.ObservedAt,
		DataDir:       rep.DataDir,
		OS:            rep.OS,
		Arch:          rep.Arch,
		OverallStatus: string(rep.OverallStatus),
		PassCount:     rep.PassCount,
		WarnCount:     rep.WarnCount,
		FailCount:     rep.FailCount,
		Checks:        checks,
	}
}

func checkIdentity(dataDir string) CheckResult {
	if dataDir == "" {
		return CheckResult{
			Name:    "identity_integrity",
			Status:  StatusFail,
			Summary: "node data directory path is empty",
		}
	}

	dirInfo, err := os.Stat(dataDir)
	if err != nil {
		return CheckResult{
			Name:       "identity_integrity",
			Status:     StatusFail,
			Summary:    fmt.Sprintf("node directory %s is not accessible: %v", dataDir, err),
			Suggestion: fmt.Sprintf("raah-daro init --dir %s", dataDir),
		}
	}
	if !dirInfo.IsDir() {
		return CheckResult{
			Name:    "identity_integrity",
			Status:  StatusFail,
			Summary: fmt.Sprintf("%s is not a directory", dataDir),
		}
	}

	if !store.Exists(dataDir) {
		return CheckResult{
			Name:       "identity_integrity",
			Status:     StatusFail,
			Summary:    fmt.Sprintf("identity files missing in %s", dataDir),
			Suggestion: fmt.Sprintf("raah-daro init --dir %s", dataDir),
		}
	}

	id, err := store.LoadIdentity(dataDir)
	if err != nil {
		return CheckResult{
			Name:    "identity_integrity",
			Status:  StatusFail,
			Summary: fmt.Sprintf("identity verification failed: %v", err),
		}
	}

	if runtime.GOOS != "windows" {
		if perm := dirInfo.Mode().Perm(); perm&0077 != 0 {
			return CheckResult{
				Name:       "identity_integrity",
				Status:     StatusWarn,
				Summary:    fmt.Sprintf("node directory permissions %o expose files beyond owner (recommended 0700)", perm),
				Suggestion: fmt.Sprintf("chmod 700 %s", dataDir),
			}
		}
		keyPath := filepath.Join(dataDir, store.KeyFileName)
		if keyInfo, err := os.Stat(keyPath); err == nil {
			if perm := keyInfo.Mode().Perm(); perm&0077 != 0 {
				return CheckResult{
					Name:       "identity_integrity",
					Status:     StatusFail,
					Summary:    fmt.Sprintf("private key %s has unsafe permissions %o (must be 0600)", keyPath, perm),
					Suggestion: fmt.Sprintf("chmod 600 %s", keyPath),
				}
			}
		}
	}

	return CheckResult{
		Name:    "identity_integrity",
		Status:  StatusPass,
		Summary: fmt.Sprintf("Ed25519 identity verified (node_id=%s role=%s)", id.NodeID, id.Role),
	}
}

func checkPeersAndMappings(dataDir string) CheckResult {
	if _, err := os.Stat(dataDir); err != nil {
		return CheckResult{
			Name:    "stores_integrity",
			Status:  StatusWarn,
			Summary: "skipped store check because node directory does not exist",
		}
	}

	peerStore, err := peer.NewStore(dataDir)
	if err != nil {
		return CheckResult{
			Name:    "stores_integrity",
			Status:  StatusFail,
			Summary: fmt.Sprintf("failed to parse peers.json: %v", err),
		}
	}
	peers := peerStore.ListPeers()

	mapStore, err := forwarder.NewMapStore(dataDir)
	if err != nil {
		return CheckResult{
			Name:    "stores_integrity",
			Status:  StatusFail,
			Summary: fmt.Sprintf("failed to parse mappings.json: %v", err),
		}
	}
	rules := mapStore.ListRules()

	for _, r := range rules {
		proto, pErr := forwarder.NormalizeProtocol(r.Protocol)
		if pErr != nil {
			return CheckResult{
				Name:    "stores_integrity",
				Status:  StatusFail,
				Summary: fmt.Sprintf("mapping rule %s has invalid protocol %q: %v", r.ID, r.Protocol, pErr),
			}
		}
		pp, ppErr := forwarder.NormalizeProxyProtocol(r.ProxyProtocol)
		if ppErr != nil {
			return CheckResult{
				Name:    "stores_integrity",
				Status:  StatusFail,
				Summary: fmt.Sprintf("mapping rule %s has invalid proxy_protocol %q: %v", r.ID, r.ProxyProtocol, ppErr),
			}
		}
		if proto == forwarder.ProtoUDP && pp != forwarder.ProxyProtocolNone {
			return CheckResult{
				Name:    "stores_integrity",
				Status:  StatusFail,
				Summary: fmt.Sprintf("mapping rule %s cannot use proxy_protocol=%s with udp", r.ID, pp),
			}
		}
		if _, _, err := net.SplitHostPort(r.ListenAddr); err != nil {
			return CheckResult{
				Name:    "stores_integrity",
				Status:  StatusFail,
				Summary: fmt.Sprintf("mapping rule %s has invalid listen address %q: %v", r.ID, r.ListenAddr, err),
			}
		}
		if err := forwarder.ValidateBackends(r.TargetAddr); err != nil {
			return CheckResult{
				Name:    "stores_integrity",
				Status:  StatusFail,
				Summary: fmt.Sprintf("mapping rule %s has invalid target address %q: %v", r.ID, r.TargetAddr, err),
			}
		}
	}

	if runtime.GOOS != "windows" {
		for _, name := range []string{peer.PeersFileName, forwarder.MappingsFileName, forwarder.MappingsBackupFileName} {
			p := filepath.Join(dataDir, name)
			if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0077 != 0 {
				return CheckResult{
					Name:       "stores_integrity",
					Status:     StatusWarn,
					Summary:    fmt.Sprintf("%s has permissive mode %o (recommended 0600)", p, st.Mode().Perm()),
					Suggestion: fmt.Sprintf("chmod 600 %s", p),
				}
			}
		}
	}

	if len(peers) == 0 {
		return CheckResult{
			Name:         "stores_integrity",
			Status:       StatusWarn,
			Summary:      fmt.Sprintf("stores valid, but 0 paired peers configured (%d mappings)", len(rules)),
			SuggestionFA: "اگر قرار است این گره به همتا وصل شود، ابتدا دو گره را جفت کنید.",
			Suggestion:   fmt.Sprintf("raah-daro pair listen --dir %s --bind 0.0.0.0:8443 --public <PUBLIC_IP>:8443", dataDir),
		}
	}

	return CheckResult{
		Name:    "stores_integrity",
		Status:  StatusPass,
		Summary: fmt.Sprintf("stores valid (%d peer records, %d legacy mappings)", len(peers), len(rules)),
	}
}

func checkDaemonSocket(sockPath string) (CheckResult, *api.StatusResponse) {
	c := CheckResult{Name: "daemon_runtime", Status: StatusWarn}
	if sockPath == "" {
		c.Status = StatusInfo
		c.Summary = "no local socket path specified"
		return c, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	st, err := api.NewClient(sockPath).GetStatus(ctx)
	switch {
	case errors.Is(err, api.ErrDaemonNotRunning):
		c.Summary = "daemon stopped or socket unavailable"
	case err != nil:
		c.Summary = fmt.Sprintf("daemon status unavailable: %v", err)
	case st == nil || !st.DaemonRunning:
		c.Summary = "daemon did not confirm running state"
	default:
		c.Status = StatusPass
		c.Summary = fmt.Sprintf("daemon active (%s)", st.Version)
		if len(st.Profiles) > 0 {
			c.Summary += " · " + ProfileSummary(st.Profiles)
		} else {
			c.Summary += fmt.Sprintf(" · legacy paths=%d/%d", st.ActivePathsCount, st.MaxWarmPaths)
		}
	}
	return c, st
}

func checkPolicy(dataDir string) CheckResult {
	if dataDir == "" {
		return CheckResult{
			Name:    "policy_config",
			Status:  StatusInfo,
			Summary: "skipped policy check (empty node directory)",
		}
	}

	polPath := policy.PolicyPath(dataDir)
	st, err := os.Stat(polPath)
	if err != nil {
		if os.IsNotExist(err) {
			return CheckResult{
				Name:    "policy_config",
				Status:  StatusInfo,
				Summary: "no custom policy.yaml found (using built-in conservative defaults)",
			}
		}
		return CheckResult{
			Name:    "policy_config",
			Status:  StatusWarn,
			Summary: fmt.Sprintf("unable to stat %s: %v", polPath, err),
		}
	}

	pStore, err := policy.NewStore(dataDir, "")
	if err != nil {
		return CheckResult{
			Name:       "policy_config",
			Status:     StatusFail,
			Summary:    fmt.Sprintf("invalid policy.yaml: %v", err),
			Suggestion: fmt.Sprintf("Inspect %s or restore from %s", polPath, filepath.Join(dataDir, policy.PolicyBackupFileName)),
		}
	}

	if runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return CheckResult{
			Name:       "policy_config",
			Status:     StatusWarn,
			Summary:    fmt.Sprintf("%s has permissive mode %o (recommended 0600)", polPath, st.Mode().Perm()),
			Suggestion: fmt.Sprintf("chmod 600 %s", polPath),
		}
	}

	cfg := pStore.Current()
	enabledCount := 0
	for _, tr := range cfg.Transports {
		if tr.Enabled {
			enabledCount++
		}
	}

	return CheckResult{
		Name:    "policy_config",
		Status:  StatusPass,
		Summary: fmt.Sprintf("policy.yaml valid (mode=%s transports=%d enabled=%d drained=%d)", cfg.Mode, len(cfg.Transports), enabledCount, len(cfg.DrainedPaths)),
	}
}
