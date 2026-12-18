package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"raah-daro/internal/forwarder"
)

const (
	// IntegrationFormatVersion is the schema version for discovery & plan JSON outputs.
	IntegrationFormatVersion = 1

	// SourceXrayConfig identifies inbounds read-only inspected from Xray JSON configuration files.
	SourceXrayConfig = "xray-config"
	// Source3xUI identifies inbounds read-only queried via the 3x-ui Panel REST API.
	Source3xUI = "3x-ui"
	// SourceDiscoveryFile identifies inbounds loaded from a saved discovery JSON snapshot.
	SourceDiscoveryFile = "discovery-file"

	// ProxyModeAuto enables PROXY protocol v2 on TCP rules only when the inbound already has acceptProxyProtocol=true.
	ProxyModeAuto = "auto"
	// ProxyModeV2 forces PROXY protocol v2 on generated TCP rules (warning if inbound acceptProxyProtocol is false).
	ProxyModeV2 = "v2"
	// ProxyModeNone leaves PROXY protocol disabled on generated rules (warning if inbound acceptProxyProtocol is true).
	ProxyModeNone = "none"

	ActionAdd           = "add"
	ActionAlreadyMapped = "already_mapped"
	ActionConflict      = "conflict"
	ActionSkip          = "skip"

	EnvXUIUser = "RAAH_DARO_XUI_USER"
	EnvXUIPass = "RAAH_DARO_XUI_PASS"
	EnvXUI2FA  = "RAAH_DARO_XUI_2FA"
)

// NormalizeProxyMode validates and canonicalizes --proxy-protocol integration mode.
func NormalizeProxyMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return ProxyModeAuto, nil
	case "v2", "proxy_v2", "proxy-v2":
		return ProxyModeV2, nil
	case "none", "off", "false":
		return ProxyModeNone, nil
	default:
		return "", fmt.Errorf("invalid integration proxy-protocol mode %q (expected auto, v2, or none)", raw)
	}
}

// DiscoveredInbound describes a single read-only discovered Xray or 3x-ui inbound without client secrets.
type DiscoveredInbound struct {
	Source              string   `json:"source"`
	ID                  string   `json:"id,omitempty"`
	Tag                 string   `json:"tag,omitempty"`
	Remark              string   `json:"remark,omitempty"`
	Enabled             bool     `json:"enabled"`
	Internal            bool     `json:"internal,omitempty"`
	AppProtocol         string   `json:"app_protocol"`
	Network             string   `json:"network"`
	Security            string   `json:"security,omitempty"`
	Listen              string   `json:"listen,omitempty"`
	PortSpec            string   `json:"port_spec"`
	Ports               []int    `json:"ports"`
	TransportProtos     []string `json:"transport_protos"`
	AcceptProxyProtocol bool     `json:"accept_proxy_protocol"`
	AcceptProxySource   string   `json:"accept_proxy_source,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
}

// DisplayName returns a concise human-readable label for a discovered inbound.
func (d DiscoveredInbound) DisplayName() string {
	switch {
	case d.Tag != "" && d.Remark != "":
		return d.Remark + " (" + d.Tag + ")"
	case d.Remark != "":
		return d.Remark
	case d.Tag != "":
		return d.Tag
	case d.ID != "":
		return d.AppProtocol + "#" + d.ID
	default:
		return d.AppProtocol + ":" + d.PortSpec
	}
}

// DiscoveryReport holds read-only discovered inbounds from an Xray config or 3x-ui REST API.
type DiscoveryReport struct {
	Version    int                 `json:"version"`
	Source     string              `json:"source"`
	SourceRef  string              `json:"source_ref,omitempty"`
	ObservedAt time.Time           `json:"observed_at"`
	Inbounds   []DiscoveredInbound `json:"inbounds"`
	Warnings   []string            `json:"warnings,omitempty"`
}

// LoadDiscoveryFile reads a previously exported discovery report JSON snapshot cleanly.
func LoadDiscoveryFile(path string) (*DiscoveryReport, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read discovery file %s: %w", path, err)
	}
	var rep DiscoveryReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("failed to parse discovery file %s: %w", path, err)
	}
	if len(rep.Inbounds) == 0 && rep.Source == "" {
		return nil, fmt.Errorf("file %s does not appear to be a valid Raah-Daro discovery report", path)
	}
	if rep.Version == 0 {
		rep.Version = IntegrationFormatVersion
	}
	if rep.ObservedAt.IsZero() {
		rep.ObservedAt = time.Now().UTC()
	}
	return &rep, nil
}

// PlanOptions controls read-only mapping plan synthesis from discovered inbounds.
type PlanOptions struct {
	ListenHost      string
	TargetHost      string
	PortOffset      int
	ProxyMode       string
	IncludeDisabled bool
	IncludeInternal bool
	ExistingRules   []*forwarder.MappingRule
}

// PlannedRule describes one evaluated candidate mapping rule inside a MappingPlan.
type PlannedRule struct {
	InboundRef    string                   `json:"inbound_ref"`
	Source        string                   `json:"source,omitempty"`
	AppProtocol   string                   `json:"app_protocol,omitempty"`
	Network       string                   `json:"network,omitempty"`
	Rule          forwarder.AddRuleOptions `json:"rule"`
	Action        string                   `json:"action"`
	Reason        string                   `json:"reason,omitempty"`
	ConflictID    string                   `json:"conflict_id,omitempty"`
	Warnings      []string                 `json:"warnings,omitempty"`
	XrayProxyHint string                   `json:"xray_proxy_hint,omitempty"`
}

// PlanSummary aggregates rule outcomes for clear operator review before any apply step.
type PlanSummary struct {
	TotalInbounds      int `json:"total_inbounds"`
	AddCount           int `json:"add_count"`
	AlreadyMappedCount int `json:"already_mapped_count"`
	ConflictCount      int `json:"conflict_count"`
	SkippedCount       int `json:"skipped_count"`
	WarningCount       int `json:"warning_count"`
}

// MappingPlan contains proposed port mapping additions, conflicts, and non-mutating Xray hints.
type MappingPlan struct {
	Version    int           `json:"version"`
	ObservedAt time.Time     `json:"observed_at"`
	ProxyMode  string        `json:"proxy_mode"`
	ListenHost string        `json:"listen_host,omitempty"`
	TargetHost string        `json:"target_host,omitempty"`
	PortOffset int           `json:"port_offset,omitempty"`
	Entries    []PlannedRule `json:"entries"`
	Summary    PlanSummary   `json:"summary"`
}

// ApplyOptions configures applying a MappingPlan to a Raah-Daro node's mappings.json store.
type ApplyOptions struct {
	DataDir       string
	SocketPath    string
	DryRun        bool
	SkipConflicts bool
}

// ApplyResult summarizes the exact outcome of applying a MappingPlan.
type ApplyResult struct {
	ObservedAt          time.Time                `json:"observed_at"`
	MappingsFile        string                   `json:"mappings_file"`
	BackupFile          string                   `json:"backup_file,omitempty"`
	BackupCreated       bool                     `json:"backup_created"`
	DryRun              bool                     `json:"dry_run"`
	Added               []*forwarder.MappingRule `json:"added"`
	AlreadyMapped       []PlannedRule            `json:"already_mapped,omitempty"`
	Skipped             []PlannedRule            `json:"skipped,omitempty"`
	Conflicts           []PlannedRule            `json:"conflicts,omitempty"`
	DaemonRestartNeeded bool                     `json:"daemon_restart_needed"`
}
