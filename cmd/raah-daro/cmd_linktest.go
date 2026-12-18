package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/linktest"
)

func runLinktest(args []string) {
	if len(args) == 0 {
		printLinktestUsage()
		os.Exit(2)
	}
	switch args[0] {
	case "serve":
		runLinktestServe(args[1:])
	case "run":
		runLinktestRun(args[1:])
	case "spoof-scan":
		runLinktestSpoofScan(args[1:])
	case "help", "-h", "--help":
		printLinktestUsage()
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown linktest subcommand %q (expected serve|run|spoof-scan)\n", args[0])
		printLinktestUsage()
		os.Exit(2)
	}
}

func printLinktestUsage() {
	fmt.Println("Usage:")
	fmt.Println("  raah-daro linktest serve [--bind 0.0.0.0] [--port 9990] [--wss-port 9991] [--token LT1-...]")
	fmt.Println("  raah-daro linktest run --host <KHAREJ_IP> --token <LT1-...> [--mode quick|full] [--preset quick|balance|turbo|aggressive] [--port 9990] [--wss-port 9991] [--sni example.com] [--spoof-ips a,b/29] [--json]")
	fmt.Println("  raah-daro linktest spoof-scan --host <KHAREJ_IP> --token <LT1-...> [--candidates 198.51.100.8/29] [--port 9990] [--json]")
	fmt.Println("  raah-daro linktest spoof-scan --preview --candidates 198.51.100.0/24 [--json]")
}

func runLinktestServe(args []string) {
	fs := flag.NewFlagSet("linktest serve", flag.ExitOnError)
	enableDNS := fs.Bool("enable-dnstt", false, "Enable emergency DNS benchmark listener (UDP base+11)")
	bind := fs.String("bind", "0.0.0.0", "Bind IP address for temporary probe listeners")
	port := fs.Int("port", linktest.DefaultBasePort, "Base port for TCP-TLS and QUIC (UDP) probe listeners")
	wssPort := fs.Int("wss-port", 0, "Port for WSS-TLS probe listener (default: port+1)")
	token := fs.String("token", "", "One-time authorization token (auto-generated if empty)")
	returnIP := fs.String("return-ip", "", "Optional Iran client real IPv4 for asymmetric-spoof return routing")
	spoofIPs := fs.String("spoof-ips", "", "Optional comma-separated server-side spoofed IPv4s/CIDRs for asymmetric-spoof")
	_ = fs.Parse(args)

	srv, err := linktest.StartServer(linktest.ServerConfig{
		BindAddr: *bind, EnableDNS: *enableDNS,
		BasePort:       *port,
		WSSPort:        *wssPort,
		Token:          *token,
		AsymReturnIP:   strings.TrimSpace(*returnIP),
		SpoofSourceIPs: splitCSV(*spoofIPs),
	})
	if err != nil {
		exitWithError(false, 1, err.Error())
	}
	defer srv.Close()

	fmt.Println("Raah-Daro Bidirectional Link Test Server (Kharej)")
	fmt.Printf("  TCP-TLS         : %s:%d (TCP)\n", *bind, srv.BasePort())
	fmt.Printf("  WSS-TLS         : %s:%d (TCP)\n", *bind, srv.WSSPort())
	fmt.Printf("  UDP-Obfs        : %s:%d (UDP)\n", *bind, srv.ObfsPort())
	fmt.Printf("  Extra Dedicated : %s:%d-%d (TCP Stealth/Chrome/H2/SplitHTTP/WS + UDP QUIC)\n", *bind, srv.BasePort()+4, srv.BasePort()+9)
	fmt.Printf("  WG-UDP          : %s:%d (UDP)\n", *bind, srv.PortFor("wg-udp"))
	if *enableDNS {
		fmt.Printf("  DNSTT           : %s:%d (UDP)\n", *bind, srv.PortFor("dnstt"))
	}
	if srv.AsymReady() {
		fmt.Printf("  Asymmetric L3   : %s:%d (Fake-TCP + ChaCha20)\n", *bind, srv.AsymPort())
	} else if srv.AsymNote() != "" {
		fmt.Printf("  Asymmetric L3   : disabled (%s)\n", srv.AsymNote())
	}
	fmt.Printf("  Token           : %s\n", srv.Token())
	fmt.Println()
	fmt.Println("Run on Iran server:")
	fmt.Printf("  raah-daro linktest run --host <THIS_SERVER_IP> --port %d --wss-port %d --token %s\n",
		srv.BasePort(), srv.WSSPort(), srv.Token())
	fmt.Println()
	fmt.Println("Press Ctrl+C to stop.")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
}

