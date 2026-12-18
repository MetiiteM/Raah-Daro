package panel

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handlePanelSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.requireAuth(w, r) {
		return
	}

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.buildPanelSettingsView(r))
	case http.MethodPost:
		if err := checkSameOrigin(r); err != nil {
			writeJSONError(w, http.StatusForbidden, err.Error())
			return
		}
		if s.cfgStore == nil && !s.controlsEnabled() {
			writeJSONError(w, http.StatusMethodNotAllowed, "panel configuration persistence unavailable without DataDir")
			return
		}
		s.applyPanelSettingsUpdate(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) buildPanelSettingsView(r *http.Request) map[string]any {
	elig := CheckWebAuthnEligibility(r)
	liveAddr := ""
	if addr := s.Addr(); addr != nil {
		liveAddr = addr.String()
	}

	s.stateMu.RLock()
	viewPasskeys := make([]map[string]any, 0, len(s.passkeys))
	for _, pk := range s.passkeys {
		viewPasskeys = append(viewPasskeys, map[string]any{
			"id":           pk.ID,
			"label":        pk.Label,
			"alg":          pk.Alg,
			"rp_id":        pk.RPID,
			"created_at":   pk.CreatedAt,
			"last_used_at": pk.LastUsedAt,
		})
	}
	cfgPath := ""
	if s.cfgStore != nil {
		cfgPath = s.cfgStore.FilePath()
	}
	bp := s.basePath
	if bp == "" {
		bp = "/"
	}
	res := map[string]any{
		"listen_addr":              s.listenAddr,
		"effective_addr":           liveAddr,
		"base_path":                bp,
		"domain":                   s.domain,
		"tls_mode":                 string(s.tlsMode),
		"tls_cert_path":            s.tlsCertPath,
		"tls_key_path":             s.tlsKeyPath,
		"controls_enabled":         s.enableControls,
		"controls_available":       s.availCtl != nil,
		"username":                 s.username,
		"has_password":             s.passwordHash != "",
		"has_token":                s.hasToken,
		"totp_enabled":             s.totp != nil,
		"recovery_codes_remaining": len(s.recoveryHashes),
		"passkeys":                 viewPasskeys,
		"passkey_eligibility":      elig,
		"config_file":              cfgPath,
		"data_dir":                 s.cfg.DataDir,
		"can_hot_reload":           true,
		"observed_at":              time.Now().UTC(),
	}
	s.stateMu.RUnlock()
	return res
}

type panelSettingsUpdateReq struct {
	ListenAddr         *string `json:"listen_addr,omitempty"`
	Port               *int    `json:"port,omitempty"`
	GenerateRandomPort bool    `json:"generate_random_port,omitempty"`
	BasePath           *string `json:"base_path,omitempty"`
	GenerateRandomPath bool    `json:"generate_random_path,omitempty"`
	TLSMode            *string `json:"tls_mode,omitempty"`
	TLSCertPath        *string `json:"tls_cert_path,omitempty"`
	TLSKeyPath         *string `json:"tls_key_path,omitempty"`
	ControlsEnabled    *bool   `json:"controls_enabled,omitempty"`
}

