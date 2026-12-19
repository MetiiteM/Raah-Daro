package menu

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/integration"
	"raah-daro/internal/policy"
	"raah-daro/internal/quota"
	"raah-daro/internal/transport"
)

// =========================================================================
// 4. Routing Policy, Failover & Carriers
// =========================================================================

func (m *Menu) menuPolicyAndTransports(ctx context.Context) bool {
	th := m.t()
	flash := ""
	for {
		var ctxLines []string
		if polResp, trResp, err := m.fetchPolicyAndTransports(ctx); err == nil {
			p := polResp.Policy
			pinStr := th.muted("none")
			if p.PinnedPathID != "" || p.PinnedCarrier != "" {
				pinStr = fmt.Sprintf("%s %s", orDash(p.PinnedCarrier), orDash(p.PinnedPathID))
			}
			var enabledCarriers []string
			for _, tr := range trResp.Transports {
				if tr.Spec.TrafficState() == "ON" {
					enabledCarriers = append(enabledCarriers, transport.DisplayName(tr.Spec.Name))
				}
			}
			cStr := th.muted("none")
			if len(enabledCarriers) > 0 {
				cStr = strings.Join(enabledCarriers, ", ")
			}
			ctxLines = []string{
				m.formatBoxTwoCol("Mode", th.brand(string(p.Mode)), "Pinned", pinStr),
				m.formatBoxTwoCol("Drained", fmt.Sprintf("%d path(s)", len(p.DrainedPaths)), "Carriers", cStr),
				m.formatBoxTwoCol("CDN Fallback", fmt.Sprintf("enabled=%v (%d ep)", p.Fallback.Enabled, len(p.Fallback.BackupEndpoints)), "Quota Limit", func() string {
					if p.Quota.LimitBytes == 0 {
						return "unlimited"
					}
					return fmt.Sprintf("%.1f GB", float64(p.Quota.LimitBytes)/1_000_000_000)
				}()),
			}
		}

		m.renderSubmenuHeader("4", "Routing Policy & Carriers", m.formatRolePill(), ctxLines)
		m.renderMenuItem("1", "Policy & Carrier Registry", "active router state & transports")
		m.renderMenuItem("2", "Set Routing Mode", "quality · weighted · failover · pinned")
		m.renderMenuItem("3", "Pin Path or Carrier", "lock traffic to target transport")
		m.renderMenuItem("4", "Unpin Routing", "restore automatic path selection")
		m.renderMenuItem("5", "Drain / Undrain Path", "graceful zero-drop path removal")
		m.renderMenuItem("6", "Protocol catalog", "ON / OFF and advanced settings")
		m.renderMenuItem("7", "Configure CDN Fallback", "PRIMARY/CDN_FALLBACK backup wss-tls endpoints")
		m.renderMenuItem("8", "Configure Quota & Restart", "limit GB · warn % · daily UTC restart")
		m.println()
		m.renderMenuItem("0", "Back to Main Menu", "")
		m.println()
		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		ch, err := m.promptLine("Choice", "0")
		if err != nil {
			return true
		}
		switch ch {
		case "0", "b":
			return false
		case "1":
			m.actionShowPolicyAndTransports(ctx)
			m.pause()
		case "2":
			if m.actionSetPolicyMode(ctx) {
				return true
			}
			m.pause()
		case "3":
			if m.actionPinPolicy(ctx) {
				return true
			}
			m.pause()
		case "4":
			m.actionUnpinPolicy(ctx)
			m.pause()
		case "5":
			if m.actionDrainPath(ctx) {
				return true
			}
			m.pause()
		case "6":
			if m.actionToggleTransport(ctx) {
				return true
			}
			m.pause()
		case "7":
			if m.actionConfigureFallback() {
				return true
			}
			m.pause()
		case "8":
			if m.actionConfigureQuota() {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-8.", ch)
		}
	}
}

func (m *Menu) fetchPolicyAndTransports(ctx context.Context) (*api.PolicyResponse, *api.TransportsResponse, error) {
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	polResp, err := m.client().GetPolicy(qCtx)
	if err == nil {
		trResp, tErr := m.client().GetTransports(qCtx)
		if tErr != nil {
			return nil, nil, tErr
		}
		return polResp, trResp, nil
	}
	if err != nil && !errors.Is(err, api.ErrDaemonNotRunning) {
		return nil, nil, err
	}
	pStore, pErr := policy.NewStore(m.opts.DataDir, "")
	if pErr != nil {
		return nil, nil, pErr
	}
	reg := transport.NewRegistry()
	_ = pStore.ApplyToRegistry(reg)
	return &api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     pStore.Current(),
		ObservedAt: time.Now().UTC(),
	}, &api.TransportsResponse{
		Transports: reg.List(),
		ObservedAt: time.Now().UTC(),
	}, nil
}

