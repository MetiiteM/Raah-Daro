package linktest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCallbackMatrix(t *testing.T) {
	s, e := StartServer(ServerConfig{BindAddr: "127.0.0.1", BasePort: 27410, EnableDNS: true})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	for _, p := range []string{"tcp-tls", "quic", "wg-udp", "wss-tls", "h2-tls", "split-http", "udp-obfs", "dnstt"} {
		t.Run(p, func(t *testing.T) {
			cfg := RunConfig{TargetHost: "127.0.0.1", BasePort: s.BasePort(), Token: s.Token(), Direction: "both", Protocols: []string{p}, Mode: ModeQuick}
			r, e := Run(ctx, cfg)
			if e != nil || len(r.Results) != 2 {
				t.Fatal(e, r)
			}
			for i, v := range r.Results {
				if v.Direction != []string{"direct", "reverse"}[i] || v.Status != StatusPass || v.Upload.Status != DirectionPass || v.Download.Status != DirectionPass {
					t.Errorf("%+v", v)
				}
			}
			b, _ := json.Marshal(r)
			if !strings.Contains(string(b), `"direction":"reverse"`) || r.RecommendedDirection == "" || !strings.Contains(RenderLiveTable(r), "DIR") || !strings.Contains(RenderTable(r), "DIR") || r.observation().Results[1].Direction != "reverse" {
				t.Error("missing direction")
			}
		})
	}
}
func TestUnavailableCallback(t *testing.T) {
	if checkAsymmetricCapability() == nil {
		t.Skip("only for hosts without raw socket support")
	}
	rep, err := Run(context.Background(), RunConfig{TargetHost: "127.0.0.1", Token: GenerateToken(), Direction: "reverse", Protocols: []string{"asymmetric-quic"}})
	if err != nil || len(rep.Results) != 1 || rep.Results[0].Status != StatusSkipped || rep.Results[0].Error == "" {
		t.Fatal(err, rep)
	}
}
func TestCallbackRestricted(t *testing.T) {
	s, e := StartServer(ServerConfig{BindAddr: "127.0.0.1", BasePort: 27512})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	cfg := RunConfig{TargetHost: "127.0.0.1", BasePort: s.BasePort(), Token: s.Token(), Direction: "both", Protocols: []string{"tcp-tls"}, Mode: ModeQuick, ReverseHost: "192.0.2.1"}
	r, e := Run(context.Background(), cfg)
	if e != nil || len(r.Results) != 2 || r.Results[0].Status != StatusPass || r.Results[1].Status != StatusSkipped || r.Results[1].Error == "" {
		t.Fatal(e, r)
	}
	cfg.Direction = "invalid"
	if _, e = Run(context.Background(), cfg); e == nil {
		t.Fatal("invalid direction accepted")
	}
}
