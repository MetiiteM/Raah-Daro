package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"raah-daro/internal/transport"
)

func TestPolicyYAMLMarshalUnmarshalRoundtrip(t *testing.T) {
	cfg := DefaultPolicyConfig()
	cfg.Mode = ModePinned
	cfg.PinnedCarrier = transport.CarrierWSS
	cfg.PinnedStrict = true
	cfg.DrainedPaths = []string{"tcp-tls:node1:sess1", "tcp-tls:node2:sess2"}
	cfg.Hysteresis.MinHoldTime = 12 * time.Second
	cfg.Hysteresis.SwitchMargin = 10.5
	cfg.Hysteresis.SustainDuration = 4 * time.Second
	cfg.Hysteresis.ImmediateOnUnhealthy = true
	cfg.Recovery.WarmupDuration = 30 * time.Second
	cfg.Recovery.InitialWeightFactor = 0.2
	wss := cfg.Transports[transport.CarrierWSS]
	wss.Enabled = true
	wss.EligibleFor = transport.EligibleScopes{HealthCheck: true, RealTraffic: true, LoadBalancing: true}
	cfg.Transports[transport.CarrierWSS] = wss
	cfg.Source = "test"

	raw, err := MarshalYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalYAML: %v", err)
	}

	parsed, err := UnmarshalYAML(raw)
	if err != nil {
		t.Fatalf("UnmarshalYAML: %v\nYAML:\n%s", err, string(raw))
	}

	if parsed.Mode != ModePinned || parsed.PinnedCarrier != transport.CarrierWSS || !parsed.PinnedStrict {
		t.Fatalf("pin/mode mismatch after roundtrip: %+v", parsed)
	}
	if len(parsed.DrainedPaths) != 2 || parsed.DrainedPaths[0] != "tcp-tls:node1:sess1" {
		t.Fatalf("drained_paths mismatch: %v", parsed.DrainedPaths)
	}
	if parsed.Hysteresis.MinHoldTime != 12*time.Second || parsed.Hysteresis.SwitchMargin != 10.5 {
		t.Fatalf("hysteresis mismatch: %+v", parsed.Hysteresis)
	}
	if parsed.Recovery.WarmupDuration != 30*time.Second || parsed.Recovery.InitialWeightFactor != 0.2 {
		t.Fatalf("recovery mismatch: %+v", parsed.Recovery)
	}
	if !parsed.Transports[transport.CarrierWSS].Enabled || !parsed.Transports[transport.CarrierWSS].EligibleFor.LoadBalancing {
		t.Fatalf("wss transport flags lost: %+v", parsed.Transports[transport.CarrierWSS])
	}
}

func TestPolicyYAMLZeroIndentSequenceCommentsAndValidationErrors(t *testing.T) {
	input := `
# Operator custom file
version: 1
mode: failover_only # prefer primary first
drained_paths:
- tcp-tls:old:1
- wss-tls:old:2
transports:
  wss-tls:
    enabled: true
    eligible_for:
      health_check: true
      real_traffic: false
`
	cfg, err := UnmarshalYAML([]byte(input))
	if err != nil {
		t.Fatalf("UnmarshalYAML valid custom YAML failed: %v", err)
	}
	if cfg.Mode != ModeFailoverOnly || len(cfg.DrainedPaths) != 2 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}
	if !cfg.Transports[transport.CarrierWSS].EligibleFor.HealthCheck || cfg.Transports[transport.CarrierWSS].EligibleFor.RealTraffic {
		t.Fatalf("expected explicit health-only eligibility preserved: %+v", cfg.Transports[transport.CarrierWSS].EligibleFor)
	}

	// Unknown key (typo guard) must error cleanly with key name
	badKey := "mode: quality\nhysteresiss:\n  min_hold_time: 5s\n"
	if _, err := UnmarshalYAML([]byte(badKey)); err == nil || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("expected unknown key rejection, got %v", err)
	}

	// Empty pinned mode must fail validation
	if _, err := UnmarshalYAML([]byte("mode: pinned\n")); err == nil {
		t.Fatal("expected pinned mode without target to fail validation")
	}
}