func (m *Menu) actionShowPolicyAndTransports(ctx context.Context) {
	th := m.t()
	polResp, trResp, err := m.fetchPolicyAndTransports(ctx)
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	p := polResp.Policy
	m.renderActionBanner("Routing Policy & Carrier Registry", fmt.Sprintf("source=%s exists=%v", p.Source, polResp.FileExists))
	m.printf("  Mode:          %s\n", th.brand(string(p.Mode)))
	m.printf("  Pinned:        path=%q  carrier=%q  strict=%v\n", p.PinnedPathID, p.PinnedCarrier, p.PinnedStrict)
	m.printf("  Drained Paths: %v\n", p.DrainedPaths)
	m.printf("  Active Router: %s (%s)  ·  %s\n\n",
		orDash(polResp.RouterState.ActivePathID),
		orDash(polResp.RouterState.ActiveCarrier),
		th.muted(orDash(polResp.RouterState.LastDecision.Reason)))

	var rows [][]string
	for _, tr := range trResp.Transports {
		state := tr.Spec.TrafficState()
		if state == "ON" {
			state = th.ok(state)
		} else {
			state = th.muted(state)
		}
		avail := th.err("no")
		if tr.Availability.Available {
			avail = th.ok("yes")
		}
		yn := func(b bool) string {
			if b {
				return "Y"
			}
			return "-"
		}
		scopes := fmt.Sprintf("hc:%s real:%s lb:%s",
			yn(tr.Spec.EligibleFor.HealthCheck), yn(tr.Spec.EligibleFor.RealTraffic), yn(tr.Spec.EligibleFor.LoadBalancing))
		rows = append(rows, []string{
			th.title(transport.DisplayName(tr.Spec.Name)),
			tr.Spec.Role,
			state,
			th.muted(scopes),
			avail,
			fmt.Sprintf("%d", tr.Availability.ActivePaths),
			fmt.Sprintf("%d", tr.Availability.ConsecutiveFailures),
		})
	}
	m.renderTable([]string{"Carrier", "Role", "State", "Scopes", "Avail", "Paths", "Fails"}, []int{19, 9, 11, 17, 5, 5, 5}, rows)
}

func (m *Menu) actionSetPolicyMode(ctx context.Context) bool {
	m.renderActionBanner("Set Routing Mode", "live or offline routing.yaml")
	modeChoices := []MenuChoice{
		{Key: "quality", Label: "quality — Prioritize lowest latency and zero-drop paths (Recommended)", IsDefault: true},
		{Key: "weighted", Label: "weighted — Distribute traffic across all paths proportional to weight"},
		{Key: "failover_only", Label: "failover_only — Active-standby primary path with automatic failover"},
		{Key: "hybrid", Label: "hybrid — Fast failover; wait for confirmed primary recovery"},
		{Key: "pinned", Label: "pinned — Hard lock to specified carrier or path"},
	}
	modeStr, err := m.promptChoice("Select Routing Policy Mode", modeChoices, "quality")
	if err != nil {
		return true
	}
	mode := policy.Mode(strings.ToLower(strings.TrimSpace(modeStr)))

	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, rErr := m.client().SetPolicyMode(qCtx, mode)
	cancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok("Updated routing mode to: " + string(resp.Policy.Mode))
		return false
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return false
	}
	pStore, pErr := policy.NewStore(m.opts.DataDir, "")
	if pErr != nil {
		m.errMsg(pErr.Error())
		return false
	}
	updated, uErr := pStore.SetMode(mode, nil, "menu-offline")
	if uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Saved offline policy mode: " + string(updated.Mode))
	return false
}

