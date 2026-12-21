package panel

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/bot"
)

// -----------------------------------------------------------------------------
// Speed Test & Bandwidth Handlers
// -----------------------------------------------------------------------------

type speedtestPathInfo struct {
	ID           string  `json:"id"`
	Transport    string  `json:"transport"`
	Address      string  `json:"address"`
	State        string  `json:"state"`
	RTTMs        float64 `json:"rtt_ms"`
	JitterMs     float64 `json:"jitter_ms"`
	LossPercent  float64 `json:"loss_percent"`
	CapacityMbps float64 `json:"capacity_mbps"`
	Score        float64 `json:"score"`
}

type speedtestPingResponse struct {
	Timestamp     int64               `json:"timestamp"`
	BestRTTMs     float64             `json:"best_rtt_ms"`
	JitterMs      float64             `json:"jitter_ms"`
	LossPercent   float64             `json:"loss_percent"`
	ActivePaths   int                 `json:"active_paths"`
	Paths         []speedtestPathInfo `json:"paths"`
	TunnelCapMbps float64             `json:"tunnel_capacity_mbps"`
	LinkQuality   string              `json:"link_quality"`
}

func (s *Server) handleSpeedtestPing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	if !s.requireAuth(w, r) {
		return
	}

	resp := speedtestPingResponse{
		Timestamp:     time.Now().UnixMilli(),
		BestRTTMs:     0,
		JitterMs:      0,
		LossPercent:   0,
		Paths:         make([]speedtestPathInfo, 0),
		TunnelCapMbps: 0,
		LinkQuality:   "عالی (Stable)",
	}

	if s.cfg.Backend != nil {
		pathsResp, err := s.cfg.Backend.GetPaths(r.Context())
		if err == nil && pathsResp != nil {
			var minRTT float64 = -1
			var totalJitter float64
			var upCount int
			var maxCap float64 = 0

			for _, p := range pathsResp.ActivePaths {
				rttMs := float64(p.Info.LastRTT.Microseconds()) / 1000.0
				if rttMs <= 0 && p.Info.EWMARTT > 0 {
					rttMs = float64(p.Info.EWMARTT.Microseconds()) / 1000.0
				}
				jitterMs := float64(p.Info.Jitter.Microseconds()) / 1000.0
				lossPct := p.Info.LossRate * 100.0
				carrier := p.Info.Carrier
				if carrier == "" {
					carrier = "tcp-tls"
				}

				// Calculate effective path capacity based on goodput or RTT BDP
				var capMbps float64 = 0
				if p.Info.GoodputBps > 0 {
					capMbps = (p.Info.GoodputBps * 8.0) / 1e6
				} else if rttMs > 0 {
					// 8MB TCP receive buffer bandwidth capacity
					capMbps = (8.0 * 8.0) / (rttMs / 1000.0)
					if capMbps > 1000.0 {
						capMbps = 1000.0
					}
					if capMbps < 25.0 {
						capMbps = 25.0
					}
				}
				if capMbps > maxCap && strings.EqualFold(string(p.Info.State), "UP") {
					maxCap = capMbps
				}

				info := speedtestPathInfo{
					ID:           p.Info.PathID,
					Transport:    carrier,
					Address:      p.Info.RemoteAddr,
					State:        string(p.Info.State),
					RTTMs:        math.Round(rttMs*10) / 10,
					JitterMs:     math.Round(jitterMs*10) / 10,
					LossPercent:  math.Round(lossPct*10) / 10,
					CapacityMbps: math.Round(capMbps*10) / 10,
					Score:        math.Round(p.Info.Score*10) / 10,
				}
				resp.Paths = append(resp.Paths, info)
				if strings.EqualFold(string(p.Info.State), "UP") {
					upCount++
					totalJitter += jitterMs
					if minRTT < 0 || (rttMs > 0 && rttMs < minRTT) {
						minRTT = rttMs
						resp.LossPercent = math.Round(lossPct*10) / 10
					}
				}
			}
			resp.ActivePaths = upCount
			if minRTT >= 0 {
				resp.BestRTTMs = math.Round(minRTT*10) / 10
			}
			if upCount > 0 {
				resp.JitterMs = math.Round((totalJitter/float64(upCount))*10) / 10
			}
			resp.TunnelCapMbps = math.Round(maxCap*10) / 10
			if resp.LossPercent == 0 && resp.BestRTTMs < 65 {
				resp.LinkQuality = "عالی (Excellent)"
			} else if resp.LossPercent < 2.5 && resp.BestRTTMs < 130 {
				resp.LinkQuality = "خوب (Good)"
			} else {
				resp.LinkQuality = "متوسط (Fair)"
			}
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSpeedtestDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	if !s.requireAuth(w, r) {
		return
	}

	size := int64(10 * 1000 * 1000) // 10 MB default
	if rawSize := r.URL.Query().Get("size"); rawSize != "" {
		if parsed, err := strconv.ParseInt(rawSize, 10, 64); err == nil && parsed > 0 {
			size = parsed
		}
	}
	if size > 100*1000*1000 {
		size = 100 * 1000 * 1000 // 100 MB cap
	}
	if size < 250*1000 {
		size = 250 * 1000
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))

	buf := make([]byte, 128*1024)
	for i := range buf {
		buf[i] = 0x55 // alternate bits pattern
	}

	var written int64
	for written < size {
		toWrite := int64(len(buf))
		if size-written < toWrite {
			toWrite = size - written
		}
		n, err := w.Write(buf[:toWrite])
		if err != nil {
			return
		}
		written += int64(n)
	}
}

