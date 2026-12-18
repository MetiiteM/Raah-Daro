package stealth

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigParseAndNormalization(t *testing.T) {
	minB, maxB, err := ParseFragmentRange("24-64")
	if err != nil || minB != 24 || maxB != 64 {
		t.Fatalf("ParseFragmentRange failed: %d-%d err=%v", minB, maxB, err)
	}
	if _, _, err := ParseFragmentRange("8-12"); err == nil {
		t.Fatal("expected <16 bytes fragment range to be rejected")
	}

	dMin, dMax, err := ParseDelayRange("500us-3ms")
	if err != nil || dMin != 500*time.Microsecond || dMax != 3*time.Millisecond {
		t.Fatalf("ParseDelayRange failed: %v-%v err=%v", dMin, dMax, err)
	}

	cfg, err := (Config{
		Profile:     ProfileDecoy,
		SNI:         "cdn.example.net",
		FragmentMin: 32,
		FragmentMax: 48,
	}).Normalized()
	if err != nil {
		t.Fatalf("Normalized: %v", err)
	}
	if !cfg.DecoyEnabled || cfg.WSSHost != "cdn.example.net" || cfg.DecoyTitle != DefaultDecoyTitle || cfg.TLSFingerprint != TLSFingerprintOff {
		t.Fatalf("unexpected normalized decoy config: %+v", cfg)
	}

	if (Config{}).Enabled() {
		t.Fatal("empty config should not report Enabled()")
	}
	for _, tc := range []struct {
		in   string
		want TLSFingerprint
	}{
		{"", TLSFingerprintOff},
		{"off", TLSFingerprintOff},
		{"default", TLSFingerprintOff},
		{"Chrome", TLSFingerprintChrome},
		{"FIREFOX", TLSFingerprintFirefox},
		{"ios", TLSFingerprintIOS},
		{"random", TLSFingerprintRandom},
	} {
		got, err := NormalizeTLSFingerprint(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeTLSFingerprint(%q) = %q, %v (want %q)", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeTLSFingerprint("edge-unknown"); err == nil {
		t.Fatal("expected unknown tls-fingerprint to fail validation")
	}
	fpCfg, err := (Config{TLSFingerprint: "chrome"}).Normalized()
	if err != nil || !fpCfg.Enabled() || fpCfg.TLSFingerprint != TLSFingerprintChrome {
		t.Fatalf("expected tls-fingerprint=chrome to enable covert ALPN posture, got %+v err=%v", fpCfg, err)
	}
}

func TestClientHelloFragmenterSplitsOnlyFirstWrite(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()

	frag := WrapClientHelloFragmenter(clientSide, 20, 32, 0, 0)

	var firstChunks [][]byte
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 512)
		total := 0
		for total < 120 {
			n, err := serverSide.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				firstChunks = append(firstChunks, cp)
				total += n
			}
			if err != nil {
				return
			}
		}
		// Now verify second large write goes unfragmented in 1 read
		n, _ := serverSide.Read(buf)
		cp := make([]byte, n)
		copy(cp, buf[:n])
		firstChunks = append(firstChunks, cp)
	}()

	payload1 := bytes.Repeat([]byte("H"), 120)
	if n, err := frag.Write(payload1); err != nil || n != len(payload1) {
		t.Fatalf("first Write failed: n=%d err=%v", n, err)
	}
	payload2 := bytes.Repeat([]byte("D"), 200)
	if n, err := frag.Write(payload2); err != nil || n != len(payload2) {
		t.Fatalf("second Write failed: n=%d err=%v", n, err)
	}

	<-done
	if len(firstChunks) < 5 {
		t.Fatalf("expected fragmented first write across >=4 reads + 1 unfragmented write, got %d chunks", len(firstChunks))
	}
	last := firstChunks[len(firstChunks)-1]
	if len(last) != 200 || !bytes.Equal(last, payload2) {
		t.Fatalf("expected unfragmented second write len 200, got len=%d", len(last))
	}
}

func TestDecoyServerBuiltInAndStaticDir(t *testing.T) {
	ds, err := NewDecoyServer(Config{
		Profile:    ProfileDecoy,
		DecoyTitle: "Edge Portal 2026",
	})
	if err != nil {
		t.Fatalf("NewDecoyServer: %v", err)
	}

	srvConn, cliConn := net.Pipe()
	go ds.ServeConn(srvConn, nil)

	_, _ = cliConn.Write([]byte("GET / HTTP/1.1\r\nHost: edge.test\r\n\r\n"))
	resp, err := http.ReadResponse(bufio.NewReader(cliConn), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("ReadResponse: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Server") != "nginx" {
		t.Fatalf("unexpected decoy response status/server: %d / %s", resp.StatusCode, resp.Header.Get("Server"))
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	if !strings.Contains(buf.String(), "Edge Portal 2026") {
		t.Fatalf("expected decoy title in HTML body, got: %s", buf.String())
	}
	_ = cliConn.Close()

	// Test custom static directory decoy
	staticDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(staticDir, "hello.txt"), []byte("STATIC_DECOY_OK"), 0644)
	ds2, err := NewDecoyServer(Config{
		Profile:  ProfileDecoy,
		DecoyDir: staticDir,
	})
	if err != nil {
		t.Fatalf("NewDecoyServer static: %v", err)
	}
	srv2, cli2 := net.Pipe()
	go ds2.ServeConn(srv2, nil)
	_, _ = cli2.Write([]byte("GET /hello.txt HTTP/1.1\r\nHost: edge.test\r\n\r\n"))
	resp2, err := http.ReadResponse(bufio.NewReader(cli2), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("ReadResponse static: %v", err)
	}
	defer resp2.Body.Close()
	buf2 := new(bytes.Buffer)
	_, _ = buf2.ReadFrom(resp2.Body)
	if resp2.StatusCode != 200 || buf2.String() != "STATIC_DECOY_OK" {
		t.Fatalf("unexpected static decoy body: %d %q", resp2.StatusCode, buf2.String())
	}
	_ = cli2.Close()

	// Test CRLF validation on stealth headers/SNI
	if _, err := (Config{Profile: ProfileCovert, WSSHost: "evil.com\r\nX-Injected: 1"}).Normalized(); err == nil {
		t.Fatal("expected CRLF in WSSHost to be rejected")
	}
}
