package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"raah-daro/internal/identity"
	"raah-daro/internal/menu"
	"raah-daro/internal/store"
	"raah-daro/internal/update"
)

var (
	Version   = update.UnversionedBuildSentinel
	Commit    = "none"
	BuildDate = "unknown"
)

func defaultDataDir() string {
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(menu.DefaultSystemDataDir); err == nil {
			return menu.DefaultSystemDataDir
		}
		if _, err := os.Stat("/etc/systemd/system/" + menu.DefaultDaemonService + ".service"); err == nil {
			return menu.DefaultSystemDataDir
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".raah-daro"
	}
	return filepath.Join(home, ".raah-daro")
}

func main() {
	if len(os.Args) < 2 {
		if isCharDevice(os.Stdin) && isCharDevice(os.Stdout) {
			runMenu(nil)
			return
		}
		printUsage()
		os.Exit(2)
	}

	command := os.Args[1]

	switch command {
	case "--no-color", "-no-color", "--classic", "-classic":
		runMenu(os.Args[1:])
	case "version", "-v", "--version":
		runVersion(os.Args[2:])
	case "init":
		runInit(os.Args[2:])
	case "menu":
		runMenu(os.Args[2:])
	case "status":
		runStatus(os.Args[2:])
	case "paths":
		runPaths(os.Args[2:])
	case "pair":
		runPair(os.Args[2:])
	case "peers":
		runPeers(os.Args[2:])
	case "map":
		runMap(os.Args[2:])
	case "session":
		runSession(os.Args[2:])
	case "rollout":
		os.Exit(runRollout(os.Args[2:]))
	case "daemon":
		runDaemon(os.Args[2:])
	case "policy":
		runPolicy(os.Args[2:])
	case "transport":
		runTransport(os.Args[2:])
	case "drain":
		runDrain(os.Args[2:], true)
	case "undrain":
		runDrain(os.Args[2:], false)
	case "logs":
		runLogs(os.Args[2:])
	case "doctor":
		runDoctor(os.Args[2:])
	case "health":
		os.Exit(runHealth(os.Args[2:], os.Stdout))
	case "panel":
		runPanel(os.Args[2:])
	case "bot":
		runBot(os.Args[2:])
	case "integrate":
		runIntegrate(os.Args[2:])
	case "nginx":
		runNginx(os.Args[2:])
	case "backup":
		runBackup(os.Args[2:])
	case "update":
		runUpdate(os.Args[2:])
	case "speedtest":
		runSpeedtest(os.Args[2:])
	case "link", "proxy":
		if e := operator(command, os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	case "addtunnel":
		if e := runAddTunnel(os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	case "migrate":
		if e := runMigrate(os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	case "test":
		if e := runCoordTest(os.Args[2:]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	case "linktest":
		runLinktest(os.Args[2:])
	case "help", "-h", "--help":
		printUsage()
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown command %q\n\n", command)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println("Raah-Daro (راه درو) — Next-Generation Resilient Tunnel")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  raah-daro <command> [flags]")
	fmt.Println()
	fmt.Println("Available Commands:")
	fmt.Println("  menu       Launch interactive numbered terminal control panel")
	fmt.Println("  init       Initialize a new node identity (Ed25519 keys, certificate, node.json)")
	fmt.Println("  status     Display live daemon or offline node status (--json supported)")
	fmt.Println("  paths      Display active tunnel paths and reconnect backoff status (--json supported)")
	fmt.Println("  pair       Manage node pairing (listen, join, create, decode)")
	fmt.Println("  peers      List and revoke paired peer nodes")
	fmt.Println("  map        Manage port forwarding mappings (TCP/UDP, IPv4/IPv6, PROXY v2)")
	fmt.Println("  session    Establish or listen for a single tunnel session (mTLS 1.3 + smux + forwarding)")
	fmt.Println("  daemon     Run resilient node daemon (Path Manager, Router, Policy, Multi-Carrier)")
	fmt.Println("  policy     Inspect or manage owner routing policy (show, init, mode, pin, unpin)")
	fmt.Println("  transport  Inspect or toggle transport carriers (list, enable, disable)")
	fmt.Println("  drain      Gracefully drain a path ID so active flows finish and new flows avoid it")
	fmt.Println("  undrain    Restore a drained path ID back into service")
	fmt.Println("  logs       Inspect secret-redacted local daemon logs (--tail, --json)")
	fmt.Println("  doctor     Run read-only diagnostics on keys, stores, limits, clock, and network")
	fmt.Println("  health     Check installation and daemon readiness locally (--json)")
	fmt.Println("  panel      Run standalone Persian RTL web monitoring & management panel")
	fmt.Println("  bot        Configure or run independent Telegram alert & status bot (Kharej server)")
	fmt.Println("  integrate  Read-only discovery and port mapping integration with Xray & 3x-ui")
	fmt.Println("  nginx      Generate/apply isolated conf.d Nginx WebSocket+decoy snippets with auto-rollback")
	fmt.Println("  backup     Create, inspect, or restore encrypted node state backups (AES-256-GCM)")
	fmt.Println("  update     Manage Ed25519 release signing, verification, atomic update, rollback & offline bundles")
	fmt.Println("  speedtest  Measure tunnel path latency, jitter, loss, and bandwidth")
	fmt.Println("  addtunnel  Import a unified rd:// setup link (auto-trusts Ed25519 peer & writes tunnels.yaml)")
	fmt.Println("  migrate    Non-destructively migrate legacy daemon.env to tunnels.yaml")
	fmt.Println("  test       Iran-hosted connection test coordinator (host | join <code>)")
	fmt.Println("  link       Export, apply, or repair a pending profile (link repair --help)")
	fmt.Println("  proxy      Enable, disable or inspect the local proxy")
	fmt.Println("  linktest   Bidirectional multi-protocol link test (serve|run)")
	fmt.Println("  version    Display version information")
	fmt.Println("  help       Show help for commands")
	fmt.Println()
	fmt.Println("Use \"raah-daro <command> --help\" for more information about a command.")
}

func exitWithError(asJSON bool, code int, msg string) {
	if asJSON {
		enc := json.NewEncoder(os.Stderr)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]string{"error": msg})
	} else {
		fmt.Fprintf(os.Stderr, "Error: %s\n", msg)
	}
	os.Exit(code)
}

func confirmDestructive(prompt string, skipConfirm bool, asJSON bool) bool {
	if skipConfirm {
		return true
	}
	if asJSON {
		exitWithError(true, 2, "destructive operation requires --yes flag when --json is set")
		return false
	}
	fmt.Printf("%s [y/N]: ", prompt)
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

func runVersion(args []string) {
	fs := flag.NewFlagSet("version", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "Output version in JSON format")
	_ = fs.Parse(args)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]string{
			"version":    Version,
			"commit":     Commit,
			"build_date": BuildDate,
		})
		return
	}
	fmt.Printf("raah-daro version %s (commit: %s, built: %s)\n", Version, Commit, BuildDate)
}

