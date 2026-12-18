package discovery

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	// TokenPrefix identifies a Raah-Daro v1 signed endpoint announcement token.
	TokenPrefix     = "rd1:"
	maxDeadDropBody = 64 * 1024
	dnsTypeTXT      = 16
	dnsClassIN      = 1
)

// ParsePublicKey parses a hex- or base64-encoded 32-byte Ed25519 public key.
func ParsePublicKey(raw string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New("empty public key")
	}
	if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
		return ed25519.PublicKey(b), nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == ed25519.PublicKeySize {
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, errors.New("invalid Ed25519 public key: expected 32-byte hex or base64")
}

// Announcement is a signed, replay-protected endpoint update distributed over DNS TXT or HTTPS dead-drops.
type Announcement struct {
	Seq       uint64   `json:"seq"`
	ExpiresAt int64    `json:"expires_at"`
	Endpoints []string `json:"endpoints"`
	Note      string   `json:"note,omitempty"`
}

// SignAnnouncement encodes and signs an Announcement with an Ed25519 private key.
// Wire format: "rd1:<base64url(json)>.<base64url(ed25519_sig)>"
func SignAnnouncement(priv ed25519.PrivateKey, ann Announcement) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid Ed25519 private key length")
	}
	if len(ann.Endpoints) == 0 {
		return "", errors.New("announcement must contain at least one endpoint")
	}
	if ann.ExpiresAt <= 0 {
		return "", errors.New("announcement expires_at must be positive unix timestamp")
	}
	raw, err := json.Marshal(ann)
	if err != nil {
		return "", fmt.Errorf("marshal announcement: %w", err)
	}
	sig := ed25519.Sign(priv, raw)
	encPayload := base64.RawURLEncoding.EncodeToString(raw)
	encSig := base64.RawURLEncoding.EncodeToString(sig)
	return TokenPrefix + encPayload + "." + encSig, nil
}

