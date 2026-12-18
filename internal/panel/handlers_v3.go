package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"raah-daro/internal/core"
	"raah-daro/internal/ops"
	"raah-daro/internal/pairing"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/quota"
	"raah-daro/internal/store"
)

type setupLinkGenerateRequest struct {
	Endpoints      []string `json:"endpoints,omitempty"`
	BackupCDN      []string `json:"backup_cdn,omitempty"`
	Mappings       []string `json:"mappings,omitempty"`
	StealthProfile string   `json:"stealth_profile,omitempty"`
	TLSFingerprint string   `json:"tls_fingerprint,omitempty"`
	SNI            string   `json:"sni,omitempty"`
	StartPairCode  bool     `json:"start_pair_code,omitempty"`
}

type setupLinkApplyRequest struct {
	SetupLink          string `json:"setup_link"`
	DryRun             bool   `json:"dry_run,omitempty"`
	JoinTimeoutSeconds int    `json:"join_timeout_seconds,omitempty"`
}

type quotaUpdateRequest struct {
	LimitBytes   *uint64  `json:"limit_bytes,omitempty"`
	LimitGB      *float64 `json:"limit_gb,omitempty"`
	WarnPercent  *float64 `json:"warn_percent,omitempty"`
	Enforce      *bool    `json:"enforce,omitempty"`
	RestartEvery *string  `json:"restart_every,omitempty"`
	RestartAtUTC *string  `json:"restart_at_utc,omitempty"`
}

type fallbackUpdateRequest struct {
	Enabled         *bool    `json:"enabled,omitempty"`
	FailThreshold   *int     `json:"fail_threshold,omitempty"`
	RecoveryHoldSec *int     `json:"recovery_hold_sec,omitempty"`
	BackupEndpoints []string `json:"backup_endpoints,omitempty"`
}

func (s *Server) quotaStatePath() string {
	if s.cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.DataDir, "quota.json")
}

func (s *Server) loadPolicyStoreOrFallback(ctx context.Context) (*policy.Store, policy.PolicyConfig) {
	if s.cfg.DataDir != "" {
		if ps, err := policy.NewStore(s.cfg.DataDir, ""); err == nil {
			return ps, ps.Current()
		}
	}
	if s.cfg.Backend != nil {
		if pr, err := s.cfg.Backend.GetPolicy(ctx); err == nil && pr != nil {
			return nil, pr.Policy
		}
	}
	return nil, policy.DefaultPolicyConfig()
}

func buildQuotaSnapshot(ctx context.Context, s *Server, qp policy.QuotaPolicy) (quota.Snapshot, error) {
	var restartEvery time.Duration
	if strings.TrimSpace(qp.RestartEvery) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(qp.RestartEvery))
		if err != nil {
			return quota.Snapshot{}, fmt.Errorf("invalid restart_every %q: %w", qp.RestartEvery, err)
		}
		restartEvery = d
	}
	tr, err := quota.NewTracker(quota.Config{
		LimitBytes:   qp.LimitBytes,
		WarnPercent:  qp.WarnPercent,
		Enforce:      qp.Enforce,
		RestartEvery: restartEvery,
		RestartAtUTC: strings.TrimSpace(qp.RestartAtUTC),
	})
	if err != nil {
		return quota.Snapshot{}, err
	}
	if qPath := s.quotaStatePath(); qPath != "" {
		_ = tr.Load(qPath)
	}
	if s.cfg.Backend != nil {
		if st, sErr := s.cfg.Backend.GetStatus(ctx); sErr == nil && st != nil {
			if st.Quota != nil {
				// Recompute percentages & schedule using current policy config + daemon live usage.
				tr.Reset()
				tr.Add(st.Quota.TxBytes, st.Quota.RxBytes)
			} else {
				tr.Add(uint64(max(0, st.Totals.BytesSent)), uint64(max(0, st.Totals.BytesReceived)))
			}
		}
	}
	return tr.Snapshot(), nil
}

