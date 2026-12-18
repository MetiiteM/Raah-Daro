package forwarder

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"sync"
	"time"
)

const resumeRegistryLimit = 128

// ResumePath identifies the negotiated peer and carrier for a forwarding stream.
type ResumePath interface {
	ResumePath() (peerID, pathID string, capable bool)
}

// ResumeOpener opens another policy-eligible path to the same peer.
type ResumeOpener interface {
	OpenResumeStream(peerID, excludedPath string) (net.Conn, error)
}

type resumeBackupOpener interface {
	OpenReadyResumeBackup(peerID, excludedPath string) (net.Conn, error)
}

type resumeTransportHealth interface {
	ResumeTransportFailed() bool
}

func writeResumeHandshake(conn net.Conn, hdr StreamHeader, timeout time.Duration) error {
	_ = conn.SetDeadline(time.Now().Add(timeout))
	defer conn.SetDeadline(time.Time{})
	if err := WriteHeader(conn, hdr); err != nil {
		return err
	}
	return ReadAck(conn)
}

// CheckResumePath verifies that a negotiated carrier can open a forwarding
// stream, reach its egress handler, and return a response without dialing a target.
func CheckResumePath(conn net.Conn) error {
	defer conn.Close()
	return writeResumeHandshake(conn, StreamHeader{
		Version: ForwardHeaderVersion, Protocol: ProtoTCP, ResumeAction: "probe",
	}, 2*time.Second)
}

func openResumeBackup(ctx context.Context, opener resumeBackupOpener, peer, exclude string) net.Conn {
	opened := make(chan net.Conn)
	go func() {
		wire, err := opener.OpenReadyResumeBackup(peer, exclude)
		if err != nil {
			wire = nil
		}
		select {
		case opened <- wire:
		case <-ctx.Done():
			if wire != nil {
				_ = wire.Close()
			}
		}
	}()
	select {
	case wire := <-opened:
		return wire
	case <-ctx.Done():
		return nil
	}
}

func prepareResume(opener StreamOpener, first net.Conn, hdr *StreamHeader, listenerDone <-chan struct{}) *resumeConn {
	route, ok := first.(ResumePath)
	dial, canDial := opener.(ResumeOpener)
	if !ok || !canDial {
		return nil
	}
	peer, _, capable := route.ResumePath()
	if !capable || peer == "" {
		return nil
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil
	}
	hdr.ResumeID = hex.EncodeToString(id[:])
	hdr.ResumeAction = "open"
	resume := StreamHeader{Version: ForwardHeaderVersion, Protocol: ProtoTCP,
		ResumeID: hdr.ResumeID, ResumeAction: "attach"}
	// Serialize both attach paths. An accepted resume handshake replaces the
	// peer's old stream, even when the local carrier disconnected meanwhile.
	var attachMu sync.Mutex
	var logical *resumeConn
	logical = newResumeConn(func(previous *resumeLink, until time.Time) {
		_, exclude, _ := previous.Conn.(ResumePath).ResumePath()
		for time.Now().Before(until) {
			select {
			case <-logical.done:
				return
			case <-listenerDone:
				logical.stop()
				return
			default:
			}
			attachMu.Lock()
			logical.mu.Lock()
			waiting := logical.err == nil && logical.link == nil && logical.detachedAt.Add(resumeRetention) == until
			logical.mu.Unlock()
			if !waiting || !time.Now().Before(until) {
				attachMu.Unlock()
				return
			}
			stream, err := dial.OpenResumeStream(peer, exclude)
			if err == nil {
				if err = writeResumeHandshake(stream, resume, min(2*time.Second, time.Until(until))); err == nil {
					logical.attach(stream)
					attachMu.Unlock()
					return
				}
				_ = stream.Close()
			}
			attachMu.Unlock()
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-logical.done:
				timer.Stop()
				return
			case <-listenerDone:
				timer.Stop()
				logical.stop()
				return
			case <-timer.C:
			}
		}
	})
	if backup, ok := opener.(resumeBackupOpener); ok {
		logical.earlyResume = func(previous *resumeLink, until time.Time) {
			attachMu.Lock()
			defer attachMu.Unlock()
			logical.mu.Lock()
			canHandoff := logical.err == nil && logical.link == previous && logical.acked < logical.sent
			logical.mu.Unlock()
			if !canHandoff || !time.Now().Before(until) {
				return
			}
			_, exclude, _ := previous.Conn.(ResumePath).ResumePath()
			began := time.Now()
			deadline := began.Add(time.Second)
			if until.Before(deadline) {
				deadline = until
			}
			ctx, cancel := context.WithDeadline(context.Background(), deadline)
			defer cancel()
			wire := openResumeBackup(ctx, backup, peer, exclude)
			if wire == nil {
				return
			}
			if err := writeResumeHandshake(wire, resume, time.Until(deadline)); err != nil {
				_ = wire.Close()
				return
			}
			logical.attachWithHandoff(wire, began)
		}
	}
	return logical
}

