package linktest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Only the observed TCP peer can receive a callback. Never accept a caller
// supplied target, port map, credential list, or nested reverse request.
type reverseSpec struct {
	Protocol, Host, Ticket            string
	Port                              int
	Mode                              TestMode
	Pings, Bytes, Streams             int
	Interval, Timeout, Speed, Minimum time.Duration
}
type reverseFrame struct {
	Row    ProtocolResult
	Done   bool
	Reason string
}

func reversible(p string) bool {
	switch p {
	case "asymmetric-quic", "tcp-tls", "wss-tls", "quic", "h2-tls", "split-http", "udp-obfs", "wg-udp", "dnstt", "icmp", "tcp-tls-chrome", "tcp-tls-stealth":
		return true
	}
	return false
}

func (s *Server) reverseRequest(c *tls.Conn, r io.Reader, n int) {
	enc := json.NewEncoder(c)
	reject := func(msg string) { _ = enc.Encode(reverseFrame{Done: true, Reason: msg}) }
	raw := make([]byte, n)
	if _, err := io.ReadFull(r, raw); err != nil {
		return
	}
	var q reverseSpec
	peer, _, err := net.SplitHostPort(c.RemoteAddr().String())
	if err != nil || json.Unmarshal(raw, &q) != nil || !reversible(q.Protocol) ||
		(q.Protocol == "dnstt" && !s.cfg.EnableDNS) || q.Port < 1024 || q.Port > 65535 ||
		(q.Host != "" && !net.ParseIP(q.Host).Equal(net.ParseIP(peer))) ||
		len(q.Ticket) != 20 || !strings.HasPrefix(q.Ticket, "LT1-") || strings.ContainsAny(q.Ticket, " \r\n\t") ||
		q.Pings < 1 || q.Pings > 240 || q.Bytes < 1 || q.Bytes > maxProbePayload || q.Streams < 1 || q.Streams > 16 ||
		q.Timeout <= 0 || q.Timeout > 30*time.Second || q.Speed < 0 || q.Speed > 90*time.Second || q.Interval < 0 || q.Interval > 5*time.Second || q.Minimum < 0 || q.Minimum > 90*time.Second {
		reject("callback disabled or invalid peer, port or benchmark limits")
		return
	}
	if q.Protocol == "icmp" {
		reject("SKIPPED: icmp linktest requires Linux CAP_NET_RAW (emergency opt-in carrier)")
		return
	}
	select {
	case s.reverseSlot <- struct{}{}:
		defer func() { <-s.reverseSlot }()
	default:
		reject("reverse benchmark busy")
		return
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Minute))
	ctx, cancel := context.WithTimeout(s.life, 5*time.Minute)
	defer cancel()
	go func() { var b [1]byte; _, _ = c.Read(b[:]); cancel() }()
	cfg := RunConfig{skipMTU: true, TargetHost: peer, Token: q.Ticket, Mode: q.Mode, BasePort: q.Port, Protocols: []string{q.Protocol}, ProtocolPorts: map[string]int{q.Protocol: q.Port}, PingCount: q.Pings, PayloadBytes: q.Bytes, StreamCount: q.Streams, EchoInterval: q.Interval, Timeout: q.Timeout, SpeedDuration: q.Speed, MinSpeedDuration: q.Minimum}
	_, err = RunWithProgress(ctx, cfg, func(rep Report) {
		if len(rep.Results) != 1 {
			return
		}
		if enc.Encode(reverseFrame{Row: rep.Results[0], Done: rep.Done}) != nil {
			cancel()
		}
	})
	if err != nil {
		reject("reverse benchmark rejected")
	}
}

