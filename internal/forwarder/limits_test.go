package forwarder

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestMappingLimiterQuotaAndRateCap(t *testing.T) {
	srvLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srvLn.Close()

	go func() {
		for {
			c, err := srvLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 4096)
				for {
					n, err := conn.Read(buf)
					if n > 0 {
						_, _ = conn.Write(buf[:n])
					}
					if err != nil {
						return
					}
				}
			}(c)
		}
	}()

	srvSess, cliSess, cleanup := setupPairedSessions(t)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ServeEgress(ctx, srvSess, nil)

	dir := t.TempDir()
	ms, err := NewMapStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	rule, err := ms.AddRuleWithOptions(AddRuleOptions{
		Protocol:      ProtoTCP,
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    srvLn.Addr().String(),
		QuotaBytes:    4096,
		RateLimitMbps: 2.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	il, err := StartIngress(ctx, cliSess, *rule)
	if err != nil {
		t.Fatal(err)
	}
	defer il.Close()

	// Write enough echoed data to trip the 4096-byte quota.
	c, err := net.DialTimeout("tcp", il.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte("R"), 3000)
	_, _ = c.Write(payload)
	reply := make([]byte, 3000)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, _ = c.Read(reply)
	_ = c.Close()

	// Wait briefly until quotaExceeded flips and subsequent dial is rejected.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if il.Stats().QuotaExceeded {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !il.Stats().QuotaExceeded {
		t.Fatalf("expected quota_exceeded=true, got stats=%+v", il.Stats())
	}

	// UpdateRuleLimits + SetLimits should lift the cap and persist it cleanly.
	updated, err := ms.UpdateRuleLimits(rule.ID, 1024*1024, 0)
	if err != nil {
		t.Fatal(err)
	}
	il.SetLimits(updated.QuotaBytes, updated.RateLimitMbps)
	if il.Stats().QuotaExceeded {
		t.Fatal("expected quota_exceeded cleared after increasing limit")
	}
}