func TestPolicyStoreBackupAndRegistrySync(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir, "")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	reg := transport.NewRegistry()
	if err := store.ApplyToRegistry(reg); err != nil {
		t.Fatalf("ApplyToRegistry: %v", err)
	}
	if reg.IsEligibleForTraffic(transport.CarrierWSS) {
		t.Fatal("expected wss-tls ineligible by default")
	}

	en := true
	sc := transport.EligibleScopes{HealthCheck: true, RealTraffic: true, LoadBalancing: true}
	if _, err := store.SetTransport(transport.CarrierWSS, &en, &sc, nil, reg, "owner-cli"); err != nil {
		t.Fatalf("SetTransport: %v", err)
	}
	if !reg.IsEligibleForTraffic(transport.CarrierWSS) {
		t.Fatal("expected registry synced to allow wss-tls after explicit owner SetTransport")
	}

	// Second update should write policy.yaml.bak preserving first saved YAML cleanly
	if _, err := store.SetMode(ModeWeighted, reg, "owner-cli"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}

	bakPath := filepath.Join(dir, PolicyBackupFileName)
	bakBytes, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatalf("expected backup file %s after second write: %v", bakPath, err)
	}
	bakCfg, err := UnmarshalYAML(bakBytes)
	if err != nil {
		t.Fatalf("backup YAML must be valid: %v", err)
	}
	if bakCfg.Mode != ModeQuality {
		t.Fatalf("expected backup mode=quality before SetMode(weighted), got %s", bakCfg.Mode)
	}

	// Reload store from disk and verify owner-locked state persists
	reloaded, err := NewStore(dir, "")
	if err != nil {
		t.Fatalf("reload NewStore: %v", err)
	}
	if reloaded.Current().Mode != ModeWeighted {
		t.Fatalf("expected persisted mode=weighted, got %s", reloaded.Current().Mode)
	}
}

func TestEnableAsymmetricQUICDefaultAndLegacyPolicy(t *testing.T) {
	// 1. Fresh default policy must include asymmetric-quic (disabled by default) and permit enabling it.
	freshDir := t.TempDir()
	freshStore, err := NewStore(freshDir, "")
	if err != nil {
		t.Fatalf("NewStore(fresh): %v", err)
	}
	regFresh := transport.NewRegistry()
	if err := freshStore.ApplyToRegistry(regFresh); err != nil {
		t.Fatalf("ApplyToRegistry(fresh): %v", err)
	}
	if regFresh.IsEligibleForTraffic(transport.CarrierAsymmetricQUIC) {
		t.Fatal("expected asymmetric-quic disabled/ineligible by default")
	}

	enable := true
	scopes := transport.EligibleScopes{HealthCheck: true, RealTraffic: true}
	cfg, err := freshStore.SetTransport(transport.CarrierAsymmetricQUIC, &enable, &scopes, nil, regFresh, "owner-panel")
	if err != nil {
		t.Fatalf("SetTransport(asymmetric-quic) on default policy failed: %v", err)
	}
	spec := cfg.Transports[transport.CarrierAsymmetricQUIC]
	if !spec.Enabled || !spec.EligibleFor.RealTraffic || spec.Role != transport.RoleEmergency || spec.Priority != 40 {
		t.Fatalf("unexpected fresh asymmetric-quic spec after enable: %+v", spec)
	}
	if !regFresh.IsEligibleForTraffic(transport.CarrierAsymmetricQUIC) {
		t.Fatal("expected registry to allow asymmetric-quic traffic after explicit owner enable")
	}

	// 2. Legacy policy.yaml that predates quic and asymmetric-quic must still allow enabling asymmetric-quic.
	legacyDir := t.TempDir()
	legacyYAML := `
version: 1
mode: quality
transports:
  tcp-tls:
    enabled: true
    role: primary
    priority: 10
    eligible_for:
      health_check: true
      real_traffic: true
      load_balancing: true
  wss-tls:
    enabled: true
    role: backup
    priority: 20
    eligible_for:
      health_check: true
      real_traffic: true
      load_balancing: false
source: api
`
	if err := os.WriteFile(PolicyPath(legacyDir), []byte(strings.TrimSpace(legacyYAML)+"\n"), 0600); err != nil {
		t.Fatalf("write legacy policy.yaml: %v", err)
	}
	legacyStore, err := NewStore(legacyDir, "")
	if err != nil {
		t.Fatalf("NewStore(legacy): %v", err)
	}
	regLegacy := transport.NewRegistry()
	if err := legacyStore.ApplyToRegistry(regLegacy); err != nil {
		t.Fatalf("ApplyToRegistry(legacy): %v", err)
	}

	if _, err := legacyStore.SetTransport(transport.CarrierAsymmetricQUIC, &enable, &scopes, nil, regLegacy, "owner-panel"); err != nil {
		t.Fatalf("SetTransport(asymmetric-quic) on legacy policy.yaml failed: %v", err)
	}

	reloaded, err := NewStore(legacyDir, "")
	if err != nil {
		t.Fatalf("reload legacy policy.yaml: %v", err)
	}
	reloadedSpec, ok := reloaded.Current().Transports[transport.CarrierAsymmetricQUIC]
	if !ok || !reloadedSpec.Enabled || !reloadedSpec.EligibleFor.RealTraffic || reloadedSpec.Role != transport.RoleEmergency {
		t.Fatalf("reloaded legacy policy missing enabled asymmetric-quic: ok=%v spec=%+v", ok, reloadedSpec)
	}
	if _, err := reloaded.SetTransport(transport.CarrierSplitHTTP, &enable, &scopes, nil, regLegacy, "owner-panel"); err != nil {
		t.Fatalf("SetTransport(split-http) on legacy policy.yaml failed: %v", err)
	}
}
