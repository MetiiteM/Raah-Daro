package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"raah-daro/internal/api"
	"raah-daro/internal/core"
	"raah-daro/internal/managed"
	"testing"
	"time"
)

func TestSingleUseButtons(t *testing.T) {
	s := Service{allowedSet: map[int64]struct{}{88: {}}}
	k := s.issue(88, "test", "test")
	c := &callback{From: User{ID: 89}, Data: k.Data, Message: &Message{Chat: Chat{ID: 88, Type: "private"}}}
	if s.take(c) != "" {
		t.Fatal("wrong sender")
	}
	c.From.ID = 88
	c.Message.Chat.Type = "group"
	if s.take(c) != "" {
		t.Fatal("group")
	}
	c.Message.Chat.Type = "private"
	if s.take(c) != "test" || s.take(c) != "" {
		t.Fatal("single use")
	}
	c.Data = s.issue(88, "test", "test").Data
	s.actions[c.Data] = ticket{88, "test", time.Now().Add(-time.Second)}
	if s.take(c) != "" {
		t.Fatal("expired")
	}
}

type commandMock struct {
	mockBackend
	calls int
	pin   string
}

func (m *commandMock) Manage(_ context.Context, r managed.Request) (managed.Response, error) {
	if r.Action == "test" && r.Node == "edge" {
		m.calls++
	}
	return managed.Response{Job: &managed.Job{}}, nil
}
func (m *commandMock) SetPolicyPin(_ context.Context, r api.PolicyPinRequest) (*api.PolicyResponse, error) {
	m.pin = r.Carrier
	return &api.PolicyResponse{}, nil
}
func TestInlineActionsViaMockTelegram(t *testing.T) {
	keyboards := make(chan [][]button, 6)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Markup struct {
				Keys [][]button `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
			t.Error(err)
		}
		if len(v.Markup.Keys) > 0 {
			keyboards <- v.Markup.Keys
		}
		w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer h.Close()
	tg, err := NewHTTPTelegramClient(h.URL, "mock", time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m := &commandMock{}
	var path api.PathEntry
	path.Info.State = "UP"
	path.Info.Carrier = "tcp-tls"
	path.Info.RemoteNodeID = "edge"
	m.paths.ActivePaths = []api.PathEntry{path}
	s := Service{backend: m, tg: tg, cfg: Config{ActionPeer: "edge", RequestTimeout: time.Second}, allowedSet: map[int64]struct{}{88: {}}}
	ctx := context.Background()
	if err := s.alert(ctx, 88, "down"); err != nil {
		t.Fatal(err)
	}
	next := func() []button {
		select {
		case rows := <-keyboards:
			return rows[0]
		case <-time.After(time.Second):
			t.Fatal("missing keyboard")
			return nil
		}
	}
	keys := next()
	press := func(b button) {
		s.handleButton(ctx, &callback{ID: "a", From: User{ID: 88}, Message: &Message{Chat: Chat{ID: 88, Type: "private"}}, Data: b.Data})
	}
	press(keys[0])
	press(keys[0])
	press(keys[1])
	if m.calls != 1 || m.pin != "" {
		t.Fatal("replay or pin without confirmation")
	}
	press(next()[0])
	if m.pin != "tcp-tls" {
		t.Fatal("missing carrier preference")
	}
}
func TestTransitionsOnly(t *testing.T) {
	q, _ := LoadAlertQueue("", 40)
	s := Service{queue: q, cooldowns: map[string]time.Time{}}
	now := time.Now()
	v := &api.StatusResponse{PeerReachable: true}
	s.processDaemonSample(now, v, nil)
	e := &api.EventsResponse{LatestSeq: 2, Events: []core.PathEvent{
		{Seq: 1, Type: core.EventRouteSwitch, FromPathID: "a", ToPathID: "b"},
		{Seq: 2, Type: core.EventRouteSwitch, FromPathID: "a", ToPathID: "b"}}}
	s.processDaemonSample(now, v, e)
	v.PeerReachable = false
	s.processDaemonSample(now, v, nil)
	s.processDaemonSample(now, v, nil)
	v.PeerReachable = true
	s.processDaemonSample(now, v, nil)
	if n := q.Len(); n != 3 {
		t.Fatalf("got %d alerts", n)
	}
}
