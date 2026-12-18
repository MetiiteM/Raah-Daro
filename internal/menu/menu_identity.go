package menu

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/identity"
	"raah-daro/internal/pairing"
	"raah-daro/internal/peer"
	"raah-daro/internal/policy"
	"raah-daro/internal/store"
)

// =========================================================================
// 1. Setup, Node Identity & Pairing
// =========================================================================

func (m *Menu) menuIdentityAndPairing(ctx context.Context) bool {
	th := m.t()
	flash := ""
	for {
		nodeSummary := th.warn("not initialized")
		if store.Exists(m.opts.DataDir) {
			if id, iErr := store.LoadIdentity(m.opts.DataDir); iErr == nil {
				nodeSummary = id.NodeID
			}
		}
		peersCnt := 0
		if ps, pErr := peer.NewStore(m.opts.DataDir); pErr == nil {
			peersCnt = len(ps.ListPeers())
		}
		m.renderSubmenuHeader("1", "Node Identity & Pairing", m.formatRolePill(), []string{
			m.formatBoxTwoCol("Node ID", nodeSummary, "Peers", fmt.Sprintf("%d paired", peersCnt)),
		})
		m.renderMenuItem("1", "Initialize Node Identity", "primary (Iran) / secondary (Kharej)")
		m.renderMenuItem("2", "Generate Pairing Code", "start listener & issue RD1-...")
		m.renderMenuItem("3", "Join Peer with Code", "enter RD1-... code from peer")
		m.renderMenuItem("4", "Inspect Pairing Code", "decode address & expiry offline")
		m.renderMenuItem("5", "List Paired Peers", "view trusted Ed25519 peers")
		m.renderMenuItem("6", "Revoke Paired Peer", "disconnect & remove peer trust")
		m.renderMenuItem("7", "Generate Setup Link", "export one-line RD-SETUP1|... bundle")
		m.renderMenuItem("8", "Paste & Apply Setup Link", "import RD-SETUP1|... from peer")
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
			if m.actionInitIdentity() {
				return true
			}
			m.pause()
		case "2":
			if m.actionPairListen(ctx) {
				return true
			}
			m.pause()
		case "3":
			if m.actionPairJoin() {
				return true
			}
			m.pause()
		case "4":
			if m.actionPairDecode() {
				return true
			}
			m.pause()
		case "5":
			m.actionListPeers()
			m.pause()
		case "6":
			if m.actionRemovePeer(ctx) {
				return true
			}
			m.pause()
		case "7":
			if m.actionGenerateSetupLink(ctx) {
				return true
			}
			m.pause()
		case "8":
			if m.actionApplySetupLink() {
				return true
			}
			m.pause()
		default:
			flash = fmt.Sprintf("Invalid option %q. Choose 0-8.", ch)
		}
	}
}

