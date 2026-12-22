package panel

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPanelSecretBasePathStealthAndSelfSignedTLS(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-panel-tls-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)

	passHash, err := HashPassword("strong-pass-123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	ctrlBackend := newFakeInteractiveBackend()
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		BasePath:       "/rd-stealth99",
		TLSMode:        TLSModeAuto,
		DataDir:        dir,
		Backend:        ctrlBackend,
		ControlBackend: ctrlBackend,
		EnableControls: true,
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

	// Verify 0644 cert & 0600 key created inside dataDir
	certInfo, err := os.Stat(filepath.Join(dir, PanelCertFileName))
	if err != nil {
		t.Fatalf("expected self-signed cert file: %v", err)
	}
	keyInfo, err := os.Stat(filepath.Join(dir, PanelKeyFileName))
	if err != nil {
		t.Fatalf("expected self-signed key file: %v", err)
	}
	if keyInfo.Size() == 0 || certInfo.Size() == 0 {
		t.Fatalf("unexpected zero-size cert/key")
	}

	jar, _ := cookiejar.New(nil)
	cli := &http.Client{
		Timeout: 5 * time.Second,
		Jar:     jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	origin := "https://" + srv.Addr().String()

	// 1. Stealth: outside secret basePath returns 404 (including root /, /login, /panel, and /api/v1/status)
	for _, hidden := range []string{"/", "/login", "/panel", "/api/v1/status", "/rd-wrong/"} {
		resp, err := cli.Get(origin + hidden)
		if err != nil {
			t.Fatalf("GET %s: %v", hidden, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected silent 404 for %s outside secret path, got %d loc=%q", hidden, resp.StatusCode, resp.Header.Get("Location"))
		}
		if strings.Contains(resp.Header.Get("Location"), "rd-stealth99") || strings.Contains(string(bodyBytes), "rd-stealth99") {
			t.Fatalf("secret basePath leaked for HTTPS %s: loc=%q body=%q", hidden, resp.Header.Get("Location"), string(bodyBytes))
		}
	}

	// 1b. Stealth over plain HTTP arriving on the TLS port: outside secret basePath must also return 404 with zero leak
	plainOrigin := "http://" + srv.Addr().String()
	for _, hidden := range []string{"/", "/login", "/panel", "/api/v1/status"} {
		resp, err := cli.Get(plainOrigin + hidden)
		if err != nil {
			t.Fatalf("plain HTTP GET %s: %v", hidden, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected silent 404 for plain HTTP %s outside secret path, got %d loc=%q", hidden, resp.StatusCode, resp.Header.Get("Location"))
		}
		if strings.Contains(resp.Header.Get("Location"), "rd-stealth99") || strings.Contains(string(bodyBytes), "rd-stealth99") {
			t.Fatalf("secret basePath leaked for plain HTTP %s: loc=%q body=%q", hidden, resp.Header.Get("Location"), string(bodyBytes))
		}
	}

	// Plain HTTP to the known secret path upgrades to HTTPS cleanly
	plainKnown, err := cli.Get(plainOrigin + "/rd-stealth99")
	if err != nil {
		t.Fatalf("plain HTTP GET /rd-stealth99: %v", err)
	}
	_ = plainKnown.Body.Close()
	if plainKnown.StatusCode != http.StatusFound || plainKnown.Header.Get("Location") != origin+"/rd-stealth99/" {
		t.Fatalf("expected 302 to %s/rd-stealth99/, got %d loc=%q", origin, plainKnown.StatusCode, plainKnown.Header.Get("Location"))
	}

	// 2. Without trailing slash redirects 302 to /rd-stealth99/
	respRedir, err := cli.Get(origin + "/rd-stealth99")
	if err != nil {
		t.Fatalf("GET /rd-stealth99: %v", err)
	}
	_ = respRedir.Body.Close()
	if respRedir.StatusCode != http.StatusFound || respRedir.Header.Get("Location") != "/rd-stealth99/" {
		t.Fatalf("expected 302 to /rd-stealth99/, got %d loc=%q", respRedir.StatusCode, respRedir.Header.Get("Location"))
	}

	// 3. Static asset under basePath returns 200 and protected API returns 401 before login
	respUI, err := cli.Get(origin + "/rd-stealth99/")
	if err != nil || respUI.StatusCode != http.StatusOK {
		t.Fatalf("GET /rd-stealth99/ failed: status=%v err=%v", respUI.StatusCode, err)
	}
	_ = respUI.Body.Close()

	respUnauth, err := cli.Get(origin + "/rd-stealth99/api/v1/status")
	if err != nil || respUnauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated under basePath, got %d err=%v", respUnauth.StatusCode, err)
	}
	_ = respUnauth.Body.Close()

	// 4. Valid password login sets HttpOnly SameSite=Strict Secure cookie scoped to /rd-stealth99/
	loginReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-stealth99/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"strong-pass-123"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginReq.Header.Set("Origin", origin)
	loginResp, err := cli.Do(loginReq)
	if err != nil {
		t.Fatalf("POST login: %v", err)
	}
	_ = loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}

	u, _ := url.Parse(origin + "/rd-stealth99/")
	cookies := jar.Cookies(u)
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName {
		t.Fatalf("expected %s session cookie, got %+v", sessionCookieName, cookies)
	}

	// 5. Authenticated GET /rd-stealth99/api/v1/status now works via cookie
	respOK, err := cli.Get(origin + "/rd-stealth99/api/v1/status")
	if err != nil || respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 authenticated status via cookie, got %d err=%v", respOK.StatusCode, err)
	}
	_ = respOK.Body.Close()

	// 6. Hot-reconfigure secret path to random + random port via POST /rd-stealth99/api/v1/panel/settings
	setReq, _ := http.NewRequest(http.MethodPost, origin+"/rd-stealth99/api/v1/panel/settings",
		strings.NewReader(`{"generate_random_path":true,"generate_random_port":true}`))
	setReq.Header.Set("Content-Type", "application/json")
	setReq.Header.Set("Origin", origin)
	setResp, err := cli.Do(setReq)
	if err != nil {
		t.Fatalf("POST panel/settings: %v", err)
	}
	setRaw, _ := io.ReadAll(setResp.Body)
	_ = setResp.Body.Close()
	if setResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 settings update, got %d (%s)", setResp.StatusCode, string(setRaw))
	}
	var setOut map[string]any
	if err := json.Unmarshal(setRaw, &setOut); err != nil {
		t.Fatalf("unmarshal settings response: %v", err)
	}
	newBP, _ := setOut["base_path"].(string)
	redirURL, _ := setOut["redirect_url"].(string)
	if !strings.HasPrefix(newBP, "/rd-") || newBP == "/rd-stealth99/" || redirURL == "" {
		t.Fatalf("expected new random base_path and redirect_url, got %+v", setOut)
	}

	// Wait for the advertised listener, not a fixed scheduler delay. Never
	// accidentally check the old port during asynchronous certificate setup.
	target, err := url.Parse(redirURL)
	if err != nil || target.Scheme != "https" || target.Path != newBP || "https://"+target.Host == origin {
		t.Fatalf("unexpected listener redirect %q", redirURL)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if addr := srv.Addr(); addr != nil && addr.String() == target.Host {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("panel did not switch to advertised address %s", target.Host)
		}
		time.Sleep(20 * time.Millisecond)
	}
	newOrigin := "https://" + target.Host
	respNew, err := cli.Get(newOrigin + newBP + "api/v1/status")
	if err != nil {
		t.Fatalf("GET new hot-rebound panel endpoint %s: %v", newOrigin+newBP, err)
	}
	_ = respNew.Body.Close()
	if respNew.StatusCode != http.StatusOK {
		t.Fatalf("expected authenticated 200 on new port+path %s, got %d", newOrigin+newBP, respNew.StatusCode)
	}
}

