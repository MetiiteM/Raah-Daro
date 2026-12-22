package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"raah-daro/internal/backup"
	"raah-daro/internal/forwarder"
	"raah-daro/internal/integration"
	"raah-daro/internal/menu"
	"raah-daro/internal/nginx"
	"raah-daro/internal/update"
)

type integrationSourceArgs struct {
	xrayConfigs stringListFlag
	fromFiles   stringListFlag
	xuiURL      string
	xuiUser     string
	xuiPass     string
	xui2FA      string
	xuiInsecure bool
	timeout     time.Duration
}

func registerIntegrationSourceFlags(fs *flag.FlagSet, cfg *integrationSourceArgs, allowFromFiles bool) {
	fs.Var(&cfg.xrayConfigs, "xray-config", "Read-only path to Xray JSON config file or confdir (repeatable)")
	if allowFromFiles {
		fs.Var(&cfg.fromFiles, "from-discovery", "Path to saved discovery JSON report exported by 'integrate discover' (repeatable)")
	}
	fs.StringVar(&cfg.xuiURL, "xui-url", "", "Read-only 3x-ui panel URL (e.g. http://127.0.0.1:2053 or https://127.0.0.1:2053/basepath)")
	fs.StringVar(&cfg.xuiUser, "xui-user", "", "3x-ui username (or set RAAH_DARO_XUI_USER env var)")
	fs.StringVar(&cfg.xuiPass, "xui-pass", "", "3x-ui password (or set RAAH_DARO_XUI_PASS env var)")
	fs.StringVar(&cfg.xui2FA, "xui-2fa", "", "Optional 3x-ui 2FA TOTP code (or set RAAH_DARO_XUI_2FA env var)")
	fs.BoolVar(&cfg.xuiInsecure, "xui-insecure-tls", false, "Allow self-signed TLS certificates when connecting to 3x-ui HTTPS")
	fs.DurationVar(&cfg.timeout, "timeout", 10*time.Second, "Timeout for 3x-ui REST API discovery requests")
}

func gatherIntegrationReports(cfg integrationSourceArgs) ([]*integration.DiscoveryReport, error) {
	if len(cfg.xrayConfigs) == 0 && len(cfg.fromFiles) == 0 && strings.TrimSpace(cfg.xuiURL) == "" {
		return nil, errors.New("at least one read-only discovery source is required (--xray-config, --xui-url, or --from-discovery)")
	}

	var reports []*integration.DiscoveryReport
	for _, p := range cfg.xrayConfigs {
		rep, err := integration.DiscoverXrayConfig(p)
		if err != nil {
			return nil, err
		}
		reports = append(reports, rep)
	}
	for _, fp := range cfg.fromFiles {
		rep, err := integration.LoadDiscoveryFile(fp)
		if err != nil {
			return nil, err
		}
		reports = append(reports, rep)
	}
	if strings.TrimSpace(cfg.xuiURL) != "" {
		user := strings.TrimSpace(cfg.xuiUser)
		if user == "" {
			user = strings.TrimSpace(os.Getenv(integration.EnvXUIUser))
		}
		pass := cfg.xuiPass
		if pass == "" {
			pass = os.Getenv(integration.EnvXUIPass)
		}
		twoFA := strings.TrimSpace(cfg.xui2FA)
		if twoFA == "" {
			twoFA = strings.TrimSpace(os.Getenv(integration.EnvXUI2FA))
		}
		client, err := integration.NewXUIClient(integration.XUIConfig{
			BaseURL:            cfg.xuiURL,
			Username:           user,
			Password:           pass,
			TwoFactorCode:      twoFA,
			InsecureSkipVerify: cfg.xuiInsecure,
			Timeout:            cfg.timeout,
		})
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
		rep, err := client.Discover(ctx)
		cancel()
		if err != nil {
			return nil, err
		}
		reports = append(reports, rep)
	}
	return reports, nil
}

func runIntegrate(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro integrate <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Read-only integration with Xray & 3x-ui (never touches x-ui.db or Xray configs):")
		fmt.Println("  discover    Read-only inspect Xray JSON config(s) or 3x-ui REST API inbounds")
		fmt.Println("  plan        Generate Port Mapping & PROXY v2 plan without modifying files")
		fmt.Println("  apply       Apply planned rules into mappings.json (creates 0600 .bak backup)")
		os.Exit(2)
	}

	switch args[0] {
	case "discover":
		runIntegrateDiscover(args[1:])
	case "plan":
		runIntegratePlan(args[1:])
	case "apply":
		runIntegrateApply(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown integrate subcommand %q (expected discover|plan|apply)\n", args[0])
		os.Exit(2)
	}
}

