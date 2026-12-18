package panel

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"raah-daro/internal/pairing"
	"raah-daro/internal/peer"
	"raah-daro/internal/store"
)

// =========================================================================
//  INTERACTIVE NODE PAIRING CENTER
// =========================================================================

func (s *Server) handlePairInfo(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	if s.cfg.DataDir == "" || !store.Exists(s.cfg.DataDir) {
		writeJSONError(w, http.StatusNotFound, "هویت گره در دایرکتوری داده یافت نشد.")
		return
	}
	id, err := store.LoadIdentity(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "خطا در بارگذاری هویت گره: "+err.Error())
		return
	}

	peersCount := 0
	if ps, err := peer.NewStore(s.cfg.DataDir); err == nil {
		peersCount = len(ps.ListPeers())
	}

	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	s.pairMu.Lock()
	hasActive := s.activePairSrv != nil
	activeStatus := "none"
	activeCode := ""
	activeExp := time.Time{}
	activeAddr := ""
	activeQR := ""
	if hasActive {
		activeStatus = "listening"
		activeCode = s.activePairRaw
		activeExp = s.activePairExp
		activeAddr = s.activePairAddr
		activeQR = s.activePairQR
	} else if s.activePaired != nil {
		activeStatus = "paired"
	}
	s.pairMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":          id.NodeID,
		"role":             id.Role,
		"fingerprint":      id.Fingerprint,
		"public_hint":      host,
		"peers_count":      peersCount,
		"controls_enabled": s.controlsEnabled(),
		"active_listener":  hasActive,
		"active_status":    activeStatus,
		"active_code":      activeCode,
		"active_expires":   activeExp,
		"active_address":   activeAddr,
		"active_qr":        activeQR,
	})
}

func (s *Server) handlePairStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	s.pairMu.Lock()
	defer s.pairMu.Unlock()

	active := s.activePairSrv != nil
	status := "none"
	if active {
		status = "listening"
		if s.activePairCode != nil && s.activePairCode.IsExpired(time.Now().UTC()) {
			status = "expired"
			_ = s.activePairSrv.Close()
			s.activePairSrv = nil
		}
	} else if s.activePaired != nil {
		status = "paired"
	}

	var pairedInfo any
	if s.activePaired != nil {
		pairedInfo = map[string]any{
			"node_id":     s.activePaired.NodeID,
			"role":        s.activePaired.Role,
			"fingerprint": s.activePaired.Fingerprint,
			"address":     s.activePaired.LastAddress,
			"paired_at":   s.activePaired.PairedAt,
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"active":      active,
		"status":      status,
		"code":        s.activePairRaw,
		"address":     s.activePairAddr,
		"expires_at":  s.activePairExp,
		"qr_data_uri": s.activePairQR,
		"paired_peer": pairedInfo,
	})
}

type pairListenRequest struct {
	Bind       string `json:"bind"`
	PublicAddr string `json:"public"`
	TTLSeconds int    `json:"ttl_seconds"`
}

func (s *Server) handlePairListen(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	if !s.controlsEnabled() {
		writeJSONError(w, http.StatusForbidden, "کنترل‌های تعاملی در این پنل فعال نیستند.")
		return
	}

	var req pairListenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "درخواست نامعتبر است: "+err.Error())
		return
	}

	if strings.TrimSpace(req.Bind) == "" {
		req.Bind = "0.0.0.0:8443"
	}
	if strings.TrimSpace(req.PublicAddr) == "" {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		_, pPort, _ := net.SplitHostPort(req.Bind)
		if pPort == "" {
			pPort = "8443"
		}
		req.PublicAddr = net.JoinHostPort(host, pPort)
	}

	ttl := 10 * time.Minute
	if req.TTLSeconds >= 60 && req.TTLSeconds <= 86400 {
		ttl = time.Duration(req.TTLSeconds) * time.Second
	}

	id, err := store.LoadIdentity(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "بارگذاری هویت گره ناموفق بود: "+err.Error())
		return
	}

	ps, err := peer.NewStore(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "بارگذاری مخزن همتاها ناموفق بود: "+err.Error())
		return
	}

	s.pairMu.Lock()
	if s.activePairSrv != nil {
		_ = s.activePairSrv.Close()
		s.activePairSrv = nil
	}
	s.activePaired = nil

	mgr := pairing.NewManager()
	code, encoded, err := pairing.GeneratePairingCode(id.Fingerprint, req.PublicAddr, ttl)
	if err != nil {
		s.pairMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, "تولید کد جفت‌سازی ناموفق بود: "+err.Error())
		return
	}
	mgr.Register(code, encoded)

	pairSrv, err := pairing.NewServer(id, mgr, ps, req.Bind)
	if err != nil {
		s.pairMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("ایجاد شنونده روی %s ناموفق بود: %v", req.Bind, err))
		return
	}

	if err := pairSrv.Start(); err != nil {
		s.pairMu.Unlock()
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("شروع شنونده روی %s ناموفق بود: %v", req.Bind, err))
		return
	}

	qrDataURI, _ := RenderQRDataURI(encoded)

	s.activePairSrv = pairSrv
	s.activePairMgr = mgr
	s.activePairCode = code
	s.activePairRaw = encoded
	s.activePairExp = code.ExpiresAt
	s.activePairQR = qrDataURI
	s.activePairAddr = req.PublicAddr
	initPeers := len(ps.ListPeers())
	s.pairMu.Unlock()

	go s.watchPairingSession(pairSrv, mgr, code, ps, initPeers)

	writeJSON(w, http.StatusOK, map[string]any{
		"success":        true,
		"status":         "listening",
		"code":           encoded,
		"public_address": req.PublicAddr,
		"fingerprint":    id.Fingerprint,
		"expires_at":     code.ExpiresAt,
		"ttl_seconds":    int(ttl.Seconds()),
		"qr_data_uri":    qrDataURI,
	})
}

