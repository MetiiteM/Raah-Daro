package integration

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/forwarder"
)

const xrayProxySnippetHint = `"streamSettings": { "sockopt": { "acceptProxyProtocol": true } }`

// BuildMappingPlan evaluates read-only discovered inbounds against existing mapping rules,
// producing safe add/already_mapped/conflict/skip decisions and non-mutating Xray hints.
func BuildMappingPlan(reports []*DiscoveryReport, opts PlanOptions) (*MappingPlan, error) {
	proxyMode, err := NormalizeProxyMode(opts.ProxyMode)
	if err != nil {
		return nil, err
	}

	listenHost := strings.TrimSpace(opts.ListenHost)
	targetHost := strings.TrimSpace(opts.TargetHost)
	if listenHost != "" {
		if err := validateHostInput(listenHost); err != nil {
			return nil, fmt.Errorf("invalid --listen-host %q: %w", listenHost, err)
		}
	}
	if targetHost != "" {
		if err := validateHostInput(targetHost); err != nil {
			return nil, fmt.Errorf("invalid --target-host %q: %w", targetHost, err)
		}
	}

	plan := &MappingPlan{
		Version:    IntegrationFormatVersion,
		ObservedAt: time.Now().UTC(),
		ProxyMode:  proxyMode,
		ListenHost: listenHost,
		TargetHost: targetHost,
		PortOffset: opts.PortOffset,
		Entries:    []PlannedRule{},
	}

	type activeSlot struct {
		rule   forwarder.AddRuleOptions
		ruleID string
		source string
	}
	var occupied []activeSlot
	for _, r := range opts.ExistingRules {
		if r == nil {
			continue
		}
		normProto, err := forwarder.NormalizeProtocol(r.Protocol)
		if err != nil {
			normProto = strings.ToLower(strings.TrimSpace(r.Protocol))
		}
		normPP, _ := forwarder.NormalizeProxyProtocol(r.ProxyProtocol)
		occupied = append(occupied, activeSlot{
			rule: forwarder.AddRuleOptions{
				Protocol:      normProto,
				ListenAddr:    r.ListenAddr,
				TargetAddr:    r.TargetAddr,
				ProxyProtocol: normPP,
			},
			ruleID: r.ID,
			source: "existing rule " + r.ID,
		})
	}

	for _, rep := range reports {
		if rep == nil {
			continue
		}
		for _, in := range rep.Inbounds {
			plan.Summary.TotalInbounds++
			ref := in.DisplayName()

			if !in.Enabled && !opts.IncludeDisabled {
				entry := PlannedRule{
					InboundRef:  ref,
					Source:      in.Source,
					AppProtocol: in.AppProtocol,
					Network:     in.Network,
					Action:      ActionSkip,
					Reason:      "inbound is disabled (pass --include-disabled to map)",
				}
				plan.Entries = append(plan.Entries, entry)
				plan.Summary.SkippedCount++
				continue
			}

			if in.Internal && !opts.IncludeInternal {
				entry := PlannedRule{
					InboundRef:  ref,
					Source:      in.Source,
					AppProtocol: in.AppProtocol,
					Network:     in.Network,
					Action:      ActionSkip,
					Reason:      "internal API/control inbound excluded by default for security (pass --include-internal to override)",
				}
				plan.Entries = append(plan.Entries, entry)
				plan.Summary.SkippedCount++
				continue
			}

			if len(in.Ports) == 0 {
				reason := "inbound has no valid ports to map"
				if len(in.Warnings) > 0 {
					reason = in.Warnings[0]
				}
				entry := PlannedRule{
					InboundRef:  ref,
					Source:      in.Source,
					AppProtocol: in.AppProtocol,
					Network:     in.Network,
					Action:      ActionSkip,
					Reason:      reason,
					Warnings:    append([]string(nil), in.Warnings...),
				}
				plan.Entries = append(plan.Entries, entry)
				plan.Summary.SkippedCount++
				plan.Summary.WarningCount += len(entry.Warnings)
				continue
			}

			protos := in.TransportProtos
			if len(protos) == 0 {
				protos = []string{forwarder.ProtoTCP}
			}

			inListenHost, inTargetHost := resolveHostsForInbound(in.Listen, listenHost, targetHost)

			for _, port := range in.Ports {
				listenPort := port + opts.PortOffset
				if listenPort <= 0 || listenPort > 65535 {
					entry := PlannedRule{
						InboundRef:  ref,
						Source:      in.Source,
						AppProtocol: in.AppProtocol,
						Network:     in.Network,
						Action:      ActionConflict,
						Reason:      fmt.Sprintf("mapped listen port %d (inbound port %d + offset %d) out of valid range [1..65535]", listenPort, port, opts.PortOffset),
					}
					plan.Entries = append(plan.Entries, entry)
					plan.Summary.ConflictCount++
					continue
				}

				for _, proto := range protos {
					cand := forwarder.AddRuleOptions{
						Protocol:   proto,
						ListenAddr: formatHostPort(inListenHost, listenPort),
						TargetAddr: formatHostPort(inTargetHost, port),
					}

					var warnings []string
					warnings = append(warnings, in.Warnings...)
					var proxyHint string

					if proto == forwarder.ProtoTCP {
						switch proxyMode {
						case ProxyModeAuto:
							if in.AcceptProxyProtocol {
								cand.ProxyProtocol = forwarder.ProxyProtocolV2
							} else {
								cand.ProxyProtocol = forwarder.ProxyProtocolNone
								proxyHint = xrayProxySnippetHint
							}
						case ProxyModeV2:
							cand.ProxyProtocol = forwarder.ProxyProtocolV2
							if !in.AcceptProxyProtocol {
								warnings = append(warnings, "Xray/3x-ui inbound does not show acceptProxyProtocol=true; update inbound settings before sending PROXY v2 traffic")
								proxyHint = xrayProxySnippetHint
							}
						case ProxyModeNone:
							cand.ProxyProtocol = forwarder.ProxyProtocolNone
							if in.AcceptProxyProtocol {
								warnings = append(warnings, fmt.Sprintf("inbound has %s=true; omitting PROXY v2 will fail unless acceptProxyProtocol is disabled or --proxy-protocol v2 is used", in.AcceptProxySource))
							}
						}
					} else if proxyMode == ProxyModeV2 {
						warnings = append(warnings, "PROXY protocol v2 applies only to TCP rules; UDP mapping kept without PROXY header")
					}

					entry := PlannedRule{
						InboundRef:    ref,
						Source:        in.Source,
						AppProtocol:   in.AppProtocol,
						Network:       in.Network,
						Rule:          cand,
						Warnings:      warnings,
						XrayProxyHint: proxyHint,
					}

					var matchedConflict string
					var matchedID string
					var already bool

					for _, slot := range occupied {
						if slot.rule.Protocol != cand.Protocol {
							continue
						}
						if slot.rule.ListenAddr == cand.ListenAddr {
							if slot.rule.TargetAddr == cand.TargetAddr && slot.rule.ProxyProtocol == cand.ProxyProtocol {
								already = true
								matchedID = slot.ruleID
								break
							}
							matchedConflict = fmt.Sprintf("%s listen address %s is already used by %s (target=%s proxy=%q)",
								cand.Protocol, cand.ListenAddr, slot.source, slot.rule.TargetAddr, slot.rule.ProxyProtocol)
							matchedID = slot.ruleID
							break
						}
						if listenAddrsOverlap(slot.rule.ListenAddr, cand.ListenAddr) {
							matchedConflict = fmt.Sprintf("%s listen address %s overlaps wildcard/existing binding %s (%s)",
								cand.Protocol, cand.ListenAddr, slot.rule.ListenAddr, slot.source)
							matchedID = slot.ruleID
							break
						}
					}

					switch {
					case matchedConflict != "":
						entry.Action = ActionConflict
						entry.ConflictID = matchedID
						entry.Reason = matchedConflict
						plan.Summary.ConflictCount++
					case already:
						entry.Action = ActionAlreadyMapped
						entry.ConflictID = matchedID
						entry.Reason = "matching rule already exists"
						plan.Summary.AlreadyMappedCount++
					default:
						entry.Action = ActionAdd
						entry.Reason = "new mapping rule ready"
						plan.Summary.AddCount++
						occupied = append(occupied, activeSlot{
							rule:   cand,
							ruleID: "planned:" + ref,
							source: "planned rule for " + ref,
						})
					}

					plan.Summary.WarningCount += len(entry.Warnings)
					plan.Entries = append(plan.Entries, entry)
				}
			}
		}
	}

	return plan, nil
}

