package forwarder

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestDrainDeadline(t *testing.T) {
	ctx, d := WithDrain(context.Background())
	release, ok := admit(ctx)
	if !ok {
		t.Fatal("no admission")
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if d.Wait(done) != 1 {
		t.Fatal("missing unfinished stream")
	}
	if _, ok := admit(ctx); ok {
		t.Fatal("admission during shutdown")
	}
	release()
	if d.Wait(ctx) != 0 {
		t.Fatal("unfinished")
	}
}
func TestDrainConcurrent(t *testing.T) {
	ctx, d := WithDrain(context.Background())
	limit, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		release, ok := admit(ctx)
		if !ok {
			t.Fatal("not admitted")
		}
		wg.Add(1)
		go func() { defer wg.Done(); release() }()
	}
	if d.Wait(limit) != 0 || limit.Err() != nil {
		t.Fatal("did not drain")
	}
	wg.Wait()
	if _, ok := admit(ctx); ok {
		t.Fatal("late admission")
	}
}
