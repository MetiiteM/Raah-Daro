package menu

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManageHistoryReadOnly(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "usage-history.json")
	raw := `{"version":1,"profiles":{"north":[
 {"at":"2026-12-11T21:00:00Z","rx":10,"tx":5,"state":"UP","break":true},
 {"at":"2026-12-11T21:01:30Z","rx":1,"tx":10,"state":"DOWN","rtt":30.2,"loss":2},
 {"at":"2026-12-11T21:03:01Z","rx":15,"tx":2,"state":"UP"},
 {"at":"2026-12-11T21:03:02Z","rx":2,"tx":0,"state":"OFF","break":true}
 ]}}`
	start := time.Now().UTC().Add(-time.Hour)
	for i, dt := range []int{0, 90, 181, 182} {
		raw = strings.Replace(raw, []string{"2026-12-11T21:00:00Z", "2026-12-11T21:01:30Z", "2026-12-11T21:03:01Z", "2026-12-11T21:03:02Z"}[i], start.Add(time.Duration(dt)*time.Second).Format(time.RFC3339), 1)
	}
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	m := New(Options{DataDir: dir, In: strings.NewReader("8\n1\n\n\n0\n"), Out: &out, NoColor: true})
	m.runManage(context.Background())
	for _, want := range []string{"[8]", "north", "RX 28 B · TX 17 B", "1 changes · 2 gaps", "UP → DOWN", "GAP · unknown", start.Add(182 * time.Second).Format("15:04:05"), "RTT 30.2 ms", "Loss 2.0%"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "DOWN → UP") {
		t.Fatal("transition across gap")
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != raw {
		t.Fatal("modified history")
	}
}

func TestHistoryUnavailable(t *testing.T) {
	dir := t.TempDir()
	if rows, err := readHistory(dir); err != nil || len(rows) != 0 {
		t.Fatal(err)
	}
	for _, bad := range []string{`{"version":2,"profiles":{}}`, `{"version":1,"profiles":{"\u001b[31m":[{"at":"2026-01-01T00:00:00Z","state":"UP"}]}}`, `{"version":1,"profiles":{"x":[{"state":"UP"}]}}`} {
		if err := os.WriteFile(filepath.Join(dir, "usage-history.json"), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readHistory(dir); err == nil {
			t.Fatal("accepted invalid history")
		}
	}
}