func (s *Server) buildCurrentSetupBundle(ctx context.Context, r *http.Request, req setupLinkGenerateRequest) (pairing.SetupBundle, error) {
	_, polCfg := s.loadPolicyStoreOrFallback(ctx)

	s.pairMu.Lock()
	pairCode := ""
	if s.activePairSrv != nil && s.activePairRaw != "" {
		if s.activePairCode == nil || !s.activePairCode.IsExpired(time.Now().UTC()) {
			pairCode = s.activePairRaw
		}
	}
	s.pairMu.Unlock()

	endpoints := dedupeTrimmed(req.Endpoints)
	if len(endpoints) == 0 && s.cfg.Backend != nil {
		if ps, err := s.cfg.Backend.GetPaths(ctx); err == nil && ps != nil {
			for _, p := range ps.ActivePaths {
				if p.Info.RemoteAddr != "" {
					endpoints = append(endpoints, p.Info.RemoteAddr)
				}
			}
			for _, c := range ps.Connectors {
				if c.TargetAddr != "" {
					endpoints = append(endpoints, c.TargetAddr)
				}
			}
		}
	}
	if len(endpoints) == 0 {
		if host := extractRequestHostOnly(r); host != "" {
			endpoints = append(endpoints, host+":19443")
		}
	}
	endpoints = dedupeTrimmed(endpoints)

	backupCDN := dedupeTrimmed(req.BackupCDN)
	if len(backupCDN) == 0 {
		backupCDN = dedupeTrimmed(polCfg.Fallback.BackupEndpoints)
	}

	mappings := dedupeTrimmed(req.Mappings)
	if len(mappings) == 0 && s.cfg.Backend != nil {
		if mp, err := s.cfg.Backend.GetMappings(ctx); err == nil && mp != nil {
			for _, m := range mp.Mappings {
				if m.Rule.ListenAddr != "" && m.Rule.TargetAddr != "" {
					proto := m.Rule.Protocol
					if proto == "" {
						proto = "tcp"
					}
					mappings = append(mappings, fmt.Sprintf("%s->%s/%s", m.Rule.ListenAddr, m.Rule.TargetAddr, proto))
				}
			}
		}
	}

	return pairing.SetupBundle{
		PairCode:       pairCode,
		Endpoints:      endpoints,
		BackupCDN:      backupCDN,
		Mappings:       dedupeTrimmed(mappings),
		StealthProfile: strings.TrimSpace(req.StealthProfile),
		TLSFingerprint: strings.TrimSpace(req.TLSFingerprint),
		SNI:            strings.TrimSpace(req.SNI),
	}, nil
}

func dedupeTrimmed(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (s *Server) handleSetupLinkGet(ctx context.Context, r *http.Request) (any, error) {
	bundle, err := s.buildCurrentSetupBundle(ctx, r, setupLinkGenerateRequest{})
	if err != nil {
		return nil, err
	}
	link, err := pairing.EncodeSetupLink(bundle)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"setup_link": link,
		"bundle":     bundle,
	}, nil
}

func (s *Server) handleControlSetupLinkGenerate(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req setupLinkGenerateRequest
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			return nil, http.StatusBadRequest, fmt.Errorf("invalid setup-link JSON payload: %w", err)
		}
	}
	bundle, err := s.buildCurrentSetupBundle(ctx, r, req)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	link, err := pairing.EncodeSetupLink(bundle)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	return map[string]any{
		"setup_link": link,
		"bundle":     bundle,
	}, http.StatusOK, nil
}

