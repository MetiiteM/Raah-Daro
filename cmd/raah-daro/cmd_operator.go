package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"raah-daro/internal/api"
	"raah-daro/internal/linktest"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/setuplink"
	"strings"
	"time"
)

func operator(command string, args []string) error {
	usage := errors.New("usage: link export --tunnel NAME | link apply rd://... | proxy enable socks5|http IP:PORT [--user U --pass P] | proxy disable|status")
	if len(args) == 0 {
		return usage
	}
	action := args[0]
	args = args[1:]
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	dir := fs.String("dir", defaultDataDir(), "node directory")
	ctx := context.Background()
	if command == "link" {
		name := fs.String("tunnel", "", "profile name")
		if err := fs.Parse(args); err != nil {
			return err
		}
		switch action {
		case "apply":
			if fs.NArg() != 1 {
				return usage
			}
			*name = fs.Arg(0)
		case "export":
			if fs.NArg() != 0 || *name == "" {
				return usage
			}
		default:
			return usage
		}
		msg, e := setuplink.Run(ctx, *dir, api.SocketPath(*dir), action, *name)
		if e == nil {
			fmt.Println(msg)
		}
		return e
	}
	c := localproxy.Config{Action: action}
	if action == "enable" {
		if len(args) < 2 {
			return usage
		}
		c.Kind, c.Bind = args[0], args[1]
		args = args[2:]
		fs.StringVar(&c.User, "user", "", "username")
		fs.StringVar(&c.Pass, "pass", "", "password")
	} else if action != "status" && action != "disable" {
		return usage
	}
	if e := fs.Parse(args); e != nil {
		return e
	}
	if fs.NArg() != 0 {
		return usage
	}
	v, e := api.NewClient(api.SocketPath(*dir)).Proxy(ctx, c)
	if e == nil {
		fmt.Fprintln(os.Stdout, v.String())
	}
	return e
}

func runAddTunnel(args []string) error {
	fs := flag.NewFlagSet("addtunnel", flag.ContinueOnError)
	dir := fs.String("dir", defaultDataDir(), "node directory")
	role := fs.String("role", "secondary", "local node role (secondary for Kharej, primary for Iran)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: rd addtunnel 'rd://...' [--dir DIR] [--role secondary|primary]")
	}
	link := strings.TrimSpace(fs.Arg(0))
	p, env, err := setuplink.ApplyBundle(context.Background(), *dir, api.SocketPath(*dir), link, *role)
	if err != nil {
		return err
	}
	fmt.Printf("Added tunnel %q (%s -> %s)\n", p.Name, p.Direction, p.Endpoint)
	if env.PeerNodeID != "" {
		fmt.Printf("Trusted peer Ed25519 node_id=%s\n", env.PeerNodeID)
	}
	fmt.Println("Restart/reload the daemon to activate: sudo systemctl enable --now raah-daro && sudo systemctl restart raah-daro")
	return nil
}

func runCoordTest(args []string) error {
	usage := errors.New("usage: rd test host [--host IP] [--bind 0.0.0.0] [--port 0] | rd test join 'RD-TEST1|...'")
	if len(args) == 0 {
		return usage
	}
	sub := args[0]
	rest := args[1:]
	fs := flag.NewFlagSet("test "+sub, flag.ContinueOnError)
	host := fs.String("host", "", "public IP/hostname embedded in join code (host mode)")
	bind := fs.String("bind", "0.0.0.0", "bind address")
	port := fs.Int("port", 0, "coordinator TCP port (0 = auto free port)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	ctx := context.Background()
	printSnap := func(s linktest.CoordSnapshot) {
		fmt.Printf("\n[%s] Phase=%s Progress=%d%% Peer=%v\n", s.UpdatedAt.Format("15:04:05"), s.Phase, s.Percent, s.PeerConnected)
		fmt.Println("  --- REVERSE (Kharej -> Iran) ---")
		for _, r := range s.ReverseRows {
			fmt.Printf("  %-16s %-9s RTT=%6.1fms Loss=%5.1f%% Score=%d %s\n", r.Protocol, r.Status, r.RTTMs, r.LossPct, r.Score, r.Detail)
		}
		fmt.Println("  --- DIRECT (Iran -> Kharej) ---")
		for _, r := range s.DirectRows {
			fmt.Printf("  %-16s %-9s RTT=%6.1fms Loss=%5.1f%% Score=%d %s\n", r.Protocol, r.Status, r.RTTMs, r.LossPct, r.Score, r.Detail)
		}
		if s.Done {
			fmt.Println("\n  === BEST SETTINGS ===")
			if s.Best.BestReverse != nil {
				fmt.Printf("  Best Reverse : %s (RTT %.1fms, Score %d)\n", s.Best.BestReverse.Protocol, s.Best.BestReverse.RTTMs, s.Best.BestReverse.Score)
			}
			if s.Best.BestDirect != nil {
				fmt.Printf("  Best Direct  : %s (RTT %.1fms, Score %d)\n", s.Best.BestDirect.Protocol, s.Best.BestDirect.RTTMs, s.Best.BestDirect.Score)
			}
			fmt.Printf("  Preset=%s  PathMTU=%d  TCPMSSClamp=%d  Heartbeat=%ds\n", s.Best.RecommendedPreset, s.Best.PathMTU, s.Best.TCPMSSClamp, s.Best.HeartbeatSec)
		}
	}

	switch sub {
	case "host":
		coord, err := linktest.StartCoordinator(ctx, linktest.CoordinatorConfig{
			BindAddr:   *bind,
			PublicHost: *host,
			Port:       *port,
		})
		if err != nil {
			return err
		}
		defer coord.Stop()
		snap := coord.Snapshot()
		fmt.Println("Iran Connection Test Coordinator started!")
		fmt.Printf("Join Code   : %s\n", snap.Code)
		fmt.Printf("Run on Kharej: %s\n", snap.JoinCommand)
		ch, unsub := coord.Subscribe()
		defer unsub()
		for s := range ch {
			printSnap(s)
			if s.Done {
				if s.Error != "" {
					return errors.New(s.Error)
				}
				return nil
			}
		}
		return nil
	case "join":
		if fs.NArg() != 1 {
			return usage
		}
		code := fs.Arg(0)
		fmt.Println("Joining Iran Connection Test Coordinator...")
		lastPhase := ""
		_, err := linktest.JoinCoordinator(ctx, code, *bind, func(s linktest.CoordSnapshot) {
			if s.Done || s.Phase != lastPhase || s.Percent%20 == 0 {
				lastPhase = s.Phase
				printSnap(s)
			}
		})
		if err == nil {
			time.Sleep(50 * time.Millisecond)
		}
		return err
	default:
		return usage
	}
}
