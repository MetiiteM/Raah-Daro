package transport

import "time"

const (
	// CarrierTCPTLS is the primary Phase 1 mTLS-over-TCP carrier.
	CarrierTCPTLS = "tcp-tls"

	// CarrierWSS is the Phase 3 WebSocket-over-mTLS carrier for HTTP-only / CDN paths.
	CarrierWSS = "wss-tls"

	// CarrierQUIC is the native UDP/QUIC mTLS 1.3 multiplexed carrier.
	CarrierQUIC = "quic"

	// CarrierH2 is the HTTP/2 over pinned mTLS 1.3 (+ optional uTLS) multiplexed carrier.
	CarrierH2 = "h2-tls"

	// CarrierSplitHTTP is the decoupled GET/POST Split-HTTP (xhttp) over mTLS 1.3 carrier for CDN & DPI resilience.
	CarrierSplitHTTP = "split-http"

	// CarrierUDPObfs is the ChaCha20 + random-padding obfuscated QUIC mTLS 1.3 carrier over standard UDP (no CAP_NET_RAW needed).
	CarrierUDPObfs = "udp-obfs"

	// CarrierAsymmetricQUIC is an opt-in emergency QUIC mTLS 1.3 carrier over peer-bound asymmetric L3.
	CarrierAsymmetricQUIC = "asymmetric-quic"

	// CarrierWGUDP is a Pure-Go WireGuard-style ChaCha20-Poly1305 AEAD UDP carrier for low-latency workloads.
	CarrierWGUDP = "wg-udp"

	// CarrierDNSTT is an emergency low-bandwidth DNS TXT tunnel carrier over pinned mTLS 1.3.
	CarrierDNSTT = "dnstt"

	// CarrierICMP is an emergency authenticated ICMP Echo tunnel carrier over pinned mTLS 1.3.
	CarrierICMP = "icmp"
)

const (
	RolePrimary   = "primary"
	RoleBackup    = "backup"
	RoleEmergency = "emergency"
)

// EligibleScopes tracks owner-permitted operational uses for a transport.
// Per Master Plan Section 5, automated algorithms may NEVER enable or expand eligibility.
type EligibleScopes struct {
	HealthCheck   bool `json:"health_check" yaml:"health_check"`
	RealTraffic   bool `json:"real_traffic" yaml:"real_traffic"`
	LoadBalancing bool `json:"load_balancing" yaml:"load_balancing"`
}

// TransportLimits bounds concurrent usage per transport carrier.
type TransportLimits struct {
	MaxConcurrentStreams int `json:"max_concurrent_streams,omitempty" yaml:"max_concurrent_streams"`
	MaxWarmPaths         int `json:"max_warm_paths,omitempty" yaml:"max_warm_paths"`
}

// TransportThresholds expresses quality boundaries associated with a transport spec.
type TransportThresholds struct {
	MaxLoss  float64       `json:"max_loss,omitempty" yaml:"max_loss"`
	MaxRTT   time.Duration `json:"max_rtt,omitempty" yaml:"max_rtt"`
	MinScore float64       `json:"min_score,omitempty" yaml:"min_score"`
}

// TransportSpec defines an owner-controlled registry row for a transport carrier.
type TransportSpec struct {
	Name        string              `json:"name" yaml:"name"`
	Enabled     bool                `json:"enabled" yaml:"enabled"`
	Role        string              `json:"role" yaml:"role"`
	Priority    int                 `json:"priority" yaml:"priority"`
	EligibleFor EligibleScopes      `json:"eligible_for" yaml:"eligible_for"`
	Limits      TransportLimits     `json:"limits,omitempty" yaml:"limits"`
	Thresholds  TransportThresholds `json:"thresholds,omitempty" yaml:"thresholds"`
	SelectWhen  string              `json:"select_when,omitempty" yaml:"select_when"`
	RemoveWhen  string              `json:"remove_when,omitempty" yaml:"remove_when"`
}

