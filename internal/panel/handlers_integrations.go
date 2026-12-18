package panel

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"raah-daro/internal/bot"
	"raah-daro/internal/integration"
	"raah-daro/internal/logs"
	"raah-daro/internal/update"
)

func (s *Server) handleIntegrateDiscover(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if !s.cfg.AllowLocalXrayScan && s.cfg.DataDir == "" {
		writeJSONError(w, http.StatusNotImplemented, "local read-only discovery unavailable")
		return
	}

	xrayPath := strings.TrimSpace(r.URL.Query().Get("path"))
	var reports []*integration.DiscoveryReport
	if xrayPath != "" {
		rep, err := integration.DiscoverXrayConfig(xrayPath)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, logs.Redact(err.Error()))
			return
		}
		reports = append(reports, rep)
	} else {
		// Probe common read-only Xray config locations strictly non-destructively (do not touch x-ui.db from panel).
		candidates := []string{
			"/usr/local/x-ui/bin/config.json",
			"/etc/xray/config.json",
			"/usr/local/etc/xray/config.json",
		}
		for _, c := range candidates {
			if _, statErr := os.Stat(c); statErr == nil {
				if rep, err := integration.DiscoverXrayConfig(c); err == nil {
					reports = append(reports, rep)
				}
			}
		}
	}

	var suggestions []integration.PlannedRule
	if len(reports) > 0 {
		plan, err := integration.BuildMappingPlan(reports, integration.PlanOptions{})
		if err == nil && plan != nil {
			suggestions = plan.Entries
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"reports":     reports,
		"suggestions": suggestions,
		"read_only":   true,
		"observed_at": time.Now().UTC(),
	})
}

// buildSystemIntegrationsView returns strictly read-only, non-secret status metadata for
// Telegram Bot, Signed Offline Updater, and WebAuthn/Passkey posture.
func (s *Server) buildSystemIntegrationsView(r *http.Request) map[string]any {
	telegram := map[string]any{
		"configured":         false,
		"enabled":            false,
		"has_bot_token":      false,
		"allowed_chat_count": 0,
		"poll_interval_sec":  0.0,
		"alert_cooldown_sec": 0.0,
		"queue_depth":        0,
		"config_file":        "",
		"cli_hints": []string{
			"sudo raah-daro bot init --dir /var/lib/raah-daro",
			"sudo raah-daro bot test --dir /var/lib/raah-daro",
			"sudo raah-daro bot run --dir /var/lib/raah-daro",
		},
	}
	updater := map[string]any{
		"has_state":           false,
		"has_rollback_backup": false,
		"state_file":          "",
		"cli_hints": []string{
			"sudo raah-daro update verify --bin ./raah-daro --manifest ./release.manifest.json --pubkey ./release.pub",
			"sudo raah-daro update apply --target-bin /usr/local/bin/raah-daro --bin ./raah-daro --manifest ./release.manifest.json --pubkey ./release.pub",
			"sudo raah-daro update rollback --target-bin /usr/local/bin/raah-daro",
		},
	}

	if dataDir := strings.TrimSpace(s.cfg.DataDir); dataDir != "" {
		botCfgPath := bot.ConfigPath(dataDir)
		if _, err := os.Stat(botCfgPath); err == nil {
			telegram["configured"] = true
			telegram["config_file"] = botCfgPath
			if cfg, _, loadErr := bot.LoadConfig(dataDir, ""); loadErr == nil {
				// Never serialize BotToken or raw AllowedChatIDs.
				telegram["enabled"] = cfg.Enabled
				telegram["has_bot_token"] = strings.TrimSpace(cfg.BotToken) != ""
				telegram["allowed_chat_count"] = len(cfg.AllowedChatIDs)
				telegram["poll_interval_sec"] = cfg.PollInterval.Seconds()
				telegram["alert_cooldown_sec"] = cfg.AlertCooldown.Seconds()
				if !cfg.UpdatedAt.IsZero() {
					telegram["updated_at"] = cfg.UpdatedAt
				}
				queuePath := bot.QueuePath(dataDir)
				if _, qStatErr := os.Stat(queuePath); qStatErr == nil {
					if q, qErr := bot.LoadAlertQueue(queuePath, cfg.QueueMaxItems); qErr == nil && q != nil {
						telegram["queue_depth"] = q.Len()
					}
				}
			} else {
				telegram["error"] = logs.Redact(loadErr.Error())
			}
		}

		updatesDir := filepath.Join(dataDir, "updates")
		upStatePath := filepath.Join(updatesDir, update.StateFileName)
		if raw, err := os.ReadFile(upStatePath); err == nil {
			var st update.UpdateState
			if uerr := json.Unmarshal(raw, &st); uerr == nil {
				updater["has_state"] = true
				updater["state_file"] = upStatePath
				updater["last_operation"] = st.LastOperation
				updater["updated_at"] = st.UpdatedAt
				updater["version"] = st.Version
				updater["active_sha256"] = st.ActiveSHA256
				updater["previous_sha256"] = st.PreviousSHA256
				updater["signer_fingerprint"] = st.SignerFingerprint
				updater["rollback_reason"] = st.RollbackReason
			}
		}
		if _, err := os.Stat(filepath.Join(updatesDir, update.PreviousBackupName)); err == nil {
			updater["has_rollback_backup"] = true
		}
	}

	elig := CheckWebAuthnEligibility(r)
	s.stateMu.RLock()
	pkCount := len(s.passkeys)
	totpOn := s.totp != nil
	hasPass := s.username != "" && s.passwordHash != ""
	s.stateMu.RUnlock()

	return map[string]any{
		"telegram": telegram,
		"updater":  updater,
		"passkey": map[string]any{
			"eligible":         elig.Eligible,
			"reason_code":      elig.ReasonCode,
			"reason_text":      elig.ReasonText,
			"rp_id":            elig.RPID,
			"registered_count": pkCount,
			"totp_enabled":     totpOn,
			"password_enabled": hasPass,
		},
		"read_only":   true,
		"observed_at": time.Now().UTC(),
	}
}
