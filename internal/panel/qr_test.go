package panel

import (
	"strings"
	"testing"
)

func readFormatBitsCopy1(grid [][]bool) int {
	bits := 0
	set := func(idx int, b bool) {
		if b {
			bits |= 1 << uint(idx)
		}
	}
	for i := 0; i <= 5; i++ {
		set(i, grid[i][8])
	}
	set(6, grid[7][8])
	set(7, grid[8][8])
	set(8, grid[8][7])
	for i := 9; i < 15; i++ {
		set(i, grid[8][14-i])
	}
	return bits
}

func readFormatBitsCopy2(grid [][]bool, size int) int {
	bits := 0
	set := func(idx int, b bool) {
		if b {
			bits |= 1 << uint(idx)
		}
	}
	for i := 0; i < 8; i++ {
		set(i, grid[8][size-1-i])
	}
	for i := 8; i < 15; i++ {
		set(i, grid[size-15+i][8])
	}
	return bits
}

func TestQREncodeOTPAuthAndRender(t *testing.T) {
	uri := "otpauth://totp/Raah-Daro:admin?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Raah-Daro&algorithm=SHA1&digits=6&period=30"
	qr, err := EncodeQR(uri)
	if err != nil {
		t.Fatalf("EncodeQR failed: %v", err)
	}
	if qr.Version < 4 || qr.Version > 8 {
		t.Fatalf("expected reasonable QR version for otpauth URI, got V%d", qr.Version)
	}
	expectedSize := 4*qr.Version + 17
	if qr.Size != expectedSize || len(qr.Modules) != expectedSize {
		t.Fatalf("unexpected QR dimensions %d vs %d", qr.Size, expectedSize)
	}

	// Verify 7x7 finder corners & dark module
	for _, corner := range [][2]int{{0, 0}, {qr.Size - 7, 0}, {0, qr.Size - 7}} {
		cx, cy := corner[0], corner[1]
		if !qr.Modules[cy][cx] || !qr.Modules[cy+3][cx+3] || qr.Modules[cy+1][cx+1] {
			t.Fatalf("finder pattern invariant failed at (%d,%d)", cx, cy)
		}
	}
	if !qr.Modules[qr.Size-8][8] {
		t.Fatalf("fixed dark module missing at (%d, 8)", qr.Size-8)
	}

	// Verify format bit copies match & carry valid ECC Level L BCH
	f1 := readFormatBitsCopy1(qr.Modules)
	f2 := readFormatBitsCopy2(qr.Modules, qr.Size)
	if f1 != f2 {
		t.Fatalf("format strip mismatch: copy1=0x%04x copy2=0x%04x", f1, f2)
	}
	unmasked := f1 ^ 0x5412
	if (unmasked >> 13) != 0b01 {
		t.Fatalf("expected ECC level L (01), got %02b", unmasked>>13)
	}

	svg, err := RenderQRSvg(uri)
	if err != nil {
		t.Fatalf("RenderQRSvg: %v", err)
	}
	if !strings.Contains(svg, "<svg") || !strings.Contains(svg, "<path") {
		t.Fatalf("unexpected SVG output: %s", svg)
	}

	dataURI, err := RenderQRDataURI(uri)
	if err != nil || !strings.HasPrefix(dataURI, "data:image/svg+xml;base64,") {
		t.Fatalf("RenderQRDataURI failed: err=%v uri=%s", err, dataURI)
	}

	termPlain, err := RenderQRTerminalUTF8(uri, false)
	if err != nil || !strings.Contains(termPlain, "█") || !strings.Contains(termPlain, "▀") {
		t.Fatalf("RenderQRTerminalUTF8(false) unexpected: err=%v", err)
	}
	termANSI, err := RenderQRTerminalUTF8(uri, true)
	if err != nil || !strings.Contains(termANSI, "\x1b[47;30m") {
		t.Fatalf("RenderQRTerminalUTF8(true) unexpected: err=%v", err)
	}
}

func TestQREncodeV7AndEdgeCases(t *testing.T) {
	// Long URL forces Version >= 7 with BCH version blocks
	longURL := "https://panel.example.org/rd-a1b2c3d4e5f6/auth/verify?redirect=" + strings.Repeat("x", 110)
	qr, err := EncodeQR(longURL)
	if err != nil {
		t.Fatalf("EncodeQR long URL: %v", err)
	}
	if qr.Version < 7 {
		t.Fatalf("expected version >= 7 for %d byte payload, got V%d", len(longURL), qr.Version)
	}
	if _, err := EncodeQR(""); err == nil {
		t.Fatal("expected error for empty QR string")
	}
}
