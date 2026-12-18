package linktest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func protocolMetadata(proto string, cfg RunConfig) (kind string, port int, portProto string) {
	resolved := cfg.ProtocolPorts[proto]
	lookupPort := func(fallback int) int {
		if resolved > 0 {
			return resolved
		}
		return fallback
	}
	switch proto {
	case "tcp-tls":
		return "TLS 1.3 Direct", lookupPort(cfg.BasePort), "tcp"
	case "tcp-tls-stealth":
		return "Stealth Frag", lookupPort(cfg.BasePort + 4), "tcp"
	case "tcp-tls-chrome":
		return "uTLS Chrome", lookupPort(cfg.BasePort + 5), "tcp"
	case "h2-tls":
		return "HTTP/2 mTLS", lookupPort(cfg.BasePort + 6), "tcp"
	case "wss-tls":
		return "CDN WebSocket", lookupPort(cfg.WSSPort), "tcp"
	case "split-http":
		return "Split HTTP / xhttp", lookupPort(cfg.BasePort + 7), "tcp"
	case "ws-plain":
		return "HTTP WebSocket", lookupPort(cfg.BasePort + 8), "tcp"
	case "quic":
		return "Native QUIC", lookupPort(cfg.BasePort + 9), "udp"
	case "wg-udp":
		return "WG-style QUIC", lookupPort(cfg.BasePort + 10), "udp"
	case "dnstt":
		return "Emergency DNS", lookupPort(cfg.BasePort + 11), "udp"
	case "udp-obfs":
		return "ChaCha20 UDP", lookupPort(cfg.ObfsPort), "udp"
	case "asymmetric-quic":
		return "L3 Emergency", lookupPort(cfg.AsymPort), "udp"
	case "asymmetric-spoof":
		return "IP Spoof L3", lookupPort(cfg.AsymPort), "udp"
	default:
		return "Tunnel", lookupPort(cfg.BasePort), "tcp"
	}
}

func mapProtocolToCarrier(proto string) string {
	switch proto {
	case "tcp-tls", "tcp-tls-stealth", "tcp-tls-chrome":
		return "tcp-tls"
	case "h2-tls":
		return "h2-tls"
	case "wss-tls", "ws-plain":
		return "wss-tls"
	case "split-http":
		return "split-http"
	case "quic":
		return "quic"
	case "udp-obfs", "wg-udp", "dnstt":
		return proto
	case "asymmetric-quic", "asymmetric-spoof":
		return "asymmetric-quic"
	default:
		return "tcp-tls"
	}
}

