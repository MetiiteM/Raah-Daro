package logs

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLogRedactionZeroSecretLeak(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-log-leak-*")
	defer os.RemoveAll(dir)

	var mirror bytes.Buffer
	l, err := NewLogger(Config{
		Dir:          dir,
		DedupeWindow: 0,
		MirrorWriter: &mirror,
	})
	if err != nil {
		t.Fatalf("NewLogger failed: %v", err)
	}

	secretPEM := "-----BEGIN " + "PRIVATE KEY-----\nMC4CAQAwBQYDK2VwBCIEIFooBarSecretKeyMaterial123456\n-----END " + "PRIVATE KEY-----"
	pairingCode := "RD1-AEAAAAAANLYNLLGQVUBE4OAIY5MPIJR5VQEGJJMWRJFXHHPIPRYIMWA23UJPL5"
	bearerTok := "Bearer eyJhbGciOiJFZERTQSJ9.superSecretTokenPayload.sig"
	kvSecret := "pairing_secret=topSecretHexValue1234 token=\"anotherSecret999\" psk:myPSKValue bot_token=FAKE-BOT-TOKEN-NOT-REAL 3x-ui=secretSessionCookieXYZ"
	jsonSecret := `{"password":"superPassword123","api_key":"secretApiKeyXYZ","panel_token":"panelSecretABC999","twoFactorCode":"654321"}`
	tgURL := `Post "https://api.telegram.org/bot000000:FAKE_TELEGRAM_URL_TOKEN_NOT_REAL/sendMessage": i/o timeout`
	tgRawTok := "000000:FAKE_BOT_TOKEN_NOT_REAL_PLACEHOLDER"
	cookieHdr := `Set-Cookie: 3x-ui=MTc2MjU0SecretCookieVal; Path=/; HttpOnly`
	totpSecret := `totp_secret=SUPERBASE32TOTPSECRET999 otpauth://totp/Raah-Daro:panel?secret=URIBASE32SECRETXYZ&issuer=Raah-Daro X-Raah-Daro-TOTP: 482913 {"totpSecret":"JSONBase32SecretABC"}`

	l.Infof("test", "attempted key dump: %s", secretPEM)
	l.Warnf("pair", "user passed code %s", pairingCode)
	l.Errorf("auth", "header was %s", bearerTok)
	l.Infof("cfg", "%s", kvSecret)
	l.Infof("api", "%s", jsonSecret)
	l.Warnf("bot", "%s", tgURL)
	l.Warnf("bot", "raw token %s", tgRawTok)
	l.Warnf("xui", "%s", cookieHdr)
	l.Warnf("panel", "%s", totpSecret)
	_ = l.Close()

	// Inspect BOTH mirrored stdout and on-disk log files
	diskBytes, err := os.ReadFile(filepath.Join(dir, DefaultLogFileName))
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	combined := mirror.String() + "\n" + string(diskBytes)

	forbidden := []string{
		"MC4CAQAwBQYDK2VwBCIEIFooBarSecretKeyMaterial123456",
		"AEAAAAAANLYNLLGQVUBE4OAIY5MPIJR5VQEGJJMWRJFXHHPIPRYIMWA23UJPL5",
		"eyJhbGciOiJFZERTQSJ9",
		"topSecretHexValue1234",
		"anotherSecret999",
		"myPSKValue",
		"superPassword123",
		"secretApiKeyXYZ",
		"panelSecretABC999",
		"FAKE-BOT-TOKEN-NOT-REAL",
		"FAKE_TELEGRAM_URL_TOKEN_NOT_REAL",
		"FAKE_BOT_TOKEN_NOT_REAL_PLACEHOLDER",
		"secretSessionCookieXYZ",
		"MTc2MjU0SecretCookieVal",
		"654321",
		"SUPERBASE32TOTPSECRET999",
		"URIBASE32SECRETXYZ",
		"482913",
		"JSONBase32SecretABC",
	}

	for _, needle := range forbidden {
		if strings.Contains(combined, needle) {
			t.Fatalf("SECRET LEAK DETECTED: found forbidden substring %q in logs:\n%s", needle, combined)
		}
	}

	if !strings.Contains(combined, "[REDACTED:PRIVATE_KEY]") {
		t.Fatal("expected [REDACTED:PRIVATE_KEY] placeholder in logs")
	}
	if !strings.Contains(combined, "RD1-[REDACTED:PAIRING_CODE]") {
		t.Fatal("expected RD1-[REDACTED:PAIRING_CODE] placeholder in logs")
	}
	if !strings.Contains(combined, "bot[REDACTED:BOT_TOKEN]") {
		t.Fatal("expected bot[REDACTED:BOT_TOKEN] placeholder in logs")
	}
	if !strings.Contains(combined, "[REDACTED:BOT_TOKEN]") {
		t.Fatal("expected [REDACTED:BOT_TOKEN] placeholder in logs")
	}
}

func TestLogRotationAndPermissions(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-log-rot-*")
	defer os.RemoveAll(dir)

	l, err := NewLogger(Config{
		Dir:          dir,
		MaxSizeBytes: 300,
		MaxBackups:   2,
		DedupeWindow: 0,
	})
	if err != nil {
		t.Fatalf("NewLogger failed: %v", err)
	}

	for i := 0; i < 25; i++ {
		l.Infof("daemon", "rotation test message sequence number %d with some filler payload text", i)
	}
	_ = l.Close()

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, DefaultLogFileName))
		if err != nil {
			t.Fatalf("stat active log: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0600 {
			t.Fatalf("expected 0600 permissions on log file, got %o", perm)
		}
	}

	// Verify .1 and .2 exist and .3 does NOT exceed MaxBackups=2
	if _, err := os.Stat(filepath.Join(dir, DefaultLogFileName+".1")); err != nil {
		t.Fatalf("expected backup .1 to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, DefaultLogFileName+".2")); err != nil {
		t.Fatalf("expected backup .2 to exist: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, DefaultLogFileName+".3")); !os.IsNotExist(err) {
		t.Fatalf("expected backup .3 NOT to exist when MaxBackups=2")
	}

	entries, err := ReadTail(filepath.Join(dir, DefaultLogFileName), 10)
	if err != nil {
		t.Fatalf("ReadTail: %v", err)
	}
	if len(entries) == 0 || len(entries) > 10 {
		t.Fatalf("unexpected tail entry count: %d", len(entries))
	}
}

func TestLogDeduplication(t *testing.T) {
	dir, _ := os.MkdirTemp("", "rd-log-dedupe-*")
	defer os.RemoveAll(dir)

	l, err := NewLogger(Config{
		Dir:          dir,
		DedupeWindow: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewLogger failed: %v", err)
	}

	for i := 0; i < 5; i++ {
		l.Warnf("reconnect", "target unreachable: connection refused")
	}
	// Closing flushes final "(repeated 4 times)" summary entry cleanly
	_ = l.Close()

	entries, err := ReadTail(filepath.Join(dir, DefaultLogFileName), 20)
	if err != nil {
		t.Fatalf("ReadTail: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries (original + repeat summary), got %d: %+v", len(entries), entries)
	}
	if entries[1].RepeatCount != 4 || !strings.Contains(entries[1].Message, "repeated 4 times") {
		t.Fatalf("unexpected repeat summary entry: %+v", entries[1])
	}
}