func (s *Server) applyPanelSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	var req panelSettingsUpdateReq
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.RLock()
	oldListen := s.listenAddr
	oldBase := s.basePath
	oldTLS := s.tlsMode
	oldCertPath := s.tlsCertPath
	oldKeyPath := s.tlsKeyPath
	oldCtrl := s.enableControls
	hasCredAuth := s.hasToken || (s.username != "" && s.passwordHash != "") || len(s.passkeys) > 0
	s.stateMu.RUnlock()

	newListen := oldListen
	if req.ListenAddr != nil && strings.TrimSpace(*req.ListenAddr) != "" {
		newListen = strings.TrimSpace(*req.ListenAddr)
	}
	host, _, splitErr := net.SplitHostPort(newListen)
	if splitErr != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid listen address %q", newListen))
		return
	}
	if req.GenerateRandomPort {
		port, err := PickFreeRandomPort()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		newListen = net.JoinHostPort(host, fmt.Sprintf("%d", port))
	} else if req.Port != nil && *req.Port > 0 && *req.Port <= 65535 {
		newListen = net.JoinHostPort(host, fmt.Sprintf("%d", *req.Port))
	}

	if err := ValidateListenAddrWithAuth(newListen, hasCredAuth, s.cfg.AllowRemoteNoAuth); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	newBase := oldBase
	if req.GenerateRandomPath {
		gen, err := GenerateRandomBasePath()
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		newBase = gen
	} else if req.BasePath != nil {
		norm, err := NormalizeBasePath(*req.BasePath)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		newBase = norm
	}

	newTLS := oldTLS
	if req.TLSMode != nil {
		normTLS, err := NormalizeTLSMode(*req.TLSMode)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		newTLS = normTLS
	}

	newCertPath := oldCertPath
	newKeyPath := oldKeyPath
	if req.TLSCertPath != nil {
		newCertPath = strings.TrimSpace(*req.TLSCertPath)
	}
	if req.TLSKeyPath != nil {
		newKeyPath = strings.TrimSpace(*req.TLSKeyPath)
	}

	newCtrl := oldCtrl
	if req.ControlsEnabled != nil {
		if *req.ControlsEnabled && s.availCtl == nil {
			writeJSONError(w, http.StatusBadRequest, "control backend is not available")
			return
		}
		newCtrl = *req.ControlsEnabled
	}

	var loadedCert *tls.Certificate
	if newTLS != TLSModeOff {
		c, cp, kp, err := s.prepareTLSCertificate(newTLS, newCertPath, newKeyPath, newListen)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		loadedCert = c
		newCertPath = cp
		newKeyPath = kp
	}

	// If switching to a different IP:port, test binding BEFORE committing changes!
	addrChanged := newListen != oldListen
	tlsToggled := (oldTLS == TLSModeOff) != (newTLS == TLSModeOff)
	var preboundRawLn net.Listener
	if addrChanged {
		ln, err := net.Listen("tcp", newListen)
		if err != nil {
			writeJSONError(w, http.StatusConflict, fmt.Sprintf("نمی‌توان روی نشانی %s گوش داد: %v", newListen, err))
			return
		}
		preboundRawLn = ln
	}

	// Persist config cleanly
	if s.cfgStore != nil {
		ctrlVal := newCtrl
		_, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
			cfg.ListenAddr = newListen
			cfg.BasePath = newBase
			cfg.TLSMode = newTLS
			cfg.TLSCertPath = newCertPath
			cfg.TLSKeyPath = newKeyPath
			cfg.ControlsEnabled = &ctrlVal
			return nil
		})
		if err != nil {
			if preboundRawLn != nil {
				_ = preboundRawLn.Close()
			}
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	// Apply in-memory config atomically
	s.stateMu.Lock()
	s.listenAddr = newListen
	s.basePath = newBase
	s.tlsMode = newTLS
	s.tlsCertPath = newCertPath
	s.tlsKeyPath = newKeyPath
	s.enableControls = newCtrl
	if loadedCert != nil {
		s.activeCert.Store(loadedCert)
	}
	userForCookie := s.username
	if userForCookie == "" {
		userForCookie = "panel"
	}
	s.stateMu.Unlock()

	// Refresh cookie scoped to new base_path & TLS scheme BEFORE writing response!
	if ok, _, u := s.authenticateRequest(r); ok && u != "" {
		userForCookie = u
	}
	_ = s.setSessionCookie(w, r, userForCookie, false)

	// Build browser redirect URL cleanly preserving browser hostname while updating port/scheme/basePath
	redirectURL := computeRedirectURL(r, newListen, newBase, newTLS != TLSModeOff)
	needsRebind := addrChanged || tlsToggled
	if needsRebind {
		go func(rawLn net.Listener, bind string, mode TLSMode) {
			time.Sleep(180 * time.Millisecond)
			_ = s.hotRebindListener(rawLn, bind, mode)
		}(preboundRawLn, newListen, newTLS)
	}

	resp := s.buildPanelSettingsView(r)
	resp["saved"] = true
	resp["restarted_listener"] = needsRebind
	resp["redirect_url"] = redirectURL
	writeJSON(w, http.StatusOK, resp)
}

func computeRedirectURL(r *http.Request, newListen, newBase string, tlsActive bool) string {
	scheme := "http"
	if tlsActive {
		scheme = "https"
	}
	reqHost := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		reqHost = h
	}
	reqHost = strings.Trim(reqHost, "[]")
	if reqHost == "" {
		reqHost = "127.0.0.1"
	}
	_, newPort, err := net.SplitHostPort(newListen)
	if err != nil || newPort == "" {
		return newBase
	}
	return fmt.Sprintf("%s://%s%s", scheme, net.JoinHostPort(reqHost, newPort), newBase)
}

func (s *Server) hotRebindListener(prebound net.Listener, newListen string, mode TLSMode) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		if prebound != nil {
			_ = prebound.Close()
		}
		return nil
	}
	oldLn := s.listener
	oldSrv := s.httpSrv
	s.mu.Unlock()

	if prebound == nil {
		if oldSrv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = oldSrv.Shutdown(ctx)
			cancel()
		}
		if oldLn != nil {
			_ = oldLn.Close()
		}
		var err error
		for i := 0; i < 6; i++ {
			prebound, err = net.Listen("tcp", newListen)
			if err == nil {
				break
			}
			time.Sleep(60 * time.Millisecond)
		}
		if err != nil {
			return err
		}
	}

	newWrappedLn := s.wrapListenerTLS(prebound, mode)
	newSrv := s.newHTTPServer()

	s.mu.Lock()
	s.listener = newWrappedLn
	s.httpSrv = newSrv
	s.mu.Unlock()

	go func() {
		_ = newSrv.Serve(newWrappedLn)
	}()

	if oldSrv != nil && oldSrv != newSrv {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = oldSrv.Shutdown(ctx)
		cancel()
	}
	if oldLn != nil && oldLn != newWrappedLn {
		_ = oldLn.Close()
	}
	return nil
}
