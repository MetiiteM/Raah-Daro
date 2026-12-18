package panel

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	coseAlgES256 int64 = -7
	coseAlgEdDSA int64 = -8
	coseAlgRS256 int64 = -257

	webAuthnChallengeTTL   = 3 * time.Minute
	maxPendingWAChallenges = 128
	maxCBORDepth           = 12
)

// WebAuthnEligibility describes whether Passkeys can run in the current browser origin.
type WebAuthnEligibility struct {
	Eligible   bool   `json:"eligible"`
	RPID       string `json:"rp_id,omitempty"`
	Origin     string `json:"origin,omitempty"`
	ReasonCode string `json:"reason_code,omitempty"`
	ReasonText string `json:"reason_text,omitempty"`
}

// CheckWebAuthnEligibility validates browser WebAuthn Secure Context + RP ID constraints for r.
func CheckWebAuthnEligibility(r *http.Request) WebAuthnEligibility {
	if r == nil {
		return WebAuthnEligibility{
			Eligible:   false,
			ReasonCode: "no_request",
			ReasonText: "درخواست معتبر نیست",
		}
	}
	rawHost := strings.TrimSpace(r.Host)
	host := rawHost
	if h, _, err := net.SplitHostPort(rawHost); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	hostLower := strings.ToLower(strings.TrimSuffix(host, "."))
	if hostLower == "" {
		return WebAuthnEligibility{
			Eligible:   false,
			ReasonCode: "missing_host",
			ReasonText: "نشانی Host در درخواست وجود ندارد",
		}
	}

	isTLS := r.TLS != nil
	if net.ParseIP(hostLower) != nil {
		return WebAuthnEligibility{
			Eligible:   false,
			ReasonCode: "ip_address_requires_domain",
			ReasonText: "استاندارد Passkey / WebAuthn در مرورگر فقط روی دامنه (با HTTPS) یا localhost فعال می‌شود و روی IP مستقیم توسط مرورگر مسدود است.",
		}
	}
	if !isTLS && hostLower != "localhost" && !strings.HasSuffix(hostLower, ".localhost") {
		return WebAuthnEligibility{
			Eligible:   false,
			RPID:       hostLower,
			ReasonCode: "http_requires_https",
			ReasonText: "برای استفاده از Passkey باید HTTPS (حالت auto یا custom) فعال باشد.",
		}
	}

	scheme := "https"
	if !isTLS {
		scheme = "http"
	}
	return WebAuthnEligibility{
		Eligible: true,
		RPID:     hostLower,
		Origin:   scheme + "://" + rawHost,
	}
}

type waChallengeRecord struct {
	Challenge string
	Mode      string // "create" or "get"
	RPID      string
	Origin    string
	UserID    string
	Label     string
	ExpiresAt time.Time
}

// WebAuthnManager handles stateless FIDO2 registration and assertion flows cleanly.
type WebAuthnManager struct {
	mu         sync.Mutex
	challenges map[string]waChallengeRecord
}

// NewWebAuthnManager constructs a Passkey ceremony coordinator.
func NewWebAuthnManager() *WebAuthnManager {
	return &WebAuthnManager{
		challenges: make(map[string]waChallengeRecord),
	}
}

func (m *WebAuthnManager) issueChallenge(mode, rpID, origin, userID, label string) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("failed to generate WebAuthn challenge: %w", err)
	}
	chal := base64.RawURLEncoding.EncodeToString(raw[:])
	now := time.Now().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	for k, rec := range m.challenges {
		if now.After(rec.ExpiresAt) {
			delete(m.challenges, k)
		}
	}
	if len(m.challenges) >= maxPendingWAChallenges {
		var oldestKey string
		var oldestTime time.Time
		for k, rec := range m.challenges {
			if oldestKey == "" || rec.ExpiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = rec.ExpiresAt
			}
		}
		if oldestKey != "" {
			delete(m.challenges, oldestKey)
		}
	}

	m.challenges[chal] = waChallengeRecord{
		Challenge: chal,
		Mode:      mode,
		RPID:      rpID,
		Origin:    origin,
		UserID:    userID,
		Label:     label,
		ExpiresAt: now.Add(webAuthnChallengeTTL),
	}
	return chal, nil
}

