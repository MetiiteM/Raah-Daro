package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"raah-daro/internal/menu"
)

func TestHealthFreshInstall(t *testing.T) {
	var out bytes.Buffer
	dir := t.TempDir()
	if code := runHealth([]string{"--dir", dir, "--json"}, &out); code != 1 {
		t.Fatal(code)
	}
	var r menu.HealthReport
	if json.Unmarshal(out.Bytes(), &r) != nil || r.Ready || r.Identity != "missing" || strings.Contains(out.String(), dir) {
		t.Fatal(out.String())
	}
	out.Reset()
	if code := runHealth([]string{"--dir", dir}, &out); code != 1 || !strings.Contains(out.String(), "Not ready") {
		t.Fatal(out.String())
	}
}
