package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"raah-daro/internal/rollout"
)

func runRollout(args []string) int {
	const sock = "/run/raah-daro-rollout/control.sock"
	if len(args) != 1 {
		return 2
	}
	var err error
	switch args[0] {
	case "supported":
		return 0
	case "serve":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = rollout.Serve(ctx, "/var/lib/raah-daro", "/usr/local/bin/raah-daro", "/etc/raah-daro/rollout.json", sock)
	case "switch":
		err = rollout.Switch(sock)
	default:
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