// RunWithProgress executes a patient, two-phase bidirectional link test across all configured
// protocols, emitting thread-safe intermediate Report snapshots whenever rows advance.
func RunWithProgress(ctx context.Context, rawCfg RunConfig, onUpdate func(Report)) (Report, error) {
	mode, err := ParseTestMode(string(rawCfg.Mode))
	if err != nil {
		return Report{}, err
	}
	rawCfg.Mode = mode
	cfg := rawCfg.withDefaults()
	if cfg.Direction != "" && cfg.Direction != "direct" {
		return runMatrix(ctx, cfg, onUpdate)
	}
	if strings.TrimSpace(cfg.TargetHost) == "" {
		return Report{}, errors.New("target_host is required")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return Report{}, errors.New("token is required")
	}

	if mode != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, mode.maxDuration())
		defer cancel()
	}
	started := time.Now().UTC()
	rep := Report{
		Mode:       cfg.Mode,
		Preset:     cfg.Preset,
		Phase:      "STABILITY",
		StartedAt:  started,
		TargetHost: cfg.TargetHost,
		Results:    make([]ProtocolResult, len(cfg.Protocols)),
	}
	for i, p := range cfg.Protocols {
		pName := strings.ToLower(strings.TrimSpace(p))
		kind, port, pProto := protocolMetadata(pName, cfg)
		rep.Results[i] = ProtocolResult{
			Upload:   DirectionResult{Status: DirectionNotRun},
			Download: DirectionResult{Status: DirectionNotRun},
			Protocol: pName, Direction: "direct",
			Kind:        kind,
			Port:        port,
			PortProto:   pProto,
			Status:      StatusWaiting,
			Phase:       "WAITING",
			EchoesTotal: cfg.PingCount,
		}
	}

	var mu sync.Mutex
	var lastEmit time.Time
	var lastPublished time.Time
	var emitMu sync.Mutex
	emit := func(force bool) {
		if onUpdate == nil && cfg.Publish == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		mu.Lock()
		now := time.Now()
		if !force && now.Sub(lastEmit) < 180*time.Millisecond {
			mu.Unlock()
			return
		}
		lastEmit = now
		snap := cloneReportLocked(&rep)
		mu.Unlock()
		if onUpdate != nil {
			onUpdate(snap)
		}
		if cfg.Publish != nil && (snap.Done || now.Sub(lastPublished) >= time.Second) {
			lastPublished = now
			cfg.Publish(cfg.TargetHost, snap.observation())
		}
	}

	emit(true)

	// Phase 1: Concurrent patient stability sweep across all selected protocols & ports.
	var wg sync.WaitGroup
	probeSlots := make(chan struct{}, 12)
	for i := range rep.Results {
		i := i
		pName := rep.Results[i].Protocol
		port := rep.Results[i].Port
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case probeSlots <- struct{}{}:
				defer func() { <-probeSlots }()
			case <-ctx.Done():
				return
			}
			if ctx.Err() != nil {
				return
			}

			mu.Lock()
			rep.Results[i].Status = StatusProbing
			rep.Results[i].Phase = "STABILITY"
			mu.Unlock()
			emit(true)

			pCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
			t0 := time.Now()
			conn, err := dialProtocol(pCtx, cfg, pName, port)
			hsDur := time.Since(t0)
			cancel()

			if err != nil {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				var skipErr *asymSkipError
				if errors.As(err, &skipErr) {
					rep.Results[i].Status = StatusSkipped
					rep.Results[i].Phase = "SKIPPED"
				} else {
					rep.Results[i].Status = StatusBlocked
					rep.Results[i].Phase = "DOWN"
				}
				rep.Results[i].LossPct = 100
				rep.Results[i].ProgressPct = 100
				rep.Results[i].Error = err.Error()
				mu.Unlock()
				emit(true)
				return
			}

			mu.Lock()
			rep.Results[i].HandshakeMs = round1(float64(hsDur.Microseconds()) / 1000.0)
			mu.Unlock()

			// Clear initial short handshake deadline so multi-echo stability pacing runs safely.
			estimate := time.Duration(cfg.PingCount)*cfg.EchoInterval + cfg.Timeout*2 + 30*time.Second
			if cfg.Mode == ModeQuick {
				estimate = cfg.Timeout
			}
			if ds, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
				_ = ds.SetDeadline(time.Now().Add(estimate))
			}
			echoCtx, cancelEcho := context.WithTimeout(ctx, estimate)
			stopEcho := context.AfterFunc(echoCtx, func() { _ = conn.Close() })

			rtts, firstLossSec, pingErr := runStabilityEchoes(echoCtx, conn, cfg.Token, cfg.PingCount, cfg.EchoInterval, func(done, total int, sampleRTT float64) {
				mu.Lock()
				r := &rep.Results[i]
				r.EchoesDone = done
				r.EchoesTotal = total
				r.ProgressPct = (done * 60) / total
				if sampleRTT > 0 {
					if r.MinRTTMs == 0 || sampleRTT < r.MinRTTMs {
						r.MinRTTMs = round1(sampleRTT)
					}
					if sampleRTT > r.MaxRTTMs {
						r.MaxRTTMs = round1(sampleRTT)
					}
				}
				recomputeOverallProgressLocked(&rep)
				mu.Unlock()
				emit(false)
			})
			stopEcho()
			cancelEcho()
			_ = conn.Close()
			if ctx.Err() != nil {
				return
			}

			mu.Lock()
			r := &rep.Results[i]
			r.FirstLossAtSec = round1(firstLossSec)
			if len(rtts) == 0 {
				r.Status = StatusBlocked
				r.Phase = "DOWN"
				r.LossPct = 100
				r.ProgressPct = 100
				if pingErr != nil {
					r.Error = pingErr.Error()
				} else {
					r.Error = "no echo replies received"
				}
				recomputeOverallProgressLocked(&rep)
				mu.Unlock()
				emit(true)
				return
			}

			avgRTT, jitter, minRTT, maxRTT := computeExtendedRTTStats(rtts)
			lossPct := float64(cfg.PingCount-len(rtts)) * 100.0 / float64(cfg.PingCount)
			r.AvgRTTMs = round1(avgRTT)
			r.MinRTTMs = round1(minRTT)
			r.MaxRTTMs = round1(maxRTT)
			r.JitterMs = round1(jitter)
			r.LossPct = round1(lossPct)

			if lossPct > 25.0 {
				r.Status = StatusUnstable
				r.Phase = "UNSTABLE"
				r.ProgressPct = 100
				if firstLossSec > 0 && pingErr != nil {
					r.Error = fmt.Sprintf("dropped %.0f%% echoes (first loss at %.1fs: %v)", lossPct, firstLossSec, pingErr)
				} else if firstLossSec > 0 {
					r.Error = fmt.Sprintf("dropped %.0f%% echoes (first loss at %.1fs)", lossPct, firstLossSec)
				} else if pingErr != nil {
					r.Error = pingErr.Error()
				}
			} else {
				r.Status = StatusQueued
				r.Phase = "QUEUED"
				r.ProgressPct = 60
				if firstLossSec > 0 && lossPct > 0 {
					r.Error = fmt.Sprintf("first loss after %.1fs", firstLossSec)
				}
			}
			recomputeOverallProgressLocked(&rep)
			mu.Unlock()
			emit(true)
		}()
	}
	wg.Wait()

	// Optional Path MTU estimation on the best surviving transport.
	if ctx.Err() == nil && cfg.Mode != ModeQuick {
		mu.Lock()
		rep.Phase = "MTU_PROBE"
		mu.Unlock()
		emit(true)
		rep.PathMTU = probePathMTU(ctx, cfg, rep.Results)
	}

	// Phase 2: Sequential isolated throughput benchmarks on queued carriers.
	mu.Lock()
	rep.Phase = "SPEED"
	recomputeOverallProgressLocked(&rep)
	mu.Unlock()
	emit(true)

	for i := range rep.Results {
		mu.Lock()
		queued := rep.Results[i].Status == StatusQueued
		pName := rep.Results[i].Protocol
		port := rep.Results[i].Port
		lossPct := rep.Results[i].LossPct
		mu.Unlock()
		if !queued {
			continue
		}
		if ctx.Err() != nil {
			break
		}

		runDirection := func(upload bool, phase string, start, span int) DirectionResult {
			dirStart := time.Now()
			return benchmarkDirection(ctx, cfg, pName, port, upload, func(direction DirectionResult) {
				mu.Lock()
				row := &rep.Results[i]
				row.Status, row.Phase, row.ProgressPct = StatusSpeed, phase, start
				if cfg.SpeedDuration > 0 {
					ratio := time.Since(dirStart).Seconds() / cfg.SpeedDuration.Seconds()
					if ratio > 1 {
						ratio = 1
					} else if ratio < 0 {
						ratio = 0
					}
					row.ProgressPct += int(ratio * float64(span))
				} else if direction.TargetBytes > 0 {
					row.ProgressPct += int(min(direction.Bytes, direction.TargetBytes) * int64(span) / direction.TargetBytes)
				}
				if upload {
					row.Upload = direction
				} else {
					row.Download = direction
				}
				recomputeOverallProgressLocked(&rep)
				mu.Unlock()
				emit(direction.Bytes == 0)
			})
		}

		up := runDirection(true, "UPLOAD", 60, 19)
		down := DirectionResult{Status: DirectionNotRun}
		if ctx.Err() == nil {
			down = runDirection(false, "DOWNLOAD", 80, 19)
		}

		mu.Lock()
		r := &rep.Results[i]
		r.Upload, r.Download = up, down
		r.UploadMbps, r.PeakUploadMbps = up.Mbps, up.PeakMbps
		r.DownloadMbps, r.PeakDownloadMbps = down.Mbps, down.PeakMbps
		switch {
		case ctx.Err() != nil:
			mu.Unlock()
			continue
		case up.Status != DirectionPass || down.Status != DirectionPass || lossPct > 10:
			r.Status = StatusUnstable
		case lossPct > 0:
			r.Status = StatusLossy
		default:
			r.Status = StatusPass
		}
		r.Phase = string(r.Status)
		r.ProgressPct = 100
		r.Score = round1(computeScore(*r))
		recomputeOverallProgressLocked(&rep)
		mu.Unlock()
		emit(true)
	}

	if err := ctx.Err(); err != nil {
		rep.Done = true
		rep.Phase = "CANCELLED"
		if errors.Is(err, context.DeadlineExceeded) {
			rep.Phase = "TIMED_OUT"
		}
		rep.DurationMs = time.Since(rep.StartedAt).Milliseconds()
		for i := range rep.Results {
			row := &rep.Results[i]
			if !protocolFinished(row.Status) {
				row.Status, row.Phase = StatusCancelled, rep.Phase
			}
		}
		recomputeOverallProgressLocked(&rep)
	} else {
		finalizeReport(&rep, cfg)
	}
	emit(true)
	return rep, nil
}

