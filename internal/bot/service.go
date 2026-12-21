package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/logs"
)

// DaemonBackend is the strictly read-only daemon query contract used by the Telegram alert bot.
// Optional controller actions require explicit opt-in, private chat and single-use tickets.
type DaemonBackend interface {
	GetStatus(ctx context.Context) (*api.StatusResponse, error)
	GetPaths(ctx context.Context) (*api.PathsResponse, error)
	GetMappings(ctx context.Context) (*api.MappingsResponse, error)
	GetPolicy(ctx context.Context) (*api.PolicyResponse, error)
	GetEvents(ctx context.Context, sinceSeq uint64, limit int) (*api.EventsResponse, error)
	GetDoctor(ctx context.Context) (*api.DoctorResponse, error)
}

// Service monitors a local Raah-Daro daemon over Unix socket, enqueues deduplicated outage/health
// alerts into a bounded disk queue, delivers alerts to Telegram, and answers owner read-only commands.
type Service struct {
	route      string
	actions    map[string]ticket
	cfg        Config
	backend    DaemonBackend
	tg         TelegramClient
	queue      *AlertQueue
	logger     *logs.Logger
	allowedSet map[int64]struct{}

	stateMu               sync.Mutex
	hasBaseline           bool
	prevDaemonReachable   bool
	prevPeerReachable     bool
	sentInitialUnreach    bool
	lastEventSeq          uint64
	lastKnownNodeID       string
	lastKnownRole         string
	lastKnownBestPath     string
	lastKnownBestScore    float64
	lastKnownActivePaths  int
	lastKnownPeerSeenAt   *time.Time
	lastKnownUnreachSince *time.Time
	cooldowns             map[string]time.Time
	nextUpdateOffset      int64

	flushMu       sync.Mutex
	deliveredChat map[string]map[int64]bool
}

// NewService constructs an independent Telegram alert & read-only command bot service.
func NewService(cfg Config, backend DaemonBackend, tg TelegramClient, queue *AlertQueue, logger *logs.Logger) (*Service, error) {
	cfg = cfg.WithDefaults()
	cfg.MutedEvents = slices.Clone(cfg.MutedEvents)
	if err := cfg.ValidateRuntime(); err != nil {
		return nil, err
	}
	if backend == nil {
		return nil, errors.New("daemon backend cannot be nil")
	}
	if tg == nil {
		return nil, errors.New("telegram client cannot be nil")
	}
	if queue == nil {
		var err error
		queue, err = LoadAlertQueue("", cfg.QueueMaxItems)
		if err != nil {
			return nil, err
		}
	}

	allowed := make(map[int64]struct{}, len(cfg.AllowedChatIDs))
	for _, id := range cfg.AllowedChatIDs {
		allowed[id] = struct{}{}
	}

	return &Service{
		cfg:           cfg,
		backend:       backend,
		tg:            tg,
		queue:         queue,
		logger:        logger,
		allowedSet:    allowed,
		cooldowns:     make(map[string]time.Time),
		deliveredChat: make(map[string]map[int64]bool),
	}, nil
}

func (s *Service) logInfof(format string, args ...any) {
	if s.logger != nil {
		s.logger.Infof("bot", format, args...)
	}
}

func (s *Service) logWarnf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Warnf("bot", format, args...)
	}
}

func (s *Service) safeRedact(msg string) string {
	cleaned := strings.ReplaceAll(msg, s.cfg.BotToken, "[REDACTED:BOT_TOKEN]")
	return logs.Redact(cleaned)
}

func (s *Service) isAllowedChat(chatID int64) bool {
	_, ok := s.allowedSet[chatID]
	return ok
}

// Run launches both the daemon monitor/alert-flusher loop and the Telegram command polling loop until ctx cancellation.
func (s *Service) Run(ctx context.Context) error {
	s.logInfof("telegram bot started (allowed_chats=%d poll_interval=%v cooldown=%v queue_max=%d pending=%d)",
		len(s.cfg.AllowedChatIDs), s.cfg.PollInterval, s.cfg.AlertCooldown, s.cfg.QueueMaxItems, s.queue.Len())

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		s.monitorLoop(ctx)
	}()

	go func() {
		defer wg.Done()
		s.updatesLoop(ctx)
	}()

	<-ctx.Done()
	wg.Wait()
	s.logInfof("telegram bot stopped cleanly")
	return nil
}

