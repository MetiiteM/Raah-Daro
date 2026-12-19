package transport

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Registry maintains the authoritative transport catalog separating:
//   - Availability: updated by system/runtime telemetry
//   - Eligibility & Enabled: updated ONLY by explicit owner actions
//   - Selection: queries requiring Available/Healthy && Enabled && EligibleFor
type Registry struct {
	mu           sync.RWMutex
	specs        map[string]TransportSpec
	availability map[string]AvailabilityStatus
}

// NewRegistry creates a transport Registry pre-seeded with the core tcp-tls carrier
// and disabled/ineligible secondary wss-tls and quic carriers.
func NewRegistry() *Registry {
	r := &Registry{
		specs:        make(map[string]TransportSpec),
		availability: make(map[string]AvailabilityStatus),
	}
	r.specs[CarrierTCPTLS] = DefaultTCPTLSSpec()
	r.specs[CarrierWSS] = DefaultWSSSpec()
	r.specs[CarrierH2] = DefaultH2Spec()
	r.specs[CarrierSplitHTTP] = DefaultSplitHTTPSpec()
	r.specs[CarrierQUIC] = DefaultQUICSpec()
	r.specs[CarrierUDPObfs] = DefaultUDPObfsSpec()
	r.specs[CarrierAsymmetricQUIC] = DefaultAsymmetricQUICSpec()
	r.specs[CarrierWGUDP] = DefaultWGUDPSpec()
	r.specs[CarrierDNSTT] = DefaultDNSTTSpec()
	r.specs[CarrierICMP] = DefaultICMPSpec()
	return r
}

func normalizeCarrierName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func normalizeRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case RolePrimary:
		return RolePrimary
	case RoleBackup:
		return RoleBackup
	case RoleEmergency:
		return RoleEmergency
	default:
		return ""
	}
}

// SetOwnerSpec replaces the owner-defined spec for a carrier.
// Must ONLY be invoked from explicit owner config/policy commands.
func (r *Registry) SetOwnerSpec(spec TransportSpec) error {
	name := normalizeCarrierName(spec.Name)
	if name == "" {
		return errors.New("transport name cannot be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if spec.Role != "" {
		normRole := normalizeRole(spec.Role)
		if normRole == "" {
			return fmt.Errorf("invalid transport role %q (expected primary|backup|emergency)", spec.Role)
		}
		spec.Role = normRole
	} else if existing, ok := r.specs[name]; ok && existing.Role != "" {
		spec.Role = existing.Role
	} else {
		spec.Role = RoleBackup
	}
	spec.Name = name

	r.specs[name] = spec
	return nil
}

// SetOwnerEnabled enables or disables a carrier explicitly on behalf of the owner.
func (r *Registry) SetOwnerEnabled(name string, enabled bool) error {
	name = normalizeCarrierName(name)
	r.mu.Lock()
	defer r.mu.Unlock()

	spec, ok := r.specs[name]
	if !ok {
		return fmt.Errorf("unknown transport carrier %q", name)
	}
	spec.Enabled = enabled
	r.specs[name] = spec
	return nil
}

// SetOwnerEligibility updates the explicit EligibleScopes for a carrier on behalf of the owner.
func (r *Registry) SetOwnerEligibility(name string, scopes EligibleScopes) error {
	name = normalizeCarrierName(name)
	r.mu.Lock()
	defer r.mu.Unlock()

	spec, ok := r.specs[name]
	if !ok {
		return fmt.Errorf("unknown transport carrier %q", name)
	}
	spec.EligibleFor = scopes
	r.specs[name] = spec
	return nil
}

// RecordActivePaths updates system-measured live session count for a carrier
// without altering any owner-controlled Enabled or EligibleFor field.
func (r *Registry) RecordActivePaths(name string, activeCount int) {
	name = normalizeCarrierName(name)
	if name == "" {
		return
	}
	if activeCount < 0 {
		activeCount = 0
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	av := r.availability[name]
	av.ActivePaths = activeCount
	if activeCount > 0 {
		av.Available = true
	} else if av.ConsecutiveFailures > 0 {
		av.Available = false
	}
	r.availability[name] = av
}

// RecordDialSuccess updates runtime availability telemetry after an outbound or inbound connect succeeds.
// Never mutates owner Eligibility.
func (r *Registry) RecordDialSuccess(name string, now time.Time) {
	name = normalizeCarrierName(name)
	if name == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	av := r.availability[name]
	av.Available = true
	av.ConsecutiveFailures = 0
	av.LastAttemptAt = now
	av.LastConnectedAt = now
	av.LastError = ""
	r.availability[name] = av
}

// RecordDialFailure updates runtime availability telemetry after a failed dial attempt.
// Never mutates owner Eligibility.
func (r *Registry) RecordDialFailure(name string, err error, now time.Time) {
	name = normalizeCarrierName(name)
	if name == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	av := r.availability[name]
	av.ConsecutiveFailures++
	av.LastAttemptAt = now
	if av.ActivePaths == 0 {
		av.Available = false
	}
	if err != nil {
		av.LastError = err.Error()
	}
	r.availability[name] = av
}

// Get returns a copy of a carrier's RegistryEntry.
func (r *Registry) Get(name string) (RegistryEntry, bool) {
	name = normalizeCarrierName(name)
	r.mu.RLock()
	defer r.mu.RUnlock()

	spec, ok := r.specs[name]
	if !ok {
		return RegistryEntry{}, false
	}
	return RegistryEntry{
		DisplayName:  DisplayName(spec.Name),
		Spec:         spec,
		Availability: r.availability[name],
	}, true
}

// IsEligibleForTraffic returns true ONLY if the owner has enabled the carrier and marked it eligible for real_traffic.
func (r *Registry) IsEligibleForTraffic(name string) bool {
	name = normalizeCarrierName(name)
	r.mu.RLock()
	defer r.mu.RUnlock()

	spec, ok := r.specs[name]
	if !ok {
		return false
	}
	return spec.Enabled && spec.EligibleFor.RealTraffic
}

// IsEligibleForHealthCheck returns true if owner permits health probes/keepalives over this carrier.
func (r *Registry) IsEligibleForHealthCheck(name string) bool {
	name = normalizeCarrierName(name)
	r.mu.RLock()
	defer r.mu.RUnlock()

	spec, ok := r.specs[name]
	if !ok {
		return false
	}
	return spec.Enabled && spec.EligibleFor.HealthCheck
}

// IsEligibleForLoadBalancing returns true if owner permits spreading weighted traffic over this carrier.
func (r *Registry) IsEligibleForLoadBalancing(name string) bool {
	name = normalizeCarrierName(name)
	r.mu.RLock()
	defer r.mu.RUnlock()

	spec, ok := r.specs[name]
	if !ok {
		return false
	}
	return spec.Enabled && spec.EligibleFor.RealTraffic && spec.EligibleFor.LoadBalancing
}

// List returns all registered transports ordered by priority ascending, then name ascending.
func (r *Registry) List() []RegistryEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]RegistryEntry, 0, len(r.specs))
	for name, spec := range r.specs {
		out = append(out, RegistryEntry{
			DisplayName:  DisplayName(spec.Name),
			Spec:         spec,
			Availability: r.availability[name],
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Spec.Priority != out[j].Spec.Priority {
			return out[i].Spec.Priority < out[j].Spec.Priority
		}
		return out[i].Spec.Name < out[j].Spec.Name
	})
	return out
}