func (m *Menu) actionPinPolicy(ctx context.Context) bool {
	m.actionShowPaths(ctx)
	m.println()
	pinChoices := []MenuChoice{
		{Key: transport.CarrierWSS, Label: "wss-tls — Pin all traffic to secure WebSocket carrier (Recommended)", IsDefault: true},
		{Key: transport.CarrierSplitHTTP, Label: "split-http — Pin to decoupled GET/POST xhttp carrier (CDN / anti-DPI)"},
		{Key: transport.CarrierTCPTLS, Label: "tcp-tls — Pin to direct high-speed mTLS 1.3 carrier"},
		{Key: transport.CarrierH2, Label: "h2-tls — Pin to HTTP/2 over mTLS 1.3 + uTLS carrier"},
		{Key: transport.CarrierQUIC, Label: "quic — Pin to high-speed UDP QUIC carrier"},
		{Key: transport.CarrierUDPObfs, Label: "udp-obfs — Pin to ChaCha20 obfuscated UDP carrier (no CAP_NET_RAW)"},
		{Key: transport.CarrierWGUDP, Label: "wg-udp — WG-style UDP"},
		{Key: transport.CarrierDNSTT, Label: "dnstt — Emergency DNS"},
		{Key: transport.CarrierICMP, Label: "icmp — Emergency ICMP Echo (requires CAP_NET_RAW)"},
		{Key: transport.CarrierAsymmetricQUIC, Label: "asymmetric-quic — Pin to emergency L3 QUIC carrier (requires CAP_NET_RAW)"},
		{Key: "custom", Label: "custom — Enter specific Path ID from table above"},
	}
	sel, err := m.promptChoice("Select Carrier or Path to Pin", pinChoices, transport.CarrierWSS)
	if err != nil {
		return true
	}
	target := sel
	if sel == "custom" {
		cTarget, cErr := m.promptLine("Enter Path ID from table above", "")
		if cErr != nil || strings.TrimSpace(cTarget) == "" {
			return false
		}
		target = strings.TrimSpace(cTarget)
	}
	strict, cerr := m.promptConfirm("Fail closed (strict) if pinned target goes down?", false)
	if cerr != nil {
		return true
	}

	req := api.PolicyPinRequest{Strict: strict}
	low := strings.ToLower(target)
	if _, known := transport.NewRegistry().Get(low); known {
		req.Carrier = low
	} else {
		req.PathID = target
	}

	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, rErr := m.client().SetPolicyPin(qCtx, req)
	cancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Pinned (path=%q carrier=%q strict=%v).", resp.Policy.PinnedPathID, resp.Policy.PinnedCarrier, resp.Policy.PinnedStrict))
		return false
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return false
	}
	pStore, pErr := policy.NewStore(m.opts.DataDir, "")
	if pErr != nil {
		m.errMsg(pErr.Error())
		return false
	}
	if _, uErr := pStore.SetPin(req.PathID, req.Carrier, strict, false, nil, "menu-offline"); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Saved offline pin configuration.")
	return false
}

func (m *Menu) actionUnpinPolicy(ctx context.Context) {
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, rErr := m.client().SetPolicyPin(qCtx, api.PolicyPinRequest{Unpin: true})
	cancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok("Routing unpinned (mode=" + string(resp.Policy.Mode) + ").")
		return
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return
	}
	pStore, pErr := policy.NewStore(m.opts.DataDir, "")
	if pErr != nil {
		m.errMsg(pErr.Error())
		return
	}
	if _, uErr := pStore.SetPin("", "", false, true, nil, "menu-offline"); uErr != nil {
		m.errMsg(uErr.Error())
		return
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Unpinned routing cleanly (offline store).")
}

func (m *Menu) actionDrainPath(ctx context.Context) bool {
	th := m.t()
	m.renderActionBanner("Drain / Undrain Path", "graceful zero-drop path removal")
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	pathsResp, pErr := m.client().GetPaths(qCtx)
	cancel()
	if pErr == nil && len(pathsResp.ActivePaths) > 0 {
		var rows [][]string
		for i, p := range pathsResp.ActivePaths {
			rows = append(rows, []string{
				th.accent(fmt.Sprintf("[%d]", i+1)),
				p.Info.PathID,
				p.Info.Carrier,
				m.statusPill(string(p.Info.State)),
			})
		}
		m.renderTable([]string{"#", "Path ID", "Carrier", "State"}, []int{3, 20, 9, 12}, rows)
		m.println()
	}

	var target string
	if pErr == nil && len(pathsResp.ActivePaths) > 0 {
		pathChoices := make([]MenuChoice, 0, len(pathsResp.ActivePaths)+1)
		for i, p := range pathsResp.ActivePaths {
			label := fmt.Sprintf("[%s] %s (%s)", p.Info.PathID, p.Info.Carrier, p.Info.State)
			pathChoices = append(pathChoices, MenuChoice{
				Key:       p.Info.PathID,
				Label:     label,
				IsDefault: (i == 0),
			})
		}
		pathChoices = append(pathChoices, MenuChoice{Key: "cancel", Label: "Cancel and return"})
		sel, err := m.promptChoice("Select Path to Drain / Undrain", pathChoices, "")
		if err != nil || sel == "" || sel == "cancel" {
			m.info("Cancelled.")
			return false
		}
		target = sel
	} else {
		in, err := m.promptLine("Enter Path ID", "")
		if err != nil || strings.TrimSpace(in) == "" {
			return false
		}
		target = strings.TrimSpace(in)
	}

	drainChoices := []MenuChoice{
		{Key: "drain", Label: "drain — Gracefully drain path without dropping active streams", IsDefault: true},
		{Key: "undrain", Label: "undrain — Return path to active routing pool"},
	}
	modeChoice, err := m.promptChoice("Select Drain Action", drainChoices, "drain")
	if err != nil {
		return true
	}
	drain := strings.ToLower(strings.TrimSpace(modeChoice)) != "undrain"

	dCtx, dCancel := context.WithTimeout(ctx, 3*time.Second)
	resp, rErr := m.client().SetPathDrain(dCtx, target, drain)
	dCancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Drain=%v applied on %s (drained=%v).", drain, target, resp.Policy.DrainedPaths))
		return false
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return false
	}
	pStore, sErr := policy.NewStore(m.opts.DataDir, "")
	if sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	if _, uErr := pStore.SetDrain(target, drain, "menu-offline"); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Saved drain=%v for %s (offline store).", drain, target))
	return false
}