func runStabilityEchoes(
	ctx context.Context,
	rw io.ReadWriter,
	token string,
	count int,
	interval time.Duration,
	onStep func(done, total int, sampleRTT float64),
) (rtts []float64, firstLossAtSec float64, err error) {
	if _, wErr := fmt.Fprintf(rw, "LT1 %s ping %d\n", token, count); wErr != nil {
		return nil, 0, wErr
	}
	br := bufio.NewReader(rw)
	rtts = make([]float64, 0, count)
	started := time.Now()
	var lastErr error

	for i := 0; i < count; i++ {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		t0 := time.Now()
		if _, wErr := fmt.Fprintf(rw, "%d\n", i); wErr != nil {
			if firstLossAtSec == 0 {
				firstLossAtSec = time.Since(started).Seconds()
			}
			lastErr = wErr
			break
		}
		line, rErr := br.ReadString('\n')
		if rErr != nil {
			if firstLossAtSec == 0 {
				firstLossAtSec = time.Since(started).Seconds()
			}
			lastErr = rErr
			break
		}
		if strings.HasPrefix(line, "ERR") {
			return nil, 0, errors.New(strings.TrimSpace(line))
		}
		if !strings.HasPrefix(line, "PONG") {
			return rtts, firstLossAtSec, fmt.Errorf("unexpected ping reply %q", strings.TrimSpace(line))
		}
		rtt := float64(time.Since(t0).Microseconds()) / 1000.0
		rtts = append(rtts, rtt)
		if onStep != nil {
			onStep(i+1, count, rtt)
		}
		if interval > 0 && i+1 < count {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				lastErr = ctx.Err()
				return rtts, firstLossAtSec, lastErr
			case <-timer.C:
			}
		}
	}
	return rtts, firstLossAtSec, lastErr
}

