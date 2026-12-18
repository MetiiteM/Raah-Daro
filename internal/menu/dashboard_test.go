package menu

import (
	"raah-daro/internal/api"
	"raah-daro/internal/linktest"
	"strings"
	"testing"
	"time"
)

func TestLiveFrame(t *testing.T) {
	var d dashboard
	now := time.Now()
	s := api.StatusResponse{NodeID: "node\033[2J\n", PeerReachable: true, DaemonRunning: true, BestPathID: "x"}
	p := api.PathEntry{}
	p.Info.PathID = "x"
	p.Info.State = "UP"
	p.Info.Carrier = "tcp-tls"
	d.update(dashData{at: now, status: &s})
	s2 := s
	s2.Totals.BytesReceived = 2500000
	d.update(dashData{at: now.Add(2 * time.Second), status: &s2, paths: &api.PathsResponse{ActivePaths: []api.PathEntry{p, p, p, p, p}}, mappings: &api.MappingsResponse{Mappings: []api.MappingStatsEntry{{Bound: true, BoundAddr: "127.0.0.1:4433"}}}})
	for _, w := range []int{36, 80, 81, 106, 112, 165} {
		for _, h := range []int{18, 24, 30, 32, 60} {
			for _, color := range []bool{true, false} {
				f := d.frame(uiTheme{noColor: !color, c256: color}, "v0.9.12", w, h)
				if len(f) > h {
					t.Fatal(len(f))
				}
				for _, l := range f {
					if visibleWidth(l) >= w || strings.ContainsAny(stripANSI(l), "\033\n\r") || strings.Contains(l, "\033[2J") {
						t.Fatalf("%dx%d %q", w, h, l)
					}
				}
			}
		}
	}
	render := func() string { return strings.Join(d.frame(uiTheme{noColor: true}, "", 80, 24), "\n") }
	for _, x := range []string{"10.0 Mbps", "4433", "Active", "Connected"} {
		if !strings.Contains(render(), x) {
			t.Fatal(render())
		}
	}
	d.key("p")
	if strings.Contains(render(), "4433") || strings.Contains(render(), "node") {
		t.Fatal(render())
	}
	d.update(dashData{at: now.Add(4 * time.Second)})
	if len(d.history) > 0 || !strings.Contains(render(), "unavailable") {
		t.Fatal(render())
	}
}
func TestDashKeys(t *testing.T) {
	var d dashboard
	d.key("up")
	if d.key("enter") != "w" {
		t.Fatal(d)
	}
	d.key("esc")
	d.key("down")
	if d.key("enter") != "t" {
		t.Fatal(d)
	}
	d.key("/")
	for _, c := range "backup" {
		d.key(string(c))
	}
	if d.key("enter") != "8" {
		t.Fatal(d)
	}
	d.key("/")
	d.key("z")
	d.key("z")
	if d.key("enter") != "" {
		t.Fatal(d)
	}
	d.key("esc")
	if d.key("q") != "q" {
		t.Fatal(d)
	}
}
func TestDashProgress(t *testing.T) {
	m := New(Options{NoColor: true})
	rep := linktest.Report{ProgressPct: 55, Results: []linktest.ProtocolResult{{Protocol: "tcp-tls", ProgressPct: 80, DownloadMbps: 125, UploadMbps: 31}}}
	out := m.linkProgress(rep, 80, 24)
	for _, v := range []string{"125.0", "31.0", "55%", "80%"} {
		if !strings.Contains(out, v) {
			t.Fatal(out)
		}
	}
}