func (s *Server) handleControlSetupLinkApply(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req setupLinkApplyRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid JSON payload: %w", err)
	}
	bundle, err := pairing.DecodeSetupLink(req.SetupLink)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if req.DryRun {
		return map[string]any{
			"valid":  true,
			"bundle": bundle,
		}, http.StatusOK, nil
	}

	pairedNow := false
	pairNote := ""
	if bundle.PairCode != "" && s.cfg.DataDir != "" && store.Exists(s.cfg.DataDir) {
		timeout := 15 * time.Second
		if req.JoinTimeoutSeconds >= 5 && req.JoinTimeoutSeconds <= 60 {
			timeout = time.Duration(req.JoinTimeoutSeconds) * time.Second
		}
		if id, idErr := store.LoadIdentity(s.cfg.DataDir); idErr == nil {
			if ps, psErr := peer.NewStore(s.cfg.DataDir); psErr == nil {
				if p, jErr := pairing.JoinPairing(id, bundle.PairCode, ps, timeout); jErr == nil && p != nil {
					pairedNow = true
				} else if jErr != nil {
					pairNote = jErr.Error()
				}
			}
		}
	}

	backupSaved := false
	if len(bundle.BackupCDN) > 0 {
		polStore, polCfg := s.loadPolicyStoreOrFallback(ctx)
		if polStore != nil {
			fb := polCfg.Fallback
			fb.Enabled = true
			fb.BackupEndpoints = dedupeTrimmed(bundle.BackupCDN)
			if _, err := polStore.SetFallback(fb, "web-panel-setup-link"); err == nil {
				backupSaved = true
			}
		}
	}

	return map[string]any{
		"success":          true,
		"bundle":           bundle,
		"paired":           pairedNow,
		"pair_note":        pairNote,
		"backup_cdn_saved": backupSaved,
	}, http.StatusOK, nil
}

func (s *Server) handleQuotaStatus(ctx context.Context, _ *http.Request) (any, error) {
	_, polCfg := s.loadPolicyStoreOrFallback(ctx)
	snap, err := buildQuotaSnapshot(ctx, s, polCfg.Quota)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"quota":  snap,
		"config": polCfg.Quota,
	}, nil
}

func (s *Server) handleControlQuotaUpdate(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req quotaUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<10)).Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid quota JSON payload: %w", err)
	}
	polStore, polCfg := s.loadPolicyStoreOrFallback(ctx)
	if polStore == nil {
		return nil, http.StatusBadRequest, errors.New("policy store unavailable without DataDir")
	}

	q := polCfg.Quota
	if req.LimitBytes != nil {
		q.LimitBytes = *req.LimitBytes
	} else if req.LimitGB != nil {
		if *req.LimitGB < 0 {
			return nil, http.StatusBadRequest, errors.New("limit_gb cannot be negative")
		}
		q.LimitBytes = uint64(*req.LimitGB * 1000 * 1000 * 1000)
	}
	if req.WarnPercent != nil {
		q.WarnPercent = *req.WarnPercent
	}
	if req.Enforce != nil {
		q.Enforce = *req.Enforce
	}
	if req.RestartEvery != nil {
		q.RestartEvery = strings.TrimSpace(*req.RestartEvery)
	}
	if req.RestartAtUTC != nil {
		q.RestartAtUTC = strings.TrimSpace(*req.RestartAtUTC)
	}

	snap, err := buildQuotaSnapshot(ctx, s, q)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	updated, err := polStore.SetQuota(q, "web-panel")
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return map[string]any{
		"quota":  snap,
		"config": updated.Quota,
	}, http.StatusOK, nil
}

func (s *Server) handleControlQuotaReset(ctx context.Context, _ http.ResponseWriter, _ *http.Request) (any, int, error) {
	_, polCfg := s.loadPolicyStoreOrFallback(ctx)
	tr, err := quota.NewTracker(quota.Config{
		LimitBytes:   polCfg.Quota.LimitBytes,
		WarnPercent:  polCfg.Quota.WarnPercent,
		Enforce:      polCfg.Quota.Enforce,
		RestartAtUTC: polCfg.Quota.RestartAtUTC,
	})
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	tr.Reset()
	if qPath := s.quotaStatePath(); qPath != "" {
		if err := tr.Save(qPath); err != nil {
			return nil, http.StatusInternalServerError, err
		}
	}
	return map[string]any{
		"quota": tr.Snapshot(),
	}, http.StatusOK, nil
}

