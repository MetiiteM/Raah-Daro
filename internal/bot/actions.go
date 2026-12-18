package bot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"raah-daro/internal/api"
	"raah-daro/internal/managed"
	"time"
)

type callback struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}
type ticket struct {
	chat   int64
	op     string
	expiry time.Time
}
type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}
type controller interface {
	Manage(context.Context, managed.Request) (managed.Response, error)
	SetPolicyPin(context.Context, api.PolicyPinRequest) (*api.PolicyResponse, error)
}

func (s *Service) issue(id int64, op, label string) button {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.actions == nil {
		s.actions = map[string]ticket{}
	}
	now := time.Now()
	for k, a := range s.actions {
		if !now.Before(a.expiry) {
			delete(s.actions, k)
		}
	}
	if len(s.actions) >= 512 {
		return button{label, "expired"}
	}
	var b [16]byte
	rand.Read(b[:])
	k := hex.EncodeToString(b[:])
	s.actions[k] = ticket{id, op, now.Add(5 * time.Minute)}
	return button{label, k}
}
func (s *Service) take(c *callback) string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	t, ok := s.actions[c.Data]
	if !ok || c.Message == nil || c.Message.Chat.Type != "private" || c.From.IsBot || c.From.ID != t.chat || c.Message.Chat.ID != t.chat || !s.isAllowedChat(t.chat) || !time.Now().Before(t.expiry) {
		return ""
	}
	delete(s.actions, c.Data)
	return t.op
}
func (s *Service) alert(ctx context.Context, id int64, msg string) error {
	if tg, ok := s.tg.(*HTTPTelegramClient); ok && s.cfg.ActionPeer != "" && id > 0 {
		return tg.buttons(ctx, id, msg, [][]button{{s.issue(id, "test", "Re-test ↔"), s.issue(id, "choose", "Switch protocol")}})
	}
	return s.tg.SendMessage(ctx, id, msg)
}
func (s *Service) handleButton(ctx context.Context, c *callback) {
	tg, ok := s.tg.(*HTTPTelegramClient)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.cfg.RequestTimeout*3)
	defer cancel()
	op := s.take(c)
	_ = tg.doCall(ctx, tg.httpClient, "answerCallbackQuery", map[string]any{"callback_query_id": c.ID}, nil)
	ctl, ok := s.backend.(controller)
	if op == "" || !ok || s.cfg.ActionPeer == "" {
		return
	}
	id := c.From.ID
	msg := "Action unavailable. Check peer permissions and live paths."
	if op == "test" {
		if v, e := ctl.Manage(ctx, managed.Request{Action: "test", Node: s.cfg.ActionPeer}); e == nil && v.Job != nil {
			msg = "Two-way test started. See panel history for results."
		}
	} else if ps, e := s.backend.GetPaths(ctx); e == nil && ps != nil {
		var rows [][]button
		seen := map[string]bool{}
		for _, p := range ps.ActivePaths {
			v := p.Info.Carrier
			if p.Stale || p.Info.State != "UP" || p.Info.RemoteNodeID != s.cfg.ActionPeer || seen[v] || v == "" {
				continue
			}
			seen[v] = true
			if op == "choose" {
				rows = append(rows, []button{s.issue(id, "prefer:"+v, "Prefer "+v+" (node policy)")})
			}
			if op == "prefer:"+v {
				if _, e := ctl.SetPolicyPin(ctx, api.PolicyPinRequest{Carrier: v}); e == nil {
					msg = "Node preference saved: " + v
				}
				break
			}
		}
		if len(rows) > 0 {
			_ = tg.buttons(ctx, id, "Confirm a global carrier preference. Other paths remain available.", rows)
			return
		}
	}
	_ = tg.SendMessage(ctx, id, msg)
}
