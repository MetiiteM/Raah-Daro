package panel

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	loginWindowDuration = 5 * time.Minute
	loginMaxFailures    = 8
	loginLockoutBase    = 30 * time.Second
)

func (s *Server) checkRateLimit(r *http.Request) (allowed bool, retryAfterSec int) {
	ip := clientRemoteIP(r)
	now := time.Now().UTC()

	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	tr, ok := s.fails[ip]
	if !ok {
		return true, 0
	}
	if !tr.lockedUntil.IsZero() && now.Before(tr.lockedUntil) {
		sec := int(tr.lockedUntil.Sub(now).Seconds()) + 1
		if sec < 1 {
			sec = 1
		}
		return false, sec
	}
	if now.Sub(tr.lastAttempt) > loginWindowDuration {
		delete(s.fails, ip)
	}
	return true, 0
}

func (s *Server) recordAuthFailure(r *http.Request) {
	ip := clientRemoteIP(r)
	now := time.Now().UTC()

	s.rateMu.Lock()
	defer s.rateMu.Unlock()

	if len(s.fails) > 1024 {
		for k, v := range s.fails {
			if now.Sub(v.lastAttempt) > loginWindowDuration && (v.lockedUntil.IsZero() || now.After(v.lockedUntil)) {
				delete(s.fails, k)
			}
		}
	}

	tr, ok := s.fails[ip]
	if !ok {
		tr = &authFailureTracker{}
		s.fails[ip] = tr
	}
	if now.Sub(tr.lastAttempt) > loginWindowDuration && (tr.lockedUntil.IsZero() || now.After(tr.lockedUntil)) {
		tr.failures = 0
		tr.lockedUntil = time.Time{}
	}
	tr.failures++
	tr.lastAttempt = now
	if tr.failures >= loginMaxFailures {
		mult := time.Duration(1 + (tr.failures - loginMaxFailures))
		if mult > 6 {
			mult = 6
		}
		tr.lockedUntil = now.Add(loginLockoutBase * mult)
	}
}

func (s *Server) clearAuthFailure(r *http.Request) {
	ip := clientRemoteIP(r)
	s.rateMu.Lock()
	delete(s.fails, ip)
	s.rateMu.Unlock()
}