func (s *Server) handleSpeedtestUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	if !s.requireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}

	start := time.Now()
	// Read payload capped at 100 MB
	n, err := io.Copy(io.Discard, io.LimitReader(r.Body, 100*1000*1000))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "upload stream error: "+err.Error())
		return
	}
	duration := time.Since(start)
	durationSec := duration.Seconds()
	var mbps float64
	if durationSec > 0 {
		mbps = (float64(n) * 8.0) / (durationSec * 1000000.0)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"bytes_received": n,
		"duration_ms":    duration.Milliseconds(),
		"mbps":           mbps,
	})
}

// -----------------------------------------------------------------------------
// Telegram Bot Management Handlers
// -----------------------------------------------------------------------------

func getSystemdServiceState(unit string) string {
	out, err := exec.Command("systemctl", "is-active", unit).Output()
	if err != nil {
		trimmed := strings.TrimSpace(string(out))
		if trimmed != "" {
			return trimmed
		}
		return "inactive"
	}
	state := strings.TrimSpace(string(out))
	if state == "" {
		return "unknown"
	}
	return state
}

func maskBotToken(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	parts := strings.SplitN(token, ":", 2)
	if len(parts) == 2 {
		botID := parts[0]
		secret := parts[1]
		if len(secret) > 6 {
			return botID + ":" + secret[:3] + "..." + secret[len(secret)-3:]
		}
		return botID + ":***"
	}
	if len(token) > 8 {
		return token[:4] + "..." + token[len(token)-4:]
	}
	return "***"
}