func (m *WebAuthnManager) consumeChallenge(chal, expectedMode string) (waChallengeRecord, error) {
	m.mu.Lock()
	rec, ok := m.challenges[chal]
	if ok {
		delete(m.challenges, chal)
	}
	m.mu.Unlock()

	if !ok {
		return waChallengeRecord{}, errors.New("unknown or already used WebAuthn challenge")
	}
	if time.Now().UTC().After(rec.ExpiresAt) {
		return waChallengeRecord{}, errors.New("WebAuthn challenge expired; retry")
	}
	if rec.Mode != expectedMode {
		return waChallengeRecord{}, errors.New("WebAuthn challenge ceremony type mismatch")
	}
	return rec, nil
}

type waCredentialDesc struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// BeginRegistration constructs PublicKeyCredentialCreationOptions JSON payload.
func (m *WebAuthnManager) BeginRegistration(elig WebAuthnEligibility, username, label string, existing []PanelPasskey) (map[string]any, error) {
	if !elig.Eligible {
		return nil, errors.New(elig.ReasonText)
	}
	user := strings.TrimSpace(username)
	if user == "" {
		user = "admin"
	}
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		lbl = "Passkey"
	}
	userHash := sha256.Sum256([]byte("raah-daro-panel:" + user))
	userID := base64.RawURLEncoding.EncodeToString(userHash[:16])

	chal, err := m.issueChallenge("create", elig.RPID, elig.Origin, userID, lbl)
	if err != nil {
		return nil, err
	}

	exclude := make([]waCredentialDesc, 0, len(existing))
	for _, pk := range existing {
		if pk.ID != "" {
			exclude = append(exclude, waCredentialDesc{Type: "public-key", ID: pk.ID})
		}
	}

	opts := map[string]any{
		"challenge": chal,
		"rp": map[string]any{
			"id":   elig.RPID,
			"name": "Raah-Daro Panel",
		},
		"user": map[string]any{
			"id":          userID,
			"name":        user,
			"displayName": user,
		},
		"pubKeyCredParams": []map[string]any{
			{"type": "public-key", "alg": coseAlgES256},
			{"type": "public-key", "alg": coseAlgEdDSA},
			{"type": "public-key", "alg": coseAlgRS256},
		},
		"timeout":     int(webAuthnChallengeTTL.Milliseconds()),
		"attestation": "none",
		"authenticatorSelection": map[string]any{
			"residentKey":        "preferred",
			"requireResidentKey": false,
			"userVerification":   "preferred",
		},
		"excludeCredentials": exclude,
	}
	return opts, nil
}

