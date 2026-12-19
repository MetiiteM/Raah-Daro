package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"raah-daro/internal/api"
	"raah-daro/internal/localproxy"
	"raah-daro/internal/setuplink"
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
