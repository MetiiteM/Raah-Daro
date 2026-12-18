package core

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"raah-daro/internal/transport"
)

func TestRaceDialPicksFastestSurvivingEndpoint(t *testing.T) {
	eps := []transport.Endpoint{
		{Carrier: transport.CarrierQUIC, Addr: "blocked.example:443"},
		{Carrier: transport.CarrierUDPObfs, Addr: "fast.example:20000-20010"},
		{Carrier: transport.CarrierSplitHTTP, Addr: "slow.example:443", Path: "/api/v1/stream"},
	}

	var closedSlow atomic.Bool
	res, err := RaceDial(context.Background(), eps, 20*time.Millisecond, func(ctx context.Context, ep transport.Endpoint) (net.Conn, error) {
		switch ep.Carrier {
		case transport.CarrierQUIC:
			return nil, errors.New("udp 443 dropped")
		case transport.CarrierUDPObfs:
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		default:
			select {
			case <-time.After(120 * time.Millisecond):
				c1, c2 := net.Pipe()
				_ = c2.Close()
				closedSlow.Store(true)
				return c1, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	})
	if err != nil {
		t.Fatalf("RaceDial failed: %v", err)
	}
	defer res.Conn.Close()
	if res.Endpoint.Carrier != transport.CarrierUDPObfs {
		t.Fatalf("expected udp-obfs winner, got %s", res.Endpoint.Carrier)
	}
	if closedSlow.Load() {
		t.Fatalf("expected slow endpoint to be canceled before completing")
	}
}