// RegistrationCredential mirrors browser navigator.credentials.create() serialized JSON.
type RegistrationCredential struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Label    string `json:"label,omitempty"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
	} `json:"response"`
}

type waClientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

// FinishRegistration verifies a browser attestation response and returns a persisted PanelPasskey.
func (m *WebAuthnManager) FinishRegistration(req RegistrationCredential) (PanelPasskey, error) {
	if req.Response.ClientDataJSON == "" || req.Response.AttestationObject == "" {
		return PanelPasskey{}, errors.New("incomplete registration credential payload")
	}
	clientRaw, err := decodeB64URL(req.Response.ClientDataJSON)
	if err != nil {
		return PanelPasskey{}, fmt.Errorf("invalid clientDataJSON encoding: %w", err)
	}
	var cd waClientData
	if err := json.Unmarshal(clientRaw, &cd); err != nil {
		return PanelPasskey{}, fmt.Errorf("invalid clientDataJSON: %w", err)
	}
	if cd.Type != "webauthn.create" {
		return PanelPasskey{}, fmt.Errorf("unexpected clientData type %q", cd.Type)
	}

	rec, err := m.consumeChallenge(cd.Challenge, "create")
	if err != nil {
		return PanelPasskey{}, err
	}
	if !strings.EqualFold(cd.Origin, rec.Origin) {
		return PanelPasskey{}, fmt.Errorf("origin mismatch: got %q expected %q", cd.Origin, rec.Origin)
	}

	attRaw, err := decodeB64URL(req.Response.AttestationObject)
	if err != nil {
		return PanelPasskey{}, fmt.Errorf("invalid attestationObject encoding: %w", err)
	}
	attVal, _, err := decodeCBORAt(attRaw, 0, 0)
	if err != nil {
		return PanelPasskey{}, fmt.Errorf("failed to parse CBOR attestationObject: %w", err)
	}
	attMap, ok := attVal.(cborMap)
	if !ok {
		return PanelPasskey{}, errors.New("attestationObject must be a CBOR map")
	}
	authDataRaw, ok := attMap.getBytes("authData")
	if !ok {
		return PanelPasskey{}, errors.New("attestationObject missing authData")
	}

	parsed, err := parseAuthenticatorData(authDataRaw, true)
	if err != nil {
		return PanelPasskey{}, err
	}
	expectedRPIDHash := sha256.Sum256([]byte(rec.RPID))
	if !bytes.Equal(parsed.RPIDHash[:], expectedRPIDHash[:]) {
		return PanelPasskey{}, errors.New("authenticator rpIdHash mismatch")
	}
	if !parsed.UserPresent {
		return PanelPasskey{}, errors.New("authenticator did not assert user presence")
	}

	// Verify that the COSE public key parses cleanly for ES256 / EdDSA / RS256.
	alg, err := validateCOSEPublicKey(parsed.COSEKeyRaw)
	if err != nil {
		return PanelPasskey{}, fmt.Errorf("unsupported credential public key: %w", err)
	}

	credIDB64 := base64.RawURLEncoding.EncodeToString(parsed.CredentialID)
	label := strings.TrimSpace(req.Label)
	if label == "" {
		label = rec.Label
	}
	if label == "" {
		label = "Passkey"
	}

	return PanelPasskey{
		ID:           credIDB64,
		Label:        label,
		PublicKeyB64: base64.RawURLEncoding.EncodeToString(parsed.COSEKeyRaw),
		Alg:          alg,
		RPID:         rec.RPID,
		SignCount:    parsed.SignCount,
		CreatedAt:    time.Now().UTC(),
	}, nil
}

// BeginLogin builds PublicKeyCredentialRequestOptions for Passkey sign-in.
func (m *WebAuthnManager) BeginLogin(elig WebAuthnEligibility, registered []PanelPasskey) (map[string]any, error) {
	if !elig.Eligible {
		return nil, errors.New(elig.ReasonText)
	}
	chal, err := m.issueChallenge("get", elig.RPID, elig.Origin, "", "")
	if err != nil {
		return nil, err
	}

	allow := make([]waCredentialDesc, 0, len(registered))
	for _, pk := range registered {
		if pk.ID == "" {
			continue
		}
		if pk.RPID == "" || strings.EqualFold(pk.RPID, elig.RPID) {
			allow = append(allow, waCredentialDesc{Type: "public-key", ID: pk.ID})
		}
	}

	return map[string]any{
		"challenge":        chal,
		"rpId":             elig.RPID,
		"timeout":          int(webAuthnChallengeTTL.Milliseconds()),
		"userVerification": "preferred",
		"allowCredentials": allow,
	}, nil
}

// AssertionCredential mirrors browser navigator.credentials.get() serialized JSON.
type AssertionCredential struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle,omitempty"`
	} `json:"response"`
}