func runLinktestRun(args []string) {
	fs := flag.NewFlagSet("linktest run", flag.ExitOnError)
	nodeDir := fs.String("dir", defaultDataDir(), "Node directory for paired test observations")
	host := fs.String("host", "", "Remote linktest server IP or hostname (Kharej)")
	port := fs.Int("port", linktest.DefaultBasePort, "Remote TCP-TLS / QUIC base port")
	wssPort := fs.Int("wss-port", 0, "Remote WSS-TLS port (default: port+1)")
	token := fs.String("token", "", "One-time authorization token printed by linktest serve")
	sni := fs.String("sni", "", "Optional SNI hostname for TLS camouflage probes")
	spoofIPs := fs.String("spoof-ips", "", "Optional comma-separated spoofed IPv4s/ranges/CIDRs for asymmetric-spoof probe")
	direction := fs.String("direction", "direct", "direct | reverse | both")
	reverseBind := fs.String("reverse-bind", "", "Local IP for temporary listeners (defaults to control connection IP)")
	reverseHost := fs.String("reverse-host", "", "Expected callback IP, must match address observed by server")
	reversePort := fs.Int("reverse-port", 0, "Temporary callback port (0 selects an available port)")
	protosRaw := fs.String("protocols", "", "Comma-separated protocols (dnstt opt-in, default includes wg-udp, tcp-tls,wss-tls,split-http,h2-tls,quic,udp-obfs,asymmetric-quic,asymmetric-spoof)")
	modeFlag := fs.String("mode", "", "Test mode: quick or full (default full; mutually exclusive with --preset)")
	preset := fs.String("preset", string(linktest.PresetBalance), "Test depth preset: quick, balance, turbo, aggressive")
	pings := fs.Int("pings", 0, "Override echo count per protocol (default determined by preset)")
	payloadKB := fs.Int("kb", 0, "Override upload/download payload size in KB (default determined by preset)")
	speedDur := fs.Duration("duration", 0, "Override sustained speed saturation duration per direction (e.g. 8s)")
	streams := fs.Int("streams", 0, "Override parallel streams during speed test (default determined by preset)")
	timeout := fs.Duration("timeout", 0, "Per-protocol dial timeout (default determined by preset)")
	asJSON := fs.Bool("json", false, "Output structured JSON report")
	_ = fs.Parse(args)

	if strings.TrimSpace(*host) == "" || strings.TrimSpace(*token) == "" {
		exitWithError(*asJSON, 2, "--host and --token are required")
	}

	var protos []string
	if strings.TrimSpace(*protosRaw) != "" {
		for _, p := range strings.Split(*protosRaw, ",") {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				protos = append(protos, trimmed)
			}
		}
	}

	presetExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "preset" {
			presetExplicit = true
		}
	})
	mode, err := linktest.ParseTestMode(*modeFlag)
	if err != nil {
		exitWithError(*asJSON, 2, err.Error())
	}
	if mode != "" && presetExplicit {
		exitWithError(*asJSON, 2, "--mode and --preset are mutually exclusive")
	}
	if mode != "" && (*pings != 0 || *payloadKB != 0 || *timeout != 0 || *speedDur != 0 || *streams != 0) {
		exitWithError(*asJSON, 2, "--mode fixes the test budget; omit --mode to use --pings, --kb, --duration, --streams or --timeout")
	}
	if mode == "" && !presetExplicit && *pings == 0 && *payloadKB == 0 && *timeout == 0 && *speedDur == 0 && *streams == 0 {
		mode = linktest.ModeFull
	}
	runCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(runCtx, 10*time.Minute)
	defer cancel()

	var onUpdate func(linktest.Report)
	if !*asJSON {
		if fi, statErr := os.Stdout.Stat(); statErr == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
			onUpdate = func(snap linktest.Report) {
				if snap.Done {
					return
				}
				fmt.Print("\x1b[H\x1b[2J" + linktest.RenderLiveTable(snap))
			}
		}
	}

	rep, err := linktest.RunWithProgress(ctx, linktest.RunConfig{
		Publish:        api.NewClient(api.SocketPath(*nodeDir)).PublishTest,
		Mode:           mode,
		TargetHost:     strings.TrimSpace(*host),
		BasePort:       *port,
		WSSPort:        *wssPort,
		Token:          strings.TrimSpace(*token),
		SNI:            strings.TrimSpace(*sni),
		Preset:         strings.TrimSpace(*preset),
		SpoofSourceIPs: splitCSV(*spoofIPs),
		Protocols:      protos, Direction: *direction, ReverseBind: *reverseBind, ReverseHost: *reverseHost, ReversePort: *reversePort,
		PingCount:     *pings,
		PayloadBytes:  *payloadKB * 1000,
		StreamCount:   *streams,
		SpeedDuration: *speedDur,
		Timeout:       *timeout,
	}, onUpdate)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	if onUpdate != nil {
		fmt.Print("\x1b[H\x1b[2J")
	}
	fmt.Print(linktest.RenderTable(rep))
}