func clientRemoteIP(r *http.Request) string {
	if r == nil {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	ok, method, user := s.authenticateRequest(r)
	elig := CheckWebAuthnEligibility(r)

	s.stateMu.RLock()
	passEnabled := s.username != "" && s.passwordHash != ""
	tokEnabled := s.hasToken
	totpEnabled := s.totp != nil
	pkCount := len(s.passkeys)
	ctrlOn := s.enableControls && s.availCtl != nil
	bp := s.basePath
	if bp == "" {
		bp = "/"
	}
	tlsActive := s.tlsMode != TLSModeOff
	tlsMode := string(s.tlsMode)
	recRemaining := len(s.recoveryHashes)
	s.stateMu.RUnlock()

	resp := map[string]any{
		"authenticated":       ok,
		"password_enabled":    passEnabled,
		"token_enabled":       tokEnabled,
		"totp_enabled":        totpEnabled,
		"passkey_enabled":     pkCount > 0,
		"passkey_eligible":    elig.Eligible,
		"passkey_reason":      elig.ReasonText,
		"passkey_reason_code": elig.ReasonCode,
		"base_path":           bp,
		"tls_active":          tlsActive,
		"tls_mode":            tlsMode,
	}
	if ok {
		resp["auth_method"] = method
		resp["username"] = user
		resp["controls_enabled"] = ctrlOn
		resp["passkey_count"] = pkCount
		resp["recovery_codes_remaining"] = recRemaining
	}
	writeJSON(w, http.StatusOK, resp)
}

type authLoginRequest struct {
	Username     string `json:"username"`
	Password     string `json:"password"`
	Token        string `json:"token"`
	TOTPCode     string `json:"totp_code"`
	RecoveryCode string `json:"recovery_code"`
	RememberMe   bool   `json:"remember_me"`
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if allowed, retrySec := s.checkRateLimit(r); !allowed {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retrySec))
		writeJSONError(w, http.StatusTooManyRequests, fmt.Sprintf("تلاش ناموفق بیش از حد؛ %d ثانیه دیگر امتحان کنید", retrySec))
		return
	}

	var req authLoginRequest
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.RLock()
	cfgUser := s.username
	cfgPassHash := s.passwordHash
	hasTok := s.hasToken
	tokSum := s.tokenSum
	totpVer := s.totp
	hasPK := len(s.passkeys) > 0
	recHashes := append([]string(nil), s.recoveryHashes...)
	s.stateMu.RUnlock()

	hasPass := cfgUser != "" && cfgPassHash != ""
	var loggedUser string
	credValid := false

	// Check password credentials first when configured
	if hasPass && req.Password != "" {
		userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Username)), []byte(cfgUser)) == 1
		passOK := VerifyPassword(req.Password, cfgPassHash)
		if userOK && passOK {
			credValid = true
			loggedUser = cfgUser
		}
	}

	// Also allow authenticating into cookie session via Bearer token if token auth is enabled
	if !credValid && hasTok {
		candTok := strings.TrimSpace(req.Token)
		if candTok == "" && !hasPass && !hasPK {
			candTok = strings.TrimSpace(req.Password)
		}
		if candTok != "" {
			got := sha256.Sum256([]byte(candTok))
			if subtle.ConstantTimeCompare(got[:], tokSum[:]) == 1 {
				credValid = true
				loggedUser = cfgUser
				if loggedUser == "" {
					loggedUser = "token"
				}
			}
		}
	}

	if !hasPass && !hasTok && !hasPK {
		// Unauthenticated mode
		credValid = true
		loggedUser = "panel"
	}

	if !credValid {
		s.recordAuthFailure(r)
		writeJSONError(w, http.StatusUnauthorized, "نام کاربری، رمز عبور یا توکن نادرست است")
		return
	}

	usedRecovery := false
	if totpVer != nil {
		totpTrim := strings.TrimSpace(req.TOTPCode)
		recTrim := strings.TrimSpace(req.RecoveryCode)
		if totpTrim == "" && recTrim == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "کد ۶ رقمی تایید دو مرحله‌ای (TOTP) یا کد بازیابی الزامی است",
				"requires_totp": true,
			})
			return
		}
		ok2FA := false
		if totpTrim != "" && totpVer.Verify(totpTrim, time.Now().UTC()) {
			ok2FA = true
		} else if recTrim != "" && len(recHashes) > 0 {
			updated, matched := VerifyAndConsumeRecoveryCode(recHashes, recTrim)
			if matched {
				ok2FA = true
				usedRecovery = true
				if err := s.commitRecoveryHashes(updated); err != nil {
					writeJSONError(w, http.StatusInternalServerError, err.Error())
					return
				}
			}
		}
		if !ok2FA {
			s.recordAuthFailure(r)
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":         "کد تایید دو مرحله‌ای یا کد بازیابی نامعتبر است",
				"requires_totp": true,
			})
			return
		}
	}

	s.clearAuthFailure(r)
	if err := s.setSessionCookie(w, r, loggedUser, req.RememberMe); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create session cookie")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      loggedUser,
		"used_recovery": usedRecovery,
		"observed_at":   time.Now().UTC(),
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.sessions.revoke(cookieID(r)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "cannot save logout")
		return
	}
	s.clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": false,
		"logged_out":    true,
	})
}