func runIntegrateDiscover(args []string) {
	fs := flag.NewFlagSet("integrate discover", flag.ExitOnError)
	var src integrationSourceArgs
	registerIntegrationSourceFlags(fs, &src, false)
	asJSON := fs.Bool("json", false, "Output discovery snapshot in JSON format (safe for 'integrate plan --from-discovery')")

	_ = fs.Parse(args)

	reports, err := gatherIntegrationReports(src)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	var combined *integration.DiscoveryReport
	if len(reports) == 1 {
		combined = reports[0]
	} else {
		var sources []string
		var refs []string
		combined = &integration.DiscoveryReport{
			Version:    integration.IntegrationFormatVersion,
			ObservedAt: time.Now().UTC(),
			Inbounds:   []integration.DiscoveredInbound{},
		}
		for _, r := range reports {
			if r.Source != "" {
				sources = append(sources, r.Source)
			}
			if r.SourceRef != "" {
				refs = append(refs, r.SourceRef)
			}
			combined.Inbounds = append(combined.Inbounds, r.Inbounds...)
			combined.Warnings = append(combined.Warnings, r.Warnings...)
		}
		combined.Source = strings.Join(sources, "+")
		combined.SourceRef = strings.Join(refs, ", ")
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(combined)
		return
	}

	fmt.Printf("Read-Only Inbound Discovery (%s) — Observed: %s\n", combined.Source, combined.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
	if combined.SourceRef != "" {
		fmt.Printf("  Source: %s\n\n", combined.SourceRef)
	}
	if len(combined.Inbounds) == 0 {
		fmt.Println("No inbounds found.")
		return
	}
	for _, in := range combined.Inbounds {
		flags := []string{strings.Join(in.TransportProtos, ",")}
		if !in.Enabled {
			flags = append(flags, "DISABLED")
		}
		if in.Internal {
			flags = append(flags, "INTERNAL_API")
		}
		if in.AcceptProxyProtocol {
			flags = append(flags, "acceptProxyProtocol=true")
		}
		listen := in.Listen
		if listen == "" {
			listen = "*"
		}
		fmt.Printf("  - %-24s | proto=%-12s net=%-8s sec=%-7s listen=%s:%s [%s]\n",
			in.DisplayName(), in.AppProtocol, in.Network, in.Security, listen, in.PortSpec, strings.Join(flags, " | "))
		for _, w := range in.Warnings {
			fmt.Printf("      ! warning: %s\n", w)
		}
	}
}

func buildPlanFromFlags(src integrationSourceArgs, dataDir, listenHost, targetHost string, portOffset int, proxyMode string, includeDisabled, includeInternal bool) (*integration.MappingPlan, error) {
	reports, err := gatherIntegrationReports(src)
	if err != nil {
		return nil, err
	}

	var existingRules []*forwarder.MappingRule
	if strings.TrimSpace(dataDir) != "" {
		ms, merr := forwarder.NewMapStore(dataDir)
		if merr != nil {
			return nil, fmt.Errorf("failed to read existing mappings in %s: %w", dataDir, merr)
		}
		existingRules = ms.ListRules()
	}

	return integration.BuildMappingPlan(reports, integration.PlanOptions{
		ListenHost:      listenHost,
		TargetHost:      targetHost,
		PortOffset:      portOffset,
		ProxyMode:       proxyMode,
		IncludeDisabled: includeDisabled,
		IncludeInternal: includeInternal,
		ExistingRules:   existingRules,
	})
}

func runIntegratePlan(args []string) {
	fs := flag.NewFlagSet("integrate plan", flag.ExitOnError)
	var src integrationSourceArgs
	registerIntegrationSourceFlags(fs, &src, true)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory containing existing mappings.json (read-only comparison)")
	listenHost := fs.String("listen-host", "", "Override ingress listen IP/host (default: 0.0.0.0 or [::] matching inbound)")
	targetHost := fs.String("target-host", "", "Override peer egress target IP/host (default: 127.0.0.1 or ::1)")
	portOffset := fs.Int("port-offset", 0, "Optional integer offset added to ingress listen port while keeping target port unchanged")
	proxyMode := fs.String("proxy-protocol", integration.ProxyModeAuto, "PROXY protocol v2 mode for TCP rules: auto, v2, or none")
	includeDisabled := fs.Bool("include-disabled", false, "Include disabled 3x-ui inbounds in generated mapping plan")
	includeInternal := fs.Bool("include-internal", false, "Include internal API/control inbounds (unsafe on public ports)")
	emitCommands := fs.Bool("emit-commands", false, "Print explicit 'raah-daro map add' CLI commands for planned additions")
	asJSON := fs.Bool("json", false, "Output mapping plan in JSON format")

	_ = fs.Parse(args)

	plan, err := buildPlanFromFlags(src, *dataDir, *listenHost, *targetHost, *portOffset, *proxyMode, *includeDisabled, *includeInternal)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"plan":     plan,
			"commands": integration.RenderMapAddCommands(plan, *dataDir),
		})
		return
	}

	printMappingPlanHuman(plan)
	if *emitCommands {
		cmds := integration.RenderMapAddCommands(plan, *dataDir)
		if len(cmds) > 0 {
			fmt.Println("\nCopy-pasteable CLI commands (existing Xray/3x-ui files remain untouched):")
			for _, cmd := range cmds {
				fmt.Println("  " + cmd)
			}
		}
	}
}

