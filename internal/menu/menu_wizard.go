package menu

import (
	"context"
	"fmt"
	"os"

	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

// needsFirstRunGuidance returns true when node identity or paired peers are not yet configured.
func (m *Menu) needsFirstRunGuidance() bool {
	if _, err := store.LoadIdentity(m.opts.DataDir); err != nil {
		return true
	}
	ps, err := peer.NewStore(m.opts.DataDir)
	if err != nil {
		return true
	}
	return len(ps.ListPeers()) == 0
}

// runGuidedFirstRunWizard asks whether the operator is configuring a new node or managing an
// existing node, then presents only the steps relevant to that choice while keeping the full menu accessible.
func (m *Menu) runGuidedFirstRunWizard(ctx context.Context) bool {
	th := m.t()
	m.clearScreen()
	m.renderSubmenuHeader("W", "Guided First-Run Setup Wizard", m.formatRolePill(), []string{
		"Choose your scenario to see only the steps you need (full menu remains available anytime).",
	})

	defaultBranch := "new"
	if !m.needsFirstRunGuidance() {
		defaultBranch = "existing"
	}

	m.println()
	branch, err := m.promptChoice("Is this a new node or an existing node?", []MenuChoice{
		{Key: "new", Label: "New node — step-by-step setup (Identity -> Pair -> Endpoints -> Ports/Panel)", IsDefault: defaultBranch == "new"},
		{Key: "existing", Label: "Existing node — check health, adjust endpoints/ports, restore backup, or open panel", IsDefault: defaultBranch == "existing"},
		{Key: "menu", Label: "Skip wizard & return to Full Menu"},
	}, defaultBranch)
	if err != nil {
		return m.handleErr(err)
	}

	switch branch {
	case "menu", "":
		return false
	case "existing":
		return m.runExistingNodeGuidedFlow(ctx)
	}

	// -------------------------------------------------------------------------
	// New Node Path — Step 1/4: Node Identity & Role
	// -------------------------------------------------------------------------
	m.println()
	m.printf("  %s %s\n", th.title("[Step 1/4]"), th.accent("Node Identity & Role"))
	id, idErr := store.LoadIdentity(m.opts.DataDir)
	if idErr == nil && id != nil {
		m.ok(fmt.Sprintf("Identity already initialized (node_id=%s, role=%s).", shortHex(id.NodeID, 12), id.Role))
	} else {
		m.info("No node identity found yet. Choose primary (Iran) or secondary (Kharej).")
		doInit, err := m.promptConfirm("Initialize node Ed25519 identity now?", true)
		if err != nil {
			return m.handleErr(err)
		}
		if doInit {
			if m.actionInitIdentity() {
				return true
			}
			id, idErr = store.LoadIdentity(m.opts.DataDir)
		} else {
			m.warn("Skipped Step 1. You can initialize identity anytime from [1] Node Identity & Pairing.")
		}
	}

	// -------------------------------------------------------------------------
	// New Node Path — Step 2/4: Pair Iran & Kharej Servers
	// -------------------------------------------------------------------------
	m.println()
	m.printf("  %s %s\n", th.title("[Step 2/4]"), th.accent("Pair with Remote Server"))
	pairedCount := 0
	if ps, err := peer.NewStore(m.opts.DataDir); err == nil {
		pairedCount = len(ps.ListPeers())
	}
	if pairedCount > 0 {
		m.ok(fmt.Sprintf("%d paired peer(s) already registered.", pairedCount))
	} else if idErr != nil {
		m.warn("Skipping pairing until node identity is initialized in Step 1.")
	} else {
		defaultPair := "skip"
		if id != nil && id.Role == "secondary" {
			defaultPair = "listen"
			m.info("Recommended (Reverse mode): Kharej (secondary) generates a temporary pairing code, then connects OUT to Iran after pairing.")
		} else {
			defaultPair = "join"
			m.info("Recommended (Reverse mode): Iran (primary) enters Kharej's RD1-... pairing code, then LISTENS on clean separated ports (19443/19444/19445).")
		}
		pairChoice, err := m.promptChoice("Choose pairing action", []MenuChoice{
			{Key: "listen", Label: "Generate pairing code & listen (Kharej)", IsDefault: defaultPair == "listen"},
			{Key: "join", Label: "Enter RD1-... pairing code (Iran)", IsDefault: defaultPair == "join"},
			{Key: "skip", Label: "Skip pairing for now", IsDefault: defaultPair == "skip"},
		}, defaultPair)
		if err != nil {
			return m.handleErr(err)
		}
		switch pairChoice {
		case "listen":
			if m.actionPairListen(ctx) {
				return true
			}
		case "join":
			if m.actionPairJoin() {
				return true
			}
		default:
			m.info("Skipped Step 2. You can pair anytime from [1] Node Identity & Pairing.")
		}
	}

	// -------------------------------------------------------------------------
	// New Node Path — Step 3/4: Tunnel Endpoints & daemon.env
	// -------------------------------------------------------------------------
	m.println()
	m.printf("  %s %s\n", th.title("[Step 3/4]"), th.accent("Tunnel Endpoints & Service (daemon.env)"))
	if _, statErr := os.Stat(m.opts.EnvFile); statErr == nil {
		m.ok(fmt.Sprintf("Existing daemon environment detected at %s.", m.opts.EnvFile))
		reconf, err := m.promptConfirm("Reconfigure tunnel endpoints with the guided role-aware wizard now?", false)
		if err != nil {
			return m.handleErr(err)
		}
		if reconf && m.actionConfigureEndpoints() {
			return true
		}
	} else {
		doEp, err := m.promptConfirm("Configure tunnel endpoints now (recommended: Reverse mode)?", true)
		if err != nil {
			return m.handleErr(err)
		}
		if doEp && m.actionConfigureEndpoints() {
			return true
		}
	}

	// -------------------------------------------------------------------------
	// New Node Path — Step 4/4: Optional Port Mappings & Web Panel
	// -------------------------------------------------------------------------
	m.println()
	m.printf("  %s %s\n", th.title("[Step 4/4]"), th.accent("Port Mappings & Web Panel (Optional)"))
	nextStep, err := m.promptChoice("Optional next action", []MenuChoice{
		{Key: "map", Label: "Add a port forwarding rule now"},
		{Key: "panel", Label: "Run Web Panel quick HTTPS setup"},
		{Key: "done", Label: "Finish wizard & return to Main Menu"},
	}, "done")
	if err != nil {
		return m.handleErr(err)
	}
	switch nextStep {
	case "map":
		if m.actionAddMapping() {
			return true
		}
	case "panel":
		if m.actionQuickPanelExternalSetup() {
			return true
		}
	}

	m.println()
	m.ok("Guided setup finished! Use [3] Status & Diagnostics anytime to verify live tunnel health.")
	m.pause()
	return false
}

func (m *Menu) runExistingNodeGuidedFlow(ctx context.Context) bool {
	th := m.t()
	m.println()
	m.printf("  %s %s\n", th.title("[Existing Node]"), th.accent("Quick Operations"))
	action, err := m.promptChoice("Select what you want to do on this node", []MenuChoice{
		{Key: "status", Label: "Inspect live tunnel status & diagnostics (Doctor)"},
		{Key: "endpoints", Label: "Update tunnel endpoints (daemon.env)"},
		{Key: "map", Label: "Add a port forwarding rule"},
		{Key: "panel", Label: "Web Panel quick HTTPS setup"},
		{Key: "restore", Label: "Restore encrypted .rdbak node backup"},
		{Key: "done", Label: "Return to Full Menu", IsDefault: true},
	}, "done")
	if err != nil {
		return m.handleErr(err)
	}
	switch action {
	case "status":
		m.actionShowStatus(ctx)
		m.pause()
	case "endpoints":
		return m.actionConfigureEndpoints()
	case "map":
		return m.actionAddMapping()
	case "panel":
		return m.actionQuickPanelExternalSetup()
	case "restore":
		return m.actionBackupRestore()
	}
	return false
}
