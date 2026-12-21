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
	"raah-daro/internal/menu"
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
		if action == "repair" {
			node := fs.String("peer", "", "paired remote node ID")
			fp := fs.String("fingerprint", "", "full fingerprint confirmed on the remote node")
			if err := fs.Parse(args); err != nil {
				return err
			}
			if fs.NArg() != 0 || *name == "" || *node == "" || *fp == "" {
				return errors.New("usage: rd link repair --tunnel NAME --peer NODE_ID --fingerprint SHA256_HEX")
			}
			if err := setuplink.RepairPending(*dir, *name, "", *node, *fp); err != nil {
				return err
			}
			fmt.Println("Local binding saved. Check rd status on both nodes before using the tunnel.")
			return nil
		}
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
	menu.SyncDataDirOwner(*dir)
	fmt.Printf("Added tunnel %q (%s -> %s)\n", p.Name, p.Direction, p.Endpoint)
	if env.PeerNodeID != "" {
		fmt.Printf("Trusted peer Ed25519 node_id=%s\n", env.PeerNodeID)
	}
	fmt.Println("Restart/reload the daemon to activate: sudo systemctl enable --now raah-daro && sudo systemctl restart raah-daro")
	return nil
}

func runMigrate(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	dir := fs.String("dir", defaultDataDir(), "node data directory")
	envFile := fs.String("env-file", menu.DefaultDaemonEnvPath, "legacy daemon.env path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, migrated, err := menu.MigrateLegacyDaemonEnv(*dir, *envFile)
	if err != nil {
		return err
	}
	if !migrated {
		fmt.Println("No migration needed (tunnels.yaml already exists or legacy daemon.env is empty).")
		return nil
	}
	fmt.Printf("Migrated legacy daemon.env -> tunnels.yaml profile %q (%s -> %s)\n", p.Name, p.Direction, p.Endpoint)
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
	renderer := linktest.NewCoordinatorRenderer(os.Stdout, isCharDevice(os.Stdout))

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
			renderer.Render(s)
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
		final, err := linktest.JoinCoordinator(ctx, code, *bind, func(s linktest.CoordSnapshot) {
			renderer.Render(s)
		})
		if err == nil {
			renderer.Render(final)
			time.Sleep(50 * time.Millisecond)
		}
		return err
	default:
		return usage
	}
}
