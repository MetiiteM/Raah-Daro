package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"raah-daro/internal/rollout"
)

func runRollout(args []string) int {
	const sock = "/run/raah-daro-rollout/control.sock"
	if len(args) == 4 && args[0] == "await" {
		if err := rollout.AwaitApproval(context.Background(), sock, args[1], args[2], args[3]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) == 2 && args[0] == "finish" {
		if err := rollout.FinishOperation(sock, args[1]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) != 1 {
		return 2
	}
	var err error
	switch args[0] {
	case "status":
		var v rollout.Snapshot
		v, err = rollout.Status(context.Background(), sock)
		if err == nil {
			err = json.NewEncoder(os.Stdout).Encode(map[string]any{"supervisor": v, "operation": rollout.CurrentOperation(sock)})
		}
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