// FinishLogin verifies a Passkey assertion against candidate stored keys and returns updated signCount + credID.
func (m *WebAuthnManager) FinishLogin(req AssertionCredential, registered []PanelPasskey) (credID string, newSignCount uint32, err error) {
	if req.Response.ClientDataJSON == "" || req.Response.AuthenticatorData == "" || req.Response.Signature == "" {
		return "", 0, errors.New("incomplete passkey assertion payload")
	}
	clientRaw, err := decodeB64URL(req.Response.ClientDataJSON)
	if err != nil {
		return "", 0, fmt.Errorf("invalid clientDataJSON encoding: %w", err)
	}
	var cd waClientData
	if err := json.Unmarshal(clientRaw, &cd); err != nil {
		return "", 0, fmt.Errorf("invalid clientDataJSON: %w", err)
	}
	if cd.Type != "webauthn.get" {
		return "", 0, fmt.Errorf("unexpected clientData type %q", cd.Type)
	}

	rec, err := m.consumeChallenge(cd.Challenge, "get")
	if err != nil {
		return "", 0, err
	}
	if !strings.EqualFold(cd.Origin, rec.Origin) {
		return "", 0, fmt.Errorf("origin mismatch: got %q expected %q", cd.Origin, rec.Origin)
	}

	lookupID := req.RawID
	if lookupID == "" {
		lookupID = req.ID
	}
	rawIDBytes, err := decodeB64URL(lookupID)
	if err != nil {
		return "", 0, errors.New("invalid credential id encoding")
	}
	canonID := base64.RawURLEncoding.EncodeToString(rawIDBytes)

	var matched *PanelPasskey
	for i := range registered {
		pk := &registered[i]
		pkIDBytes, perr := decodeB64URL(pk.ID)
		if perr == nil && bytes.Equal(pkIDBytes, rawIDBytes) {
			matched = pk
			break
		}
		if pk.ID == canonID {
			matched = pk
			break
		}
	}
	if matched == nil {
		return "", 0, errors.New("passkey credential not recognized")
	}
	if matched.RPID != "" && !strings.EqualFold(matched.RPID, rec.RPID) {
		return "", 0, errors.New("passkey credential belongs to a different RP ID")
	}

	authDataRaw, err := decodeB64URL(req.Response.AuthenticatorData)
	if err != nil {
		return "", 0, fmt.Errorf("invalid authenticatorData encoding: %w", err)
	}
	parsed, err := parseAuthenticatorData(authDataRaw, false)
	if err != nil {
		return "", 0, err
	}
	expectedRPIDHash := sha256.Sum256([]byte(rec.RPID))
	if !bytes.Equal(parsed.RPIDHash[:], expectedRPIDHash[:]) {
		return "", 0, errors.New("authenticator rpIdHash mismatch")
	}
	if !parsed.UserPresent {
		return "", 0, errors.New("authenticator user presence check failed")
	}

	if matched.SignCount > 0 && parsed.SignCount > 0 && parsed.SignCount <= matched.SignCount {
		return "", 0, errors.New("passkey sign counter rollback detected (cloned credential rejected)")
	}

	coseBytes, err := decodeB64URL(matched.PublicKeyB64)
	if err != nil {
		return "", 0, errors.New("corrupt stored credential public key")
	}
	sigBytes, err := decodeB64URL(req.Response.Signature)
	if err != nil {
		return "", 0, errors.New("invalid assertion signature encoding")
	}

	clientDataHash := sha256.Sum256(clientRaw)
	if err := verifyCOSEAssertion(coseBytes, authDataRaw, clientDataHash[:], sigBytes); err != nil {
		return "", 0, fmt.Errorf("passkey signature verification failed: %w", err)
	}

	nextCount := parsed.SignCount
	if nextCount < matched.SignCount {
		nextCount = matched.SignCount
	}
	return matched.ID, nextCount, nil
}

type parsedAuthData struct {
	RPIDHash     [32]byte
	UserPresent  bool
	UserVerified bool
	HasAttested  bool
	SignCount    uint32
	CredentialID []byte
	COSEKeyRaw   []byte
}

