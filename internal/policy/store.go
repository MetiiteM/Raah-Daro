package policy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/transport"
)

const (
	PolicyFileName       = "policy.yaml"
	PolicyBackupFileName = "policy.yaml.bak"
)

// Store manages persistence and concurrency-safe owner updates for PolicyConfig.
// Only owner-triggered API/CLI/config calls should invoke mutators on Store.
type Store struct {
	mu       sync.RWMutex
	filePath string
	cfg      PolicyConfig
	hasFile  bool
}

// PolicyPath returns the default YAML policy file path inside baseDir.
func PolicyPath(baseDir string) string {
	return filepath.Join(baseDir, PolicyFileName)
}

// NewStore loads <baseDir>/policy.yaml if present (or explicit override path if non-empty).
// When no policy file exists yet, it uses DefaultPolicyConfig without cluttering disk until saved.
func NewStore(baseDir string, explicitPath string) (*Store, error) {
	targetPath := strings.TrimSpace(explicitPath)
	if targetPath == "" {
		if baseDir == "" {
			return nil, errors.New("baseDir or explicitPath is required")
		}
		targetPath = PolicyPath(baseDir)
	}

	s := &Store{
		filePath: targetPath,
		cfg:      DefaultPolicyConfig(),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.cfg = DefaultPolicyConfig()
			s.hasFile = false
			return nil
		}
		return fmt.Errorf("failed to read policy file %s: %w", s.filePath, err)
	}

	cfg, perr := UnmarshalYAML(data)
	if perr != nil {
		return fmt.Errorf("failed to parse policy file %s: %w", s.filePath, perr)
	}
	if cfg.Source == "" || cfg.Source == "default" {
		cfg.Source = "file"
	}
	s.cfg = cfg
	s.hasFile = true
	return nil
}

// FileExists reports whether policy.yaml exists on disk.
func (s *Store) FileExists() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hasFile
}

// FilePath returns the configured policy.yaml path.
func (s *Store) FilePath() string {
	return s.filePath
}

// Current returns a safe deep copy of the active owner PolicyConfig.
func (s *Store) Current() PolicyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Clone()
}

// ApplyToRegistry synchronizes owner-defined transport specs onto reg.
func (s *Store) ApplyToRegistry(reg *transport.Registry) error {
	if reg == nil {
		return nil
	}
	cfg := s.Current()
	for _, spec := range cfg.Transports {
		if err := reg.SetOwnerSpec(spec); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) saveLocked(next PolicyConfig) error {
	next = next.WithDefaults()
	if err := next.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0700); err != nil {
		return fmt.Errorf("failed to create policy directory: %w", err)
	}

	data, err := MarshalYAML(next)
	if err != nil {
		return err
	}

	// Safe single-generation backup before overwriting an existing policy file (0600)
	if existing, rerr := os.ReadFile(s.filePath); rerr == nil && !bytes.Equal(existing, data) {
		bakPath := filepath.Join(filepath.Dir(s.filePath), PolicyBackupFileName)
		_ = os.WriteFile(bakPath, existing, 0600)
		_ = os.Chmod(bakPath, 0600)
	}

	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return fmt.Errorf("failed to write tmp policy file: %w", err)
	}
	_ = os.Chmod(tmpPath, 0600)
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return fmt.Errorf("failed to commit policy file: %w", err)
	}

	s.cfg = next
	s.hasFile = true
	return nil
}

// Save replaces and persists the owner policy cleanly.
func (s *Store) Save(cfg PolicyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg.UpdatedAt = time.Now().UTC()
	if cfg.Source == "" {
		cfg.Source = "owner"
	}
	return s.saveLocked(cfg)
}

func defaultSpecForCarrier(carrier string) (transport.TransportSpec, bool) {
	spec, ok := DefaultPolicyConfig().Transports[carrier]
	return spec, ok
}