func reverseRow(ctx context.Context, cfg RunConfig, p string, update func(ProtocolResult)) error {
	if p == "asymmetric-quic" {
		if err := checkAsymmetricCapability(); err != nil {
			return fmt.Errorf("non-spoofed asymmetric-quic unavailable: %w", err)
		}
	}
	if !reversible(p) {
		return errors.New("no authenticated callback adapter for " + p)
	}
	handshake, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	conn, err := dialProtocol(handshake, cfg, "tcp-tls", cfg.ProtocolPorts["tcp-tls"])
	if err != nil {
		return fmt.Errorf("reverse control unavailable: %w", err)
	}
	defer conn.Close()
	c := conn.(*tls.Conn)
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	bind := cfg.ReverseBind
	if bind == "" {
		bind, _, _ = net.SplitHostPort(c.LocalAddr().String())
	}
	if net.ParseIP(bind) == nil {
		return errors.New("reverse bind must be a local IP")
	}
	port := cfg.ReversePort
	if port == 0 {
		// Pick an ephemeral port for this row. The actual bind below must also succeed.
		_, _, network := protocolMetadata(p, cfg)
		if network == "udp" {
			pc, e := net.ListenPacket("udp", net.JoinHostPort(bind, "0"))
			if e != nil {
				return e
			}
			port = pc.LocalAddr().(*net.UDPAddr).Port
			_ = pc.Close()
		} else {
			ln, e := net.Listen("tcp", net.JoinHostPort(bind, "0"))
			if e != nil {
				return e
			}
			port = ln.Addr().(*net.TCPAddr).Port
			_ = ln.Close()
		}
	}
	if port < 1024 || port > 65535 {
		return errors.New("reverse port outside 1024..65535")
	}
	srv, err := StartServer(ServerConfig{BindAddr: bind, BasePort: port, only: p, EnableDNS: p == "dnstt"})
	if err != nil {
		return fmt.Errorf("reverse listener unavailable: %w", err)
	}
	defer srv.Close()
	if p == "asymmetric-quic" && !srv.AsymReady() {
		return fmt.Errorf("asymmetric-quic unavailable: %s", srv.AsymNote())
	}
	q := reverseSpec{Protocol: p, Port: port, Ticket: srv.Token(), Host: cfg.ReverseHost, Mode: cfg.Mode, Pings: cfg.PingCount, Bytes: cfg.PayloadBytes, Streams: cfg.StreamCount, Interval: cfg.EchoInterval, Timeout: cfg.Timeout, Speed: cfg.SpeedDuration, Minimum: cfg.MinSpeedDuration}
	body, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_ = c.SetDeadline(time.Now().Add(cfg.Timeout))
	if _, err = fmt.Fprintf(c, "LT1 %s reverse %d\n%s", cfg.Token, len(body), body); err != nil {
		return err
	}
	dec := json.NewDecoder(io.LimitReader(c, 4<<20))
	for {
		var f reverseFrame
		if err = dec.Decode(&f); err != nil {
			return fmt.Errorf("callback not confirmed: %w", err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Minute))
		if f.Reason != "" {
			return errors.New(f.Reason)
		}
		row := f.Row
		if row.Protocol != p {
			return errors.New("unexpected callback result")
		}
		if row.Status == StatusBlocked || row.Status == StatusSkipped {
			return fmt.Errorf("callback unreachable: %s", row.Error)
		}
		row.Direction = "reverse"
		row.Recommended = false
		row.Upload, row.Download = row.Download, row.Upload
		row.UploadMbps, row.DownloadMbps = row.DownloadMbps, row.UploadMbps
		row.PeakUploadMbps, row.PeakDownloadMbps = row.PeakDownloadMbps, row.PeakUploadMbps
		switch row.Phase {
		case "UPLOAD":
			row.Phase = "DOWNLOAD"
		case "DOWNLOAD":
			row.Phase = "UPLOAD"
		}
		update(row)
		if f.Done {
			return nil
		}
	}
}

func runMatrix(ctx context.Context, cfg RunConfig, onUpdate func(Report)) (Report, error) {
	if cfg.Direction != "both" && cfg.Direction != "reverse" {
		return Report{}, errors.New("direction must be direct, reverse or both")
	}
	if strings.TrimSpace(cfg.TargetHost) == "" || strings.TrimSpace(cfg.Token) == "" {
		return Report{}, errors.New("target host and token required")
	}
	if cfg.Mode != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.Mode.maxDuration())
		defer cancel()
	}
	rep := Report{TargetHost: cfg.TargetHost, StartedAt: time.Now().UTC(), Mode: cfg.Mode, Preset: cfg.Preset, Phase: "STABILITY"}
	emit := func() {
		if !rep.Done {
			recomputeOverallProgressLocked(&rep)
		}
		snap := cloneReportLocked(&rep)
		if onUpdate != nil {
			onUpdate(snap)
		}
		if cfg.Publish != nil {
			cfg.Publish(cfg.TargetHost, snap.observation())
		}
	}
	both := cfg.Direction == "both"
	for _, p := range cfg.Protocols {
		p = strings.ToLower(strings.TrimSpace(p))
		for _, d := range []string{"direct", "reverse"} {
			if d == "direct" && !both {
				continue
			}
			rep.Results = append(rep.Results, ProtocolResult{Protocol: p, Direction: d, Status: StatusWaiting, Phase: "WAITING"})
		}
	}
	emit()
	if both {
		direct := cfg
		direct.Direction = "direct"
		direct.Publish = nil
		_, err := RunWithProgress(ctx, direct, func(s Report) {
			if !s.Done {
				rep.Phase = s.Phase
			}
			rep.PathMTU = s.PathMTU
			rep.RecommendedMSS = s.RecommendedMSS
			for i, r := range s.Results {
				r.Recommended = false
				rep.Results[2*i] = r
			}
			emit()
		})
		if err != nil {
			return Report{}, err
		}
	}
	if !both {
		rep.PathMTU = probePathMTU(ctx, cfg)
		rep.RecommendedMSS = recommendedMSS(rep.PathMTU)
	}
	rep.Phase = "REVERSE"
	for i, r := range rep.Results {
		if r.Direction != "reverse" {
			continue
		}
		if ctx.Err() != nil {
			rep.Results[i].Status = StatusCancelled
			rep.Results[i].Phase = "CANCELLED"
			continue
		}
		if err := reverseRow(ctx, cfg, r.Protocol, func(row ProtocolResult) { rep.Results[i] = row; emit() }); err != nil {
			row := &rep.Results[i]
			row.Status = StatusSkipped
			row.Phase = "SKIPPED"
			row.ProgressPct = 100
			row.Error = err.Error()
			if ctx.Err() != nil {
				row.Status = StatusCancelled
				row.Phase = "CANCELLED"
			}
			emit()
		}
	}
	finalizeReport(&rep, cfg)
	if ctx.Err() != nil {
		rep.Phase = "CANCELLED"
	}
	emit()
	return rep, nil
}
