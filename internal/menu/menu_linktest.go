package menu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/linktest"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

func (m *Menu) handleLinkTestMenu(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		m.clearScreen()
		if m.live {
			m.renderSubmenuHeader("T", "Link test", m.formatRolePill(), nil)
		} else {
			m.renderHeader(ctx)
		}
		if !m.live {
			m.println("  " + m.t().title("Link Test — 11 Protocols (Stability + Speed + MTU + Spoof Scan):"))
		}
		m.println()
		m.renderMenuItem("1", "Run Patient Link Test (Iran -> Kharej)", "Quick · Balance · Turbo · Aggressive + BEST SETTINGS")
		m.renderMenuItem("2", "Start Probe Receiver (Kharej)", "opens multi-port listeners + RD-LT1 bundle code")
		m.renderMenuItem("3", "Scan Asymmetric Spoof Source IPs", "Peer-verified Fake-TCP source IP pass/BCP38 probe")
		m.renderMenuItem("0", "Back", "")
		m.println()

		choice, err := m.promptLine("Select [0-3]", "0")
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "0", "b", "q":
			return nil
		case "1":
			if err := m.runInteractiveLinkTest(ctx); err != nil {
				return err
			}
		case "2":
			if err := m.serveInteractiveLinkTest(ctx); err != nil {
				return err
			}
		case "3":
			if err := m.runInteractiveSpoofScan(ctx); err != nil {
				return err
			}
		}
	}
}

func parseLinktestBundleOrFields(hostIn, tokIn string, basePort int) (host, tok string, port int) {
	host = strings.TrimSpace(hostIn)
	tok = strings.TrimSpace(tokIn)
	port = basePort
	for _, candidate := range []string{tok, host} {
		if strings.HasPrefix(candidate, "RD-LT1|") {
			parts := strings.Split(candidate, "|")
			if len(parts) >= 4 {
				if h := strings.TrimSpace(parts[1]); h != "" {
					host = h
				}
				if p, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && p > 0 && p <= 65535 {
					port = p
				}
				tok = strings.TrimSpace(parts[3])
				return host, tok, port
			}
		}
	}
	return host, tok, port
}

func (m *Menu) detectDefaultPeerForLinktest() (host, autoToken string) {
	if m.opts.DataDir == "" || !store.Exists(m.opts.DataDir) {
		return "", ""
	}
	id, err := store.LoadIdentity(m.opts.DataDir)
	if err != nil || id == nil || id.Fingerprint == "" {
		return "", ""
	}
	ps, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		return "", ""
	}
	peers := ps.ListPeers()
	if len(peers) == 0 {
		return "", ""
	}
	p := peers[0]
	if p != nil {
		if p.LastAddress != "" {
			if h, _, splitErr := net.SplitHostPort(p.LastAddress); splitErr == nil {
				host = strings.Trim(h, "[]")
			} else {
				host = strings.Trim(p.LastAddress, "[]")
			}
		}
		if p.Fingerprint != "" && len(peers) == 1 {
			autoToken = linktest.DerivePairedToken(id.Fingerprint, p.Fingerprint)
		}
	}
	return host, autoToken
}