// EnsureRuntimeCarrierEligible enables a carrier explicitly in memory when the operator starts a
// matching listener/connector flag (e.g. --listen-wss or wss://...), without inventing unauthorized state
// unless the policy file explicitly disabled it!
func (s *Store) EnsureRuntimeCarrierEligible(carrier string, reg *transport.Registry) {
	carrier = strings.ToLower(strings.TrimSpace(carrier))
	if carrier == "" || carrier == transport.CarrierTCPTLS {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// If an explicit policy.yaml file already declared this transport spec (including enabled=false),
	// respect the file's explicit setting strictly!
	if s.hasFile {
		return
	}

	spec, ok := s.cfg.Transports[carrier]
	if !ok {
		if defSpec, known := defaultSpecForCarrier(carrier); known {
			spec = defSpec
		} else {
			spec = transport.TransportSpec{
				Name:     carrier,
				Role:     transport.RoleBackup,
				Priority: 20,
			}
		}
	}
	spec.Enabled = true
	spec.EligibleFor.HealthCheck = true
	spec.EligibleFor.RealTraffic = true
	s.cfg.Transports[carrier] = spec
	if reg != nil {
		_ = reg.SetOwnerSpec(spec)
	}
}

// SetMode changes the routing mode explicitly on behalf of the owner.
func (s *Store) SetMode(mode Mode, reg *transport.Registry, source string) (PolicyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	next.Mode = mode
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}
	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	if reg != nil {
		for _, spec := range s.cfg.Transports {
			_ = reg.SetOwnerSpec(spec)
		}
	}
	return s.cfg.Clone(), nil
}

// SetPin pins or unpins traffic to pathID/carrier on behalf of the owner.
func (s *Store) SetPin(pathID, carrier string, strict bool, unpin bool, reg *transport.Registry, source string) (PolicyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	if unpin {
		next.PinnedPathID = ""
		next.PinnedCarrier = ""
		next.PinnedStrict = false
		if next.Mode == ModePinned {
			next.Mode = ModeQuality
		}
	} else {
		if strings.TrimSpace(pathID) == "" && strings.TrimSpace(carrier) == "" {
			return PolicyConfig{}, errors.New("pin requires path_id or carrier")
		}
		next.Mode = ModePinned
		next.PinnedPathID = strings.TrimSpace(pathID)
		next.PinnedCarrier = strings.ToLower(strings.TrimSpace(carrier))
		next.PinnedStrict = strict
	}
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}

	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	if reg != nil {
		for _, spec := range s.cfg.Transports {
			_ = reg.SetOwnerSpec(spec)
		}
	}
	return s.cfg.Clone(), nil
}

// SetDrain marks or unmarks pathID as drained (rejects new flows while letting active flows finish).
func (s *Store) SetDrain(pathID string, drain bool, source string) (PolicyConfig, error) {
	pathID = strings.TrimSpace(pathID)
	if pathID == "" {
		return PolicyConfig{}, errors.New("path_id cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	filtered := make([]string, 0, len(next.DrainedPaths))
	for _, p := range next.DrainedPaths {
		if p != pathID {
			filtered = append(filtered, p)
		}
	}
	if drain {
		filtered = append(filtered, pathID)
	}
	next.DrainedPaths = filtered
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}
	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	return s.cfg.Clone(), nil
}

// SetTransport updates a transport's enabled/eligible/role settings on behalf of the owner and syncs reg.
func (s *Store) SetTransport(name string, enabled *bool, eligible *transport.EligibleScopes, role *string, reg *transport.Registry, source string) (PolicyConfig, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return PolicyConfig{}, errors.New("transport name cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	if next.Transports == nil {
		next.Transports = make(map[string]transport.TransportSpec)
	}
	spec, ok := next.Transports[name]
	if !ok {
		defSpec, known := defaultSpecForCarrier(name)
		if !known {
			return PolicyConfig{}, fmt.Errorf("unknown transport %q", name)
		}
		spec = defSpec
	}
	spec.ApplyTraffic(enabled, eligible)
	if role != nil && strings.TrimSpace(*role) != "" {
		spec.Role = strings.ToLower(strings.TrimSpace(*role))
	}
	next.Transports[name] = spec
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}

	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	if reg != nil {
		if err := reg.SetOwnerSpec(s.cfg.Transports[name]); err != nil {
			return s.cfg.Clone(), fmt.Errorf("policy saved but transport update failed: %w", err)
		}
	}
	return s.cfg.Clone(), nil
}

// SetQuota persists updated quota limits and scheduled restart policy to disk.
func (s *Store) SetQuota(q QuotaPolicy, source string) (PolicyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	next.Quota = q
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}
	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	return s.cfg.Clone(), nil
}

// SetFallback persists updated CDN/relay backup endpoints and hysteresis thresholds to disk.
func (s *Store) SetFallback(fb FallbackPolicy, source string) (PolicyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg.Clone()
	next.Fallback = fb
	next.UpdatedAt = time.Now().UTC()
	if source != "" {
		next.Source = source
	}
	if err := s.saveLocked(next); err != nil {
		return PolicyConfig{}, err
	}
	return s.cfg.Clone(), nil
}
