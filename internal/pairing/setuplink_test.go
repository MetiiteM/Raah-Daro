package pairing

import (
	"strings"
	"testing"
)

func TestSetupLinkRoundTripAndMessyPaste(t *testing.T) {
	in := SetupBundle{
		PairCode:       "RD1-TESTPAIRCODE",
		Endpoints:      []string{"tcp-tls://198.51.100.10:9091", "wss://cdn.example.com:443/ws"},
		BackupCDN:      []string{"wss://edge.example.net:443/ws"},
		Mappings:       []string{"443=127.0.0.1:2096"},
		StealthProfile: "covert",
		TLSFingerprint: "chrome",
		SNI:            "cdn.example.com",
	}

	link, err := EncodeSetupLink(in)
	if err != nil {
		t.Fatalf("EncodeSetupLink failed: %v", err)
	}
	if !strings.HasPrefix(link, SetupLinkPrefix) {
		t.Fatalf("expected prefix %q, got %q", SetupLinkPrefix, link)
	}

	// Simulate pasting from Telegram wrapped across two lines and surrounded by quotes.
	mid := len(link) / 2
	messy := "Setup:\n  '" + link[:mid] + "\n" + link[mid:] + "'  "

	out, err := DecodeSetupLink(messy)
	if err != nil {
		t.Fatalf("DecodeSetupLink failed on messy paste: %v", err)
	}
	if out.PairCode != in.PairCode || len(out.Endpoints) != 2 || out.SNI != in.SNI {
		t.Fatalf("decoded bundle mismatch: %+v", out)
	}
}