func (s *Server) handlePanelBot(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}

	switch r.Method {
	case http.MethodGet:
		dataDir := s.cfg.DataDir
		cfgPath := bot.ConfigPath(dataDir)
		hasConfig := false
		var cfg bot.Config
		if _, err := os.Stat(cfgPath); err == nil {
			hasConfig = true
			if loaded, _, err := bot.LoadConfig(dataDir, ""); err == nil {
				cfg = loaded
			} else {
				writeJSONError(w, 500, "Cannot read bot.yaml")
				return
			}
		}
		cfg = cfg.WithDefaults()
		envToken := strings.TrimSpace(os.Getenv(bot.EnvBotToken)) != ""
		if envToken {
			cfg.BotToken = strings.TrimSpace(os.Getenv(bot.EnvBotToken))
		}

		serviceState := getSystemdServiceState("raah-daro-bot")
		queueCount := 0
		if q, err := bot.LoadAlertQueue(bot.QueuePath(dataDir), 1000); err == nil && q != nil {
			queueCount = q.Len()
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"has_config":        hasConfig,
			"environment_token": envToken,
			"muted_events":      cfg.MutedEvents,
			"cooldown_seconds":  cfg.AlertCooldown.Seconds(),
			"can_edit":          strings.TrimSpace(dataDir) != "" && (s.cfgStore != nil || s.controlsEnabled()),
			"enabled":           cfg.Enabled,
			"has_token":         strings.TrimSpace(cfg.BotToken) != "",
			"token_masked":      maskBotToken(cfg.BotToken),
			"allowed_chat_ids":  cfg.AllowedChatIDs,
			"api_base_url":      cfg.APIBaseURL,
			"service_status":    serviceState,
			"queue_count":       queueCount,
			"config_file":       cfgPath,
			"updated_at":        cfg.UpdatedAt,
		})

	case http.MethodPost:
		if err := checkSameOrigin(r); err != nil {
			writeJSONError(w, http.StatusForbidden, err.Error())
			return
		}
		dataDir := s.cfg.DataDir
		if strings.TrimSpace(dataDir) == "" {
			writeJSONError(w, http.StatusBadRequest, "DataDir is required for bot configuration")
			return
		}

		var req struct {
			Enabled        bool      `json:"enabled"`
			BotToken       string    `json:"bot_token"`
			AllowedChatIDs []int64   `json:"allowed_chat_ids"`
			APIBaseURL     string    `json:"api_base_url"`
			RestartService bool      `json:"restart_service"`
			MutedEvents    *[]string `json:"muted_events"`
			Cooldown       *int      `json:"cooldown_seconds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid JSON body: "+err.Error())
			return
		}

		// Read the file directly. Never copy an environment override into bot.yaml.
		cfg := bot.DefaultConfig()
		raw, err := os.ReadFile(bot.ConfigPath(dataDir))
		if err == nil {
			cfg, err = bot.UnmarshalYAML(raw)
		}
		if err != nil && !os.IsNotExist(err) {
			writeJSONError(w, 500, "Cannot read bot.yaml")
			return
		}
		if req.MutedEvents != nil {
			if bot.ValidateMutedEvents(*req.MutedEvents) != nil {
				writeJSONError(w, 400, "Invalid muted events")
				return
			}
			cfg.MutedEvents = *req.MutedEvents
		}
		if req.Cooldown != nil {
			if *req.Cooldown < 1 || *req.Cooldown > 86400 {
				writeJSONError(w, 400, "Cooldown must be 1–86400 seconds")
				return
			}
			cfg.AlertCooldown = time.Duration(*req.Cooldown) * time.Second
		}
		if strings.TrimSpace(req.BotToken) != "" {
			cfg.BotToken = strings.TrimSpace(req.BotToken)
		}
		cfg.Enabled = req.Enabled
		if len(req.AllowedChatIDs) > 0 {
			cfg.AllowedChatIDs = req.AllowedChatIDs
		}
		if strings.TrimSpace(req.APIBaseURL) != "" {
			next := strings.TrimRight(strings.TrimSpace(req.APIBaseURL), "/")
			// A destination change must never forward a saved or environment secret.
			if next != cfg.WithDefaults().APIBaseURL && (strings.TrimSpace(os.Getenv(bot.EnvBotToken)) != "" || strings.TrimSpace(req.BotToken) == "") {
				writeJSONError(w, 400, "Changing the API destination requires a new explicit token and no environment override")
				return
			}
			cfg.APIBaseURL = next
		} else if cfg.APIBaseURL == "" {
			cfg.APIBaseURL = bot.DefaultAPIBaseURL
		}
		cfg.UpdatedAt = time.Now().UTC()
		cfg.Source = "web-panel"
		check := cfg
		if token := strings.TrimSpace(os.Getenv(bot.EnvBotToken)); token != "" {
			check.BotToken = token
		}
		if cfg.Enabled && check.ValidateRuntime() != nil {
			writeJSONError(w, 400, "Check bot credentials, chat IDs and settings")
			return
		}

		cfgPath := bot.ConfigPath(dataDir)
		if err := bot.SaveConfig(cfgPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to save bot.yaml: "+err.Error())
			return
		}

		if req.RestartService {
			_ = exec.Command("systemctl", "restart", "raah-daro-bot").Run()
		}

		serviceState := getSystemdServiceState("raah-daro-bot")
		writeJSON(w, http.StatusOK, map[string]any{
			"success":        true,
			"message":        "تنظیمات ربات تلگرام با موفقیت ذخیره شد.",
			"enabled":        cfg.Enabled,
			"has_token":      strings.TrimSpace(cfg.BotToken) != "",
			"token_masked":   maskBotToken(cfg.BotToken),
			"allowed_chats":  cfg.AllowedChatIDs,
			"service_status": serviceState,
		})

	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

func (s *Server) handlePanelBotTest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	dataDir := s.cfg.DataDir
	cfg, _, err := bot.LoadConfig(dataDir, "")
	if err != nil || strings.TrimSpace(cfg.BotToken) == "" {
		writeJSONError(w, http.StatusBadRequest, "ربات تلگرام هنوز پیکربندی نشده یا توکن وارد نشده است.")
		return
	}
	if len(cfg.AllowedChatIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "هیچ شناسه چت مجازی در تنظیمات ربات ثبت نشده است.")
		return
	}

	client, err := bot.NewHTTPTelegramClient(cfg.APIBaseURL, cfg.BotToken, 10*time.Second, 10*time.Second)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid Telegram configuration")
		return
	}

	testMsg := fmt.Sprintf("🔔 *تست اتصال ربات تلگرام راه درو*\n\nزمان: `%s`\nگره: `%s`\nپیام آزمایشی از پنل وب با موفقیت تحویل داده شد.",
		time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
		s.listenAddr,
	)

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	deliveredCount := 0
	var lastErr error
	for _, chatID := range cfg.AllowedChatIDs {
		if err := client.SendMessage(ctx, chatID, testMsg); err != nil {
			lastErr = err
		} else {
			deliveredCount++
		}
	}

	if deliveredCount == 0 && lastErr != nil {
		writeJSONError(w, http.StatusBadGateway, "Telegram delivery failed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"delivered": deliveredCount,
		"total":     len(cfg.AllowedChatIDs),
		"message":   fmt.Sprintf("پیام تست با موفقیت به %d چت ارسال شد.", deliveredCount),
	})
}

func (s *Server) handlePanelBotService(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	var req struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "start", "stop", "restart", "enable", "disable":
	default:
		writeJSONError(w, http.StatusBadRequest, "Invalid action. Supported: start, stop, restart, enable, disable")
		return
	}

	cmd := exec.Command("systemctl", action, "raah-daro-bot")
	out, err := cmd.CombinedOutput()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("systemctl %s failed: %v (%s)", action, err, strings.TrimSpace(string(out))))
		return
	}

	state := getSystemdServiceState("raah-daro-bot")
	writeJSON(w, http.StatusOK, map[string]any{
		"success":        true,
		"action":         action,
		"service_status": state,
		"message":        fmt.Sprintf("عملیات %s با موفقیت اجرا شد (وضعیت: %s)", action, state),
	})
}

// -----------------------------------------------------------------------------
// Domain & TLS Certificate Management Handlers
// -----------------------------------------------------------------------------

func (s *Server) handlePanelDomain(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}

	s.stateMu.RLock()
	currentDomain := s.domain
	currentTLS := s.tlsMode
	certPath := s.tlsCertPath
	s.stateMu.RUnlock()

	var sansDNS []string
	var sansIP []string
	var notAfter time.Time
	var subjectCN string

	if cert := s.activeCert.Load(); cert != nil && len(cert.Certificate) > 0 {
		if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil {
			subjectCN = leaf.Subject.CommonName
			notAfter = leaf.NotAfter
			sansDNS = leaf.DNSNames
			for _, ip := range leaf.IPAddresses {
				sansIP = append(sansIP, ip.String())
			}
		}
	}

	// Check if currentDomain resolves to any server IPs
	dnsResolves := false
	var resolvedIPs []string
	if currentDomain != "" {
		if ips, err := net.LookupIP(currentDomain); err == nil {
			for _, ip := range ips {
				resolvedIPs = append(resolvedIPs, ip.String())
				for _, sip := range sansIP {
					if ip.String() == sip {
						dnsResolves = true
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"domain":                 currentDomain,
		"tls_mode":               string(currentTLS),
		"cert_path":              certPath,
		"subject_cn":             subjectCN,
		"cert_expiry":            notAfter,
		"sans_dns":               sansDNS,
		"sans_ip":                sansIP,
		"resolved_ips":           resolvedIPs,
		"dns_resolves_to_server": dnsResolves,
	})
}

func (s *Server) handlePanelDomainApply(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	var req struct {
		Domain string `json:"domain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON: "+err.Error())
		return
	}

	newDomain := strings.TrimSpace(req.Domain)
	// Clean protocol and port if user pasted a full URL
	newDomain = strings.TrimPrefix(newDomain, "https://")
	newDomain = strings.TrimPrefix(newDomain, "http://")
	if idx := strings.Index(newDomain, "/"); idx >= 0 {
		newDomain = newDomain[:idx]
	}
	if host, _, err := net.SplitHostPort(newDomain); err == nil {
		newDomain = host
	}
	newDomain = strings.ToLower(strings.TrimSpace(newDomain))

	if newDomain == "" {
		writeJSONError(w, http.StatusBadRequest, "نام دامنه نمی‌تواند خالی باشد.")
		return
	}

	// Validate domain format (letters, numbers, hyphens, dots)
	if strings.ContainsAny(newDomain, " :/?#[]@!$&'()*+,;=") {
		writeJSONError(w, http.StatusBadRequest, "قالب دامنه نامعتبر است.")
		return
	}

	// Save to config store
	if s.cfgStore != nil {
		_, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
			cfg.Domain = newDomain
			return nil
		})
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "ذخیره دامنه در فایل کانفیگ ناموفق بود: "+err.Error())
			return
		}
	}

	s.stateMu.Lock()
	s.domain = newDomain
	s.stateMu.Unlock()

	// Re-run prepareTLSCertificate to regenerate or load cert with new domain
	cert, certPath, keyPath, err := s.prepareTLSCertificate(s.tlsMode, s.tlsCertPath, s.tlsKeyPath, s.listenAddr)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "تولید گواهی خودکار با شکست مواجه شد: "+err.Error())
		return
	}

	s.stateMu.Lock()
	s.tlsCertPath = certPath
	s.tlsKeyPath = keyPath
	if cert != nil {
		s.activeCert.Store(cert)
	}
	listenAddr := s.listenAddr
	basePath := s.basePath
	s.stateMu.Unlock()

	_, port, _ := net.SplitHostPort(listenAddr)
	if port == "" {
		port = "443"
	}
	panelURL := fmt.Sprintf("https://%s:%s%s", newDomain, port, basePath)
	if port == "443" {
		panelURL = fmt.Sprintf("https://%s%s", newDomain, basePath)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"domain":    newDomain,
		"panel_url": panelURL,
		"message":   fmt.Sprintf("دامنه %s با موفقیت ثبت شد و گواهی TLS خودکار با نام دامنه به‌روزرسانی گردید.", newDomain),
	})
}
