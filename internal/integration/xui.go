package integration

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/logs"
)

const maxXUIResponseBytes = 16 << 20

// XUIConfig configures the strictly read-only 3x-ui Panel REST API discovery client.
// Direct SQLite (x-ui.db) reads and any mutating API endpoints are intentionally omitted.
type XUIConfig struct {
	BaseURL            string
	Username           string
	Password           string
	TwoFactorCode      string
	InsecureSkipVerify bool
	Timeout            time.Duration
}

// RedactedURL strips embedded HTTP userinfo, query parameters, and fragments before logging/display.
func RedactedURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return logs.Redact(raw)
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func (c XUIConfig) withDefaults() XUIConfig {
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Username = strings.TrimSpace(c.Username)
	if c.Timeout <= 0 {
		c.Timeout = 10 * time.Second
	}
	return c
}

// Validate validates read-only 3x-ui REST API client configuration without performing network I/O.
func (c XUIConfig) Validate() error {
	c = c.withDefaults()
	if c.BaseURL == "" {
		return errors.New("3x-ui panel URL is required (--xui-url)")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid 3x-ui panel URL %q (expected http:// or https:// URL)", RedactedURL(c.BaseURL))
	}
	if u.User != nil {
		return errors.New("do not embed credentials in --xui-url; pass --xui-user or RAAH_DARO_XUI_USER / RAAH_DARO_XUI_PASS")
	}
	if c.Username == "" {
		return errors.New("3x-ui username is required (--xui-user or RAAH_DARO_XUI_USER)")
	}
	if c.Password == "" {
		return errors.New("3x-ui password is required (--xui-pass or RAAH_DARO_XUI_PASS)")
	}
	return nil
}

// XUIClient queries a 3x-ui/x-ui panel over its authenticated REST API solely to list inbounds.
type XUIClient struct {
	cfg        XUIConfig
	httpClient *http.Client
}

// NewXUIClient creates a strictly read-only 3x-ui panel client with cookie session state and secret scrubbing.
func NewXUIClient(cfg XUIConfig) (*XUIClient, error) {
	cfg = cfg.withDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize session cookie jar: %w", err)
	}

	if cfg.InsecureSkipVerify {
		log.Printf("WARNING: 3x-ui TLS certificate verification is disabled (InsecureSkipVerify=true) for %s; connection is vulnerable to MITM attacks", RedactedURL(cfg.BaseURL))
	}

	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.InsecureSkipVerify,
		},
	}

	hc := &http.Client{
		Timeout:   cfg.Timeout,
		Jar:       jar,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after too many HTTP redirects")
			}
			return nil
		},
	}

	return &XUIClient{
		cfg:        cfg,
		httpClient: hc,
	}, nil
}

type xuiAPIEnvelope struct {
	Success bool            `json:"success"`
	Msg     string          `json:"msg"`
	Obj     json.RawMessage `json:"obj"`
}

type xuiInboundObj struct {
	ID             int             `json:"id"`
	Enable         bool            `json:"enable"`
	Remark         string          `json:"remark"`
	Listen         string          `json:"listen"`
	Port           json.RawMessage `json:"port"`
	Protocol       string          `json:"protocol"`
	Settings       json.RawMessage `json:"settings"`
	StreamSettings json.RawMessage `json:"streamSettings"`
	Tag            string          `json:"tag"`
}

// Discover authenticates read-only against 3x-ui, fetches configured inbounds, strips all client secrets,
// and returns normalized inbound metadata ready for Port Mapping planning.
func (c *XUIClient) Discover(ctx context.Context) (*DiscoveryReport, error) {
	if err := c.login(ctx); err != nil {
		return nil, err
	}

	inbounds, usedPath, err := c.fetchInboundsList(ctx)
	if err != nil {
		return nil, err
	}

	rep := &DiscoveryReport{
		Version:    IntegrationFormatVersion,
		Source:     Source3xUI,
		SourceRef:  RedactedURL(c.cfg.BaseURL) + usedPath,
		ObservedAt: time.Now().UTC(),
		Inbounds:   make([]DiscoveredInbound, 0, len(inbounds)),
	}

	for _, rawIn := range inbounds {
		item := normalizeInboundFields(inboundRawSpec{
			Source:         Source3xUI,
			ID:             strconv.Itoa(rawIn.ID),
			Tag:            rawIn.Tag,
			Remark:         rawIn.Remark,
			Enabled:        rawIn.Enable,
			HasEnableField: true,
			Listen:         rawIn.Listen,
			PortRaw:        rawIn.Port,
			AppProtocol:    rawIn.Protocol,
			SettingsRaw:    rawIn.Settings,
			StreamRaw:      rawIn.StreamSettings,
		})
		rep.Inbounds = append(rep.Inbounds, item)
	}

	return rep, nil
}