func benchmarkDirection(ctx context.Context, cfg RunConfig, proto string, port int, upload bool, onProgress func(DirectionResult)) DirectionResult {
	if proto == "dnstt" {
		cfg.PayloadBytes = min(cfg.PayloadBytes, 4096)
		cfg.SpeedDuration = 0
		cfg.MinSpeedDuration = 0
		cfg.StreamCount = 1
	}
	streams := max(1, cfg.StreamCount)
	maxStreams := streams
	timedMode := cfg.SpeedDuration > 0
	if timedMode {
		maxStreams = min(12, max(streams*2, streams+2))
	}
	switch proto {
	case "asymmetric-quic", "asymmetric-spoof":
		streams, maxStreams = 1, 1
	case "wss-tls", "ws-plain", "h2-tls", "split-http":
		if streams > 6 {
			streams = 6
		}
		if maxStreams > 6 {
			maxStreams = 6
		}
	case "udp-obfs":
		if maxStreams > 8 {
			maxStreams = 8
		}
	}

	perStream := cfg.PayloadBytes / streams
	if timedMode {
		perStream = clampInt(cfg.PayloadBytes, 250_000, 4_000_000)
		if proto == "split-http" || proto == "ws-plain" || proto == "udp-obfs" {
			perStream = clampInt(cfg.PayloadBytes, 250_000, 1_000_000)
		}
	} else if perStream < 32*1024 {
		perStream, streams, maxStreams = 32*1024, 1, 1
	}

	if proto == "dnstt" {
		perStream = 4096
	}
	targetBytes := int64(perStream) * int64(streams)
	if timedMode {
		targetBytes = 0
	}
	result := DirectionResult{Status: DirectionRunning, TargetBytes: targetBytes}
	onProgress(result)

	timeout := max(PresetProfile(cfg.Preset).SpeedTimeout, cfg.Timeout*3)
	if timedMode {
		timeout = max(timeout, cfg.SpeedDuration+cfg.Timeout*2+15*time.Second)
	}
	if cfg.Mode == ModeQuick {
		timeout = 5 * time.Second
	}
	bCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		mu              sync.Mutex
		connMu          sync.Mutex
		firstErr        error
		activeConns     = make(map[io.ReadWriteCloser]struct{})
		totalBytes      int64
		durationExpired atomic.Bool
	)
	registerConn := func(c io.ReadWriteCloser) {
		connMu.Lock()
		activeConns[c] = struct{}{}
		connMu.Unlock()
	}
	unregisterCloseConn := func(c io.ReadWriteCloser) {
		if c == nil {
			return
		}
		connMu.Lock()
		delete(activeConns, c)
		connMu.Unlock()
		_ = c.Close()
	}
	closeAllConns := func() {
		connMu.Lock()
		snapshot := make([]io.ReadWriteCloser, 0, len(activeConns))
		for c := range activeConns {
			snapshot = append(snapshot, c)
		}
		activeConns = make(map[io.ReadWriteCloser]struct{})
		connMu.Unlock()
		for _, c := range snapshot {
			_ = c.Close()
		}
	}

	initialConns := make([]io.ReadWriteCloser, 0, streams)
	var dialWg sync.WaitGroup
	var dialMu sync.Mutex
	connDeadline := max(cfg.Timeout*2, cfg.SpeedDuration+30*time.Second)
	for i := 0; i < streams; i++ {
		dialWg.Add(1)
		go func() {
			defer dialWg.Done()
			dCtx, stopDial := context.WithTimeout(bCtx, cfg.Timeout)
			conn, err := dialProtocol(dCtx, cfg, proto, port)
			stopDial()
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			if ds, ok := conn.(interface{ SetDeadline(time.Time) error }); ok {
				_ = ds.SetDeadline(time.Now().Add(connDeadline))
			}
			registerConn(conn)
			dialMu.Lock()
			initialConns = append(initialConns, conn)
			dialMu.Unlock()
		}()
	}
	dialWg.Wait()

	stopBench := context.AfterFunc(bCtx, closeAllConns)
	defer stopBench()
	defer closeAllConns()

	var satTimer *time.Timer
	if timedMode && len(initialConns) > 0 {
		satTimer = time.AfterFunc(cfg.SpeedDuration, func() {
			durationExpired.Store(true)
			cancel()
		})
		defer satTimer.Stop()
	}

	started := time.Now()
	peak, windowBytes, windowAt := 0.0, int64(0), started
	warmupCaptured, warmupBytes, warmupSec := false, int64(0), 0.0
	var lastIntervalMbps float64
	var steadySamples []float64
	activeStreamCount := len(initialConns)

	adaptiveBatchSize := func() int {
		if !timedMode {
			return perStream
		}
		mu.Lock()
		mbps := max(lastIntervalMbps, peak)
		mu.Unlock()
		batch := 500_000
		if mbps >= 250 {
			batch = 8_000_000
		} else if mbps >= 60 {
			batch = 4_000_000
		} else if mbps >= 12 {
			batch = 1_500_000
		}
		if proto == "split-http" || proto == "ws-plain" || proto == "udp-obfs" {
			batch = min(batch, 1_000_000)
		}
		return batch
	}

	var wg sync.WaitGroup
	runWorker := func(conn io.ReadWriteCloser) {
		defer wg.Done()
		defer unregisterCloseConn(conn)
		onChunk := func(n int64) {
			mu.Lock()
			defer mu.Unlock()
			totalBytes += n
			now := time.Now()
			elapsed := now.Sub(started).Seconds()
			if timedMode && !warmupCaptured && elapsed >= 1.0 {
				warmupCaptured = true
				warmupBytes = totalBytes
				warmupSec = elapsed
			}
			if seconds := now.Sub(windowAt).Seconds(); seconds >= 0.5 {
				cur := float64(totalBytes-windowBytes) * 8 / (seconds * 1e6)
				lastIntervalMbps = cur
				peak = max(peak, cur)
				if timedMode && elapsed >= 1.0 {
					steadySamples = append(steadySamples, cur)
				}
				windowAt, windowBytes = now, totalBytes
			}
			progress := result
			progress.Bytes = totalBytes
			onProgress(progress)
		}

		transfer := streamDownloadMeasured
		if upload {
			transfer = streamUploadMeasured
		}

		if !timedMode {
			if err := transfer(conn, cfg.Token, perStream, onChunk); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
			return
		}

		batch := 0
		for bCtx.Err() == nil && !durationExpired.Load() {
			err := transfer(conn, cfg.Token, adaptiveBatchSize(), onChunk)
			if err == nil {
				batch++
				continue
			}
			if bCtx.Err() != nil || durationExpired.Load() {
				return
			}
			if batch > 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
				unregisterCloseConn(conn)
				dCtx, stopDial := context.WithTimeout(bCtx, cfg.Timeout)
				nextConn, dErr := dialProtocol(dCtx, cfg, proto, port)
				stopDial()
				if dErr != nil {
					if bCtx.Err() == nil && !durationExpired.Load() {
						mu.Lock()
						if firstErr == nil {
							firstErr = dErr
						}
						mu.Unlock()
					}
					return
				}
				if ds, ok := nextConn.(interface{ SetDeadline(time.Time) error }); ok {
					_ = ds.SetDeadline(time.Now().Add(connDeadline))
				}
				registerConn(nextConn)
				conn = nextConn
				batch = 0
				continue
			}
			mu.Lock()
			if firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
			return
		}
	}

	for _, initConn := range initialConns {
		wg.Add(1)
		go runWorker(initConn)
	}

	// Intelligent monitor: dynamically scales streams for high-BDP paths and stops early once speed stabilizes on a plateau.
	stopMonitor := make(chan struct{})
	var monitorWg sync.WaitGroup
	if timedMode && len(initialConns) > 0 {
		minDur := cfg.MinSpeedDuration
		if minDur <= 0 || minDur > cfg.SpeedDuration {
			minDur = max(cfg.SpeedDuration/2, 500*time.Millisecond)
		}
		monitorWg.Add(1)
		go func() {
			defer monitorWg.Done()
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			lastTickBytes := int64(0)
			lastTickAt := started
			var monitorSamples []float64
			for {
				select {
				case <-stopMonitor:
					return
				case <-bCtx.Done():
					return
				case now := <-ticker.C:
					el := now.Sub(started)
					dt := now.Sub(lastTickAt).Seconds()
					if dt <= 0 {
						continue
					}
					mu.Lock()
					curTotal := totalBytes
					curPeak := peak
					curStreams := activeStreamCount
					deltaMbps := float64(curTotal-lastTickBytes) * 8 / (dt * 1e6)
					lastTickBytes = curTotal
					lastTickAt = now
					if deltaMbps > curPeak {
						peak = deltaMbps
						curPeak = deltaMbps
					}
					if el >= time.Second {
						monitorSamples = append(monitorSamples, deltaMbps)
					}
					mu.Unlock()

					// Adaptive concurrency ramp-up when throughput shows headroom.
					if el >= 1500*time.Millisecond && curStreams < maxStreams && deltaMbps >= 15.0 && bCtx.Err() == nil {
						add := min(2, maxStreams-curStreams)
						mu.Lock()
						activeStreamCount += add
						mu.Unlock()
						for k := 0; k < add; k++ {
							wg.Add(1)
							go func() {
								dCtx, stopDial := context.WithTimeout(bCtx, cfg.Timeout)
								c, err := dialProtocol(dCtx, cfg, proto, port)
								stopDial()
								if err != nil {
									wg.Done()
									return
								}
								if bCtx.Err() != nil || durationExpired.Load() {
									_ = c.Close()
									wg.Done()
									return
								}
								if ds, ok := c.(interface{ SetDeadline(time.Time) error }); ok {
									_ = ds.SetDeadline(time.Now().Add(connDeadline))
								}
								registerConn(c)
								runWorker(c)
							}()
						}
					}

					// Smart plateau convergence once MinSpeedDuration has elapsed.
					if el >= minDur && len(monitorSamples) >= 6 {
						tail := monitorSamples[len(monitorSamples)-6:]
						minW, maxW := tail[0], tail[0]
						for _, v := range tail[1:] {
							if v < minW {
								minW = v
							}
							if v > maxW {
								maxW = v
							}
						}
						if maxW > 0 && (maxW-minW)/maxW <= 0.14 && maxW <= curPeak*1.03 {
							durationExpired.Store(true)
							cancel()
							return
						}
					}
				}
			}
		}()
	}

	wg.Wait()
	close(stopMonitor)
	monitorWg.Wait()

	mu.Lock()
	samplesCopy := append([]float64(nil), steadySamples...)
	finalPeak := peak
	finalBytes := totalBytes
	capturedWarmup := warmupCaptured
	finalWarmupBytes := warmupBytes
	finalWarmupSec := warmupSec
	mu.Unlock()

	result.Bytes = finalBytes
	elapsed := max(time.Since(started).Seconds(), 0.000001)
	avg := float64(finalBytes) * 8 / (elapsed * 1e6)
	if timedMode && len(samplesCopy) >= 4 {
		sort.Float64s(samplesCopy)
		// Top-60% trimmed mean removes TCP slow-start ramp-up and brief scheduler jitter.
		startIdx := (len(samplesCopy) * 2) / 5
		var sum float64
		for _, v := range samplesCopy[startIdx:] {
			sum += v
		}
		avg = sum / float64(len(samplesCopy)-startIdx)
	} else if timedMode && capturedWarmup && elapsed >= 2.5 && (elapsed-finalWarmupSec) >= 1.0 && finalBytes > finalWarmupBytes {
		avg = float64(finalBytes-finalWarmupBytes) * 8 / ((elapsed - finalWarmupSec) * 1e6)
	}
	result.Mbps, result.PeakMbps = round1(avg), round1(max(finalPeak, avg))

	if timedMode {
		result.TargetBytes = finalBytes
		switch {
		case ctx.Err() != nil:
			result.Status, result.Error = DirectionCancelled, ctx.Err().Error()
		case durationExpired.Load() && finalBytes > 0:
			result.Status = DirectionPass
		case firstErr == nil && finalBytes > 0:
			result.Status = DirectionPass
		default:
			result.Status = DirectionFailed
			if finalBytes > 0 {
				result.Status = DirectionPartial
			}
			if firstErr == nil {
				firstErr = io.ErrUnexpectedEOF
			}
			result.Error = firstErr.Error()
			if errors.Is(bCtx.Err(), context.DeadlineExceeded) {
				result.Error = bCtx.Err().Error()
			}
		}
		return result
	}

	switch {
	case ctx.Err() != nil:
		result.Status, result.Error = DirectionCancelled, ctx.Err().Error()
	case firstErr == nil && totalBytes == result.TargetBytes:
		result.Status = DirectionPass
	default:
		result.Status = DirectionFailed
		if totalBytes > 0 {
			result.Status = DirectionPartial
		}
		if firstErr == nil {
			firstErr = io.ErrUnexpectedEOF
		}
		result.Error = firstErr.Error()
		if errors.Is(bCtx.Err(), context.DeadlineExceeded) {
			result.Error = bCtx.Err().Error()
		}
	}
	return result
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func readAckLine(r io.Reader, maxLen int) (string, error) {
	var buf [1]byte
	out := make([]byte, 0, 32)
	for len(out) < maxLen {
		n, err := r.Read(buf[:])
		if n > 0 {
			out = append(out, buf[0])
			if buf[0] == '\n' {
				return string(out), nil
			}
		}
		if err != nil {
			return string(out), err
		}
	}
	return string(out), errors.New("ack line too long")
}

