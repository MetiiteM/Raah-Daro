package linktest

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestCoordinatorCodeRoundTrip(t *testing.T) {
	code := FormatCoordinatorCode("193.201.66.143", 31234, "CT-abcdef0123456789")
	host, port, tok, err := ParseCoordinatorCode(code)
	if err != nil {
		t.Fatalf("ParseCoordinatorCode: %v", err)
	}
	if host != "193.201.66.143" || port != 31234 || tok != "CT-abcdef0123456789" {
		t.Fatalf("unexpected parsed code: host=%q port=%d tok=%q", host, port, tok)
	}
	if _, _, _, err := ParseCoordinatorCode("bad-code"); err == nil {
		t.Fatal("expected invalid code error")
	}
}

func TestCoordinatorDualSideReverseAndDirectSync(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	coord, err := StartCoordinator(ctx, CoordinatorConfig{
		BindAddr:   "127.0.0.1",
		PublicHost: "127.0.0.1",
		Protocols:  []string{"tcp-tls", "icmp"},
		Pings:      2,
		Timeout:    4 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartCoordinator: %v", err)
	}
	defer coord.Stop()

	subCh, unsub := coord.Subscribe()
	defer unsub()

	var mu sync.Mutex
	var iranFinal CoordSnapshot
	var iranGotDone bool
	go func() {
		for s := range subCh {
			if s.Done {
				mu.Lock()
				iranFinal = s
				iranGotDone = true
				mu.Unlock()
				return
			}
		}
	}()

	var kharejUpdates int
	kharejFinal, err := JoinCoordinator(ctx, coord.Snapshot().Code, "127.0.0.1", func(s CoordSnapshot) {
		kharejUpdates++
	})
	if err != nil {
		t.Fatalf("JoinCoordinator: %v", err)
	}
	if !kharejFinal.Done || kharejUpdates == 0 {
		t.Fatalf("expected live updates on Kharej, got done=%v updates=%d", kharejFinal.Done, kharejUpdates)
	}

	// Wait briefly for Iran subscriber to receive final snapshot.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := iranGotDone
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if !iranGotDone {
		t.Fatal("Iran subscriber did not receive final snapshot")
	}
	if iranFinal.Best.BestReverse == nil || iranFinal.Best.BestDirect == nil {
		t.Fatalf("expected both Reverse and Direct winners, got best=%+v", iranFinal.Best)
	}
	if iranFinal.Best.BestReverse.Protocol != "tcp-tls" || iranFinal.Best.BestDirect.Protocol != "tcp-tls" {
		t.Fatalf("expected tcp-tls winners, got rev=%+v dir=%+v", iranFinal.Best.BestReverse, iranFinal.Best.BestDirect)
	}
	// Verify icmp is gracefully skipped on both sides.
	foundSkip := false
	for _, r := range kharejFinal.ReverseRows {
		if r.Protocol == "icmp" && r.Status == "SKIPPED" {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Fatalf("expected icmp SKIPPED row on Kharej, got %+v", kharejFinal.ReverseRows)
	}
}