func (s *Service) monitorLoop(ctx context.Context) {
	_ = s.PollOnce(ctx)

	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.PollOnce(ctx)
		}
	}
}

func (s *Service) updatesLoop(ctx context.Context) {
	errStreak := 0
	for {
		if ctx.Err() != nil {
			return
		}
		if err := s.ProcessUpdatesOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			errStreak++
			wait := time.Duration(errStreak) * time.Second
			if wait > 10*time.Second {
				wait = 10 * time.Second
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		errStreak = 0
	}
}

// PollOnce queries daemon status + events once, enqueues alert transitions, and attempts queue delivery.
func (s *Service) PollOnce(ctx context.Context) error {
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	st, stErr := s.backend.GetStatus(qCtx)
	cancel()

	now := time.Now().UTC()

	if stErr != nil {
		s.handleDaemonPollError(now, stErr)
		_ = s.FlushQueue(ctx)
		return stErr
	}

	evCtx, evCancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	s.stateMu.Lock()
	sinceSeq := s.lastEventSeq
	s.stateMu.Unlock()

	evResp, evErr := s.backend.GetEvents(evCtx, sinceSeq, 100)
	evCancel()

	if evErr != nil {
		s.logWarnf("failed to poll daemon events: %s", s.safeRedact(evErr.Error()))
	}

	s.processDaemonSample(now, st, evResp)
	_ = s.FlushQueue(ctx)
	return nil
}

func (s *Service) enqueue(alert QueuedAlert) error {
	if slices.Contains(s.cfg.MutedEvents, alert.Key) {
		return nil
	}
	return s.queue.Enqueue(alert)
}

func (s *Service) handleDaemonPollError(now time.Time, err error) {
	safeErr := s.safeRedact(err.Error())

	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	wasReachable := s.hasBaseline && s.prevDaemonReachable
	nodeID := s.lastKnownNodeID
	role := s.lastKnownRole
	bestPath := s.lastKnownBestPath
	lastSeen := fmtTimePtr(s.lastKnownPeerSeenAt)
	prevPeer := s.prevPeerReachable

	s.hasBaseline = true
	s.prevDaemonReachable = false

	if !wasReachable {
		return
	}
	s.cooldowns["daemon_unreachable"] = now

	var b strings.Builder
	b.WriteString("🔴 Raah-Daro Alert: Local Daemon Unreachable\n")
	fmt.Fprintf(&b, "Time: %s\n", now.Format("2006-01-02 15:04:05 UTC"))
	if nodeID != "" {
		fmt.Fprintf(&b, "Node: %s (%s)\n", nodeID, role)
	}
	fmt.Fprintf(&b, "Error: %s\n", safeErr)
	fmt.Fprintf(&b, "Last Known Peer Reachable: %v\n", prevPeer)
	if bestPath != "" {
		fmt.Fprintf(&b, "Last Known Best Path: %s\n", bestPath)
	}
	if lastSeen != "-" {
		fmt.Fprintf(&b, "Last Peer Seen: %s\n", lastSeen)
	}

	if qErr := s.enqueue(QueuedAlert{
		Key:      "daemon_unreachable",
		Severity: "critical",
		Text:     b.String(),
	}); qErr != nil {
		s.logWarnf("failed to enqueue daemon_unreachable alert: %v", qErr)
	}
}

func (s *Service) shouldAllowAlertLocked(key string, bypassCooldown bool, now time.Time) bool {
	if bypassCooldown || s.cfg.AlertCooldown <= 0 {
		return true
	}
	last, ok := s.cooldowns[key]
	if !ok {
		return true
	}
	return now.Sub(last) >= s.cfg.AlertCooldown
}

func (s *Service) processDaemonSample(now time.Time, st *api.StatusResponse, evResp *api.EventsResponse) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	wasBaseline := s.hasBaseline
	wasDaemonUp := s.prevDaemonReachable
	wasPeerUp := s.prevPeerReachable

	s.lastKnownNodeID = st.NodeID
	s.lastKnownRole = st.Role
	s.lastKnownBestPath = st.BestPathID
	s.lastKnownBestScore = st.BestPathScore
	s.lastKnownActivePaths = st.ActivePathsCount
	s.lastKnownPeerSeenAt = st.LastPeerSeenAt
	s.lastKnownUnreachSince = st.UnreachableSince
	s.hasBaseline = true
	s.prevDaemonReachable = true
	s.prevPeerReachable = st.PeerReachable

	// 1. Daemon recovery transition
	if wasBaseline && !wasDaemonUp {
		s.cooldowns["daemon_recovered"] = now
		msg := fmt.Sprintf("🟢 Raah-Daro Daemon Online\nNode: %s (%s)\nPeer Reachable: %v\nActive Paths: %d/%d\nBest Path: %s (%.1f/100)",
			st.NodeID, st.Role, st.PeerReachable, st.ActivePathsCount, st.MaxWarmPaths, orDash(st.BestPathID), st.BestPathScore)
		_ = s.enqueue(QueuedAlert{
			Key:      "daemon_recovered",
			Severity: "info",
			Text:     msg,
		})
	}

	// 2. First observation baseline handling
	if !wasBaseline {
		if evResp != nil {
			s.lastEventSeq = evResp.LatestSeq
		} else {
			s.lastEventSeq = st.LatestEventSeq
		}
		return
	}
	// Only announce an actual transition. Ignore repeated warning events.
	up := wasPeerUp
	if evResp != nil {
		for _, ev := range evResp.Events {
			if ev.Seq <= s.lastEventSeq {
				continue
			}
			s.lastEventSeq = ev.Seq
			switch ev.Type {
			case core.EventAllPathsLost:
				if up {
					up = false
					_ = s.enqueue(QueuedAlert{Key: "all_paths_lost", Severity: "critical", Text: formatAllPathsLostAlert(st, &ev, now)})
				}
			case core.EventPathsRecovered:
				if !up {
					up = true
					_ = s.enqueue(QueuedAlert{Key: "paths_recovered", Severity: "info", Text: "🟢 Tunnel Recovered\nNode: " + st.NodeID + "\nActive Path: " + ev.PathID})
				}
			case core.EventRouteSwitch:
				if up && ev.FromPathID != "" && ev.ToPathID != "" && ev.FromPathID != ev.ToPathID && s.route != ev.ToPathID && s.shouldAllowAlertLocked("route_switch", false, now) {
					s.cooldowns["route_switch"] = now
					_ = s.enqueue(QueuedAlert{Key: "route_switch", Severity: "info", Text: fmt.Sprintf("Route switched on %s: %s → %s", st.NodeID, ev.FromPathID, ev.ToPathID)})
				}
				s.route = ev.ToPathID
			}
		}
		s.lastEventSeq = evResp.LatestSeq
	}
	// 4. Transition fallback guarantee in case an event ring buffer wrapped before polling
	if up && !st.PeerReachable {
		s.sentInitialUnreach = true
		s.cooldowns["all_paths_lost"] = now
		_ = s.enqueue(QueuedAlert{
			Key:      "all_paths_lost",
			Severity: "critical",
			Text:     formatAllPathsLostAlert(st, nil, now),
		})
	} else if !up && st.PeerReachable {
		s.sentInitialUnreach = false
		s.cooldowns["paths_recovered"] = now
		_ = s.enqueue(QueuedAlert{
			Key:      "paths_recovered",
			Severity: "info",
			Text: fmt.Sprintf("🟢 Tunnel Recovered\nNode: %s (%s)\nBest Path: %s (score=%.1f/100)\nActive Paths: %d\nTime: %s",
				st.NodeID, st.Role, orDash(st.BestPathID), st.BestPathScore, st.ActivePathsCount, now.Format("2006-01-02 15:04:05 UTC")),
		})
	}
}