func streamUploadMeasured(rw io.ReadWriter, token string, payloadBytes int, onChunk func(int64)) error {
	if _, err := fmt.Fprintf(rw, "LT1 %s upload %d\n", token, payloadBytes); err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
	rem := payloadBytes
	for rem > 0 {
		chunk := len(buf)
		if rem < chunk {
			chunk = rem
		}
		n, err := rw.Write(buf[:chunk])
		if n > 0 && onChunk != nil {
			onChunk(int64(n))
		}
		if err != nil {
			return err
		}
		if n != chunk {
			return io.ErrShortWrite
		}
		rem -= n
	}
	line, err := readAckLine(rw, 128)
	if err != nil {
		return err
	}
	if strings.TrimSpace(line) != fmt.Sprintf("OK %d", payloadBytes) {
		return fmt.Errorf("upload failed: %s", strings.TrimSpace(line))
	}
	return nil
}

func streamDownloadMeasured(rw io.ReadWriter, token string, payloadBytes int, onChunk func(int64)) error {
	if _, err := fmt.Fprintf(rw, "LT1 %s download %d\n", token, payloadBytes); err != nil {
		return err
	}
	buf := make([]byte, 32*1024)
	var recvd int64
	target := int64(payloadBytes)
	for recvd < target {
		want := len(buf)
		if rem := int(target - recvd); rem < want {
			want = rem
		}
		n, err := rw.Read(buf[:want])
		if n > 0 {
			recvd += int64(n)
			if onChunk != nil {
				onChunk(int64(n))
			}
		}
		if err != nil && recvd < target {
			return err
		}
	}
	return nil
}