// VerifyAnnouncement validates an rd1 token's Ed25519 signature, expiry, and monotonic sequence number.
func VerifyAnnouncement(pub ed25519.PublicKey, token string, now time.Time, minSeq uint64) (Announcement, error) {
	if len(pub) != ed25519.PublicKeySize {
		return Announcement{}, errors.New("invalid Ed25519 public key length")
	}
	s := strings.TrimSpace(token)
	if !strings.HasPrefix(s, TokenPrefix) {
		return Announcement{}, errors.New("token missing rd1: prefix")
	}
	body := strings.TrimPrefix(s, TokenPrefix)
	dot := strings.IndexByte(body, '.')
	if dot <= 0 || dot >= len(body)-1 {
		return Announcement{}, errors.New("malformed rd1 token")
	}
	raw, err := base64.RawURLEncoding.DecodeString(body[:dot])
	if err != nil {
		return Announcement{}, fmt.Errorf("decode payload: %w", err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(body[dot+1:])
	if err != nil {
		return Announcement{}, fmt.Errorf("decode signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, raw, sig) {
		return Announcement{}, errors.New("invalid Ed25519 signature")
	}

	var ann Announcement
	if err := json.Unmarshal(raw, &ann); err != nil {
		return Announcement{}, fmt.Errorf("unmarshal announcement: %w", err)
	}
	if now.IsZero() {
		now = time.Now()
	}
	if ann.ExpiresAt <= now.Unix() {
		return Announcement{}, errors.New("announcement expired")
	}
	if ann.Seq < minSeq {
		return Announcement{}, fmt.Errorf("announcement seq %d older than required %d", ann.Seq, minSeq)
	}
	if len(ann.Endpoints) == 0 {
		return Announcement{}, errors.New("announcement contains no endpoints")
	}
	return ann, nil
}

// SelectBestToken inspects one or more candidate text records/lines and returns the highest-seq
// cryptographically valid Announcement.
func SelectBestToken(pub ed25519.PublicKey, candidates []string, now time.Time, minSeq uint64) (Announcement, error) {
	var best Announcement
	found := false
	var lastErr error

	for _, line := range candidates {
		trimmed := strings.TrimSpace(line)
		idx := strings.Index(trimmed, TokenPrefix)
		if idx < 0 {
			continue
		}
		tok := strings.Fields(trimmed[idx:])[0]
		ann, err := VerifyAnnouncement(pub, tok, now, minSeq)
		if err != nil {
			lastErr = err
			continue
		}
		if !found || ann.Seq > best.Seq {
			best = ann
			found = true
		}
	}
	if !found {
		if lastErr != nil {
			return Announcement{}, fmt.Errorf("no valid signed announcement found: %w", lastErr)
		}
		return Announcement{}, errors.New("no rd1 announcement tokens found")
	}
	return best, nil
}

// FetchFromDNSTXT queries DNS TXT records for domain and returns the highest-seq valid Announcement.
func FetchFromDNSTXT(ctx context.Context, resolver *net.Resolver, domain string, pub ed25519.PublicKey, minSeq uint64) (Announcement, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	txts, err := resolver.LookupTXT(ctx, strings.TrimSpace(domain))
	if err != nil {
		return Announcement{}, fmt.Errorf("dns txt lookup %q: %w", domain, err)
	}
	return SelectBestToken(pub, txts, time.Now(), minSeq)
}

// FetchFromURL fetches an HTTPS/HTTP dead-drop text file containing one or more rd1 tokens
// and returns the highest-seq valid Announcement.
func FetchFromURL(ctx context.Context, client *http.Client, endpointURL string, pub ed25519.PublicKey, minSeq uint64) (Announcement, error) {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(endpointURL), nil)
	if err != nil {
		return Announcement{}, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return Announcement{}, fmt.Errorf("fetch dead-drop %q: %w", endpointURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Announcement{}, fmt.Errorf("dead-drop %q returned HTTP %d", endpointURL, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDeadDropBody))
	if err != nil {
		return Announcement{}, err
	}
	lines := strings.Split(string(raw), "\n")
	return SelectBestToken(pub, lines, time.Now(), minSeq)
}

// FetchFromDoHTXT queries a DNS-over-HTTPS (RFC 8484) resolver for TXT records on domain
// using standard DNS wire format and returns the highest-seq valid Announcement.
func FetchFromDoHTXT(ctx context.Context, client *http.Client, dohURL, domain string, pub ed25519.PublicKey, minSeq uint64) (Announcement, error) {
	u := strings.TrimSpace(dohURL)
	d := strings.TrimSpace(domain)
	if u == "" {
		return Announcement{}, errors.New("empty DoH URL")
	}
	if d == "" {
		return Announcement{}, errors.New("empty discovery domain")
	}
	wireQuery, err := buildDNSTXTQuery(d)
	if err != nil {
		return Announcement{}, err
	}
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(wireQuery))
	if err != nil {
		return Announcement{}, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return Announcement{}, fmt.Errorf("doh query %q: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Announcement{}, fmt.Errorf("doh %q returned HTTP %d", u, resp.StatusCode)
	}
	msg, err := io.ReadAll(io.LimitReader(resp.Body, maxDeadDropBody))
	if err != nil {
		return Announcement{}, err
	}
	txts, err := parseDNSTXTResponse(msg)
	if err != nil {
		return Announcement{}, fmt.Errorf("parse doh response from %q: %w", u, err)
	}
	return SelectBestToken(pub, txts, time.Now(), minSeq)
}

func buildDNSTXTQuery(domain string) ([]byte, error) {
	d := strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if d == "" {
		return nil, errors.New("empty domain")
	}
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[0:2], 0x0000) // RFC 8484 recommends ID 0 for caching/privacy
	binary.BigEndian.PutUint16(hdr[2:4], 0x0100) // Standard query, RD=1
	binary.BigEndian.PutUint16(hdr[4:6], 1)      // QDCOUNT=1
	buf.Write(hdr[:])

	for _, label := range strings.Split(d, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("invalid dns label %q", label)
		}
		buf.WriteByte(byte(len(label)))
		buf.WriteString(label)
	}
	buf.WriteByte(0)
	var qtail [4]byte
	binary.BigEndian.PutUint16(qtail[0:2], dnsTypeTXT)
	binary.BigEndian.PutUint16(qtail[2:4], dnsClassIN)
	buf.Write(qtail[:])
	return buf.Bytes(), nil
}

func parseDNSTXTResponse(msg []byte) ([]string, error) {
	if len(msg) < 12 {
		return nil, errors.New("truncated dns header")
	}
	flags := binary.BigEndian.Uint16(msg[2:4])
	if flags&0x8000 == 0 {
		return nil, errors.New("dns message is not a response")
	}
	if rcode := flags & 0x000F; rcode != 0 {
		return nil, fmt.Errorf("dns rcode=%d", rcode)
	}
	qdCount := int(binary.BigEndian.Uint16(msg[4:6]))
	anCount := int(binary.BigEndian.Uint16(msg[6:8]))

	off := 12
	for i := 0; i < qdCount; i++ {
		next, err := skipDNSName(msg, off)
		if err != nil {
			return nil, err
		}
		if next+4 > len(msg) {
			return nil, errors.New("truncated dns question")
		}
		off = next + 4
	}

	var out []string
	for i := 0; i < anCount; i++ {
		next, err := skipDNSName(msg, off)
		if err != nil {
			return nil, err
		}
		if next+10 > len(msg) {
			return nil, errors.New("truncated dns rr header")
		}
		rrType := binary.BigEndian.Uint16(msg[next : next+2])
		rdLen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rdataStart := next + 10
		rdataEnd := rdataStart + rdLen
		if rdataEnd > len(msg) {
			return nil, errors.New("truncated dns rdata")
		}
		if rrType == dnsTypeTXT {
			txt, err := decodeTXTRData(msg[rdataStart:rdataEnd])
			if err == nil && txt != "" {
				out = append(out, txt)
			}
		}
		off = rdataEnd
	}
	return out, nil
}

func skipDNSName(msg []byte, off int) (int, error) {
	seen := 0
	for {
		if off >= len(msg) {
			return 0, errors.New("dns name exceeds packet")
		}
		b := msg[off]
		if b == 0 {
			return off + 1, nil
		}
		if b&0xC0 == 0xC0 {
			if off+1 >= len(msg) {
				return 0, errors.New("truncated dns name pointer")
			}
			return off + 2, nil
		}
		if b&0xC0 != 0 {
			return 0, errors.New("unsupported dns label encoding")
		}
		off += 1 + int(b)
		seen++
		if seen > len(msg) {
			return 0, errors.New("dns name loop")
		}
	}
}

func decodeTXTRData(rdata []byte) (string, error) {
	var sb strings.Builder
	for off := 0; off < len(rdata); {
		n := int(rdata[off])
		off++
		if off+n > len(rdata) {
			return "", errors.New("truncated txt chunk")
		}
		sb.Write(rdata[off : off+n])
		off += n
	}
	return sb.String(), nil
}