func formatAllPathsLostAlert(st *api.StatusResponse, ev *core.PathEvent, now time.Time) string {
	since := st.UnreachableSince
	lastSeen := st.LastPeerSeenAt
	if ev != nil {
		if since == nil {
			t := ev.Timestamp
			since = &t
		}
		if lastSeen == nil {
			lastSeen = ev.LastPeerSeenAt
		}
	}
	var b strings.Builder
	b.WriteString("🔴 CRITICAL: All Tunnel Paths Lost (Peer Unreachable)\n")
	fmt.Fprintf(&b, "Node: %s (%s)\n", st.NodeID, st.Role)
	fmt.Fprintf(&b, "Unreachable Since: %s\n", fmtTimePtr(since))
	fmt.Fprintf(&b, "Last Peer Seen: %s\n", fmtTimePtr(lastSeen))
	fmt.Fprintf(&b, "Last Known Status: active_paths=%d, mode=%s, active_streams=%d\n",
		st.ActivePathsCount, orDash(string(st.RoutingMode)), st.Totals.ActiveStreams)
	if st.LastSwitchReason != "" {
		fmt.Fprintf(&b, "Last Decision: %s\n", st.LastSwitchReason)
	}
	fmt.Fprintf(&b, "Reported At: %s", now.Format("2006-01-02 15:04:05 UTC"))
	return b.String()
}