func probePathMTU(ctx context.Context, cfg RunConfig, results []ProtocolResult) int {
	// Prefer UDP/QUIC when available to expose L3 path fragmentation limits cleanly; else TCP-TLS.
	probeProto := ""
	probePort := cfg.BasePort
	for _, want := range []string{"quic", "asymmetric-quic", "tcp-tls", "wss-tls"} {
		for _, r := range results {
			if r.Protocol == want && r.Status == StatusQueued {
				probeProto = r.Protocol
				probePort = r.Port
				break
			}
		}
		if probeProto != "" {
			break
		}
	}
	if probeProto == "" {
		return 1500
	}

	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := dialProtocol(pCtx, cfg, probeProto, probePort)
	if err != nil {
		return 1500
	}
	defer conn.Close()

	// Send 3 padded echo lines (1420, 1360, 1280 payload bytes) over existing LT1 ping command.
	if _, err := fmt.Fprintf(conn, "LT1 %s ping 3\n", cfg.Token); err != nil {
		return 1500
	}
	br := bufio.NewReader(conn)
	sizes := []struct {
		payload int
		mtu     int
	}{
		{1420, 1500},
		{1360, 1440},
		{1280, 1360},
	}
	bestMTU := 1280
	for idx, s := range sizes {
		pad := strings.Repeat("M", s.payload)
		if _, err := fmt.Fprintf(conn, "%d %s\n", idx, pad); err != nil {
			continue
		}
		line, rErr := br.ReadString('\n')
		if rErr == nil && strings.HasPrefix(line, "PONG ") && len(line) >= s.payload {
			if s.mtu > bestMTU {
				bestMTU = s.mtu
			}
		}
	}
	return bestMTU
}