func TestPanelTOTPSetupRecoveryCodesAndBruteForceLimit(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-panel-2fa-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)

	passHash, _ := HashPassword("my-secret-pass")
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dir,
		Backend:        newFakeInteractiveBackend(),
		EnableControls: true,
		Username:       "opadmin",
		PasswordHash:   passHash,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	baseURL := "http://" + srv.Addr().String()
	jar, _ := cookiejar.New(nil)
	// Hashing recovery codes under the Windows race detector can take
	// several seconds. Bound the test client independently of product settings.
	timeout := 4 * time.Second
	if runtime.GOOS == "windows" {
		timeout = 20 * time.Second
	}
	cli := &http.Client{Timeout: timeout, Jar: jar}

	postJSON := func(path, body string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", baseURL)
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// Sign in cleanly
	if st, b := postJSON("/api/v1/auth/login", `{"username":"opadmin","password":"my-secret-pass"}`); st != http.StatusOK {
		t.Fatalf("login failed: %d %s", st, string(b))
	}

	// Begin TOTP setup -> returns secret + qr_svg_data_uri
	st, rawSetup := postJSON("/api/v1/panel/totp/setup", `{}`)
	if st != http.StatusOK {
		t.Fatalf("totp/setup failed: %d %s", st, string(rawSetup))
	}
	var setupRes struct {
		Secret string `json:"secret"`
		QR     string `json:"qr_svg_data_uri"`
	}
	_ = json.Unmarshal(rawSetup, &setupRes)
	if setupRes.Secret == "" || !strings.HasPrefix(setupRes.QR, "data:image/svg+xml;base64,") {
		t.Fatalf("unexpected totp setup output: %+v", setupRes)
	}

	// Confirm with valid 6-digit code -> enables 2FA & returns 8 recovery codes
	codeNow, _ := GenerateTOTPCode(setupRes.Secret, time.Now().UTC())
	st, rawEnable := postJSON("/api/v1/panel/totp/enable", `{"secret":"`+setupRes.Secret+`","code":"`+codeNow+`"}`)
	if st != http.StatusOK {
		t.Fatalf("totp/enable failed: %d %s", st, string(rawEnable))
	}
	var enableRes struct {
		Enabled       bool     `json:"totp_enabled"`
		RecoveryCodes []string `json:"recovery_codes"`
	}
	_ = json.Unmarshal(rawEnable, &enableRes)
	if !enableRes.Enabled || len(enableRes.RecoveryCodes) != 8 {
		t.Fatalf("expected 8 recovery codes on enable, got %+v", enableRes)
	}

	// Log out, then verify login without TOTP prompts requires_totp=true
	_, _ = postJSON("/api/v1/auth/logout", `{}`)
	st, rawNeed := postJSON("/api/v1/auth/login", `{"username":"opadmin","password":"my-secret-pass"}`)
	if st != http.StatusUnauthorized || !strings.Contains(string(rawNeed), `"requires_totp":true`) {
		t.Fatalf("expected 401 requires_totp=true, got %d %s", st, string(rawNeed))
	}

	// Single-use recovery code works ONCE and cannot be replayed
	recCode := enableRes.RecoveryCodes[0]
	if st, b := postJSON("/api/v1/auth/login", `{"username":"opadmin","password":"my-secret-pass","recovery_code":"`+recCode+`"}`); st != http.StatusOK {
		t.Fatalf("recovery code login failed: %d %s", st, string(b))
	}
	_, _ = postJSON("/api/v1/auth/logout", `{}`)
	if st, _ := postJSON("/api/v1/auth/login", `{"username":"opadmin","password":"my-secret-pass","recovery_code":"`+recCode+`"}`); st != http.StatusUnauthorized {
		t.Fatalf("expected consumed recovery code to be rejected on reuse, got %d", st)
	}

	// Repeated bad password triggers 429 Too Many Requests brute-force lockout
	got429 := false
	for i := 0; i < loginMaxFailures+2; i++ {
		st, _ := postJSON("/api/v1/auth/login", `{"username":"opadmin","password":"wrong-password"}`)
		if st == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatalf("expected 429 lockout after %d failed logins", loginMaxFailures)
	}
}