func (s *Server) handleControlFallbackUpdate(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req fallbackUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<10)).Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("invalid fallback JSON payload: %w", err)
	}
	polStore, polCfg := s.loadPolicyStoreOrFallback(ctx)
	if polStore == nil {
		return nil, http.StatusBadRequest, errors.New("policy store unavailable without DataDir")
	}

	fb := polCfg.Fallback
	if req.Enabled != nil {
		fb.Enabled = *req.Enabled
	}
	if req.FailThreshold != nil && *req.FailThreshold > 0 {
		fb.FailThreshold = *req.FailThreshold
	}
	if req.RecoveryHoldSec != nil && *req.RecoveryHoldSec > 0 {
		fb.RecoveryHoldSec = *req.RecoveryHoldSec
	}
	if req.BackupEndpoints != nil {
		fb.BackupEndpoints = dedupeTrimmed(req.BackupEndpoints)
	}

	updated, err := polStore.SetFallback(fb, "web-panel")
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	fc := core.NewFallbackController(core.FallbackConfig{
		Enabled:         updated.Fallback.Enabled,
		FailThreshold:   updated.Fallback.FailThreshold,
		RecoveryHold:    time.Duration(updated.Fallback.RecoveryHoldSec) * time.Second,
		BackupEndpoints: updated.Fallback.BackupEndpoints,
	})
	fbState := string(fc.State())
	if s.cfg.Backend != nil {
		if st, sErr := s.cfg.Backend.GetStatus(ctx); sErr == nil && st != nil && st.FallbackState != "" {
			fbState = st.FallbackState
		}
	}
	return map[string]any{
		"policy":           updated,
		"fallback_state":   fbState,
		"backup_endpoints": updated.Fallback.BackupEndpoints,
	}, http.StatusOK, nil
}

func (s *Server) handleOpsTelemetry(ctx context.Context, r *http.Request) (any, error) {
	metrics := ops.SampleSystemMetrics()
	audit := ops.AuditKernel()
	resp := map[string]any{
		"system":       metrics,
		"kernel_audit": audit,
		"observed_at":  time.Now().UTC(),
	}
	// Only probe external sites when explicitly requested (?probe=1) by the operator UI action.
	if r.URL.Query().Get("probe") == "1" {
		pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		resp["net_probes"] = ops.ProbeExternalTargets(pCtx, nil, 4*time.Second)
	}
	return resp, nil
}

type opsTuneRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

func (s *Server) handleControlOpsTune(_ context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req opsTuneRequest
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10)).Decode(&req)
	}
	res, err := ops.ApplyKernelTuning(req.DryRun, "")
	if err != nil {
		return res, http.StatusInternalServerError, err
	}
	return res, http.StatusOK, nil
}

type opsClockSyncRequest struct {
	Apply bool `json:"apply,omitempty"`
}

func (s *Server) handleControlOpsClockSync(ctx context.Context, _ http.ResponseWriter, r *http.Request) (any, int, error) {
	var req opsClockSyncRequest
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(nil, r.Body, 16<<10)).Decode(&req)
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	probes := ops.ProbeExternalTargets(pCtx, nil, 4*time.Second)

	var bestSkew *int64
	var refName string
	for _, p := range probes {
		if p.Reachable && p.ClockSkewS != nil {
			bestSkew = p.ClockSkewS
			refName = p.Name
			break
		}
	}
	applied := false
	if req.Apply && bestSkew != nil {
		targetUTC := time.Now().UTC().Add(-time.Duration(*bestSkew) * time.Second)
		if err := ops.SyncSystemClock(targetUTC); err != nil {
			return nil, http.StatusInternalServerError, err
		}
		applied = true
	}
	return map[string]any{
		"probes":         probes,
		"reference":      refName,
		"clock_skew_sec": bestSkew,
		"applied":        applied,
		"server_utc":     time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
	}, http.StatusOK, nil
}