func (s *Server) watchPairingSession(srv *pairing.Server, mgr *pairing.Manager, code *pairing.PairingCode, ps *peer.Store, initialPeers int) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for range ticker.C {
		s.pairMu.Lock()
		if s.activePairSrv != srv {
			s.pairMu.Unlock()
			return
		}

		peers := ps.ListPeers()
		if len(peers) > initialPeers || mgr.Count() == 0 {
			_ = srv.Close()
			s.activePairSrv = nil
			if len(peers) > 0 {
				s.activePaired = peers[len(peers)-1]
			}
			s.pairMu.Unlock()
			return
		}

		if code.IsExpired(time.Now().UTC()) {
			_ = srv.Close()
			s.activePairSrv = nil
			s.pairMu.Unlock()
			return
		}
		s.pairMu.Unlock()
	}
}

func (s *Server) handlePairCancel(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	if !s.controlsEnabled() {
		writeJSONError(w, http.StatusForbidden, "کنترل‌های تعاملی در این پنل فعال نیستند.")
		return
	}

	s.pairMu.Lock()
	if s.activePairSrv != nil {
		_ = s.activePairSrv.Close()
		s.activePairSrv = nil
	}
	s.activePairCode = nil
	s.activePairRaw = ""
	s.pairMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "پذیرش جفت‌سازی متوقف شد.",
	})
}

type pairDecodeRequest struct {
	Code string `json:"code"`
}

func (s *Server) handlePairDecode(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}

	var req pairDecodeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "درخواست نامعتبر است: "+err.Error())
		return
	}

	req.Code = strings.TrimSpace(req.Code)
	if req.Code == "" {
		writeJSONError(w, http.StatusBadRequest, "کد جفت‌سازی الزامی است.")
		return
	}

	c, err := pairing.Decode(req.Code)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "کد جفت‌سازی نامعتبر است: "+err.Error())
		return
	}

	now := time.Now().UTC()
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":       true,
		"version":     c.Version,
		"address":     c.Address,
		"fingerprint": c.IssuerFingerprint,
		"expires_at":  c.ExpiresAt,
		"expired":     c.IsExpired(now),
	})
}

type pairJoinRequest struct {
	Code           string `json:"code"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

func (s *Server) handlePairJoin(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	if !s.controlsEnabled() {
		writeJSONError(w, http.StatusForbidden, "کنترل‌های تعاملی در این پنل فعال نیستند.")
		return
	}

	var req pairJoinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "درخواست نامعتبر است: "+err.Error())
		return
	}

	req.Code = strings.TrimSpace(req.Code)
	if req.Code == "" {
		writeJSONError(w, http.StatusBadRequest, "کد جفت‌سازی الزامی است.")
		return
	}

	timeout := 15 * time.Second
	if req.TimeoutSeconds >= 5 && req.TimeoutSeconds <= 60 {
		timeout = time.Duration(req.TimeoutSeconds) * time.Second
	}

	id, err := store.LoadIdentity(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "بارگذاری هویت گره محلی ناموفق بود: "+err.Error())
		return
	}

	ps, err := peer.NewStore(s.cfg.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "بارگذاری مخزن همتاها ناموفق بود: "+err.Error())
		return
	}

	pairedPeer, err := pairing.JoinPairing(id, req.Code, ps, timeout)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "جفت‌سازی با همتا ناموفق بود: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"message": "جفت‌سازی با موفقیت انجام شد و هویت همتا تایید و ذخیره گردید.",
		"peer": map[string]any{
			"node_id":     pairedPeer.NodeID,
			"role":        pairedPeer.Role,
			"fingerprint": pairedPeer.Fingerprint,
			"address":     pairedPeer.LastAddress,
			"paired_at":   pairedPeer.PairedAt,
		},
	})
}
