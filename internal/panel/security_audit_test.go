package panel

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPanelSecurityAuditContracts(t *testing.T) {
	// 1. Default bind address must be strictly loopback (127.0.0.1), never 0.0.0.0.
	host, _, err := net.SplitHostPort(DefaultListenAddr)
	if err != nil {
		t.Fatalf("DefaultListenAddr %q invalid: %v", DefaultListenAddr, err)
	}
	if host != "127.0.0.1" {
		t.Fatalf("expected DefaultListenAddr host 127.0.0.1, got %q", host)
	}
	srvDefault, err := NewServer(Config{Backend: newFakeInteractiveBackend()})
	if err != nil {
		t.Fatalf("NewServer default: %v", err)
	}
	defHost, _, err := net.SplitHostPort(srvDefault.listenAddr)
	if err != nil || defHost != "127.0.0.1" {
		t.Fatalf("expected default Server listenAddr on 127.0.0.1, got %q (err=%v)", srvDefault.listenAddr, err)
	}

	dir, err := os.MkdirTemp("", "rd-panel-audit-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)

	passHash, err := HashPassword("AuditTestPass#2026")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	ctrlBackend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		BasePath:       "/rd-audit77",
		TLSMode:        TLSModeAuto,
		DataDir:        dir,
		Backend:        ctrlBackend,
		ControlBackend: ctrlBackend,
		EnableControls: true,
		AuthToken:      "audit-bearer-token-value",
		Username:       "admin",
		PasswordHash:   passHash,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()

	cli := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	origin := "https://" + srv.Addr().String()

	// 2. Stealth: unknown paths outside secret base path return silent 404 with no Location header.
	for _, p := range []string{"/", "/login", "/panel", "/api/v1/status", "/rd-wrong-secret/"} {
		resp, err := cli.Get(origin + p)
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("stealth path %s: expected 404, got %d", p, resp.StatusCode)
		}
		if loc := resp.Header.Get("Location"); loc != "" {
			t.Fatalf("stealth path %s leaked Location %q", p, loc)
		}
	}
	// Exact no-slash secret path returns 302 to trailing-slash secret path.
	redir, err := cli.Get(origin + "/rd-audit77")
	if err != nil {
		t.Fatalf("GET /rd-audit77: %v", err)
	}
	_ = redir.Body.Close()
	if redir.StatusCode != http.StatusFound || redir.Header.Get("Location") != "/rd-audit77/" {
		t.Fatalf("expected 302 -> /rd-audit77/, got %d loc=%q", redir.StatusCode, redir.Header.Get("Location"))
	}

	// 3. Auth: unauthenticated, wrong password, wrong token, and expired session are all rejected.
	unauthResp, err := cli.Get(origin + "/rd-audit77/api/v1/status")
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	unauthBody, _ := io.ReadAll(unauthResp.Body)
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated status, got %d", unauthResp.StatusCode)
	}
	if strings.Contains(string(unauthBody), "daemon_running") {
		t.Fatalf("unauthenticated response leaked status payload: %s", string(unauthBody))
	}

	// Wrong password
	badPassReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-audit77/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"wrong-password"}`))
	badPassReq.Header.Set("Content-Type", "application/json")
	badPassReq.Header.Set("Origin", origin)
	badPassResp, err := cli.Do(badPassReq)
	if err != nil {
		t.Fatalf("wrong password POST: %v", err)
	}
	_ = badPassResp.Body.Close()
	if badPassResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", badPassResp.StatusCode)
	}

	// Wrong bearer token
	badTokReq, _ := http.NewRequest(http.MethodGet, origin+"/rd-audit77/api/v1/status", nil)
	badTokReq.Header.Set("Authorization", "Bearer wrong-token-123")
	badTokResp, err := cli.Do(badTokReq)
	if err != nil {
		t.Fatalf("wrong token GET: %v", err)
	}
	_ = badTokResp.Body.Close()
	if badTokResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong bearer token, got %d", badTokResp.StatusCode)
	}

	// Expired session cookie
	srv.stateMu.RLock()
	expiredTok, _, err := signSessionToken(srv.sessionKey, "admin", srv.passwordHash, -1*time.Minute)
	srv.stateMu.RUnlock()
	if err != nil {
		t.Fatalf("signSessionToken expired: %v", err)
	}
	expReq, _ := http.NewRequest(http.MethodGet, origin+"/rd-audit77/api/v1/status", nil)
	expReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: expiredTok})
	expResp, err := cli.Do(expReq)
	if err != nil {
		t.Fatalf("expired cookie GET: %v", err)
	}
	_ = expResp.Body.Close()
	if expResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired session cookie, got %d", expResp.StatusCode)
	}

	// 4. Valid login sets HttpOnly, SameSite=Strict, Secure cookie over TLS.
	loginReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-audit77/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"AuditTestPass#2026"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", origin)
	loginResp, err := cli.Do(loginReq)
	if err != nil {
		t.Fatalf("valid login POST: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}
	var sessCookie *http.Cookie
	for _, c := range loginResp.Cookies() {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
	}
	if sessCookie == nil {
		t.Fatalf("expected session cookie %s on login", sessionCookieName)
	}
	if !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteStrictMode || !sessCookie.Secure {
		t.Fatalf("cookie flags violation: HttpOnly=%v SameSite=%v Secure=%v",
			sessCookie.HttpOnly, sessCookie.SameSite, sessCookie.Secure)
	}

	// 5. Security headers + strict CSP script-src (no unsafe-inline) + Cache-Control: no-store on API.
	authReq, _ := http.NewRequest(http.MethodGet, origin+"/rd-audit77/api/v1/status", nil)
	authReq.AddCookie(sessCookie)
	authResp, err := cli.Do(authReq)
	if err != nil {
		t.Fatalf("auth status GET: %v", err)
	}
	_ = authResp.Body.Close()
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 authenticated status, got %d", authResp.StatusCode)
	}
	csp := authResp.Header.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("missing Content-Security-Policy header")
	}
	for _, directive := range strings.Split(csp, ";") {
		d := strings.TrimSpace(directive)
		if strings.HasPrefix(d, "script-src") && strings.Contains(d, "unsafe-inline") {
			t.Fatalf("CSP script-src must not allow unsafe-inline: %q", csp)
		}
	}
	if authResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", authResp.Header.Get("X-Content-Type-Options"))
	}
	if authResp.Header.Get("Referrer-Policy") == "" {
		t.Fatalf("expected Referrer-Policy header")
	}
	if authResp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on API, got %q", authResp.Header.Get("Cache-Control"))
	}

	// 6. CSRF / Foreign Origin rejection on state-changing POST.
	csrfReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-audit77/api/v1/policy/mode",
		strings.NewReader(`{"mode":"quality"}`))
	csrfReq.Header.Set("Content-Type", "application/json")
	csrfReq.Header.Set("Origin", "https://attacker.example")
	csrfReq.AddCookie(sessCookie)
	csrfResp, err := cli.Do(csrfReq)
	if err != nil {
		t.Fatalf("CSRF POST: %v", err)
	}
	_ = csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign Origin POST, got %d", csrfResp.StatusCode)
	}

	// 7. Oversized request body (> 1 MiB) is rejected.
	bigPayload := `{"mode":"` + strings.Repeat("a", (1<<20)+1024) + `"}`
	bigReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-audit77/api/v1/policy/mode",
		bytes.NewBufferString(bigPayload))
	bigReq.Header.Set("Content-Type", "application/json")
	bigReq.Header.Set("Origin", origin)
	bigReq.AddCookie(sessCookie)
	bigResp, err := cli.Do(bigReq)
	if err != nil {
		t.Fatalf("oversized POST: %v", err)
	}
	_ = bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusBadRequest && bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 400 or 413 for oversized body, got %d", bigResp.StatusCode)
	}
}
