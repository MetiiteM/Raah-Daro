package peer

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	PeersFileName = "peers.json"
)

// Peer represents an authenticated and pinned peer node.
type Peer struct {
	NodeID      string    `json:"node_id"`
	Fingerprint string    `json:"fingerprint"`
	Role        string    `json:"role"`
	LastAddress string    `json:"last_address"`
	PairedAt    time.Time `json:"paired_at"`
	Status      string    `json:"status"` // "paired", "active", "revoked"
}

// Store handles thread-safe persistence of paired peers.
type Store struct {
	parent   *Store
	only     string
	mu       sync.RWMutex
	baseDir  string
	filePath string
	peers    map[string]*Peer // keyed by NodeID
}

// NewStore initializes a peer store for a specific data directory.
func NewStore(baseDir string) (*Store, error) {
	if baseDir == "" {
		return nil, errors.New("base directory cannot be empty")
	}

	s := &Store{
		baseDir:  baseDir,
		filePath: filepath.Join(baseDir, PeersFileName),
		peers:    make(map[string]*Peer),
	}

	if err := s.load(); err != nil {
		return nil, err
	}

	return s, nil
}

func (s *Store) loadLocked() error {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.peers = make(map[string]*Peer)
			return nil
		}
		return fmt.Errorf("failed to read peers file: %w", err)
	}

	var list []*Peer
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("failed to parse peers file: %w", err)
	}

	s.peers = make(map[string]*Peer, len(list))
	for _, p := range list {
		s.peers[p.NodeID] = p
	}

	return nil
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

// Reload forces a fresh read of peers.json from disk into memory.
func (s *Store) Reload() error {
	if s.parent != nil {
		return s.parent.Reload()
	}
	return s.load()
}

func (s *Store) save() error {
	list := make([]*Peer, 0, len(s.peers))
	for _, p := range s.peers {
		list = append(list, p)
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to serialize peers: %w", err)
	}

	// Write atomically with 0600 permissions
	tmpFile := s.filePath + ".tmp"
	if err := os.WriteFile(tmpFile, data, 0600); err != nil {
		return fmt.Errorf("failed to write tmp peers file: %w", err)
	}
	_ = os.Chmod(tmpFile, 0600)

	if err := os.Rename(tmpFile, s.filePath); err != nil {
		return fmt.Errorf("failed to replace peers file: %w", err)
	}

	return nil
}

// AddOrUpdatePeer registers or updates a peer.
func (s *Store) AddOrUpdatePeer(p *Peer) error {
	if s.parent != nil {
		return errors.New("read-only peer view")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.peers[p.NodeID] = p
	return s.save()
}

// GetPeer retrieves a peer by NodeID.
func (s *Store) GetPeer(nodeID string) (*Peer, bool) {
	if s.parent != nil {
		if nodeID != s.only {
			return nil, false
		}
		return s.parent.GetPeer(nodeID)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	p, ok := s.peers[nodeID]
	return p, ok
}

// FindByFingerprint finds a peer by public key fingerprint.
// If not found in cache, re-reads from disk in case a new peer was added by another process.
func (s *Store) FindByFingerprint(fingerprint string) (*Peer, bool) {
	if s.parent != nil {
		p, ok := s.parent.FindByFingerprint(fingerprint)
		if !ok || p.NodeID != s.only {
			return nil, false
		}
		return p, true
	}
	s.mu.RLock()
	for _, p := range s.peers {
		if p.Fingerprint == fingerprint {
			s.mu.RUnlock()
			return p, true
		}
	}
	s.mu.RUnlock()

	// Reload from disk once and retry
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.loadLocked()
	for _, p := range s.peers {
		if p.Fingerprint == fingerprint {
			return p, true
		}
	}
	return nil, false
}

// ListPeers returns a slice of all stored peers, refreshing from disk.
func (s *Store) ListPeers() []*Peer {
	if s.parent != nil {
		if p, ok := s.GetPeer(s.only); ok && p.Status != "revoked" {
			return []*Peer{p}
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.loadLocked()

	list := make([]*Peer, 0, len(s.peers))
	for _, p := range s.peers {
		list = append(list, p)
	}
	return list
}

// RemovePeer deletes a peer by NodeID.
func (s *Store) RemovePeer(nodeID string) error {
	if s.parent != nil {
		return errors.New("read-only peer view")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.peers[nodeID]; !exists {
		return errors.New("peer not found")
	}

	delete(s.peers, nodeID)
	return s.save()
}

// TLSView restricts fingerprint verification to a single paired node.
// Carriers can enumerate only that node. Mutating operations are rejected.
func (s *Store) TLSView(node string) *Store { return &Store{parent: s, only: node} }
