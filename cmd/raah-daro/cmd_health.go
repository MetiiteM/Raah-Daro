package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"

	"raah-daro/internal/menu"
)

func runHealth(args []string, out io.Writer) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	dir := fs.String("dir", resolveMenuDefaultDataDir(), "Node data directory")
	sock := fs.String("socket", "", "Local daemon socket override")
	asJSON := fs.Bool("json", false, "Print a machine-readable report")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	m := menu.New(menu.Options{DataDir: *dir, SocketPath: *sock, Version: Version, Out: out, NoColor: true})
	report := m.Health(context.Background())
	if *asJSON {
		if json.NewEncoder(out).Encode(report) != nil {
			return 1
		}
	} else {
		m.ShowHealth(report)
	}
	if !report.Ready {
		return 1
	}
	return 0
}
