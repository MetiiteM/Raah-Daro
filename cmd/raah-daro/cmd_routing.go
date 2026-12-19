package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/policy"
	"raah-daro/internal/transport"
)

func runPolicy(args []string) {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		runPolicyShow(args)
		return
	}
	switch args[0] {
	case "show":
		runPolicyShow(args[1:])
	case "init":
		runPolicyInit(args[1:])
	case "mode":
		runPolicyMode(args[1:])
	case "pin":
		runPolicyPin(args[1:])
	case "unpin":
		runPolicyUnpin(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown policy subcommand %q (expected show|init|mode|pin|unpin)\n", args[0])
		os.Exit(2)
	}
}

func printPolicyResponse(resp *api.PolicyResponse, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		return
	}

	p := resp.Policy
	fmt.Println("Raah-Daro Routing Policy:")
	if resp.FilePath != "" {
		fmt.Printf("  File:          %s (exists=%v)\n", resp.FilePath, resp.FileExists)
	}
	fmt.Printf("  Mode:          %s (source=%s)\n", p.Mode, p.Source)
	if p.Mode == policy.ModePinned || p.PinnedPathID != "" || p.PinnedCarrier != "" {
		fmt.Printf("  Pin Target:    path=%q carrier=%q strict=%v\n", p.PinnedPathID, p.PinnedCarrier, p.PinnedStrict)
	}
	if len(p.DrainedPaths) > 0 {
		fmt.Printf("  Drained Paths: %v\n", p.DrainedPaths)
	}
	fmt.Printf("  Hysteresis:    hold=%v margin=%.1f sustain=%v immediate_on_unhealthy=%v\n",
		p.Hysteresis.MinHoldTime, p.Hysteresis.SwitchMargin, p.Hysteresis.SustainDuration, p.Hysteresis.ImmediateOnUnhealthy)
	fmt.Printf("  Recovery:      warmup=%v initial_factor=%.2f\n",
		p.Recovery.WarmupDuration, p.Recovery.InitialWeightFactor)
	if resp.RouterState.ActivePathID != "" || resp.RouterState.LastDecision.Reason != "" {
		fmt.Printf("  Router Active: %s (%s) | Reason: %s\n",
			resp.RouterState.ActivePathID, resp.RouterState.ActiveCarrier, resp.RouterState.LastDecision.Reason)
	}
	if len(resp.RouterState.RecoveringPaths) > 0 {
		fmt.Printf("  Recovering:    %v\n", resp.RouterState.RecoveringPaths)
	}
}