func runLinktestSpoofScan(args []string) {
	fs := flag.NewFlagSet("linktest spoof-scan", flag.ExitOnError)
	host := fs.String("host", "", "Remote linktest server IP or hostname (Kharej)")
	port := fs.Int("port", linktest.DefaultBasePort, "Remote linktest base port")
	asymPort := fs.Int("asym-port", 0, "Remote asymmetric port (default: port+2)")
	token := fs.String("token", "", "One-time authorization token printed by linktest serve")
	candidates := fs.String("candidates", "", "Comma-separated source IPv4s/CIDRs to scan (empty = auto subnet/BCP38 probe)")
	probes := fs.Int("probes", 3, "Probe packets per candidate IP")
	preview := fs.Bool("preview", false, "Count the complete IPv4 range offline without probing")
	asJSON := fs.Bool("json", false, "Output structured JSON report")
	_ = fs.Parse(args)

	if *preview {
		coverage, err := linktest.PreviewSpoofCoverage(splitCSV(*candidates))
		if err != nil {
			exitWithError(*asJSON, 2, err.Error())
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(coverage)
		} else {
			printSpoofCoverage(coverage)
		}
		return
	}
	if strings.TrimSpace(*host) == "" || strings.TrimSpace(*token) == "" {
		exitWithError(*asJSON, 2, "--host and --token are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	rep, err := linktest.RunSpoofScan(ctx, linktest.SpoofScanConfig{
		TargetHost: strings.TrimSpace(*host),
		BasePort:   *port,
		AsymPort:   *asymPort,
		Token:      strings.TrimSpace(*token),
		Candidates: splitCSV(*candidates),
		ProbesPer:  *probes,
	})
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	fmt.Printf("Asymmetric Spoof Scan -> %s:%d (%d/%d passed, %dms)\n", rep.TargetHost, rep.AsymPort, rep.PassedCount, rep.TotalTested, rep.DurationMs)
	printSpoofCoverage(rep.Coverage)
	if rep.KernelRSTCheck != "" {
		fmt.Printf("Kernel RST Check: %s (%s)\n", rep.KernelRSTCheck, rep.KernelRSTHint)
	}
	fmt.Printf("Authenticated control: %dms before, %dms after | Return L3: %s", rep.Control.BeforeMS, rep.Control.AfterMS, rep.Control.ReturnPath)
	if rep.Control.ReturnHits > 0 || rep.Control.ReturnNote != "" {
		fmt.Printf(" (%d hits: %s)", rep.Control.ReturnHits, rep.Control.ReturnNote)
	}
	fmt.Println()
	if len(rep.Matrix) > 0 {
		fmt.Println("L3/L4 Profile Matrix:")
		for _, m := range rep.Matrix {
			state := "BLOCKED"
			if m.Passed {
				state = "PASS"
			}
			fmt.Printf("  %-14s port=%-5d %-7s (%d/%d) %s\n", m.Profile, m.Port, state, m.Hits, m.Sent, m.Note)
		}
	}
	for _, r := range rep.Results {
		fmt.Printf("  %-16s %-18s (%d/%d) %s\n", r.IP, r.Evidence, r.Hits, r.Sent, r.Note)
	}
	if rep.RecommendedCSV != "" {
		fmt.Printf("\nUsable --spoof-ips: %s\n", rep.RecommendedCSV)
	}
}

func printSpoofCoverage(coverage linktest.SpoofCoverage) {
	if coverage.RequestedIPv4 == nil {
		fmt.Printf("Auto selection: %d tested; full input size unknown; active limit %d.\n", coverage.Tested, coverage.ActiveLimit)
		return
	}
	fmt.Printf("IPv4 coverage: %d distinct addresses; %d candidates; %d tested; %d untested; active limit %d.\n",
		*coverage.RequestedIPv4, *coverage.CandidateIPv4, coverage.Tested, *coverage.UntestedIPv4, coverage.ActiveLimit)
}