func (m *Menu) runInteractiveLinkTest(ctx context.Context) error {
	defHost, pairedTok := m.detectDefaultPeerForLinktest()
	hostRaw, err := m.promptLine("Kharej IP / Host (or paste RD-LT1|...)", defHost)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	host := strings.TrimSpace(hostRaw)
	if host == "" {
		m.warn("Host cannot be empty.")
		m.pause()
		return nil
	}

	port := linktest.DefaultBasePort
	tokDefault := ""
	if pairedTok != "" {
		tokDefault = "AUTO"
	}
	token := ""
	if strings.HasPrefix(host, "RD-LT1|") {
		host, token, port = parseLinktestBundleOrFields(host, host, port)
	} else {
		tokRaw, err := m.promptLine("Token (LT1-... / RD-LT1|... / AUTO if paired)", tokDefault)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		host, token, port = parseLinktestBundleOrFields(host, tokRaw, port)
		if strings.EqualFold(token, "AUTO") {
			token = pairedTok
		}
	}
	if token == "" {
		m.warn("Token cannot be empty (or pair with Kharej first for AUTO).")
		m.pause()
		return nil
	}

	portRaw, err := m.promptLine("Base Port (TCP/QUIC; WSS=+1, Asym=+2)", strconv.Itoa(port))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	if p := strings.TrimSpace(portRaw); p != "" {
		if v, convErr := strconv.Atoi(p); convErr == nil && v > 0 && v <= 65535 {
			port = v
		}
	}

	modeChoice, err := m.promptChoice("Link test mode", []MenuChoice{
		{Key: string(linktest.ModeQuick), Label: "Quick · 3 echoes + 64 KB each way", IsDefault: true},
		{Key: string(linktest.ModeFull), Label: "Full · 20 echoes + smart 8-15s ceiling (4->8 streams)"},
		{Key: string(linktest.PresetAggressive), Label: "Aggressive · 40 echoes + max 14-25s ceiling (6->12 streams)"},
	}, string(linktest.ModeQuick))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}

	sni, err := m.promptLine("SNI Override (optional)", "")
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}

	spoofRaw, err := m.promptLine("Asymmetric Spoof IPs/CIDRs (optional, e.g. 198.51.100.8/30)", "")
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var spoofList []string
	for _, sp := range strings.Split(spoofRaw, ",") {
		if tr := strings.TrimSpace(sp); tr != "" {
			spoofList = append(spoofList, tr)
		}
	}

	m.println()
	m.info(fmt.Sprintf("Running link test [%s] -> %s:%d...", modeChoice, host, port))
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()

	var onUpdate func(linktest.Report)
	if m.live {
		onUpdate = func(snap linktest.Report) {
			if snap.Done {
				return
			}
			w, h := detectTermDimensions(m.out)
			m.printf("\033[H%s\033[J", strings.ReplaceAll(m.linkProgress(snap, w, h), "\n", "\033[K\n"))
		}
	} else if !m.opts.NoColor {
		if fi, statErr := os.Stdout.Stat(); m.out == os.Stdout && statErr == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			onUpdate = func(snap linktest.Report) {
				if snap.Done {
					return
				}
				m.clearScreen()
				m.println(linktest.RenderLiveTable(snap))
			}
		}
	}

	runCfg := linktest.RunConfig{
		Publish:        m.client().PublishTest,
		TargetHost:     host,
		BasePort:       port,
		Token:          token,
		SNI:            strings.TrimSpace(sni),
		SpoofSourceIPs: spoofList,
	}
	if modeChoice == string(linktest.PresetAggressive) {
		runCfg.Preset = string(linktest.PresetAggressive)
	} else {
		runCfg.Mode = linktest.TestMode(modeChoice)
	}
	if m.testLinktestRunPatch != nil {
		m.testLinktestRunPatch(&runCfg)
	}

	rep, runErr := linktest.RunWithProgress(runCtx, runCfg, onUpdate)
	m.clearScreen()
	m.println()
	if runErr != nil {
		m.warn("Link test failed: " + runErr.Error())
		m.pause()
		return nil
	}

	m.println(linktest.RenderTable(rep))
	if rep.BestSettings != nil && rep.BestSettings.Carrier != "" {
		applyNow, cerr := m.promptConfirm(fmt.Sprintf("Pin & prioritize recommended carrier %q now?", rep.BestSettings.Carrier), true)
		if cerr == nil && applyNow {
			if _, pErr := m.client().SetPolicyPin(ctx, api.PolicyPinRequest{
				Carrier: rep.BestSettings.Carrier,
			}); pErr != nil {
				m.warn("Could not pin carrier: " + pErr.Error())
			} else {
				m.ok(fmt.Sprintf("Carrier %s applied as active preferred path.", rep.BestSettings.Carrier))
			}
		}
	}
	m.pause()
	return nil
}

