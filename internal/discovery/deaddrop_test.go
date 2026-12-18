package discovery

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDeadDropSignVerifyAndRejectTamper(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	now := time.Now()
	ann := Announcement{
		Seq:       42,
		ExpiresAt: now.Add(1 * time.Hour).Unix(),
		Endpoints: []string{"udp-obfs://198.51.100.10:20000-20030", "split-http://cdn.example.com:443/api/v1/stream"},
		Note:      "primary-rotation",
	}

	tok, err := SignAnnouncement(priv, ann)
	if err != nil {
		t.Fatalf("SignAnnouncement: %v", err)
	}

	got, err := VerifyAnnouncement(pub, tok, now, 10)
	if err != nil {
		t.Fatalf("VerifyAnnouncement: %v", err)
	}
	if got.Seq != 42 || len(got.Endpoints) != 2 {
		t.Fatalf("unexpected verified announcement: %+v", got)
	}

	// Reject replay (minSeq > seq).
	if _, err := VerifyAnnouncement(pub, tok, now, 43); err == nil {
		t.Fatalf("expected replay rejection for seq < minSeq")
	}

	// Reject expired token.
	if _, err := VerifyAnnouncement(pub, tok, now.Add(2*time.Hour), 1); err == nil {
		t.Fatalf("expected expiry rejection")
	}

	// Reject tampered token.
	tampered := strings.Replace(tok, "rd1:", "rd1:A", 1)
	if _, err := VerifyAnnouncement(pub, tampered, now, 1); err == nil {
		t.Fatalf("expected tampered signature rejection")
	}
}

func TestFetchFromURLSelectsHighestValidSeq(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	exp := time.Now().Add(1 * time.Hour).Unix()
	tok1, _ := SignAnnouncement(priv, Announcement{Seq: 5, ExpiresAt: exp, Endpoints: []string{"quic://198.51.100.1:443"}})
	tok2, _ := SignAnnouncement(priv, Announcement{Seq: 9, ExpiresAt: exp, Endpoints: []string{"udp-obfs://198.51.100.2:30000-30010"}})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("# dead-drop feed\n" + tok1 + "\nrd1:invalid.sig\n" + tok2 + "\n"))
	}))
	defer srv.Close()

	got, err := FetchFromURL(context.Background(), srv.Client(), srv.URL, pub, 1)
	if err != nil {
		t.Fatalf("FetchFromURL: %v", err)
	}
	if got.Seq != 9 || got.Endpoints[0] != "udp-obfs://198.51.100.2:30000-30010" {
		t.Fatalf("expected highest seq=9, got %+v", got)
	}
}

func TestParsePublicKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	for _, encoded := range []string{
		hex.EncodeToString(pub),
		base64.StdEncoding.EncodeToString(pub),
		base64.RawURLEncoding.EncodeToString(pub),
	} {
		got, err := ParsePublicKey(encoded)
		if err != nil || !bytes.Equal(got, pub) {
			t.Fatalf("ParsePublicKey(%q) failed: got=%x err=%v", encoded, got, err)
		}
	}
	if _, err := ParsePublicKey("not-a-key"); err == nil {
		t.Fatalf("expected error for invalid key")
	}
}

func TestFetchFromDoHTXT(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	exp := time.Now().Add(1 * time.Hour).Unix()
	tok, err := SignAnnouncement(priv, Announcement{
		Seq:       77,
		ExpiresAt: exp,
		Endpoints: []string{"split-http://cdn.example.net:443/api/v1/stream"},
	})
	if err != nil {
		t.Fatalf("SignAnnouncement: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/dns-message" {
			t.Fatalf("unexpected Content-Type %q", got)
		}
		q, _ := io.ReadAll(r.Body)
		if len(q) < 17 {
			t.Fatalf("query too short: %d", len(q))
		}
		resp := buildMockDNSTXTResponse(q, tok)
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	got, err := FetchFromDoHTXT(context.Background(), srv.Client(), srv.URL, "_rd.example.com", pub, 50)
	if err != nil {
		t.Fatalf("FetchFromDoHTXT: %v", err)
	}
	if got.Seq != 77 || len(got.Endpoints) != 1 || got.Endpoints[0] != "split-http://cdn.example.net:443/api/v1/stream" {
		t.Fatalf("unexpected DoH announcement: %+v", got)
	}
}

func buildMockDNSTXTResponse(query []byte, txt string) []byte {
	var out bytes.Buffer
	// Echo header with QR=1, RA=1, ANCOUNT=1
	hdr := make([]byte, 12)
	copy(hdr, query[:12])
	binary.BigEndian.PutUint16(hdr[2:4], 0x8180)
	binary.BigEndian.PutUint16(hdr[6:8], 1)
	out.Write(hdr)
	// Echo Question section verbatim
	out.Write(query[12:])
	// Answer RR: pointer to offset 12 (0xC00C), TXT (16), IN (1), TTL=60
	var rr [10]byte
	out.Write([]byte{0xC0, 0x0C})
	binary.BigEndian.PutUint16(rr[0:2], dnsTypeTXT)
	binary.BigEndian.PutUint16(rr[2:4], dnsClassIN)
	binary.BigEndian.PutUint32(rr[4:8], 60)

	// Encode TXT RDATA (chunks <= 255 bytes each)
	var rdata bytes.Buffer
	for rem := txt; len(rem) > 0; {
		n := len(rem)
		if n > 200 {
			n = 200
		}
		rdata.WriteByte(byte(n))
		rdata.WriteString(rem[:n])
		rem = rem[n:]
	}
	binary.BigEndian.PutUint16(rr[8:10], uint16(rdata.Len()))
	out.Write(rr[:])
	out.Write(rdata.Bytes())
	return out.Bytes()
}