func (s *Server) handlePasskeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	elig := CheckWebAuthnEligibility(r)
	if !elig.Eligible {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":       elig.ReasonText,
			"reason_code": elig.ReasonCode,
		})
		return
	}

	s.stateMu.RLock()
	pks := append([]PanelPasskey(nil), s.passkeys...)
	s.stateMu.RUnlock()
	if len(pks) == 0 {
		writeJSONError(w, http.StatusNotFound, "هیچ Passkey فعالی برای این پنل ثبت نشده است")
		return
	}

	opts, err := s.webAuthn.BeginLogin(elig, pks)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if allowed, retrySec := s.checkRateLimit(r); !allowed {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", retrySec))
		writeJSONError(w, http.StatusTooManyRequests, fmt.Sprintf("تلاش ناموفق بیش از حد؛ %d ثانیه دیگر امتحان کنید", retrySec))
		return
	}

	var cred AssertionCredential
	if err := decodeControlJSON(w, r, &cred); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.RLock()
	pks := append([]PanelPasskey(nil), s.passkeys...)
	cfgUser := s.username
	s.stateMu.RUnlock()

	credID, nextCount, err := s.webAuthn.FinishLogin(cred, pks)
	if err != nil {
		s.recordAuthFailure(r)
		writeJSONError(w, http.StatusUnauthorized, err.Error())
		return
	}

	s.clearAuthFailure(r)
	if err := s.updatePasskeyCounter(credID, nextCount); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	user := cfgUser
	if user == "" {
		user = "passkey-admin"
	}
	if err := s.setSessionCookie(w, r, user, false); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to create session cookie")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      user,
		"auth_method":   "passkey",
		"observed_at":   time.Now().UTC(),
	})
}

func (s *Server) commitRecoveryHashes(updated []string) error {
	s.stateMu.Lock()
	s.recoveryHashes = append([]string(nil), updated...)
	store := s.cfgStore
	s.stateMu.Unlock()

	if store != nil {
		_, err := store.Update(func(cfg *PanelConfigFile) error {
			cfg.RecoveryCodeHashes = append([]string(nil), updated...)
			return nil
		})
		return err
	}
	return nil
}

func (s *Server) updatePasskeyCounter(credID string, nextCount uint32) error {
	now := time.Now().UTC()
	s.stateMu.Lock()
	for i := range s.passkeys {
		if s.passkeys[i].ID == credID {
			s.passkeys[i].SignCount = nextCount
			s.passkeys[i].LastUsedAt = now
		}
	}
	updated := append([]PanelPasskey(nil), s.passkeys...)
	store := s.cfgStore
	s.stateMu.Unlock()

	if store != nil {
		_, err := store.Update(func(cfg *PanelConfigFile) error {
			cfg.Passkeys = updated
			return nil
		})
		return err
	}
	return nil
}