func parseAuthenticatorData(data []byte, expectAttested bool) (parsedAuthData, error) {
	if len(data) < 37 {
		return parsedAuthData{}, fmt.Errorf("authenticatorData too short (%d bytes)", len(data))
	}
	var out parsedAuthData
	copy(out.RPIDHash[:], data[:32])
	flags := data[32]
	out.UserPresent = (flags & 0x01) != 0
	out.UserVerified = (flags & 0x04) != 0
	out.HasAttested = (flags & 0x40) != 0
	out.SignCount = binary.BigEndian.Uint32(data[33:37])

	if !expectAttested {
		return out, nil
	}
	if !out.HasAttested {
		return parsedAuthData{}, errors.New("authenticatorData missing attested credential data")
	}
	if len(data) < 55 {
		return parsedAuthData{}, errors.New("attested credential header truncated")
	}
	// [37:53] = AAGUID (16 bytes)
	credLen := int(binary.BigEndian.Uint16(data[53:55]))
	if credLen <= 0 || credLen > 1024 || len(data) < 55+credLen {
		return parsedAuthData{}, fmt.Errorf("invalid credential ID length %d", credLen)
	}
	out.CredentialID = append([]byte(nil), data[55:55+credLen]...)
	coseStart := 55 + credLen
	if coseStart >= len(data) {
		return parsedAuthData{}, errors.New("missing COSE public key in authenticatorData")
	}
	_, coseEnd, err := decodeCBORAt(data, coseStart, 0)
	if err != nil {
		return parsedAuthData{}, fmt.Errorf("invalid COSE public key CBOR: %w", err)
	}
	out.COSEKeyRaw = append([]byte(nil), data[coseStart:coseEnd]...)
	return out, nil
}

func validateCOSEPublicKey(coseBytes []byte) (int64, error) {
	val, _, err := decodeCBORAt(coseBytes, 0, 0)
	if err != nil {
		return 0, err
	}
	m, ok := val.(cborMap)
	if !ok {
		return 0, errors.New("COSE key is not a CBOR map")
	}
	alg, ok := m.getInt64(3)
	if !ok {
		return 0, errors.New("COSE key missing alg")
	}
	kty, _ := m.getInt64(1)

	switch alg {
	case coseAlgES256:
		crv, _ := m.getInt64(-1)
		if kty != 2 || crv != 1 {
			return 0, fmt.Errorf("invalid EC2 curve parameters kty=%d crv=%d", kty, crv)
		}
		x, okX := m.getBytesInt(-2)
		y, okY := m.getBytesInt(-3)
		if !okX || !okY || len(x) == 0 || len(x) > 32 || len(y) == 0 || len(y) > 32 {
			return 0, errors.New("invalid P-256 coordinate lengths")
		}
		if _, err := buildP256ECDSAKey(x, y); err != nil {
			return 0, err
		}
		return coseAlgES256, nil
	case coseAlgEdDSA:
		crv, _ := m.getInt64(-1)
		if kty != 1 || crv != 6 {
			return 0, fmt.Errorf("invalid OKP curve parameters kty=%d crv=%d", kty, crv)
		}
		x, okX := m.getBytesInt(-2)
		if !okX || len(x) != ed25519.PublicKeySize {
			return 0, errors.New("invalid Ed25519 key length")
		}
		return coseAlgEdDSA, nil
	case coseAlgRS256:
		if kty != 3 {
			return 0, fmt.Errorf("invalid RSA kty=%d", kty)
		}
		nBytes, okN := m.getBytesInt(-1)
		eBytes, okE := m.getBytesInt(-2)
		if !okN || !okE || len(nBytes) < 256 || len(eBytes) == 0 || len(eBytes) > 4 {
			return 0, errors.New("invalid RSA modulus/exponent size (require >= 2048-bit key)")
		}
		eVal := int(new(big.Int).SetBytes(eBytes).Int64())
		if eVal < 3 {
			return 0, errors.New("invalid RSA public exponent")
		}
		return coseAlgRS256, nil
	default:
		return 0, fmt.Errorf("unsupported COSE algorithm %d", alg)
	}
}

