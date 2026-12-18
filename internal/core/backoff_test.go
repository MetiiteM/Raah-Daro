package core

import (
	"testing"
	"time"
)

func TestBackoffDeterministicGrowthAndCap(t *testing.T) {
	b := NewBackoff(BackoffConfig{
		MinDelay:    100 * time.Millisecond,
		MaxDelay:    500 * time.Millisecond,
		Factor:      2.0,
		JitterRatio: 0.0,
	})

	expected := []time.Duration{
		100 * time.Millisecond,
		200 * time.Millisecond,
		400 * time.Millisecond,
		500 * time.Millisecond,
		500 * time.Millisecond,
	}

	for i, exp := range expected {
		got := b.Next()
		if got != exp {
			t.Fatalf("attempt %d: expected %v, got %v", i, exp, got)
		}
	}

	if b.Attempt() != len(expected) {
		t.Fatalf("expected attempt count %d, got %d", len(expected), b.Attempt())
	}

	b.Reset()
	if b.Attempt() != 0 {
		t.Fatalf("expected attempt count 0 after reset, got %d", b.Attempt())
	}
	if got := b.Next(); got != 100*time.Millisecond {
		t.Fatalf("expected first delay after reset to be 100ms, got %v", got)
	}
}

func TestBackoffJitterBoundsAndOverflow(t *testing.T) {
	b := NewBackoff(BackoffConfig{
		MinDelay:    50 * time.Millisecond,
		MaxDelay:    400 * time.Millisecond,
		Factor:      2.0,
		JitterRatio: 0.25,
	})

	for i := 0; i < 100; i++ {
		d := b.Next()
		if d < 35*time.Millisecond || d > 400*time.Millisecond {
			t.Fatalf("attempt %d: delay %v out of expected bounds", i, d)
		}
	}
}
