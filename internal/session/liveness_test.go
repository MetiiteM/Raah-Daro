package session

import (
	"net"
	"testing"
	"time"
)

func TestAdaptiveSilenceBoundedByPayloadAndConfiguredDeadline(t *testing.T) {
	now := time.Now().UTC()
	s := &Session{cfg: DefaultConfig(), carrier: "tcp-tls", activeDead: 6 * time.Second, lastSeen: now.Add(-6 * time.Second)}
	if !s.silenceExpiredLocked(now) {
		t.Fatal("silent peer must expire on schedule")
	}
	s.lastPayloadRead.Store(now.Add(-time.Second).UnixNano())
	if s.silenceExpiredLocked(now) {
		t.Fatal("recent inbound payload was ignored at adaptive deadline")
	}
	s.lastPayloadRead.Store(now.Add(-4 * time.Second).UnixNano())
	if !s.silenceExpiredLocked(now) {
		t.Fatal("old payload granted grace")
	}
	s.lastPayloadRead.Store(now.UnixNano())
	s.cfg.AdaptiveTimers = false
	if !s.silenceExpiredLocked(now) {
		t.Fatal("fixed timeout extended")
	}
	s.cfg.AdaptiveTimers = true
	s.lastSeen = now.Add(-12 * time.Second)
	if !s.silenceExpiredLocked(now) {
		t.Fatal("payload kept a control-dead session alive past configured deadline")
	}
	s.lastSeen = now
	if err := s.closeWithReason("", true); err != nil || s.closed {
		t.Fatal("concurrent heartbeat failed to cancel stale timeout")
	}
}

func TestPayloadReadDoesNotRefreshControlOrDirectionalEvidence(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	s := &Session{cfg: DefaultConfig(), carrier: "tcp-tls", activeDead: 6 * time.Second, lastSeen: time.Now().UTC().Add(-7 * time.Second)}
	seen := s.lastSeen
	c := &trackedDataConn{Conn: a, sess: s}
	go func() { _, _ = b.Write([]byte("x")) }()
	if _, err := c.Read(make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if s.silenceExpiredLocked(time.Now().UTC()) || !s.lastSeen.Equal(seen) || !s.confirmedUpSince.IsZero() {
		t.Fatal("payload should grant bounded teardown grace only")
	}
}