type panelCredsReq struct {
	CurrentPassword string `json:"current_password"`
	Username        string `json:"username"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handlePanelCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "panel persistence store unavailable")
		return
	}

	var req panelCredsReq
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.RLock()
	oldPassHash := s.passwordHash
	oldUser := s.username
	s.stateMu.RUnlock()

	if oldPassHash != "" && !VerifyPassword(req.CurrentPassword, oldPassHash) {
		writeJSONError(w, http.StatusUnauthorized, "رمز عبور فعلی نادرست است")
		return
	}

	newUser := strings.TrimSpace(req.Username)
	if newUser == "" {
		newUser = oldUser
	}
	if newUser == "" {
		writeJSONError(w, http.StatusBadRequest, "نام کاربری نمی‌تواند خالی باشد")
		return
	}

	newPassHash := oldPassHash
	if req.NewPassword != "" {
		h, err := HashPassword(req.NewPassword)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		newPassHash = h
	}
	if newPassHash == "" {
		writeJSONError(w, http.StatusBadRequest, "رمز عبور جدید الزامی است (حداقل ۶ کاراکتر)")
		return
	}

	// Rotate session HMAC key on password change to invalidate all other sessions.
	nextSessKey := make([]byte, 32)
	if _, err := rand.Read(nextSessKey); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nextSessB64 := base64.StdEncoding.EncodeToString(nextSessKey)

	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.Username = newUser
		cfg.PasswordHash = newPassHash
		cfg.SessionSecretB64 = nextSessB64
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.stateMu.Lock()
	s.username = newUser
	s.passwordHash = newPassHash
	s.sessionKey = nextSessKey
	s.sessions.mu.Lock()
	s.sessions.scope = sessionID(string(nextSessKey))
	s.sessions.entries = nil
	s.sessions.mu.Unlock()
	s.stateMu.Unlock()

	if err := s.setSessionCookie(w, r, newUser, false); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "credentials saved, please sign in again")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":       true,
		"username":    newUser,
		"observed_at": time.Now().UTC(),
	})
}

func (s *Server) handlePanelTOTPSetup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}

	sec, err := GenerateTOTPSecret()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.stateMu.RLock()
	acct := s.username
	s.stateMu.RUnlock()
	if acct == "" {
		acct = "panel"
	}
	uri, err := ProvisioningURI("Raah-Daro", acct, sec)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	qrURI, err := RenderQRDataURI(uri)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	now := time.Now().UTC()
	s.pendingMu.Lock()
	for k, v := range s.pendingTOTP {
		if now.Sub(v.CreatedAt) > 10*time.Minute {
			delete(s.pendingTOTP, k)
		}
	}
	s.pendingTOTP[sec] = pendingTOTPSecret{Secret: sec, CreatedAt: now}
	s.pendingMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"secret":          sec,
		"otpauth_uri":     uri,
		"qr_svg_data_uri": qrURI,
		"account":         acct,
		"issuer":          "Raah-Daro",
	})
}

func (s *Server) handlePanelTOTPEnable(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "panel persistence store unavailable")
		return
	}

	var req struct {
		Secret string `json:"secret"`
		Code   string `json:"code"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	sec := strings.TrimSpace(req.Secret)
	s.pendingMu.Lock()
	_, isPending := s.pendingTOTP[sec]
	s.pendingMu.Unlock()
	if !isPending && sec == "" {
		writeJSONError(w, http.StatusBadRequest, "ابتدا setup را آغاز کنید")
		return
	}

	ver, err := NewTOTPVerifier(sec)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !ver.Verify(strings.TrimSpace(req.Code), time.Now().UTC()) {
		writeJSONError(w, http.StatusUnauthorized, "کد ۶ رقمی وارد شده با کلید تولیدی هم‌خوانی ندارد")
		return
	}

	plainCodes, hashes, err := GenerateRecoveryCodes(8)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.TOTPSecret = sec
		cfg.RecoveryCodeHashes = hashes
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.pendingMu.Lock()
	delete(s.pendingTOTP, sec)
	s.pendingMu.Unlock()

	s.stateMu.Lock()
	s.totpSecret = sec
	s.totp = ver
	s.recoveryHashes = hashes
	s.stateMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"totp_enabled":   true,
		"recovery_codes": plainCodes,
		"observed_at":    time.Now().UTC(),
	})
}

func (s *Server) handlePanelTOTPDisable(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "panel persistence store unavailable")
		return
	}

	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.RLock()
	passHash := s.passwordHash
	totpVer := s.totp
	s.stateMu.RUnlock()

	okVerify := false
	if passHash != "" && req.Password != "" && VerifyPassword(req.Password, passHash) {
		okVerify = true
	} else if totpVer != nil && req.Code != "" && totpVer.Verify(req.Code, time.Now().UTC()) {
		okVerify = true
	} else if passHash == "" && totpVer == nil {
		okVerify = true
	}
	if !okVerify {
		writeJSONError(w, http.StatusUnauthorized, "برای غیرفعال‌سازی 2FA، رمز عبور فعلی یا کد TOTP را وارد کنید")
		return
	}

	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.TOTPSecret = ""
		cfg.RecoveryCodeHashes = nil
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.stateMu.Lock()
	s.totpSecret = ""
	s.totp = nil
	s.recoveryHashes = nil
	s.stateMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"totp_enabled": false,
		"observed_at":  time.Now().UTC(),
	})
}

