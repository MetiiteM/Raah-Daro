// Package control exchanges bounded, read-only observations on authenticated paths.
package control

import (
	"strings"
	"sync"
	"time"
	"unicode"
)

type Port struct {
	Number int  `json:"port"`
	UDP    bool `json:"udp,omitempty"`
}
type Result struct {
	Direction string  `json:"direction,omitempty"`
	Handshake float64 `json:"handshake"`
	Protocol  string  `json:"protocol"`
	RTT       float64 `json:"rtt"`
	Jitter    float64 `json:"jitter"`
	Loss      float64 `json:"loss"`
	Up        float64 `json:"up"`
	Down      float64 `json:"down"`
	Score     float64 `json:"score"`
	Passed    bool    `json:"passed"`
}
type Test struct {
	Started  time.Time `json:"started"`
	Progress int       `json:"progress"`
	Done     bool      `json:"done"`
	Results  []Result  `json:"results,omitempty"`
}

func (t *Test) Valid() bool {
	if t == nil || t.Started.IsZero() || t.Progress < 0 || t.Progress > 100 || len(t.Results) > 26 {
		return false
	}
	for _, r := range t.Results {
		if r.Direction != "" && r.Direction != "direct" && r.Direction != "reverse" {
			return false
		}
		if r.Handshake < 0 || r.Handshake > 3600000 || r.RTT > 3600000 || r.Jitter > 3600000 || r.Up > 1e9 || r.Down > 1e9 {
			return false
		}
		if len(r.Protocol) == 0 || len(r.Protocol) > 40 || strings.IndexFunc(r.Protocol, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) && c != '-' }) >= 0 || r.Loss < 0 || r.Loss > 100 || r.Score < 0 || r.Score > 100 || r.RTT < 0 || r.Jitter < 0 || r.Up < 0 || r.Down < 0 {
			return false
		}
	}
	return true
}

type Frame struct {
	Version int    `json:"v"`
	Seq     uint64 `json:"seq"`
	Ports   []Port `json:"port_sync"`
	Test    *Test  `json:"test_sync,omitempty"`
}

func (f *Frame) Valid() bool {
	if f == nil || f.Version != 1 || f.Seq == 0 || len(f.Ports) > 256 || f.Test != nil && !f.Test.Valid() {
		return false
	}
	for _, p := range f.Ports {
		if p.Number < 1 || p.Number > 65535 {
			return false
		}
	}
	return true
}

type View struct {
	Frame
	Received time.Time `json:"received"`
	Stale    bool      `json:"stale"`
}
type Exchange struct {
	mu     sync.Mutex
	local  Frame
	remote View
}

func (x *Exchange) Publish(ports []Port, test *Test) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.local = Frame{1, x.local.Seq + 1, ports, test}
}
func (x *Exchange) Send() *Frame {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.local.Seq == 0 {
		return nil
	}
	f := x.local
	return &f
}
func (x *Exchange) Receive(f *Frame) {
	if !f.Valid() {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.remote = View{Frame: *f, Received: time.Now().UTC()}
}
func (x *Exchange) Read(now time.Time) *View {
	x.mu.Lock()
	defer x.mu.Unlock()
	v := x.remote
	if v.Seq == 0 {
		return nil
	}
	v.Stale = now.Sub(v.Received) > 15*time.Second
	return &v
}
