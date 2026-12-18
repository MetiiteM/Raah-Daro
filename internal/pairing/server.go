package pairing

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"raah-daro/internal/identity"
	"raah-daro/internal/peer"
)

// Server handles incoming pairing requests over TLS 1.3.
type Server struct {
	id        *identity.Identity
	mgr       *Manager
	peerStore *peer.Store
	addr      string
	listener  net.Listener
	tlsConfig *tls.Config

	mu       sync.Mutex
	closed   bool
	stopChan chan struct{}
}

// NewServer initializes a new pairing server.
func NewServer(id *identity.Identity, mgr *Manager, peerStore *peer.Store, addr string) (*Server, error) {
	if id == nil {
		return nil, errors.New("identity cannot be nil")
	}
	if mgr == nil {
		return nil, errors.New("manager cannot be nil")
	}
	if peerStore == nil {
		return nil, errors.New("peer store cannot be nil")
	}

	cert, err := tls.X509KeyPair(id.CertificatePEM, id.PrivateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to load TLS key pair: %w", err)
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		NextProtos:   []string{PairALPN},
	}

	return &Server{
		id:        id,
		mgr:       mgr,
		peerStore: peerStore,
		addr:      addr,
		tlsConfig: tlsConfig,
		stopChan:  make(chan struct{}),
	}, nil
}

// Start begins listening on the configured address.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("failed to bind TCP listener on %s: %w", s.addr, err)
	}

	tlsLn := tls.NewListener(ln, s.tlsConfig)

	s.mu.Lock()
	s.listener = tlsLn
	s.mu.Unlock()

	go s.acceptLoop(tlsLn)
	return nil
}

// Addr returns the bound listener network address.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return nil
	}
	return s.listener.Addr()
}

// Close stops the pairing server.
func (s *Server) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil
	}
	s.closed = true
	close(s.stopChan)

	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

func (s *Server) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-s.stopChan:
				return
			default:
				// Listener closed or transient error
				return
			}
		}

		go s.handleConnection(conn)
	}
}

func (s *Server) handleConnection(conn net.Conn) {
	defer conn.Close()

	// Timeout to prevent slowloris-style resource exhaustion
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))

	tlsConn, ok := conn.(*tls.Conn)
	if !ok {
		return
	}

	if err := tlsConn.Handshake(); err != nil {
		return
	}

	state := tlsConn.ConnectionState()
	if state.NegotiatedProtocol != PairALPN {
		// Wrong protocol ALPN, abort immediately
		return
	}

	// Extract TLS keying material
	exporter, err := state.ExportKeyingMaterial(ExporterLabel, nil, ExporterLength)
	if err != nil {
		return
	}

	decoder := json.NewDecoder(conn)
	encoder := json.NewEncoder(conn)

	var req PairRequest
	if err := decoder.Decode(&req); err != nil {
		_ = encoder.Encode(PairResponse{
			Success:      false,
			ErrorMessage: "malformed request payload",
		})
		return
	}

	// Verify and consume pairing code
	code, err := s.mgr.VerifyAndConsume(req.RawCode, exporter, req.ClientFingerprint, req.Proof, time.Now().UTC())
	if err != nil {
		_ = encoder.Encode(PairResponse{
			Success:      false,
			ErrorMessage: err.Error(),
		})
		return
	}

	remoteAddr, _, _ := net.SplitHostPort(conn.RemoteAddr().String())

	// Save peer
	newPeer := &peer.Peer{
		NodeID:      req.ClientNodeID,
		Fingerprint: req.ClientFingerprint,
		Role:        req.ClientRole,
		LastAddress: remoteAddr,
		PairedAt:    time.Now().UTC(),
		Status:      "paired",
	}

	if err := s.peerStore.AddOrUpdatePeer(newPeer); err != nil {
		_ = encoder.Encode(PairResponse{
			Success:      false,
			ErrorMessage: "failed to persist peer identity",
		})
		return
	}

	// Respond with success and server identity
	_ = encoder.Encode(PairResponse{
		Success:           true,
		ServerNodeID:      s.id.NodeID,
		ServerFingerprint: s.id.Fingerprint,
		ServerRole:        s.id.Role,
	})

	_ = code // Consumed successfully
}
