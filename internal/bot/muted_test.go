package bot

import (
	"context"
	"slices"
	"testing"
	"time"

	"raah-daro/internal/api"
	"raah-daro/internal/core"
)

func TestMutedEventsConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.MutedEvents = []string{"route_switch", "paths_recovered", "all_paths_lost", "daemon_unreachable", "daemon_recovered"}
	data, err := MarshalYAML(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalYAML(data)
	if err != nil || !slices.Equal(got.MutedEvents, cfg.MutedEvents) {
		t.Fatal(got.MutedEvents, err)
	}
	for _, bad := range []string{"route_switch", "[typo]", "[route_switch, route_switch]", `[""]`, "[route_switch,,paths_recovered]"} {
		if _, err := UnmarshalYAML([]byte("muted_events: " + bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

type alertSink struct {
	TelegramClient
	messages []string
}

func (s *alertSink) SendMessage(_ context.Context, _ int64, msg string) error {
	s.messages = append(s.messages, msg)
	return nil
}

func TestMutedPendingAlertsAndRouteCooldown(t *testing.T) {
	q, err := LoadAlertQueue("", 10)
	if err != nil {
		t.Fatal(err)
	}
	tg := &alertSink{}
	cfg := DefaultConfig()
	cfg.AllowedChatIDs = []int64{1}
	cfg.MutedEvents = []string{"all_paths_lost"}
	cfg.AlertCooldown = 10 * time.Second
	s := &Service{cfg: cfg, tg: tg, queue: q, cooldowns: map[string]time.Time{}, deliveredChat: map[string]map[int64]bool{}}
	if err := q.Enqueue(QueuedAlert{Key: "all_paths_lost", Text: "pending"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	st := &api.StatusResponse{PeerReachable: true}
	s.processDaemonSample(now, st, nil)
	route := func(seq uint64, elapsed time.Duration, from, to string, want int) {
		t.Helper()
		s.processDaemonSample(now.Add(elapsed), st, &api.EventsResponse{LatestSeq: seq, Events: []core.PathEvent{{Seq: seq, Type: core.EventRouteSwitch, FromPathID: from, ToPathID: to}}})
		if err := s.FlushQueue(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(tg.messages) != want || q.Len() != 0 {
			t.Fatalf("seq %d: %v, queued %d", seq, tg.messages, q.Len())
		}
	}
	route(1, 0, "A", "B", 1)
	route(2, 9*time.Second, "B", "A", 1)
	route(3, 10*time.Second, "A", "B", 2)
	st.PeerReachable = false
	s.processDaemonSample(now.Add(11*time.Second), st, nil)
	if q.Len() != 0 {
		t.Fatal("muted loss queued")
	}
	st.PeerReachable = true
	s.processDaemonSample(now.Add(12*time.Second), st, nil)
	if item, ok := q.Peek(); !ok || item.Key != "paths_recovered" {
		t.Fatal("muting loss interfered with recovery")
	}
}