// AvailabilityStatus is system-measured runtime connectivity state for a carrier.
// It is strictly separated from owner Eligibility.
type AvailabilityStatus struct {
	Available           bool      `json:"available"`
	ActivePaths         int       `json:"active_paths"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	LastAttemptAt       time.Time `json:"last_attempt_at,omitempty"`
	LastConnectedAt     time.Time `json:"last_connected_at,omitempty"`
	LastError           string    `json:"last_error,omitempty"`
}

// RegistryEntry combines owner-controlled TransportSpec and system-measured AvailabilityStatus.
type RegistryEntry struct {
	DisplayName  string             `json:"display_name,omitempty"`
	Spec         TransportSpec      `json:"spec"`
	Availability AvailabilityStatus `json:"availability"`
}

// DefaultTCPTLSSpec returns the baseline owner config for the core TCP/TLS carrier.
func DefaultTCPTLSSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierTCPTLS,
		Enabled:  true,
		Role:     RolePrimary,
		Priority: 10,
		EligibleFor: EligibleScopes{
			HealthCheck:   true,
			RealTraffic:   true,
			LoadBalancing: true,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "default_primary",
		RemoveWhen: "loss_or_blocked",
	}
}

// DefaultWSSSpec returns the default conservative spec for WebSocket over TLS.
// Per Master Plan Section 5, secondary transports default to ineligible for real traffic
// until explicitly enabled by the operator (or configured via --listen-wss / wss:// dial target / policy).
func DefaultWSSSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierWSS,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 20,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "primary_degraded_or_blocked",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultQUICSpec returns the default conservative spec for native QUIC over mTLS 1.3.
// Like wss-tls, QUIC defaults to disabled/ineligible for real traffic until explicitly enabled by the owner
// (or configured via --listen-quic / quic:// dial target / policy).
func DefaultQUICSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierQUIC,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 30,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "primary_degraded_or_blocked",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultH2Spec returns the default conservative spec for HTTP/2 over mTLS 1.3.
func DefaultH2Spec() TransportSpec {
	return TransportSpec{
		Name:     CarrierH2,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 25,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "primary_degraded_or_blocked",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultUDPObfsSpec returns the default conservative spec for ChaCha20-obfuscated UDP over QUIC mTLS 1.3.
// Runs in pure userspace without CAP_NET_RAW.
func DefaultUDPObfsSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierUDPObfs,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 35,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "udp_dpi_evasion",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultAsymmetricQUICSpec returns the opt-in emergency spec for peer-bound asymmetric L3 QUIC.
// Disabled and ineligible by default; requires explicit operator activation and CAP_NET_RAW on Linux.
func DefaultAsymmetricQUICSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierAsymmetricQUIC,
		Enabled:  false,
		Role:     RoleEmergency,
		Priority: 40,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 2,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.40,
			MaxRTT:   3 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "emergency_whitelist_only",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultSplitHTTPSpec returns the conservative default spec for decoupled Split-HTTP over mTLS 1.3.
func DefaultSplitHTTPSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierSplitHTTP,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 22,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "primary_degraded_or_cdn",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultWGUDPSpec returns the conservative default spec for Pure-Go WireGuard-style UDP.
func DefaultWGUDPSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierWGUDP,
		Enabled:  false,
		Role:     RoleBackup,
		Priority: 32,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 4,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.35,
			MaxRTT:   2 * time.Second,
			MinScore: 10,
		},
		SelectWhen: "low_latency_udp",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultDNSTTSpec returns the conservative default spec for emergency low-bandwidth DNS TXT tunneling.
func DefaultDNSTTSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierDNSTT,
		Enabled:  false,
		Role:     RoleEmergency,
		Priority: 50,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 1,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.45,
			MaxRTT:   5 * time.Second,
			MinScore: 5,
		},
		SelectWhen: "emergency_dns_only",
		RemoveWhen: "owner_disabled",
	}
}

// DefaultICMPSpec returns the opt-in emergency spec for authenticated ICMP Echo transport.
// Disabled and ineligible by default; requires explicit operator activation and CAP_NET_RAW on Linux.
func DefaultICMPSpec() TransportSpec {
	return TransportSpec{
		Name:     CarrierICMP,
		Enabled:  false,
		Role:     RoleEmergency,
		Priority: 45,
		EligibleFor: EligibleScopes{
			HealthCheck:   false,
			RealTraffic:   false,
			LoadBalancing: false,
		},
		Limits: TransportLimits{
			MaxWarmPaths: 2,
		},
		Thresholds: TransportThresholds{
			MaxLoss:  0.45,
			MaxRTT:   4 * time.Second,
			MinScore: 5,
		},
		SelectWhen: "emergency_icmp_only",
		RemoveWhen: "owner_disabled",
	}
}