func verifyCOSEAssertion(coseBytes, authData, clientDataHash, sig []byte) error {
	val, _, err := decodeCBORAt(coseBytes, 0, 0)
	if err != nil {
		return err
	}
	m, ok := val.(cborMap)
	if !ok {
		return errors.New("invalid COSE key structure")
	}
	alg, _ := m.getInt64(3)
	msg := make([]byte, len(authData)+len(clientDataHash))
	copy(msg, authData)
	copy(msg[len(authData):], clientDataHash)

	switch alg {
	case coseAlgES256:
		x, _ := m.getBytesInt(-2)
		y, _ := m.getBytesInt(-3)
		pub, err := buildP256ECDSAKey(x, y)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(msg)
		if !ecdsa.VerifyASN1(pub, digest[:], sig) {
			return errors.New("ES256 signature rejected")
		}
		return nil
	case coseAlgEdDSA:
		x, _ := m.getBytesInt(-2)
		if len(x) != ed25519.PublicKeySize {
			return errors.New("invalid Ed25519 key length")
		}
		if !ed25519.Verify(ed25519.PublicKey(x), msg, sig) {
			return errors.New("EdDSA signature rejected")
		}
		return nil
	case coseAlgRS256:
		nBytes, _ := m.getBytesInt(-1)
		eBytes, _ := m.getBytesInt(-2)
		if len(nBytes) < 256 || len(eBytes) == 0 || len(eBytes) > 4 {
			return errors.New("invalid RSA key parameters")
		}
		pub := &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: int(new(big.Int).SetBytes(eBytes).Int64()),
		}
		digest := sha256.Sum256(msg)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig)
	default:
		return fmt.Errorf("unsupported COSE algorithm %d", alg)
	}
}

func buildP256ECDSAKey(x, y []byte) (*ecdsa.PublicKey, error) {
	if len(x) == 0 || len(x) > 32 || len(y) == 0 || len(y) > 32 {
		return nil, errors.New("invalid P-256 coordinate lengths")
	}
	uncompressed := make([]byte, 65)
	uncompressed[0] = 0x04
	copy(uncompressed[1+32-len(x):33], x)
	copy(uncompressed[33+32-len(y):65], y)
	if _, err := ecdh.P256().NewPublicKey(uncompressed); err != nil {
		return nil, fmt.Errorf("point not on P-256 curve: %w", err)
	}
	return &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(uncompressed[1:33]),
		Y:     new(big.Int).SetBytes(uncompressed[33:65]),
	}, nil
}

func decodeB64URL(s string) ([]byte, error) {
	cleaned := strings.TrimSpace(strings.TrimRight(s, "="))
	return base64.RawURLEncoding.DecodeString(cleaned)
}

type cborPair struct {
	Key any
	Val any
}

type cborMap struct {
	Pairs []cborPair
}

func (m cborMap) getBytes(key string) ([]byte, bool) {
	for _, p := range m.Pairs {
		if ks, ok := p.Key.(string); ok && ks == key {
			b, okB := p.Val.([]byte)
			return b, okB
		}
	}
	return nil, false
}

func (m cborMap) getInt64(key int64) (int64, bool) {
	for _, p := range m.Pairs {
		if ki, ok := asInt64(p.Key); ok && ki == key {
			return asInt64(p.Val)
		}
	}
	return 0, false
}

func (m cborMap) getBytesInt(key int64) ([]byte, bool) {
	for _, p := range m.Pairs {
		if ki, ok := asInt64(p.Key); ok && ki == key {
			b, okB := p.Val.([]byte)
			return b, okB
		}
	}
	return nil, false
}

func asInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case uint64:
		if t > 1<<63-1 {
			return 0, false
		}
		return int64(t), true
	default:
		return 0, false
	}
}