func (m *Menu) actionToggleTransport(ctx context.Context) bool {
	m.renderActionBanner("Protocol catalog", "ON / OFF controls real traffic. Availability is reported separately.")
	_, list, err := m.fetchPolicyAndTransports(ctx)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	choices := make([]MenuChoice, 0, len(list.Transports))
	byName := make(map[string]transport.TransportSpec)
	for _, entry := range list.Transports {
		spec := entry.Spec
		byName[spec.Name] = spec
		choices = append(choices, MenuChoice{Key: spec.Name, Label: fmt.Sprintf("%-20s %-12s %s", transport.DisplayName(spec.Name), spec.TrafficState(), spec.Name)})
	}
	choices = append(choices, MenuChoice{Key: "0", Label: "Cancel", IsDefault: true})
	name, err := m.promptChoice("Protocol (blank to cancel)", choices, "0")
	if err != nil {
		return true
	}
	name = strings.ToLower(strings.TrimSpace(name))
	spec, ok := byName[name]
	if name == "" || name == "0" {
		return false
	}
	if !ok {
		m.errMsg("Unknown protocol")
		return false
	}
	next := "ON"
	if spec.TrafficState() == "ON" {
		next = "OFF"
	}
	act, err := m.promptChoice("Real traffic", []MenuChoice{{Key: "toggle", Label: "Switch " + next}, {Key: "advanced", Label: "Advanced: health only, checks, load balancing"}, {Key: "back", Label: "Cancel", IsDefault: true}}, "back")
	if err != nil {
		return true
	}
	enable := next == "ON"
	var scopes *transport.EligibleScopes
	switch strings.ToLower(act) {
	case "back", "0":
		return false
	case "on":
		enable = true
	case "off", "disable":
		enable = false
	case "toggle":
	case "advanced", "enable":
		// Keep the original scripted "enable" flow for existing menu clients.
		legacy := strings.EqualFold(act, "enable")
		hc, e := m.promptConfirm("Health checks?", legacy || spec.EligibleFor.HealthCheck)
		if e != nil {
			return true
		}
		rt, e := m.promptConfirm("Real traffic?", legacy || spec.TrafficState() == "ON")
		if e != nil {
			return true
		}
		lb, e := m.promptConfirm("Load balancing when ON?", spec.EligibleFor.LoadBalancing)
		if e != nil {
			return true
		}
		enable = hc || rt
		scopes = &transport.EligibleScopes{HealthCheck: hc, RealTraffic: rt, LoadBalancing: lb}
	default:
		m.errMsg("Unknown action")
		return false
	}
	if !enable || (scopes != nil && !scopes.RealTraffic && spec.TrafficState() == "ON") || spec.Role == transport.RoleEmergency {
		yes, e := m.promptConfirm("Change "+transport.DisplayName(name)+"? Existing connections may be affected.", false)
		if e != nil {
			return true
		}
		if !yes {
			return false
		}
	}
	req := api.TransportUpdateRequest{Name: name, Enabled: &enable, EligibleFor: scopes}
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	resp, rErr := m.client().UpdateTransport(qCtx, req)
	cancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Carrier %s updated (total transports=%d).", name, len(resp.Transports)))
		return false
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return false
	}
	pStore, pErr := policy.NewStore(m.opts.DataDir, "")
	if pErr != nil {
		m.errMsg(pErr.Error())
		return false
	}
	reg := transport.NewRegistry()
	_ = pStore.ApplyToRegistry(reg)
	if _, uErr := pStore.SetTransport(name, &enable, scopes, nil, reg, "menu-offline"); uErr != nil {
		m.errMsg(uErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Updated carrier " + name + " in policy.yaml.")
	return false
}

func (m *Menu) actionConfigureFallback() bool {
	m.renderActionBanner("Configure CDN Fallback", string(core.FallbackStatePrimary)+" / "+string(core.FallbackStateCDNRelay))
	pStore, err := policy.NewStore(m.opts.DataDir, "")
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	fb := pStore.Current().Fallback
	en, cerr := m.promptConfirm("Enable automatic CDN fallback?", fb.Enabled)
	if cerr != nil {
		return true
	}
	epsRaw, perr := m.promptLine("Backup wss-tls endpoints (comma-separated)", strings.Join(fb.BackupEndpoints, ","))
	if perr != nil {
		return true
	}
	var eps []string
	for _, s := range strings.Split(epsRaw, ",") {
		if t := strings.TrimSpace(s); t != "" {
			eps = append(eps, t)
		}
	}
	fb.Enabled = en
	fb.BackupEndpoints = eps
	if _, sErr := pStore.SetFallback(fb, "menu-fallback"); sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Saved CDN fallback (enabled=%v, endpoints=%d).", fb.Enabled, len(fb.BackupEndpoints)))
	return false
}

func (m *Menu) actionConfigureQuota() bool {
	m.renderActionBanner("Configure Traffic Quota & Restart", "limit · warn % · HH:MM UTC")
	pStore, err := policy.NewStore(m.opts.DataDir, "")
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	qp := pStore.Current().Quota
	defGB := "0"
	if qp.LimitBytes > 0 {
		defGB = fmt.Sprintf("%.1f", float64(qp.LimitBytes)/1_000_000_000)
	}
	gbRaw, perr := m.promptLine("Traffic limit in GB (0 = unlimited)", defGB)
	if perr != nil {
		return true
	}
	gbVal, gErr := strconv.ParseFloat(strings.TrimSpace(gbRaw), 64)
	if gErr != nil || gbVal < 0 {
		m.errMsg("Invalid GB value.")
		return false
	}
	defWarn := "80"
	if qp.WarnPercent > 0 {
		defWarn = fmt.Sprintf("%.0f", qp.WarnPercent)
	}
	warnRaw, werr := m.promptLine("Warning threshold (%)", defWarn)
	if werr != nil {
		return true
	}
	warnVal, wErr := strconv.ParseFloat(strings.TrimSpace(warnRaw), 64)
	if wErr != nil || warnVal <= 0 || warnVal > 100 {
		m.errMsg("Warn % must be 1..100.")
		return false
	}
	enf, cerr := m.promptConfirm("Enforce hard cap when quota exceeded?", qp.Enforce)
	if cerr != nil {
		return true
	}
	sched, serr := m.promptLine("Daily scheduled restart UTC (HH:MM, blank=disabled)", qp.RestartAtUTC)
	if serr != nil {
		return true
	}

	nextQ := policy.QuotaPolicy{
		LimitBytes:   uint64(gbVal * 1_000_000_000),
		WarnPercent:  warnVal,
		Enforce:      enf,
		RestartAtUTC: strings.TrimSpace(sched),
	}
	tr, tErr := quota.NewTracker(quota.Config{
		LimitBytes:   nextQ.LimitBytes,
		WarnPercent:  nextQ.WarnPercent,
		Enforce:      nextQ.Enforce,
		RestartAtUTC: nextQ.RestartAtUTC,
	})
	if tErr != nil {
		m.errMsg(tErr.Error())
		return false
	}
	if _, sErr := pStore.SetQuota(nextQ, "menu-quota"); sErr != nil {
		m.errMsg(sErr.Error())
		return false
	}
	resetNow, rerr := m.promptConfirm("Reset existing quota counters to 0?", false)
	if rerr != nil {
		return true
	}
	qFile := filepath.Join(m.opts.DataDir, "quota.json")
	if resetNow {
		tr.Reset()
		_ = tr.Save(qFile)
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Quota policy updated cleanly.")
	return false
}

// =========================================================================
// 5. Port Mappings & Xray / 3x-ui Integration
// =========================================================================

func (m *Menu) menuMappingsAndIntegrate(ctx context.Context) bool {
	th := m.t()
	flash := ""
	for {
		rulesCount := 0
		if ms, mErr := forwarder.NewMapStore(m.opts.DataDir); mErr == nil {
			rulesCount = len(ms.ListRules())
		}
		liveNote := th.muted("offline")
		qCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
		if live, lErr := m.client().GetMappings(qCtx); lErr == nil {
			rulesCount = len(live.Mappings)
			liveNote = th.ok("hot-reload ready")
		}
		cancel()

		m.renderSubmenuHeader("5", "Port Mappings & Xray Sync", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Rules", fmt.Sprintf("%d configured", rulesCount), "Engine", liveNote),
		})
		m.renderMenuItem("1", "List Mappings & Stats", "listen -> target · live counters")
		m.renderMenuItem("2", "Add Port Mapping", "TCP / UDP / PROXY Protocol v2")
		m.renderMenuItem("3", "Remove Port Mapping", "delete forwarding rule")
		m.renderMenuItem("4", "Preview Xray / 3x-ui Plan", "read-only inbound discovery")
		m.renderMenuItem("5", "Apply Xray Discovery Plan", "import rules into mappings.json")
		m.println()
		m.renderMenuItem("0", "Back to Main Menu", "")
		m.println()
		if flash != "" {
			m.warn(flash)
			flash = ""
			m.println()
		}

		ch, err := m.promptLine("Choice", "0")
		if err != nil {
			return true
		}
		switch ch {
		case "0", "b":
			return false
		case "1":
			m.actionListMappings(ctx)
			m.pause()
		case "2":
			if m.actionAddMapping() {
				return true
			}
			m.pause()
		case "3":
			if m.actionRemoveMapping() {
				return true
			}
			m.pause()
		case "4":
			if m.actionIntegratePlan(ctx, false) {
				return true
			}
			m.pause()
		case "5":
			if m.actionIntegratePlan(ctx, true) {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-5.", ch)
		}
	}
}

func (m *Menu) actionListMappings(ctx context.Context) {
	th := m.t()
	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	live, err := m.client().GetMappings(qCtx)
	cancel()
	if err == nil {
		if len(live.Mappings) == 0 {
			m.info("No port mappings configured yet.")
			return
		}
		m.renderActionBanner(fmt.Sprintf("Port Mappings (%d) [Live]", len(live.Mappings)), "active daemon listeners")
		var rows [][]string
		for i, entry := range live.Mappings {
			r := entry.Rule
			state := m.statusPill("unbound")
			if entry.Bound {
				state = m.statusPill("active")
			}
			rows = append(rows, []string{
				th.accent(fmt.Sprintf("[%d]", i+1)),
				r.ID,
				r.Protocol + "/" + orDash(r.ProxyProtocol),
				r.ListenAddr + " -> " + r.TargetAddr,
				state,
				fmt.Sprintf("%d/%d", entry.ActiveStreams, entry.TotalStreams),
			})
		}
		m.renderTable([]string{"#", "ID", "Proto", "Route (Listen -> Target)", "State", "Strm"}, []int{3, 12, 8, 28, 9, 6}, rows)
		return
	}

	ms, mErr := forwarder.NewMapStore(m.opts.DataDir)
	if mErr != nil {
		m.errMsg(mErr.Error())
		return
	}
	rules := ms.ListRules()
	if len(rules) == 0 {
		m.info("No port mappings configured yet.")
		return
	}
	m.renderActionBanner(fmt.Sprintf("Port Mappings (%d) [Offline]", len(rules)), "stored in mappings.json")
	var rows [][]string
	for i, r := range rules {
		state := m.statusPill("disabled")
		if r.Enabled {
			state = m.statusPill("enabled")
		}
		rows = append(rows, []string{
			th.accent(fmt.Sprintf("[%d]", i+1)),
			r.ID,
			r.Protocol + "/" + orDash(r.ProxyProtocol),
			r.ListenAddr + " -> " + r.TargetAddr,
			state,
		})
	}
	m.renderTable([]string{"#", "ID", "Proto", "Route (Listen -> Target)", "State"}, []int{3, 14, 8, 32, 10}, rows)
}

func (m *Menu) actionAddMapping() bool {
	m.renderActionBanner("Add Port Mapping", "TCP / UDP / PROXY Protocol v2")
	protoChoices := []MenuChoice{
		{Key: forwarder.ProtoTCP, Label: "TCP — Standard stream protocol for web and proxy traffic", IsDefault: true},
		{Key: forwarder.ProtoUDP, Label: "UDP — Low-latency datagrams for gaming, voice & video"},
	}
	proto, err := m.promptChoice("Select Port Forwarding Protocol", protoChoices, forwarder.ProtoTCP)
	if err != nil {
		return true
	}
	listen, err := m.promptLine("Local listen address (e.g. 127.0.0.1:10811 or 0.0.0.0:443)", "")
	if err != nil {
		return true
	}
	if listen == "" {
		m.info("Cancelled.")
		return false
	}
	target, err := m.promptLine("Remote target address via tunnel (e.g. 127.0.0.1:10811)", "")
	if err != nil {
		return true
	}
	if target == "" {
		m.info("Cancelled.")
		return false
	}
	proxyProtoChoices := []MenuChoice{
		{Key: "none", Label: "none — No extra proxy header (Standard default)", IsDefault: true},
		{Key: "v2", Label: "v2 — Send PROXY Protocol v2 header to preserve real client IP"},
	}
	proxyProto, err := m.promptChoice("PROXY Protocol Header", proxyProtoChoices, "none")
	if err != nil {
		return true
	}

	liveCtx, liveCancel := context.WithTimeout(context.Background(), 3*time.Second)
	liveResp, lErr := m.client().AddMapping(liveCtx, api.MappingAddRequest{
		Protocol:      proto,
		ListenAddr:    listen,
		TargetAddr:    target,
		ProxyProtocol: proxyProto,
	})
	liveCancel()
	if lErr == nil && liveResp != nil && liveResp.Rule != nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Mapping added (hot_applied=%v): [%s] %s %s -> %s",
			liveResp.HotApplied, liveResp.Rule.ID, liveResp.Rule.Protocol, liveResp.Rule.ListenAddr, liveResp.Rule.TargetAddr))
		if !liveResp.HotApplied {
			m.offerDaemonRestartIfRunning()
		}
		return false
	}
	if lErr != nil && !errors.Is(lErr, api.ErrDaemonNotRunning) {
		m.errMsg(lErr.Error())
		return false
	}

	ms, mErr := forwarder.NewMapStore(m.opts.DataDir)
	if mErr != nil {
		m.errMsg(mErr.Error())
		return false
	}
	rule, aErr := ms.AddRuleWithOptions(forwarder.AddRuleOptions{
		Protocol:      proto,
		ListenAddr:    listen,
		TargetAddr:    target,
		ProxyProtocol: proxyProto,
	})
	if aErr != nil {
		m.errMsg(aErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Mapping added: [%s] %s %s -> %s", rule.ID, rule.Protocol, rule.ListenAddr, rule.TargetAddr))
	m.offerDaemonRestartIfRunning()
	return false
}

func (m *Menu) actionRemoveMapping() bool {
	th := m.t()
	m.renderActionBanner("Remove Port Mapping", "delete forwarding rule")
	ms, mErr := forwarder.NewMapStore(m.opts.DataDir)
	if mErr != nil {
		m.errMsg(mErr.Error())
		return false
	}
	rules := ms.ListRules()
	if len(rules) == 0 {
		m.info("No port mappings to remove.")
		return false
	}
	var rows [][]string
	for i, r := range rules {
		rows = append(rows, []string{
			th.accent(fmt.Sprintf("[%d]", i+1)),
			r.ID,
			r.Protocol,
			r.ListenAddr + " -> " + r.TargetAddr,
		})
	}
	m.renderTable([]string{"#", "ID", "Proto", "Route (Listen -> Target)"}, []int{3, 18, 7, 38}, rows)
	m.println()

	choices := make([]MenuChoice, 0, len(rules)+1)
	for i, r := range rules {
		choices = append(choices, MenuChoice{
			Key:       r.ID,
			Label:     fmt.Sprintf("[%s] %s %s -> %s", r.ID, r.Protocol, r.ListenAddr, r.TargetAddr),
			IsDefault: (i == 0),
		})
	}
	choices = append(choices, MenuChoice{Key: "cancel", Label: "Cancel and return"})
	targetID, err := m.promptChoice("Select Port Mapping to Remove", choices, "")
	if err != nil || targetID == "" || targetID == "cancel" {
		m.info("Aborted.")
		return false
	}

	ok, cerr := m.promptConfirm("Remove mapping rule "+targetID+"?", false)
	if cerr != nil {
		return true
	}
	if !ok {
		m.info("Aborted.")
		return false
	}

	liveCtx, liveCancel := context.WithTimeout(context.Background(), 3*time.Second)
	liveResp, lErr := m.client().RemoveMapping(liveCtx, targetID)
	liveCancel()
	if lErr == nil && liveResp != nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Mapping %s removed (hot_applied=%v).", targetID, liveResp.HotApplied))
		if !liveResp.HotApplied {
			m.offerDaemonRestartIfRunning()
		}
		return false
	}
	if lErr != nil && !errors.Is(lErr, api.ErrDaemonNotRunning) {
		m.errMsg(lErr.Error())
		return false
	}

	if err := ms.RemoveRule(targetID); err != nil {
		m.errMsg(err.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Mapping " + targetID + " removed.")
	m.offerDaemonRestartIfRunning()
	return false
}

func (m *Menu) offerDaemonRestartIfRunning() {
	if m.svc == nil || !m.svc.Available() {
		return
	}
	if m.svc.IsActive(m.opts.ServiceName) != "active" {
		return
	}
	ok, err := m.promptConfirm("Daemon is running; restart "+m.opts.ServiceName+" now to re-bind listeners?", false)
	if err == nil && ok {
		m.actionControlService("restart", m.opts.ServiceName)
	}
}

func (m *Menu) actionIntegratePlan(ctx context.Context, doApply bool) bool {
	th := m.t()
	if doApply {
		m.renderActionBanner("Apply Xray / 3x-ui Discovery Plan", "import inbounds into mappings.json")
	} else {
		m.renderActionBanner("Preview Xray / 3x-ui Discovery Plan", "read-only inbound inspection")
	}
	srcChoices := []MenuChoice{
		{Key: "xray-config", Label: "xray-config — Auto-extract inbound ports from Xray config.json", IsDefault: true},
		{Key: "xui-url", Label: "xui-url — Auto-extract inbound ports via 3x-ui web API"},
		{Key: "discovery-file", Label: "discovery-file — Load standard discovery.json configuration file"},
	}
	srcType, err := m.promptChoice("Select Port Discovery Source", srcChoices, "xray-config")
	if err != nil {
		return true
	}
	var reports []*integration.DiscoveryReport
	switch strings.ToLower(strings.TrimSpace(srcType)) {
	case "xray-config", "xray":
		p, perr := m.promptLine("Path to Xray config JSON", "/usr/local/x-ui/bin/config.json")
		if perr != nil {
			return true
		}
		rep, derr := integration.DiscoverXrayConfig(p)
		if derr != nil {
			m.errMsg(derr.Error())
			return false
		}
		reports = append(reports, rep)
	case "discovery-file", "file":
		p, perr := m.promptLine("Path to exported discovery JSON", "")
		if perr != nil {
			return true
		}
		rep, derr := integration.LoadDiscoveryFile(p)
		if derr != nil {
			m.errMsg(derr.Error())
			return false
		}
		reports = append(reports, rep)
	case "xui-url", "3x-ui", "xui":
		u, perr := m.promptLine("3x-ui panel URL (e.g. https://127.0.0.1:2053/basepath)", "")
		if perr != nil {
			return true
		}
		user, perr := m.promptLine("3x-ui username", "")
		if perr != nil {
			return true
		}
		pass, perr := m.promptLine("3x-ui password", "")
		if perr != nil {
			return true
		}
		insec, cerr := m.promptConfirm("Allow self-signed TLS on 3x-ui URL?", false)
		if cerr != nil {
			return true
		}
		cli, cerr := integration.NewXUIClient(integration.XUIConfig{
			BaseURL:            u,
			Username:           user,
			Password:           pass,
			InsecureSkipVerify: insec,
			Timeout:            10 * time.Second,
		})
		if cerr != nil {
			m.errMsg(cerr.Error())
			return false
		}
		dCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		rep, derr := cli.Discover(dCtx)
		cancel()
		if derr != nil {
			m.errMsg(derr.Error())
			return false
		}
		reports = append(reports, rep)
	default:
		m.errMsg("Unknown discovery source type.")
		return false
	}

	ms, mErr := forwarder.NewMapStore(m.opts.DataDir)
	if mErr != nil {
		m.errMsg(mErr.Error())
		return false
	}
	plan, pErr := integration.BuildMappingPlan(reports, integration.PlanOptions{
		ProxyMode:     integration.ProxyModeAuto,
		ExistingRules: ms.ListRules(),
	})
	if pErr != nil {
		m.errMsg(pErr.Error())
		return false
	}

	m.println()
	m.printf("  Plan Summary: total=%d  %s  mapped=%d  conflicts=%d  skipped=%d\n\n",
		plan.Summary.TotalInbounds,
		th.ok(fmt.Sprintf("add=%d", plan.Summary.AddCount)),
		plan.Summary.AlreadyMappedCount, plan.Summary.ConflictCount, plan.Summary.SkippedCount)

	var rows [][]string
	for _, e := range plan.Entries {
		act := strings.ToUpper(e.Action)
		actStyled := th.muted(act)
		switch act {
		case "ADD":
			actStyled = th.ok(act)
		case "CONFLICT":
			actStyled = th.err(act)
		case "ALREADY_MAPPED":
			actStyled = th.brandMid("MAPPED")
		}
		rows = append(rows, []string{
			actStyled,
			e.InboundRef,
			e.Rule.ListenAddr + " -> " + e.Rule.TargetAddr,
			th.muted(e.Reason),
		})
	}
	if len(rows) > 0 {
		m.renderTable([]string{"Action", "Inbound", "Route (Listen -> Target)", "Reason"}, []int{9, 14, 30, 17}, rows)
		m.println()
	}

	if !doApply || plan.Summary.AddCount == 0 {
		return false
	}
	ok, cerr := m.promptConfirm(fmt.Sprintf("Apply %d rule(s) into mappings.json (creates .bak; Xray/x-ui untouched)?", plan.Summary.AddCount), false)
	if cerr != nil {
		return true
	}
	if !ok {
		m.info("Aborted.")
		return false
	}
	res, aErr := integration.ApplyPlan(plan, integration.ApplyOptions{
		DataDir:       m.opts.DataDir,
		SocketPath:    m.opts.SocketPath,
		SkipConflicts: true,
	})
	if aErr != nil {
		m.errMsg(aErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok(fmt.Sprintf("Applied %d rule(s) cleanly.", len(res.Added)))
	m.offerDaemonRestartIfRunning()
	return false
}
