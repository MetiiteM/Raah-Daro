package quic

import "testing"

func TestBrutalConfigCopy(t *testing.T) {
	for _, rate := range []uint64{0, 25} {
		if populateConfig(&Config{BrutalTargetMbps: rate}).BrutalTargetMbps != rate {
			t.Fatal("lost config")
		}
	}
}