func runIntegrateApply(args []string) {
	fs := flag.NewFlagSet("integrate apply", flag.ExitOnError)
	var src integrationSourceArgs
	registerIntegrationSourceFlags(fs, &src, true)
	dataDir := fs.String("dir", defaultDataDir(), "Node directory where mappings.json will be updated cleanly (0600 + .bak)")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix socket to check if daemon reload notice is needed")
	listenHost := fs.String("listen-host", "", "Override ingress listen IP/host")
	targetHost := fs.String("target-host", "", "Override peer egress target IP/host")
	portOffset := fs.Int("port-offset", 0, "Optional integer offset added to ingress listen port")
	proxyMode := fs.String("proxy-protocol", integration.ProxyModeAuto, "PROXY protocol v2 mode for TCP rules: auto, v2, or none")
	includeDisabled := fs.Bool("include-disabled", false, "Include disabled 3x-ui inbounds")
	includeInternal := fs.Bool("include-internal", false, "Include internal API/control inbounds")
	dryRun := fs.Bool("dry-run", false, "Preview exact changes without writing mappings.json")
	skipConflicts := fs.Bool("skip-conflicts", false, "Skip conflicting ports instead of aborting apply")
	asJSON := fs.Bool("json", false, "Output apply result in JSON format (requires --yes unless --dry-run)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)

	plan, err := buildPlanFromFlags(src, *dataDir, *listenHost, *targetHost, *portOffset, *proxyMode, *includeDisabled, *includeInternal)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if plan.Summary.ConflictCount > 0 && !*skipConflicts {
		if !*asJSON {
			printMappingPlanHuman(plan)
			fmt.Println()
		}
		exitWithError(*asJSON, 1, fmt.Sprintf("refusing to apply plan with %d conflict(s); inspect conflicts above or pass --skip-conflicts", plan.Summary.ConflictCount))
	}

	if !*dryRun && plan.Summary.AddCount > 0 {
		if !*asJSON {
			printMappingPlanHuman(plan)
			fmt.Println()
		}
		if !confirmDestructive(
			fmt.Sprintf("Apply %d new port mapping(s) into %s (existing mappings.json will be backed up to .bak 0600; Xray/3x-ui files remain untouched)?",
				plan.Summary.AddCount, filepath.Join(*dataDir, forwarder.MappingsFileName)),
			skipConfirm,
			*asJSON,
		) {
			fmt.Println("Aborted. No files modified.")
			os.Exit(1)
		}
	}

	res, err := integration.ApplyPlan(plan, integration.ApplyOptions{
		DataDir:       *dataDir,
		SocketPath:    *sockPath,
		DryRun:        *dryRun,
		SkipConflicts: *skipConflicts,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"result": res,
			"plan":   plan,
		})
		return
	}

	if *dryRun {
		printMappingPlanHuman(plan)
		fmt.Println("\n[Dry Run] Zero files modified.")
		return
	}

	fmt.Printf("Integration apply complete (%d rule(s) added to %s).\n", len(res.Added), res.MappingsFile)
	if res.BackupCreated {
		fmt.Printf("  Pre-apply backup: %s (0600)\n", res.BackupFile)
	}
	fmt.Println("  Note: Xray configs and 3x-ui databases were NOT modified.")
	if res.DaemonRestartNeeded && len(res.Added) > 0 {
		fmt.Println("  Action needed: Running daemon detected; restart the Raah-Daro daemon service to bind the newly added listeners.")
	}
}

func printMappingPlanHuman(plan *integration.MappingPlan) {
	fmt.Printf("Raah-Daro Port Mapping Plan (proxy_mode=%s, inbounds=%d)\n", plan.ProxyMode, plan.Summary.TotalInbounds)
	fmt.Printf("  Summary: add=%d  already_mapped=%d  conflicts=%d  skipped=%d  warnings=%d\n\n",
		plan.Summary.AddCount, plan.Summary.AlreadyMappedCount, plan.Summary.ConflictCount, plan.Summary.SkippedCount, plan.Summary.WarningCount)

	for _, e := range plan.Entries {
		tag := strings.ToUpper(e.Action)
		if e.Rule.ListenAddr == "" {
			fmt.Printf("  [%-14s] %s (%s) — %s\n", tag, e.InboundRef, e.AppProtocol, e.Reason)
		} else {
			pp := ""
			if e.Rule.ProxyProtocol != "" {
				pp = " proxy=" + e.Rule.ProxyProtocol
			}
			fmt.Printf("  [%-14s] %-22s | (%s%s) %s ---> %s | %s\n",
				tag, e.InboundRef, e.Rule.Protocol, pp, e.Rule.ListenAddr, e.Rule.TargetAddr, e.Reason)
		}
		for _, w := range e.Warnings {
			fmt.Printf("      ! warning: %s\n", w)
		}
		if e.XrayProxyHint != "" && (e.Action == integration.ActionAdd || e.Action == integration.ActionAlreadyMapped) {
			fmt.Printf("      * optional Xray PROXY v2 snippet (manual): %s\n", e.XrayProxyHint)
		}
	}
}

func resolveBackupPassphrase(flagPass string) string {
	if flagPass != "" {
		return flagPass
	}
	return os.Getenv(backup.EnvBackupPassphrase)
}

func runBackup(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro backup <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Subcommands:")
		fmt.Println("  create    Archive critical node identity, peers, mappings, policy, and bot state (0600)")
		fmt.Println("  inspect   Verify archive integrity/decryption and list contained files")
		fmt.Println("  restore   Verify archive, save pre-restore snapshot, and atomically restore node state")
		os.Exit(2)
	}

	switch args[0] {
	case "create":
		runBackupCreate(args[1:])
	case "inspect":
		runBackupInspect(args[1:])
	case "restore":
		runBackupRestore(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown backup subcommand %q (expected create|inspect|restore)\n", args[0])
		os.Exit(2)
	}
}

func runBackupCreate(args []string) {
	fs := flag.NewFlagSet("backup create", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Node configuration directory to archive")
	outPath := fs.String("out", "", "Output archive file path [Required]")
	passphrase := fs.String("passphrase", "", "Optional AES-256-GCM passphrase (or set RAAH_DARO_BACKUP_PASSPHRASE)")
	allowPartial := fs.Bool("allow-partial", false, "Allow backing up a directory without complete node identity")
	force := fs.Bool("force", false, "Overwrite existing output archive if present")
	asJSON := fs.Bool("json", false, "Output backup summary in JSON format")

	_ = fs.Parse(args)

	if strings.TrimSpace(*outPath) == "" {
		exitWithError(*asJSON, 2, "--out flag is required (e.g. --out ./node-backup.rdbak)")
	}

	pass := resolveBackupPassphrase(*passphrase)
	sum, err := backup.Create(backup.CreateOptions{
		DataDir:      *dataDir,
		OutputPath:   *outPath,
		Passphrase:   pass,
		AllowPartial: *allowPartial,
		Force:        *force,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(sum)
		return
	}

	encLabel := "plain tar.gz (pass RAAH_DARO_BACKUP_PASSPHRASE to encrypt)"
	if sum.Encrypted {
		encLabel = "AES-256-GCM (PBKDF2-HMAC-SHA256 encrypted)"
	}
	fmt.Println("Node backup archive created successfully (mode 0600).")
	fmt.Printf("  Output:     %s (%d bytes)\n", sum.OutputPath, sum.ArchiveLen)
	fmt.Printf("  SHA-256:    %s\n", sum.ArchiveSHA)
	fmt.Printf("  Protection: %s\n", encLabel)
	fmt.Printf("  Node:       %s (%s)\n", sum.NodeID, sum.Role)
	fmt.Printf("  Files:      %d archived\n", len(sum.Files))
}

func runBackupInspect(args []string) {
	fs := flag.NewFlagSet("backup inspect", flag.ExitOnError)
	archPath := fs.String("in", "", "Backup archive path to inspect [Required]")
	passphrase := fs.String("passphrase", "", "Decryption passphrase if encrypted (or set RAAH_DARO_BACKUP_PASSPHRASE)")
	asJSON := fs.Bool("json", false, "Output verified archive manifest in JSON format")

	_ = fs.Parse(args)

	if strings.TrimSpace(*archPath) == "" {
		exitWithError(*asJSON, 2, "--in flag is required")
	}

	pass := resolveBackupPassphrase(*passphrase)
	man, encrypted, err := backup.Inspect(*archPath, pass)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"verified":  true,
			"encrypted": encrypted,
			"manifest":  man,
		})
		return
	}

	fmt.Printf("Backup Archive Verified (%s):\n", *archPath)
	fmt.Printf("  Encrypted:  %v\n", encrypted)
	fmt.Printf("  Node:       %s (%s)\n", man.NodeID, man.Role)
	fmt.Printf("  Created At: %s\n", man.CreatedAt.Format("2006-01-02 15:04:05 UTC"))
	fmt.Printf("  Files (%d):\n", len(man.Files))
	for _, f := range man.Files {
		fmt.Printf("    - %-24s | mode=%04o | size=%d | sha256=%s...\n", f.Name, f.Mode, f.Size, f.SHA256[:16])
	}
}