func computeExtendedRTTStats(rtts []float64) (avg, jitter, minV, maxV float64) {
	if len(rtts) == 0 {
		return 0, 0, 0, 0
	}
	var sum float64
	minV, maxV = rtts[0], rtts[0]
	for _, v := range rtts {
		sum += v
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	avg = sum / float64(len(rtts))
	if len(rtts) >= 2 {
		var diffSum float64
		for i := 1; i < len(rtts); i++ {
			diffSum += math.Abs(rtts[i] - rtts[i-1])
		}
		jitter = diffSum / float64(len(rtts)-1)
	}
	return avg, jitter, minV, maxV
}

func protocolFinished(status ProbeStatus) bool {
	switch status {
	case StatusPass, StatusUnstable, StatusLossy, StatusBlocked, StatusSkipped, StatusCancelled:
		return true
	default:
		return false
	}
}

func recomputeOverallProgressLocked(rep *Report) {
	rep.FinishedCount = 0
	sum := 0
	for _, r := range rep.Results {
		sum += r.ProgressPct
		if protocolFinished(r.Status) {
			rep.FinishedCount++
		}
	}
	if len(rep.Results) > 0 {
		rep.ProgressPct = min(99, sum/len(rep.Results))
	}
}

func cloneReportLocked(rep *Report) Report {
	cp := *rep
	cp.Results = make([]ProtocolResult, len(rep.Results))
	copy(cp.Results, rep.Results)
	if len(rep.Notes) > 0 {
		cp.Notes = append([]string(nil), rep.Notes...)
	}
	if rep.BestSettings != nil {
		bs := *rep.BestSettings
		cp.BestSettings = &bs
	}
	return cp
}

func rescoreReport(rep *Report) {
	if rep == nil {
		return
	}
	refEff, refMin := 0.0, 0.0
	for _, r := range rep.Results {
		if (r.Status == StatusPass || r.Status == StatusLossy) && r.Upload.Status == DirectionPass && r.Download.Status == DirectionPass {
			eff, lo := effectiveBidirectionalMbps(r)
			if eff > refEff {
				refEff = eff
			}
			if lo > refMin {
				refMin = lo
			}
		}
	}
	if refEff == 0 {
		for _, r := range rep.Results {
			eff, lo := effectiveBidirectionalMbps(r)
			if eff > refEff {
				refEff = eff
			}
			if lo > refMin {
				refMin = lo
			}
		}
	}
	for i := range rep.Results {
		rep.Results[i].Score = round1(scoreProtocolWithRef(rep.Results[i], refEff, refMin))
	}
}

func finalizeReport(rep *Report, cfg RunConfig) {
	rep.Done = true
	rep.Phase = "COMPLETE"
	rescoreReport(rep)
	recomputeOverallProgressLocked(rep)
	rep.ProgressPct = 100
	rep.DurationMs = time.Since(rep.StartedAt).Milliseconds()

	bestIdx := -1
	bestScore := -1.0
	for i := range rep.Results {
		r := &rep.Results[i]
		r.Recommended = false
		if r.Status == StatusPass && r.Upload.Status == DirectionPass && r.Download.Status == DirectionPass && r.Score > bestScore {
			bestScore = r.Score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		for i := range rep.Results {
			r := &rep.Results[i]
			if r.Status == StatusLossy && r.Upload.Status == DirectionPass && r.Download.Status == DirectionPass && r.Score > bestScore {
				bestScore = r.Score
				bestIdx = i
			}
		}
	}
	if bestIdx < 0 {
		for i := range rep.Results {
			r := &rep.Results[i]
			if r.Status == StatusUnstable && r.Upload.Status == DirectionPass && r.Download.Status == DirectionPass && r.Score > bestScore {
				bestScore = r.Score
				bestIdx = i
			}
		}
	}

	notes := make([]string, 0, len(rep.Results))
	for _, r := range rep.Results {
		switch r.Status {
		case StatusSkipped:
			if r.Error != "" {
				notes = append(notes, fmt.Sprintf("%s: skipped (%s)", r.Protocol, r.Error))
			}
		case StatusBlocked:
			if r.Error != "" {
				notes = append(notes, fmt.Sprintf("%s (:%d/%s): %s", r.Protocol, r.Port, r.PortProto, r.Error))
			} else {
				notes = append(notes, fmt.Sprintf("%s (:%d/%s): unreachable", r.Protocol, r.Port, r.PortProto))
			}
		case StatusUnstable:
			notes = append(notes, fmt.Sprintf("%s: unstable (%d/%d echoes, loss %.1f%% %s)", r.Protocol, r.EchoesDone, r.EchoesTotal, r.LossPct, r.Error))
		case StatusLossy:
			if r.Error != "" {
				notes = append(notes, fmt.Sprintf("%s: %s", r.Protocol, r.Error))
			}
		}
	}
	rep.Notes = notes

	if bestIdx >= 0 {
		b := &rep.Results[bestIdx]
		b.Recommended = true
		rep.Recommended = b.Protocol
		rep.RecommendedDirection = b.Direction
		rep.RecommendedNote = fmt.Sprintf("Up %.1f / Down %.1f Mbps · RTT %.1f ms · Loss %.1f%% · Score %.0f/100",
			b.UploadMbps, b.DownloadMbps, b.AvgRTTMs, b.LossPct, b.Score)

		if cfg.Mode == ModeQuick {
			return
		}
		mtu := rep.PathMTU
		if mtu <= 0 {
			mtu = 1500
		}
		mssClamp := 0
		if mtu < 1500 {
			mssClamp = mtu - 40
		}

		perfProf := "balanced"
		avgBW := (b.UploadMbps + b.DownloadMbps) / 2.0
		if b.AvgRTTMs > 0 && b.AvgRTTMs <= 45 && avgBW < 80 {
			perfProf = "low-latency"
		} else if avgBW >= 120 {
			perfProf = "high-throughput"
		}

		hbSec := 3
		if b.MaxRTTMs > 250 {
			hbSec = 5
		}
		kaSec := hbSec * 5
		fecHint := "off (0% loss)"
		if b.LossPct > 0.5 {
			fecHint = "recommended for UDP carriers (loss > 0.5%)"
		}

		rep.BestSettings = &BestSettings{
			Protocol: b.Protocol, Direction: b.Direction,
			Carrier:           mapProtocolToCarrier(b.Protocol),
			Port:              b.Port,
			PerfProfile:       perfProf,
			SustainedDownMbps: b.DownloadMbps,
			SustainedUpMbps:   b.UploadMbps,
			PeakDownMbps:      b.PeakDownloadMbps,
			PeakUpMbps:        b.PeakUploadMbps,
			AvgRTTMs:          b.AvgRTTMs,
			MaxRTTMs:          b.MaxRTTMs,
			JitterMs:          b.JitterMs,
			LossPct:           b.LossPct,
			PathMTU:           mtu,
			SuggestedMSSClamp: mssClamp,
			KeepaliveSec:      kaSec,
			HeartbeatSec:      hbSec,
			FECHint:           fecHint,
		}
	}
}

// JobManager coordinates non-blocking live link test jobs for the Web Panel UI.
type JobManager struct {
	mu   sync.RWMutex
	jobs map[string]*linktestJob
	ord  []string
	busy bool
}

type linktestJob struct {
	mu     sync.RWMutex
	cancel context.CancelFunc
	report Report
}

// NewJobManager initializes a bounded manager for async panel linktest runs.
func NewJobManager() *JobManager {
	return &JobManager{
		jobs: make(map[string]*linktestJob),
	}
}

func randomJobID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "ltjob-" + hex.EncodeToString(b[:])
}

var ErrTestBusy = errors.New("another link test is running")

func (jm *JobManager) tryAcquire() bool {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	if jm.busy {
		return false
	}
	jm.busy = true
	return true
}

func (jm *JobManager) release() {
	jm.mu.Lock()
	defer jm.mu.Unlock()
	jm.busy = false
}

// RunExclusive shares the asynchronous panel job's bandwidth admission limit.
func (jm *JobManager) RunExclusive(ctx context.Context, cfg RunConfig) (Report, error) {
	if !jm.tryAcquire() {
		return Report{}, ErrTestBusy
	}
	defer jm.release()
	return Run(ctx, cfg)
}

// StartJob launches RunWithProgress in a background goroutine and returns its initial Report + JobID.
func (jm *JobManager) StartJob(parent context.Context, rawCfg RunConfig) (Report, error) {
	mode, err := ParseTestMode(string(rawCfg.Mode))
	if err != nil {
		return Report{}, err
	}
	if d := rawCfg.Direction; d != "" && d != "direct" && d != "reverse" && d != "both" {
		return Report{}, errors.New("invalid linktest direction")
	}
	if !jm.tryAcquire() {
		return Report{}, ErrTestBusy
	}
	rawCfg.Mode = mode
	cfg := rawCfg.withDefaults()
	jobID := randomJobID()
	jobCtx, cancel := context.WithTimeout(parent, cfg.Mode.maxDuration())

	initRep := Report{
		JobID:      jobID,
		Mode:       cfg.Mode,
		Done:       false,
		Preset:     cfg.Preset,
		Phase:      "STARTING",
		StartedAt:  time.Now().UTC(),
		TargetHost: cfg.TargetHost,
		Results:    make([]ProtocolResult, 0, len(cfg.Protocols)),
	}
	for _, p := range cfg.Protocols {
		pName := strings.ToLower(strings.TrimSpace(p))
		kind, port, pProto := protocolMetadata(pName, cfg)
		initRep.Results = append(initRep.Results, ProtocolResult{
			Upload:   DirectionResult{Status: DirectionNotRun},
			Download: DirectionResult{Status: DirectionNotRun},
			Protocol: pName, Direction: "direct",
			Kind:        kind,
			Port:        port,
			PortProto:   pProto,
			Status:      StatusWaiting,
			EchoesTotal: cfg.PingCount,
		})
	}

	if cfg.Direction == "both" || cfg.Direction == "reverse" {
		rows := initRep.Results
		initRep.Results = nil
		for _, row := range rows {
			if cfg.Direction == "both" {
				initRep.Results = append(initRep.Results, row)
			}
			row.Direction = "reverse"
			row.Port = cfg.ReversePort
			initRep.Results = append(initRep.Results, row)
		}
	}
	job := &linktestJob{
		cancel: cancel,
		report: initRep,
	}

	jm.mu.Lock()
	jm.jobs[jobID] = job
	jm.ord = append(jm.ord, jobID)
	for len(jm.ord) > 12 {
		evict := jm.ord[0]
		jm.ord = jm.ord[1:]
		if old := jm.jobs[evict]; old != nil {
			old.cancel()
		}
		delete(jm.jobs, evict)
	}
	jm.mu.Unlock()

	go func() {
		defer jm.release()
		defer cancel()
		rep, err := RunWithProgress(jobCtx, cfg, func(snap Report) {
			snap.JobID = jobID
			job.mu.Lock()
			job.report = snap
			job.mu.Unlock()
		})
		rep.JobID = jobID
		rep.Done = true
		if err != nil {
			rep.Error = err.Error()
		}
		job.mu.Lock()
		job.report = rep
		job.mu.Unlock()
	}()

	return initRep, nil
}

// GetJob returns a deep snapshot of an active or completed job by ID.
func (jm *JobManager) GetJob(id string) (Report, bool) {
	jm.mu.RLock()
	job, ok := jm.jobs[strings.TrimSpace(id)]
	jm.mu.RUnlock()
	if !ok || job == nil {
		return Report{}, false
	}
	job.mu.RLock()
	defer job.mu.RUnlock()
	return cloneReportLocked(&job.report), true
}

// CancelJob stops a running linktest job cleanly.
func (jm *JobManager) CancelJob(id string) bool {
	jm.mu.RLock()
	job, ok := jm.jobs[strings.TrimSpace(id)]
	jm.mu.RUnlock()
	if !ok || job == nil {
		return false
	}
	job.cancel()
	return true
}

// SetHostPortDefault guarantees deterministic addr formatting in helpers if needed.
func formatHostPort(host string, port int) string {
	return net.JoinHostPort(host, fmt.Sprintf("%d", port))
}