type resumeKey struct {
	peer string
	id   string
}

type resumeEntry struct {
	conn *resumeConn
}

// ResumeRegistry is shared by the authenticated carrier sessions in one daemon.
// The limit is independent of peer-supplied IDs and also covers in-flight opens.
type ResumeRegistry struct {
	mu      sync.Mutex
	streams map[resumeKey]resumeEntry
}

func NewResumeRegistry() *ResumeRegistry {
	return &ResumeRegistry{streams: make(map[resumeKey]resumeEntry)}
}

func (r *ResumeRegistry) reserve(key resumeKey) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.streams[key]; exists || len(r.streams) >= resumeRegistryLimit {
		return false
	}
	r.streams[key] = resumeEntry{}
	return true
}

func (r *ResumeRegistry) remove(key resumeKey) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.streams, key)
}

func (r *ResumeRegistry) create(key resumeKey) *resumeConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	logical := newResumeConn(nil)
	r.streams[key] = resumeEntry{conn: logical}
	return logical
}

func (r *ResumeRegistry) get(key resumeKey) *resumeConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.streams[key].conn
}

func handleResumeControl(stream net.Conn, hdr *StreamHeader, registry *ResumeRegistry) (*resumeRegistryOpen, error) {
	if hdr.ResumeAction == "" && hdr.ResumeID == "" {
		return nil, nil
	}
	path, ok := stream.(ResumePath)
	if !ok || registry == nil || hdr.Protocol != ProtoTCP {
		return nil, errors.New("resume capability is unavailable")
	}
	peer, _, capable := path.ResumePath()
	if !capable || peer == "" {
		return nil, errors.New("resume must use a negotiated carrier")
	}
	if hdr.ResumeAction == "probe" && hdr.ResumeID == "" && hdr.TargetAddr == "" {
		_ = WriteAck(stream, "")
		_ = stream.Close()
		return &resumeRegistryOpen{}, nil
	}
	id, err := hex.DecodeString(hdr.ResumeID)
	if err != nil || len(id) != 16 {
		return nil, errors.New("invalid resumable connection identifier")
	}
	key := resumeKey{peer: peer, id: hex.EncodeToString(id)}
	switch hdr.ResumeAction {
	case "attach":
		logical := registry.get(key)
		if logical == nil || hdr.TargetAddr != "" {
			return nil, errors.New("resumable connection is unavailable")
		}
		if err := WriteAck(stream, ""); err != nil {
			_ = stream.Close()
			return &resumeRegistryOpen{}, nil
		}
		_ = stream.SetDeadline(time.Time{})
		logical.attach(stream)
		return &resumeRegistryOpen{}, nil
	case "open":
		if !registry.reserve(key) {
			return nil, errors.New("resumable connections limit reached or duplicate identifier")
		}
		return &resumeRegistryOpen{registry: registry, key: key}, nil
	default:
		return nil, errors.New("unknown resumable connection action")
	}
}

type resumeRegistryOpen struct {
	registry *ResumeRegistry
	key      resumeKey
}