func runBackupRestore(args []string) {
	fs := flag.NewFlagSet("backup restore", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Destination node configuration directory")
	archPath := fs.String("in", "", "Backup archive path to restore from [Required]")
	passphrase := fs.String("passphrase", "", "Decryption passphrase if encrypted (or set RAAH_DARO_BACKUP_PASSPHRASE)")
	dryRun := fs.Bool("dry-run", false, "Verify archive and preview restore without modifying disk")
	force := fs.Bool("force", false, "Allow restoring even if daemon Unix socket responds")
	asJSON := fs.Bool("json", false, "Output restore result in JSON format (requires --yes unless --dry-run)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)

	if strings.TrimSpace(*archPath) == "" {
		exitWithError(*asJSON, 2, "--in flag is required")
	}

	pass := resolveBackupPassphrase(*passphrase)
	if *dryRun {
		res, err := backup.Restore(backup.RestoreOptions{
			DataDir:     *dataDir,
			ArchivePath: *archPath,
			Passphrase:  pass,
			DryRun:      true,
		})
		if err != nil {
			exitWithError(*asJSON, 1, err.Error())
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(res)
			return
		}
		fmt.Printf("[Dry Run] Verified %s -> would restore %d files to %s.\n", *archPath, len(res.RestoredFiles), *dataDir)
		return
	}

	if !confirmDestructive(
		fmt.Sprintf("Restore node state from %s into %s (existing files will be saved in pre-restore snapshot)?", *archPath, *dataDir),
		skipConfirm,
		*asJSON,
	) {
		fmt.Println("Aborted. No files modified.")
		os.Exit(1)
	}

	res, err := backup.Restore(backup.RestoreOptions{
		DataDir:     *dataDir,
		ArchivePath: *archPath,
		Passphrase:  pass,
		Force:       *force,
		DryRun:      false,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	fmt.Printf("Node state restored successfully into %s (%d files).\n", res.DataDir, len(res.RestoredFiles))
	if res.PreRestoreBackup != "" {
		fmt.Printf("  Pre-restore snapshot saved: %s (0600)\n", res.PreRestoreBackup)
	}
}

func runUpdate(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro update <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Subcommands:")
		fmt.Println("  keygen    Generate Ed25519 release signing keypair (0600 private, 0644 public)")
		fmt.Println("  sign      Sign compiled raah-daro binary and emit SHA-256 + Ed25519 release manifest")
		fmt.Println("  verify    Verify candidate binary against Ed25519 release manifest and pinned key")
		fmt.Println("  apply     Verify, back up, swap binary atomically, run health checks & auto-rollback on failure")
		fmt.Println("  rollback  Manually revert target binary to saved .bak copy")
		fmt.Println("  bundle    Build self-contained air-gapped offline installer bundle (.tar.gz + .sha256)")
		os.Exit(2)
	}

	switch args[0] {
	case "keygen":
		runUpdateKeygen(args[1:])
	case "sign":
		runUpdateSign(args[1:])
	case "verify":
		runUpdateVerify(args[1:])
	case "apply":
		runUpdateApply(args[1:])
	case "rollback":
		runUpdateRollback(args[1:])
	case "bundle":
		runUpdateBundle(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown update subcommand %q\n", args[0])
		os.Exit(2)
	}
}

func runUpdateKeygen(args []string) {
	fs := flag.NewFlagSet("update keygen", flag.ExitOnError)
	keyOut := fs.String("key-out", "", "Output path for Ed25519 private signing key [Required]")
	pubOut := fs.String("pub-out", "", "Output path for Ed25519 public verification key (default: <key-out>.pub)")
	force := fs.Bool("force", false, "Overwrite existing key files")
	asJSON := fs.Bool("json", false, "Output key metadata in JSON format")

	_ = fs.Parse(args)
	if strings.TrimSpace(*keyOut) == "" {
		exitWithError(*asJSON, 2, "--key-out flag is required")
	}
	pub := strings.TrimSpace(*pubOut)
	if pub == "" {
		pub = *keyOut + ".pub"
	}

	info, err := update.GenerateSigningKeyPair(update.KeygenOptions{
		PrivateKeyPath: *keyOut,
		PublicKeyPath:  pub,
		Force:          *force,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(info)
		return
	}

	fmt.Println("Ed25519 release signing keypair generated:")
	fmt.Printf("  Key ID:       %s\n", info.KeyID)
	fmt.Printf("  Fingerprint:  %s\n", info.Fingerprint)
	fmt.Printf("  Private Key:  %s (0600 — keep offline/secure)\n", info.PrivateKeyPath)
	fmt.Printf("  Public Key:   %s (0644 — distribute with nodes)\n", info.PublicKeyPath)
}

func runUpdateSign(args []string) {
	fs := flag.NewFlagSet("update sign", flag.ExitOnError)
	binPath := fs.String("bin", "", "Compiled binary path to sign [Required]")
	keyPath := fs.String("key", "", "Ed25519 private signing key path [Required]")
	outPath := fs.String("out", "", "Manifest output path (default: <bin>.manifest.json)")
	ver := fs.String("version", Version, "Release version label")
	commit := fs.String("commit", Commit, "Release commit hash")
	targetOS := fs.String("os", runtime.GOOS, "Target OS")
	targetArch := fs.String("arch", runtime.GOARCH, "Target CPU architecture")
	asJSON := fs.Bool("json", false, "Output signed manifest in JSON format")

	_ = fs.Parse(args)
	if strings.TrimSpace(*binPath) == "" || strings.TrimSpace(*keyPath) == "" {
		exitWithError(*asJSON, 2, "--bin and --key flags are required")
	}
	out := strings.TrimSpace(*outPath)
	if out == "" {
		out = *binPath + ".manifest.json"
	}

	man, err := update.SignArtifact(update.SignOptions{
		BinaryPath:     *binPath,
		PrivateKeyPath: *keyPath,
		OutputPath:     out,
		Version:        *ver,
		Commit:         *commit,
		OS:             *targetOS,
		Arch:           *targetArch,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(man)
		return
	}

	fmt.Println("Release binary signed successfully:")
	fmt.Printf("  Binary:       %s (%d bytes)\n", *binPath, man.ArtifactSize)
	fmt.Printf("  Version:      %s (%s/%s)\n", man.Version, man.OS, man.Arch)
	fmt.Printf("  SHA-256:      %s\n", man.ArtifactSHA256)
	fmt.Printf("  Signer FP:    %s\n", man.SignerFingerprint)
	fmt.Printf("  Manifest:     %s\n", out)
}

func runUpdateVerify(args []string) {
	fs := flag.NewFlagSet("update verify", flag.ExitOnError)
	binPath := fs.String("bin", "", "Candidate binary path to verify [Required]")
	manPath := fs.String("manifest", "", "Signed manifest JSON path (default: <bin>.manifest.json)")
	pubPath := fs.String("pub", "", "Trusted Ed25519 release public key PEM [Required]")
	pinFP := fs.String("fingerprint", "", "Optional pinned signer SPKI SHA-256 fingerprint")
	ignorePlat := fs.Bool("ignore-platform", false, "Skip OS/arch compatibility check")
	asJSON := fs.Bool("json", false, "Output verification result in JSON format")

	_ = fs.Parse(args)
	if strings.TrimSpace(*binPath) == "" || strings.TrimSpace(*pubPath) == "" {
		exitWithError(*asJSON, 2, "--bin and --pub flags are required")
	}
	man := strings.TrimSpace(*manPath)
	if man == "" {
		man = *binPath + ".manifest.json"
	}

	res, err := update.VerifyArtifact(update.VerifyOptions{
		BinaryPath:          *binPath,
		ManifestPath:        man,
		PublicKeyPath:       *pubPath,
		ExpectedFingerprint: *pinFP,
		IgnorePlatform:      *ignorePlat,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	fmt.Println("VERIFIED: Ed25519 signature and SHA-256 digest match trusted signer.")
	fmt.Printf("  Version:    %s (%s/%s)\n", res.Version, res.OS, res.Arch)
	fmt.Printf("  Size:       %d bytes\n", res.ArtifactSize)
	fmt.Printf("  SHA-256:    %s\n", res.ArtifactSHA256)
	fmt.Printf("  Signer FP:  %s\n", res.SignerFingerprint)
}

func runUpdateApply(args []string) {
	fs := flag.NewFlagSet("update apply", flag.ExitOnError)
	binPath := fs.String("bin", "", "Verified candidate binary path [Required]")
	manPath := fs.String("manifest", "", "Signed manifest JSON path (default: <bin>.manifest.json)")
	pubPath := fs.String("pub", "", "Trusted Ed25519 release public key PEM [Required]")
	targetBin := fs.String("target-bin", "/usr/local/bin/raah-daro", "Destination binary path to upgrade atomically")
	dataDir := fs.String("dir", "", "Optional node directory (runs 'doctor --dir' health check + saves update state)")
	stateDir := fs.String("state-dir", "", "Optional directory to store update-state.json (0600)")
	pinFP := fs.String("fingerprint", "", "Optional pinned signer SPKI SHA-256 fingerprint")
	healthCmd := fs.String("health-cmd", "", "Optional post-swap shell health command (failure triggers auto-rollback)")
	rollbackCmd := fs.String("rollback-cmd", "", "Optional shell hook executed after automatic rollback")
	healthTimeout := fs.Duration("health-timeout", 15*time.Second, "Timeout per post-swap health check")
	ignorePlat := fs.Bool("ignore-platform", false, "Skip OS/arch compatibility check")
	dryRun := fs.Bool("dry-run", false, "Verify signature/SHA-256 without swapping binary")
	asJSON := fs.Bool("json", false, "Output update result in JSON format (requires --yes unless --dry-run)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)
	if strings.TrimSpace(*binPath) == "" || strings.TrimSpace(*pubPath) == "" {
		exitWithError(*asJSON, 2, "--bin and --pub flags are required")
	}
	man := strings.TrimSpace(*manPath)
	if man == "" {
		man = *binPath + ".manifest.json"
	}

	if !*dryRun {
		if !confirmDestructive(
			fmt.Sprintf("Verify and atomically update %s from %s (pre-update .bak preserved; auto-rollback on health failure)?", *targetBin, *binPath),
			skipConfirm,
			*asJSON,
		) {
			fmt.Println("Aborted. Binary untouched.")
			os.Exit(1)
		}
	}

	res, err := update.ApplySignedUpdate(update.ApplyOptions{
		TargetBinary:        *targetBin,
		CandidateBinary:     *binPath,
		ManifestPath:        man,
		PublicKeyPath:       *pubPath,
		ExpectedFingerprint: *pinFP,
		DataDir:             *dataDir,
		StateDir:            *stateDir,
		HealthCmd:           *healthCmd,
		HealthTimeout:       *healthTimeout,
		RollbackCmd:         *rollbackCmd,
		DryRun:              *dryRun,
		IgnorePlatform:      *ignorePlat,
	})
	if err != nil {
		if *asJSON && res != nil {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(res)
			os.Exit(1)
		}
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	if *dryRun {
		fmt.Printf("[Dry Run] Verified %s (version=%s, sha256=%s) for %s.\n",
			*binPath, res.InstalledVersion, res.InstalledSHA256[:16], res.TargetBinary)
		return
	}

	fmt.Printf("Signed update applied successfully to %s (version=%s).\n", res.TargetBinary, res.InstalledVersion)
	fmt.Printf("  Active SHA-256:  %s\n", res.ActiveSHA256After)
	if res.PreviousBackupPath != "" {
		fmt.Printf("  Rollback Backup: %s (0700)\n", res.PreviousBackupPath)
	}
	for _, hc := range res.HealthChecks {
		fmt.Printf("  Health [%s]: PASS (%s)\n", hc.Name, hc.Summary)
	}
}

func runUpdateRollback(args []string) {
	fs := flag.NewFlagSet("update rollback", flag.ExitOnError)
	targetBin := fs.String("target-bin", "/usr/local/bin/raah-daro", "Target binary path to revert")
	backupBin := fs.String("backup-bin", "", "Optional explicit .bak binary path (default: <target-bin>.bak)")
	dataDir := fs.String("dir", "", "Optional node directory containing updates/previous.bin.bak")
	stateDir := fs.String("state-dir", "", "Optional update state directory")
	rollbackCmd := fs.String("rollback-cmd", "", "Optional hook command after restoring binary")
	healthTimeout := fs.Duration("health-timeout", 15*time.Second, "Timeout for version sanity check")
	dryRun := fs.Bool("dry-run", false, "Preview rollback backup details without modifying binary")
	asJSON := fs.Bool("json", false, "Output rollback result in JSON format (requires --yes unless --dry-run)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)

	if !*dryRun {
		if !confirmDestructive(
			fmt.Sprintf("Rollback %s to its saved pre-update backup binary?", *targetBin),
			skipConfirm,
			*asJSON,
		) {
			fmt.Println("Aborted. Binary untouched.")
			os.Exit(1)
		}
	}

	res, err := update.RollbackUpdate(update.RollbackOptions{
		TargetBinary:  *targetBin,
		BackupBinary:  *backupBin,
		DataDir:       *dataDir,
		StateDir:      *stateDir,
		RollbackCmd:   *rollbackCmd,
		HealthTimeout: *healthTimeout,
		DryRun:        *dryRun,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	if *dryRun {
		fmt.Printf("[Dry Run] Would restore %s -> %s (sha256=%s).\n", res.BackupBinary, res.TargetBinary, res.RestoredSHA256)
		return
	}

	fmt.Printf("Rollback complete: %s restored from %s (version=%s, sha256=%s).\n",
		res.TargetBinary, res.BackupBinary, res.RestoredVersion, res.RestoredSHA256)
}

func runUpdateBundle(args []string) {
	fs := flag.NewFlagSet("update bundle", flag.ExitOnError)
	binPath := fs.String("bin", "", "Signed compiled binary path [Required]")
	manPath := fs.String("manifest", "", "Signed manifest JSON path (default: <bin>.manifest.json)")
	pubPath := fs.String("pub", "", "Trusted Ed25519 release public key PEM [Required]")
	pinFP := fs.String("fingerprint", "", "Optional pinned signer SPKI SHA-256 fingerprint")
	deployDir := fs.String("deploy-dir", "", "Optional directory of systemd unit/docs files to embed (e.g. ./deploy)")
	outPath := fs.String("out", "", "Output .tar.gz bundle path [Required]")
	force := fs.Bool("force", false, "Overwrite existing output bundle")
	ignorePlat := fs.Bool("ignore-platform", false, "Allow bundling release signed for a different OS/arch")
	asJSON := fs.Bool("json", false, "Output bundle metadata in JSON format")

	_ = fs.Parse(args)
	if strings.TrimSpace(*binPath) == "" || strings.TrimSpace(*pubPath) == "" || strings.TrimSpace(*outPath) == "" {
		exitWithError(*asJSON, 2, "--bin, --pub, and --out flags are required")
	}
	man := strings.TrimSpace(*manPath)
	if man == "" {
		man = *binPath + ".manifest.json"
	}

	sum, err := update.CreateOfflineBundle(update.BundleOptions{
		BinaryPath:          *binPath,
		ManifestPath:        man,
		PublicKeyPath:       *pubPath,
		ExpectedFingerprint: *pinFP,
		DeployDir:           *deployDir,
		OutputPath:          *outPath,
		Force:               *force,
		IgnorePlatform:      *ignorePlat,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(sum)
		return
	}

	fmt.Println("Air-gapped offline installer bundle created:")
	fmt.Printf("  Bundle:        %s (%d bytes)\n", sum.OutputPath, sum.BundleBytes)
	fmt.Printf("  Checksum File: %s\n", sum.ChecksumFile)
	fmt.Printf("  SHA-256:       %s\n", sum.BundleSHA256)
	fmt.Printf("  Version:       %s (%s/%s)\n", sum.Version, sum.OS, sum.Arch)
	fmt.Printf("  Signer FP:     %s\n", sum.SignerFingerprint)
	fmt.Printf("  Entries:       %d files (including SHA256SUMS + install-offline.sh)\n", sum.FileCount)
}

func runNginx(args []string) {
	if len(args) < 1 {
		fmt.Println("Usage: raah-daro nginx <subcommand> [flags]")
		fmt.Println()
		fmt.Println("Isolated Nginx conf.d snippet generator (never modifies /etc/nginx/nginx.conf):")
		fmt.Println("  plan      Preview isolated Nginx snippet, existing checksum, and UDP/QUIC caveats (dry-run)")
		fmt.Println("  generate  Alias for 'plan' supporting --json or raw snippet output")
		fmt.Println("  apply     Write snippet with 0600 .bak backup, validate (nginx -t), and auto-rollback on error")
		fmt.Println("  rollback  Manually restore snippet from saved .bak backup")
		os.Exit(2)
	}

	switch args[0] {
	case "plan", "generate":
		runNginxPlan(args[1:], args[0])
	case "apply":
		runNginxApply(args[1:])
	case "rollback":
		runNginxRollback(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown nginx subcommand %q (expected plan|generate|apply|rollback)\n", args[0])
		os.Exit(2)
	}
}

type nginxSnippetFlags struct {
	cfg nginx.Config
}

func registerNginxSnippetFlags(fs *flag.FlagSet, nf *nginxSnippetFlags) {
	fs.StringVar(&nf.cfg.OutPath, "out", nginx.DefaultOutPath, "Target isolated conf.d snippet path (never nginx.conf)")
	fs.StringVar(&nf.cfg.Mode, "mode", "server", "Snippet scope: server (full server block) or location (locations only)")
	fs.StringVar(&nf.cfg.ServerName, "server-name", "_", "HTTP server_name directive")
	fs.IntVar(&nf.cfg.ListenPort, "port", 0, "Listening TCP port (default: 443 with TLS, 80 without TLS)")
	fs.BoolVar(&nf.cfg.ListenIPv6, "ipv6", true, "Include IPv6 [::]:port listen directive")
	fs.StringVar(&nf.cfg.SSLCert, "ssl-cert", "", "Path to TLS fullchain certificate PEM")
	fs.StringVar(&nf.cfg.SSLKey, "ssl-key", "", "Path to TLS private key PEM")
	fs.StringVar(&nf.cfg.WSPath, "ws-path", nginx.DefaultWSPath, "Secret WebSocket location path (e.g. /ws)")
	fs.StringVar(&nf.cfg.TunnelUpstream, "tunnel-upstream", nginx.DefaultTunnelUpstream, "Local Raah-Daro WSS backend (host:port or URL)")
	fs.StringVar(&nf.cfg.PanelUpstream, "panel-upstream", "", "Optional local read-only panel backend (e.g. 127.0.0.1:8088)")
	fs.StringVar(&nf.cfg.PanelLocation, "panel-location", "/raah-daro-panel/", "Nginx URL prefix for read-only panel proxy")
	fs.StringVar(&nf.cfg.DecoyRoot, "decoy-root", "", "Optional static web root directory for decoy '/' path")
	fs.StringVar(&nf.cfg.DecoyUpstream, "decoy-upstream", "", "Optional existing local site upstream URL for decoy '/' fallback")
	fs.StringVar(&nf.cfg.DecoyTitle, "decoy-title", "Welcome", "Built-in fallback decoy page HTML title")
}

func runNginxPlan(args []string, cmdName string) {
	fs := flag.NewFlagSet("nginx "+cmdName, flag.ExitOnError)
	var nf nginxSnippetFlags
	registerNginxSnippetFlags(fs, &nf)
	rawOnly := fs.Bool("raw", false, "Print only raw Nginx config snippet")
	asJSON := fs.Bool("json", false, "Output snippet plan and caveats in JSON format")

	_ = fs.Parse(args)

	plan, err := nginx.Plan(nf.cfg)
	if err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(plan)
		return
	}
	if *rawOnly {
		fmt.Print(plan.Snippet)
		return
	}

	fmt.Printf("Raah-Daro Isolated Nginx Plan (%s, mode=%s):\n", plan.OutPath, plan.Config.Mode)
	fmt.Printf("  Existing File: %v", plan.ExistingExists)
	if plan.ExistingExists {
		fmt.Printf(" (sha256=%s)", plan.ExistingSHA256[:16])
	}
	fmt.Println()
	fmt.Printf("  Planned SHA256: %s\n", plan.RenderedSHA256[:16])
	fmt.Printf("  Backup Path:    %s (0600 when overwriting)\n", plan.BackupPath)
	for _, w := range plan.Warnings {
		fmt.Printf("  ! Warning: %s\n", w)
	}
	fmt.Println()
	fmt.Println("--- BEGIN SNIPPET PREVIEW ---")
	fmt.Print(plan.Snippet)
	fmt.Println("--- END SNIPPET PREVIEW ---")
}

func runNginxApply(args []string) {
	fs := flag.NewFlagSet("nginx apply", flag.ExitOnError)
	var nf nginxSnippetFlags
	registerNginxSnippetFlags(fs, &nf)
	dryRun := fs.Bool("dry-run", false, "Preview without writing files or invoking test/reload commands")
	reload := fs.Bool("reload", false, "Explicitly reload Nginx after nginx -t validation succeeds (requires confirmation/--yes)")
	testCmd := fs.String("test-cmd", nginx.DefaultTestCmd, "Config validation command (automatically rolls back on non-zero exit)")
	reloadCmd := fs.String("reload-cmd", nginx.DefaultReloadCmd, "Reload command executed only when --reload is set")
	timeout := fs.Duration("timeout", 10*time.Second, "Timeout for validation and reload commands")
	asJSON := fs.Bool("json", false, "Output apply result in JSON format (requires --yes unless --dry-run)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)

	if _, err := nf.cfg.Normalized(); err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}

	if !*dryRun {
		msg := fmt.Sprintf("Write isolated Nginx snippet to %s (creating 0600 .bak if present) and validate with %q?", nf.cfg.OutPath, *testCmd)
		if *reload {
			msg = fmt.Sprintf("Write isolated Nginx snippet to %s, validate (%s), AND execute reload (%s)?", nf.cfg.OutPath, *testCmd, *reloadCmd)
		}
		if !confirmDestructive(msg, skipConfirm, *asJSON) {
			fmt.Println("Aborted. No files modified.")
			os.Exit(1)
		}
	}

	res, err := nginx.Apply(nginx.ApplyOptions{
		Config:    nf.cfg,
		DryRun:    *dryRun,
		Reload:    *reload,
		TestCmd:   *testCmd,
		ReloadCmd: *reloadCmd,
		Timeout:   *timeout,
	})
	if err != nil {
		if *asJSON && res != nil {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(res)
			os.Exit(1)
		}
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	if *dryRun {
		fmt.Printf("[Dry Run] Validated snippet for %s (test_cmd=%q, reload=%v). Zero files modified.\n",
			res.OutPath, res.TestCmd, res.ReloadRequested)
		return
	}

	fmt.Printf("Isolated Nginx snippet applied cleanly to %s.\n", res.OutPath)
	if res.HadPrevious {
		fmt.Printf("  Backup:    %s (0600)\n", res.BackupPath)
	}
	fmt.Printf("  Check:     PASSED (%s)\n", res.TestCmd)
	fmt.Printf("  Reloaded:  %v\n", res.ReloadRan)
	for _, w := range res.Warnings {
		fmt.Printf("  ! Caveat:  %s\n", w)
	}
}

func runNginxRollback(args []string) {
	fs := flag.NewFlagSet("nginx rollback", flag.ExitOnError)
	outPath := fs.String("out", nginx.DefaultOutPath, "Target isolated Nginx snippet path to restore from .bak")
	reload := fs.Bool("reload", false, "Reload Nginx after restoring backup and passing validation")
	testCmd := fs.String("test-cmd", nginx.DefaultTestCmd, "Config validation command after restoring backup")
	reloadCmd := fs.String("reload-cmd", nginx.DefaultReloadCmd, "Reload command when --reload is set")
	timeout := fs.Duration("timeout", 10*time.Second, "Timeout for validation and reload commands")
	asJSON := fs.Bool("json", false, "Output rollback result in JSON format (requires --yes)")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip interactive confirmation prompt")
	fs.BoolVar(&skipConfirm, "y", false, "Skip interactive confirmation prompt")

	_ = fs.Parse(args)

	if !confirmDestructive(
		fmt.Sprintf("Restore %s from %s.bak?", *outPath, *outPath),
		skipConfirm,
		*asJSON,
	) {
		fmt.Println("Aborted. No files modified.")
		os.Exit(1)
	}

	res, err := nginx.Rollback(*outPath, *testCmd, *reloadCmd, *reload, *timeout)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}

	fmt.Printf("Restored %s from %s (sha256=%s, reload=%v).\n",
		res.OutPath, res.BackupPath, res.RestoredSHA256[:16], res.ReloadRan)
}

func resolveMenuDefaultDataDir() string {
	dir := defaultDataDir()
	if _, err := os.Stat("/etc/systemd/system/raah-daro.service.d/50-rollout.conf"); err == nil {
		if slot, e := os.ReadFile(filepath.Join(dir, "active-slot")); e == nil && (string(slot) == "blue" || string(slot) == "green") {
			return filepath.Join(dir, string(slot))
		}
	}
	return dir
}

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func runMenu(args []string) {
	fs := flag.NewFlagSet("menu", flag.ExitOnError)
	classic := fs.Bool("classic", false, "Use the numbered line menu")
	dataDir := fs.String("dir", resolveMenuDefaultDataDir(), "Node data directory")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (default: <dir>/raah-daro.sock)")
	envFile := fs.String("env-file", menu.DefaultDaemonEnvPath, "Path to systemd daemon EnvironmentFile")
	panelEnv := fs.String("panel-env", menu.DefaultPanelEnvPath, "Path to systemd panel EnvironmentFile")
	svcName := fs.String("service", menu.DefaultDaemonService, "Systemd service unit name for tunnel daemon")
	panelSvc := fs.String("panel-service", menu.DefaultPanelService, "Systemd service unit name for web panel")
	botSvc := fs.String("bot-service", menu.DefaultBotService, "Systemd service unit name for Telegram bot")
	noColor := fs.Bool("no-color", false, "Disable ANSI terminal colors")

	_ = fs.Parse(args)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	isInteractive := isCharDevice(os.Stdin) && isCharDevice(os.Stdout)
	m := menu.New(menu.Options{
		DataDir:          strings.TrimSpace(*dataDir),
		SocketPath:       strings.TrimSpace(*sockPath),
		EnvFile:          strings.TrimSpace(*envFile),
		PanelEnvFile:     strings.TrimSpace(*panelEnv),
		ServiceName:      strings.TrimSpace(*svcName),
		PanelServiceName: strings.TrimSpace(*panelSvc),
		BotServiceName:   strings.TrimSpace(*botSvc),
		Version:          Version,
		NoColor:          *noColor || os.Getenv("NO_COLOR") != "",
		ClearScreen:      isInteractive,
		Classic:          *classic,
		In:               os.Stdin,
		Out:              os.Stdout,
		PauseOnAction:    isCharDevice(os.Stdin),
	})
	if err := m.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