func (m *Menu) actionInitIdentity() bool {
	m.renderActionBanner("Initialize Node Identity", "Ed25519 keys & pinned mTLS identity")
	roleChoices := []MenuChoice{
		{Key: "primary", Label: "primary — Iran ingress node (receives client traffic and forwards to remote)", IsDefault: true},
		{Key: "secondary", Label: "secondary — Kharej egress node (direct internet breakout and outbound endpoints)"},
	}
	role, err := m.promptChoice("Select Node Role", roleChoices, "primary")
	if err != nil {
		return true
	}

	force := false
	if store.Exists(m.opts.DataDir) {
		m.warn("Node identity already exists in " + m.opts.DataDir + ". Overwriting changes Ed25519 keys & requires re-pairing.")
		ok, cerr := m.promptConfirm("Overwrite existing identity?", false)
		if cerr != nil {
			return true
		}
		if !ok {
			m.info("Aborted. Existing identity preserved.")
			return false
		}
		force = true
	}

	id, iErr := identity.GenerateIdentity(role)
	if iErr != nil {
		m.errMsg("Failed to generate identity: " + iErr.Error())
		return false
	}
	if sErr := store.SaveIdentity(m.opts.DataDir, id, force); sErr != nil {
		m.errMsg("Failed to save identity: " + sErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.println()
	m.ok("Identity initialized cleanly:")
	m.printf("    Node ID:     %s (%s)\n", id.NodeID, id.Role)
	m.printf("    Fingerprint: %s\n", id.Fingerprint)
	return false
}

func (m *Menu) actionPairListen(ctx context.Context) bool {
	if !store.Exists(m.opts.DataDir) {
		m.errMsg("Node not initialized yet. Run option [1] first.")
		return false
	}
	id, err := store.LoadIdentity(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	peerStore, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	m.renderActionBanner("Generate Pairing Code", "host temporary mTLS pairing listener")
	bind, err := m.promptLine("Pairing bind address", "0.0.0.0:8443")
	if err != nil {
		return true
	}
	defaultPub := bind
	if ip := detectPublicHintIP(); ip != "" {
		if _, p, serr := net.SplitHostPort(bind); serr == nil && p != "" {
			defaultPub = net.JoinHostPort(ip, p)
		}
	}
	pub, err := m.promptLine("Public IP:Port reachable by remote peer", defaultPub)
	if err != nil {
		return true
	}
	ttlStr, err := m.promptLine("Code lifetime (e.g. 5m, 10m)", "10m")
	if err != nil {
		return true
	}
	ttl, pErr := time.ParseDuration(ttlStr)
	if pErr != nil || ttl <= 0 {
		m.errMsg("Invalid duration.")
		return false
	}

	mgr := pairing.NewManager()
	code, encoded, err := pairing.GeneratePairingCode(id.Fingerprint, pub, ttl)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	mgr.Register(code, encoded)

	srv, err := pairing.NewServer(id, mgr, peerStore, bind)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	if err := srv.Start(); err != nil {
		m.errMsg("Failed to bind pairing port: " + err.Error())
		return false
	}
	defer srv.Close()

	m.println()
	m.ok("Pairing listener active on " + srv.Addr().String())
	m.println()
	m.renderCommandBlock("Run on the remote peer node:", []string{
		fmt.Sprintf("raah-daro pair join --dir %s %s", m.opts.DataDir, pairing.JoinLink(encoded)),
	})
	m.println()
	m.info("Waiting up to " + ttl.String() + " for peer connection...")

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.warn("Pairing listener stopped.")
			return false
		case <-ticker.C:
			if mgr.Count() == 0 {
				syncDataDirOwner(m.opts.DataDir)
				m.ok("SUCCESS: Peer paired and pinned!")
				peers := peerStore.ListPeers()
				if len(peers) > 0 {
					latest := peers[len(peers)-1]
					m.printf("    Peer: %s (%s)  FP: %s\n", latest.NodeID, latest.Role, latest.Fingerprint)
				}
				return false
			}
			if code.IsExpired(time.Now().UTC()) {
				m.warn("Pairing code expired without connection.")
				return false
			}
		}
	}
}

func (m *Menu) actionPairJoin() bool {
	if !store.Exists(m.opts.DataDir) {
		m.errMsg("Node not initialized yet. Run option [1] first.")
		return false
	}
	id, err := store.LoadIdentity(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	peerStore, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}

	m.renderActionBanner("Join Peer with Pairing Code", "mutual mTLS certificate exchange")
	rawCode, err := m.promptLine("Enter rd-join:// or RD1 code", "")
	if err != nil {
		return true
	}
	if strings.TrimSpace(rawCode) == "" {
		m.info("Cancelled.")
		return false
	}
	m.info("Connecting and verifying TLS exporter proof...")
	paired, pErr := pairing.JoinPairing(id, rawCode, peerStore, 15*time.Second)
	if pErr != nil {
		m.errMsg("Pairing failed: " + pErr.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("SUCCESS: Paired with peer!")
	m.printf("    Peer ID:     %s (%s)\n", paired.NodeID, paired.Role)
	m.printf("    Fingerprint: %s\n", paired.Fingerprint)
	return false
}

func (m *Menu) actionPairDecode() bool {
	m.renderActionBanner("Inspect Pairing Code", "offline decode without connecting")
	rawCode, err := m.promptLine("Enter rd-join:// or RD1 code", "")
	if err != nil {
		return true
	}
	if rawCode == "" {
		return false
	}
	c, derr := pairing.Decode(rawCode)
	if derr != nil {
		m.errMsg(derr.Error())
		return false
	}
	m.println()
	m.printf("    Address:     %s\n", c.Address)
	m.printf("    Fingerprint: %s\n", c.IssuerFingerprint)
	m.printf("    Expires At:  %s (expired=%v)\n", c.ExpiresAt.Format(time.RFC3339), c.IsExpired(time.Now().UTC()))
	return false
}

func (m *Menu) actionListPeers() {
	ps, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return
	}
	peers := ps.ListPeers()
	if len(peers) == 0 {
		m.info("No paired peers stored yet.")
		return
	}
	th := m.t()
	m.renderActionBanner(fmt.Sprintf("Paired Peers (%d)", len(peers)), "Ed25519 trusted nodes")
	var rows [][]string
	for i, p := range peers {
		fp := p.Fingerprint
		if len(fp) > 18 {
			fp = fp[:14] + "…"
		}
		rows = append(rows, []string{
			th.accent(fmt.Sprintf("[%d]", i+1)),
			p.NodeID,
			p.Role,
			orDash(p.LastAddress),
			th.muted(fp),
			m.statusPill(p.Status),
		})
	}
	m.renderTable([]string{"#", "Node ID", "Role", "Address", "Fingerprint", "Status"}, []int{3, 14, 9, 17, 13, 10}, rows)
}

func (m *Menu) actionRemovePeer(ctx context.Context) bool {
	ps, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		m.errMsg(err.Error())
		return false
	}
	peers := ps.ListPeers()
	if len(peers) == 0 {
		m.info("No paired peers to revoke.")
		return false
	}
	m.actionListPeers()
	m.println()

	peerChoices := make([]MenuChoice, 0, len(peers)+1)
	for i, p := range peers {
		label := fmt.Sprintf("[%s] %s (%s, %s)", p.NodeID, orDash(p.LastAddress), p.Role, p.Status)
		peerChoices = append(peerChoices, MenuChoice{
			Key:       p.NodeID,
			Label:     label,
			IsDefault: (i == 0),
		})
	}
	peerChoices = append(peerChoices, MenuChoice{Key: "cancel", Label: "Cancel and return"})
	target, err := m.promptChoice("Select peer to revoke and remove", peerChoices, "")
	if err != nil || target == "" || target == "cancel" {
		m.info("Aborted.")
		return false
	}

	ok, cerr := m.promptConfirm("Revoke peer "+target+" and close active sessions?", false)
	if cerr != nil {
		return true
	}
	if !ok {
		m.info("Aborted.")
		return false
	}

	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	rmResp, rErr := m.client().RemovePeer(qCtx, target)
	cancel()
	if rErr == nil {
		syncDataDirOwner(m.opts.DataDir)
		m.ok(fmt.Sprintf("Peer %s revoked (%d active session(s) closed).", target, rmResp.DisconnectedSessions))
		return false
	}
	if !errors.Is(rErr, api.ErrDaemonNotRunning) {
		m.errMsg(rErr.Error())
		return false
	}
	if err := ps.RemovePeer(target); err != nil {
		m.errMsg(err.Error())
		return false
	}
	syncDataDirOwner(m.opts.DataDir)
	m.ok("Peer " + target + " removed (offline store).")
	return false
}

func (m *Menu) actionGenerateSetupLink(ctx context.Context) bool {
	m.renderActionBanner("Generate One-Line Setup Link", "RD-SETUP1|... bundle")
	defEp := "0.0.0.0:19443"
	if ip := detectPublicHintIP(); ip != "" {
		defEp = ip + ":19443"
	}
	epRaw, err := m.promptLine("Endpoints (comma-separated)", defEp)
	if err != nil {
		return true
	}
	defCDN := ""
	if pStore, pErr := policy.NewStore(m.opts.DataDir, ""); pErr == nil {
		defCDN = strings.Join(pStore.Current().Fallback.BackupEndpoints, ",")
	}
	cdnRaw, err := m.promptLine("Backup CDN wss-tls endpoints (optional)", defCDN)
	if err != nil {
		return true
	}
	sni, err := m.promptLine("SNI camouflage (optional)", "")
	if err != nil {
		return true
	}
	pairCode, err := m.promptLine("Optional active RD1-... pairing code", "")
	if err != nil {
		return true
	}

	var eps, cdns []string
	for _, s := range strings.Split(epRaw, ",") {
		if t := strings.TrimSpace(s); t != "" {
			eps = append(eps, t)
		}
	}
	for _, s := range strings.Split(cdnRaw, ",") {
		if t := strings.TrimSpace(s); t != "" {
			cdns = append(cdns, t)
		}
	}
	link, encErr := pairing.EncodeSetupLink(pairing.SetupBundle{
		PairCode:  strings.TrimSpace(pairCode),
		Endpoints: eps,
		BackupCDN: cdns,
		SNI:       strings.TrimSpace(sni),
	})
	if encErr != nil {
		m.errMsg(encErr.Error())
		return false
	}
	m.println()
	m.ok("Copy Setup Link:")
	m.println("  " + link)
	return false
}

func (m *Menu) actionApplySetupLink() bool {
	m.renderActionBanner("Paste & Apply Setup Link", "RD-SETUP1|... importer")
	raw, err := m.promptLine("Paste RD-SETUP1|... link", "")
	if err != nil {
		return true
	}
	b, decErr := pairing.DecodeSetupLink(raw)
	if decErr != nil {
		m.errMsg(decErr.Error())
		return false
	}
	m.println()
	m.printf("  Endpoints:  %s\n", orDash(strings.Join(b.Endpoints, ", ")))
	m.printf("  Backup CDN: %s\n", orDash(strings.Join(b.BackupCDN, ", ")))
	m.printf("  SNI:        %s\n", orDash(b.SNI))
	m.printf("  Pair Code:  %v\n", b.PairCode != "")

	if len(b.BackupCDN) > 0 {
		if pStore, pErr := policy.NewStore(m.opts.DataDir, ""); pErr == nil {
			fb := pStore.Current().Fallback
			fb.Enabled = true
			fb.BackupEndpoints = b.BackupCDN
			if _, sErr := pStore.SetFallback(fb, "tui-setup-link"); sErr == nil {
				syncDataDirOwner(m.opts.DataDir)
				m.ok("Saved CDN backup endpoints to policy.")
			}
		}
	}
	if b.PairCode != "" && store.Exists(m.opts.DataDir) {
		ok, cerr := m.promptConfirm("Join paired peer using included pairing code?", true)
		if cerr != nil {
			return true
		}
		if ok {
			if id, idErr := store.LoadIdentity(m.opts.DataDir); idErr == nil {
				if ps, psErr := peer.NewStore(m.opts.DataDir); psErr == nil {
					if p, jErr := pairing.JoinPairing(id, b.PairCode, ps, 15*time.Second); jErr != nil {
						m.warn("Pairing skipped/failed: " + jErr.Error())
					} else if p != nil {
						syncDataDirOwner(m.opts.DataDir)
						m.ok("Paired with " + p.NodeID)
					}
				}
			}
		}
	}
	return false
}