func runInit(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory to store identity and configuration")
	role := fs.String("role", "primary", "Node role: 'primary' (Iran server) or 'secondary' (foreign server)")
	force := fs.Bool("force", false, "Overwrite existing identity if present")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	if *role != "primary" && *role != "secondary" {
		fmt.Fprintf(os.Stderr, "Error: invalid role %q (must be 'primary' or 'secondary')\n", *role)
		os.Exit(2)
	}

	if store.Exists(*dataDir) && !*force {
		fmt.Fprintf(os.Stderr, "Error: identity already exists in %s. Use --force to regenerate.\n", *dataDir)
		os.Exit(1)
	}

	id, err := identity.GenerateIdentity(*role)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to generate node identity: %v\n", err)
		os.Exit(1)
	}

	if err := store.SaveIdentity(*dataDir, id, *force); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to save identity to %s: %v\n", *dataDir, err)
		os.Exit(1)
	}

	if *asJSON {
		output := map[string]interface{}{
			"status":      "initialized",
			"dir":         *dataDir,
			"node_id":     id.NodeID,
			"fingerprint": id.Fingerprint,
			"role":        id.Role,
			"created_at":  id.CreatedAt,
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(output)
		return
	}

	fmt.Println("Node identity initialized successfully.")
	fmt.Println()
	fmt.Printf("  Directory:   %s\n", *dataDir)
	fmt.Printf("  Node ID:     %s\n", id.NodeID)
	fmt.Printf("  Role:        %s\n", id.Role)
	fmt.Printf("  Fingerprint: %s\n", id.Fingerprint)
	fmt.Println()
	fmt.Println("Files created:")
	fmt.Printf("  %s (0600 - private key)\n", filepath.Join(*dataDir, store.KeyFileName))
	fmt.Printf("  %s (0644 - mTLS certificate)\n", filepath.Join(*dataDir, store.CertFileName))
	fmt.Printf("  %s (0600 - node metadata)\n", filepath.Join(*dataDir, store.NodeFileName))
}
