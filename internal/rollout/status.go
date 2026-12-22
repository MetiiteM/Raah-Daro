package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"raah-daro/internal/api"
)

const ControlSocket = "/run/raah-daro-rollout/control.sock"

type Snapshot struct {
	Check  *CheckReport `json:"check,omitempty"`
	Stage  string       `json:"stage"`
	Active string       `json:"active"`
	Slots  []SlotStatus `json:"slots"`
}

type SlotStatus struct {
	Health   string     `json:"health,omitempty"`
	Name     string     `json:"name"`
	State    string     `json:"state"`
	Version  string     `json:"version"`
	Clients  int        `json:"clients"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

// Only routing metadata is published. Worker process handles, addresses,
// configuration and control-loop errors never leave the supervisor.
func (g *gate) snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	view := Snapshot{Stage: "idle", Active: g.slots[g.active].name}
	if g.report.Slot != "" {
		r := g.report
		if g.checking {
			r.Elapsed = time.Since(r.Started).Milliseconds()
		}
		view.Check = &r
	}
	for i, s := range g.slots {
		row := SlotStatus{Name: s.name, State: "standby", Clients: len(s.clients)}
		switch {
		case i == g.active:
			row.State = "active"
			row.Version = s.version
		case row.Clients > 0:
			row.State = "draining"
			row.Version = s.version
			deadline := s.deadline.UTC()
			row.Deadline = &deadline
			view.Stage = "draining"
		case g.checking:
			row.State = "checking"
		}
		view.Slots = append(view.Slots, row)
	}
	if g.checking {
		view.Stage = "checking"
	} else if g.failed {
		view.Stage = "failed"
	}
	return view
}

// Probe outside the routing lock so a slow worker cannot delay admissions.
func (g *gate) liveSnapshot(ctx context.Context) Snapshot {
	v := g.snapshot()
	ctx, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	for i := range v.Slots {
		row := &v.Slots[i]
		if row.State == "standby" || g.slots[i].dir == "" {
			continue
		}
		row.Health = "UNKNOWN"
		st, e := api.NewClient(api.SocketPath(g.slots[i].dir)).GetStatus(ctx)
		if e == nil && st != nil && len(st.Profiles) == 1 && versionPattern.MatchString(string(st.Profiles[0].State)) {
			row.Health = string(st.Profiles[0].State)
		}
	}
	return v
}

// Queries must stay responsive while the only worker lifecycle loop is
// probing a candidate. Bound both the number and lifetime of idle readers.
func (g *gate) control(ctx context.Context, l net.Listener, requests chan<- net.Conn) error {
	limit := make(chan struct{}, 16)
	for {
		conn, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case limit <- struct{}{}:
			go func() {
				defer func() { <-limit }()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				var op [1]byte
				if _, e := io.ReadFull(conn, op[:]); e == nil {
					switch op[0] {
					case 'Q':
						_ = json.NewEncoder(conn).Encode(g.liveSnapshot(ctx))
					case 'S':
						g.mu.Lock()
						busy := g.checking
						if !busy {
							g.checking = true
							g.report = CheckReport{Slot: g.slots[1-g.active].name, Started: time.Now().UTC()}
						}
						g.mu.Unlock()
						if busy {
							fmt.Fprintln(conn, "switch in progress")
							break
						}
						select {
						case requests <- conn:
							return // ownership transfers to control loop
						case <-ctx.Done():
						}
					}
				}
				_ = conn.Close()
			}()
		default:
			_ = conn.Close()
		}
	}
}

// Status reads the private local control socket without initiating a switch.
func Status(ctx context.Context, socket string) (Snapshot, error) {
	if socket == "" {
		socket = ControlSocket
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return Snapshot{}, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = c.SetDeadline(deadline)
	if _, err = c.Write([]byte{'Q'}); err != nil {
		return Snapshot{}, err
	}
	var result Snapshot
	if err = json.NewDecoder(io.LimitReader(c, 8192)).Decode(&result); err != nil {
		if ctx.Err() != nil {
			return Snapshot{}, ctx.Err()
		}
		return Snapshot{}, err
	}
	if len(result.Slots) != 2 || result.Active == "" || result.Stage == "" {
		return Snapshot{}, errors.New("invalid supervisor response")
	}
	return result, nil
}