// ApplyPlan persists approved additions from plan cleanly into mappings.json with atomic .bak backup (0600).
// Xray configs and 3x-ui databases are NEVER touched.
func ApplyPlan(plan *MappingPlan, opts ApplyOptions) (*ApplyResult, error) {
	if plan == nil {
		return nil, fmt.Errorf("mapping plan cannot be nil")
	}
	if strings.TrimSpace(opts.DataDir) == "" {
		return nil, fmt.Errorf("node data directory (--dir) is required")
	}

	mapStore, err := forwarder.NewMapStore(opts.DataDir)
	if err != nil {
		return nil, fmt.Errorf("failed to open mapping store in %s: %w", opts.DataDir, err)
	}

	res := &ApplyResult{
		ObservedAt:   time.Now().UTC(),
		MappingsFile: mapStore.FilePath(),
		DryRun:       opts.DryRun,
		Added:        []*forwarder.MappingRule{},
	}

	var toAdd []forwarder.AddRuleOptions
	for _, entry := range plan.Entries {
		switch entry.Action {
		case ActionAdd:
			toAdd = append(toAdd, entry.Rule)
		case ActionAlreadyMapped:
			res.AlreadyMapped = append(res.AlreadyMapped, entry)
		case ActionConflict:
			res.Conflicts = append(res.Conflicts, entry)
		case ActionSkip:
			res.Skipped = append(res.Skipped, entry)
		}
	}

	if len(res.Conflicts) > 0 && !opts.SkipConflicts {
		return res, fmt.Errorf("refusing to apply plan with %d conflict(s); inspect conflicts or pass --skip-conflicts", len(res.Conflicts))
	}

	if opts.DryRun || len(toAdd) == 0 {
		return res, nil
	}

	_, hadExistingErr := os.Stat(mapStore.FilePath())
	hadExisting := hadExistingErr == nil

	created, err := mapStore.AddRulesBatch(toAdd)
	if err != nil {
		return res, fmt.Errorf("failed to apply mappings transactionally: %w", err)
	}
	res.Added = created

	bakPath := mapStore.FilePath() + ".bak"
	if hadExisting {
		if _, stErr := os.Stat(bakPath); stErr == nil {
			res.BackupFile = bakPath
			res.BackupCreated = true
		}
	}

	sock := strings.TrimSpace(opts.SocketPath)
	if sock == "" {
		sock = api.SocketPath(opts.DataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if _, err := api.NewClient(sock).GetStatus(ctx); err == nil {
		res.DaemonRestartNeeded = true
	}

	return res, nil
}

// RenderMapAddCommands builds explicit owner-executable `raah-daro map add` commands for ActionAdd entries.
func RenderMapAddCommands(plan *MappingPlan, dataDir string) []string {
	if plan == nil {
		return nil
	}
	var cmds []string
	dirArg := ""
	if strings.TrimSpace(dataDir) != "" {
		dirArg = " --dir " + shellQuote(dataDir)
	}
	for _, e := range plan.Entries {
		if e.Action != ActionAdd {
			continue
		}
		pp := ""
		if e.Rule.ProxyProtocol != "" {
			pp = " --proxy-protocol " + e.Rule.ProxyProtocol
		}
		cmds = append(cmds, fmt.Sprintf("raah-daro map add%s --proto %s%s --listen %s --target %s",
			dirArg, e.Rule.Protocol, pp, e.Rule.ListenAddr, e.Rule.TargetAddr))
	}
	return cmds
}

func validateHostInput(raw string) error {
	trimmed := strings.Trim(strings.TrimSpace(raw), "[]")
	if trimmed == "" {
		return fmt.Errorf("host cannot be empty")
	}
	if _, err := netip.ParseAddr(trimmed); err == nil {
		return nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n/") {
		return fmt.Errorf("invalid hostname or IP %q", raw)
	}
	return nil
}

func resolveHostsForInbound(inboundListen, overrideListen, overrideTarget string) (string, string) {
	cleanIn := strings.Trim(strings.TrimSpace(inboundListen), "[]")
	inAddr, parseErr := netip.ParseAddr(cleanIn)
	isIP := parseErr == nil
	isIPv6 := isIP && inAddr.Is6() && !inAddr.Is4In6()

	lHost := overrideListen
	if lHost == "" {
		if isIPv6 {
			lHost = "::"
		} else {
			lHost = "0.0.0.0"
		}
	}

	tHost := overrideTarget
	if tHost == "" {
		if !isIP || inAddr.IsUnspecified() {
			if isIPv6 {
				tHost = "::1"
			} else {
				tHost = "127.0.0.1"
			}
		} else {
			tHost = inAddr.Unmap().String()
		}
	}

	return lHost, tHost
}

func formatHostPort(host string, port int) string {
	clean := strings.Trim(strings.TrimSpace(host), "[]")
	return net.JoinHostPort(clean, strconv.Itoa(port))
}

func listenAddrsOverlap(a, b string) bool {
	hA, pA, errA := net.SplitHostPort(a)
	hB, pB, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil || pA != pB {
		return false
	}
	if isWildcardHost(hA) || isWildcardHost(hB) {
		return true
	}
	addrA, okA := parseCleanAddr(hA)
	addrB, okB := parseCleanAddr(hB)
	if okA && okB {
		return addrA == addrB
	}
	return strings.EqualFold(hA, hB)
}

func parseCleanAddr(host string) (netip.Addr, bool) {
	clean := strings.Trim(strings.TrimSpace(host), "[]")
	addr, err := netip.ParseAddr(clean)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

func isWildcardHost(host string) bool {
	clean := strings.Trim(strings.TrimSpace(host), "[]")
	if clean == "" || clean == "0.0.0.0" || clean == "::" {
		return true
	}
	if addr, err := netip.ParseAddr(clean); err == nil {
		return addr.IsUnspecified()
	}
	return false
}

func shellQuote(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\n'\"\\$`!") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}