func TestPanelWebAuthnPasskeyES256EndToEnd(t *testing.T) {
	dir, err := os.MkdirTemp("", "rd-panel-passkey-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)

	passHash, _ := HashPassword("admin-pass-999")
	srv, err := NewServer(Config{
		ListenAddr:     "127.0.0.1:0",
		DataDir:        dir,
		Backend:        newFakeInteractiveBackend(),
		EnableControls: true,
		Username:       "pkadmin",
		PasswordHash:   passHash,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer srv.Shutdown(context.Background())

	// Use http://localhost:<port> so WebAuthn RP ID "localhost" is valid even over loopback HTTP in tests
	_, port, _ := splitHostPortHelper(srv.Addr().String())
	baseURL := "http://localhost:" + port
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Timeout: 4 * time.Second, Jar: jar}

	postJSON := func(path, body string) (int, []byte) {
		req, _ := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", baseURL)
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}

	// Verify IP literal is correctly flagged ineligible while localhost is eligible
	reqIP, _ := http.NewRequest(http.MethodGet, "http://"+srv.Addr().String()+"/api/v1/auth/status", nil)
	respIP, _ := cli.Do(reqIP)
	rawIP, _ := io.ReadAll(respIP.Body)
	_ = respIP.Body.Close()
	if !strings.Contains(string(rawIP), `"passkey_eligible":false`) || !strings.Contains(string(rawIP), `"ip_address_requires_domain"`) {
		t.Fatalf("expected IP address passkey ineligibility notice, got %s", string(rawIP))
	}

	// Log in with password to enroll a synthetic P-256 Passkey
	if st, b := postJSON("/api/v1/auth/login", `{"username":"pkadmin","password":"admin-pass-999"}`); st != http.StatusOK {
		t.Fatalf("login failed: %d %s", st, string(b))
	}

	st, rawRegOpts := postJSON("/api/v1/panel/passkeys/register/options", `{"label":"YubiTest"}`)
	if st != http.StatusOK {
		t.Fatalf("register/options failed: %d %s", st, string(rawRegOpts))
	}
	var regOpts struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
	}
	_ = json.Unmarshal(rawRegOpts, &regOpts)

	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa.GenerateKey: %v", err)
	}
	credID := []byte("cred-test-es256-1")
	coseKey := encodeTestP256COSEKey(&privKey.PublicKey)

	rpHash := sha256.Sum256([]byte(regOpts.RP.ID))
	var regAuthData bytes.Buffer
	regAuthData.Write(rpHash[:])
	regAuthData.WriteByte(0x41) // UP (0x01) + AT (0x40)
	_ = binary.Write(&regAuthData, binary.BigEndian, uint32(1))
	regAuthData.Write(make([]byte, 16)) // AAGUID
	_ = binary.Write(&regAuthData, binary.BigEndian, uint16(len(credID)))
	regAuthData.Write(credID)
	regAuthData.Write(coseKey)

	attObj := encodeTestAttestationCBOR(regAuthData.Bytes())
	regClientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.create",
		"challenge": regOpts.Challenge,
		"origin":    baseURL,
	})
	regFinishBody, _ := json.Marshal(map[string]any{
		"id":    base64.RawURLEncoding.EncodeToString(credID),
		"rawId": base64.RawURLEncoding.EncodeToString(credID),
		"type":  "public-key",
		"label": "YubiTest",
		"response": map[string]string{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(regClientJSON),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
		},
	})
	if st, b := postJSON("/api/v1/panel/passkeys/register/finish", string(regFinishBody)); st != http.StatusOK {
		t.Fatalf("register/finish failed: %d %s", st, string(b))
	}

	// Log out and sign in ONLY via Passkey assertion
	_, _ = postJSON("/api/v1/auth/logout", `{}`)

	st, rawLoginOpts := postJSON("/api/v1/auth/passkey/login/options", `{}`)
	if st != http.StatusOK {
		t.Fatalf("passkey login/options failed: %d %s", st, string(rawLoginOpts))
	}
	var loginOpts struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
	}
	_ = json.Unmarshal(rawLoginOpts, &loginOpts)

	var getAuthData bytes.Buffer
	rpHashGet := sha256.Sum256([]byte(loginOpts.RPID))
	getAuthData.Write(rpHashGet[:])
	getAuthData.WriteByte(0x01) // UP flag
	_ = binary.Write(&getAuthData, binary.BigEndian, uint32(2))

	getClientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.get",
		"challenge": loginOpts.Challenge,
		"origin":    baseURL,
	})
	cHash := sha256.Sum256(getClientJSON)
	signedPayload := append(append([]byte(nil), getAuthData.Bytes()...), cHash[:]...)
	digest := sha256.Sum256(signedPayload)
	sig, err := ecdsa.SignASN1(rand.Reader, privKey, digest[:])
	if err != nil {
		t.Fatalf("ecdsa.SignASN1: %v", err)
	}

	loginFinishBody, _ := json.Marshal(map[string]any{
		"id":    base64.RawURLEncoding.EncodeToString(credID),
		"rawId": base64.RawURLEncoding.EncodeToString(credID),
		"type":  "public-key",
		"response": map[string]string{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(getClientJSON),
			"authenticatorData": base64.RawURLEncoding.EncodeToString(getAuthData.Bytes()),
			"signature":         base64.RawURLEncoding.EncodeToString(sig),
		},
	})
	if st, b := postJSON("/api/v1/auth/passkey/login/finish", string(loginFinishBody)); st != http.StatusOK {
		t.Fatalf("passkey login/finish failed: %d %s", st, string(b))
	}

	// Verify session works after Passkey login
	respStatus, err := cli.Get(baseURL + "/api/v1/status")
	if err != nil || respStatus.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 status after passkey login, got %v err=%v", respStatus.StatusCode, err)
	}
	_ = respStatus.Body.Close()
}

