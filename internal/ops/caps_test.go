package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureUnitRawCapabilitiesIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "raah-daro.service")
	orig := "[Unit]\nDescription=test\n\n[Service]\nCapabilityBoundingSet=\nAmbientCapabilities=\nExecStart=/bin/true\n"
	if err := os.WriteFile(p, []byte(orig), 0644); err != nil {
		t.Fatal(err)
	}
	changed, err := EnsureUnitRawCapabilities(p)
	if err != nil || !changed {
		t.Fatalf("expected changed=true err=nil, got changed=%v err=%v", changed, err)
	}
	got, _ := os.ReadFile(p)
	if !strings.Contains(string(got), "AmbientCapabilities=CAP_NET_RAW CAP_NET_ADMIN") {
		t.Fatalf("missing ambient caps:\n%s", string(got))
	}
	changed2, err2 := EnsureUnitRawCapabilities(p)
	if err2 != nil || changed2 {
		t.Fatalf("expected idempotent changed=false, got changed=%v err=%v", changed2, err2)
	}
}
