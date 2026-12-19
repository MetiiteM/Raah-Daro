package setuplink

import (
	"context"
	"path/filepath"
	"raah-daro/internal/tunnels"
	"testing"
)

func TestOfflineImport(t *testing.T) {
	d := t.TempDir()
	sock := filepath.Join(d, "absent")
	p := tunnels.Profile{Name: "example", Peer: "paired", Endpoint: "127.0.0.1:443", Direction: "direct", Preset: "balance"}
	s, e := Encode(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Run(context.Background(), d, sock, "apply", s); e != nil {
		t.Fatal(e)
	}
	if _, e = Run(context.Background(), d, sock, "apply", s); e == nil {
		t.Fatal("overwrote existing tunnel")
	}
	out, e := Run(context.Background(), d, sock, "export", p.Name)
	if e != nil || s != out {
		t.Fatal(out, e)
	}
}