func (m *Menu) serveInteractiveLinkTest(_ context.Context) error {
	portRaw, err := m.promptLine("Base Port", strconv.Itoa(linktest.DefaultBasePort))
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	port := linktest.DefaultBasePort
	if p := strings.TrimSpace(portRaw); p != "" {
		if v, convErr := strconv.Atoi(p); convErr == nil && v > 0 && v <= 65535 {
			port = v
		}
	}

	extraToks := m.pairedTokensForServe()
	srv, err := linktest.StartServer(linktest.ServerConfig{
		BindAddr:    "0.0.0.0",
		BasePort:    port,
		ExtraTokens: extraToks,
	})
	if err != nil {
		m.warn("Failed to start linktest server: " + err.Error())
		m.pause()
		return nil
	}
	defer srv.Close()

	m.println()
	m.ok(fmt.Sprintf("Probe server listening on :%d (TCP/QUIC), :%d (WSS), :%d (Asym)", srv.BasePort(), srv.WSSPort(), srv.AsymPort()))
	if ip := detectPublicHintIP(); ip != "" {
		m.println(fmt.Sprintf("  Bundle : RD-LT1|%s|%d|%s", ip, srv.BasePort(), srv.Token()))
	}
	m.println("  Token  : " + srv.Token())
	if !srv.AsymReady() && srv.AsymNote() != "" {
		m.warn("  Asymmetric L3 unavailable: " + srv.AsymNote())
	}
	m.println(fmt.Sprintf("  CLI    : raah-daro linktest run --host <KHAREJ_IP> --port %d --preset balance --token %s", srv.BasePort(), srv.Token()))
	m.println()
	_, _ = m.promptLine("Press Enter to stop probe server", "")
	return nil
}

func (m *Menu) pairedTokensForServe() []string {
	if m.opts.DataDir == "" || !store.Exists(m.opts.DataDir) {
		return nil
	}
	id, err := store.LoadIdentity(m.opts.DataDir)
	if err != nil || id == nil || id.Fingerprint == "" {
		return nil
	}
	ps, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range ps.ListPeers() {
		if p != nil && p.Fingerprint != "" {
			if tok := linktest.DerivePairedToken(id.Fingerprint, p.Fingerprint); tok != "" {
				out = append(out, tok)
			}
		}
	}
	return out
}

func (m *Menu) runInteractiveSpoofScan(ctx context.Context) error {
	defHost, pairedTok := m.detectDefaultPeerForLinktest()
	hostRaw, err := m.promptLine("Kharej IP / Host (or paste RD-LT1|...)", defHost)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	host := strings.TrimSpace(hostRaw)
	if host == "" {
		m.warn("Host cannot be empty.")
		m.pause()
		return nil
	}
	port := linktest.DefaultBasePort
	tokDefault := ""
	if pairedTok != "" {
		tokDefault = "AUTO"
	}
	token := ""
	if strings.HasPrefix(host, "RD-LT1|") {
		host, token, port = parseLinktestBundleOrFields(host, host, port)
	} else {
		tokRaw, tErr := m.promptLine("Token (LT1-... / RD-LT1|... / AUTO if paired)", tokDefault)
		if tErr != nil {
			if errors.Is(tErr, io.EOF) {
				return nil
			}
			return tErr
		}
		host, token, port = parseLinktestBundleOrFields(host, tokRaw, port)
		if strings.EqualFold(token, "AUTO") {
			token = pairedTok
		}
	}
	if token == "" {
		m.warn("Token cannot be empty (or pair with Kharej first for AUTO).")
		m.pause()
		return nil
	}
	candRaw, err := m.promptLine("Candidate Source IPs/CIDRs (empty = auto subnet/BCP38 probe)", "")
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var cands []string
	for _, c := range strings.Split(candRaw, ",") {
		if tr := strings.TrimSpace(c); tr != "" {
			cands = append(cands, tr)
		}
	}

	m.info(fmt.Sprintf("Scanning spoofed source IPv4 passability -> %s:%d (AsymPort=%d)...", host, port, port+2))
	sCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	rep, sErr := linktest.RunSpoofScan(sCtx, linktest.SpoofScanConfig{
		TargetHost: host,
		BasePort:   port,
		Token:      token,
		Candidates: cands,
		ProbesPer:  3,
	})
	if sErr != nil {
		m.warn("Spoof scan failed: " + sErr.Error())
		m.pause()
		return nil
	}
	m.println()
	m.ok(fmt.Sprintf("Spoof IP Scan completed in %dms (%d/%d passed)", rep.DurationMs, rep.PassedCount, rep.TotalTested))
	for _, r := range rep.Results {
		badge := m.t().err("DROP")
		if r.Passed {
			badge = m.t().ok("PASS")
		}
		m.printf("  %-16s %s (%d/%d) %s\n", r.IP, badge, r.Hits, r.Sent, r.Note)
	}
	if rep.RecommendedCSV != "" {
		m.println()
		m.println("  Usable --spoof-ips: " + rep.RecommendedCSV)
	}
	m.pause()
	return nil
}
