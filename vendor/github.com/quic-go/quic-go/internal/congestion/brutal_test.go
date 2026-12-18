package congestion

import (
	"testing"
	"time"

	"github.com/quic-go/quic-go/internal/monotime"
	"github.com/quic-go/quic-go/internal/protocol"
	"github.com/quic-go/quic-go/internal/utils"
)

func TestBrutalSenderSurvivesThirtyPercentPacketLoss(t *testing.T) {
	var rtt utils.RTTStats
	rtt.UpdateRTT(80*time.Millisecond, 0)
	var stats utils.ConnectionStats

	b := NewBrutalSender(&rtt, &stats, 1200, 50)
	now := monotime.Now()

	initialCWND := b.GetCongestionWindow()
	if initialCWND < 1200*brutalMinCWNDPackets {
		t.Fatalf("unexpectedly small initial CWND: %d", initialCWND)
	}

	// Simulate 500 packets with deterministic 30% packet loss.
	for i := protocol.PacketNumber(1); i <= 500; i++ {
		b.OnPacketSent(now, 0, i, 1200, true)
		now = now.Add(200 * time.Microsecond)
		if i%10 < 3 {
			b.OnCongestionEvent(i, 1200, initialCWND/2)
		} else {
			b.OnPacketAcked(i, 1200, initialCWND/2, now)
		}
	}

	cwndAfterLoss := b.GetCongestionWindow()
	if cwndAfterLoss < initialCWND {
		t.Fatalf("Brutal CWND collapsed under 30%% loss: initial=%d after=%d", initialCWND, cwndAfterLoss)
	}
	if eff := b.effectiveRate(); eff <= b.targetRate || eff > 2*b.targetRate {
		t.Fatalf("expected compensated effectiveRate in (1x, 2x] targetRate=%d, got=%d", b.targetRate, eff)
	}
	if b.CanSend(brutalMaxCWNDBytes) {
		t.Fatal("safety cap failed: CanSend returned true at brutalMaxCWNDBytes")
	}
	if !b.CanSend(initialCWND / 2) {
		t.Fatal("expected CanSend true under compensated brutal window")
	}
}

type windowClock struct{ now monotime.Time }

func (c *windowClock) Now() monotime.Time { return c.now }
func TestOutcomeWindow(t *testing.T) {
	for _, loss := range []int{0, 20, 30, 40, 50, 90, 100} {
		for _, reverse := range []bool{true, false} {
			c := &windowClock{now: monotime.Time(time.Second)}
			s := NewBrutalSender(nil, nil, 1200, 100)
			s.clock = c
			for i := 0; i < 100; i++ {
				j := i
				if reverse {
					j = 99 - i
				}
				if j < loss {
					s.OnCongestionEvent(0, 1200, 0)
				} else {
					s.OnPacketAcked(0, 1200, 0, c.now)
				}
			}
			if got := s.window.ratio(c.now); got != float64(loss)/100 {
				t.Fatalf("loss %d got %v", loss, got)
			}
			want := Bandwidth(float64(s.targetRate) / (1 - float64(min(loss, 50))/100))
			if got := s.effectiveRate(); got != want {
				t.Fatalf("%d: %d want %d", loss, got, want)
			}
			c.now = c.now.Add(time.Second)
			if s.effectiveRate() != s.targetRate {
				t.Fatal("stale loss")
			}
		}
	}
}
func TestSlidingExpiry(t *testing.T) {
	var w packetWindow
	w.record(0, true)
	w.record(monotime.Time(500*time.Millisecond), false)
	if w.ratio(monotime.Time(999*time.Millisecond)) != 0.5 {
		t.Fatal("premature expiry")
	}
	if w.ratio(monotime.Time(time.Second)) != 0 || w.total.acked != 1 {
		t.Fatal("rolling expiry")
	}
}
func TestBoundedWindow(t *testing.T) {
	var r utils.RTTStats
	r.UpdateRTT(14758*time.Millisecond, 0)
	s := NewBrutalSender(&r, nil, 1200, 10000)
	if s.GetCongestionWindow() != brutalMaxCWNDBytes {
		t.Fatal("window overflow")
	}
}