func decodeCBORAt(data []byte, off, depth int) (any, int, error) {
	if depth > maxCBORDepth {
		return nil, off, errors.New("CBOR nesting depth exceeded")
	}
	if off >= len(data) {
		return nil, off, errors.New("unexpected end of CBOR input")
	}
	hdr := data[off]
	major := hdr >> 5
	ai := hdr & 0x1F
	off++

	arg, nextOff, err := readCBORArg(data, off, ai)
	if err != nil {
		return nil, nextOff, err
	}
	off = nextOff

	switch major {
	case 0: // Unsigned integer
		return arg, off, nil
	case 1: // Negative integer (-1 - arg)
		if arg > (1<<63 - 1) {
			return nil, off, errors.New("CBOR negative integer overflow")
		}
		return int64(-1) - int64(arg), off, nil
	case 2: // Byte string
		if arg > uint64(len(data)-off) {
			return nil, off, errors.New("CBOR byte string truncated")
		}
		end := off + int(arg)
		b := make([]byte, end-off)
		copy(b, data[off:end])
		return b, end, nil
	case 3: // UTF-8 text string
		if arg > uint64(len(data)-off) {
			return nil, off, errors.New("CBOR text string truncated")
		}
		end := off + int(arg)
		return string(data[off:end]), end, nil
	case 4: // Array
		if arg > 4096 {
			return nil, off, errors.New("CBOR array too large")
		}
		arr := make([]any, 0, int(arg))
		for i := uint64(0); i < arg; i++ {
			item, nOff, derr := decodeCBORAt(data, off, depth+1)
			if derr != nil {
				return nil, nOff, derr
			}
			off = nOff
			arr = append(arr, item)
		}
		return arr, off, nil
	case 5: // Map
		if arg > 4096 {
			return nil, off, errors.New("CBOR map too large")
		}
		pairs := make([]cborPair, 0, int(arg))
		for i := uint64(0); i < arg; i++ {
			k, nOff, kerr := decodeCBORAt(data, off, depth+1)
			if kerr != nil {
				return nil, nOff, kerr
			}
			v, vOff, verr := decodeCBORAt(data, nOff, depth+1)
			if verr != nil {
				return nil, vOff, verr
			}
			off = vOff
			pairs = append(pairs, cborPair{Key: k, Val: v})
		}
		return cborMap{Pairs: pairs}, off, nil
	case 6: // Semantic tag (unwrap payload)
		return decodeCBORAt(data, off, depth+1)
	case 7: // Simple values
		switch ai {
		case 20:
			return false, off, nil
		case 21:
			return true, off, nil
		case 22, 23:
			return nil, off, nil
		default:
			return nil, off, fmt.Errorf("unsupported CBOR simple/float value ai=%d", ai)
		}
	default:
		return nil, off, fmt.Errorf("invalid CBOR major type %d", major)
	}
}

func readCBORArg(data []byte, off int, ai byte) (uint64, int, error) {
	switch {
	case ai < 24:
		return uint64(ai), off, nil
	case ai == 24:
		if off+1 > len(data) {
			return 0, off, errors.New("CBOR 1-byte arg truncated")
		}
		return uint64(data[off]), off + 1, nil
	case ai == 25:
		if off+2 > len(data) {
			return 0, off, errors.New("CBOR 2-byte arg truncated")
		}
		return uint64(binary.BigEndian.Uint16(data[off : off+2])), off + 2, nil
	case ai == 26:
		if off+4 > len(data) {
			return 0, off, errors.New("CBOR 4-byte arg truncated")
		}
		return uint64(binary.BigEndian.Uint32(data[off : off+4])), off + 4, nil
	case ai == 27:
		if off+8 > len(data) {
			return 0, off, errors.New("CBOR 8-byte arg truncated")
		}
		return binary.BigEndian.Uint64(data[off : off+8]), off + 8, nil
	default:
		return 0, off, fmt.Errorf("unsupported/indefinite CBOR additional info %d", ai)
	}
}