func (c *XUIClient) scrubError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	for _, secret := range []string{c.cfg.Password, c.cfg.TwoFactorCode} {
		if len(secret) >= 2 {
			msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
		}
	}
	if len(c.cfg.Username) >= 2 {
		msg = strings.ReplaceAll(msg, c.cfg.Username, "[REDACTED_USER]")
	}
	return errors.New(logs.Redact(msg))
}

func (c *XUIClient) login(ctx context.Context) error {
	payload := map[string]string{
		"username": c.cfg.Username,
		"password": c.cfg.Password,
	}
	if strings.TrimSpace(c.cfg.TwoFactorCode) != "" {
		payload["twoFactorCode"] = strings.TrimSpace(c.cfg.TwoFactorCode)
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return errors.New("failed to encode login payload")
	}

	loginURL := c.cfg.BaseURL + "/login"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return c.scrubError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("3x-ui login request failed: %w", c.scrubError(err))
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxXUIResponseBytes))
	if err != nil {
		return fmt.Errorf("3x-ui login read failed: %w", c.scrubError(err))
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("3x-ui login rejected with HTTP %d (%s)", resp.StatusCode, hintHTMLBasePath(respBytes))
	}

	if looksLikeHTML(respBytes) {
		return fmt.Errorf("3x-ui login returned HTML instead of JSON; verify --xui-url includes any configured webBasePath (%s)", RedactedURL(c.cfg.BaseURL))
	}

	var env xuiAPIEnvelope
	if err := json.Unmarshal(respBytes, &env); err != nil {
		return fmt.Errorf("3x-ui login returned invalid JSON: %w", c.scrubError(err))
	}
	if !env.Success {
		msg := strings.TrimSpace(env.Msg)
		if msg == "" {
			msg = "authentication failed"
		}
		return fmt.Errorf("3x-ui login denied: %s", c.scrubError(errors.New(msg)))
	}
	return nil
}

func (c *XUIClient) fetchInboundsList(ctx context.Context) ([]xuiInboundObj, string, error) {
	// Strictly read-only endpoints across modern MHSanaei/3x-ui and legacy x-ui variants.
	candidates := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/panel/api/inbounds/list"},
		{http.MethodPost, "/panel/inbound/list"},
		{http.MethodPost, "/xui/inbound/list"},
		{http.MethodGet, "/xui/API/inbounds"},
	}

	var lastErr error
	for _, cand := range candidates {
		req, err := http.NewRequestWithContext(ctx, cand.method, c.cfg.BaseURL+cand.path, nil)
		if err != nil {
			lastErr = c.scrubError(err)
			continue
		}
		req.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("3x-ui %s %s failed: %w", cand.method, cand.path, c.scrubError(err))
			continue
		}
		respBytes, rerr := io.ReadAll(io.LimitReader(resp.Body, maxXUIResponseBytes))
		_ = resp.Body.Close()
		if rerr != nil {
			lastErr = fmt.Errorf("3x-ui %s read failed: %w", cand.path, c.scrubError(rerr))
			continue
		}

		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			lastErr = fmt.Errorf("3x-ui endpoint %s unavailable (HTTP %d)", cand.path, resp.StatusCode)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return nil, "", fmt.Errorf("3x-ui endpoint %s returned HTTP %d", cand.path, resp.StatusCode)
		}
		if looksLikeHTML(respBytes) {
			lastErr = fmt.Errorf("3x-ui endpoint %s returned HTML login/page instead of JSON (verify webBasePath in --xui-url)", cand.path)
			continue
		}

		var env xuiAPIEnvelope
		if err := json.Unmarshal(respBytes, &env); err != nil {
			return nil, "", fmt.Errorf("3x-ui %s returned invalid JSON: %w", cand.path, c.scrubError(err))
		}
		if !env.Success {
			msg := strings.TrimSpace(env.Msg)
			if msg == "" {
				msg = "panel API reported failure"
			}
			return nil, "", fmt.Errorf("3x-ui %s denied: %s", cand.path, c.scrubError(errors.New(msg)))
		}

		var items []xuiInboundObj
		if len(bytes.TrimSpace(env.Obj)) > 0 && !bytes.Equal(bytes.TrimSpace(env.Obj), []byte("null")) {
			if err := json.Unmarshal(env.Obj, &items); err != nil {
				return nil, "", fmt.Errorf("failed to parse 3x-ui inbounds list from %s: %w", cand.path, c.scrubError(err))
			}
		}
		return items, cand.path, nil
	}

	if lastErr != nil {
		return nil, "", lastErr
	}
	return nil, "", errors.New("no compatible 3x-ui read-only inbounds list endpoint responded")
}

func looksLikeHTML(b []byte) bool {
	trimmed := strings.ToLower(strings.TrimSpace(string(b)))
	return strings.HasPrefix(trimmed, "<!doctype html") || strings.HasPrefix(trimmed, "<html")
}

func hintHTMLBasePath(b []byte) string {
	if looksLikeHTML(b) {
		return "HTML response — verify --xui-url includes your 3x-ui webBasePath"
	}
	return "check credentials/URL"
}