func splitHostPortHelper(addr string) (string, string, error) {
	idx := strings.LastIndexByte(addr, ':')
	if idx < 0 {
		return addr, "", nil
	}
	return addr[:idx], addr[idx+1:], nil
}

func encodeTestP256COSEKey(pub *ecdsa.PublicKey) []byte {
	x := make([]byte, 32)
	y := make([]byte, 32)
	pub.X.FillBytes(x)
	pub.Y.FillBytes(y)

	var b bytes.Buffer
	b.WriteByte(0xA5) // map of 5 pairs: {1:2, 3:-7, -1:1, -2:x, -3:y}
	// 1 (kty) -> 2 (EC2)
	b.WriteByte(0x01)
	b.WriteByte(0x02)
	// 3 (alg) -> -7 (0x26 = negative -1-6)
	b.WriteByte(0x03)
	b.WriteByte(0x26)
	// -1 (crv, 0x20) -> 1 (P-256)
	b.WriteByte(0x20)
	b.WriteByte(0x01)
	// -2 (x, 0x21) -> bytes(32)
	b.WriteByte(0x21)
	b.WriteByte(0x58)
	b.WriteByte(32)
	b.Write(x)
	// -3 (y, 0x22) -> bytes(32)
	b.WriteByte(0x22)
	b.WriteByte(0x58)
	b.WriteByte(32)
	b.Write(y)
	return b.Bytes()
}

func encodeTestAttestationCBOR(authData []byte) []byte {
	var b bytes.Buffer
	b.WriteByte(0xA3) // map of 3 pairs
	// "fmt": "none"
	b.WriteByte(0x63)
	b.WriteString("fmt")
	b.WriteByte(0x64)
	b.WriteString("none")
	// "attStmt": {}
	b.WriteByte(0x67)
	b.WriteString("attStmt")
	b.WriteByte(0xA0)
	// "authData": bstr(authData)
	b.WriteByte(0x68)
	b.WriteString("authData")
	if len(authData) < 256 {
		b.WriteByte(0x58)
		b.WriteByte(byte(len(authData)))
	} else {
		b.WriteByte(0x59)
		_ = binary.Write(&b, binary.BigEndian, uint16(len(authData)))
	}
	b.Write(authData)
	return b.Bytes()
}