func runPolicyShow(args []string) {
	fs := flag.NewFlagSet("policy show", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).GetPolicy(ctx); err == nil {
		printPolicyResponse(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     pStore.Current(),
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runPolicyInit(args []string) {
	fs := flag.NewFlagSet("policy init", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	force := fs.Bool("force", false, "Overwrite existing policy file (creating .bak backup first)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	if pStore.FileExists() && !*force {
		exitWithError(*asJSON, 1, fmt.Sprintf("policy file already exists at %s (use --force to overwrite)", pStore.FilePath()))
	}
	def := policy.DefaultPolicyConfig()
	def.Source = "cli-init"
	if err := pStore.Save(def); err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     pStore.Current(),
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runPolicyMode(args []string) {
	fs := flag.NewFlagSet("policy mode", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)
	rem := fs.Args()
	if len(rem) < 1 {
		exitWithError(*asJSON, 2, "routing mode argument required (quality|weighted|failover_only|hybrid|pinned)")
	}
	mode := policy.Mode(strings.ToLower(strings.TrimSpace(rem[0])))

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).SetPolicyMode(ctx, mode); err == nil {
		printPolicyResponse(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	updated, err := pStore.SetMode(mode, nil, "cli-offline")
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     updated,
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runPolicyPin(args []string) {
	fs := flag.NewFlagSet("policy pin", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	pathID := fs.String("path", "", "Exact Path ID to pin")
	carrier := fs.String("carrier", "", "Carrier name to pin (tcp-tls|wss-tls|split-http|h2-tls|quic|udp-obfs|wg-udp|dnstt|asymmetric-quic)")
	strict := fs.Bool("strict", false, "Fail closed instead of falling back if pinned target becomes unavailable")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)
	rem := fs.Args()
	targetPath := strings.TrimSpace(*pathID)
	targetCarrier := strings.TrimSpace(*carrier)
	if targetPath == "" && targetCarrier == "" && len(rem) > 0 {
		arg := strings.TrimSpace(rem[0])
		low := strings.ToLower(arg)
		if low == transport.CarrierTCPTLS || low == transport.CarrierWSS || low == transport.CarrierSplitHTTP ||
			low == transport.CarrierH2 || low == transport.CarrierQUIC || low == transport.CarrierUDPObfs ||
			low == transport.CarrierWGUDP || low == transport.CarrierDNSTT || low == transport.CarrierICMP || low == transport.CarrierAsymmetricQUIC {
			targetCarrier = low
		} else {
			targetPath = arg
		}
	}
	if targetPath == "" && targetCarrier == "" {
		exitWithError(*asJSON, 2, "pin requires --path <path_id>, --carrier <name>, or positional target")
	}

	req := api.PolicyPinRequest{
		PathID:  targetPath,
		Carrier: targetCarrier,
		Strict:  *strict,
		Unpin:   false,
	}

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).SetPolicyPin(ctx, req); err == nil {
		printPolicyResponse(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	updated, err := pStore.SetPin(targetPath, targetCarrier, *strict, false, nil, "cli-offline")
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     updated,
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runPolicyUnpin(args []string) {
	fs := flag.NewFlagSet("policy unpin", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).SetPolicyPin(ctx, api.PolicyPinRequest{Unpin: true}); err == nil {
		printPolicyResponse(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	updated, err := pStore.SetPin("", "", false, true, nil, "cli-offline")
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     updated,
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runDrain(args []string, drain bool) {
	verb := "drain"
	if !drain {
		verb = "undrain"
	}
	fs := flag.NewFlagSet(verb, flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)
	rem := fs.Args()
	if len(rem) < 1 {
		exitWithError(*asJSON, 2, fmt.Sprintf("%s requires <path_id> argument", verb))
	}
	pathID := strings.TrimSpace(rem[0])

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).SetPathDrain(ctx, pathID, drain); err == nil {
		printPolicyResponse(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	updated, err := pStore.SetDrain(pathID, drain, "cli-offline")
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printPolicyResponse(&api.PolicyResponse{
		FilePath:   pStore.FilePath(),
		FileExists: pStore.FileExists(),
		Policy:     updated,
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}

func runTransport(args []string) {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		runTransportList(args)
		return
	}
	switch args[0] {
	case "list":
		runTransportList(args[1:])
	case "enable":
		runTransportToggle(args[1:], true)
	case "disable":
		runTransportToggle(args[1:], false)
	default:
		fmt.Fprintf(os.Stderr, "Error: unknown transport subcommand %q (expected list|enable|disable)\n", args[0])
		os.Exit(2)
	}
}

func printTransports(resp *api.TransportsResponse, asJSON bool) {
	resp = resp.Catalog()
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(resp)
		return
	}
	fmt.Printf("Registered Transports (%d) — Observed: %s\n", len(resp.Transports), resp.ObservedAt.Format("2006-01-02 15:04:05 UTC"))
	for _, tr := range resp.Transports {
		fmt.Printf("  %-20s id=%s traffic=%s role=%-9s prio=%-3d enabled=%-5v eligible=[hc=%v real=%v lb=%v] avail=%v paths=%d fails=%d\n",
			transport.DisplayName(tr.Spec.Name), tr.Spec.Name, tr.Spec.TrafficState(), tr.Spec.Role, tr.Spec.Priority, tr.Spec.Enabled,
			tr.Spec.EligibleFor.HealthCheck, tr.Spec.EligibleFor.RealTraffic, tr.Spec.EligibleFor.LoadBalancing,
			tr.Availability.Available, tr.Availability.ActivePaths, tr.Availability.ConsecutiveFailures)
	}
}

func runTransportList(args []string) {
	fs := flag.NewFlagSet("transport list", flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")

	_ = fs.Parse(args)

	printTransports(transportList(*dataDir, *policyPath, *sockPath, *asJSON), *asJSON)
}
func transportList(dataDir, policyPath, sockPath string, asJSON bool) *api.TransportsResponse {
	sock := sockPath
	if sock == "" {
		sock = api.SocketPath(dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if resp, err := api.NewClient(sock).GetTransports(ctx); err == nil {
		return resp
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(dataDir, policyPath)
	if err != nil {
		exitWithError(asJSON, 1, err.Error())
	}
	reg := transport.NewRegistry()
	if err := pStore.ApplyToRegistry(reg); err != nil {
		exitWithError(asJSON, 1, err.Error())
	}
	return &api.TransportsResponse{
		Transports: reg.List(),
		ObservedAt: time.Now().UTC(),
	}
}

func runTransportToggle(args []string, enable bool) {
	verb := "transport enable"
	if !enable {
		verb = "transport disable"
	}
	fs := flag.NewFlagSet(verb, flag.ExitOnError)
	dataDir := fs.String("dir", defaultDataDir(), "Directory where node configuration is stored")
	sockPath := fs.String("socket", "", "Custom path to daemon Unix domain socket (optional)")
	policyPath := fs.String("policy", "", "Custom path to YAML policy file (optional)")
	realTraffic := fs.Bool("real-traffic", true, "Permit carrier to carry user data streams")
	healthCheck := fs.Bool("health-check", true, "Permit carrier to run keepalive & health probes")
	loadBalancing := fs.Bool("load-balancing", false, "Permit weighted per-flow load balancing across this carrier")
	roleFlag := fs.String("role", "", "Optional transport role override (primary|backup|emergency)")
	asJSON := fs.Bool("json", false, "Output results in JSON format")
	var skipConfirm bool
	fs.BoolVar(&skipConfirm, "yes", false, "Skip confirmation prompt when disabling a transport")
	fs.BoolVar(&skipConfirm, "y", false, "Skip confirmation prompt when disabling a transport")

	_ = fs.Parse(args)
	rem := fs.Args()
	if len(rem) < 1 {
		exitWithError(*asJSON, 2, "transport carrier name required (e.g. tcp-tls, wss-tls, or quic)")
	}
	name := strings.ToLower(strings.TrimSpace(rem[0]))

	if !enable {
		if !confirmDestructive(
			fmt.Sprintf("Are you sure you want to disable transport carrier %q? Active sessions on it may stop carrying traffic.", name),
			skipConfirm,
			*asJSON,
		) {
			fmt.Println("Aborted.")
			os.Exit(1)
		}
	}

	var scopes *transport.EligibleScopes
	explicit := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if enable && (explicit["health-check"] || explicit["real-traffic"] || explicit["load-balancing"]) {
		current := transport.EligibleScopes{}
		for _, entry := range transportList(*dataDir, *policyPath, *sockPath, *asJSON).Transports {
			if entry.Spec.Name == name {
				current = entry.Spec.EligibleFor
				break
			}
		}
		current.RealTraffic = *realTraffic
		if explicit["health-check"] {
			current.HealthCheck = *healthCheck
		}
		if explicit["load-balancing"] {
			current.LoadBalancing = *loadBalancing
		}
		scopes = &current
	}
	var rolePtr *string
	if strings.TrimSpace(*roleFlag) != "" {
		r := strings.ToLower(strings.TrimSpace(*roleFlag))
		rolePtr = &r
	}

	sock := *sockPath
	if sock == "" {
		sock = api.SocketPath(*dataDir)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req := api.TransportUpdateRequest{
		Name:        name,
		Enabled:     &enable,
		EligibleFor: scopes,
		Role:        rolePtr,
	}
	if resp, err := api.NewClient(sock).UpdateTransport(ctx, req); err == nil {
		printTransports(resp, *asJSON)
		return
	} else if !errors.Is(err, api.ErrDaemonNotRunning) {
		exitWithError(*asJSON, 1, err.Error())
	}

	pStore, err := policy.NewStore(*dataDir, *policyPath)
	if err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	reg := transport.NewRegistry()
	_ = pStore.ApplyToRegistry(reg)
	if _, err := pStore.SetTransport(name, &enable, scopes, rolePtr, reg, "cli-offline"); err != nil {
		exitWithError(*asJSON, 1, err.Error())
	}
	printTransports(&api.TransportsResponse{
		Transports: reg.List(),
		ObservedAt: time.Now().UTC(),
	}, *asJSON)
}