func (s *Server) handlePanelRecoveryRegenerate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "panel persistence store unavailable")
		return
	}
	s.stateMu.RLock()
	totpActive := s.totp != nil
	s.stateMu.RUnlock()
	if !totpActive {
		writeJSONError(w, http.StatusBadRequest, "ابتدا تایید دو مرحله‌ای TOTP را فعال کنید")
		return
	}

	plainCodes, hashes, err := GenerateRecoveryCodes(8)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.RecoveryCodeHashes = hashes
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.stateMu.Lock()
	s.recoveryHashes = hashes
	s.stateMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"recovery_codes":           plainCodes,
		"recovery_codes_remaining": len(hashes),
		"observed_at":              time.Now().UTC(),
	})
}

func (s *Server) handlePasskeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "passkey persistence requires persistent DataDir")
		return
	}

	elig := CheckWebAuthnEligibility(r)
	if !elig.Eligible {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":       elig.ReasonText,
			"reason_code": elig.ReasonCode,
		})
		return
	}

	var req struct {
		Label string `json:"label"`
	}
	_ = decodeControlJSON(w, r, &req)

	s.stateMu.RLock()
	user := s.username
	pks := append([]PanelPasskey(nil), s.passkeys...)
	s.stateMu.RUnlock()

	opts, err := s.webAuthn.BeginRegistration(elig, user, req.Label, pks)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, opts)
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "passkey persistence requires persistent DataDir")
		return
	}

	var cred RegistrationCredential
	if err := decodeControlJSON(w, r, &cred); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	pk, err := s.webAuthn.FinishRegistration(cred)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.stateMu.Lock()
	replaced := false
	for i := range s.passkeys {
		if s.passkeys[i].ID == pk.ID {
			s.passkeys[i] = pk
			replaced = true
			break
		}
	}
	if !replaced {
		s.passkeys = append(s.passkeys, pk)
	}
	updated := append([]PanelPasskey(nil), s.passkeys...)
	s.stateMu.Unlock()

	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.Passkeys = updated
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"added":         true,
		"passkey":       pk,
		"passkey_count": len(updated),
		"observed_at":   time.Now().UTC(),
	})
}

func (s *Server) handlePasskeyRemove(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if err := checkSameOrigin(r); err != nil {
		writeJSONError(w, http.StatusForbidden, err.Error())
		return
	}
	if s.cfgStore == nil {
		writeJSONError(w, http.StatusMethodNotAllowed, "passkey persistence requires persistent DataDir")
		return
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := decodeControlJSON(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "passkey id is required")
		return
	}

	s.stateMu.Lock()
	next := make([]PanelPasskey, 0, len(s.passkeys))
	found := false
	for _, pk := range s.passkeys {
		if pk.ID == id {
			found = true
			continue
		}
		next = append(next, pk)
	}
	hasFallbackAuth := (s.username != "" && s.passwordHash != "") || s.hasToken
	if found && len(next) == 0 && !hasFallbackAuth {
		s.stateMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, "نمی‌توان آخرین Passkey را بدون تنظیم رمز عبور یا توکن حذف کرد (جلوگیری از قفل شدن پنل)")
		return
	}
	if found {
		s.passkeys = next
	}
	s.stateMu.Unlock()

	if !found {
		writeJSONError(w, http.StatusNotFound, "Passkey مورد نظر یافت نشد")
		return
	}

	if _, err := s.cfgStore.Update(func(cfg *PanelConfigFile) error {
		cfg.Passkeys = next
		return nil
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"removed":       true,
		"passkey_count": len(next),
		"observed_at":   time.Now().UTC(),
	})
}