// FlushQueue drains pending alerts from the bounded persistent queue to all AllowedChatIDs in FIFO order.
func (s *Service) FlushQueue(ctx context.Context) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		item, ok := s.queue.Peek()
		if !ok {
			return nil
		}

		// A queued alert may predate a configuration change.
		if slices.Contains(s.cfg.MutedEvents, item.Key) {
			if err := s.queue.Ack(item.ID); err != nil {
				return err
			}
			delete(s.deliveredChat, item.ID)
			continue
		}
		sentMap := s.deliveredChat[item.ID]
		if sentMap == nil {
			sentMap = make(map[int64]bool, len(s.cfg.AllowedChatIDs))
			s.deliveredChat[item.ID] = sentMap
		}

		for _, chatID := range s.cfg.AllowedChatIDs {
			if sentMap[chatID] {
				continue
			}
			sendCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
			err := s.alert(sendCtx, chatID, item.Text)
			cancel()
			if err != nil {
				safeErr := s.safeRedact(err.Error())
				_ = s.queue.MarkFailed(item.ID, safeErr)
				s.logWarnf("failed sending alert %s (%s) to chat_id=%d (will retry from queue): %s",
					item.ID, item.Key, chatID, safeErr)
				return err
			}
			sentMap[chatID] = true
		}

		if err := s.queue.Ack(item.ID); err != nil {
			return err
		}
		delete(s.deliveredChat, item.ID)
		s.logInfof("delivered telegram alert %s (%s)", item.ID, item.Key)
	}
}

// ProcessUpdatesOnce fetches pending Telegram updates once, enforces AllowedChatIDs, and replies to read-only commands.
func (s *Service) ProcessUpdatesOnce(ctx context.Context) error {
	s.stateMu.Lock()
	offset := s.nextUpdateOffset
	s.stateMu.Unlock()

	timeoutSec := int(s.cfg.LongPollTimeout.Seconds())
	pollCtx, cancel := context.WithTimeout(ctx, s.cfg.LongPollTimeout+s.cfg.RequestTimeout+2*time.Second)
	updates, err := s.tg.GetUpdates(pollCtx, offset, timeoutSec)
	cancel()
	if err != nil {
		safeErr := s.safeRedact(err.Error())
		s.logWarnf("telegram getUpdates error: %s", safeErr)
		return errors.New(safeErr)
	}

	for _, upd := range updates {
		s.stateMu.Lock()
		if upd.UpdateID+1 > s.nextUpdateOffset {
			s.nextUpdateOffset = upd.UpdateID + 1
		}
		s.stateMu.Unlock()

		if upd.Callback != nil {
			s.handleButton(ctx, upd.Callback)
			continue
		}
		if upd.Message == nil {
			continue
		}
		text := strings.TrimSpace(upd.Message.Text)
		if text == "" {
			continue
		}
		chatID := upd.Message.Chat.ID
		if !s.isAllowedChat(chatID) {
			s.logWarnf("ignored unauthorized telegram command from chat_id=%d", chatID)
			continue
		}

		cmd := parseTelegramCommand(text)
		reply := s.handleReadOnlyCommand(ctx, cmd)
		sendCtx, sendCancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
		if sendErr := s.tg.SendMessage(sendCtx, chatID, reply); sendErr != nil {
			s.logWarnf("failed sending reply for %s to chat_id=%d: %s", cmd, chatID, s.safeRedact(sendErr.Error()))
		}
		sendCancel()
	}
	return nil
}

func parseTelegramCommand(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return ""
	}
	tok := fields[0]
	if at := strings.IndexByte(tok, '@'); at > 0 {
		tok = tok[:at]
	}
	return strings.ToLower(tok)
}

func (s *Service) handleReadOnlyCommand(ctx context.Context, cmd string) string {
	qCtx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout)
	defer cancel()

	switch cmd {
	case "/start", "/help":
		return strings.Join([]string{
			"Raah-Daro Monitoring Bot (Read-Only)",
			"",
			"Available commands:",
			"/status - Node status, peer reachability & best path",
			"/paths - Active tunnel paths, RTT, loss & connectors",
			"/mappings - Port forwarding rules & TCP/UDP traffic",
			"/policy - Routing mode, pins, drained paths & router state",
			"/events - Recent path switches & health events",
			"/doctor - Local diagnostics summary",
			"/help - Show this command list",
		}, "\n")

	case "/status":
		st, err := s.backend.GetStatus(qCtx)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		var b strings.Builder
		if st.PeerReachable {
			b.WriteString("🟢 Status: Peer Reachable\n")
		} else if st.LastPeerSeenAt != nil || st.UnreachableSince != nil {
			b.WriteString("🔴 Status: PEER UNREACHABLE (Stale Snapshot)\n")
			fmt.Fprintf(&b, "Unreachable Since: %s\n", fmtTimePtr(st.UnreachableSince))
			fmt.Fprintf(&b, "Last Peer Seen: %s\n", fmtTimePtr(st.LastPeerSeenAt))
		} else {
			b.WriteString("🟡 Status: Waiting for Initial Peer Connection\n")
		}
		fmt.Fprintf(&b, "Node: %s (%s) v%s\n", st.NodeID, st.Role, st.Version)
		fmt.Fprintf(&b, "Daemon Uptime: %.0fs | Mode: %s\n", st.UptimeSeconds, orDash(string(st.RoutingMode)))
		fmt.Fprintf(&b, "Active Paths: %d / %d (Connectors: %d)\n", st.ActivePathsCount, st.MaxWarmPaths, st.ConnectorsCount)
		fmt.Fprintf(&b, "Best Path: %s (score=%.1f/100)\n", orDash(st.BestPathID), st.BestPathScore)
		fmt.Fprintf(&b, "Streams: active=%d total=%d | Bytes: tx=%d rx=%d\n",
			st.Totals.ActiveStreams, st.Totals.TotalStreams, st.Totals.BytesSent, st.Totals.BytesReceived)
		if st.Totals.PacketsSent > 0 || st.Totals.PacketsReceived > 0 || st.Totals.PacketsDropped > 0 {
			fmt.Fprintf(&b, "UDP Packets: tx=%d rx=%d drop=%d\n",
				st.Totals.PacketsSent, st.Totals.PacketsReceived, st.Totals.PacketsDropped)
		}
		fmt.Fprintf(&b, "Observed: %s", st.ObservedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
		return b.String()

	case "/paths":
		ps, err := s.backend.GetPaths(qCtx)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Tunnel Paths (%d / %d) — %s\n", len(ps.ActivePaths), ps.MaxWarmPaths, ps.ObservedAt.UTC().Format("15:04:05 UTC"))
		if len(ps.ActivePaths) == 0 {
			b.WriteString("No active paths currently connected.\n")
		} else {
			for i, p := range ps.ActivePaths {
				stale := ""
				if p.Stale {
					stale = " [STALE]"
				}
				fmt.Fprintf(&b, "%d. %s [%s]%s score=%.1f ewma=%v loss=%.2f%%\n",
					i+1, p.Info.PathID, p.Info.State, stale, p.Info.Score, p.Info.EWMARTT.Round(time.Millisecond), p.Info.LossRate*100)
			}
		}
		if len(ps.Connectors) > 0 {
			fmt.Fprintf(&b, "\nConnectors (%d):\n", len(ps.Connectors))
			for _, c := range ps.Connectors {
				fmt.Fprintf(&b, "- %s: %s (attempts=%d)\n", c.TargetAddr, c.State, c.Attempts)
			}
		}
		return strings.TrimSpace(b.String())

	case "/mappings":
		mp, err := s.backend.GetMappings(qCtx)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		if len(mp.Mappings) == 0 {
			return "No port mappings configured."
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Port Mappings (%d):\n", len(mp.Mappings))
		for _, m := range mp.Mappings {
			status := "unbound"
			if m.Bound {
				status = "active"
			}
			pp := ""
			if m.Rule.ProxyProtocol != "" && m.Rule.ProxyProtocol != "none" {
				pp = " proxy=" + m.Rule.ProxyProtocol
			}
			fmt.Fprintf(&b, "- [%s] %s%s %s -> %s (%s) streams=%d/%d tx=%d rx=%d\n",
				m.Rule.ID, m.Rule.Protocol, pp, m.Rule.ListenAddr, m.Rule.TargetAddr,
				status, m.ActiveStreams, m.TotalStreams, m.BytesSent, m.BytesReceived)
		}
		return strings.TrimSpace(b.String())

	case "/policy":
		pol, err := s.backend.GetPolicy(qCtx)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		var b strings.Builder
		p := pol.Policy
		fmt.Fprintf(&b, "Routing Policy (mode=%s source=%s)\n", p.Mode, orDash(p.Source))
		if p.PinnedPathID != "" || p.PinnedCarrier != "" {
			fmt.Fprintf(&b, "Pinned: path=%s carrier=%s strict=%v\n",
				orDash(p.PinnedPathID), orDash(p.PinnedCarrier), p.PinnedStrict)
		} else {
			b.WriteString("Pinned: none\n")
		}
		if len(p.DrainedPaths) > 0 {
			fmt.Fprintf(&b, "Drained Paths: %s\n", strings.Join(p.DrainedPaths, ", "))
		} else {
			b.WriteString("Drained Paths: none\n")
		}
		if pol.RouterState.ActivePathID != "" || pol.RouterState.LastDecision.Reason != "" {
			fmt.Fprintf(&b, "Router Active: %s (%s)\n",
				orDash(pol.RouterState.ActivePathID), orDash(pol.RouterState.ActiveCarrier))
			if pol.RouterState.LastDecision.Reason != "" {
				fmt.Fprintf(&b, "Last Decision: %s\n", pol.RouterState.LastDecision.Reason)
			}
		}
		return strings.TrimSpace(b.String())

	case "/events":
		evResp, err := s.backend.GetEvents(qCtx, 0, 12)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Recent Path Events (latest_seq=%d peer_reachable=%v)\n", evResp.LatestSeq, evResp.PeerReachable)
		if len(evResp.Events) == 0 {
			b.WriteString("No path events recorded yet.")
			return strings.TrimSpace(b.String())
		}
		start := 0
		if len(evResp.Events) > 10 {
			start = len(evResp.Events) - 10
		}
		for _, ev := range evResp.Events[start:] {
			target := ev.PathID
			if ev.ToPathID != "" {
				target = orDash(ev.FromPathID) + "->" + ev.ToPathID
			}
			fmt.Fprintf(&b, "#%d %s [%s] %s (%s) %s\n",
				ev.Seq,
				ev.Timestamp.UTC().Format("15:04:05"),
				strings.ToUpper(string(ev.Severity)),
				ev.Type,
				orDash(target),
				ev.Message)
		}
		return strings.TrimSpace(b.String())

	case "/doctor":
		doc, err := s.backend.GetDoctor(qCtx)
		if err != nil {
			return s.formatDaemonDownReply(err)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Doctor Report: %s (pass=%d warn=%d fail=%d)\n",
			doc.OverallStatus, doc.PassCount, doc.WarnCount, doc.FailCount)
		for _, c := range doc.Checks {
			fmt.Fprintf(&b, "- [%s] %s: %s\n", c.Status, c.Name, c.Summary)
			if c.Suggestion != "" {
				fmt.Fprintf(&b, "  Hint: %s\n", c.Suggestion)
			}
		}
		return strings.TrimSpace(b.String())

	default:
		return "Unknown read-only command. Send /help to list available commands."
	}
}

func (s *Service) formatDaemonDownReply(err error) string {
	s.stateMu.Lock()
	nodeID := s.lastKnownNodeID
	role := s.lastKnownRole
	lastSeen := fmtTimePtr(s.lastKnownPeerSeenAt)
	bestPath := s.lastKnownBestPath
	s.stateMu.Unlock()

	var b strings.Builder
	b.WriteString("🔴 Local Raah-Daro Daemon Unreachable\n")
	fmt.Fprintf(&b, "Error: %s\n", s.safeRedact(err.Error()))
	if nodeID != "" {
		fmt.Fprintf(&b, "Last Known Node: %s (%s)\n", nodeID, role)
	}
	if bestPath != "" {
		fmt.Fprintf(&b, "Last Known Best Path: %s\n", bestPath)
	}
	if lastSeen != "-" {
		fmt.Fprintf(&b, "Last Peer Seen: %s\n", lastSeen)
	}
	return strings.TrimSpace(b.String())
}

func fmtTimePtr(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

func orDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}
